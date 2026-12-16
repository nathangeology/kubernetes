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

package replicaset

import (
	"fmt"

	apps "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/labels"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	lifecycleinformers "k8s.io/client-go/informers/lifecycle/v1alpha1"
	"k8s.io/client-go/tools/cache"
	"k8s.io/component-helpers/apps/poddeletion"
	"k8s.io/klog/v2"
	"k8s.io/kubernetes/pkg/features"
)

// addDeletionPreferenceInformers captures the PodDeletionPreference and
// PodDeletionPreferenceSlice listers used to order pods during scale down. No
// event handler is registered: the scores are advisory and are read when a
// scale down happens, so a score write does not wake the ReplicaSet.
func (rsc *ReplicaSetController) addDeletionPreferenceInformers(
	preferenceInformer lifecycleinformers.PodDeletionPreferenceInformer,
	preferenceSliceInformer lifecycleinformers.PodDeletionPreferenceSliceInformer,
) error {
	if preferenceInformer == nil {
		return fmt.Errorf("PodDeletionPreference informer is required for ReplicaSet pod deletion preference integration")
	}
	if preferenceSliceInformer == nil {
		return fmt.Errorf("PodDeletionPreferenceSlice informer is required for ReplicaSet pod deletion preference integration")
	}
	rsc.preferenceLister = preferenceInformer.Lister()
	rsc.preferenceListerSynced = preferenceInformer.Informer().HasSynced
	rsc.preferenceSliceLister = preferenceSliceInformer.Lister()
	rsc.preferenceSliceListerSynced = preferenceSliceInformer.Informer().HasSynced
	return nil
}

func (rsc *ReplicaSetController) deletionPreferenceCachesSynced() []cache.InformerSynced {
	if !utilfeature.DefaultFeatureGate.Enabled(features.PodDeletionPreference) ||
		rsc.preferenceListerSynced == nil || rsc.preferenceSliceListerSynced == nil {
		return nil
	}
	return []cache.InformerSynced{rsc.preferenceListerSynced, rsc.preferenceSliceListerSynced}
}

// deletionScoresForController resolves the aggregate pod deletion preference
// score of each pod owned by rs. It returns nil when the feature is disabled,
// when the listers are not configured, or when no actor scored a pod, which
// leaves the deletion order unchanged.
func (rsc *ReplicaSetController) deletionScoresForController(logger klog.Logger, rs *apps.ReplicaSet) poddeletion.Scores {
	if !utilfeature.DefaultFeatureGate.Enabled(features.PodDeletionPreference) ||
		rsc.preferenceLister == nil || rsc.preferenceSliceLister == nil {
		return nil
	}
	preferences, err := rsc.preferenceLister.PodDeletionPreferences(rs.Namespace).List(labels.Everything())
	if err != nil {
		utilruntime.HandleErrorWithLogger(logger, err, "Listing PodDeletionPreferences", "kind", rsc.Kind, "replicaSet", klog.KObj(rs))
		return nil
	}
	if len(preferences) == 0 {
		return nil
	}
	slices, err := rsc.preferenceSliceLister.PodDeletionPreferenceSlices(rs.Namespace).List(labels.Everything())
	if err != nil {
		utilruntime.HandleErrorWithLogger(logger, err, "Listing PodDeletionPreferenceSlices", "kind", rsc.Kind, "replicaSet", klog.KObj(rs))
		return nil
	}
	return poddeletion.ResolveScores(rsc.Kind, rs.UID, preferences, slices)
}
