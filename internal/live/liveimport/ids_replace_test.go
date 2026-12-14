// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/jsonplan"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/cochange"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plugins"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

// ids_replace.go: the -ids dry run's plan names, for each replace, the
// arguments that force it with the unread-argument proof -classify-plan
// gives, and the planned replace a forcing value known only after the
// apply follows from. The bar still counts every replace.
//
// Proving it red: drop the idsReplacePaths call in RatifyPairs and
// TestIDsReplacePaths_dryRunNamesTheProof finds no unread_replace_paths;
// make replaceProof skip followsFrom and the dependent replace names
// nothing.

// replaceBucketSchemas is a bucket with three arguments that force a
// replace: flag, which the provider keeps in state alone; size, which it
// reads from the cloud; and origin, read from the cloud too. issuer is
// computed and new on every create.
func replaceBucketSchemas() map[string]providers.Schema {
	return map[string]providers.Schema{
		"aws_s3_bucket": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":     {Type: cty.String, Computed: true},
			"bucket": {Type: cty.String, Optional: true},
			"tags":   {Type: cty.Map(cty.String), Optional: true},
			"flag":   {Type: cty.Bool, Optional: true},
			"size":   {Type: cty.Number, Optional: true},
			"origin": {Type: cty.String, Optional: true},
			"issuer": {Type: cty.String, Computed: true},
		}}},
	}
}

func replaceBucket(name string, size int64, origin string) cty.Value {
	o := cty.NullVal(cty.String)
	if origin != "" {
		o = cty.StringVal(origin)
	}
	return cty.ObjectVal(map[string]cty.Value{
		"id": cty.StringVal(name), "bucket": cty.StringVal(name),
		"tags": cty.NullVal(cty.Map(cty.String)), "flag": cty.NullVal(cty.Bool),
		"size": cty.NumberIntVal(size), "origin": o,
		"issuer": cty.StringVal("https://issuer.example/" + name),
	})
}

// replaceBucketPlan forces a replace on each of flag, size and origin
// whose planned value differs from the prior one, and plans issuer
// unknown on a create.
func replaceBucketPlan(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
	planned := r.ProposedNewState
	if planned.IsNull() {
		return providers.PlanResourceChangeResponse{PlannedState: planned}
	}
	vals := planned.AsValueMap()
	if r.PriorState.IsNull() {
		vals["id"] = cty.UnknownVal(cty.String)
		vals["issuer"] = cty.UnknownVal(cty.String)
		return providers.PlanResourceChangeResponse{PlannedState: cty.ObjectVal(vals)}
	}
	var replace []cty.Path
	for _, name := range []string{"flag", "size", "origin"} {
		p, v := r.PriorState.GetAttr(name), vals[name]
		if !v.IsKnown() || !v.RawEquals(p) {
			replace = append(replace, cty.GetAttrPath(name))
		}
	}
	return providers.PlanResourceChangeResponse{PlannedState: cty.ObjectVal(vals), RequiresReplace: replace}
}

type replaceCloud struct {
	objects map[string]cty.Value
	applied []string
}

func (c *replaceCloud) provider() *tofu.MockProvider {
	p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
		Provider:      providers.Schema{Block: &configschema.Block{}},
		ResourceTypes: replaceBucketSchemas(),
	}}
	p.ConfigureProviderCalled = true
	p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
		vals := replaceBucket(r.Target.ID, 0, "").AsValueMap()
		for name, v := range vals {
			if name != "id" {
				vals[name] = cty.NullVal(v.Type())
			}
		}
		return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{TypeName: r.TypeName, State: cty.ObjectVal(vals)}}}
	}
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		obj, ok := c.objects[r.PriorState.GetAttr("id").AsString()]
		if !ok {
			return providers.ReadResourceResponse{NewState: cty.NullVal(r.PriorState.Type())}
		}
		// flag is kept in state alone: the read hands back the prior's.
		vals := obj.AsValueMap()
		vals["flag"] = r.PriorState.GetAttr("flag")
		return providers.ReadResourceResponse{NewState: cty.ObjectVal(vals)}
	}
	p.PlanResourceChangeFn = replaceBucketPlan
	p.ApplyResourceChangeFn = func(r providers.ApplyResourceChangeRequest) providers.ApplyResourceChangeResponse {
		c.applied = append(c.applied, r.TypeName)
		return providers.ApplyResourceChangeResponse{NewState: r.PlannedState}
	}
	return p
}

func replacePlanner(cfg *configs.Config) PlanFunc {
	return func(ctx context.Context, state *states.State) (*plans.Plan, tfdiags.Diagnostics) {
		factory := func() (providers.Interface, error) {
			p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
				Provider:      providers.Schema{Block: &configschema.Block{}},
				ResourceTypes: replaceBucketSchemas(),
			}}
			p.PlanResourceChangeFn = replaceBucketPlan
			return p, nil
		}
		core, diags := tofu.NewContext(&tofu.ContextOpts{
			Plugins: plugins.NewLibrary(map[addrs.Provider]providers.Factory{addrs.NewDefaultProvider("aws"): factory}, nil),
		})
		if diags.HasErrors() {
			return nil, diags
		}
		return core.Plan(ctx, cfg, state, &tofu.PlanOpts{Mode: plans.NormalMode, SkipRefresh: true, SetVariables: tofu.InputValues{}})
	}
}

// Three paired buckets. unread's code sets flag, which the provider keeps
// in state alone, so the import read null there: proven. read's code sets
// a size the cloud holds otherwise: the provider reads it, not proven.
// follower's origin reads unread's issuer through a local, known only
// after unread is replaced: it follows from aws_s3_bucket.unread. The bar
// does not hold, as before, and -classify-plan on the same plan's show
// -json gives the same paths, proofs and follows_from.
func TestIDsReplacePaths_dryRunNamesTheProof(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
locals {
  issuer = aws_s3_bucket.unread.issuer
}

resource "aws_s3_bucket" "unread" {
  bucket = "example-unread"
  flag   = false
  size   = 1
}

resource "aws_s3_bucket" "read" {
  bucket = "example-read"
  size   = 3
}

resource "aws_s3_bucket" "follower" {
  bucket = "example-follower"
  size   = 1
  origin = local.issuer
}
`})
	cloud := &replaceCloud{objects: map[string]cty.Value{
		"example-unread":   replaceBucket("example-unread", 1, ""),
		"example-read":     replaceBucket("example-read", 2, ""),
		"example-follower": replaceBucket("example-follower", 1, "https://issuer.example/example-unread"),
	}}
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}
{"address":"aws_s3_bucket.unread","id":"example-unread","from":"hand"}
{"address":"aws_s3_bucket.read","id":"example-read","from":"hand"}
{"address":"aws_s3_bucket.follower","id":"example-follower","from":"hand"}
`))
	if err != nil {
		t.Fatal(err)
	}
	provs := &fakeProviders{provider: cloud.provider()}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: provs},
		Pairs:   pf,
		Plan:    replacePlanner(cfg),
		Schemas: replaceBucketSchemas(),
	})
	if diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", diags.Err())
	}
	if len(cloud.applied) != 0 {
		t.Fatalf("the dry run wrote %v", cloud.applied)
	}
	wantReplaces := []string{"aws_s3_bucket.follower", "aws_s3_bucket.read", "aws_s3_bucket.unread"}
	if !reflect.DeepEqual(rat.Plan.Replaces, wantReplaces) {
		t.Fatalf("replaces = %v, want %v", rat.Plan.Replaces, wantReplaces)
	}
	if rat.BarHolds || !strings.Contains(rat.BarReason, "3 to replace") {
		t.Errorf("bar holds %v (%q): every replace still bars the write", rat.BarHolds, rat.BarReason)
	}

	want := []views.LiveImportIDsReplacePaths{
		{Address: "aws_s3_bucket.follower", Paths: []views.LiveImportIDsReplacePath{
			{Path: "origin", Steps: json.RawMessage(`["origin"]`), Reason: cochange.ReasonUnknown, FollowsFrom: []string{"aws_s3_bucket.unread"}},
		}},
		{Address: "aws_s3_bucket.read", Paths: []views.LiveImportIDsReplacePath{
			{Path: "size", Steps: json.RawMessage(`["size"]`), Reason: cochange.ReasonReadBack},
		}},
		{Address: "aws_s3_bucket.unread", Paths: []views.LiveImportIDsReplacePath{
			{Path: "flag", Steps: json.RawMessage(`["flag"]`), Proven: true},
		}},
	}
	doc := rat.Plan.view()
	if !reflect.DeepEqual(doc.UnreadReplacePaths, want) {
		t.Fatalf("-ids unread_replace_paths:\n got %s\nwant %s", mustJSON(t, doc.UnreadReplacePaths), mustJSON(t, want))
	}

	// The classifier, given the same plan as show -json prints it, with
	// the same schemas and providers.
	changes, err := jsonplan.MarshalResourceChanges(rat.Plan.plan.Changes.Resources, &plugins.Schemas{Providers: map[addrs.Provider]providers.ProviderSchema{
		addrs.NewDefaultProvider("aws"): {ResourceTypes: replaceBucketSchemas()},
	}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"resource_changes": changes})
	if err != nil {
		t.Fatal(err)
	}
	classified, err := ClassifyPlan(context.Background(), ClassifyRequest{Config: cfg, PlanJSON: raw, Schemas: replaceBucketSchemas(), Providers: provs})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(classified.UnreadReplacePaths, doc.UnreadReplacePaths) {
		t.Errorf("-classify-plan and -ids differ:\nclassify %s\n     ids %s", mustJSON(t, classified.UnreadReplacePaths), mustJSON(t, doc.UnreadReplacePaths))
	}
	if !reflect.DeepEqual(classified.Replaces, doc.Replaces) {
		t.Errorf("replaces: classify %v, ids %v", classified.Replaces, doc.Replaces)
	}
}
