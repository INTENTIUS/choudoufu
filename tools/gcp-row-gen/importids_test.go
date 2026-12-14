// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package main

import "testing"

// A type whose importer accepts both "{{project}} {{name}}" and "{{name}}"
// and whose Create sets the id to "{{name}}" renders the id the provider
// keeps, not the first form that has the Asset name's parts.
func TestDecideAsset_rendersTheFormTheProviderStores(t *testing.T) {
	src := Source{
		Kind: "resource", Generation: "mmv1", IDFormat: "{{name}}", APIService: "things.googleapis.com",
		CAINameFormats:   []string{"//things.googleapis.com/projects/{{project}}/things/{{%name}}"},
		DocImportFormats: []string{"{{project}} {{name}}", "{{name}}"},
	}
	facts := map[string]TypeFacts{ProviderGoogle: {Attrs: map[string]string{"name": "R", "project": "OC"}}}
	d := decideAsset("google_thing", map[string]Source{ProviderGoogle: src}, facts, AssetNames{})
	if d.Verdict != AssetRewritten || d.Row.Import.Template != "{{name}}" {
		t.Fatalf("verdict %s, import %q (%s), want rewritten as {{name}}", d.Verdict, d.Row.Import.Template, d.Reason)
	}

	// A stored form the Asset name lacks a part of is not rendered.
	src.IDFormat = "{{zone}}/{{name}}"
	d = decideAsset("google_thing", map[string]Source{ProviderGoogle: src}, facts, AssetNames{})
	if d.Row.Import.Template != "{{project}} {{name}}" {
		t.Errorf("import %q, want the first form that has the Asset name's parts", d.Row.Import.Template)
	}
}
