// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"strconv"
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

// A project service's identity is its service, with its project as scope;
// its provider imports it by "<project>/<service>", the form its Cloud
// Asset row gives a listed service. The pair names that form, and the -ids
// check compares the configuration in that same form, with the project its
// provider configuration gives when the block sets none: the pair lines up,
// the import block carries it, and the plan after creates nothing. A
// project service carries no labels, so -approve writes nothing for it: its
// configuration finds it again (carrier "configuration"). A pair naming the
// service in another project does not line up.
func TestGoogleProjectService_oneImportIDEverywhere(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": gwServiceConfig})
	schemas := gwSchemas(cfg)
	schemas["google_project_service"].Block.Attributes["project"] = &configschema.Attribute{Type: cty.String, Optional: true, Computed: true}
	addr := mustInstance(t, `google_project_service.this["iam.googleapis.com"]`)
	want := gwProject + "/iam.googleapis.com"

	pres := runGW(t, gwServiceConfig, gwListing(t, nil), nil)
	o := gwOutcomes(pres.Report)[addr.String()]
	if o.status != "paired" || o.id != want {
		t.Fatalf("pair = %+v, want paired on %s", o, want)
	}

	ratify := func(t *testing.T, pairs string, imports bool) (*PairsRatification, PairResult) {
		t.Helper()
		pf, err := ParsePairs("pairs.jsonl", strings.NewReader(pairs))
		if err != nil {
			t.Fatalf("ParsePairs: %s\n%s", err, pairs)
		}
		cloud := &kubeCloud{schemas: schemas, live: map[string]bool{}}
		for _, id := range []string{want, "other-project/iam.googleapis.com", gwProject + "/run.googleapis.com"} {
			cloud.live["google_project_service/"+id] = true
		}
		// The read carries the service's project and name, as the
		// provider's does.
		p := cloud.provider()
		p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
			project, service, _ := strings.Cut(r.Target.ID, "/")
			return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{
				TypeName: r.TypeName,
				State: cty.ObjectVal(map[string]cty.Value{
					"id": cty.StringVal(r.Target.ID), "project": cty.StringVal(project), "service": cty.StringVal(service),
				}),
				Private: []byte(r.Target.ID),
			}}}
		}
		rat, diags := RatifyPairs(context.Background(), PairsRequest{
			Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: p}},
			Pairs:   pf,
			Imports: imports,
			Plan:    googlePlanner(cfg, schemas),
			Schemas: schemas,
		})
		if diags.HasErrors() {
			t.Fatalf("RatifyPairs: %s", diags.Err())
		}
		return rat, resultFor(t, rat, addr.String())
	}

	for _, imports := range []bool{true, false} {
		rat, got := ratify(t, string(pres.File), imports)
		if got.Status == StatusRefused || got.Status == StatusMissing || !strings.Contains(got.Identity, "provider's import form \""+want+"\" matches") {
			t.Errorf("imports %v: %s %q (identity %q), want the configuration's import form to match the pair", imports, got.Status, got.Reason, got.Identity)
		}
		if !rat.Plan.Ran {
			t.Fatalf("imports %v: the plan did not run: %s", imports, rat.Plan.Error)
		}
		for _, c := range rat.Plan.Creates {
			if c == addr.String() {
				t.Errorf("imports %v: the plan creates %s", imports, addr)
			}
		}
		if imports {
			blocks, _ := rat.ImportBlocks()
			found := false
			for _, b := range blocks {
				if b.Addr.Equal(addr) {
					found = true
					if b.ID != want {
						t.Errorf("import block id %q, want %q", b.ID, want)
					}
				}
			}
			if !found {
				t.Errorf("no import block for %s", addr)
			}
			continue
		}
		if got.Carrier != CarrierConfiguration {
			t.Errorf("-ids carrier %q, want %q: a project service has no labels, and its configuration finds it", got.Carrier, CarrierConfiguration)
		}
	}

	other := `{"pairs":"v1"}` + "\n" + `{"address":` + strconv.Quote(addr.String()) + `,"id":"other-project/iam.googleapis.com","from":"hand"}` + "\n"
	if _, got := ratify(t, other, false); got.Status != StatusRefused || !strings.Contains(got.Reason, "does not name the object") {
		t.Errorf("another project's service: %s %q, want refused as not this address's object (identity %q)", got.Status, got.Reason, got.Identity)
	}
}

// googlePlanner plans cfg against the given schemas through a provider that
// proposes the configuration as planned.
func googlePlanner(cfg *configs.Config, schemas map[string]providers.Schema) PlanFunc {
	return func(ctx context.Context, state *states.State) (*plans.Plan, tfdiags.Diagnostics) {
		factory := func() (providers.Interface, error) {
			p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
				Provider:      providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{"project": {Type: cty.String, Optional: true}, "region": {Type: cty.String, Optional: true}}}},
				ResourceTypes: schemas,
			}}
			p.PlanResourceChangeFn = func(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
				return providers.PlanResourceChangeResponse{PlannedState: r.ProposedNewState}
			}
			return p, nil
		}
		core, diags := tofu.NewContext(&tofu.ContextOpts{Plugins: plugins.NewLibrary(map[addrs.Provider]providers.Factory{
			addrs.NewDefaultProvider("google"): factory,
		}, nil)})
		if diags.HasErrors() {
			return nil, diags
		}
		return core.Plan(ctx, cfg, state, &tofu.PlanOpts{Mode: plans.NormalMode, SkipRefresh: true})
	}
}

// A log-based metric's provider imports it by "<project> <name>": the -ids
// check compares the configuration in that form too, with the project from
// its provider configuration.
func TestGoogleLoggingMetric_checkedInItsImportForm(t *testing.T) {
	src := gwServiceConfig + `
resource "google_logging_metric" "errors" {
  name   = "app-errors"
  filter = "severity>=ERROR"
}
`
	cfg := loadIDsConfig(t, map[string]string{"main.tf": src})
	schemas := gwSchemas(cfg)
	m := schemas["google_logging_metric"]
	m.Block.Attributes["project"] = &configschema.Attribute{Type: cty.String, Optional: true, Computed: true}
	m.IdentitySchema = &configschema.Object{Nesting: configschema.NestingSingle, Attributes: map[string]*configschema.Attribute{
		"name":    {Type: cty.String, Required: true},
		"project": {Type: cty.String, Optional: true},
	}}
	schemas["google_logging_metric"] = m
	schemas["google_project_service"].Block.Attributes["project"] = &configschema.Attribute{Type: cty.String, Optional: true, Computed: true}

	id := gwProject + " app-errors"
	cloud := &kubeCloud{schemas: schemas, live: map[string]bool{"google_logging_metric/" + id: true}}
	p := cloud.provider()
	p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
		project, name, _ := strings.Cut(r.Target.ID, " ")
		return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{
			TypeName: r.TypeName,
			State: cty.ObjectVal(map[string]cty.Value{
				"id": cty.StringVal(r.Target.ID), "project": cty.StringVal(project), "name": cty.StringVal(name), "filter": cty.StringVal("severity>=ERROR"),
			}),
			Private: []byte(r.Target.ID),
		}}}
	}
	pairs := `{"pairs":"v1"}` + "\n" + `{"address":"google_logging_metric.errors","id":` + strconv.Quote(id) + `,"from":"hand"}` + "\n"
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(pairs))
	if err != nil {
		t.Fatal(err)
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: p}},
		Pairs:   pf,
		Plan:    googlePlanner(cfg, schemas),
		Schemas: schemas,
	})
	if diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", diags.Err())
	}
	got := resultFor(t, rat, "google_logging_metric.errors")
	if got.Status == StatusRefused || !strings.Contains(got.Identity, "provider's import form \""+id+"\" matches") {
		t.Errorf("%s %q (identity %q), want the import form to match", got.Status, got.Reason, got.Identity)
	}
}
