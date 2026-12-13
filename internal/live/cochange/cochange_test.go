// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package cochange

import (
	"context"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
)

func testSchema() providers.Schema {
	return providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":     {Type: cty.String, Computed: true},
		"flag":   {Type: cty.Bool, Optional: true},
		"size":   {Type: cty.Number, Optional: true},
		"secret": {Type: cty.String, Optional: true, Sensitive: true},
		"data":   {Type: cty.Map(cty.String), Optional: true},
	}}}
}

func testObject(flag, size, secret, data cty.Value) cty.Value {
	return cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("example"), "flag": flag, "size": size, "secret": secret, "data": data})
}

// stateOnlyProvider reads the live object with the attributes named taken
// from the prior state, as a provider does for an argument it never reads
// from the cloud.
func stateOnlyProvider(live cty.Value, stateOnly ...string) providers.Interface {
	p := &tofu.MockProvider{ConfigureProviderCalled: true}
	p.GetProviderSchemaResponse = &providers.GetProviderSchemaResponse{ResourceTypes: map[string]providers.Schema{"example_thing": testSchema()}}
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		vals := live.AsValueMap()
		for _, name := range stateOnly {
			vals[name] = r.PriorState.GetAttr(name)
		}
		return providers.ReadResourceResponse{NewState: cty.ObjectVal(vals)}
	}
	return p
}

func TestSettle(t *testing.T) {
	nullData := cty.NullVal(cty.Map(cty.String))
	prior := testObject(cty.NullVal(cty.Bool), cty.NumberIntVal(1), cty.NullVal(cty.String), nullData)
	cases := map[string]struct {
		planned   cty.Value
		stateOnly []string
		want      cty.Value
	}{
		"a value kept only in state is put back": {
			planned:   testObject(cty.True, cty.NumberIntVal(1), cty.NullVal(cty.String), nullData),
			stateOnly: []string{"flag"},
			want:      prior,
		},
		"a value the provider reads from the cloud stays": {
			planned: testObject(cty.True, cty.NumberIntVal(1), cty.NullVal(cty.String), nullData),
			want:    testObject(cty.True, cty.NumberIntVal(1), cty.NullVal(cty.String), nullData),
		},
		"a sensitive value stays whatever the reads say": {
			planned:   testObject(cty.NullVal(cty.Bool), cty.NumberIntVal(1), cty.StringVal("example"), nullData),
			stateOnly: []string{"secret"},
			want:      testObject(cty.NullVal(cty.Bool), cty.NumberIntVal(1), cty.StringVal("example"), nullData),
		},
		"a map stays: it is sent whole": {
			planned:   testObject(cty.NullVal(cty.Bool), cty.NumberIntVal(1), cty.NullVal(cty.String), cty.MapVal(map[string]cty.Value{"k": cty.StringVal("v")})),
			stateOnly: []string{"data"},
			want:      testObject(cty.NullVal(cty.Bool), cty.NumberIntVal(1), cty.NullVal(cty.String), cty.MapVal(map[string]cty.Value{"k": cty.StringVal("v")})),
		},
		"only the proven value of two is put back": {
			planned:   testObject(cty.True, cty.NumberIntVal(2), cty.NullVal(cty.String), nullData),
			stateOnly: []string{"flag"},
			want:      testObject(cty.NullVal(cty.Bool), cty.NumberIntVal(2), cty.NullVal(cty.String), nullData),
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			o := Object{Provider: stateOnlyProvider(prior, tc.stateOnly...), TypeName: "example_thing", Schema: testSchema()}
			got := Settle(context.Background(), o, prior, tc.planned, func(a, b cty.Value) bool { return a.RawEquals(b) })
			if !got.RawEquals(tc.want) {
				t.Errorf("Settle = %#v, want %#v", got, tc.want)
			}
		})
	}
}
