// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
)

// The schema of testdata/classify-plan/unasked.json: an argument, a list
// attribute and a nested block.
func unaskedSchema() providers.Schema {
	return providers.Schema{Block: &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"id":       {Type: cty.String, Computed: true},
			"name":     {Type: cty.String, Required: true},
			"policies": {Type: cty.List(cty.Object(map[string]cty.Type{"id": cty.String})), Optional: true, Computed: true},
		},
		BlockTypes: map[string]*configschema.NestedBlock{
			"rule": {Nesting: configschema.NestingList, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{
				"action": {Type: cty.String, Optional: true},
			}}},
		},
	}}
}

// Each writing update names under unasked the changed attributes its
// configuration body sets neither as an argument nor as a block, literal or
// dynamic. An attribute the configuration sets is absent from the list; one
// it leaves out is present. Which side an update lands on is unchanged:
// every one of them stays writing.
func TestClassifyPlan_unaskedNamesAttributesTheConfigurationLeavesOut(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "classify-plan", "unasked.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "example_app" "partly" {
  name = "new"
}
resource "example_app" "wholly" {
  name = "same"
}
resource "example_app" "asked" {
  name     = "same"
  policies = [{ id = "p1" }, { id = "p2" }]
}
resource "example_app" "dynamic" {
  name = "same"
  dynamic "rule" {
    for_each = ["allow"]
    content {
      action = rule.value
    }
  }
}
resource "example_app" "literal" {
  name = "same"
  rule {
    action = "allow"
  }
}
`})
	got, err := ClassifyPlan(context.Background(), ClassifyRequest{Config: cfg, PlanJSON: raw, Schemas: map[string]providers.Schema{"example_app": unaskedSchema()}})
	if err != nil {
		t.Fatal(err)
	}
	want := []views.LiveImportIDsWritingUpdate{
		{Address: "example_app.asked", Attributes: []string{"policies"}},
		{Address: "example_app.dynamic", Attributes: []string{"policies", "rule"}, Unasked: []string{"policies"}},
		{Address: "example_app.literal", Attributes: []string{"rule"}},
		{Address: "example_app.partly", Attributes: []string{"name", "policies"}, Unasked: []string{"policies"}},
		{Address: "example_app.wholly", Attributes: []string{"policies"}, Unasked: []string{"policies"}},
	}
	if !reflect.DeepEqual(got.Writing, want) {
		t.Errorf("writing:\n got %+v\nwant %+v", got.Writing, want)
	}
	if len(got.Quiet) != 0 || len(got.ComputedUnknown) != 0 {
		t.Errorf("quiet %+v, computed unknown %+v; want none", got.Quiet, got.ComputedUnknown)
	}
}

// A configuration that declares no block for the address says nothing, so
// the update carries no list.
func TestClassifyPlan_unaskedNeedsTheResourceBlock(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "classify-plan", "unasked.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `resource "example_app" "other" {
  name = "x"
}
`})
	got, err := ClassifyPlan(context.Background(), ClassifyRequest{Config: cfg, PlanJSON: raw, Schemas: map[string]providers.Schema{"example_app": unaskedSchema()}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Writing) != 5 {
		t.Fatalf("writing = %+v, want the five updates", got.Writing)
	}
	for _, w := range got.Writing {
		if w.Unasked != nil {
			t.Errorf("%s: unasked %v with no resource block", w.Address, w.Unasked)
		}
	}
}
