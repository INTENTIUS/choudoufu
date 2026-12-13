// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
)

// The pairs plan reads a manifest-carried instance as an import does, so it
// plans the whole manifest. Its writing update is classed so the report can
// say the estate's own plan compares the configuration's manifest instead;
// every other writing update keeps its class.
func TestClassManifestReadAsImport(t *testing.T) {
	labelled := providers.Schema{Block: &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"metadata": {Type: cty.Object(map[string]cty.Type{"labels": cty.Map(cty.String)}), Optional: true},
			"data":     {Type: cty.Map(cty.String), Optional: true},
		},
	}}
	byAddr := map[string]*held{
		"kubernetes_manifest.crd":         {schema: manifestSchemaFixture()},
		"kubernetes_manifest.only_fm":     {schema: manifestSchemaFixture()},
		"kubernetes_config_map_v1.limits": {schema: labelled},
	}
	writing := []views.LiveImportIDsWritingUpdate{
		{Address: "kubernetes_manifest.crd", Attributes: []string{"field_manager", "manifest", "object", "timeouts", "wait"}},
		{Address: "kubernetes_manifest.only_fm", Attributes: []string{"field_manager"}},
		{Address: "kubernetes_config_map_v1.limits", Attributes: []string{"data"}},
		{Address: "kubernetes_manifest.not_held", Attributes: []string{"manifest"}},
	}
	classManifestReadAsImport(writing, byAddr)

	want := map[string]string{
		"kubernetes_manifest.crd":         views.LiveImportUpdateManifestReadAsImport,
		"kubernetes_manifest.only_fm":     "",
		"kubernetes_config_map_v1.limits": "",
		"kubernetes_manifest.not_held":    "",
	}
	for _, w := range writing {
		if w.Class != want[w.Address] {
			t.Errorf("%s: class %q, want %q", w.Address, w.Class, want[w.Address])
		}
	}
}
