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

// A saved plan's show -json, from the Google small estate's run trimmed to
// two of its six updates (placeholder project): each moves terraform_labels
// under unchanged effective_labels, and -classify-plan names them as
// changing no value, as the -ids run's own plan would. The provider's
// update still runs for each, so neither is quiet.
func TestClassifyPlan_googleLabelsFromASavedPlan(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "classify-plan", "google-labels.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "google_storage_bucket" "data" {}
resource "google_pubsub_topic" "events" {}
`})
	schema := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":               {Type: cty.String, Computed: true},
		"name":             {Type: cty.String, Required: true},
		"project":          {Type: cty.String, Optional: true, Computed: true},
		"labels":           {Type: cty.Map(cty.String), Optional: true},
		"terraform_labels": {Type: cty.Map(cty.String), Computed: true},
		"effective_labels": {Type: cty.Map(cty.String), Computed: true},
	}}}
	got, err := ClassifyPlan(context.Background(), ClassifyRequest{
		Config: cfg, PlanJSON: raw,
		Schemas: map[string]providers.Schema{"google_storage_bucket": schema, "google_pubsub_topic": schema},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Ran || got.Update != 2 || got.Create != 0 {
		t.Fatalf("plan = %+v", got)
	}
	entry := func(a string) views.LiveImportIDsQuietUpdate {
		return noValueChange(views.LiveImportIDsQuietUpdate{Address: a, Classes: []string{views.LiveImportUpdateMergedViewUnchanged},
			MergedViewUnchanged: []string{"terraform_labels.demo:effective_labels", "terraform_labels.goog-terraform-provisioned:effective_labels"},
			AttributeClasses:    map[string]string{"terraform_labels.demo": views.LiveImportUpdateMergedViewUnchanged, "terraform_labels.goog-terraform-provisioned": views.LiveImportUpdateMergedViewUnchanged}})
	}
	if want := []views.LiveImportIDsQuietUpdate{entry("google_pubsub_topic.events"), entry("google_storage_bucket.data")}; !reflect.DeepEqual(got.NoValueChange, want) || len(got.Quiet) != 0 {
		t.Errorf("no value change:\n got %+v\nwant %+v\nquiet %+v", got.NoValueChange, want, got.Quiet)
	}
	if len(got.Writing) != 0 || len(got.ComputedUnknown) != 0 {
		t.Errorf("writing %+v, computed unknown %+v; want none", got.Writing, got.ComputedUnknown)
	}
}

// An unknown planned value is read from after_unknown, so a provider's
// perpetual computed attributes classify as computed_unknown_updates.
func TestClassifyPlan_afterUnknownMakesTheValueUnknown(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `resource "cloudflare_d1_database" "jobs" {}`})
	schema := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":        {Type: cty.String, Computed: true},
		"name":      {Type: cty.String, Required: true},
		"file_size": {Type: cty.Number, Computed: true},
		"version":   {Type: cty.String, Computed: true},
	}}}
	raw := []byte(`{"resource_changes":[{"address":"cloudflare_d1_database.jobs","mode":"managed","type":"cloudflare_d1_database","change":{"actions":["update"],
"before":{"id":"d1","name":"cs1-jobs","file_size":12288,"version":"production"},
"after":{"id":"d1","name":"cs1-jobs"},
"after_unknown":{"file_size":true,"version":true}}}]}`)
	got, err := ClassifyPlan(context.Background(), ClassifyRequest{Config: cfg, PlanJSON: raw, Schemas: map[string]providers.Schema{"cloudflare_d1_database": schema}})
	if err != nil {
		t.Fatal(err)
	}
	want := []views.LiveImportIDsWritingUpdate{{Address: "cloudflare_d1_database.jobs", Attributes: []string{"file_size", "version"}}}
	if !reflect.DeepEqual(got.ComputedUnknown, want) {
		t.Errorf("computed unknown = %+v, want %+v", got.ComputedUnknown, want)
	}
}

// A function app's update from the Azure estate: before and after are the
// same values and only the sensitivity differs, on a top-level argument
// and on a map entry inside a nested block. The apply records the marks in
// state and calls no provider, so the update is quiet, and each path is
// named.
func TestClassifyPlan_sensitivityOnlyAtAnyDepthIsQuiet(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `resource "azurerm_function_app_flex_consumption" "orders_handler" {}`})
	schema := providers.Schema{Block: &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"id":                 {Type: cty.String, Computed: true},
			"name":               {Type: cty.String, Required: true},
			"storage_access_key": {Type: cty.String, Optional: true},
		},
		BlockTypes: map[string]*configschema.NestedBlock{
			"site_config": {Nesting: configschema.NestingList, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{
				"app_settings": {Type: cty.Map(cty.String), Optional: true},
			}}},
		},
	}}
	obj := `{"id":"fa","name":"orders","storage_access_key":"k","site_config":[{"app_settings":{"KEY":"v","OTHER":"w"}}]}`
	raw := []byte(`{"resource_changes":[{"address":"azurerm_function_app_flex_consumption.orders_handler","mode":"managed","type":"azurerm_function_app_flex_consumption","change":{"actions":["update"],
"before":` + obj + `,"after":` + obj + `,"after_unknown":{},
"before_sensitive":{"site_config":[{"app_settings":{}}]},
"after_sensitive":{"storage_access_key":true,"site_config":[{"app_settings":{"KEY":true}}]}}}]}`)
	got, err := ClassifyPlan(context.Background(), ClassifyRequest{Config: cfg, PlanJSON: raw,
		Schemas: map[string]providers.Schema{"azurerm_function_app_flex_consumption": schema}})
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{`site_config[0].app_settings["KEY"]`, "storage_access_key"}
	want := []views.LiveImportIDsQuietUpdate{{
		Address: "azurerm_function_app_flex_consumption.orders_handler", Classes: []string{views.LiveImportUpdateUnreadOnly}, UnreadOnly: paths,
		AttributeClasses: map[string]string{paths[0]: views.LiveImportUpdateUnreadOnly, paths[1]: views.LiveImportUpdateUnreadOnly},
	}}
	if !reflect.DeepEqual(got.Quiet, want) || len(got.Writing) != 0 || len(got.NoValueChange) != 0 {
		t.Errorf("quiet = %+v\nwriting = %+v\nwant %+v", got.Quiet, got.Writing, want)
	}
}
