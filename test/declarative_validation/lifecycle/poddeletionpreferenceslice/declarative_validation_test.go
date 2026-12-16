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
	"fmt"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apimachinerytypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	genericapirequest "k8s.io/apiserver/pkg/endpoints/request"
	apitesting "k8s.io/kubernetes/pkg/api/testing"
	"k8s.io/kubernetes/pkg/apis/lifecycle"
	registry "k8s.io/kubernetes/pkg/registry/lifecycle/poddeletionpreferenceslice"
	"k8s.io/kubernetes/test/declarative_validation/meta"

	// Ensure all API groups are registered with the scheme
	_ "k8s.io/kubernetes/pkg/apis/lifecycle/install"
)

const (
	validUID            = "f27eb9ee-c41a-4afd-96a1-a80b4675a8c7"
	validReplacementUID = "ec6279fb-5c6b-4db8-8bb8-e44c67262de5"
)

func TestDeclarativeValidate(t *testing.T) {
	for _, apiVersion := range apiVersions {
		t.Run(apiVersion, func(t *testing.T) {
			testDeclarativeValidate(t, apiVersion)
		})
	}
}

func testDeclarativeValidate(t *testing.T, apiVersion string) {
	scorePath := field.NewPath("spec", "scores").Index(0).Child("score")
	testCases := map[string]struct {
		input  *lifecycle.PodDeletionPreferenceSlice
		errors field.ErrorList
	}{
		"valid": {
			input: mkValidPodDeletionPreferenceSlice(),
		},
		"same pod name with different uids": {
			input: mkValidPodDeletionPreferenceSlice(func(obj *lifecycle.PodDeletionPreferenceSlice) {
				obj.Spec.Scores = append(obj.Spec.Scores, lifecycle.PodDeletionScore{
					PodName: obj.Spec.Scores[0].PodName,
					UID:     validReplacementUID,
					Score:   1,
				})
			}),
		},
		"name is not valid": {
			input: mkValidPodDeletionPreferenceSlice(setName("-invalid-name")),
			errors: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "name"), "", "").WithOrigin("format=k8s-long-name").MarkAlpha(),
			},
		},
		"too many scores": {
			input: mkValidPodDeletionPreferenceSlice(setScores(mkPodDeletionScores(201))),
			errors: field.ErrorList{
				field.TooMany(field.NewPath("spec", "scores"), 201, 200).WithOrigin("maxItems"),
			},
		},
		"duplicate uid": {
			input: mkValidPodDeletionPreferenceSlice(func(obj *lifecycle.PodDeletionPreferenceSlice) {
				obj.Spec.Scores = append(obj.Spec.Scores, obj.Spec.Scores[0])
			}),
			errors: field.ErrorList{
				field.Duplicate(field.NewPath("spec", "scores").Index(1), nil),
			},
		},
		"missing pod name": {
			input: mkValidPodDeletionPreferenceSlice(setPodName("")),
			errors: field.ErrorList{
				field.Required(field.NewPath("spec", "scores").Index(0).Child("podName"), ""),
			},
		},
		"invalid pod name": {
			input: mkValidPodDeletionPreferenceSlice(setPodName("-invalid-pod-name")),
			errors: field.ErrorList{
				field.Invalid(field.NewPath("spec", "scores").Index(0).Child("podName"), "", "").WithOrigin("format=k8s-long-name"),
			},
		},
		"missing uid": {
			input: mkValidPodDeletionPreferenceSlice(setUID("")),
			errors: field.ErrorList{
				field.Required(field.NewPath("spec", "scores").Index(0).Child("uid"), ""),
			},
		},
		"invalid uid": {
			input: mkValidPodDeletionPreferenceSlice(setUID("invalid-uid")),
			errors: field.ErrorList{
				field.Invalid(field.NewPath("spec", "scores").Index(0).Child("uid"), "", "").WithOrigin("format=k8s-uuid"),
			},
		},
		"missing score": {
			input: mkValidPodDeletionPreferenceSlice(setScore(0)),
			errors: field.ErrorList{
				field.Required(scorePath, ""),
			},
		},
		"score below minimum": {
			input: mkValidPodDeletionPreferenceSlice(setScore(-1)),
			errors: field.ErrorList{
				field.Invalid(scorePath, int32(-1), "").WithOrigin("minimum"),
			},
		},
		"score above maximum": {
			input: mkValidPodDeletionPreferenceSlice(setScore(1001)),
			errors: field.ErrorList{
				field.Invalid(scorePath, int32(1001), "").WithOrigin("maximum"),
			},
		},
	}
	ctx := genericapirequest.WithRequestInfo(genericapirequest.NewDefaultContext(), &genericapirequest.RequestInfo{
		APIGroup:          "lifecycle.k8s.io",
		APIVersion:        apiVersion,
		Resource:          "poddeletionpreferenceslices",
		IsResourceRequest: true,
		Verb:              "create",
	})
	strategy := registry.NewStrategy()

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			apitesting.VerifyValidationEquivalence(t, ctx, tc.input, strategy, tc.errors)
		})
	}

	obj := mkValidPodDeletionPreferenceSlice()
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
		input    *lifecycle.PodDeletionPreferenceSlice
		oldInput *lifecycle.PodDeletionPreferenceSlice
		errors   field.ErrorList
	}{
		"valid score change": {
			oldInput: mkValidPodDeletionPreferenceSlice(),
			input:    mkValidPodDeletionPreferenceSlice(setScore(500)),
		},
	}
	ctx := genericapirequest.WithRequestInfo(genericapirequest.NewDefaultContext(), &genericapirequest.RequestInfo{
		APIGroup:          "lifecycle.k8s.io",
		APIVersion:        apiVersion,
		Resource:          "poddeletionpreferenceslices",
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

	obj := mkValidPodDeletionPreferenceSlice()
	meta.RunObjectMetaUpdateTestCases(t, ctx, obj, strategy, meta.WithStringentFinalizerValidation())
}

func mkValidPodDeletionPreferenceSlice(tweaks ...func(obj *lifecycle.PodDeletionPreferenceSlice)) *lifecycle.PodDeletionPreferenceSlice {
	obj := lifecycle.PodDeletionPreferenceSlice{
		ObjectMeta: metav1.ObjectMeta{Name: "example", Namespace: "example-namespace"},
		Spec: lifecycle.PodDeletionPreferenceSliceSpec{
			Scores: []lifecycle.PodDeletionScore{{
				PodName: "example-pod",
				UID:     validUID,
				Score:   499,
			}},
		},
	}
	for _, tweak := range tweaks {
		tweak(&obj)
	}
	return &obj
}

func mkPodDeletionScores(count int) []lifecycle.PodDeletionScore {
	scores := make([]lifecycle.PodDeletionScore, count)
	for i := range count {
		scores[i] = lifecycle.PodDeletionScore{
			PodName: fmt.Sprintf("pod-%d", i),
			UID:     apimachinerytypes.UID(fmt.Sprintf("00000000-0000-4000-8000-%012x", i)),
			Score:   499,
		}
	}

	return scores
}

func setName(name string) func(obj *lifecycle.PodDeletionPreferenceSlice) {
	return func(obj *lifecycle.PodDeletionPreferenceSlice) {
		obj.Name = name
	}
}

func setScores(scores []lifecycle.PodDeletionScore) func(obj *lifecycle.PodDeletionPreferenceSlice) {
	return func(obj *lifecycle.PodDeletionPreferenceSlice) {
		obj.Spec.Scores = scores
	}
}

func setPodName(name string) func(obj *lifecycle.PodDeletionPreferenceSlice) {
	return func(obj *lifecycle.PodDeletionPreferenceSlice) {
		obj.Spec.Scores[0].PodName = name
	}
}

func setUID(uid string) func(obj *lifecycle.PodDeletionPreferenceSlice) {
	return func(obj *lifecycle.PodDeletionPreferenceSlice) {
		obj.Spec.Scores[0].UID = apimachinerytypes.UID(uid)
	}
}

func setScore(score int32) func(obj *lifecycle.PodDeletionPreferenceSlice) {
	return func(obj *lifecycle.PodDeletionPreferenceSlice) {
		obj.Spec.Scores[0].Score = score
	}
}
