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

// Package poddeletion merges the pod deletion scores that PodDeletionPreference
// actors publish into one aggregate score per pod.
//
// The aggregate is an in-memory value recomputed from the input objects on every
// call. It is not an API object and is not written anywhere.
package poddeletion

import (
	"math"
	"sort"

	lifecyclev1alpha1 "k8s.io/api/lifecycle/v1alpha1"
	"k8s.io/apimachinery/pkg/types"
)

// Scores holds an aggregate pod deletion score per pod UID. A higher score means
// the pod is preferred for deletion. A pod with no entry carries no opinion and
// is neutral.
type Scores map[types.UID]int32

// MaxSlicesPerPreference is the number of PodDeletionPreferenceSlice objects
// ResolveScores reads for one PodDeletionPreference. The slices labelled with a
// preference are ordered by name and the rest are ignored.
const MaxSlicesPerPreference = 10

// ResolveScores merges the scores that PodDeletionPreference actors published for
// the pods of one controller. It returns nil when no actor scored any pod.
//
// A preference takes part when its spec.target.controllerRef carries both the
// kind and the UID given. The name and the apiVersion of that reference are not
// compared. A slice takes part when it sits in the same namespace as a
// participating preference and its lifecycle.k8s.io/preference-name label names
// that preference.
//
// Within one actor the highest score for a pod UID wins, across every slice of
// every preference that actor holds on this controller. Across actors the scores
// for a pod UID are added and all actors count equally. The sum saturates at the
// int32 bounds rather than wrapping. An entry with an empty UID is dropped.
//
// At most MaxSlicesPerPreference slices are read for one preference. The slices
// labelled with a preference are ordered by name and the rest are ignored, so
// the result is a function of the input objects and not of the order a lister
// returns them in. Two preferences held by one actor get that many each.
//
// The result holds only the pod UIDs that at least one actor scored. Callers look
// up the pods they hold and read a missing UID as no opinion, so an entry naming
// a pod that no longer exists is never consulted and needs no filtering.
//
// ResolveScores reaches nothing outside its arguments and modifies none of them,
// so lister output can be passed straight in.
func ResolveScores(targetKind string, targetUID types.UID, preferences []*lifecyclev1alpha1.PodDeletionPreference, slices []*lifecyclev1alpha1.PodDeletionPreferenceSlice) Scores {
	actorByPreference := make(map[string]string, len(preferences))
	for _, preference := range preferences {
		if preference == nil {
			continue
		}
		ref := preference.Spec.Target.ControllerRef
		if ref == nil || ref.UID != targetUID || ref.Kind != targetKind {
			continue
		}
		actorByPreference[preference.Namespace+"/"+preference.Name] = preference.Spec.Actor
	}

	slicesByPreference := make(map[string][]*lifecyclev1alpha1.PodDeletionPreferenceSlice, len(actorByPreference))
	for _, slice := range slices {
		if slice == nil {
			continue
		}
		parent, ok := slice.Labels[lifecyclev1alpha1.PodDeletionPreferenceNameLabelKey]
		if !ok {
			continue
		}
		key := slice.Namespace + "/" + parent
		if _, ok := actorByPreference[key]; !ok {
			continue
		}
		slicesByPreference[key] = append(slicesByPreference[key], slice)
	}

	highestByActor := make(map[string]Scores)
	for key, group := range slicesByPreference {
		sort.Slice(group, func(i, j int) bool { return group[i].Name < group[j].Name })
		if len(group) > MaxSlicesPerPreference {
			group = group[:MaxSlicesPerPreference]
		}
		actor := actorByPreference[key]
		highest := highestByActor[actor]
		if highest == nil {
			highest = make(Scores)
			highestByActor[actor] = highest
		}
		for _, slice := range group {
			for _, entry := range slice.Spec.Scores {
				if entry.UID == "" {
					continue
				}
				if current, seen := highest[entry.UID]; !seen || entry.Score > current {
					highest[entry.UID] = entry.Score
				}
			}
		}
	}

	total := make(Scores)
	for _, highest := range highestByActor {
		for uid, score := range highest {
			total[uid] = addSaturating(total[uid], score)
		}
	}
	if len(total) == 0 {
		return nil
	}
	return total
}

// addSaturating returns a+b clamped to the int32 range.
func addSaturating(a, b int32) int32 {
	sum := int64(a) + int64(b)
	switch {
	case sum > math.MaxInt32:
		return math.MaxInt32
	case sum < math.MinInt32:
		return math.MinInt32
	default:
		return int32(sum)
	}
}
