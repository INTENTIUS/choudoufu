// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package views

import (
	"strings"
	"testing"
)

// A manifest-carried update in the pairs plan carries a line saying it was
// planned from the import's read, and the estate's plan compares the
// configuration's manifest. Any other update prints its line alone.
func TestWriteLiveImportPlan_manifestReadAsImportNote(t *testing.T) {
	var b strings.Builder
	writeLiveImportPlan(&b, "The root's plan with every pair above marked", LiveImportIDsPlan{
		Ran:     true,
		Update:  2,
		Updates: []string{"kubernetes_config_map_v1.limits", "kubernetes_manifest.crd"},
		Writing: []LiveImportIDsWritingUpdate{
			{Address: "kubernetes_config_map_v1.limits", Attributes: []string{"data"}},
			{Address: "kubernetes_manifest.crd", Attributes: []string{"manifest"}, Class: LiveImportUpdateManifestReadAsImport},
		},
	})
	out := b.String()
	if !strings.Contains(out, "  update in place: kubernetes_manifest.crd\n") {
		t.Errorf("the update line is missing:\n%s", out)
	}
	if !strings.Contains(out, "kubernetes_manifest.crd is planned here from the object as an import reads it, before its label is written") {
		t.Errorf("the manifest update carries no note:\n%s", out)
	}
	if strings.Contains(out, "kubernetes_config_map_v1.limits is planned here") {
		t.Errorf("an update of another shape carries the manifest note:\n%s", out)
	}
}
