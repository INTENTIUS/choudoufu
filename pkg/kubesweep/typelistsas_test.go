// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package kubesweep

import "testing"

func TestTypeListsAs(t *testing.T) {
	for _, c := range []struct {
		typeName, apiVersion, kind string
		want                       bool
	}{
		{"kubernetes_config_map_v1", "v1", "ConfigMap", true},
		{"kubernetes_config_map", "v1", "ConfigMap", true},
		{"kubernetes_deployment_v1", "apps/v1", "Deployment", true},
		{"kubernetes_ingress_v1", "networking.k8s.io/v1", "Ingress", true},
		{"kubernetes_role_binding_v1", "rbac.authorization.k8s.io/v1", "RoleBinding", true},
		{"kubernetes_namespace_v1", "v1", "Namespace", true},
		// A CRD spelled like a built-in, in its own group.
		{"kubernetes_deployment_v1", "example.com/v1", "Deployment", false},
		// Another kind.
		{"kubernetes_config_map_v1", "v1", "Secret", false},
		{"not_kubernetes", "v1", "ConfigMap", false},
	} {
		if got := TypeListsAs(c.typeName, c.apiVersion, c.kind); got != c.want {
			t.Errorf("TypeListsAs(%q, %q, %q) = %v, want %v", c.typeName, c.apiVersion, c.kind, got, c.want)
		}
	}
}
