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

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/apiserver/pkg/storage/names"
	"k8s.io/kubernetes/pkg/api/legacyscheme"
	"k8s.io/kubernetes/pkg/apis/lifecycle"
	"k8s.io/kubernetes/pkg/apis/lifecycle/validation"
)

type podDeletionPreferenceStrategy struct {
	rest.DeclarativeValidation
	names.NameGenerator
}

func NewStrategy() *podDeletionPreferenceStrategy {
	return &podDeletionPreferenceStrategy{
		DeclarativeValidation: rest.DeclarativeValidation{Scheme: legacyscheme.Scheme},
		NameGenerator:         names.SimpleNameGenerator,
	}
}

var _ rest.RESTCreateStrategy = &podDeletionPreferenceStrategy{}
var _ rest.RESTUpdateStrategy = &podDeletionPreferenceStrategy{}

func (*podDeletionPreferenceStrategy) NamespaceScoped() bool {
	return true
}

func (*podDeletionPreferenceStrategy) PrepareForCreate(ctx context.Context, obj runtime.Object) {
	podDeletionPreference := obj.(*lifecycle.PodDeletionPreference)
	podDeletionPreference.Generation = 1
}

func (*podDeletionPreferenceStrategy) PrepareForUpdate(ctx context.Context, obj, old runtime.Object) {
}

func (*podDeletionPreferenceStrategy) Validate(ctx context.Context, obj runtime.Object) field.ErrorList {
	return validation.ValidatePodDeletionPreference(obj.(*lifecycle.PodDeletionPreference))
}

func (*podDeletionPreferenceStrategy) DeclarativeValidationConfig(ctx context.Context, obj, oldObj runtime.Object) rest.DeclarativeValidationConfig {
	return rest.DeclarativeValidationConfig{}
}

func (*podDeletionPreferenceStrategy) WarningsOnCreate(ctx context.Context, obj runtime.Object) []string {
	return nil
}

func (*podDeletionPreferenceStrategy) Canonicalize(obj runtime.Object) {
}

func (*podDeletionPreferenceStrategy) AllowCreateOnUpdate(ctx context.Context) bool {
	return false
}

func (*podDeletionPreferenceStrategy) ValidateUpdate(ctx context.Context, obj, old runtime.Object) field.ErrorList {
	return validation.ValidatePodDeletionPreferenceUpdate(obj.(*lifecycle.PodDeletionPreference), old.(*lifecycle.PodDeletionPreference))
}

func (*podDeletionPreferenceStrategy) WarningsOnUpdate(ctx context.Context, obj, old runtime.Object) []string {
	return nil
}

func (*podDeletionPreferenceStrategy) AllowUnconditionalUpdate(ctx context.Context) bool {
	return false
}
