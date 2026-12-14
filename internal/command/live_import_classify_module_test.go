// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/command/workdir"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
)

// -classify-plan gives an argument the provider keeps only in state the
// same class whether its block is in the root or in a local module that
// receives the value through a variable, and whether the provider block is
// configured from constants or from another estate's published outputs:
// each is an update changing no value, unread_only on that argument.
func TestLiveImport_classifyPlanUnreadArgumentInAModule(t *testing.T) {
	for name, provider := range map[string]string{
		"plain provider": `provider "test" {}`,
		"provider from estate outputs": `
data "terraform_estate_outputs" "platform" {
  estate = "platform"
  names  = ["context"]
}
provider "test" {
  context = data.terraform_estate_outputs.platform.values.context
}
terraform {
  live {
    estate = "orders"
    record_store "local" {}
  }
}
`,
	} {
		t.Run(name, func(t *testing.T) {
			classifyUnreadInModule(t, provider)
		})
	}
}

func classifyUnreadInModule(t *testing.T, provider string) {
	td := t.TempDir()
	t.Chdir(td)
	plan := `{"format_version":"1.2","resource_changes":[
{"address":"test_thing.direct","mode":"managed","type":"test_thing","name":"direct","change":{"actions":["update"],
 "before":{"id":"d","name":"d","wait":true},
 "after":{"id":"d","name":"d","wait":false},"after_unknown":{}}},
{"address":"module.api.test_thing.this","module_address":"module.api","mode":"managed","type":"test_thing","name":"this","change":{"actions":["update"],
 "before":{"id":"m","name":"m","wait":true},
 "after":{"id":"m","name":"m","wait":false},"after_unknown":{}}}]}`
	for name, src := range map[string]string{
		"providers.tf": provider,
		"main.tf": `
resource "test_thing" "direct" {
  name = "d"
  wait = false
}
module "api" {
  source = "./svc"
  name   = "m"
  wait   = false
}
`,
		"svc/main.tf": `
variable "name" { type = string }
variable "wait" { type = bool }
resource "test_thing" "this" {
  name = var.name
  wait = var.wait
}
`,
		".terraform/modules/modules.json": `{"Modules":[{"Key":"","Source":"","Dir":"."},{"Key":"api","Source":"./svc","Dir":"svc"}]}`,
		"plan.json":                       plan,
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(td, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(td, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	recordProducerOutput(t, td, "platform", "context", cty.StringVal("example-context"))
	// The read hands back whatever the prior state held for wait: the
	// provider keeps it only in state.
	p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
		Provider: providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"context": {Type: cty.String, Optional: true},
		}}},
		ResourceTypes: map[string]providers.Schema{"test_thing": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":   {Type: cty.String, Computed: true},
			"name": {Type: cty.String, Required: true},
			"wait": {Type: cty.Bool, Optional: true},
		}}}},
	}}
	view, done := testView(t)
	c := &LiveImportCommand{Meta: Meta{
		WorkingDir:       workdir.NewDir("."),
		View:             view,
		testingOverrides: &testingOverrides{Providers: map[addrs.Provider]providers.Factory{addrs.NewDefaultProvider("test"): providers.FactoryFixed(p)}},
	}}
	wireBuiltinTerraform(&c.Meta)
	code := c.Run([]string{"-no-color", "-classify-plan=plan.json"})
	out := done(t)
	var doc views.LiveImportClassifyDocument
	if err := json.Unmarshal([]byte(out.Stdout()), &doc); err != nil || code != 0 {
		t.Fatalf("exit %d: %v\n%s\n%s", code, err, out.Stdout(), out.Stderr())
	}
	if len(doc.Plan.Writing) != 0 {
		t.Errorf("writing = %+v\n%s", doc.Plan.Writing, out.Stderr())
	}
	got := map[string]bool{}
	for _, u := range doc.Plan.NoValueChange {
		if len(u.UnreadOnly) == 1 && u.UnreadOnly[0] == "wait" {
			got[u.Address] = true
		}
	}
	for _, want := range []string{"test_thing.direct", "module.api.test_thing.this"} {
		if !got[want] {
			t.Errorf("%s is not unread_only on wait: %+v", want, doc.Plan.NoValueChange)
		}
	}
	// The proof read through a provider configured from the published
	// value, never through one configured without it.
	if !p.ConfigureProviderCalled {
		t.Fatal("the provider was never configured")
	}
	if v := p.ConfigureProviderRequest.Config.GetAttr("context"); !v.IsNull() && v.AsString() != "example-context" {
		t.Errorf("the provider was configured with context %#v", v)
	}
}
