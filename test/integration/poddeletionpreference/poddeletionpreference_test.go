/*
Copyright The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package poddeletionpreference

import (
	"context"
	"fmt"
	"testing"

	lifecyclev1alpha1 "k8s.io/api/lifecycle/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	"k8s.io/client-go/kubernetes"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	kubeapiservertesting "k8s.io/kubernetes/cmd/kube-apiserver/app/testing"
	"k8s.io/kubernetes/pkg/features"
	"k8s.io/kubernetes/test/integration/framework"
	"k8s.io/utils/ptr"
)

const (
	testNamespace = "default"
	testUID       = "f27eb9ee-c41a-4afd-96a1-a80b4675a8c7"
)

func TestPodDeletionPreferenceAPI(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.PodDeletionPreference, true)
	client := startAPIServer(t)
	ctx := context.Background()

	preferenceClient := client.LifecycleV1alpha1().PodDeletionPreferences(testNamespace)
	sliceClient := client.LifecycleV1alpha1().PodDeletionPreferenceSlices(testNamespace)

	t.Run("preference lifecycle", func(t *testing.T) {
		preference, err := preferenceClient.Create(ctx, validPreference(), metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("create preference: %v", err)
		}
		if preference.Generation != 1 {
			t.Fatalf("generation = %d, want 1", preference.Generation)
		}

		preference.Labels = map[string]string{"test": "metadata"}
		preference, err = preferenceClient.Update(ctx, preference, metav1.UpdateOptions{})
		if err != nil {
			t.Fatalf("update preference metadata: %v", err)
		}

		mutated := preference.DeepCopy()
		mutated.Spec.Actor = "other.example.com"
		if _, err := preferenceClient.Update(ctx, mutated, metav1.UpdateOptions{}); !apierrors.IsInvalid(err) {
			t.Fatalf("update immutable actor: got %v, want Invalid", err)
		}
	})

	t.Run("slice lifecycle", func(t *testing.T) {
		preferenceInput := validPreference()
		preferenceInput.Name = "hpa-slice-owner"
		preference, err := preferenceClient.Create(ctx, preferenceInput, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("create preference: %v", err)
		}
		slice := validSlice()
		slice.OwnerReferences = []metav1.OwnerReference{{
			APIVersion: lifecyclev1alpha1.SchemeGroupVersion.String(),
			Kind:       "PodDeletionPreference",
			Name:       preference.Name,
			UID:        preference.UID,
			Controller: ptr.To(true),
		}}
		created, err := sliceClient.Create(ctx, slice, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("create slice: %v", err)
		}
		if created.Generation != 1 {
			t.Fatalf("generation = %d, want 1", created.Generation)
		}

		created.Spec.Scores[0].Score = 449
		updated, err := sliceClient.Update(ctx, created, metav1.UpdateOptions{})
		if err != nil {
			t.Fatalf("update slice score: %v", err)
		}
		if updated.Generation != 2 {
			t.Fatalf("generation = %d, want 2", updated.Generation)
		}
		if updated.Spec.Scores[0].Score != 449 {
			t.Fatalf("score = %d, want 449", updated.Spec.Scores[0].Score)
		}

		updated.Spec.Scores = append(updated.Spec.Scores, lifecyclev1alpha1.PodDeletionScore{
			PodName: updated.Spec.Scores[0].PodName,
			UID:     testPodUID(202),
			Score:   1,
		})
		updated, err = sliceClient.Update(ctx, updated, metav1.UpdateOptions{})
		if err != nil {
			t.Fatalf("store replacement pod with the same name: %v", err)
		}
		if len(updated.Spec.Scores) != 2 {
			t.Fatalf("len(scores) = %d, want 2", len(updated.Spec.Scores))
		}
	})

	t.Run("preference validation", func(t *testing.T) {
		tests := []struct {
			name   string
			mutate func(*lifecyclev1alpha1.PodDeletionPreference)
		}{
			{name: "missing actor", mutate: func(obj *lifecyclev1alpha1.PodDeletionPreference) { obj.Spec.Actor = "" }},
			{name: "invalid actor", mutate: func(obj *lifecyclev1alpha1.PodDeletionPreference) { obj.Spec.Actor = "Invalid/Actor" }},
			{name: "missing target", mutate: func(obj *lifecyclev1alpha1.PodDeletionPreference) { obj.Spec.Target.ControllerRef = nil }},
			{name: "missing target name", mutate: func(obj *lifecyclev1alpha1.PodDeletionPreference) { obj.Spec.Target.ControllerRef.Name = "" }},
			{name: "invalid target uid", mutate: func(obj *lifecyclev1alpha1.PodDeletionPreference) { obj.Spec.Target.ControllerRef.UID = "not-a-uuid" }},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				obj := validPreference()
				tc.mutate(obj)
				if _, err := preferenceClient.Create(ctx, obj, metav1.CreateOptions{}); !apierrors.IsInvalid(err) {
					t.Fatalf("create invalid preference: got %v, want Invalid", err)
				}
			})
		}
	})

	t.Run("slice validation", func(t *testing.T) {
		tests := []struct {
			name   string
			mutate func(*lifecyclev1alpha1.PodDeletionPreferenceSlice)
		}{
			{name: "missing pod name", mutate: func(obj *lifecyclev1alpha1.PodDeletionPreferenceSlice) { obj.Spec.Scores[0].PodName = "" }},
			{name: "invalid pod uid", mutate: func(obj *lifecyclev1alpha1.PodDeletionPreferenceSlice) { obj.Spec.Scores[0].UID = "not-a-uuid" }},
			{name: "score below minimum", mutate: func(obj *lifecyclev1alpha1.PodDeletionPreferenceSlice) { obj.Spec.Scores[0].Score = 0 }},
			{name: "score above maximum", mutate: func(obj *lifecyclev1alpha1.PodDeletionPreferenceSlice) { obj.Spec.Scores[0].Score = 1001 }},
			{name: "duplicate uid", mutate: func(obj *lifecyclev1alpha1.PodDeletionPreferenceSlice) {
				obj.Spec.Scores = append(obj.Spec.Scores, obj.Spec.Scores[0])
			}},
			{name: "too many scores", mutate: func(obj *lifecyclev1alpha1.PodDeletionPreferenceSlice) {
				obj.Spec.Scores = make([]lifecyclev1alpha1.PodDeletionScore, 201)
				for i := range obj.Spec.Scores {
					obj.Spec.Scores[i] = lifecyclev1alpha1.PodDeletionScore{PodName: fmt.Sprintf("pod-%d", i), UID: testPodUID(i), Score: 1}
				}
			}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				obj := validSlice()
				tc.mutate(obj)
				if _, err := sliceClient.Create(ctx, obj, metav1.CreateOptions{}); !apierrors.IsInvalid(err) {
					t.Fatalf("create invalid slice: got %v, want Invalid", err)
				}
			})
		}
	})
}

func TestPodDeletionPreferenceFeatureGateDisabled(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.PodDeletionPreference, false)
	client := startAPIServer(t)

	_, err := client.LifecycleV1alpha1().PodDeletionPreferences(testNamespace).Create(context.Background(), validPreference(), metav1.CreateOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatalf("create with feature gate disabled: got %v, want NotFound", err)
	}
}

func startAPIServer(t *testing.T) kubernetes.Interface {
	t.Helper()
	flags := append(framework.DefaultTestServerFlags(), "--runtime-config=lifecycle.k8s.io/v1alpha1=true")
	server := kubeapiservertesting.StartTestServerOrDie(t, nil, flags, framework.SharedEtcd())
	t.Cleanup(server.TearDownFn)
	client, err := kubernetes.NewForConfig(server.ClientConfig)
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	return client
}

func testPodUID(index int) types.UID {
	return types.UID(fmt.Sprintf("00000000-0000-4000-8000-%012x", index))
}

func validPreference() *lifecyclev1alpha1.PodDeletionPreference {
	return &lifecyclev1alpha1.PodDeletionPreference{
		ObjectMeta: metav1.ObjectMeta{Name: "hpa-example"},
		Spec: lifecyclev1alpha1.PodDeletionPreferenceSpec{
			Actor: "horizontalpodautoscaler.autoscaling.k8s.io",
			Target: lifecyclev1alpha1.PodDeletionPreferenceTarget{
				ControllerRef: &lifecyclev1alpha1.TargetReference{
					APIVersion: "apps/v1",
					Kind:       "ReplicaSet",
					Name:       "example",
					UID:        testUID,
				},
			},
		},
	}
}

func validSlice() *lifecyclev1alpha1.PodDeletionPreferenceSlice {
	return &lifecyclev1alpha1.PodDeletionPreferenceSlice{
		ObjectMeta: metav1.ObjectMeta{
			Name: "hpa-example-0",
			Labels: map[string]string{
				lifecyclev1alpha1.PodDeletionPreferenceNameLabelKey: "hpa-example",
			},
		},
		Spec: lifecyclev1alpha1.PodDeletionPreferenceSliceSpec{
			LastUpdateTime: ptr.To(metav1.Now()),
			Scores: []lifecyclev1alpha1.PodDeletionScore{{
				PodName: "example-pod",
				UID:     types.UID(testUID),
				Score:   499,
			}},
		},
	}
}
