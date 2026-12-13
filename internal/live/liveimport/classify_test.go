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
// under unchanged effective_labels, and -classify-plan names them quiet as
// the -ids run's own plan would.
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
		return views.LiveImportIDsQuietUpdate{Address: a, Classes: []string{views.LiveImportUpdateMergedViewUnchanged},
			MergedViewUnchanged: []string{"terraform_labels.demo:effective_labels", "terraform_labels.goog-terraform-provisioned:effective_labels"},
			AttributeClasses:    map[string]string{"terraform_labels.demo": views.LiveImportUpdateMergedViewUnchanged, "terraform_labels.goog-terraform-provisioned": views.LiveImportUpdateMergedViewUnchanged}}
	}
	if want := []views.LiveImportIDsQuietUpdate{entry("google_pubsub_topic.events"), entry("google_storage_bucket.data")}; !reflect.DeepEqual(got.Quiet, want) {
		t.Errorf("quiet:\n got %+v\nwant %+v", got.Quiet, want)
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
