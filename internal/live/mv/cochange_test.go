// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package mv

import (
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/providers"
)

// live-mv judges a co-change the way the marker write and live-release do
// (cochange.Settle, in checkPlan): a single value the provider keeps only
// in state, which the plan fills from a default, is accepted; the same
// value read from the cloud, or a sensitive one, is refused as before.
//
// Proving it red: drop the cochange.Settle call in checkPlan and the
// proven case is refused naming flag.

// coChangeGoogleCloud is the google test cloud with two more arguments the
// plan fills when null: flag, and secret, which is sensitive. stateOnly
// names those the read takes from the prior rather than the cloud.
func coChangeGoogleCloud(t *testing.T, fill map[string]cty.Value, stateOnly ...string) *labelTestCluster {
	t.Helper()
	schema := googleTestSchema()
	schema.Block.Attributes["flag"] = &configschema.Attribute{Type: cty.Bool, Optional: true, Computed: true}
	schema.Block.Attributes["secret"] = &configschema.Attribute{Type: cty.String, Optional: true, Computed: true, Sensitive: true}
	vals := googleTestMarked("app", "").AsValueMap()
	vals["flag"] = cty.NullVal(cty.Bool)
	vals["secret"] = cty.NullVal(cty.String)
	object := cty.ObjectVal(vals)

	cloud := newGoogleTestCloud(t, object, func(v cty.Value) cty.Value {
		m := v.AsValueMap()
		for name, def := range fill {
			if m[name].IsNull() {
				m[name] = def
			}
		}
		return cty.ObjectVal(m)
	})
	cloud.GetProviderSchemaResponse.ResourceTypes = map[string]providers.Schema{googleTestType: schema}
	cloud.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		cloud.reads++
		out := cloud.object.AsValueMap()
		prior, _ := r.PriorState.UnmarkDeep()
		for _, name := range stateOnly {
			out[name] = prior.GetAttr(name)
		}
		return providers.ReadResourceResponse{NewState: cty.ObjectVal(out)}
	}
	return cloud
}

func TestMove_CoChangeJudgedByTheUnreadProof(t *testing.T) {
	old := mustAddr(t, googleTestType+".logs")
	renamed := mustAddr(t, googleTestType+".archive")
	marked := func(c *labelTestCluster) {
		vals := c.object.AsValueMap()
		eff := vals[markers.GoogleEffectiveLabelsAttr].AsValueMap()
		eff[markers.TagAddress] = cty.StringVal(markers.GoogleAddressValue(old))
		vals[markers.GoogleEffectiveLabelsAttr] = cty.MapVal(eff)
		c.object = cty.ObjectVal(vals)
	}

	t.Run("a value kept only in state is written", func(t *testing.T) {
		cloud := coChangeGoogleCloud(t, map[string]cty.Value{"flag": cty.True}, "flag")
		marked(cloud)
		res, diags := Move(t.Context(), googleTestRequest(cloud, googleTestConfig(t, "archive"), old, renamed, "", "app"))
		if diags.HasErrors() {
			t.Fatalf("the rename was refused: %s", diags.Err())
		}
		if !res.Written || cloud.applies != 1 {
			t.Fatalf("Written = %v, applies = %d; want the rename written once", res.Written, cloud.applies)
		}
		if got := cloud.object.GetAttr("flag"); !got.RawEquals(cty.True) {
			t.Errorf("flag after the write = %#v, want the plan as the provider gave it", got)
		}
	})

	cases := map[string]struct {
		fill      map[string]cty.Value
		stateOnly []string
		want      string
	}{
		"a default the provider reads back": {
			fill: map[string]cty.Value{"flag": cty.True},
			want: "flag",
		},
		"a sensitive value kept only in state": {
			fill:      map[string]cty.Value{"secret": cty.StringVal("example")},
			stateOnly: []string{"secret"},
			want:      "secret",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cloud := coChangeGoogleCloud(t, tc.fill, tc.stateOnly...)
			marked(cloud)
			_, diags := Move(t.Context(), googleTestRequest(cloud, googleTestConfig(t, "archive"), old, renamed, "", "app"))
			if got := RefusalFrom(diags); got != RefusalPlanChangesMoreThanTags {
				t.Fatalf("refusal code = %q, want %q: %v", got, RefusalPlanChangesMoreThanTags, diags.Err())
			}
			if !strings.Contains(diags.Err().Error(), tc.want) {
				t.Errorf("the refusal does not name %s:\n%s", tc.want, diags.Err())
			}
			if cloud.applies != 0 {
				t.Errorf("a refused rename wrote: %d applies", cloud.applies)
			}
		})
	}
}
