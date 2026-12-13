// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
)

const diagTarget = "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/rg/providers/Microsoft.ServiceBus/namespaces/bus"

// diagSettingProvider imports and reads one diagnostic setting, by its
// "<target>|<name>" id only, as the provider does.
func diagSettingProvider(name string) providers.Interface {
	schema := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":                 {Type: cty.String, Computed: true},
		"name":               {Type: cty.String, Required: true},
		"target_resource_id": {Type: cty.String, Required: true},
	}}}
	id := diagTarget + "|" + name
	obj := cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal(id), "name": cty.StringVal(name), "target_resource_id": cty.StringVal(diagTarget)})
	p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
		Provider:      providers.Schema{Block: &configschema.Block{}},
		ResourceTypes: map[string]providers.Schema{"azurerm_monitor_diagnostic_setting": schema},
	}}
	p.ConfigureProviderCalled = true
	p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
		if r.Target.ID != id {
			var resp providers.ImportResourceStateResponse
			resp.Diagnostics = resp.Diagnostics.Append(fmt.Errorf("parsing %q: not a diagnostic setting id", r.Target.ID))
			return resp
		}
		return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{TypeName: r.TypeName, State: obj}}}
	}
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		return providers.ReadResourceResponse{NewState: obj}
	}
	return p
}

// A diagnostic setting's import id is "<target>|<name>", and its rendered
// identity is the ARM form of the same two parts, which the provider does
// not import. The object the pair read carries both parts as the
// configuration gives them, so the two line up. A setting of another name
// on the same target does not.
func TestIDs_twoSpellingsOfOneIDLineUp(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "azurerm_monitor_diagnostic_setting" "bus" {
  name               = "qfl-prod-bus"
  target_resource_id = "` + diagTarget + `"
}
`})
	for _, tc := range []struct {
		live string
		ok   bool
	}{{"qfl-prod-bus", true}, {"other", false}} {
		rat := ratifyPairsWith(t, diagSettingProvider(tc.live), cfg,
			`{"address":"azurerm_monitor_diagnostic_setting.bus","id":"`+diagTarget+`|`+tc.live+`","from":"log:setup.log:9"}`)
		r := rat.Results[0]
		refused := r.Status == StatusRefused
		if refused == tc.ok {
			t.Errorf("live %s: status %s, reason %q, identity %q", tc.live, r.Status, r.Reason, r.Identity)
		}
		if tc.ok && !strings.Contains(r.Identity, "name one object") {
			t.Errorf("identity = %q, want the two spellings named", r.Identity)
		}
	}
}

// ratifyPairsWith is the -ids dry run over lines with p as every provider,
// and no plan.
func ratifyPairsWith(t *testing.T, p providers.Interface, cfg *configs.Config, lines ...string) *PairsRatification {
	t.Helper()
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+strings.Join(lines, "\n")+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: p}},
		Pairs:   pf,
		Schemas: p.GetProviderSchema(context.Background()).ResourceTypes,
	})
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	return rat
}
