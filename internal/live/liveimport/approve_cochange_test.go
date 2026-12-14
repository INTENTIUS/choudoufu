// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plugins"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

// approve_cochange.go: a marker write whose plan also fills a single value
// the provider keeps only in state is written, because the unread-argument
// proof shows that value writes nothing; every co-change the proof does
// not cover is refused as before; and the dry run reports the refusal
// -approve would make, with the same words, so a run with such a pair
// writes nothing at all.
//
// Proving it red: make quietCoChanges return resp unchanged and
// TestApproveCoChange_stateOnlyDefaultIsWritten fails at FAILED; drop the
// refuseAtApprove call in RatifyPairs and
// TestIDsCoChange_dryRunAndApproveAgree finds the bar holding and -approve
// stamping the clean pair alone.

// coChangeSchema is a label-surface object with two single values the
// plan fills when they are null: flag, and secret, which is sensitive.
func coChangeSchema() providers.Schema {
	s := configMapSchema()
	s.Block.Attributes["flag"] = &configschema.Attribute{Type: cty.Bool, Optional: true, Computed: true}
	s.Block.Attributes["secret"] = &configschema.Attribute{Type: cty.String, Optional: true, Computed: true, Sensitive: true}
	return s
}

func coChangeObject() cty.Value {
	vals := configMapObject(map[string]string{"app": "web"}).AsValueMap()
	vals["flag"] = cty.NullVal(cty.Bool)
	vals["secret"] = cty.NullVal(cty.String)
	return cty.ObjectVal(vals)
}

// coChangeProvider plans fill (attribute -> default) into every null it
// names, and reads the live object back with the attributes in stateOnly
// taken from the prior state, as a provider does for an argument it never
// reads from the cloud.
func coChangeProvider(live cty.Value, fill map[string]cty.Value, stateOnly ...string) *labelCapturingProvider {
	p := newLabelCapturingProvider()
	p.planHook = func(v cty.Value) cty.Value {
		vals := v.AsValueMap()
		for name, def := range fill {
			if vals[name].IsNull() {
				vals[name] = def
			}
		}
		return cty.ObjectVal(vals)
	}
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		vals := live.AsValueMap()
		for _, name := range stateOnly {
			vals[name] = r.PriorState.GetAttr(name)
		}
		return providers.ReadResourceResponse{NewState: cty.ObjectVal(vals)}
	}
	return p
}

func coChangeEligible(p *labelCapturingProvider) *eligible {
	return withServingCluster(&eligible{residuable: residuable{
		provider: p,
		schema:   coChangeSchema(),
		typeName: "example_labelled",
		applied:  coChangeObject(),
		identity: cty.NilVal,
	}, labelled: true})
}

func TestApproveCoChange_stateOnlyDefaultIsWritten(t *testing.T) {
	p := coChangeProvider(coChangeObject(), map[string]cty.Value{"flag": cty.True}, "flag")
	out := approveOne(context.Background(), testEstate, mustAddr(t, "example_labelled.app"), coChangeEligible(p), "")
	if out.Outcome != OutcomeStamped {
		t.Fatalf("outcome = %s (%s), want STAMPED: the proof shows flag is kept only in state", out.Outcome, out.Detail)
	}
	if p.applyCount != 1 || !p.appliedObject.GetAttr("flag").RawEquals(cty.True) {
		t.Errorf("applied %d times with flag %#v, want once with the plan as the provider gave it", p.applyCount, p.appliedObject.GetAttr("flag"))
	}
}

func TestApproveCoChange_everyOtherCoChangeIsRefused(t *testing.T) {
	cases := map[string]struct {
		fill      map[string]cty.Value
		stateOnly []string
		hook      func(cty.Value) cty.Value
		want      string
	}{
		// A default filling a null the reads do not prove unread
		// (default_fills_null): the provider reads flag from the cloud.
		"a default the provider reads back": {
			fill: map[string]cty.Value{"flag": cty.True},
			want: "flag (null -> cty.True)",
		},
		// The reads would prove it, and it is sensitive.
		"a sensitive value kept only in state": {
			fill:      map[string]cty.Value{"secret": cty.StringVal("example")},
			stateOnly: []string{"secret"},
			want:      "secret",
		},
		// flag is proven; data, a map sent whole, is not.
		"a proven value beside a map change": {
			fill:      map[string]cty.Value{"flag": cty.True},
			stateOnly: []string{"flag"},
			hook: func(v cty.Value) cty.Value {
				vals := v.AsValueMap()
				vals["data"] = cty.MapVal(map[string]cty.Value{"greeting": cty.StringVal("changed")})
				return cty.ObjectVal(vals)
			},
			want: "data",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := coChangeProvider(coChangeObject(), tc.fill, tc.stateOnly...)
			if tc.hook != nil {
				fill := p.planHook
				p.planHook = func(v cty.Value) cty.Value { return tc.hook(fill(v)) }
			}
			out := approveOne(context.Background(), testEstate, mustAddr(t, "example_labelled.app"), coChangeEligible(p), "")
			if out.Outcome != OutcomeFailed || !strings.Contains(out.Detail, tc.want) || !strings.Contains(out.Detail, "labels-only write") {
				t.Fatalf("outcome = %s (%s), want FAILED as a labels-only write naming %s", out.Outcome, out.Detail, tc.want)
			}
			if p.applyCount != 0 {
				t.Errorf("applied %d times, want 0", p.applyCount)
			}
		})
	}
}

// The -ids gate, end to end: two buckets, the second of which the plan
// fills flag on.

func coChangeBucketSchemas() map[string]providers.Schema {
	return map[string]providers.Schema{
		"aws_s3_bucket": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":     {Type: cty.String, Computed: true},
			"bucket": {Type: cty.String, Optional: true},
			"tags":   {Type: cty.Map(cty.String), Optional: true},
			"flag":   {Type: cty.Bool, Optional: true, Computed: true},
		}}},
	}
}

const coChangeFilled = "example-filled"

// coChangePlan fills flag on the filled bucket alone.
func coChangePlan(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
	planned := r.ProposedNewState
	if planned.IsNull() {
		return providers.PlanResourceChangeResponse{PlannedState: planned}
	}
	vals := planned.AsValueMap()
	if b := vals["bucket"]; b.IsKnown() && !b.IsNull() && b.AsString() == coChangeFilled && vals["flag"].IsNull() {
		vals["flag"] = cty.True
	}
	return providers.PlanResourceChangeResponse{PlannedState: cty.ObjectVal(vals)}
}

type coChangeCloud struct {
	objects   map[string]cty.Value
	stateOnly bool
	applied   []string
}

func (c *coChangeCloud) provider() *tofu.MockProvider {
	p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
		Provider:      providers.Schema{Block: &configschema.Block{}},
		ResourceTypes: coChangeBucketSchemas(),
	}}
	p.ConfigureProviderCalled = true
	p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
		return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{
			TypeName: r.TypeName,
			State: cty.ObjectVal(map[string]cty.Value{
				"id": cty.StringVal(r.Target.ID), "bucket": cty.NullVal(cty.String),
				"tags": cty.NullVal(cty.Map(cty.String)), "flag": cty.NullVal(cty.Bool),
			}),
		}}}
	}
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		obj, ok := c.objects[r.PriorState.GetAttr("id").AsString()]
		if !ok {
			return providers.ReadResourceResponse{NewState: cty.NullVal(r.PriorState.Type())}
		}
		if c.stateOnly {
			vals := obj.AsValueMap()
			vals["flag"] = r.PriorState.GetAttr("flag")
			obj = cty.ObjectVal(vals)
		}
		return providers.ReadResourceResponse{NewState: obj}
	}
	p.PlanResourceChangeFn = coChangePlan
	p.ApplyResourceChangeFn = func(r providers.ApplyResourceChangeRequest) providers.ApplyResourceChangeResponse {
		id := r.PriorState.GetAttr("id").AsString()
		c.objects[id] = r.PlannedState
		c.applied = append(c.applied, id)
		return providers.ApplyResourceChangeResponse{NewState: r.PlannedState}
	}
	return p
}

func coChangePlanner(cfg *configs.Config) PlanFunc {
	return func(ctx context.Context, state *states.State) (*plans.Plan, tfdiags.Diagnostics) {
		factory := func() (providers.Interface, error) {
			p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
				Provider:      providers.Schema{Block: &configschema.Block{}},
				ResourceTypes: coChangeBucketSchemas(),
			}}
			p.PlanResourceChangeFn = coChangePlan
			return p, nil
		}
		core, diags := tofu.NewContext(&tofu.ContextOpts{
			Plugins: plugins.NewLibrary(map[addrs.Provider]providers.Factory{addrs.NewDefaultProvider("aws"): factory}, nil),
		})
		if diags.HasErrors() {
			return nil, diags
		}
		return core.Plan(ctx, cfg, state, &tofu.PlanOpts{Mode: plans.NormalMode, SkipRefresh: true, SetVariables: tofu.InputValues{}})
	}
}

func coChangeBucket(name string) cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"id": cty.StringVal(name), "bucket": cty.StringVal(name),
		"tags": cty.NullVal(cty.Map(cty.String)), "flag": cty.NullVal(cty.Bool),
	})
}

func TestIDsCoChange_dryRunAndApproveAgree(t *testing.T) {
	const plain, filled = "aws_s3_bucket.plain", "aws_s3_bucket.filled"
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "aws_s3_bucket" "plain" {
  bucket = "example-plain"
}

resource "aws_s3_bucket" "filled" {
  bucket = "` + coChangeFilled + `"
}
`})
	pairs := `{"pairs":"v1"}
{"address":"aws_s3_bucket.plain","id":"example-plain","from":"hand"}
{"address":"aws_s3_bucket.filled","id":"` + coChangeFilled + `","from":"hand"}
`
	run := func(t *testing.T, stateOnly bool) (*coChangeCloud, *PairsRatification) {
		t.Helper()
		cloud := &coChangeCloud{stateOnly: stateOnly, objects: map[string]cty.Value{
			"example-plain": coChangeBucket("example-plain"),
			coChangeFilled:  coChangeBucket(coChangeFilled),
		}}
		pf, err := ParsePairs("pairs.jsonl", strings.NewReader(pairs))
		if err != nil {
			t.Fatal(err)
		}
		rat, diags := RatifyPairs(context.Background(), PairsRequest{
			Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
			Pairs:   pf,
			Plan:    coChangePlanner(cfg),
		})
		if diags.HasErrors() {
			t.Fatalf("RatifyPairs: %s", diags.Err())
		}
		if len(cloud.applied) != 0 {
			t.Fatalf("the dry run wrote %v", cloud.applied)
		}
		return cloud, rat
	}

	t.Run("a co-change the proof covers", func(t *testing.T) {
		cloud, rat := run(t, true)
		for _, a := range []string{plain, filled} {
			if r := resultFor(t, rat, a); r.Status == StatusRefused || r.Carrier != CarrierTags {
				t.Errorf("%s: %s %q (%s), want a tag write", a, r.Status, r.Carrier, r.Reason)
			}
		}
		if !rat.BarHolds {
			t.Fatalf("the bar does not hold: %s", rat.BarReason)
		}
		rep := approvePairs(t, rat)
		for _, a := range []string{plain, filled} {
			if got := outcomeFor(rep, a); got != OutcomeStamped {
				t.Errorf("%s: -approve %s, want STAMPED as the dry run said", a, got)
			}
		}
		if len(cloud.applied) != 2 {
			t.Errorf("applied %v, want both buckets", cloud.applied)
		}
	})

	t.Run("a co-change the proof does not cover", func(t *testing.T) {
		cloud, rat := run(t, false)
		r := resultFor(t, rat, filled)
		if r.Status != StatusRefused || !strings.Contains(r.Reason, "flag (null -> cty.True)") || r.Carrier != "" || len(r.Tags) != 0 {
			t.Fatalf("%s: %s %q tags %v (%s), want REFUSED naming flag with no carrier", filled, r.Status, r.Carrier, r.Tags, r.Reason)
		}
		// The same words -approve's own write reports for it.
		addr := mustAddr(t, filled)
		if got := approveOne(context.Background(), testEstate, addr, rat.eligible[filled], rat.migrationSlots()[filled]); got.Outcome != OutcomeFailed || got.Detail != r.Reason {
			t.Errorf("approveOne: %s %q, want FAILED with the dry run's reason %q", got.Outcome, got.Detail, r.Reason)
		}
		if p := resultFor(t, rat, plain); p.Status == StatusRefused || p.Carrier != CarrierTags {
			t.Errorf("%s: %s (%s), want it still listed as a tag write", plain, p.Status, p.Reason)
		}
		if rat.BarHolds || !strings.Contains(rat.BarReason, filled) {
			t.Fatalf("bar holds %v (%s), want it down naming %s", rat.BarHolds, rat.BarReason, filled)
		}
		doc := rat.Document(false, nil)
		if doc.Counts.Refused != 1 || doc.Counts.WouldWrite != 1 {
			t.Errorf("counts %+v, want one refused and one to tag", doc.Counts)
		}
		if rep := approvePairs(t, rat); rep != nil {
			t.Errorf("-approve reported %+v, want no write at all", rep.Outcomes)
		}
		if len(cloud.applied) != 0 {
			t.Errorf("applied %v; one refused pair stops every write", cloud.applied)
		}
	})
}

// The dry run asks a manifest's own write whether it would refuse: the
// cluster read and the server's dry run of the patch run, the real patch
// never does, and the refusal is approveManifest's own words. Proving it
// red: put the manifested arm back to answering "" and every refusing case
// reads no refusal.
func TestWouldRefuse_manifestAsksItsOwnWrite(t *testing.T) {
	webhook := func(u *unstructured.Unstructured) {
		unstructured.SetNestedField(u.Object, "rewritten-by-the-webhook", "spec", "image")
	}
	cases := map[string]struct {
		cluster *fakeCluster
		want    string
	}{
		"a clean write":                     {&fakeCluster{object: liveCronTab(nil)}, ""},
		"already labelled":                  {&fakeCluster{object: liveCronTab(map[string]string{markers.TagEstate: testEstate})}, ""},
		"a mutating webhook rewrites more":  {&fakeCluster{object: liveCronTab(nil), mutate: webhook}, "spec.image"},
		"the server refuses the patch":      {&fakeCluster{object: liveCronTab(nil), rejects: "admission denied"}, "admission denied"},
		"another estate's label":            {&fakeCluster{object: liveCronTab(map[string]string{markers.TagEstate: "other-estate"})}, "owned by another estate"},
		"the cluster serves no such object": {&fakeCluster{object: liveCronTab(nil), absent: true}, "serves no object"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			addr := mustAddr(t, "kubernetes_manifest.crontab")
			r := &Ratification{Estate: testEstate, eligible: map[string]*eligible{addr.String(): manifestEligible(tc.cluster, "")}}
			got := r.wouldRefuse(context.Background(), addr, "")
			if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
				t.Errorf("wouldRefuse = %q, want %q", got, tc.want)
			}
			if tc.cluster.realRuns != 0 {
				t.Errorf("the dry run sent the real patch %d time(s)", tc.cluster.realRuns)
			}
		})
	}

	// No cluster client: -approve refuses with the reason, and so does the
	// dry run.
	addr := mustAddr(t, "kubernetes_manifest.crontab")
	r := &Ratification{Estate: testEstate, eligible: map[string]*eligible{addr.String(): manifestEligible(nil, "")}}
	if got := r.wouldRefuse(context.Background(), addr, ""); !strings.Contains(got, "no kubeconfig") {
		t.Errorf("wouldRefuse with no cluster client = %q", got)
	}
}
