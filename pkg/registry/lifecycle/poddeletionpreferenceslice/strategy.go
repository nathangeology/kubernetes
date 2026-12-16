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

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/apiserver/pkg/storage/names"
	"k8s.io/kubernetes/pkg/api/legacyscheme"
	"k8s.io/kubernetes/pkg/apis/lifecycle"
	"k8s.io/kubernetes/pkg/apis/lifecycle/validation"
)

type podDeletionPreferenceSliceStrategy struct {
	rest.DeclarativeValidation
	names.NameGenerator
}

func NewStrategy() *podDeletionPreferenceSliceStrategy {
	return &podDeletionPreferenceSliceStrategy{
		DeclarativeValidation: rest.DeclarativeValidation{Scheme: legacyscheme.Scheme},
		NameGenerator:         names.SimpleNameGenerator,
	}
}

var _ rest.RESTCreateStrategy = &podDeletionPreferenceSliceStrategy{}
var _ rest.RESTUpdateStrategy = &podDeletionPreferenceSliceStrategy{}

func (*podDeletionPreferenceSliceStrategy) NamespaceScoped() bool {
	return true
}

func (*podDeletionPreferenceSliceStrategy) PrepareForCreate(ctx context.Context, obj runtime.Object) {
	podDeletionPreferenceSlice := obj.(*lifecycle.PodDeletionPreferenceSlice)
	podDeletionPreferenceSlice.Generation = 1
}

func (*podDeletionPreferenceSliceStrategy) PrepareForUpdate(ctx context.Context, obj, old runtime.Object) {
	newSlice := obj.(*lifecycle.PodDeletionPreferenceSlice)
	oldSlice := old.(*lifecycle.PodDeletionPreferenceSlice)

	if !apiequality.Semantic.DeepEqual(oldSlice.Spec, newSlice.Spec) {
		newSlice.Generation = oldSlice.Generation + 1
	}
}

func (*podDeletionPreferenceSliceStrategy) Validate(ctx context.Context, obj runtime.Object) field.ErrorList {
	return validation.ValidatePodDeletionPreferenceSlice(obj.(*lifecycle.PodDeletionPreferenceSlice))
}

func (*podDeletionPreferenceSliceStrategy) DeclarativeValidationConfig(ctx context.Context, obj, oldObj runtime.Object) rest.DeclarativeValidationConfig {
	return rest.DeclarativeValidationConfig{}
}

func (*podDeletionPreferenceSliceStrategy) WarningsOnCreate(ctx context.Context, obj runtime.Object) []string {
	return nil
}

func (*podDeletionPreferenceSliceStrategy) Canonicalize(obj runtime.Object) {
}

func (*podDeletionPreferenceSliceStrategy) AllowCreateOnUpdate(ctx context.Context) bool {
	return false
}

func (*podDeletionPreferenceSliceStrategy) ValidateUpdate(ctx context.Context, obj, old runtime.Object) field.ErrorList {
	return validation.ValidatePodDeletionPreferenceSliceUpdate(obj.(*lifecycle.PodDeletionPreferenceSlice), old.(*lifecycle.PodDeletionPreferenceSlice))
}

func (*podDeletionPreferenceSliceStrategy) WarningsOnUpdate(ctx context.Context, obj, old runtime.Object) []string {
	return nil
}

func (*podDeletionPreferenceSliceStrategy) AllowUnconditionalUpdate(ctx context.Context) bool {
	return false
}
