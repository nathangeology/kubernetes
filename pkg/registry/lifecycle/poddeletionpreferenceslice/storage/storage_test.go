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

package storage

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/authentication/user"
	genericapirequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/generic"
	genericregistrytest "k8s.io/apiserver/pkg/registry/generic/testing"
	etcd3testing "k8s.io/apiserver/pkg/storage/etcd3/testing"
	"k8s.io/kubernetes/pkg/apis/lifecycle"
	"k8s.io/kubernetes/pkg/registry/registrytest"
)

const validUID = "f27eb9ee-c41a-4afd-96a1-a80b4675a8c7"

func newStorage(t *testing.T) (*REST, *etcd3testing.EtcdTestServer) {
	etcdStorage, server := registrytest.NewEtcdStorageForResource(t, lifecycle.SchemeGroupVersion.WithResource("poddeletionpreferenceslices").GroupResource())
	restOptions := generic.RESTOptions{
		StorageConfig:           etcdStorage,
		Decorator:               generic.UndecoratedStorage,
		DeleteCollectionWorkers: 1,
		ResourcePrefix:          "poddeletionpreferenceslices",
	}

	storage, err := NewREST(restOptions)
	if err != nil {
		t.Fatalf("unexpected error from REST storage: %v", err)
	}
	return storage, server
}

func tester(t *testing.T, storage *REST) *genericregistrytest.Tester {
	test := genericregistrytest.New(t, storage.Store)
	test.SetRequestInfo(&genericapirequest.RequestInfo{
		APIGroup:   "lifecycle.k8s.io",
		APIVersion: "v1alpha1",
		Resource:   "poddeletionpreferenceslices",
	})
	test.SetUserInfo(&user.DefaultInfo{Name: "test"})
	return test
}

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

func TestCreate(t *testing.T) {
	storage, server := newStorage(t)
	defer server.Terminate(t)
	defer storage.Store.DestroyFunc()
	test := tester(t, storage)
	validSlice := newValidPodDeletionPreferenceSlice()
	validSlice.ObjectMeta = metav1.ObjectMeta{}

	invalidSlice := newValidPodDeletionPreferenceSlice()
	invalidSlice.ObjectMeta = metav1.ObjectMeta{Name: "-foo"}
	test.TestCreate(validSlice, invalidSlice)
}

func TestUpdate(t *testing.T) {
	storage, server := newStorage(t)
	defer server.Terminate(t)
	defer storage.Store.DestroyFunc()
	test := tester(t, storage)
	test.TestUpdate(
		newValidPodDeletionPreferenceSlice(),
		func(obj runtime.Object) runtime.Object {
			podDeletionPreferenceSlice := obj.(*lifecycle.PodDeletionPreferenceSlice)
			podDeletionPreferenceSlice.Spec.Scores[0].Score = 500
			return podDeletionPreferenceSlice
		},
		func(obj runtime.Object) runtime.Object {
			podDeletionPreferenceSlice := obj.(*lifecycle.PodDeletionPreferenceSlice)
			podDeletionPreferenceSlice.Spec.Scores[0].UID = "not-a-uid"
			return podDeletionPreferenceSlice
		},
	)
}

func TestDelete(t *testing.T) {
	storage, server := newStorage(t)
	defer server.Terminate(t)
	defer storage.Store.DestroyFunc()
	tester(t, storage).TestDelete(newValidPodDeletionPreferenceSlice())
}

func TestGet(t *testing.T) {
	storage, server := newStorage(t)
	defer server.Terminate(t)
	defer storage.Store.DestroyFunc()
	tester(t, storage).TestGet(newValidPodDeletionPreferenceSlice())
}

func TestList(t *testing.T) {
	storage, server := newStorage(t)
	defer server.Terminate(t)
	defer storage.Store.DestroyFunc()
	tester(t, storage).TestList(newValidPodDeletionPreferenceSlice())
}

func TestWatch(t *testing.T) {
	storage, server := newStorage(t)
	defer server.Terminate(t)
	defer storage.Store.DestroyFunc()
	tester(t, storage).TestWatch(
		newValidPodDeletionPreferenceSlice(),
		[]labels.Set{},
		[]labels.Set{{"x": "y"}},
		[]fields.Set{},
		[]fields.Set{{"metadata.name": "other"}},
	)
}
