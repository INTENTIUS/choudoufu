// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plugins"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

// A generated key whose only copy was the lost state, read by a live
// object that holds its value in a sensitive argument: the shape of a
// tls_private_key and tls_self_signed_cert written into a Kubernetes TLS
// Secret. hashicorp/tls imports neither type, so no pair and no derivation
// supplies the old key ([generatedForms] has no tls row), and the plan makes
// a new one. These tests pin today's answer: the reader's update writes the
// live secret, it is a writing update naming the sensitive argument, it is
// never quiet, and the bar does not hold. The same holds for a saved plan
// classified with -classify-plan, where a plan under the estate with no
// record for the key creates it and updates its reader.

const generatedSecretRoot = `
resource "tls_private_key" "default" {
  algorithm = "ECDSA"
}

resource "aws_ssm_parameter" "tls" {
  name  = "tls"
  type  = "SecureString"
  value = tls_private_key.default.private_key_pem
}
`

func generatedSecretSchemas() map[string]providers.Schema {
	s := idsSchemas()
	s["tls_private_key"] = providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":              {Type: cty.String, Computed: true},
		"algorithm":       {Type: cty.String, Required: true},
		"private_key_pem": {Type: cty.String, Computed: true, Sensitive: true},
	}}}
	return s
}

func generatedSecretPlanner(cfg *configs.Config) PlanFunc {
	return func(ctx context.Context, state *states.State) (*plans.Plan, tfdiags.Diagnostics) {
		factory := func() (providers.Interface, error) {
			p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
				Provider:      providers.Schema{Block: &configschema.Block{}},
				ResourceTypes: generatedSecretSchemas(),
			}}
			p.PlanResourceChangeFn = func(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
				if !r.PriorState.IsNull() || r.ProposedNewState.IsNull() {
					return providers.PlanResourceChangeResponse{PlannedState: r.ProposedNewState}
				}
				attrs := r.ProposedNewState.AsValueMap()
				for name, a := range generatedSecretSchemas()[r.TypeName].Block.Attributes {
					if a.Computed && attrs[name].IsNull() {
						attrs[name] = cty.UnknownVal(a.Type)
					}
				}
				return providers.PlanResourceChangeResponse{PlannedState: cty.ObjectVal(attrs)}
			}
			return p, nil
		}
		core, diags := tofu.NewContext(&tofu.ContextOpts{Plugins: plugins.NewLibrary(map[addrs.Provider]providers.Factory{
			addrs.NewDefaultProvider("aws"): factory,
			addrs.NewDefaultProvider("tls"): factory,
		}, nil)})
		if diags.HasErrors() {
			return nil, diags
		}
		return core.Plan(ctx, cfg, state, &tofu.PlanOpts{Mode: plans.NormalMode, SkipRefresh: true, SetVariables: tofu.InputValues{}})
	}
}

func TestIDs_generatedKeyRewritesTheSecretThatHoldsIt(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": generatedSecretRoot})
	cloud := &idsCloud{}
	cloud.put("aws_ssm_parameter", cty.ObjectVal(map[string]cty.Value{
		"id": cty.StringVal("tls"), "name": cty.StringVal("tls"), "type": cty.StringVal("SecureString"),
		"value": cty.StringVal("-----BEGIN EC PRIVATE KEY-----placeholder-----END EC PRIVATE KEY-----"),
	}))
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}
{"address":"aws_ssm_parameter.tls","id":"tls","from":"hand"}
`))
	if err != nil {
		t.Fatal(err)
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
		Pairs:   pf,
		Plan:    generatedSecretPlanner(cfg),
	})
	if diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", diags.Err())
	}
	doc := rat.Document(false, nil)

	if doc.BarHolds {
		t.Errorf("the bar holds with a generated key to create and a secret it rewrites")
	}
	if !slices.Contains(doc.Plan.Creates, "tls_private_key.default") {
		t.Errorf("the key is not planned as a create: %+v", doc.Plan.Creates)
	}
	if len(doc.Plan.Generated) != 1 || doc.Plan.Generated[0].Address != "tls_private_key.default" {
		t.Fatalf("generated = %+v", doc.Plan.Generated)
	}
	if c := doc.Plan.Generated[0].Consumers; len(c) != 1 || c[0].Address != "aws_ssm_parameter.tls" || c[0].Action != "update" {
		t.Errorf("the key's reader is not listed as updated in place: %+v", c)
	}
	for _, q := range append(doc.Plan.Quiet, doc.Plan.NoValueChange...) {
		if q.Address == "aws_ssm_parameter.tls" {
			t.Fatalf("the update that rewrites the live secret is reported quiet or changing no value: %+v", q)
		}
	}
	var writing bool
	for _, w := range doc.Plan.Writing {
		if w.Address == "aws_ssm_parameter.tls" {
			writing = true
			if !slices.Contains(w.Sensitive, "value") {
				t.Errorf("the writing update does not name the sensitive argument it rewrites: %+v", w)
			}
		}
	}
	if !writing {
		t.Errorf("the reader's update is not a writing update: writing %+v, computed unknown %+v", doc.Plan.Writing, doc.Plan.ComputedUnknown)
	}
	if !strings.Contains(doc.BarReason, "tls_private_key.default") {
		t.Errorf("the bar's reason does not name the generated key:\n%s", doc.BarReason)
	}
}

// The same plan saved under the estate, the key with no record: the key is
// created and the reader's sensitive value goes unknown. -classify-plan
// names it a writing update with its sensitive argument, never quiet.
func TestClassifyPlan_generatedKeyReaderIsWriting(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": generatedSecretRoot})
	raw := []byte(`{"resource_changes":[
{"address":"tls_private_key.default","mode":"managed","type":"tls_private_key","change":{"actions":["create"],
"before":null,"after":{"algorithm":"ECDSA"},"after_unknown":{"id":true,"private_key_pem":true},
"before_sensitive":false,"after_sensitive":{"private_key_pem":true}}},
{"address":"aws_ssm_parameter.tls","mode":"managed","type":"aws_ssm_parameter","change":{"actions":["update"],
"before":{"id":"tls","name":"tls","type":"SecureString","value":"placeholder"},
"after":{"id":"tls","name":"tls","type":"SecureString"},
"after_unknown":{"value":true},
"before_sensitive":{"value":true},"after_sensitive":{"value":true}}}]}`)
	got, err := ClassifyPlan(context.Background(), ClassifyRequest{Config: cfg, PlanJSON: raw, Schemas: generatedSecretSchemas()})
	if err != nil {
		t.Fatal(err)
	}
	if got.Create != 1 || got.Update != 1 {
		t.Fatalf("plan = %+v", got)
	}
	if len(got.Quiet) != 0 || len(got.NoValueChange) != 0 || len(got.ComputedUnknown) != 0 {
		t.Fatalf("the reader's update is quiet, changing no value or computed-unknown: quiet %+v, no value change %+v, computed unknown %+v", got.Quiet, got.NoValueChange, got.ComputedUnknown)
	}
	if len(got.Writing) != 1 || got.Writing[0].Address != "aws_ssm_parameter.tls" || !slices.Contains(got.Writing[0].Sensitive, "value") {
		t.Errorf("writing = %+v; want the reader, naming value as sensitive", got.Writing)
	}
}
