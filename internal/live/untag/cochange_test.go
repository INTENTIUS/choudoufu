// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package untag

import (
	"context"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/providers"
)

// The release judges a co-change the way the stamp does (cochange.Settle):
// a single value the provider keeps only in state, which the plan fills
// with its default, is released with the label; a value the provider reads
// back from the cloud, or a sensitive one, is refused as before.
//
// Proving it red: make settled return resp unchanged and
// TestRelease_coChangeKeptOnlyInStateIsReleased fails with "would also
// change flag".

func coChangeSchema() providers.Schema {
	s := configMapSchema()
	s.Block.Attributes["flag"] = &configschema.Attribute{Type: cty.Bool, Optional: true}
	s.Block.Attributes["secret"] = &configschema.Attribute{Type: cty.String, Optional: true, Sensitive: true}
	return s
}

func coChangeObject() cty.Value {
	vals := configMapObject(map[string]string{"app": "web", markers.TagEstate: "smoke-k8s"}).AsValueMap()
	vals["flag"] = cty.NullVal(cty.Bool)
	vals["secret"] = cty.NullVal(cty.String)
	return cty.ObjectVal(vals)
}

// coChangeCluster plans fill into every null it names, and reads the live
// object back with the attributes in stateOnly taken from the prior state.
func coChangeCluster(fill map[string]cty.Value, stateOnly ...string) *fakeCluster {
	c := newFakeCluster("kubernetes_config_map_v1", coChangeSchema(), coChangeObject())
	c.planHook = func(v cty.Value) cty.Value {
		vals := v.AsValueMap()
		for name, def := range fill {
			if vals[name].IsNull() {
				vals[name] = def
			}
		}
		return cty.ObjectVal(vals)
	}
	c.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		vals := c.live.AsValueMap()
		for _, name := range stateOnly {
			vals[name] = r.PriorState.GetAttr(name)
		}
		return providers.ReadResourceResponse{NewState: cty.ObjectVal(vals)}
	}
	return c
}

func TestRelease_coChangeKeptOnlyInStateIsReleased(t *testing.T) {
	c := coChangeCluster(map[string]cty.Value{"flag": cty.True}, "flag")
	for _, dry := range []bool{true, false} {
		var out Outcome
		if dry {
			res, _ := ReleaseEstate(context.Background(), c, nil, "smoke-k8s", true, []Target{configMapTarget()})
			out = res.Outcomes[0]
		} else {
			res, _ := Release(context.Background(), c, nil, testKey, "smoke-k8s", []Target{configMapTarget()})
			out = res.Outcomes[0]
		}
		if !out.OK {
			t.Fatalf("dry run %v: outcome = %s, want released: the proof shows flag is kept only in state", dry, out)
		}
	}
	if c.applied != 1 {
		t.Fatalf("applied %d times, want once (the dry run writes nothing)", c.applied)
	}
	if got, _ := markers.LabelsOf(c.live); got[markers.TagEstate] != "" {
		t.Errorf("labels after release = %v, want the estate label gone", got)
	}
}

func TestRelease_coChangeTheProofDoesNotCoverIsRefused(t *testing.T) {
	cases := map[string]struct {
		fill      map[string]cty.Value
		stateOnly []string
		want      string
	}{
		"a default the provider reads back": {
			fill: map[string]cty.Value{"flag": cty.True},
			want: "flag (null -> cty.True)",
		},
		"a sensitive value kept only in state": {
			fill:      map[string]cty.Value{"secret": cty.StringVal("example")},
			stateOnly: []string{"secret"},
			want:      "secret",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := coChangeCluster(tc.fill, tc.stateOnly...)
			res, _ := Release(context.Background(), c, nil, testKey, "smoke-k8s", []Target{configMapTarget()})
			out := res.Outcomes[0]
			if out.OK || c.applied != 0 {
				t.Fatalf("outcome = %s, applied %d; want a refusal with no write", out, c.applied)
			}
			if !strings.Contains(out.Detail, "would also change") || !strings.Contains(out.Detail, tc.want) {
				t.Errorf("the refusal does not name %s: %s", tc.want, out.Detail)
			}
		})
	}
}
