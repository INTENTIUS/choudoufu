// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package identity

import (
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
)

// The Cloudflare row table admits its types on the record rung, and the
// record holds the import string the provider takes, composed from the
// applied object: the shapes the Cloudflare estate's run paired. The ids
// here are synthetic.
func TestCloudflareRecordCarriedTypesComposeTheirImportIDs(t *testing.T) {
	str := func(req, opt, comp bool) *configschema.Attribute {
		return &configschema.Attribute{Type: cty.String, Required: req, Optional: opt, Computed: comp}
	}
	tests := []struct {
		typ   string
		attrs map[string]*configschema.Attribute
		obj   map[string]cty.Value
		want  string
		ok    bool
	}{
		{
			typ:   "cloudflare_dns_record",
			attrs: map[string]*configschema.Attribute{"id": str(false, false, true), "zone_id": str(true, false, false), "name": str(true, false, false)},
			obj:   map[string]cty.Value{"id": cty.StringVal("rec1"), "zone_id": cty.StringVal("zone1"), "name": cty.StringVal("api")},
			want:  "zone1/rec1", ok: true,
		},
		{
			typ:   "cloudflare_r2_bucket",
			attrs: map[string]*configschema.Attribute{"id": str(false, false, true), "account_id": str(true, false, false), "name": str(true, false, false), "jurisdiction": str(false, true, true)},
			obj:   map[string]cty.Value{"id": cty.StringVal("cs1-data"), "account_id": cty.StringVal("acct1"), "name": cty.StringVal("cs1-data"), "jurisdiction": cty.StringVal("default")},
			want:  "acct1/cs1-data/default", ok: true,
		},
		{
			typ:   "cloudflare_ruleset",
			attrs: map[string]*configschema.Attribute{"id": str(false, false, true), "account_id": str(false, true, false), "zone_id": str(false, true, false)},
			obj:   map[string]cty.Value{"id": cty.StringVal("rs1"), "account_id": cty.NullVal(cty.String), "zone_id": cty.StringVal("zone1")},
			want:  "zones/zone1/rs1", ok: true,
		},
		{
			typ:   "cloudflare_zero_trust_access_group",
			attrs: map[string]*configschema.Attribute{"id": str(false, false, true), "account_id": str(false, true, false), "zone_id": str(false, true, false)},
			obj:   map[string]cty.Value{"id": cty.StringVal("g1"), "account_id": cty.StringVal("acct1"), "zone_id": cty.NullVal(cty.String)},
			want:  "accounts/acct1/g1", ok: true,
		},
		// Both scopes set: which one the import means cannot be told, so
		// no record.
		{
			typ:   "cloudflare_zero_trust_access_application",
			attrs: map[string]*configschema.Attribute{"id": str(false, false, true), "account_id": str(false, true, false), "zone_id": str(false, true, false)},
			obj:   map[string]cty.Value{"id": cty.StringVal("a1"), "account_id": cty.StringVal("acct1"), "zone_id": cty.StringVal("zone1")},
			ok:    false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.typ, func(t *testing.T) {
			schema := providers.Schema{Block: &configschema.Block{Attributes: tc.attrs}}
			if !IsMarkerless(tc.typ) {
				t.Fatalf("%s is not markerless", tc.typ)
			}
			if !LocatedType(tc.typ, map[string]providers.Schema{tc.typ: schema}) {
				t.Fatalf("%s is not admitted on the record rung", tc.typ)
			}
			plan, ok := LocatedIdentityPlanFor(tc.typ, schema)
			if !ok || !plan.Composed() {
				t.Fatalf("plan = %+v, %v", plan, ok)
			}
			got, ok := plan.ComposedImportID(cty.ObjectVal(tc.obj))
			if ok != tc.ok || got != tc.want {
				t.Errorf("import id = %q, %v; want %q, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

// A declared attribute the schema does not carry as a string leaves the
// type unadmitted rather than recording a partial id.
func TestCloudflareRecordCarriedTypeRefusesASchemaThatDisagrees(t *testing.T) {
	schema := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id": {Type: cty.String, Computed: true},
	}}}
	if LocatedType("cloudflare_dns_record", map[string]providers.Schema{"cloudflare_dns_record": schema}) {
		t.Error("admitted with no zone_id in the schema")
	}
}
