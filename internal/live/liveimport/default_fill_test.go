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

// The schemas of the two updates in testdata/classify-plan/default-fills-null.json,
// with the flags the provider declares.
func defaultFillSchemas() map[string]providers.Schema {
	token := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":                                {Type: cty.String, Computed: true},
		"account_id":                        {Type: cty.String, Optional: true},
		"zone_id":                           {Type: cty.String, Optional: true},
		"name":                              {Type: cty.String, Required: true},
		"enabled":                           {Type: cty.Bool, Optional: true, Computed: true},
		"previous_client_secret_expires_at": {Type: cty.String, Optional: true},
		"tags":                              {Type: cty.Map(cty.String), Optional: true},
		"client_secret_version":             {Type: cty.Number, Optional: true, Computed: true},
		"duration":                          {Type: cty.String, Optional: true, Computed: true},
		"client_id":                         {Type: cty.String, Computed: true},
		"client_secret":                     {Type: cty.String, Computed: true, Sensitive: true},
		"expires_at":                        {Type: cty.String, Computed: true},
		"leak_report_url":                   {Type: cty.String, Computed: true},
		"leak_reported_at":                  {Type: cty.String, Computed: true},
		"leak_reporter":                     {Type: cty.String, Computed: true},
	}}}
	db := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":         {Type: cty.String, Computed: true},
		"account_id": {Type: cty.String, Required: true},
		"name":       {Type: cty.String, Required: true},
		"created_at": {Type: cty.String, Computed: true},
		"file_size":  {Type: cty.Number, Computed: true},
		"num_tables": {Type: cty.Number, Computed: true},
		"uuid":       {Type: cty.String, Computed: true},
		"version":    {Type: cty.String, Computed: true},
	}}}
	return map[string]providers.Schema{"cloudflare_zero_trust_access_service_token": token, "cloudflare_d1_database": db}
}

func classifyDefaultFill(t *testing.T, tokenBody string) views.LiveImportIDsPlan {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "classify-plan", "default-fills-null.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "cloudflare_zero_trust_access_service_token" "ci" {
` + tokenBody + `
  lifecycle {
    ignore_changes = all
  }
}
resource "cloudflare_d1_database" "jobs" {
  account_id = "00000000000000000000000000000000"
  name       = "cs1-jobs"
}
`})
	got, err := ClassifyPlan(context.Background(), ClassifyRequest{Config: cfg, PlanJSON: raw, Schemas: defaultFillSchemas()})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

const defaultFillTokenBody = `
  account_id = "00000000000000000000000000000000"
  name       = "cs1-ci"
  duration   = "8760h"
`

// The recorded last plan of the small Cloudflare estate after import,
// placeholder ids: the read returned client_secret_version null, the
// schema default plans it to 1, and the provider marks client_secret and
// the other computed attributes unknown. The update is of class
// default_fills_null, under writing_updates, and never quiet.
func TestClassifyPlan_defaultFillsNullIsWriting(t *testing.T) {
	got := classifyDefaultFill(t, defaultFillTokenBody)
	want := []views.LiveImportIDsWritingUpdate{{
		Address: "cloudflare_zero_trust_access_service_token.ci",
		Attributes: []string{"client_secret", "client_secret_version", "enabled", "expires_at",
			"leak_report_url", "leak_reported_at", "leak_reporter"},
		Class:         views.LiveImportUpdateDefaultFillsNull,
		DefaultFilled: []string{"client_secret_version"},
		UnknownAfter:  []string{"client_secret", "enabled", "expires_at", "leak_report_url", "leak_reported_at", "leak_reporter"},
		Sensitive:     []string{"client_secret"},
		// Configuration sets none of them: the provider plans the whole
		// update and the code asks for no change.
		Unasked: []string{"client_secret", "client_secret_version", "enabled", "expires_at",
			"leak_report_url", "leak_reported_at", "leak_reporter"},
	}}
	if !reflect.DeepEqual(got.Writing, want) {
		t.Errorf("writing:\n got %+v\nwant %+v", got.Writing, want)
	}
	if len(got.Quiet) != 0 || len(got.NoValueChange) != 0 {
		t.Errorf("quiet = %+v, no value change = %+v, want none", got.Quiet, got.NoValueChange)
	}
	// The database's perpetual computed values stay where they were.
	wantUnknown := []views.LiveImportIDsWritingUpdate{{Address: "cloudflare_d1_database.jobs", Attributes: []string{"file_size", "num_tables", "version"}}}
	if !reflect.DeepEqual(got.ComputedUnknown, wantUnknown) {
		t.Errorf("computed unknown = %+v, want %+v", got.ComputedUnknown, wantUnknown)
	}
}

// An update of this shape that touches a sensitive attribute is in no
// quiet class, and the verdict switch gives it the writing side.
func TestClassifyPlan_defaultFillsNullTouchingASecretIsNeverQuiet(t *testing.T) {
	got := classifyDefaultFill(t, defaultFillTokenBody)
	for _, q := range append(got.Quiet, got.NoValueChange...) {
		t.Errorf("update %s with classes %v; an update touching a sensitive attribute is never quiet or changing no value", q.Address, q.Classes)
	}
	for _, w := range got.Writing {
		if len(w.Sensitive) > 0 && defaultFillWritesNothing(w) {
			t.Errorf("%s names sensitive %v and the verdict says it writes nothing", w.Address, w.Sensitive)
		}
	}
}

// When configuration sets the attribute the plan fills, the value is the
// configuration's, so the update is an ordinary writing one with no class.
func TestClassifyPlan_defaultFillsNullNeedsTheAttributeUnset(t *testing.T) {
	got := classifyDefaultFill(t, defaultFillTokenBody+"  client_secret_version = 1\n")
	if len(got.Writing) != 1 || got.Writing[0].Class != "" || got.Writing[0].DefaultFilled != nil {
		t.Errorf("writing = %+v, want one update with no class", got.Writing)
	}
	if len(got.Quiet) != 0 || len(got.NoValueChange) != 0 {
		t.Errorf("quiet = %+v, no value change = %+v, want none", got.Quiet, got.NoValueChange)
	}
}
