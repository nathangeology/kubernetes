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
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/authentication/user"
	genericapirequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/kubernetes/pkg/apis/lifecycle"
	_ "k8s.io/kubernetes/pkg/apis/lifecycle/install"
)

const (
	validActor = "horizontalpodautoscaler.autoscaling.k8s.io"
	validUID   = "f27eb9ee-c41a-4afd-96a1-a80b4675a8c7"
)

func newValidPodDeletionPreference() *lifecycle.PodDeletionPreference {
	return &lifecycle.PodDeletionPreference{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "pdp-1",
			Namespace: metav1.NamespaceDefault,
		},
		Spec: lifecycle.PodDeletionPreferenceSpec{
			Actor: validActor,
			Target: lifecycle.PodDeletionPreferenceTarget{
				ControllerRef: &lifecycle.TargetReference{
					APIVersion: "apps/v1",
					Kind:       "ReplicaSet",
					Name:       "rs-1",
					UID:        validUID,
				},
			},
		},
	}
}

func podDeletionPreferenceContext(verb string) context.Context {
	ctx := genericapirequest.WithRequestInfo(genericapirequest.NewDefaultContext(), &genericapirequest.RequestInfo{
		APIGroup:          "lifecycle.k8s.io",
		APIVersion:        "v1alpha1",
		Resource:          "poddeletionpreferences",
		IsResourceRequest: true,
		Verb:              verb,
	})
	return genericapirequest.WithUser(ctx, &user.DefaultInfo{Name: "test"})
}

func TestPodDeletionPreferenceStrategy(t *testing.T) {
	ctx := podDeletionPreferenceContext("create")
	strategy := NewStrategy()

	if !strategy.NamespaceScoped() {
		t.Error("PodDeletionPreference must be namespace scoped")
	}
	if strategy.AllowCreateOnUpdate(ctx) {
		t.Error("PodDeletionPreference should not allow create on update")
	}
	if strategy.AllowUnconditionalUpdate(ctx) {
		t.Error("PodDeletionPreference should not allow unconditional update")
	}
	if generatedName := strategy.GenerateName("pdp-"); len(generatedName) <= len("pdp-") {
		t.Errorf("GenerateName(%q) = %q, want a generated suffix", "pdp-", generatedName)
	}
	if warnings := strategy.WarningsOnCreate(ctx, nil); len(warnings) != 0 {
		t.Errorf("WarningsOnCreate() = %v, want none", warnings)
	}
	if warnings := strategy.WarningsOnUpdate(ctx, nil, nil); len(warnings) != 0 {
		t.Errorf("WarningsOnUpdate() = %v, want none", warnings)
	}

	podDeletionPreference := newValidPodDeletionPreference()
	podDeletionPreference.Generation = 100
	strategy.PrepareForCreate(ctx, podDeletionPreference)
	if podDeletionPreference.Generation != 1 {
		t.Errorf("generation = %d, want 1", podDeletionPreference.Generation)
	}
	if errs := strategy.Validate(ctx, podDeletionPreference); len(errs) != 0 {
		t.Errorf("Validate() returned unexpected errors: %v", errs)
	}
}

func TestPodDeletionPreferenceStrategyUpdate(t *testing.T) {
	ctx := podDeletionPreferenceContext("update")
	strategy := NewStrategy()
	oldPodDeletionPreference := newValidPodDeletionPreference()
	oldPodDeletionPreference.Generation = 1
	oldPodDeletionPreference.ResourceVersion = "2"
	oldPodDeletionPreference.UID = validUID

	metadataUpdate := oldPodDeletionPreference.DeepCopy()
	metadataUpdate.Annotations = map[string]string{"example.com/key": "value"}
	strategy.PrepareForUpdate(ctx, metadataUpdate, oldPodDeletionPreference)
	if metadataUpdate.Generation != oldPodDeletionPreference.Generation {
		t.Errorf("generation after metadata update = %d, want %d", metadataUpdate.Generation, oldPodDeletionPreference.Generation)
	}
	if errs := strategy.ValidateUpdate(ctx, metadataUpdate, oldPodDeletionPreference); len(errs) != 0 {
		t.Errorf("ValidateUpdate() returned unexpected errors for metadata update: %v", errs)
	}

	specUpdate := oldPodDeletionPreference.DeepCopy()
	specUpdate.Spec.Target.ControllerRef.Name = "rs-2"
	strategy.PrepareForUpdate(ctx, specUpdate, oldPodDeletionPreference)
	if specUpdate.Generation != oldPodDeletionPreference.Generation {
		t.Errorf("generation after rejected spec update = %d, want %d", specUpdate.Generation, oldPodDeletionPreference.Generation)
	}
	if errs := rest.ValidateUpdate(ctx, specUpdate, oldPodDeletionPreference, strategy); len(errs) == 0 {
		t.Error("ValidateUpdate() returned no errors for an immutable spec update")
	}
}
