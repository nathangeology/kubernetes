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

package poddeletionpreferenceslice

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/authentication/user"
	genericapirequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/kubernetes/pkg/apis/lifecycle"
	_ "k8s.io/kubernetes/pkg/apis/lifecycle/install"
)

const validUID = "f27eb9ee-c41a-4afd-96a1-a80b4675a8c7"

func newValidPodDeletionPreferenceSlice() *lifecycle.PodDeletionPreferenceSlice {
	lastUpdateTime := metav1.Now()
	return &lifecycle.PodDeletionPreferenceSlice{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "pdps-1",
			Namespace: metav1.NamespaceDefault,
		},
		Spec: lifecycle.PodDeletionPreferenceSliceSpec{
			LastUpdateTime: &lastUpdateTime,
			Scores: []lifecycle.PodDeletionScore{
				{
					PodName: "pod-1",
					UID:     validUID,
					Score:   499,
				},
			},
		},
	}
}

func podDeletionPreferenceSliceContext(verb string) context.Context {
	ctx := genericapirequest.WithRequestInfo(genericapirequest.NewDefaultContext(), &genericapirequest.RequestInfo{
		APIGroup:          "lifecycle.k8s.io",
		APIVersion:        "v1alpha1",
		Resource:          "poddeletionpreferenceslices",
		IsResourceRequest: true,
		Verb:              verb,
	})
	return genericapirequest.WithUser(ctx, &user.DefaultInfo{Name: "test"})
}

func TestPodDeletionPreferenceSliceStrategy(t *testing.T) {
	ctx := podDeletionPreferenceSliceContext("create")
	strategy := NewStrategy()

	if !strategy.NamespaceScoped() {
		t.Error("PodDeletionPreferenceSlice must be namespace scoped")
	}
	if strategy.AllowCreateOnUpdate(ctx) {
		t.Error("PodDeletionPreferenceSlice should not allow create on update")
	}
	if strategy.AllowUnconditionalUpdate(ctx) {
		t.Error("PodDeletionPreferenceSlice should not allow unconditional update")
	}
	if generatedName := strategy.GenerateName("pdps-"); len(generatedName) <= len("pdps-") {
		t.Errorf("GenerateName(%q) = %q, want a generated suffix", "pdps-", generatedName)
	}
	if warnings := strategy.WarningsOnCreate(ctx, nil); len(warnings) != 0 {
		t.Errorf("WarningsOnCreate() = %v, want none", warnings)
	}
	if warnings := strategy.WarningsOnUpdate(ctx, nil, nil); len(warnings) != 0 {
		t.Errorf("WarningsOnUpdate() = %v, want none", warnings)
	}

	podDeletionPreferenceSlice := newValidPodDeletionPreferenceSlice()
	podDeletionPreferenceSlice.Generation = 100
	strategy.PrepareForCreate(ctx, podDeletionPreferenceSlice)
	if podDeletionPreferenceSlice.Generation != 1 {
		t.Errorf("generation = %d, want 1", podDeletionPreferenceSlice.Generation)
	}
	if errs := strategy.Validate(ctx, podDeletionPreferenceSlice); len(errs) != 0 {
		t.Errorf("Validate() returned unexpected errors: %v", errs)
	}
}

func TestPodDeletionPreferenceSliceStrategyUpdate(t *testing.T) {
	ctx := podDeletionPreferenceSliceContext("update")
	strategy := NewStrategy()
	oldSlice := newValidPodDeletionPreferenceSlice()
	oldSlice.Generation = 1
	oldSlice.ResourceVersion = "2"
	oldSlice.UID = validUID

	metadataUpdate := oldSlice.DeepCopy()
	metadataUpdate.Annotations = map[string]string{"example.com/key": "value"}
	strategy.PrepareForUpdate(ctx, metadataUpdate, oldSlice)
	if metadataUpdate.Generation != oldSlice.Generation {
		t.Errorf("generation after metadata update = %d, want %d", metadataUpdate.Generation, oldSlice.Generation)
	}
	if errs := strategy.ValidateUpdate(ctx, metadataUpdate, oldSlice); len(errs) != 0 {
		t.Errorf("ValidateUpdate() returned unexpected errors for metadata update: %v", errs)
	}

	specUpdate := oldSlice.DeepCopy()
	specUpdate.Spec.Scores[0].Score = 500
	strategy.PrepareForUpdate(ctx, specUpdate, oldSlice)
	if specUpdate.Generation != oldSlice.Generation+1 {
		t.Errorf("generation after spec update = %d, want %d", specUpdate.Generation, oldSlice.Generation+1)
	}
	if errs := strategy.ValidateUpdate(ctx, specUpdate, oldSlice); len(errs) != 0 {
		t.Errorf("ValidateUpdate() returned unexpected errors for spec update: %v", errs)
	}

	invalidUpdate := specUpdate.DeepCopy()
	invalidUpdate.Spec.Scores[0].UID = "not-a-uid"
	if errs := rest.ValidateUpdate(ctx, invalidUpdate, specUpdate, strategy); len(errs) == 0 {
		t.Error("ValidateUpdate() returned no errors for an invalid pod UID")
	}
}
