// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"reflect"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/lang/marks"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
)

const quietConfig = `
provider "aws" {
  default_tags {
    tags = { team = "platform" }
  }
}

resource "aws_s3_bucket" "a" {}
resource "aws_s3_bucket" "b" {}
resource "aws_s3_bucket" "c" {}
resource "aws_s3_bucket" "d" {}
resource "aws_s3_bucket" "e" {}
`

func quietSchema() providers.Schema {
	return providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":            {Type: cty.String, Computed: true},
		"force_destroy": {Type: cty.Bool, Optional: true},
		"description":   {Type: cty.String, Optional: true},
		"tags":          {Type: cty.Map(cty.String), Optional: true},
		"tags_all":      {Type: cty.Map(cty.String), Optional: true, Computed: true},
	}}}
}

// quietObject is one bucket's value; nil arguments are null.
func quietObject(id string, forceDestroy *bool, description string, tags map[string]string) cty.Value {
	fd := cty.NullVal(cty.Bool)
	if forceDestroy != nil {
		fd = cty.BoolVal(*forceDestroy)
	}
	tagVal := func(m map[string]string) cty.Value {
		if m == nil {
			return cty.NullVal(cty.Map(cty.String))
		}
		if len(m) == 0 {
			return cty.MapValEmpty(cty.String)
		}
		vals := map[string]cty.Value{}
		for k, v := range m {
			vals[k] = cty.StringVal(v)
		}
		return cty.MapVal(vals)
	}
	return cty.ObjectVal(map[string]cty.Value{
		"id":            cty.StringVal(id),
		"force_destroy": fd,
		"description":   cty.StringVal(description),
		"tags":          tagVal(tags),
		"tags_all":      cty.MapVal(map[string]cty.Value{"team": cty.StringVal("platform")}),
	})
}

// The provider reads description ("cloud") and the tags (none of the
// block's own) from the cloud, and keeps
// force_destroy as the prior state had it, as a provider does with an
// argument that only steers its own behaviour.
func quietProvider() *tofu.MockProvider {
	p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
		Provider:      providers.Schema{Block: &configschema.Block{}},
		ResourceTypes: map[string]providers.Schema{"aws_s3_bucket": quietSchema()},
	}}
	p.ConfigureProviderCalled = true
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		vals := r.PriorState.AsValueMap()
		vals["description"] = cty.StringVal("cloud")
		vals["tags"] = cty.MapValEmpty(cty.String)
		return providers.ReadResourceResponse{NewState: cty.ObjectVal(vals)}
	}
	return p
}

func TestQuietUpdates_unreadArgumentsAndDefaultTags(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": quietConfig})
	schema := quietSchema()
	provAddr := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("aws")}
	yes := true
	type upd struct{ before, after cty.Value }
	changes := map[string]upd{
		// force_destroy is never read back.
		"a": {quietObject("a", nil, "cloud", map[string]string{}), quietObject("a", &yes, "cloud", map[string]string{})},
		// The block's own tag repeats the default with its value.
		"b": {quietObject("b", nil, "cloud", map[string]string{}), quietObject("b", nil, "cloud", map[string]string{"team": "platform"})},
		// description is read from the cloud: a real change.
		"c": {quietObject("c", nil, "cloud", map[string]string{}), quietObject("c", nil, "mine", map[string]string{})},
		// Both quiet classes at once.
		"d": {quietObject("d", nil, "cloud", map[string]string{}), quietObject("d", &yes, "cloud", map[string]string{"team": "platform"})},
		// A tag of the same key with another value writes to the cloud.
		"e": {quietObject("e", nil, "cloud", map[string]string{}), quietObject("e", nil, "cloud", map[string]string{"team": "other"})},
	}
	plan := &plans.Plan{Changes: plans.NewChanges()}
	holds := map[string]*held{}
	provider := quietProvider()
	for name, u := range changes {
		addr, diags := addrs.ParseAbsResourceInstanceStr("aws_s3_bucket." + name)
		if diags.HasErrors() {
			t.Fatal(diags.Err())
		}
		rc := &plans.ResourceInstanceChange{Addr: addr, PrevRunAddr: addr, ProviderAddr: provAddr, Change: plans.Change{Action: plans.Update, Before: u.before, After: u.after}}
		src, err := rc.Encode(&schema)
		if err != nil {
			t.Fatal(err)
		}
		plan.Changes.Resources = append(plan.Changes.Resources, src)
		holds[addr.String()] = &held{addr: addr, providerAddr: provAddr, schema: schema, obj: liveObject{live: u.before}, provider: provider}
	}

	got := quietUpdates(context.Background(), cfg, plan, holds)
	want := []views.LiveImportIDsQuietUpdate{
		{Address: "aws_s3_bucket.a", Classes: []string{views.LiveImportUpdateUnreadOnly}, UnreadOnly: []string{"force_destroy"}},
		{Address: "aws_s3_bucket.b", Classes: []string{views.LiveImportUpdateDefaultTagsOverlap}, DefaultTagsOverlap: []string{"tags.team"}},
		{Address: "aws_s3_bucket.d", Classes: []string{views.LiveImportUpdateUnreadOnly, views.LiveImportUpdateDefaultTagsOverlap}, UnreadOnly: []string{"force_destroy"}, DefaultTagsOverlap: []string{"tags.team"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("quiet updates:\n got %+v\nwant %+v", got, want)
	}
}

// An update whose only difference is a value the import read without its
// sensitivity (a secret version's secret_data, which the plan marks
// sensitive) writes nothing. It is unread_only, naming the attribute,
// and never an update with no attribute.
func TestQuietUpdates_sensitivityAloneIsUnreadOnly(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `resource "google_secret_manager_secret_version" "v" {}`})
	schema := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":          {Type: cty.String, Computed: true},
		"secret_data": {Type: cty.String, Optional: true, Sensitive: true},
	}}}
	addr, diags := addrs.ParseAbsResourceInstanceStr("google_secret_manager_secret_version.v")
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	provAddr := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("google")}
	before := cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("v1"), "secret_data": cty.StringVal("s")})
	after := cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("v1"), "secret_data": cty.StringVal("s").Mark(marks.Sensitive)})
	rc := &plans.ResourceInstanceChange{Addr: addr, PrevRunAddr: addr, ProviderAddr: provAddr, Change: plans.Change{Action: plans.Update, Before: before, After: after}}
	src, err := rc.Encode(&schema)
	if err != nil {
		t.Fatal(err)
	}
	plan := &plans.Plan{Changes: plans.NewChanges()}
	plan.Changes.Resources = append(plan.Changes.Resources, src)
	holds := map[string]*held{addr.String(): {addr: addr, providerAddr: provAddr, schema: schema, obj: liveObject{live: before}}}
	got := quietUpdates(context.Background(), cfg, plan, holds)
	want := []views.LiveImportIDsQuietUpdate{{Address: addr.String(), Classes: []string{views.LiveImportUpdateUnreadOnly}, UnreadOnly: []string{"secret_data"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("quiet updates:\n got %+v\nwant %+v", got, want)
	}
}

// A Secret's metadata block, planned with an annotation the provider
// filters from its read: the second read hands it back, yet the apply
// sends the whole annotations map and removes the annotation a
// controller set. A block's members cannot be told unread, so the update
// is not quiet; a lone bool beside it, set the same way, is.
func TestQuietUpdates_aBlockIsNeverUnreadOnly(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "kubernetes_secret_v1" "token" {}
resource "kubernetes_secret_v1" "flag" {}
`})
	schema := providers.Schema{Block: &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"id":                             {Type: cty.String, Computed: true},
			"wait_for_service_account_token": {Type: cty.Bool, Optional: true},
		},
		BlockTypes: map[string]*configschema.NestedBlock{
			"metadata": {Nesting: configschema.NestingList, MinItems: 1, MaxItems: 1, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{
				"name":        {Type: cty.String, Required: true},
				"annotations": {Type: cty.Map(cty.String), Optional: true},
			}}},
		},
	}}
	obj := func(id string, annotations map[string]string, wait cty.Value) cty.Value {
		ann := cty.MapValEmpty(cty.String)
		if len(annotations) > 0 {
			m := map[string]cty.Value{}
			for k, v := range annotations {
				m[k] = cty.StringVal(v)
			}
			ann = cty.MapVal(m)
		}
		return cty.ObjectVal(map[string]cty.Value{
			"id":                             cty.StringVal(id),
			"wait_for_service_account_token": wait,
			"metadata":                       cty.ListVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{"name": cty.StringVal(id), "annotations": ann})}),
		})
	}
	provAddr := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("kubernetes")}
	// The read keeps what the prior state held for both arguments, as a
	// provider that filters kubernetes.io annotations does.
	provider := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
		Provider:      providers.Schema{Block: &configschema.Block{}},
		ResourceTypes: map[string]providers.Schema{"kubernetes_secret_v1": schema},
	}}
	provider.ConfigureProviderCalled = true
	provider.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		return providers.ReadResourceResponse{NewState: r.PriorState}
	}
	sa := map[string]string{"kubernetes.io/service-account.name": "deployer"}
	changes := map[string][2]cty.Value{
		"token": {obj("token", nil, cty.NullVal(cty.Bool)), obj("token", sa, cty.True)},
		"flag":  {obj("flag", nil, cty.NullVal(cty.Bool)), obj("flag", nil, cty.True)},
	}
	plan := &plans.Plan{Changes: plans.NewChanges()}
	holds := map[string]*held{}
	for name, c := range changes {
		addr, diags := addrs.ParseAbsResourceInstanceStr("kubernetes_secret_v1." + name)
		if diags.HasErrors() {
			t.Fatal(diags.Err())
		}
		rc := &plans.ResourceInstanceChange{Addr: addr, PrevRunAddr: addr, ProviderAddr: provAddr, Change: plans.Change{Action: plans.Update, Before: c[0], After: c[1]}}
		src, err := rc.Encode(&schema)
		if err != nil {
			t.Fatal(err)
		}
		plan.Changes.Resources = append(plan.Changes.Resources, src)
		holds[addr.String()] = &held{addr: addr, providerAddr: provAddr, schema: schema, obj: liveObject{live: c[0]}, provider: provider}
	}
	got := quietUpdates(context.Background(), cfg, plan, holds)
	want := []views.LiveImportIDsQuietUpdate{
		{Address: "kubernetes_secret_v1.flag", Classes: []string{views.LiveImportUpdateUnreadOnly}, UnreadOnly: []string{"wait_for_service_account_token"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("quiet updates:\n got %+v\nwant %+v", got, want)
	}
}
