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
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"testing"
	"time"

	apps "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	v1 "k8s.io/api/core/v1"
	lifecyclev1alpha1 "k8s.io/api/lifecycle/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/wait"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	"k8s.io/client-go/informers"
	clientset "k8s.io/client-go/kubernetes"
	typedv1 "k8s.io/client-go/kubernetes/typed/core/v1"
	restclient "k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/component-helpers/apps/poddeletion"
	"k8s.io/ktesting"
	kubeapiservertesting "k8s.io/kubernetes/cmd/kube-apiserver/app/testing"
	kubecontrollermanagertesting "k8s.io/kubernetes/cmd/kube-controller-manager/app/testing"
	"k8s.io/kubernetes/pkg/controller/replicaset"
	"k8s.io/kubernetes/pkg/features"
	"k8s.io/kubernetes/test/integration/framework"
	"k8s.io/kubernetes/test/utils/kubeconfig"
	"k8s.io/utils/ptr"
)

const (
	preferenceActorA = "hpa.k8s.io"
	preferenceActorB = "autoscaler.example.com"

	preferenceFixturePods = 6
)

// scoreByPod maps a position in the name-sorted pod list to the score one actor
// published for that pod.
type scoreByPod map[int]int32

// actorFixture is one actor's whole object tree: one PodDeletionPreference and
// one PodDeletionPreferenceSlice per entry in slices.
type actorFixture struct {
	actor  string
	name   string
	slices []scoreByPod
}

// published is the score the actor publishes for each pod, the highest the actor
// gave that pod across its own slices.
func (f actorFixture) published() scoreByPod {
	out := scoreByPod{}
	for _, slice := range f.slices {
		for index, score := range slice {
			if current, seen := out[index]; !seen || score > current {
				out[index] = score
			}
		}
	}
	return out
}

func sumScores(all ...scoreByPod) scoreByPod {
	out := scoreByPod{}
	for _, one := range all {
		for index, score := range one {
			out[index] += score
		}
	}
	return out
}

// topScoring returns the positions of the n highest-scoring pods. It fails the
// test when the score at the cut is shared with the pod just below it, because
// such a fixture does not let the score decide the order.
func topScoring(t *testing.T, scores scoreByPod, podCount, n int) sets.Set[int] {
	t.Helper()
	order := make([]int, podCount)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return scores[order[a]] > scores[order[b]] })
	if n < podCount && scores[order[n-1]] == scores[order[n]] {
		t.Fatalf("fixture is ambiguous: positions %d and %d both score %d, so the score does not decide the cut",
			order[n-1], order[n], scores[order[n-1]])
	}
	return sets.New(order[:n]...)
}

// setupPreferenceAPIOnly starts an apiserver and returns a client for it without
// constructing a ReplicaSet controller. A caller that does not run the
// controller must use this, because the controller constructor starts workqueue
// goroutines that only ReplicaSetController.Run shuts down.
func setupPreferenceAPIOnly(t *testing.T, servePreferenceAPI bool) (context.Context, *restclient.Config, clientset.Interface) {
	t.Helper()
	tCtx := ktesting.Init(t)
	flags := framework.DefaultTestServerFlags()
	if utilfeature.DefaultFeatureGate.Enabled(features.GenericWorkload) {
		flags = append(flags, "--runtime-config=scheduling.k8s.io/v1beta1=true")
	}
	if servePreferenceAPI {
		flags = append(flags, "--runtime-config=lifecycle.k8s.io/v1alpha1=true")
	}
	server := kubeapiservertesting.StartTestServerOrDie(t, nil, flags, framework.SharedEtcd())

	config := restclient.CopyConfig(server.ClientConfig)
	clientSet, err := clientset.NewForConfig(config)
	if err != nil {
		t.Fatalf("Error in create clientset: %v", err)
	}
	tCtx.Cleanup(server.TearDownFn)
	return tCtx, config, clientSet
}

func setupWithDeletionPreference(t *testing.T, servePreferenceAPI bool) (context.Context, *replicaset.ReplicaSetController, informers.SharedInformerFactory, clientset.Interface) {
	t.Helper()
	tCtx, config, clientSet := setupPreferenceAPIOnly(t, servePreferenceAPI)
	informerFactory := informers.NewSharedInformerFactory(clientset.NewForConfigOrDie(restclient.AddUserAgent(config, "rs-informers")), 12*time.Hour)

	rm, err := replicaset.NewReplicaSetController(
		tCtx,
		informerFactory.Apps().V1().ReplicaSets(),
		informerFactory.Core().V1().Pods(),
		informerFactory.Scheduling().V1beta1().Workloads(),
		informerFactory.Scheduling().V1beta1().PodGroups(),
		informerFactory.Lifecycle().V1alpha1().PodDeletionPreferences(),
		informerFactory.Lifecycle().V1alpha1().PodDeletionPreferenceSlices(),
		clientset.NewForConfigOrDie(restclient.AddUserAgent(config, "replicaset-controller")),
		replicaset.BurstReplicas,
	)
	if err != nil {
		t.Fatalf("error creating ReplicaSet controller: %v", err)
	}
	return tCtx, rm, informerFactory, clientSet
}

// sortedPods lists the ReplicaSet's pods ordered by name, so a fixture can refer
// to a pod by a stable position.
func sortedPods(t *testing.T, podClient typedv1.PodInterface) []v1.Pod {
	t.Helper()
	pods := getPods(t, podClient, labelMap()).Items
	sort.Slice(pods, func(i, j int) bool { return pods[i].Name < pods[j].Name })
	return pods
}

func waitForPodCount(t *testing.T, podClient typedv1.PodInterface, want int) []v1.Pod {
	t.Helper()
	var pods []v1.Pod
	if err := wait.PollUntilContextTimeout(context.Background(), interval, timeout, true, func(context.Context) (bool, error) {
		pods = getPods(t, podClient, labelMap()).Items
		return len(pods) == want, nil
	}); err != nil {
		t.Fatalf("waiting for %d pods, have %d: %v", want, len(pods), err)
	}
	sort.Slice(pods, func(i, j int) bool { return pods[i].Name < pods[j].Name })
	return pods
}

func createActorTree(ctx context.Context, t *testing.T, c clientset.Interface, ns string, rs *apps.ReplicaSet, pods []v1.Pod, f actorFixture) {
	t.Helper()
	preference, err := c.LifecycleV1alpha1().PodDeletionPreferences(ns).Create(ctx, &lifecyclev1alpha1.PodDeletionPreference{
		ObjectMeta: metav1.ObjectMeta{Name: f.name},
		Spec: lifecyclev1alpha1.PodDeletionPreferenceSpec{
			Actor: f.actor,
			Target: lifecyclev1alpha1.PodDeletionPreferenceTarget{
				ControllerRef: &lifecyclev1alpha1.TargetReference{
					APIVersion: "apps/v1",
					Kind:       "ReplicaSet",
					Name:       rs.Name,
					UID:        rs.UID,
				},
			},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create preference %s: %v", f.name, err)
	}

	for i, slice := range f.slices {
		scores := make([]lifecyclev1alpha1.PodDeletionScore, 0, len(slice))
		for _, index := range sets.List(sets.KeySet(slice)) {
			scores = append(scores, lifecyclev1alpha1.PodDeletionScore{
				PodName: pods[index].Name,
				UID:     pods[index].UID,
				Score:   slice[index],
			})
		}
		_, err := c.LifecycleV1alpha1().PodDeletionPreferenceSlices(ns).Create(ctx, &lifecyclev1alpha1.PodDeletionPreferenceSlice{
			ObjectMeta: metav1.ObjectMeta{
				Name:   fmt.Sprintf("%s-%d", f.name, i),
				Labels: map[string]string{lifecyclev1alpha1.PodDeletionPreferenceNameLabelKey: preference.Name},
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion: lifecyclev1alpha1.SchemeGroupVersion.String(),
					Kind:       "PodDeletionPreference",
					Name:       preference.Name,
					UID:        preference.UID,
					Controller: ptr.To(true),
				}},
			},
			Spec: lifecyclev1alpha1.PodDeletionPreferenceSliceSpec{
				LastUpdateTime: ptr.To(metav1.Now()),
				Scores:         scores,
			},
		}, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("create slice %s-%d: %v", f.name, i, err)
		}
	}
}

// resolveFromCache resolves the preference objects held in the same informer
// caches the ReplicaSet controller reads. Polling this rather than the apiserver
// is what keeps a scale down from racing the watch delivery.
func resolveFromCache(t *testing.T, informerFactory informers.SharedInformerFactory, ns string, rs *apps.ReplicaSet) poddeletion.Scores {
	t.Helper()
	preferences, err := informerFactory.Lifecycle().V1alpha1().PodDeletionPreferences().Lister().PodDeletionPreferences(ns).List(labels.Everything())
	if err != nil {
		t.Fatalf("list preferences from cache: %v", err)
	}
	slices, err := informerFactory.Lifecycle().V1alpha1().PodDeletionPreferenceSlices().Lister().PodDeletionPreferenceSlices(ns).List(labels.Everything())
	if err != nil {
		t.Fatalf("list slices from cache: %v", err)
	}
	return poddeletion.ResolveScores("ReplicaSet", rs.UID, preferences, slices)
}

// waitForCachedScores blocks until the controller's caches resolve to want.
func waitForCachedScores(ctx context.Context, t *testing.T, informerFactory informers.SharedInformerFactory, ns string, rs *apps.ReplicaSet, pods []v1.Pod, want scoreByPod) {
	t.Helper()
	var got poddeletion.Scores
	err := wait.PollUntilContextTimeout(ctx, interval, timeout, true, func(context.Context) (bool, error) {
		got = resolveFromCache(t, informerFactory, ns, rs)
		if len(got) != len(want) {
			return false, nil
		}
		for index, score := range want {
			if got[pods[index].UID] != score {
				return false, nil
			}
		}
		return true, nil
	})
	if err != nil {
		t.Fatalf("waiting for the controller caches to resolve to %v, have %v: %v", want, got, err)
	}
}

// resolveFromAPIServer reads the preference objects back out of the apiserver and
// resolves them with the same library the controller uses.
func resolveFromAPIServer(ctx context.Context, t *testing.T, c clientset.Interface, ns string, rs *apps.ReplicaSet) poddeletion.Scores {
	t.Helper()
	preferenceList, err := c.LifecycleV1alpha1().PodDeletionPreferences(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list preferences: %v", err)
	}
	sliceList, err := c.LifecycleV1alpha1().PodDeletionPreferenceSlices(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list slices: %v", err)
	}
	preferences := make([]*lifecyclev1alpha1.PodDeletionPreference, 0, len(preferenceList.Items))
	for i := range preferenceList.Items {
		preferences = append(preferences, &preferenceList.Items[i])
	}
	slices := make([]*lifecyclev1alpha1.PodDeletionPreferenceSlice, 0, len(sliceList.Items))
	for i := range sliceList.Items {
		slices = append(slices, &sliceList.Items[i])
	}
	return poddeletion.ResolveScores("ReplicaSet", rs.UID, preferences, slices)
}

func podNames(pods []v1.Pod, positions sets.Set[int]) []string {
	out := make([]string, 0, positions.Len())
	for _, index := range sets.List(positions) {
		out = append(out, pods[index].Name)
	}
	return out
}

func survivingPositions(t *testing.T, before, after []v1.Pod) sets.Set[int] {
	t.Helper()
	remaining := sets.New[types.UID]()
	for _, pod := range after {
		remaining.Insert(pod.UID)
	}
	out := sets.New[int]()
	for i, pod := range before {
		if remaining.Has(pod.UID) {
			out.Insert(i)
		}
	}
	return out
}

// restartCounts gives today's sort a definite answer that the scores disagree
// with. Restarts are tier 8 and the score is tier 5, so with the gate on the
// score decides and with the gate off the restarts do.
var preferenceFixtureRestarts = map[int]int32{1: 5, 3: 4}

func applyRestartCounts(t *testing.T, podClient typedv1.PodInterface, pods []v1.Pod) {
	t.Helper()
	for i := range pods {
		restarts := preferenceFixtureRestarts[i]
		updatePodStatus(t, podClient, pods[i].Name, func(pod *v1.Pod) {
			pod.Status.ContainerStatuses = []v1.ContainerStatus{{RestartCount: restarts}}
		})
	}
}

// TestPodDeletionPreferenceMultiActor is story 4c: two actors scoring the same
// ReplicaSet through separate object trees both count, and neither erases the
// other. The fixture is built so the summed order differs from the order either
// actor's scores alone would produce.
var fixtureA = actorFixture{
	actor: preferenceActorA,
	name:  "actor-a",
	slices: []scoreByPod{
		{0: 500, 2: 300},
		{0: 200, 3: 400},
	},
}

var fixtureB = actorFixture{
	actor: preferenceActorB,
	name:  "actor-b",
	slices: []scoreByPod{
		{1: 450, 2: 300},
	},
}

func TestPodDeletionPreferenceMultiActor(t *testing.T) {
	aAlone := fixtureA.published()
	bAlone := fixtureB.published()
	summed := sumScores(aAlone, bAlone)

	t.Run("aggregation-across-independent-writers", func(t *testing.T) {
		featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.PodDeletionPreference, true)
		tCtx, rm, informerFactory, c := setupWithDeletionPreference(t, true)
		ns := framework.CreateNamespaceOrDie(c, "rs-pdp-aggregate", t)
		defer framework.DeleteNamespaceOrDie(c, ns, t)
		stopControllers := runControllerAndInformers(t, rm, informerFactory, 0)
		defer stopControllers()

		rs := newRS("rs", ns.Name, preferenceFixturePods)
		created, _ := createRSsPods(t, c, []*apps.ReplicaSet{rs}, []*v1.Pod{})
		rs = created[0]
		waitRSStable(t, c, rs)

		podClient := c.CoreV1().Pods(ns.Name)
		pods := waitForPodCount(t, podClient, preferenceFixturePods)
		applyRestartCounts(t, podClient, pods)

		createActorTree(tCtx, t, c, ns.Name, rs, pods, fixtureA)
		createActorTree(tCtx, t, c, ns.Name, rs, pods, fixtureB)

		preferences, err := c.LifecycleV1alpha1().PodDeletionPreferences(ns.Name).List(tCtx, metav1.ListOptions{})
		if err != nil {
			t.Fatalf("list preferences: %v", err)
		}
		if len(preferences.Items) != 2 {
			t.Fatalf("len(preferences) = %d, want 2", len(preferences.Items))
		}
		slices, err := c.LifecycleV1alpha1().PodDeletionPreferenceSlices(ns.Name).List(tCtx, metav1.ListOptions{})
		if err != nil {
			t.Fatalf("list slices: %v", err)
		}
		if len(slices.Items) != 3 {
			t.Fatalf("len(slices) = %d, want 3", len(slices.Items))
		}

		resolved := resolveFromAPIServer(tCtx, t, c, ns.Name, rs)
		for index, want := range summed {
			if got := resolved[pods[index].UID]; got != want {
				t.Errorf("resolved score for %s (position %d) = %d, want %d", pods[index].Name, index, got, want)
			}
		}
		if len(resolved) != len(summed) {
			t.Errorf("len(resolved) = %d, want %d", len(resolved), len(summed))
		}

		const deleteCount = 2
		wantDeleted := topScoring(t, summed, preferenceFixturePods, deleteCount)
		deletedUnderAAlone := topScoring(t, aAlone, preferenceFixturePods, deleteCount)
		deletedUnderBAlone := topScoring(t, bAlone, preferenceFixturePods, deleteCount)
		if wantDeleted.Equal(deletedUnderAAlone) || wantDeleted.Equal(deletedUnderBAlone) {
			t.Fatalf("fixture proves nothing about aggregation: summed cut %v, actor A alone %v, actor B alone %v",
				sets.List(wantDeleted), sets.List(deletedUnderAAlone), sets.List(deletedUnderBAlone))
		}
		t.Logf("summed cut deletes %v; actor A alone would delete %v; actor B alone would delete %v",
			podNames(pods, wantDeleted), podNames(pods, deletedUnderAAlone), podNames(pods, deletedUnderBAlone))

		waitForCachedScores(tCtx, t, informerFactory, ns.Name, rs, pods, summed)

		rsClient := c.AppsV1().ReplicaSets(ns.Name)
		updateRS(t, rsClient, rs.Name, func(rs *apps.ReplicaSet) {
			rs.Spec.Replicas = ptr.To[int32](preferenceFixturePods - deleteCount)
		})
		after := waitForPodCount(t, podClient, preferenceFixturePods-deleteCount)

		survivors := survivingPositions(t, pods, after)
		wantSurvivors := sets.New[int]()
		for i := range preferenceFixturePods {
			if !wantDeleted.Has(i) {
				wantSurvivors.Insert(i)
			}
		}
		if !survivors.Equal(wantSurvivors) {
			t.Errorf("surviving positions = %v (%v), want %v (%v)",
				sets.List(survivors), podNames(pods, survivors), sets.List(wantSurvivors), podNames(pods, wantSurvivors))
		}
	})

	t.Run("non-interference-when-one-actor-tree-goes-away", func(t *testing.T) {
		featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.PodDeletionPreference, true)
		tCtx, rm, informerFactory, c := setupWithDeletionPreference(t, true)
		ns := framework.CreateNamespaceOrDie(c, "rs-pdp-noninterference", t)
		defer framework.DeleteNamespaceOrDie(c, ns, t)
		stopControllers := runControllerAndInformers(t, rm, informerFactory, 0)
		defer stopControllers()

		rs := newRS("rs", ns.Name, preferenceFixturePods)
		created, _ := createRSsPods(t, c, []*apps.ReplicaSet{rs}, []*v1.Pod{})
		rs = created[0]
		waitRSStable(t, c, rs)

		podClient := c.CoreV1().Pods(ns.Name)
		pods := waitForPodCount(t, podClient, preferenceFixturePods)
		applyRestartCounts(t, podClient, pods)

		createActorTree(tCtx, t, c, ns.Name, rs, pods, fixtureA)
		createActorTree(tCtx, t, c, ns.Name, rs, pods, fixtureB)

		waitForCachedScores(tCtx, t, informerFactory, ns.Name, rs, pods, summed)

		preferenceClient := c.LifecycleV1alpha1().PodDeletionPreferences(ns.Name)
		sliceClient := c.LifecycleV1alpha1().PodDeletionPreferenceSlices(ns.Name)

		keptBefore, err := preferenceClient.Get(tCtx, fixtureA.name, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get kept preference: %v", err)
		}
		keptSlicesBefore := make(map[string]string)
		for i := range fixtureA.slices {
			name := fmt.Sprintf("%s-%d", fixtureA.name, i)
			slice, err := sliceClient.Get(tCtx, name, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get kept slice %s: %v", name, err)
			}
			keptSlicesBefore[name] = slice.ResourceVersion
		}

		for i := range fixtureB.slices {
			name := fmt.Sprintf("%s-%d", fixtureB.name, i)
			if err := sliceClient.Delete(tCtx, name, metav1.DeleteOptions{}); err != nil {
				t.Fatalf("delete slice %s: %v", name, err)
			}
		}
		if err := preferenceClient.Delete(tCtx, fixtureB.name, metav1.DeleteOptions{}); err != nil {
			t.Fatalf("delete preference %s: %v", fixtureB.name, err)
		}

		keptAfter, err := preferenceClient.Get(tCtx, fixtureA.name, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get kept preference after: %v", err)
		}
		if keptAfter.UID != keptBefore.UID || keptAfter.ResourceVersion != keptBefore.ResourceVersion {
			t.Errorf("kept preference changed: uid %s/%s, resourceVersion %s/%s",
				keptBefore.UID, keptAfter.UID, keptBefore.ResourceVersion, keptAfter.ResourceVersion)
		}
		for name, wantRV := range keptSlicesBefore {
			slice, err := sliceClient.Get(tCtx, name, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get kept slice %s after: %v", name, err)
			}
			if slice.ResourceVersion != wantRV {
				t.Errorf("kept slice %s resourceVersion = %s, want %s", name, slice.ResourceVersion, wantRV)
			}
		}

		waitForCachedScores(tCtx, t, informerFactory, ns.Name, rs, pods, aAlone)

		const deleteCount = 1
		wantDeleted := topScoring(t, aAlone, preferenceFixturePods, deleteCount)
		staleSumDeleted := topScoring(t, summed, preferenceFixturePods, deleteCount)
		if wantDeleted.Equal(staleSumDeleted) {
			t.Fatalf("fixture proves nothing about non-interference: actor A alone cuts %v, the stale sum cuts the same",
				sets.List(wantDeleted))
		}
		t.Logf("with actor B gone the cut deletes %v; the stale sum would have deleted %v",
			podNames(pods, wantDeleted), podNames(pods, staleSumDeleted))

		rsClient := c.AppsV1().ReplicaSets(ns.Name)
		updateRS(t, rsClient, rs.Name, func(rs *apps.ReplicaSet) {
			rs.Spec.Replicas = ptr.To[int32](preferenceFixturePods - deleteCount)
		})
		after := waitForPodCount(t, podClient, preferenceFixturePods-deleteCount)

		survivors := survivingPositions(t, pods, after)
		for index := range wantDeleted {
			if survivors.Has(index) {
				t.Errorf("position %d (%s) survived, want it deleted by actor A's score alone", index, pods[index].Name)
			}
		}
		for index := range staleSumDeleted {
			if wantDeleted.Has(index) {
				continue
			}
			if !survivors.Has(index) {
				t.Errorf("position %d (%s) was deleted, which only the stale cross-actor sum explains", index, pods[index].Name)
			}
		}
	})

	t.Run("gate-off-with-objects-present", func(t *testing.T) {
		tCtx, rm, informerFactory, c := setupWithDeletionPreferenceGateOn(t)
		ns := framework.CreateNamespaceOrDie(c, "rs-pdp-gate-off", t)
		defer framework.DeleteNamespaceOrDie(c, ns, t)
		stopControllers := runControllerAndInformers(t, rm, informerFactory, 0)
		defer stopControllers()

		rs := newRS("rs", ns.Name, preferenceFixturePods)
		created, _ := createRSsPods(t, c, []*apps.ReplicaSet{rs}, []*v1.Pod{})
		rs = created[0]
		waitRSStable(t, c, rs)

		podClient := c.CoreV1().Pods(ns.Name)
		pods := waitForPodCount(t, podClient, preferenceFixturePods)
		applyRestartCounts(t, podClient, pods)

		createActorTree(tCtx, t, c, ns.Name, rs, pods, fixtureA)
		createActorTree(tCtx, t, c, ns.Name, rs, pods, fixtureB)

		waitForCachedScores(tCtx, t, informerFactory, ns.Name, rs, pods, summed)

		featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.PodDeletionPreference, false)

		const deleteCount = 2
		scoreWouldDelete := topScoring(t, summed, preferenceFixturePods, deleteCount)
		restartsDelete := topScoring(t, scoreByPod(preferenceFixtureRestarts), preferenceFixturePods, deleteCount)
		if scoreWouldDelete.Equal(restartsDelete) {
			t.Fatalf("negative control proves nothing: the score cut %v equals the restart-count cut", sets.List(scoreWouldDelete))
		}

		rsClient := c.AppsV1().ReplicaSets(ns.Name)
		updateRS(t, rsClient, rs.Name, func(rs *apps.ReplicaSet) {
			rs.Spec.Replicas = ptr.To[int32](preferenceFixturePods - deleteCount)
		})
		after := waitForPodCount(t, podClient, preferenceFixturePods-deleteCount)

		survivors := survivingPositions(t, pods, after)
		wantSurvivors := sets.New[int]()
		for i := range preferenceFixturePods {
			if !restartsDelete.Has(i) {
				wantSurvivors.Insert(i)
			}
		}
		if !survivors.Equal(wantSurvivors) {
			t.Errorf("surviving positions = %v (%v), want %v (%v): with the gate off the restart-count tier decides",
				sets.List(survivors), podNames(pods, survivors), sets.List(wantSurvivors), podNames(pods, wantSurvivors))
		}
	})
}

// setupWithDeletionPreferenceGateOn turns the gate on for the whole subtest and
// returns the same handles setupWithDeletionPreference does. A caller that wants
// the gate off for part of the subtest calls SetFeatureGateDuringTest again.
func setupWithDeletionPreferenceGateOn(t *testing.T) (context.Context, *replicaset.ReplicaSetController, informers.SharedInformerFactory, clientset.Interface) {
	t.Helper()
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.PodDeletionPreference, true)
	return setupWithDeletionPreference(t, true)
}

// TestPodDeletionPreferenceGateOffUnregistersResource pins the informer side of
// the gate-off case: with the gate off the apiserver does not serve the group at
// all, so a consumer's informer has nothing to watch.
func TestPodDeletionPreferenceGateOffUnregistersResource(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.PodDeletionPreference, false)
	_, _, c := setupPreferenceAPIOnly(t, false)
	ns := framework.CreateNamespaceOrDie(c, "rs-pdp-unregistered", t)
	defer framework.DeleteNamespaceOrDie(c, ns, t)

	_, err := c.LifecycleV1alpha1().PodDeletionPreferences(ns.Name).List(context.Background(), metav1.ListOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatalf("list preferences with the gate off: got %v, want NotFound", err)
	}
}

// TestPodDeletionPreferenceGateOnWithoutRuntimeConfig records what happens when
// the gate is on but lifecycle.k8s.io/v1alpha1 is not served: the preference
// informer never syncs, so the ReplicaSet controller blocks in cache sync and
// creates no pods at all.
func TestPodDeletionPreferenceGateOnWithoutRuntimeConfig(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.PodDeletionPreference, true)
	tCtx, rm, informerFactory, c := setupWithDeletionPreference(t, false)
	ns := framework.CreateNamespaceOrDie(c, "rs-pdp-no-runtime-config", t)
	defer framework.DeleteNamespaceOrDie(c, ns, t)

	ctx, cancel := context.WithCancel(tCtx)
	defer cancel()
	informerFactory.Start(ctx.Done())
	go rm.Run(ctx, 1)

	rs := newRS("rs", ns.Name, 2)
	if _, err := c.AppsV1().ReplicaSets(ns.Name).Create(ctx, rs, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create rs: %v", err)
	}

	podClient := c.CoreV1().Pods(ns.Name)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if n := len(getPods(t, podClient, labelMap()).Items); n != 0 {
			t.Fatalf("pods = %d, want 0: the controller is not expected to get past cache sync", n)
		}
		time.Sleep(time.Second)
	}
	if synced := informerFactory.Lifecycle().V1alpha1().PodDeletionPreferences().Informer().HasSynced(); synced {
		t.Errorf("preference informer HasSynced = true, want false: the group is not served")
	}
}

// writeKubeConfig renders a rest config to a kubeconfig file, the only form the
// kube-controller-manager accepts.
func writeKubeConfig(t *testing.T, restConfig *restclient.Config) string {
	t.Helper()
	clientConfig := kubeconfig.CreateKubeConfig(restConfig)
	path := filepath.Join(t.TempDir(), "kubeconfig.yaml")
	if err := clientcmd.WriteToFile(*clientConfig, path); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestPodDeletionPreferenceKCMPath is R3b. It runs the real
// kube-controller-manager, so the feature gate goes through real KCM flag
// parsing and the ReplicaSet controller authenticates as its own service
// account, which is the only rung where the bootstrap RBAC rules are live.
func TestPodDeletionPreferenceKCMPath(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.PodDeletionPreference, true)
	tCtx := ktesting.Init(t)

	apiServerFlags := append(framework.DefaultTestServerFlags(),
		"--authorization-mode=RBAC",
		"--runtime-config=lifecycle.k8s.io/v1alpha1=true",
	)
	server := kubeapiservertesting.StartTestServerOrDie(t, nil, apiServerFlags, framework.SharedEtcd())
	t.Cleanup(server.TearDownFn)

	kcm := kubecontrollermanagertesting.StartTestServerOrDie(t, tCtx, []string{
		"--kubeconfig=" + writeKubeConfig(t, server.ClientConfig),
		"--controllers=replicaset",
		"--use-service-account-credentials=true",
		"--leader-elect=false",
		"--feature-gates=PodDeletionPreference=true",
	})
	t.Cleanup(kcm.TearDownFn)

	c, err := clientset.NewForConfig(server.ClientConfig)
	if err != nil {
		t.Fatalf("create clientset: %v", err)
	}
	ns := framework.CreateNamespaceOrDie(c, "rs-pdp-kcm", t)
	defer framework.DeleteNamespaceOrDie(c, ns, t)

	rs := newRS("rs", ns.Name, preferenceFixturePods)
	createdRS, err := c.AppsV1().ReplicaSets(ns.Name).Create(tCtx, rs, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create rs: %v", err)
	}
	rs = createdRS

	podClient := c.CoreV1().Pods(ns.Name)
	pods := waitForPodCount(t, podClient, preferenceFixturePods)

	applyRestartCounts(t, podClient, pods)
	createActorTree(tCtx, t, c, ns.Name, rs, pods, fixtureA)
	createActorTree(tCtx, t, c, ns.Name, rs, pods, fixtureB)

	summed := sumScores(fixtureA.published(), fixtureB.published())
	if err := wait.PollUntilContextTimeout(tCtx, interval, timeout, true, func(ctx context.Context) (bool, error) {
		return len(resolveFromAPIServer(ctx, t, c, ns.Name, rs)) == len(summed), nil
	}); err != nil {
		t.Fatalf("waiting for both actors' scores to land in the apiserver: %v", err)
	}
	time.Sleep(2 * time.Second)

	const deleteCount = 2
	wantDeleted := topScoring(t, summed, preferenceFixturePods, deleteCount)
	restartsDelete := topScoring(t, scoreByPod(preferenceFixtureRestarts), preferenceFixturePods, deleteCount)
	if wantDeleted.Equal(restartsDelete) {
		t.Fatalf("fixture proves nothing: the score cut %v equals the restart-count cut", sets.List(wantDeleted))
	}

	rsClient := c.AppsV1().ReplicaSets(ns.Name)
	updateRS(t, rsClient, rs.Name, func(rs *apps.ReplicaSet) {
		rs.Spec.Replicas = ptr.To[int32](preferenceFixturePods - deleteCount)
	})
	after := waitForPodCount(t, podClient, preferenceFixturePods-deleteCount)

	survivors := survivingPositions(t, pods, after)
	wantSurvivors := sets.New[int]()
	for i := range preferenceFixturePods {
		if !wantDeleted.Has(i) {
			wantSurvivors.Insert(i)
		}
	}
	if !survivors.Equal(wantSurvivors) {
		t.Errorf("surviving positions = %v (%v), want %v (%v)",
			sets.List(survivors), podNames(pods, survivors), sets.List(wantSurvivors), podNames(pods, wantSurvivors))
	}
}

const (
	replicaSetControllerRole    = "system:controller:replicaset-controller"
	replicaSetControllerSubject = "system:serviceaccount:kube-system:replicaset-controller"
)

// reviewControllerAccess asks the apiserver whether the ReplicaSet controller's
// own service account may perform verb on resource in the lifecycle API group.
func reviewControllerAccess(ctx context.Context, t *testing.T, c clientset.Interface, verb, resource string) (bool, string) {
	t.Helper()
	review, err := c.AuthorizationV1().SubjectAccessReviews().Create(ctx, &authorizationv1.SubjectAccessReview{
		Spec: authorizationv1.SubjectAccessReviewSpec{
			User: replicaSetControllerSubject,
			Groups: []string{
				"system:authenticated",
				"system:serviceaccounts",
				"system:serviceaccounts:kube-system",
			},
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Verb:     verb,
				Group:    lifecyclev1alpha1.GroupName,
				Resource: resource,
			},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create SubjectAccessReview for %s %s: %v", verb, resource, err)
	}
	return review.Status.Allowed, review.Status.Reason
}

// TestPodDeletionPreferenceControllerRBAC asserts that the bootstrap cluster
// role authorizes the ReplicaSet controller's own service account to read the
// preference inputs, and that it grants nothing the rule does not name. It asks
// the live RBAC authorizer rather than inferring the answer from a controller
// that completes its work, because the kube-controller-manager test server has
// no service account signing key and so never presents that identity.
func TestPodDeletionPreferenceControllerRBAC(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.PodDeletionPreference, true)
	tCtx := ktesting.Init(t)

	apiServerFlags := append(framework.DefaultTestServerFlags(),
		"--authorization-mode=RBAC",
		"--runtime-config=lifecycle.k8s.io/v1alpha1=true",
	)
	server := kubeapiservertesting.StartTestServerOrDie(t, nil, apiServerFlags, framework.SharedEtcd())
	t.Cleanup(server.TearDownFn)

	c, err := clientset.NewForConfig(server.ClientConfig)
	if err != nil {
		t.Fatalf("create clientset: %v", err)
	}

	if err := wait.PollUntilContextTimeout(tCtx, interval, timeout, true, func(ctx context.Context) (bool, error) {
		_, err := c.RbacV1().ClusterRoles().Get(ctx, replicaSetControllerRole, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return err == nil, err
	}); err != nil {
		t.Fatalf("waiting for the bootstrap cluster role %s: %v", replicaSetControllerRole, err)
	}

	for _, resource := range []string{"poddeletionpreferences", "poddeletionpreferenceslices"} {
		for _, verb := range []string{"get", "list", "watch"} {
			allowed, reason := reviewControllerAccess(tCtx, t, c, verb, resource)
			if !allowed {
				t.Errorf("%s %s.%s as %s: allowed=false reason=%q, want allowed=true",
					verb, resource, lifecyclev1alpha1.GroupName, replicaSetControllerSubject, reason)
			}
		}
		for _, verb := range []string{"create", "update", "delete"} {
			allowed, reason := reviewControllerAccess(tCtx, t, c, verb, resource)
			if allowed {
				t.Errorf("%s %s.%s as %s: allowed=true reason=%q, want allowed=false",
					verb, resource, lifecyclev1alpha1.GroupName, replicaSetControllerSubject, reason)
			}
		}
	}
}
