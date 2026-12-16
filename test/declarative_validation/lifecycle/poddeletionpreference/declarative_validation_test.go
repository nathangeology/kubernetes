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
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apimachinerytypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	genericapirequest "k8s.io/apiserver/pkg/endpoints/request"
	apitesting "k8s.io/kubernetes/pkg/api/testing"
	"k8s.io/kubernetes/pkg/apis/lifecycle"
	registry "k8s.io/kubernetes/pkg/registry/lifecycle/poddeletionpreference"
	"k8s.io/kubernetes/test/declarative_validation/meta"

	// Ensure all API groups are registered with the scheme
	_ "k8s.io/kubernetes/pkg/apis/lifecycle/install"
)

const validUID = "f27eb9ee-c41a-4afd-96a1-a80b4675a8c7"

func TestDeclarativeValidate(t *testing.T) {
	for _, apiVersion := range apiVersions {
		t.Run(apiVersion, func(t *testing.T) {
			testDeclarativeValidate(t, apiVersion)
		})
	}
}

func testDeclarativeValidate(t *testing.T, apiVersion string) {
	testCases := map[string]struct {
		input  *lifecycle.PodDeletionPreference
		errors field.ErrorList
	}{
		"valid": {
			input: mkValidPodDeletionPreference(),
		},
		"name is not valid": {
			input: mkValidPodDeletionPreference(setName("-invalid-name")),
			errors: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "name"), "", "").WithOrigin("format=k8s-long-name").MarkAlpha(),
			},
		},
		"missing actor": {
			input: mkValidPodDeletionPreference(setActor("")),
			errors: field.ErrorList{
				field.Required(field.NewPath("spec", "actor"), ""),
			},
		},
		"invalid actor": {
			input: mkValidPodDeletionPreference(setActor("-invalid-actor")),
			errors: field.ErrorList{
				field.Invalid(field.NewPath("spec", "actor"), "", "").WithOrigin("format=k8s-long-name"),
			},
		},
		"missing target": {
			input: mkValidPodDeletionPreference(clearTarget()),
			errors: field.ErrorList{
				field.Invalid(field.NewPath("spec", "target"), "", "").WithOrigin("union"),
			},
		},
		"missing target apiVersion": {
			input: mkValidPodDeletionPreference(setTarget("", "ReplicaSet", "example", validUID)),
			errors: field.ErrorList{
				field.Required(field.NewPath("spec", "target", "controllerRef", "apiVersion"), ""),
			},
		},
		"missing target kind": {
			input: mkValidPodDeletionPreference(setTarget("apps/v1", "", "example", validUID)),
			errors: field.ErrorList{
				field.Required(field.NewPath("spec", "target", "controllerRef", "kind"), ""),
			},
		},
		"missing target name": {
			input: mkValidPodDeletionPreference(setTarget("apps/v1", "ReplicaSet", "", validUID)),
			errors: field.ErrorList{
				field.Required(field.NewPath("spec", "target", "controllerRef", "name"), ""),
			},
		},
		"missing target uid": {
			input: mkValidPodDeletionPreference(setTarget("apps/v1", "ReplicaSet", "example", "")),
			errors: field.ErrorList{
				field.Required(field.NewPath("spec", "target", "controllerRef", "uid"), ""),
			},
		},
		"invalid target uid": {
			input: mkValidPodDeletionPreference(setTarget("apps/v1", "ReplicaSet", "example", "invalid-uid")),
			errors: field.ErrorList{
				field.Invalid(field.NewPath("spec", "target", "controllerRef", "uid"), "", "").WithOrigin("format=k8s-uuid"),
			},
		},
	}
	ctx := genericapirequest.WithRequestInfo(genericapirequest.NewDefaultContext(), &genericapirequest.RequestInfo{
		APIGroup:          "lifecycle.k8s.io",
		APIVersion:        apiVersion,
		Resource:          "poddeletionpreferences",
		IsResourceRequest: true,
		Verb:              "create",
	})
	strategy := registry.NewStrategy()

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			apitesting.VerifyValidationEquivalence(t, ctx, tc.input, strategy, tc.errors)
		})
	}

	obj := mkValidPodDeletionPreference()
	meta.RunObjectMetaTestCases(t, ctx, obj, strategy, meta.WithStringentFinalizerValidation())
}

func TestDeclarativeValidateUpdate(t *testing.T) {
	for _, apiVersion := range apiVersions {
		t.Run(apiVersion, func(t *testing.T) {
			testDeclarativeValidateUpdate(t, apiVersion)
		})
	}
}

func testDeclarativeValidateUpdate(t *testing.T, apiVersion string) {
	testCases := map[string]struct {
		input    *lifecycle.PodDeletionPreference
		oldInput *lifecycle.PodDeletionPreference
		errors   field.ErrorList
	}{
		"valid": {
			oldInput: mkValidPodDeletionPreference(),
			input: mkValidPodDeletionPreference(func(obj *lifecycle.PodDeletionPreference) {
				obj.Labels = map[string]string{"example.com/key": "value"}
			}),
		},
		"change spec": {
			oldInput: mkValidPodDeletionPreference(),
			input:    mkValidPodDeletionPreference(setTarget("apps/v1", "ReplicaSet", "other", validUID)),
			errors: field.ErrorList{
				field.Invalid(field.NewPath("spec"), "", "").WithOrigin("immutable"),
			},
		},
	}
	ctx := genericapirequest.WithRequestInfo(genericapirequest.NewDefaultContext(), &genericapirequest.RequestInfo{
		APIGroup:          "lifecycle.k8s.io",
		APIVersion:        apiVersion,
		Resource:          "poddeletionpreferences",
		IsResourceRequest: true,
		Verb:              "update",
	})
	strategy := registry.NewStrategy()

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			tc.oldInput.ResourceVersion = "0"
			tc.input.ResourceVersion = "1"
			apitesting.VerifyUpdateValidationEquivalence(t, ctx, tc.input, tc.oldInput, strategy, tc.errors)
		})
	}

	obj := mkValidPodDeletionPreference()
	meta.RunObjectMetaUpdateTestCases(t, ctx, obj, strategy, meta.WithStringentFinalizerValidation())
}

func mkValidPodDeletionPreference(tweaks ...func(obj *lifecycle.PodDeletionPreference)) *lifecycle.PodDeletionPreference {
	obj := lifecycle.PodDeletionPreference{
		ObjectMeta: metav1.ObjectMeta{Name: "example", Namespace: "example-namespace"},
		Spec: lifecycle.PodDeletionPreferenceSpec{
			Actor: "horizontalpodautoscaler.autoscaling.k8s.io",
			Target: lifecycle.PodDeletionPreferenceTarget{
				ControllerRef: &lifecycle.TargetReference{
					APIVersion: "apps/v1",
					Kind:       "ReplicaSet",
					Name:       "example",
					UID:        validUID,
				},
			},
		},
	}
	for _, tweak := range tweaks {
		tweak(&obj)
	}
	return &obj
}

func setName(name string) func(obj *lifecycle.PodDeletionPreference) {
	return func(obj *lifecycle.PodDeletionPreference) {
		obj.Name = name
	}
}

func setActor(actor string) func(obj *lifecycle.PodDeletionPreference) {
	return func(obj *lifecycle.PodDeletionPreference) {
		obj.Spec.Actor = actor
	}
}

func clearTarget() func(obj *lifecycle.PodDeletionPreference) {
	return func(obj *lifecycle.PodDeletionPreference) {
		obj.Spec.Target.ControllerRef = nil
	}
}

func setTarget(apiVersion, kind, name, uid string) func(obj *lifecycle.PodDeletionPreference) {
	return func(obj *lifecycle.PodDeletionPreference) {
		obj.Spec.Target.ControllerRef = &lifecycle.TargetReference{
			APIVersion: apiVersion,
			Kind:       kind,
			Name:       name,
			UID:        apimachinerytypes.UID(uid),
		}
	}
}
