// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package kubesweep

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	fakediscovery "k8s.io/client-go/discovery/fake"
	clienttesting "k8s.io/client-go/testing"
)

// TestTypeAPIVersionJoinsByGroupAndKind: a typed provider resource's kind
// is named at the version the cluster lists it under, a CRD spelled like
// the built-in in its own group is passed over, and a type the cluster
// serves no kind for is an error.
func TestTypeAPIVersionJoinsByGroupAndKind(t *testing.T) {
	disc := &fakediscovery.FakeDiscovery{Fake: &clienttesting.Fake{}}
	disc.Resources = []*metav1.APIResourceList{
		{GroupVersion: "v1", APIResources: []metav1.APIResource{
			{Name: "secrets", Kind: "Secret", Namespaced: true, Verbs: []string{"get", "list", "delete"}},
		}},
		{GroupVersion: "example.com/v1", APIResources: []metav1.APIResource{
			{Name: "deployments", Kind: "Deployment", Namespaced: true, Verbs: []string{"get", "list", "delete"}},
		}},
		{GroupVersion: "apps/v1", APIResources: []metav1.APIResource{
			{Name: "deployments", Kind: "Deployment", Namespaced: true, Verbs: []string{"get", "list", "delete"}},
		}},
	}
	c := NewWith(disc, nil)
	for typeName, want := range map[string]string{
		"kubernetes_secret_v1":     "v1",
		"kubernetes_deployment_v1": "apps/v1",
	} {
		got, err := c.TypeAPIVersion(context.Background(), typeName)
		if err != nil || got != want {
			t.Errorf("TypeAPIVersion(%s) = %q, %v; want %q", typeName, got, err, want)
		}
	}
	if got, err := c.TypeAPIVersion(context.Background(), "kubernetes_storage_class_v1"); err == nil {
		t.Errorf("TypeAPIVersion of an unserved kind = %q, want an error", got)
	}
}
