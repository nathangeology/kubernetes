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

package poddeletion

import (
	"math"
	"reflect"
	"testing"

	lifecyclev1alpha1 "k8s.io/api/lifecycle/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

const (
	testNamespace = "ns1"
	targetKind    = "ReplicaSet"
	actorA        = "a.example.com"
	actorB        = "b.example.com"
)

var (
	targetUID = types.UID("11111111-1111-1111-1111-111111111111")
	otherUID  = types.UID("22222222-2222-2222-2222-222222222222")
	pod1UID   = types.UID("aaaaaaaa-0000-0000-0000-000000000001")
	pod2UID   = types.UID("aaaaaaaa-0000-0000-0000-000000000002")
	pod3UID   = types.UID("aaaaaaaa-0000-0000-0000-000000000003")
)

func preference(namespace, name, actor string, ref *lifecyclev1alpha1.TargetReference) *lifecyclev1alpha1.PodDeletionPreference {
	return &lifecyclev1alpha1.PodDeletionPreference{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec: lifecyclev1alpha1.PodDeletionPreferenceSpec{
			Actor:  actor,
			Target: lifecyclev1alpha1.PodDeletionPreferenceTarget{ControllerRef: ref},
		},
	}
}

func controllerRef(kind string, uid types.UID) *lifecyclev1alpha1.TargetReference {
	return &lifecyclev1alpha1.TargetReference{
		APIVersion: "apps/v1",
		Kind:       kind,
		Name:       "rs-1",
		UID:        uid,
	}
}

func prefSlice(namespace, name, parent string, scores ...lifecyclev1alpha1.PodDeletionScore) *lifecyclev1alpha1.PodDeletionPreferenceSlice {
	s := &lifecyclev1alpha1.PodDeletionPreferenceSlice{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       lifecyclev1alpha1.PodDeletionPreferenceSliceSpec{Scores: scores},
	}
	if parent != "" {
		s.Labels = map[string]string{lifecyclev1alpha1.PodDeletionPreferenceNameLabelKey: parent}
	}
	return s
}

func score(podName string, uid types.UID, value int32) lifecyclev1alpha1.PodDeletionScore {
	return lifecyclev1alpha1.PodDeletionScore{PodName: podName, UID: uid, Score: value}
}

func TestResolveScores(t *testing.T) {
	testCases := []struct {
		name        string
		preferences []*lifecyclev1alpha1.PodDeletionPreference
		slices      []*lifecyclev1alpha1.PodDeletionPreferenceSlice
		want        Scores
	}{
		{
			name: "nil inputs",
		},
		{
			name:        "empty inputs",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{},
			slices:      []*lifecyclev1alpha1.PodDeletionPreferenceSlice{},
		},
		{
			name: "preference without slices",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
			},
		},
		{
			name: "slices without preference",
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a", score("pod-1", pod1UID, 100)),
			},
		},
		{
			name: "single actor single slice",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a",
					score("pod-1", pod1UID, 100),
					score("pod-2", pod2UID, 80),
				),
			},
			want: Scores{pod1UID: 100, pod2UID: 80},
		},
		{
			name: "single actor two slices same pod keeps the higher score",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a", score("pod-1", pod1UID, 10)),
				prefSlice(testNamespace, "pref-a-1", "pref-a", score("pod-1", pod1UID, 900)),
			},
			want: Scores{pod1UID: 900},
		},
		{
			name: "single actor two slices higher score read first still keeps the higher score",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a", score("pod-1", pod1UID, 900)),
				prefSlice(testNamespace, "pref-a-1", "pref-a", score("pod-1", pod1UID, 10)),
			},
			want: Scores{pod1UID: 900},
		},
		{
			name: "single actor two slices disjoint pods",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a", score("pod-1", pod1UID, 100)),
				prefSlice(testNamespace, "pref-a-1", "pref-a", score("pod-2", pod2UID, 80)),
			},
			want: Scores{pod1UID: 100, pod2UID: 80},
		},
		{
			name: "defensive: duplicate uid inside one slice keeps the higher score",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a",
					score("pod-1", pod1UID, 7),
					score("pod-1", pod1UID, 70),
					score("pod-1", pod1UID, 5),
				),
			},
			want: Scores{pod1UID: 70},
		},
		{
			name: "two actors agreeing on one pod sum",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
				preference(testNamespace, "pref-b", actorB, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a", score("pod-1", pod1UID, 100)),
				prefSlice(testNamespace, "pref-b-0", "pref-b", score("pod-1", pod1UID, 80)),
			},
			want: Scores{pod1UID: 180},
		},
		{
			name: "two actors disagreeing sum per pod",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
				preference(testNamespace, "pref-b", actorB, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a",
					score("pod-1", pod1UID, 1000),
					score("pod-2", pod2UID, 1),
				),
				prefSlice(testNamespace, "pref-b-0", "pref-b",
					score("pod-1", pod1UID, 1),
					score("pod-2", pod2UID, 500),
				),
			},
			want: Scores{pod1UID: 1001, pod2UID: 501},
		},
		{
			name: "pod scored by one actor and absent from the other",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
				preference(testNamespace, "pref-b", actorB, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a",
					score("pod-1", pod1UID, 100),
					score("pod-2", pod2UID, 300),
				),
				prefSlice(testNamespace, "pref-b-0", "pref-b", score("pod-1", pod1UID, 100)),
			},
			want: Scores{pod1UID: 200, pod2UID: 300},
		},
		{
			name: "two preferences sharing one actor merge as a single actor",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
				preference(testNamespace, "pref-a-again", actorA, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a", score("pod-1", pod1UID, 100)),
				prefSlice(testNamespace, "pref-a-again-0", "pref-a-again", score("pod-1", pod1UID, 80)),
			},
			want: Scores{pod1UID: 100},
		},
		{
			name: "preference targeting another controller uid is ignored",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, otherUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a", score("pod-1", pod1UID, 100)),
			},
		},
		{
			name: "preference targeting another kind is ignored",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef("StatefulSet", targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a", score("pod-1", pod1UID, 100)),
			},
		},
		{
			name: "preference without a controller reference is ignored",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, nil),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a", score("pod-1", pod1UID, 100)),
			},
		},
		{
			name: "matching and non-matching preferences together",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
				preference(testNamespace, "pref-b", actorB, controllerRef(targetKind, otherUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a", score("pod-1", pod1UID, 100)),
				prefSlice(testNamespace, "pref-b-0", "pref-b", score("pod-3", pod3UID, 1000)),
			},
			want: Scores{pod1UID: 100},
		},
		{
			name: "slice without the parent label is ignored",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "", score("pod-1", pod1UID, 100)),
			},
		},
		{
			name: "slice naming an unknown parent is ignored",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-z-0", "pref-z", score("pod-1", pod1UID, 100)),
			},
		},
		{
			name: "slice in another namespace than its parent is ignored",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice("ns2", "pref-a-0", "pref-a", score("pod-1", pod1UID, 100)),
			},
		},
		{
			name: "entry without a uid is ignored",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a",
					score("pod-1", "", 100),
					score("pod-2", pod2UID, 80),
				),
			},
			want: Scores{pod2UID: 80},
		},
		{
			name: "nil preference and nil slice entries are skipped",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				nil,
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				nil,
				prefSlice(testNamespace, "pref-a-0", "pref-a", score("pod-1", pod1UID, 100)),
			},
			want: Scores{pod1UID: 100},
		},
		{
			name: "slice with no scores",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a"),
			},
		},
		{
			name: "sum across actors saturates at the int32 maximum",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
				preference(testNamespace, "pref-b", actorB, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a", score("pod-1", pod1UID, math.MaxInt32)),
				prefSlice(testNamespace, "pref-b-0", "pref-b", score("pod-1", pod1UID, math.MaxInt32)),
			},
			want: Scores{pod1UID: math.MaxInt32},
		},
		{
			name: "sum across actors saturates at the int32 minimum",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
				preference(testNamespace, "pref-b", actorB, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a", score("pod-1", pod1UID, math.MinInt32)),
				prefSlice(testNamespace, "pref-b-0", "pref-b", score("pod-1", pod1UID, math.MinInt32)),
			},
			want: Scores{pod1UID: math.MinInt32},
		},
		{
			name: "score bounds are carried through unchanged",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{
				preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
			},
			slices: []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
				prefSlice(testNamespace, "pref-a-0", "pref-a",
					score("pod-1", pod1UID, 1),
					score("pod-2", pod2UID, 1000),
				),
			},
			want: Scores{pod1UID: 1, pod2UID: 1000},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveScores(targetKind, targetUID, tc.preferences, tc.slices)
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ResolveScores() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestResolveScoresIsDeterministic(t *testing.T) {
	preferences := []*lifecyclev1alpha1.PodDeletionPreference{
		preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
		preference(testNamespace, "pref-b", actorB, controllerRef(targetKind, targetUID)),
		preference(testNamespace, "pref-c", actorA, controllerRef(targetKind, otherUID)),
	}
	slices := []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
		prefSlice(testNamespace, "pref-a-0", "pref-a", score("pod-1", pod1UID, 10), score("pod-2", pod2UID, 300)),
		prefSlice(testNamespace, "pref-a-1", "pref-a", score("pod-1", pod1UID, 900), score("pod-3", pod3UID, 7)),
		prefSlice(testNamespace, "pref-b-0", "pref-b", score("pod-1", pod1UID, 100), score("pod-2", pod2UID, 300)),
		prefSlice(testNamespace, "pref-c-0", "pref-c", score("pod-1", pod1UID, 1000)),
	}
	want := Scores{pod1UID: 1000, pod2UID: 600, pod3UID: 7}

	permutations := []struct {
		name        string
		preferences []*lifecyclev1alpha1.PodDeletionPreference
		slices      []*lifecyclev1alpha1.PodDeletionPreferenceSlice
	}{
		{
			name:        "input order",
			preferences: preferences,
			slices:      slices,
		},
		{
			name:        "preferences reversed",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{preferences[2], preferences[1], preferences[0]},
			slices:      slices,
		},
		{
			name:        "slices reversed",
			preferences: preferences,
			slices:      []*lifecyclev1alpha1.PodDeletionPreferenceSlice{slices[3], slices[2], slices[1], slices[0]},
		},
		{
			name:        "both reversed",
			preferences: []*lifecyclev1alpha1.PodDeletionPreference{preferences[2], preferences[1], preferences[0]},
			slices:      []*lifecyclev1alpha1.PodDeletionPreferenceSlice{slices[3], slices[2], slices[1], slices[0]},
		},
		{
			name:        "slices interleaved by actor",
			preferences: preferences,
			slices:      []*lifecyclev1alpha1.PodDeletionPreferenceSlice{slices[2], slices[0], slices[3], slices[1]},
		},
	}

	for _, permutation := range permutations {
		t.Run(permutation.name, func(t *testing.T) {
			for i := 0; i < 16; i++ {
				got := ResolveScores(targetKind, targetUID, permutation.preferences, permutation.slices)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("ResolveScores() = %v, want %v", got, want)
				}
			}
		})
	}
}

func TestResolveScoresDoesNotMutateInputs(t *testing.T) {
	preferences := []*lifecyclev1alpha1.PodDeletionPreference{
		preference(testNamespace, "pref-a", actorA, controllerRef(targetKind, targetUID)),
	}
	slices := []*lifecyclev1alpha1.PodDeletionPreferenceSlice{
		prefSlice(testNamespace, "pref-a-0", "pref-a",
			score("pod-1", pod1UID, 100),
			score("pod-2", pod2UID, 80),
		),
	}
	wantPreferences := preferences[0].DeepCopy()
	wantSlices := slices[0].DeepCopy()

	ResolveScores(targetKind, targetUID, preferences, slices)

	if !reflect.DeepEqual(preferences[0], wantPreferences) {
		t.Errorf("preference mutated: got %v, want %v", preferences[0], wantPreferences)
	}
	if !reflect.DeepEqual(slices[0], wantSlices) {
		t.Errorf("slice mutated: got %v, want %v", slices[0], wantSlices)
	}
}
