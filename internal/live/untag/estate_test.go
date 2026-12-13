// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package untag

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/providers"
)

// live-release's write: every marker key this estate's tofu-estate guards,
// in one tags-only write, and nothing else.

const releaseEstate = "prod"

var errDenied = errors.New("AccessDenied: not authorized to perform tag:UntagResources")

func vpcSchema() providers.Schema {
	return providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":         {Type: cty.String, Computed: true},
		"cidr_block": {Type: cty.String, Required: true},
		"tags":       {Type: cty.Map(cty.String), Optional: true},
	}}}
}

func vpcObject(tags map[string]string) cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"id":         cty.StringVal("vpc-0abc"),
		"cidr_block": cty.StringVal("10.0.0.0/16"),
		"tags":       labelMap(tags),
	})
}

func vpcTarget() Target {
	return Target{TypeName: "aws_vpc", ImportID: "vpc-0abc", ProviderType: "aws"}
}

func liveTags(t *testing.T, v cty.Value) map[string]string {
	t.Helper()
	tags, ok := markers.TagsOf(v)
	if !ok {
		t.Fatalf("no tags on %#v", v)
	}
	return tags
}

func TestReleaseEstate_RemovesEveryMarkerKeyAndNothingElse(t *testing.T) {
	c := newFakeCluster("aws_vpc", vpcSchema(), vpcObject(map[string]string{
		"Name":                     "main",
		"team":                     "net",
		markers.TagEstate:          releaseEstate,
		markers.TagAddress:         "module.net.aws_vpc.main",
		markers.ContinuationTag(2): "rest",
		markers.TagSlot:            "0",
	}))

	res, diags := ReleaseEstate(context.Background(), c, nil, releaseEstate, false, []Target{vpcTarget()})
	if diags.HasErrors() {
		t.Fatalf("diags: %v", diags.Err())
	}
	o := res.Outcomes[0]
	if !o.OK || !o.Carried {
		t.Fatalf("outcome %s, want released and carried", o)
	}
	want := []string{markers.TagAddress, markers.ContinuationTag(2), markers.TagEstate, markers.TagSlot}
	if !reflect.DeepEqual(o.Keys, want) {
		t.Fatalf("keys %v, want %v", o.Keys, want)
	}
	if c.applied != 1 {
		t.Fatalf("%d applies, want one write for every key", c.applied)
	}
	if got := liveTags(t, c.live); !reflect.DeepEqual(got, map[string]string{"Name": "main", "team": "net"}) {
		t.Fatalf("tags after release %v, want only the non-marker tags", got)
	}
}

func TestReleaseEstate_LeavesAnotherEstatesMarkers(t *testing.T) {
	tags := map[string]string{"Name": "main", markers.TagEstate: "prod-eu", markers.TagAddress: "aws_vpc.main"}
	c := newFakeCluster("aws_vpc", vpcSchema(), vpcObject(tags))

	res, diags := ReleaseEstate(context.Background(), c, nil, releaseEstate, false, []Target{vpcTarget()})
	if diags.HasErrors() {
		t.Fatalf("diags: %v", diags.Err())
	}
	if o := res.Outcomes[0]; o.Carried || len(o.Keys) != 0 {
		t.Fatalf("outcome %s carried %v, want another estate's object left out", o, o.Keys)
	}
	if c.applied != 0 {
		t.Fatalf("%d applies on another estate's object", c.applied)
	}
	if got := liveTags(t, c.live); !reflect.DeepEqual(got, tags) {
		t.Fatalf("tags %v, want %v untouched", got, tags)
	}
}

func TestReleaseEstate_UnmarkedObjectIsNotCarried(t *testing.T) {
	c := newFakeCluster("aws_vpc", vpcSchema(), vpcObject(map[string]string{"Name": "main"}))

	res, _ := ReleaseEstate(context.Background(), c, nil, releaseEstate, false, []Target{vpcTarget()})
	if o := res.Outcomes[0]; !o.OK || o.Carried || c.applied != 0 {
		t.Fatalf("outcome %s, %d applies; want OK, not carried, no write", o, c.applied)
	}
}

func TestReleaseEstate_DryRunPlansAndWritesNothing(t *testing.T) {
	tags := map[string]string{"Name": "main", markers.TagEstate: releaseEstate, markers.TagAddress: "aws_vpc.main"}
	c := newFakeCluster("aws_vpc", vpcSchema(), vpcObject(tags))

	res, diags := ReleaseEstate(context.Background(), c, nil, releaseEstate, true, []Target{vpcTarget()})
	if diags.HasErrors() {
		t.Fatalf("diags: %v", diags.Err())
	}
	o := res.Outcomes[0]
	if !o.OK || !o.Carried || !reflect.DeepEqual(o.Keys, []string{markers.TagAddress, markers.TagEstate}) {
		t.Fatalf("outcome %s keys %v", o, o.Keys)
	}
	if !c.PlanResourceChangeCalled {
		t.Fatal("the dry run did not plan the write it reports")
	}
	if c.applied != 0 || c.ApplyResourceChangeCalled {
		t.Fatal("the dry run applied a write")
	}
	if got := liveTags(t, c.live); !reflect.DeepEqual(got, tags) {
		t.Fatalf("tags %v, want %v untouched", got, tags)
	}
}

// A denied write is one failed outcome; the next target is still released.
func TestReleaseEstate_DeniedWriteDoesNotStopTheRest(t *testing.T) {
	c := newFakeCluster("aws_vpc", vpcSchema(), vpcObject(map[string]string{markers.TagEstate: releaseEstate, markers.TagAddress: "aws_vpc.main"}))
	calls := 0
	apply := c.ApplyResourceChangeFn
	c.ApplyResourceChangeFn = func(r providers.ApplyResourceChangeRequest) providers.ApplyResourceChangeResponse {
		calls++
		if calls == 1 {
			var resp providers.ApplyResourceChangeResponse
			resp.Diagnostics = resp.Diagnostics.Append(errDenied)
			return resp
		}
		return apply(r)
	}

	res, diags := ReleaseEstate(context.Background(), c, nil, releaseEstate, false, []Target{vpcTarget(), vpcTarget()})
	if diags.HasErrors() {
		t.Fatalf("a per-target failure raised a batch error: %v", diags.Err())
	}
	if len(res.Outcomes) != 2 || res.Outcomes[0].OK || !res.Outcomes[1].OK {
		t.Fatalf("outcomes %v, want the first failed and the second released", res.Outcomes)
	}
	if !res.Failed() {
		t.Fatal("Failed() is false with a failed outcome")
	}
}

// On the manifest shape the annotation alone names no estate, so an object
// carrying only it is not this estate's to release.
func TestReleaseEstate_ManifestNeedsTheLabel(t *testing.T) {
	k := &fakeReleaser{live: liveCrontabAnnotated(map[string]string{"app": "cron"},
		map[string]string{markers.AddressAnnotation: "kubernetes_manifest.cron"})}

	res, _ := ReleaseEstate(context.Background(), manifestProvider(), k, "smoke-crd", false, []Target{crontabTarget()})
	if o := res.Outcomes[0]; o.Carried || len(k.calls) != 0 {
		t.Fatalf("outcome %s, %d patch(es); want nothing sent", o, len(k.calls))
	}

	k = &fakeReleaser{live: liveCrontabAnnotated(map[string]string{"app": "cron", markers.TagEstate: "smoke-crd"},
		map[string]string{markers.AddressAnnotation: "kubernetes_manifest.cron"})}
	res, _ = ReleaseEstate(context.Background(), manifestProvider(), k, "smoke-crd", true, []Target{crontabTarget()})
	o := res.Outcomes[0]
	if !o.Carried || !reflect.DeepEqual(o.Keys, []string{markers.AddressAnnotation, markers.TagEstate}) || k.writes() != 0 {
		t.Fatalf("dry run outcome %s keys %v writes %d", o, o.Keys, k.writes())
	}
}
