// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/command/workdir"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
)

// -classify-plan reads a saved plan's show -json in its root and prints the
// -ids report's plan object for it: a tag the merged view already holds
// changes no value, another tag is a writing update, and a create is
// counted.
func TestLiveImport_classifyPlanPrintsTheIDsPlanObject(t *testing.T) {
	td := t.TempDir()
	t.Chdir(td)
	plan := `{"format_version":"1.2","resource_changes":[
{"address":"aws_s3_bucket.a","mode":"managed","type":"aws_s3_bucket","change":{"actions":["update"],
 "before":{"id":"a","bucket":"a","tags":{},"tags_all":{"team":"x"}},
 "after":{"id":"a","bucket":"a","tags":{"team":"x"},"tags_all":{"team":"x"}},"after_unknown":{}}},
{"address":"aws_s3_bucket.b","mode":"managed","type":"aws_s3_bucket","change":{"actions":["update"],
 "before":{"id":"b","bucket":"b","tags":{},"tags_all":{}},
 "after":{"id":"b","bucket":"b","tags":{"team":"y"},"tags_all":{"team":"y"}},"after_unknown":{}}},
{"address":"aws_s3_bucket.c","mode":"managed","type":"aws_s3_bucket","change":{"actions":["create"],"before":null,
 "after":{"bucket":"c","tags":null},"after_unknown":{"id":true,"tags_all":true}}}]}`
	for name, src := range map[string]string{
		"main.tf": `
resource "aws_s3_bucket" "a" { bucket = "a" }
resource "aws_s3_bucket" "b" { bucket = "b" }
resource "aws_s3_bucket" "c" { bucket = "c" }
`,
		"plan.json": plan,
	} {
		if err := os.WriteFile(filepath.Join(td, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
		Provider: providers.Schema{Block: &configschema.Block{}},
		ResourceTypes: map[string]providers.Schema{"aws_s3_bucket": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":       {Type: cty.String, Computed: true},
			"bucket":   {Type: cty.String, Required: true},
			"tags":     {Type: cty.Map(cty.String), Optional: true},
			"tags_all": {Type: cty.Map(cty.String), Computed: true},
		}}}},
	}}
	view, done := testView(t)
	c := &LiveImportCommand{Meta: Meta{
		WorkingDir:       workdir.NewDir("."),
		View:             view,
		testingOverrides: &testingOverrides{Providers: map[addrs.Provider]providers.Factory{addrs.NewDefaultProvider("aws"): providers.FactoryFixed(p)}},
	}}
	code := c.Run([]string{"-no-color", "-classify-plan=plan.json"})
	out := done(t)
	var doc views.LiveImportClassifyDocument
	if err := json.Unmarshal([]byte(out.Stdout()), &doc); err != nil || code != 0 {
		t.Fatalf("exit %d: %v\n%s\n%s", code, err, out.Stdout(), out.Stderr())
	}
	if doc.Format != views.LiveImportClassifyFormat || doc.PlanFile != "plan.json" {
		t.Errorf("format %q, plan_file %q", doc.Format, doc.PlanFile)
	}
	if doc.Plan.Update != 2 || doc.Plan.Create != 1 || !doc.Plan.Ran {
		t.Errorf("plan = %+v", doc.Plan)
	}
	if len(doc.Plan.NoValueChange) != 1 || doc.Plan.NoValueChange[0].Address != "aws_s3_bucket.a" || len(doc.Plan.Quiet) != 0 {
		t.Errorf("no value change = %+v, quiet = %+v", doc.Plan.NoValueChange, doc.Plan.Quiet)
	}
	if !strings.Contains(out.Stdout(), `"no_value_change_updates"`) {
		t.Errorf("the document has no no_value_change_updates:\n%s", out.Stdout())
	}
	if len(doc.Plan.Writing) != 1 || doc.Plan.Writing[0].Address != "aws_s3_bucket.b" {
		t.Errorf("writing = %+v", doc.Plan.Writing)
	}
}

// -classify-plan=- reads the plan from stdin.
func TestLiveImport_classifyPlanFromStdin(t *testing.T) {
	td := t.TempDir()
	t.Chdir(td)
	if err := os.WriteFile(filepath.Join(td, "main.tf"), []byte(`resource "aws_s3_bucket" "c" { bucket = "c" }`), 0o600); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = w.WriteString(`{"resource_changes":[{"address":"aws_s3_bucket.c","mode":"managed","type":"aws_s3_bucket","change":{"actions":["create"],"before":null,"after":{"bucket":"c"},"after_unknown":{"id":true}}}]}`)
		_ = w.Close()
	}()
	old := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = old }()
	p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
		Provider: providers.Schema{Block: &configschema.Block{}},
		ResourceTypes: map[string]providers.Schema{"aws_s3_bucket": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id": {Type: cty.String, Computed: true}, "bucket": {Type: cty.String, Required: true},
		}}}},
	}}
	view, done := testView(t)
	c := &LiveImportCommand{Meta: Meta{
		WorkingDir:       workdir.NewDir("."),
		View:             view,
		testingOverrides: &testingOverrides{Providers: map[addrs.Provider]providers.Factory{addrs.NewDefaultProvider("aws"): providers.FactoryFixed(p)}},
	}}
	code := c.Run([]string{"-no-color", "-classify-plan=-"})
	out := done(t)
	var doc views.LiveImportClassifyDocument
	if err := json.Unmarshal([]byte(out.Stdout()), &doc); err != nil || code != 0 {
		t.Fatalf("exit %d: %v\n%s\n%s", code, err, out.Stdout(), out.Stderr())
	}
	if doc.PlanFile != "-" || doc.Plan.Create != 1 {
		t.Errorf("doc = %+v", doc)
	}
}
