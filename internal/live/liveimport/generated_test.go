// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plugins"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/terminal"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

const generatedRoot = `
resource "random_password" "db" {
  length = 16
}

locals {
  pw = random_password.db.result
}

resource "aws_ssm_parameter" "db" {
  name  = "db"
  value = local.pw
}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
  tags = {
    stage = local.stage
  }
}

locals {
  stage = "prod"
}

resource "random_id" "unread" {
  byte_length = 4
}

module "app" {
  source = "./app"
  secret = random_password.db.result
}
`

const generatedChild = `
variable "secret" {
  type = string
}

resource "aws_ssm_parameter" "app" {
  name  = "app"
  value = var.secret
}

resource "aws_ssm_parameter" "other" {
  name  = "other"
  value = "fixed"
}
`

// generatedSchemas is idsSchemas with a parameter whose value updates in
// place and a random_password whose result is sensitive.
func generatedSchemas() map[string]providers.Schema {
	s := idsSchemas()
	id := &configschema.Attribute{Type: cty.String, Computed: true}
	s["aws_ssm_parameter"] = providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":    id,
		"name":  {Type: cty.String, Required: true},
		"value": {Type: cty.String, Optional: true},
	}}}
	s["random_password"] = providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":     id,
		"length": {Type: cty.Number, Required: true},
		"result": {Type: cty.String, Computed: true, Sensitive: true},
	}}}
	return s
}

func generatedProvider(c *idsCloud) *tofu.MockProvider {
	p := c.provider()
	p.GetProviderSchemaResponse.ResourceTypes = generatedSchemas()
	p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
		attrs := map[string]cty.Value{}
		for name, a := range generatedSchemas()[r.TypeName].Block.Attributes {
			attrs[name] = cty.NullVal(a.Type)
		}
		attrs["id"] = cty.StringVal(r.Target.ID)
		return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{
			TypeName: r.TypeName, State: cty.ObjectVal(attrs),
		}}}
	}
	return p
}

func generatedPlanner(cfg *configs.Config) PlanFunc {
	return func(ctx context.Context, state *states.State) (*plans.Plan, tfdiags.Diagnostics) {
		factory := func() (providers.Interface, error) {
			p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
				Provider:      providers.Schema{Block: &configschema.Block{}},
				ResourceTypes: generatedSchemas(),
			}}
			p.PlanResourceChangeFn = func(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
				return providers.PlanResourceChangeResponse{PlannedState: generatedOnCreate(r)}
			}
			return p, nil
		}
		core, diags := tofu.NewContext(&tofu.ContextOpts{Plugins: plugins.NewLibrary(map[addrs.Provider]providers.Factory{
			addrs.NewDefaultProvider("aws"):    factory,
			addrs.NewDefaultProvider("random"): factory,
		}, nil)})
		if diags.HasErrors() {
			return nil, diags
		}
		return core.Plan(ctx, cfg, state, &tofu.PlanOpts{Mode: plans.NormalMode, SkipRefresh: true, SetVariables: tofu.InputValues{}})
	}
}

// generatedOnCreate is the planned state a provider gives: on a create,
// every computed attribute the configuration leaves null is unknown until
// apply, which is how a generated value reaches what reads it.
func generatedOnCreate(r providers.PlanResourceChangeRequest) cty.Value {
	if !r.PriorState.IsNull() || r.ProposedNewState.IsNull() {
		return r.ProposedNewState
	}
	schema := generatedSchemas()[r.TypeName].Block
	attrs := r.ProposedNewState.AsValueMap()
	for name, a := range schema.Attributes {
		if a.Computed && attrs[name].IsNull() {
			attrs[name] = cty.UnknownVal(a.Type)
		}
	}
	return cty.ObjectVal(attrs)
}

func generatedCloud() *idsCloud {
	c := &idsCloud{}
	param := func(name, value string) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal(name), "name": cty.StringVal(name), "value": cty.StringVal(value)})
	}
	c.put("aws_ssm_parameter", param("db", "old-secret"))
	c.put("aws_ssm_parameter", param("app", "old-secret"))
	c.put("aws_ssm_parameter", param("other", "fixed"))
	c.put("aws_vpc", liveVPC("vpc-0abc", "10.0.0.0/16", map[string]string{"stage": "prod"}))
	return c
}

func ratifyGenerated(t *testing.T, imports bool) *PairsRatification {
	t.Helper()
	cfg := loadIDsConfig(t, map[string]string{"main.tf": generatedRoot, "app/main.tf": generatedChild})
	cloud := generatedCloud()
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}
{"address":"aws_ssm_parameter.db","id":"db","from":"hand"}
{"address":"aws_vpc.main","id":"vpc-0abc","from":"hand"}
{"address":"module.app.aws_ssm_parameter.app","id":"app","from":"hand"}
{"address":"module.app.aws_ssm_parameter.other","id":"other","from":"hand"}
`))
	if err != nil {
		t.Fatal(err)
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: generatedProvider(cloud)}},
		Pairs:   pf,
		Plan:    generatedPlanner(cfg),
		Imports: imports,
	})
	if diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", diags.Err())
	}
	for _, r := range rat.Results {
		if r.Status == StatusRefused || r.Status == StatusMissing {
			t.Fatalf("%s: %s %s", r.Pair.Addr, r.Status, r.Reason)
		}
	}
	return rat
}

// A random_password the lost state held plans as a create, and the dry run
// names it and what reads it: a parameter through a local, and a child
// module's parameter through the call's argument. A random_id nothing reads
// is listed with no consumer; a parameter that does not read it is not
// listed. The bar still does not hold, and its reason names them.
func TestIDs_generatedValuesAndTheirConsumers(t *testing.T) {
	for _, imports := range []bool{false, true} {
		rat := ratifyGenerated(t, imports)
		doc := rat.Document(false, nil)
		if doc.BarHolds {
			t.Fatalf("imports=%v: the bar holds with generated values to create", imports)
		}
		if !imports {
			// testdata/ids-report/generated.json pins plan.generated for
			// readers, the way dry-run.json pins the rest.
			assertIDsDocument(t, doc, "generated.json")
		}
		gen := doc.Plan.Generated
		if len(gen) != 2 || gen[0].Address != "random_id.unread" || gen[1].Address != "random_password.db" {
			t.Fatalf("imports=%v: generated = %+v", imports, gen)
		}
		if gen[1].Provider != "hashicorp/random" || gen[1].Type != "random_password" || gen[1].Importable != nil {
			t.Errorf("generated[1] = %+v; want hashicorp/random, no importable claim", gen[1])
		}
		if len(gen[0].Consumers) != 0 {
			t.Errorf("random_id.unread consumers = %+v", gen[0].Consumers)
		}
		want := []views.LiveImportIDsGeneratedConsumer{
			{Address: "aws_ssm_parameter.db", Action: "update", Attributes: []string{"value"}},
			{Address: "module.app.aws_ssm_parameter.app", Action: "update", Attributes: []string{"value"}},
		}
		got, _ := json.Marshal(gen[1].Consumers)
		wantJSON, _ := json.Marshal(want)
		if string(got) != string(wantJSON) {
			t.Errorf("imports=%v: consumers\n got %s\nwant %s", imports, got, wantJSON)
		}
		for _, w := range []string{"random_password.db", "aws_ssm_parameter.db update (value)", "importing it", "accept a new value", "leave the block out"} {
			if !strings.Contains(doc.BarReason, w) {
				t.Errorf("imports=%v: bar reason lacks %q:\n%s", imports, w, doc.BarReason)
			}
		}
		if imports {
			blocks, _ := rat.ImportBlocks()
			for _, b := range blocks {
				if strings.HasPrefix(b.Addr.String(), "random_") {
					t.Errorf("an import block for %s", b.Addr)
				}
			}
		}

		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"generated":[{"address":"random_id.unread","type":"random_id","provider":"hashicorp/random","consumers":[]}`) {
			t.Errorf("the document's plan.generated is not as specified:\n%s", raw)
		}

		streams, done := terminal.StreamsForTesting(t)
		views.NewLiveImport(views.NewView(streams)).IDs(doc)
		text := done(t).Stdout()
		for _, w := range []string{"GENERATED (2)", "read by aws_ssm_parameter.db, updated in place: value", "read by module.app.aws_ssm_parameter.app", "nothing declared reads it"} {
			if !strings.Contains(text, w) {
				t.Errorf("imports=%v: text lacks %q:\n%s", imports, w, text)
			}
		}
	}
}

// A plan with no generated value leaves plan.generated out of the document.
func TestIDs_noGeneratedValueNoField(t *testing.T) {
	var p PlanSummary
	raw, _ := json.Marshal(p.view())
	if strings.Contains(string(raw), "generated") {
		t.Errorf("plan.generated present with none: %s", raw)
	}
}

// A random suffix generated again: a parameter whose value takes it and
// whose provider replaces on a value change plans as a replace, named with
// the attribute that forces it. A bucket whose NAME carries the suffix is
// refused by the identity check (its name cannot be evaluated from
// configuration), so it is not adopted and plans as a create, and the
// consumer list says so.
func TestIDs_generatedSuffixReplacesOrCreatesItsConsumers(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "random_id" "suffix" {
  byte_length = 4
}

resource "aws_s3_bucket" "logs" {
  bucket = "logs-${random_id.suffix.id}"
}

resource "aws_ssm_parameter" "suffix" {
  name  = "suffix"
  value = random_id.suffix.id
}
`})
	cloud := &idsCloud{}
	cloud.put("aws_s3_bucket", liveBucket("logs-q2rTkA", nil))
	cloud.put("aws_ssm_parameter", cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("suffix"), "name": cty.StringVal("suffix"), "value": cty.StringVal("q2rTkA")}))
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}
{"address":"aws_s3_bucket.logs","id":"logs-q2rTkA","from":"hand"}
{"address":"aws_ssm_parameter.suffix","id":"suffix","from":"hand"}
`))
	if err != nil {
		t.Fatal(err)
	}
	planner := func(ctx context.Context, state *states.State) (*plans.Plan, tfdiags.Diagnostics) {
		factory := func() (providers.Interface, error) {
			p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
				Provider:      providers.Schema{Block: &configschema.Block{}},
				ResourceTypes: generatedSchemas(),
			}}
			p.PlanResourceChangeFn = func(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
				resp := providers.PlanResourceChangeResponse{PlannedState: generatedOnCreate(r)}
				if r.TypeName == "aws_ssm_parameter" && !r.PriorState.IsNull() {
					if v := r.ProposedNewState.GetAttr("value"); !v.IsKnown() || !v.RawEquals(r.PriorState.GetAttr("value")) {
						resp.RequiresReplace = []cty.Path{cty.GetAttrPath("value")}
					}
				}
				return resp
			}
			return p, nil
		}
		core, diags := tofu.NewContext(&tofu.ContextOpts{Plugins: plugins.NewLibrary(map[addrs.Provider]providers.Factory{
			addrs.NewDefaultProvider("aws"):    factory,
			addrs.NewDefaultProvider("random"): factory,
		}, nil)})
		if diags.HasErrors() {
			return nil, diags
		}
		return core.Plan(ctx, cfg, state, &tofu.PlanOpts{Mode: plans.NormalMode, SkipRefresh: true, SetVariables: tofu.InputValues{}})
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: generatedProvider(cloud)}},
		Pairs:   pf,
		Plan:    planner,
	})
	if diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", diags.Err())
	}
	wantRefused(t, rat, "aws_s3_bucket.logs", "cannot be evaluated from configuration")
	gen := rat.Document(false, nil).Plan.Generated
	if len(gen) != 1 || len(gen[0].Consumers) != 2 {
		t.Fatalf("generated = %+v; plan %+v", gen, rat.Plan)
	}
	got, _ := json.Marshal(gen[0].Consumers)
	want := `[{"address":"aws_s3_bucket.logs","action":"create","attributes":[]},{"address":"aws_ssm_parameter.suffix","action":"replace","attributes":["value"]}]`
	if string(got) != want {
		t.Errorf("consumers\n got %s\nwant %s", got, want)
	}
}
