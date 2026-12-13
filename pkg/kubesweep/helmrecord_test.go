// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package kubesweep

import "testing"

func TestHelmReleaseRecordOf(t *testing.T) {
	name, rev, live, ok := HelmReleaseRecordOf(map[string]string{"owner": "helm", "name": "ingress-nginx", "version": "3", "status": "deployed"})
	if !ok || name != "ingress-nginx" || rev != 3 || !live {
		t.Errorf("deployed record = %q %d %v %v", name, rev, live, ok)
	}
	if _, _, live, ok := HelmReleaseRecordOf(map[string]string{"owner": "helm", "name": "x", "version": "2", "status": "uninstalled"}); !ok || live {
		t.Errorf("an uninstalled release's record reads live %v, ok %v", live, ok)
	}
	for _, labels := range []map[string]string{
		{"name": "x", "version": "1"},
		{"owner": "helm", "version": "1"},
		{"owner": "helm", "name": "x", "version": "one"},
		{"app.kubernetes.io/managed-by": "Helm", "name": "x", "version": "1"},
	} {
		if _, _, _, ok := HelmReleaseRecordOf(labels); ok {
			t.Errorf("%v read as a release record", labels)
		}
	}
}
