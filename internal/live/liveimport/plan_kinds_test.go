// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plugins"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/tofu"
)

// The data folder's dataset after import, as a recovery walk applied it:
// the plan set delete_contents_on_destroy, which the provider never reads
// back, and moved terraform_labels under unchanged effective_labels. The
// classifier called it quiet; the apply called the provider's update, and
// the cloud recorded a new modification time and etag. These objects run
// the same plan through the engine's own apply, and each kind is told by
// whether the apply calls the provider:
//
//   - curated, the walk's shape: no value a read shows changes, and the
//     apply calls the provider, so it is under no_value_change_updates and
//     never quiet_updates;
//   - marked: the same value, now sensitive through a variable; the apply
//     records the mark in state and calls no provider, so it is quiet;
//   - renamed: a value the provider reads from the cloud changes, so it is
//     writing, and the apply calls the provider.
func TestClassifyUpdates_kindFollowsWhetherTheApplyCallsTheProvider(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
variable "secret" {
  type      = string
  default   = "example-value"
  sensitive = true
}

resource "example_dataset" "curated" {
  name                       = "curated"
  description                = "cloud"
  delete_contents_on_destroy = true
  labels                     = { env = "prod" }
}

resource "example_dataset" "marked" {
  name        = "marked"
  description = "cloud"
  secret      = var.secret
}

resource "example_dataset" "renamed" {
  name        = "renamed"
  description = "mine"
}
`})
	schema := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":                         {Type: cty.String, Computed: true},
		"name":                       {Type: cty.String, Required: true},
		"description":                {Type: cty.String, Optional: true},
		"secret":                     {Type: cty.String, Optional: true},
		"delete_contents_on_destroy": {Type: cty.Bool, Optional: true},
		"labels":                     {Type: cty.Map(cty.String), Optional: true},
		"terraform_labels":           {Type: cty.Map(cty.String), Computed: true},
		"effective_labels":           {Type: cty.Map(cty.String), Computed: true},
	}}}
	prod := cty.MapVal(map[string]cty.Value{"env": cty.StringVal("prod")})
	// The objects as the import read them: the cloud holds the env label,
	// the provider's own record of configured labels is empty, and the
	// arguments the provider keeps in state alone are null.
	imported := func(name string, labels cty.Value, secret cty.Value) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{
			"id": cty.StringVal(name), "name": cty.StringVal(name), "description": cty.StringVal("cloud"),
			"secret": secret, "delete_contents_on_destroy": cty.NullVal(cty.Bool),
			"labels": labels, "terraform_labels": cty.MapValEmpty(cty.String), "effective_labels": prod,
		})
	}
	objects := map[string]cty.Value{
		"curated": imported("curated", prod, cty.NullVal(cty.String)),
		"marked":  imported("marked", cty.NullVal(cty.Map(cty.String)), cty.StringVal("example-value")),
		"renamed": imported("renamed", cty.NullVal(cty.Map(cty.String)), cty.NullVal(cty.String)),
	}
	var applied []string
	provider := func() *tofu.MockProvider {
		p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
			Provider:      providers.Schema{Block: &configschema.Block{}},
			ResourceTypes: map[string]providers.Schema{"example_dataset": schema},
		}}
		p.ConfigureProviderCalled = true
		// The read takes description and the labels from the cloud, and
		// keeps delete_contents_on_destroy and secret as the prior state
		// had them.
		p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
			vals := r.PriorState.AsValueMap()
			cloud := objects[vals["id"].AsString()]
			vals["description"] = cloud.GetAttr("description")
			vals["effective_labels"] = cloud.GetAttr("effective_labels")
			return providers.ReadResourceResponse{NewState: cty.ObjectVal(vals)}
		}
		// terraform_labels is the configuration's labels; effective_labels
		// stays what the cloud holds.
		p.PlanResourceChangeFn = func(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
			if r.ProposedNewState.IsNull() {
				return providers.PlanResourceChangeResponse{PlannedState: r.ProposedNewState}
			}
			vals := r.ProposedNewState.AsValueMap()
			if l := vals["labels"]; !l.IsNull() {
				vals["terraform_labels"] = l
			} else {
				vals["terraform_labels"] = cty.MapValEmpty(cty.String)
			}
			vals["effective_labels"] = r.PriorState.GetAttr("effective_labels")
			return providers.PlanResourceChangeResponse{PlannedState: cty.ObjectVal(vals)}
		}
		p.ApplyResourceChangeFn = func(r providers.ApplyResourceChangeRequest) providers.ApplyResourceChangeResponse {
			applied = append(applied, r.PriorState.GetAttr("id").AsString())
			return providers.ApplyResourceChangeResponse{NewState: r.PlannedState}
		}
		return p
	}

	provAddr := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("example")}
	state := states.BuildState(func(s *states.SyncState) {
		for name, obj := range objects {
			addr := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: "example_dataset", Name: name}.Instance(addrs.NoKey).Absolute(addrs.RootModuleInstance)
			src, err := (&states.ResourceInstanceObject{Value: obj, Status: states.ObjectReady}).Encode(schema.Block.ImpliedType(), 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			s.SetResourceInstanceCurrent(addr, src, provAddr, addrs.NoKey)
		}
	})
	core, diags := tofu.NewContext(&tofu.ContextOpts{
		Plugins: plugins.NewLibrary(map[addrs.Provider]providers.Factory{
			addrs.NewDefaultProvider("example"): func() (providers.Interface, error) { return provider(), nil },
		}, nil),
	})
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	plan, diags := core.Plan(context.Background(), cfg, state, &tofu.PlanOpts{Mode: plans.NormalMode, SkipRefresh: true, SetVariables: tofu.InputValues{
		"secret": {Value: cty.StringVal("example-value"), SourceType: tofu.ValueFromCaller},
	}})
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}

	holds := map[string]*held{}
	reader := provider()
	for _, rcs := range plan.Changes.Resources {
		if rcs.Action != plans.Update {
			t.Fatalf("%s is planned %s, want an update", rcs.Addr, rcs.Action)
		}
		holds[rcs.Addr.String()] = &held{addr: rcs.Addr, providerAddr: provAddr, schema: schema,
			obj: liveObject{live: objects[rcs.Addr.Resource.Resource.Name]}, provider: reader}
	}
	if len(holds) != 3 {
		t.Fatalf("planned updates %v, want three", holds)
	}
	uc := classifyUpdates(context.Background(), cfg, plan, holds, nil)

	wantQuiet := []views.LiveImportIDsQuietUpdate{{Address: "example_dataset.marked", Classes: []string{views.LiveImportUpdateUnreadOnly},
		UnreadOnly: []string{"secret"}, AttributeClasses: map[string]string{"secret": views.LiveImportUpdateUnreadOnly}}}
	if !reflect.DeepEqual(uc.Quiet, wantQuiet) {
		t.Errorf("quiet:\n got %+v\nwant %+v", uc.Quiet, wantQuiet)
	}
	wantNoValue := []views.LiveImportIDsQuietUpdate{noValueChange(views.LiveImportIDsQuietUpdate{
		Address: "example_dataset.curated", Classes: []string{views.LiveImportUpdateUnreadOnly, views.LiveImportUpdateMergedViewUnchanged},
		UnreadOnly: []string{"delete_contents_on_destroy"}, MergedViewUnchanged: []string{"terraform_labels.env:effective_labels"},
		AttributeClasses: map[string]string{"delete_contents_on_destroy": views.LiveImportUpdateUnreadOnly, "terraform_labels.env": views.LiveImportUpdateMergedViewUnchanged},
	})}
	if !reflect.DeepEqual(uc.NoValueChange, wantNoValue) {
		t.Errorf("no value change:\n got %+v\nwant %+v", uc.NoValueChange, wantNoValue)
	}
	wantWriting := []views.LiveImportIDsWritingUpdate{{Address: "example_dataset.renamed", Attributes: []string{"description"}}}
	if !reflect.DeepEqual(uc.Writing, wantWriting) {
		t.Errorf("writing:\n got %+v\nwant %+v", uc.Writing, wantWriting)
	}

	// The engine's apply of the same plan: a provider call for every
	// update outside quiet_updates, and none for the quiet one.
	if _, diags := core.Apply(context.Background(), plan, cfg, nil); diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	sort.Strings(applied)
	if want := []string{"curated", "renamed"}; !reflect.DeepEqual(applied, want) {
		t.Errorf("the apply called the provider for %v, want %v", applied, want)
	}
}

// An argument the provider never reads back is sent to the cloud when it
// is sensitive (a password the API takes and never returns), so an update
// changing one is writing, whatever the reads say: a plan that would change
// a live secret is never quiet and never changing no value.
func TestClassifyUpdates_unreadSensitiveArgumentIsWriting(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `resource "example_database" "main" {}`})
	schema := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":       {Type: cty.String, Computed: true},
		"password": {Type: cty.String, Optional: true, Sensitive: true},
	}}}
	addr, diags := addrs.ParseAbsResourceInstanceStr("example_database.main")
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	provAddr := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("example")}
	before := cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("db"), "password": cty.NullVal(cty.String)})
	after := cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("db"), "password": cty.StringVal("example-password")})
	rc := &plans.ResourceInstanceChange{Addr: addr, PrevRunAddr: addr, ProviderAddr: provAddr, Change: plans.Change{Action: plans.Update, Before: before, After: after}}
	src, err := rc.Encode(&schema)
	if err != nil {
		t.Fatal(err)
	}
	plan := &plans.Plan{Changes: plans.NewChanges()}
	plan.Changes.Resources = append(plan.Changes.Resources, src)
	// The read keeps password as the prior state had it: the unread proof
	// alone would hold.
	p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
		Provider:      providers.Schema{Block: &configschema.Block{}},
		ResourceTypes: map[string]providers.Schema{"example_database": schema},
	}}
	p.ConfigureProviderCalled = true
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		return providers.ReadResourceResponse{NewState: r.PriorState}
	}
	holds := map[string]*held{addr.String(): {addr: addr, providerAddr: provAddr, schema: schema, obj: liveObject{live: before}, provider: p}}
	uc := classifyUpdates(context.Background(), cfg, plan, holds, nil)
	if len(uc.Quiet) != 0 || len(uc.NoValueChange) != 0 {
		t.Errorf("quiet %+v, no value change %+v; want none", uc.Quiet, uc.NoValueChange)
	}
	want := []views.LiveImportIDsWritingUpdate{{Address: "example_database.main", Attributes: []string{"password"}, Sensitive: []string{"password"}, Unasked: []string{"password"}}}
	if !reflect.DeepEqual(uc.Writing, want) {
		t.Errorf("writing:\n got %+v\nwant %+v", uc.Writing, want)
	}
}
