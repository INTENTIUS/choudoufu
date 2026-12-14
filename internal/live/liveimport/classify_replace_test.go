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

	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/cochange"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
)

// replaceSchema is a placeholder type with a top-level and a nested
// argument the provider keeps in state alone (flag, access[*].bootstrap,
// option[*].enabled), one it reads from the cloud (size) and a sensitive
// one (secret).
func replaceSchema() providers.Schema {
	return providers.Schema{Block: &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"id":     {Type: cty.String, Computed: true},
			"name":   {Type: cty.String, Required: true},
			"flag":   {Type: cty.Bool, Optional: true},
			"size":   {Type: cty.Number, Optional: true},
			"secret": {Type: cty.String, Optional: true, Sensitive: true},
		},
		BlockTypes: map[string]*configschema.NestedBlock{
			"access": {Nesting: configschema.NestingList, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{
				"mode":      {Type: cty.String, Optional: true},
				"bootstrap": {Type: cty.Bool, Optional: true},
			}}},
			"option": {Nesting: configschema.NestingSet, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{
				"label":   {Type: cty.String, Optional: true},
				"enabled": {Type: cty.Bool, Optional: true},
			}}},
		},
	}}
}

// replaceCloudProvider answers a read with the cloud's object, except
// for the arguments it keeps in state alone, which it takes from the prior
// state as a provider does for an argument its API never returns.
func replaceCloudProvider(t *testing.T, cloud map[string]string) *tofu.MockProvider {
	ty := replaceSchema().Block.ImpliedType()
	p := &tofu.MockProvider{ConfigureProviderCalled: true}
	p.GetProviderSchemaResponse = &providers.GetProviderSchemaResponse{ResourceTypes: map[string]providers.Schema{"example_cluster": replaceSchema()}}
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		raw, ok := cloud[r.PriorState.GetAttr("id").AsString()]
		if !ok {
			t.Fatalf("read of an object the cloud lacks: %#v", r.PriorState)
		}
		live, err := afterValue(ty, json.RawMessage(raw), nil)
		if err != nil {
			t.Fatal(err)
		}
		vals := live.AsValueMap()
		vals["flag"] = r.PriorState.GetAttr("flag")
		if a, pa := vals["access"], r.PriorState.GetAttr("access"); a.LengthInt() == 1 && pa.LengthInt() == 1 {
			e := a.Index(cty.NumberIntVal(0)).AsValueMap()
			e["bootstrap"] = pa.Index(cty.NumberIntVal(0)).GetAttr("bootstrap")
			vals["access"] = cty.ListVal([]cty.Value{cty.ObjectVal(e)})
		}
		if o, po := vals["option"], r.PriorState.GetAttr("option"); o.LengthInt() == 1 && po.LengthInt() == 1 {
			e := o.AsValueSlice()[0].AsValueMap()
			e["enabled"] = po.AsValueSlice()[0].GetAttr("enabled")
			vals["option"] = cty.SetVal([]cty.Value{cty.ObjectVal(e)})
		}
		return providers.ReadResourceResponse{NewState: cty.ObjectVal(vals)}
	}
	return p
}

// The import read the provider's own defaults (flag true, bootstrap true,
// enabled true) where the cloud returns nothing; the code says false. The
// plan replaces the object over those, and the forcing arguments the
// provider keeps in state alone are proven at the top level and through a
// list block and a set block. size, which the provider reads from the
// cloud, is not proven; secret is sensitive and is never proven or shown.
// The update beside it stays the only update changing no value.
func TestClassifyPlan_replaceForcingPathsUnread(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "example_cluster" "main" {}
resource "example_cluster" "other" {}
`})
	read := `{"id":"c-main","name":"main","flag":true,"size":2,"secret":"example-secret-before","access":[{"mode":"API","bootstrap":true}],"option":[{"label":"a","enabled":true}]}`
	planned := `{"id":"c-main","name":"main","flag":false,"size":3,"secret":"example-secret-after","access":[{"mode":"API","bootstrap":false}],"option":[{"label":"a","enabled":false}]}`
	otherRead := `{"id":"c-other","name":"other","flag":true,"size":1,"secret":null,"access":[],"option":[]}`
	otherPlanned := `{"id":"c-other","name":"other","flag":false,"size":1,"secret":null,"access":[],"option":[]}`
	raw := []byte(`{"resource_changes":[
{"address":"example_cluster.main","mode":"managed","type":"example_cluster","change":{"actions":["delete","create"],"importing":{"id":"c-main"},
 "before":` + read + `,"after":` + planned + `,"after_unknown":{"id":true},
 "before_sensitive":{"secret":true,"access":[{}],"option":[{}]},"after_sensitive":{"secret":true,"access":[{}],"option":[{}]},
 "replace_paths":[["flag"],["access",0,"bootstrap"],["option",{"label":"a","enabled":false},"enabled"],["size"],["secret"]]}},
{"address":"example_cluster.other","mode":"managed","type":"example_cluster","change":{"actions":["update"],
 "before":` + otherRead + `,"after":` + otherPlanned + `,"after_unknown":{}}}]}`)
	prov := replaceCloudProvider(t, map[string]string{"c-main": read, "c-other": otherRead})
	got, err := ClassifyPlan(context.Background(), ClassifyRequest{Config: cfg, PlanJSON: raw,
		Schemas: map[string]providers.Schema{"example_cluster": replaceSchema()}, Providers: &fakeProviders{provider: prov}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Replace != 1 || !reflect.DeepEqual(got.Replaces, []string{"example_cluster.main"}) || got.Update != 1 {
		t.Fatalf("plan = %+v", got)
	}
	wantQuiet := []views.LiveImportIDsQuietUpdate{noValueChange(views.LiveImportIDsQuietUpdate{Address: "example_cluster.other", Classes: []string{views.LiveImportUpdateUnreadOnly}, UnreadOnly: []string{"flag"}, AttributeClasses: map[string]string{"flag": views.LiveImportUpdateUnreadOnly}})}
	if !reflect.DeepEqual(got.NoValueChange, wantQuiet) || len(got.Quiet) != 0 {
		t.Errorf("no value change = %+v\nwant %+v (a replace is never among them)\nquiet = %+v", got.NoValueChange, wantQuiet, got.Quiet)
	}
	want := []views.LiveImportIDsReplacePaths{{Address: "example_cluster.main", Paths: []views.LiveImportIDsReplacePath{
		{Path: "flag", Steps: json.RawMessage(`["flag"]`), Proven: true},
		{Path: "access[0].bootstrap", Steps: json.RawMessage(`["access",0,"bootstrap"]`), Proven: true},
		{Path: "option[...].enabled", Steps: json.RawMessage(`["option",null,"enabled"]`), Proven: true},
		{Path: "size", Steps: json.RawMessage(`["size"]`), Reason: cochange.ReasonReadBack},
		{Path: "secret", Steps: json.RawMessage(`["secret"]`), Reason: replaceReasonSensitive},
	}}}
	if !reflect.DeepEqual(got.UnreadReplacePaths, want) {
		t.Errorf("unread_replace_paths:\n got %s\nwant %s", mustJSON(t, got.UnreadReplacePaths), mustJSON(t, want))
	}
	doc := mustJSON(t, got)
	if strings.Contains(doc, "example-secret") {
		t.Errorf("the document shows a sensitive value: %s", doc)
	}
}

// A forcing path whose proof cannot run is named with its reason: the
// planned value known only after the apply, and a run with no provider.
func TestClassifyPlan_replaceProofThatCannotRun(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `resource "example_cluster" "main" {}`})
	read := `{"id":"c-main","name":"main","flag":true,"size":2,"secret":null,"access":[{"mode":"API","bootstrap":true}],"option":[]}`
	planned := `{"id":"c-main","name":"main","flag":false,"size":null,"secret":null,"access":[{"mode":"API","bootstrap":false}],"option":[]}`
	raw := []byte(`{"resource_changes":[{"address":"example_cluster.main","mode":"managed","type":"example_cluster","change":{"actions":["create","delete"],
 "before":` + read + `,"after":` + planned + `,"after_unknown":{"size":true},
 "replace_paths":[["size"],["access",0,"bootstrap"]]}}]}`)
	got, err := ClassifyPlan(context.Background(), ClassifyRequest{Config: cfg, PlanJSON: raw,
		Schemas: map[string]providers.Schema{"example_cluster": replaceSchema()}})
	if err != nil {
		t.Fatal(err)
	}
	want := []views.LiveImportIDsReplacePaths{{Address: "example_cluster.main", Paths: []views.LiveImportIDsReplacePath{
		{Path: "size", Steps: json.RawMessage(`["size"]`), Reason: cochange.ReasonUnknown},
		{Path: "access[0].bootstrap", Steps: json.RawMessage(`["access",0,"bootstrap"]`), Reason: cochange.ReasonNoProvider},
	}}}
	if !reflect.DeepEqual(got.UnreadReplacePaths, want) {
		t.Errorf("unread_replace_paths:\n got %s\nwant %s", mustJSON(t, got.UnreadReplacePaths), mustJSON(t, want))
	}
	if len(got.Quiet) != 0 || len(got.NoValueChange) != 0 {
		t.Errorf("quiet = %+v, no value change = %+v, want none", got.Quiet, got.NoValueChange)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
