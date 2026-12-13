// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package foreign

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/go-version"
	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/live/flocitest"
	"github.com/intentius/choudoufu/internal/tfdiags"
	residue "github.com/intentius/choudoufu/live"
)

// Every test classifies against the P0.1 estate fixture, so the declared
// side of a match is a real configuration: a security group named in
// configuration, a VPC with a literal CIDR, and two for_each subnets whose
// arguments come out of each.value.
const estateName = "live-e2e"

func estateDir(t *testing.T) string {
	return flocitest.EstateDir(t)
}

// ---------------------------------------------------------------------------
// FOREIGN
// ---------------------------------------------------------------------------

// TestClassifyForeign is the safety property in miniature: a live resource
// carrying no marker, matching nothing, reported and classified foreign with
// everything an operator needs to go look at it.
func TestClassifyForeign(t *testing.T) {
	res := classifyFixture(t, discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{scan("aws_security_group", 1)}, Unclaimed: []discovery.UnclaimedResource{
		live("aws_security_group", "sg-foreign", "someone-elses-sg",
			map[string]string{"Name": "someone-elses-sg", "team": "payments"},
			map[string]string{"name": "someone-elses-sg"}),
	}}})

	if len(res.Foreign) != 1 {
		t.Fatalf("want exactly one foreign resource, got:\n%s", res)
	}
	f := res.Foreign[0]
	if f.TypeName != "aws_security_group" || f.LiveID != "sg-foreign" {
		t.Errorf("foreign resource is %s, want the aws_security_group sg-foreign", f)
	}
	if f.DisplayName != "someone-elses-sg" {
		t.Errorf("foreign resource carries display name %q", f.DisplayName)
	}
	if got := f.TagSummary(0); got != "Name=someone-elses-sg, team=payments" {
		t.Errorf("tag summary is %q, want both tags sorted by key", got)
	}
	if f.Why == "" {
		t.Error("a foreign resource was reported with no reason for not being a bind candidate")
	}
	if len(res.Candidates) != 0 {
		t.Errorf("an unmatched resource was offered for adoption: %v", res.Candidates)
	}
	if res.Empty() || res.SweptClean() {
		t.Errorf("a result holding a foreign resource reports itself empty:\n%s", res)
	}
}

// TestClassifyForeignWithoutIdentity: a provider that sends no identity does
// not get to make a resource disappear from the report.
func TestClassifyForeignWithoutIdentity(t *testing.T) {
	res := classifyFixture(t, discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{scan("aws_route_table", 1)}, Unclaimed: []discovery.UnclaimedResource{
		live("aws_route_table", "", "rtb-nameless", nil, nil),
	}}})

	if len(res.Foreign) != 1 {
		t.Fatalf("want one foreign resource, got:\n%s", res)
	}
	if got := res.Foreign[0].String(); !strings.Contains(got, "(no identity)") {
		t.Errorf("foreign line is %q, want it to say the identity is missing", got)
	}
	if got := res.Foreign[0].TagSummary(0); got != "(no tags)" {
		t.Errorf("tag summary of an untagged resource is %q", got)
	}
}

// TestClassifyTypesWithNoDistinguishingArguments: EIPs can never be bind
// candidates, and the report says why rather than leaving the operator to
// wonder. Gateways and route tables are matched through a bound neighbour
// (GitHub issue #2444); in this fixture nothing makes that possible, and the
// reason says what is missing.
func TestClassifyTypesWithNoDistinguishingArguments(t *testing.T) {
	for typeName, why := range map[string]string{
		// The fixture's VPC is not bound in this classification.
		"aws_internet_gateway": "waits on parent aws_vpc.main",
		// The fixture's association is a for_each over the subnets, read
		// per instance; neither subnet is bound in this classification.
		"aws_route_table": "waits on parent aws_subnet.this[",
	} {
		t.Run(typeName, func(t *testing.T) {
			res := classifyFixture(t, discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{scan(typeName, 1)}, Unbound: []addrs.AbsResourceInstance{mustAddr(t, unboundAddrFor(typeName))}, Unclaimed: []discovery.UnclaimedResource{live(typeName, "id-1", "", nil, nil)}}})
			if len(res.Candidates) != 0 {
				t.Fatalf("%s was offered for adoption:\n%s", typeName, res)
			}
			if len(res.Foreign) != 1 || !strings.Contains(res.Foreign[0].Why, why) {
				t.Errorf("want one foreign %s whose reason says %q:\n%s", typeName, why, res)
			}
		})
	}
	for _, typeName := range []string{"aws_eip"} {
		t.Run(typeName, func(t *testing.T) {
			res := classifyFixture(t, discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{scan(typeName, 1)}, Unbound: []addrs.AbsResourceInstance{mustAddr(t, unboundAddrFor(typeName))}, Unclaimed: []discovery.UnclaimedResource{live(typeName, "id-1", "", nil, nil)}}})
			if len(res.Candidates) != 0 {
				t.Fatalf("%s was offered for adoption:\n%s", typeName, res)
			}
			if len(res.Foreign) != 1 {
				t.Fatalf("want one foreign %s:\n%s", typeName, res)
			}
			if !strings.Contains(res.Foreign[0].Why, "distinguishes") {
				t.Errorf("reason is %q, want it to name the missing distinguishing argument", res.Foreign[0].Why)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// BIND_CANDIDATE
// ---------------------------------------------------------------------------

// TestClassifyBindCandidate: an unmarked security group whose name is exactly
// the declared one's is offered for adoption, with the marker pair to stamp -
// and is not bound, which is the part the marker spec insists on.
func TestClassifyBindCandidate(t *testing.T) {
	res := classifyFixture(t, discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{scan("aws_security_group", 1)}, Unbound: []addrs.AbsResourceInstance{mustAddr(t, "aws_security_group.main")}, Unclaimed: []discovery.UnclaimedResource{
		live("aws_security_group", "sg-0abc", "live-e2e-main",
			map[string]string{"Name": "live-e2e-main"},
			map[string]string{"name": "live-e2e-main", "description": "estate fixture security group"}),
	}}})

	if len(res.Candidates) != 1 {
		t.Fatalf("want exactly one bind candidate, got:\n%s", res)
	}
	c := res.Candidates[0]
	if c.Addr.String() != "aws_security_group.main" {
		t.Errorf("candidate offered for %s", c.Addr)
	}
	if c.LiveID != "sg-0abc" {
		t.Errorf("candidate names live ID %q", c.LiveID)
	}
	if len(c.Matched) != 1 || c.Matched[0].Attr != "name" || c.Matched[0].Value != "live-e2e-main" {
		t.Errorf("candidate matched on %v, want the name argument only", c.Matched)
	}
	if c.MarkerEstate != estateName || c.MarkerAddress != "aws_security_group.main" {
		t.Errorf("candidate carries marker pair %q/%q", c.MarkerEstate, c.MarkerAddress)
	}
	if !strings.Contains(c.Hint, "sg-0abc") ||
		!strings.Contains(c.Hint, "tofu-estate,Value="+estateName) ||
		!strings.Contains(c.Hint, "tofu-address,Value=aws_security_group.main") {
		t.Errorf("adoption hint does not stamp both markers on the live resource: %q", c.Hint)
	}
	if len(res.Foreign) != 0 {
		t.Errorf("a bind candidate was also reported as foreign:\n%s", res)
	}
}

// TestClassifyAdoptionHintIsPasteable pins the hint's exact shape: every
// interpolated value shell-quoted, and the region and endpoint the request
// carries riding along as flags - the same standard the rename command holds
// itself to. When the request carries neither, neither flag appears.
func TestClassifyAdoptionHintIsPasteable(t *testing.T) {
	disco := func() *discovery.Result {
		return &discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{scan("aws_security_group", 1)}, Unbound: []addrs.AbsResourceInstance{mustAddr(t, "aws_security_group.main")}, Unclaimed: []discovery.UnclaimedResource{
			live("aws_security_group", "sg-0abc", "live-e2e-main",
				nil, map[string]string{"name": "live-e2e-main"}),
		}}}
	}

	t.Run("with a region and an endpoint", func(t *testing.T) {
		res, diags := Classify(context.Background(), Request{
			Estate: estateName,
			Config: loadConfig(t, estateDir(t)),
			Report: &disco().Report, Orphans: disco().Orphans,
			Region:      "eu-west-1",
			EndpointURL: "http://localhost:4600",
		})
		if diags.HasErrors() {
			t.Fatalf("classification failed:\n%s", renderDiags(diags))
		}
		if len(res.Candidates) != 1 {
			t.Fatalf("want exactly one bind candidate, got:\n%s", res)
		}
		want := "aws ec2 create-tags --resources 'sg-0abc'" +
			" --tags 'Key=tofu-estate,Value=live-e2e' 'Key=tofu-address,Value=aws_security_group.main'" +
			" --region 'eu-west-1' --endpoint-url 'http://localhost:4600'"
		if got := res.Candidates[0].Hint; got != want {
			t.Errorf("adoption hint is\n  %q\nwant\n  %q", got, want)
		}
	})

	t.Run("with neither", func(t *testing.T) {
		res, diags := Classify(context.Background(), Request{
			Estate: estateName,
			Config: loadConfig(t, estateDir(t)),
			Report: &disco().Report, Orphans: disco().Orphans,
		})
		if diags.HasErrors() {
			t.Fatalf("classification failed:\n%s", renderDiags(diags))
		}
		if len(res.Candidates) != 1 {
			t.Fatalf("want exactly one bind candidate, got:\n%s", res)
		}
		want := "aws ec2 create-tags --resources 'sg-0abc'" +
			" --tags 'Key=tofu-estate,Value=live-e2e' 'Key=tofu-address,Value=aws_security_group.main'"
		if got := res.Candidates[0].Hint; got != want {
			t.Errorf("adoption hint is\n  %q\nwant\n  %q", got, want)
		}
	})
}

// TestTagPairsSplitsOverlongAddressAcrossContinuationTags is issue #71's
// foreign-package case, tested directly against tagPairs rather than through
// the full Classify pipeline (which would need a fixture resource whose
// declared name is itself over 256 characters just to exercise this).
//
// The adoption hint's whole job is to write a command an operator can paste
// that a later discovery pass reads back as owning the resource. Before
// continuation tags, tagPairs always wrote exactly one Key=tofu-address
// pair. A resource whose address needs a second tag now needs a second
// Key=tofu-address-2 pair in the same command - a hint that only wrote the
// first chunk would tag the resource with a truncated address:
// ValidMarkerAddress would likely still accept it (it is shorter, still
// well-formed), so the resource would silently bind to the wrong,
// truncated name instead of failing loudly.
func TestTagPairsSplitsOverlongAddressAcrossContinuationTags(t *testing.T) {
	addr := mustAddr(t, "aws_security_group."+strings.Repeat("x", 300))
	escaped := discovery.EscapeAddress(addr.String())
	chunks := discovery.SplitAddress(escaped)
	if len(chunks) != 2 {
		t.Fatalf("test setup: the escaped address is %d characters and split into %d chunks, want 2 (adjust the fixture)", len(escaped), len(chunks))
	}

	req := Request{Estate: "acme"}

	t.Run("list shape", func(t *testing.T) {
		tv := residue.TagVerb{TagsShape: "list", TagKeyField: "Key", TagValueField: "Value"}
		got, ok := tagPairs(tv, req, addr)
		if !ok {
			t.Fatalf("tagPairs returned ok=false for a known TagsShape")
		}
		want := strings.Join([]string{
			shellQuote("Key=tofu-estate,Value=acme"),
			shellQuote(fmt.Sprintf("Key=tofu-address,Value=%s", chunks[0])),
			shellQuote(fmt.Sprintf("Key=tofu-address-2,Value=%s", chunks[1])),
		}, " ")
		if got != want {
			t.Errorf("tagPairs(list) =\n  %q\nwant\n  %q", got, want)
		}
	})

	t.Run("map shape", func(t *testing.T) {
		tv := residue.TagVerb{TagsShape: "map"}
		got, ok := tagPairs(tv, req, addr)
		if !ok {
			t.Fatalf("tagPairs returned ok=false for a known TagsShape")
		}
		want := shellQuote(fmt.Sprintf("tofu-estate=acme,tofu-address=%s,tofu-address-2=%s", chunks[0], chunks[1]))
		if got != want {
			t.Errorf("tagPairs(map) =\n  %q\nwant\n  %q", got, want)
		}
	})

	t.Run("a short address still writes exactly one tofu-address pair", func(t *testing.T) {
		short := mustAddr(t, "aws_security_group.main")
		tv := residue.TagVerb{TagsShape: "map"}
		got, ok := tagPairs(tv, req, short)
		if !ok {
			t.Fatalf("tagPairs returned ok=false for a known TagsShape")
		}
		want := shellQuote("tofu-estate=acme,tofu-address=aws_security_group.main")
		if got != want {
			t.Errorf("tagPairs(map) for a short address =\n  %q\nwant\n  %q (no continuation pair for an address that fits in one tag)", got, want)
		}
	})
}

// TestClassifyVPCBindCandidate matches on a literal CIDR rather than a name,
// which is the other shape of identity-bearing argument in the table.
func TestClassifyVPCBindCandidate(t *testing.T) {
	res := classifyFixture(t, discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{scan("aws_vpc", 1)}, Unbound: []addrs.AbsResourceInstance{mustAddr(t, "aws_vpc.main")}, Unclaimed: []discovery.UnclaimedResource{
		live("aws_vpc", "vpc-0abc", "", nil, map[string]string{"cidr_block": "10.42.0.0/16"}),
	}}})

	c, ok := res.CandidateFor(mustAddr(t, "aws_vpc.main"))
	if !ok {
		t.Fatalf("the VPC with the declared CIDR was not offered for adoption:\n%s", res)
	}
	if c.Matched[0].Attr != "cidr_block" {
		t.Errorf("matched on %v, want cidr_block", c.Matched)
	}
}

// TestClassifyNearMissStaysForeign is the conservative-matching boundary: one
// character of difference in the identity-bearing argument is not a match,
// and the report says what differed.
func TestClassifyNearMissStaysForeign(t *testing.T) {
	for name, obj := range map[string]discovery.UnclaimedResource{
		"a suffix on the name": live("aws_security_group", "sg-old", "",
			nil, map[string]string{"name": "live-e2e-main-old"}),
		"a different case": live("aws_security_group", "sg-case", "",
			nil, map[string]string{"name": "Live-E2E-Main"}),
		"no name at all": live("aws_security_group", "sg-unnamed", "",
			nil, map[string]string{"description": "estate fixture security group"}),
	} {
		t.Run(name, func(t *testing.T) {
			res := classifyFixture(t, discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{scan("aws_security_group", 1)}, Unbound: []addrs.AbsResourceInstance{mustAddr(t, "aws_security_group.main")}, Unclaimed: []discovery.UnclaimedResource{obj}}})
			if len(res.Candidates) != 0 {
				t.Fatalf("a near miss was offered for adoption:\n%s", res)
			}
			if len(res.Foreign) != 1 {
				t.Fatalf("want one foreign resource:\n%s", res)
			}
			if !strings.Contains(res.Foreign[0].Why, "aws_security_group.main") {
				t.Errorf("the reason does not name the declared instance it nearly matched: %q", res.Foreign[0].Why)
			}
		})
	}
}

// TestClassifyPartialMatchStaysForeign: a subnet-shaped type needs every
// identity-bearing argument to agree, not the first one.
func TestClassifyPartialMatchStaysForeign(t *testing.T) {
	// aws_subnet.this is for_each in the fixture, so the declared side here
	// is built directly rather than through the fixture's own addresses; the
	// point under test is the all-arguments rule, and the keyed-instance rule
	// has its own test below.
	slots := []*slot{{
		addr: mustAddr(t, "aws_subnet.this"),
		values: []AttrMatch{
			{Attr: "cidr_block", Value: "10.42.1.0/24"},
			{Attr: "availability_zone", Value: "us-east-1a"},
		},
	}}

	sameCIDRotherAZ := live("aws_subnet", "subnet-1", "", nil, map[string]string{
		"cidr_block": "10.42.1.0/24", "availability_zone": "us-east-1b",
	})
	if _, ok := matches(&sameCIDRotherAZ, slots[0]); ok {
		t.Error("a subnet matching only on CIDR was treated as an exact match")
	}

	both := live("aws_subnet", "subnet-2", "", nil, map[string]string{
		"cidr_block": "10.42.1.0/24", "availability_zone": "us-east-1a",
	})
	if _, ok := matches(&both, slots[0]); !ok {
		t.Error("a subnet matching on both arguments was not treated as a match")
	}
}

// TestClassifyKeyedInstancesMatchOnTheirOwnValues: a for_each member is
// matched with its own each.value (GitHub issue #2443). The fixture's
// aws_subnet.this["a"] declares 10.42.1.0/24 in us-east-1a, so the live
// subnet carrying both is offered for it alone, never for ["b"].
func TestClassifyKeyedInstancesMatchOnTheirOwnValues(t *testing.T) {
	a := mustAddr(t, `aws_subnet.this["a"]`)
	res := classifyFixture(t, discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{scan("aws_subnet", 2)}, Unbound: []addrs.AbsResourceInstance{
		a,
		mustAddr(t, `aws_subnet.this["b"]`),
	}, Unclaimed: []discovery.UnclaimedResource{
		live("aws_subnet", "subnet-a", "", nil, map[string]string{
			"cidr_block": "10.42.1.0/24", "availability_zone": "us-east-1a",
		}),
	}}})

	if len(res.Candidates) != 1 {
		t.Fatalf("want one offer, for aws_subnet.this[\"a\"]:\n%s", res)
	}
	c := res.Candidates[0]
	if !c.Addr.Equal(a) || c.LiveID != "subnet-a" {
		t.Errorf("offered %s for %s, want subnet-a for %s", c.LiveID, c.Addr, a)
	}
	if c.MarkerAddress != discovery.EscapeAddress(a.String()) {
		t.Errorf("marker address %q, want the keyed address %q", c.MarkerAddress, discovery.EscapeAddress(a.String()))
	}
}

// TestClassifyAmbiguousMatchStaysForeign: the one-to-one rule. Two live
// resources that match one declared instance equally well are both foreign,
// and the report names the other one so an operator can tell them apart.
func TestClassifyAmbiguousMatchStaysForeign(t *testing.T) {
	res := classifyFixture(t, discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{scan("aws_security_group", 2)}, Unbound: []addrs.AbsResourceInstance{mustAddr(t, "aws_security_group.main")}, Unclaimed: []discovery.UnclaimedResource{
		live("aws_security_group", "sg-one", "", nil, map[string]string{"name": "live-e2e-main"}),
		live("aws_security_group", "sg-two", "", nil, map[string]string{"name": "live-e2e-main"}),
	}}})

	if len(res.Candidates) != 0 {
		t.Fatalf("one of two identical-looking resources was picked:\n%s", res)
	}
	if len(res.Foreign) != 2 {
		t.Fatalf("want both reported foreign:\n%s", res)
	}
	for _, f := range res.Foreign {
		if !strings.Contains(f.Why, "guess") {
			t.Errorf("%s: reason %q does not say the choice would be a guess", f.LiveID, f.Why)
		}
	}
}

// ---------------------------------------------------------------------------
// OTHER_ESTATE
// ---------------------------------------------------------------------------

func TestClassifyOtherEstate(t *testing.T) {
	res := classifyFixture(t, discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{
		{TypeName: "aws_vpc", Scope: discovery.ScopeAll, Listed: 3, OtherEstate: 1},
		{TypeName: "aws_security_group", Scope: discovery.ScopeAll, Listed: 2},
	}, Unclaimed: []discovery.UnclaimedResource{
		// Discovery itself never routes another estate's resource here,
		// but classification answers "whose is it" from the tags, so a
		// tagged resource that does arrive is counted, not itemized.
		live("aws_security_group", "sg-theirs", "",
			map[string]string{discovery.TagEstate: "other-estate", discovery.TagAddress: "aws_security_group.web"}, nil),
	}}})

	if len(res.Foreign) != 0 {
		t.Errorf("another estate's resource was reported as foreign:\n%s", res)
	}
	if got := res.OtherEstateTotal(); got != 2 {
		t.Errorf("other-estate total is %d, want 2 (one named, one from the scan tally)", got)
	}

	var named, unnamed bool
	for _, e := range res.OtherEstates {
		switch e.Estate {
		case "other-estate":
			named = true
			if e.Count != 1 || len(e.Types) != 1 || e.Types[0] != "aws_security_group" {
				t.Errorf("named estate count is %s", e)
			}
		case "":
			unnamed = true
			if e.Count != 1 || e.Types[0] != "aws_vpc" {
				t.Errorf("unnamed estate count is %s", e)
			}
		}
	}
	if !named || !unnamed {
		t.Errorf("want both a named and an unnamed other-estate count:\n%s", res)
	}
}

// TestClassifyIgnoresOwnEstate: a resource carrying this estate's own marker
// is discovery's business, not this package's, and is never reclassified as
// foreign.
func TestClassifyIgnoresOwnEstate(t *testing.T) {
	res := classifyFixture(t, discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{scan("aws_vpc", 1)}, Unclaimed: []discovery.UnclaimedResource{
		live("aws_vpc", "vpc-ours", "",
			map[string]string{discovery.TagEstate: estateName, discovery.TagAddress: "aws_vpc.main"}, nil),
	}}})
	if !res.Empty() {
		t.Errorf("this estate's own resource was classified:\n%s", res)
	}
	if !res.SweptClean() {
		t.Error("a swept scan that found nothing unclaimed does not report itself swept clean")
	}
}

// ---------------------------------------------------------------------------
// Epistemics: what was swept, and what was not
// ---------------------------------------------------------------------------

// TestClassifySweepGapMarkerUnreadableIsNotSwept is issue #1132: a type
// discovery could list but could read no marker off - filed as
// [discovery.SweepGapMarkerUnreadable] - must not be reported [Result.Swept].
// Before the fix, this scan row fell through sweepCoverage's switch by
// elimination (no listing problem on record, Scope ScopeAll) straight into
// the default "swept" case, and the plan told an operator "every live
// resource of aws_iam_role carries an ownership marker" on the same run
// that had just filed MARKER_UNREADABLE for it - the reassuring half of a
// contradiction the run's own evidence refutes.
func TestClassifySweepGapMarkerUnreadableIsNotSwept(t *testing.T) {
	const gapDetail = "aws_iam_role carries no Tags property in its CloudFormation schema and the Resource Groups Tagging API does not index this service"
	res := classifyFixture(t, discovery.Result{Report: discovery.Report{
		Scans: []discovery.TypeScan{
			{TypeName: "aws_iam_role", Scope: discovery.ScopeAll, Sweep: true, Listed: 1},
		},
		SweepGaps: []discovery.SweepGap{
			{TypeName: "aws_iam_role", Reason: discovery.SweepGapMarkerUnreadable, Detail: gapDetail},
		},
	}})

	for _, typeName := range res.Swept {
		if typeName == "aws_iam_role" {
			t.Fatalf("aws_iam_role carries a MARKER_UNREADABLE gap and is still reported swept: %v", res.Swept)
		}
	}
	u, ok := res.UnsweptOf("aws_iam_role")
	if !ok {
		t.Fatalf("aws_iam_role carries a MARKER_UNREADABLE gap and is reported neither swept nor unswept:\n%s", res)
	}
	if u.Reason != UnsweptMarkerUnreadable {
		t.Errorf("aws_iam_role is unswept for %s, want %s", u.Reason, UnsweptMarkerUnreadable)
	}
	if !strings.Contains(u.Detail, gapDetail) {
		t.Errorf("unswept detail does not carry the sweep gap's own reason:\n%s", u.Detail)
	}
}

// TestClassifyUnsweptTypes: every way a type can be unknown to the
// classification is reported as its own kind, because "nobody looked" must
// never read as "there are none".
func TestClassifyUnsweptTypes(t *testing.T) {
	res := classifyFixture(t, discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{
		{TypeName: "aws_vpc", Scope: discovery.ScopeAll},
		{TypeName: "aws_subnet", Scope: discovery.ScopeEstate},
		{TypeName: "aws_eip"},
		{TypeName: "aws_route_table"},
	}, Problems: []discovery.Problem{
		{Kind: discovery.ProblemTypeNotListable, TypeName: "aws_eip", Detail: "cannot list"},
		{Kind: discovery.ProblemListFailed, TypeName: "aws_route_table", Detail: "list blew up"},
	}}})

	want := map[string]UnsweptReason{
		"aws_subnet":                     UnsweptEstateScoped,
		"aws_eip":                        UnsweptNotListable,
		"aws_route_table":                UnsweptListFailed,
		"aws_s3_bucket":                  UnsweptNotScanned,
		"aws_iam_role":                   UnsweptNotScanned,
		"aws_cloudwatch_log_group":       UnsweptNotScanned,
		"aws_internet_gateway":           UnsweptNotScanned,
		"aws_route":                      UnsweptNotScanned,
		"aws_route_table_association":    UnsweptNotScanned,
		"aws_s3_bucket_policy":           UnsweptNotScanned,
		"aws_iam_role_policy_attachment": UnsweptNotScanned,
	}
	for typeName, reason := range want {
		u, ok := res.UnsweptOf(typeName)
		if !ok {
			t.Errorf("%s is not reported as unswept:\n%s", typeName, res)
			continue
		}
		if u.Reason != reason {
			t.Errorf("%s is unswept for %s, want %s", typeName, u.Reason, reason)
		}
		if u.Detail == "" {
			t.Errorf("%s is unswept with no explanation", typeName)
		}
	}
	if len(res.Swept) != 1 || res.Swept[0] != "aws_vpc" {
		t.Errorf("swept types are %v, want aws_vpc alone", res.Swept)
	}
	if _, ok := res.UnsweptOf("aws_vpc"); ok {
		t.Error("a fully swept type is also reported as unswept")
	}
}

// TestClassifyNobodyLooked is the distinction the whole section rests on: an
// empty result from a pass that swept nothing is not a clean bill of health.
func TestClassifyNobodyLooked(t *testing.T) {
	never := classifyFixture(t, discovery.Result{})
	if !never.Empty() {
		t.Errorf("a pass that listed nothing reported findings:\n%s", never)
	}
	if never.SweptClean() {
		t.Error("a pass that swept no type at all claims to be swept clean")
	}
	if len(never.Unswept) == 0 {
		t.Errorf("a pass that swept nothing reported no unswept types:\n%s", never)
	}

	// The same emptiness, with a type actually swept: now it means something.
	clean := classifyFixture(t, discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{scan("aws_security_group", 4)}}})
	if !clean.SweptClean() {
		t.Errorf("a swept type with no unclaimed resources is not reported as swept clean:\n%s", clean)
	}
	if _, ok := clean.UnsweptOf("aws_security_group"); ok {
		t.Error("the swept type is also listed as unswept")
	}
}

// TestClassifyEstateScopedScanFindsNothing: with the server-side estate
// filter on, Unclaimed is empty because nothing looked. The result must not
// present that as a clean sweep.
func TestClassifyEstateScopedScanFindsNothing(t *testing.T) {
	res := classifyFixture(t, discovery.Result{Report: discovery.Report{Scans: []discovery.TypeScan{
		{TypeName: "aws_security_group", Scope: discovery.ScopeEstate, Listed: 1},
	}}})
	if res.SweptClean() {
		t.Errorf("an estate-filtered scan claims to be a clean sweep:\n%s", res)
	}
	u, ok := res.UnsweptOf("aws_security_group")
	if !ok || u.Reason != UnsweptEstateScoped {
		t.Errorf("the estate-filtered type is not reported unswept:\n%s", res)
	}
}

// ---------------------------------------------------------------------------
// Inputs
// ---------------------------------------------------------------------------

func TestClassifyRejectsMissingInputs(t *testing.T) {
	if _, diags := Classify(context.Background(), Request{Estate: estateName, Config: loadConfig(t, estateDir(t))}); !diags.HasErrors() {
		t.Error("classifying with no discovery result did not error")
	}
	if _, diags := Classify(context.Background(), Request{Estate: estateName, Report: &discovery.Report{}}); !diags.HasErrors() {
		t.Error("classifying with no configuration did not error")
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func classifyFixture(t *testing.T, res discovery.Result) *Result {
	t.Helper()

	out, diags := Classify(context.Background(), Request{
		Estate: estateName,
		Config: loadConfig(t, estateDir(t)),
		Report: &res.Report, Orphans: res.Orphans,
	})
	if diags.HasErrors() {
		t.Fatalf("classification failed:\n%s", renderDiags(diags))
	}
	return out
}

// live builds one unclaimed live resource: its tags, and the attributes of
// the object the provider listed.
func live(typeName, id, displayName string, tags, attrs map[string]string) discovery.UnclaimedResource {
	obj := cty.NilVal
	if attrs != nil {
		vals := make(map[string]cty.Value, len(attrs))
		for k, v := range attrs {
			vals[k] = cty.StringVal(v)
		}
		obj = cty.ObjectVal(vals)
	}
	return discovery.UnclaimedResource{
		TypeName:     typeName,
		ImportID:     id,
		IdentityAttr: "id",
		DisplayName:  displayName,
		Tags:         tags,
		Resource:     obj,
	}
}

func scan(typeName string, listed int) discovery.TypeScan {
	return discovery.TypeScan{
		TypeName:  typeName,
		Filtering: discovery.FilterClientSide,
		Scope:     discovery.ScopeAll,
		Listed:    listed,
	}
}

// unboundAddrFor is the fixture's declared address for one type, used by the
// tests that only care that the type can never be matched on content.
func unboundAddrFor(typeName string) string {
	switch typeName {
	case "aws_eip":
		return "aws_eip.pool[0]"
	default:
		return typeName + ".main"
	}
}

func mustAddr(t *testing.T, s string) addrs.AbsResourceInstance {
	t.Helper()
	addr, diags := addrs.ParseAbsResourceInstanceStr(s)
	if diags.HasErrors() {
		t.Fatalf("bad test address %q: %s", s, diags.Err())
	}
	return addr
}

func loadConfig(t *testing.T, dir string) *configs.Config {
	t.Helper()

	parser := configs.NewParser(nil)
	call := configs.NewStaticModuleCall(
		addrs.RootModule,
		hcl.Range{},
		func(v *configs.Variable) (cty.Value, hcl.Diagnostics) { return v.Default, nil },
		dir,
		"default",
	)

	mod, diags := parser.LoadConfigDir(dir)
	if diags.HasErrors() {
		t.Fatalf("loading %s: %s", dir, diags.Error())
	}
	cfg, cfgDiags := configs.BuildConfig(context.Background(), mod, call, configs.ModuleWalkerFunc(
		func(_ context.Context, req *configs.ModuleRequest) (*configs.Module, *version.Version, hcl.Diagnostics) {
			t.Fatalf("fixture %s unexpectedly calls module %q", dir, req.Name)
			return nil, nil, nil
		}, parser.LoadSymbolFilesInDir,
	))
	if cfgDiags.HasErrors() {
		t.Fatalf("building config for %s: %s", dir, cfgDiags.Error())
	}
	return cfg
}

func renderDiags(diags tfdiags.Diagnostics) string {
	var b strings.Builder
	for _, d := range diags {
		b.WriteString(string(d.Severity()) + ": " + d.Description().Summary + "\n  " + d.Description().Detail + "\n")
	}
	return b.String()
}

// TestClassifyUnreadableMarkerObjectIsNotForeign is issue #1136's second
// path, and the half of it that lands in this package.
//
// "Foreign" is a claim about the world: this live resource is in your
// account and no estate owns it. A run that could read no ownership marker
// off any object of the type has no evidence for that claim - "no
// tofu-estate tag" is exactly what an unreadable read looks like, and it is
// indistinguishable from the real thing.
//
// Measured, not hypothetical. The #1137 worker ran
// corpus-ec2-instance-complete against floci sha256:0bbeb43 and its ninth
// "foreign" object was module.ec2_complete.aws_iam_role.this[0] - the
// estate's OWN role, created by that same run's migrate, stamped by
// internal/live/stamp, and confirmed carrying both markers by `aws iam
// get-role` / `aws iam list-role-tags` against the same emulator. It
// printed with "tags: (none)" because iam:ListRoles returns none, #266's
// tag-index rescue is fed by a GetResources that does not index IAM, and
// AWS::IAM::Role's Cloud Control read handler never calls
// iam:ListRoleTags either.
//
// That is worse than issue #1136's first symptom rather than merely
// different: a silent drop omits something; this actively tells an operator
// that a resource their own estate owns and tagged is an unowned stray.
func TestClassifyUnreadableMarkerObjectIsNotForeign(t *testing.T) {
	const gapDetail = "the list call returned no tags for any object of the type, and the Resource Groups Tagging API does not index this service at all"

	res := classifyFixture(t, discovery.Result{Report: discovery.Report{
		Scans: []discovery.TypeScan{
			{TypeName: "aws_iam_role", Scope: discovery.ScopeAll, Listed: 1},
			// A control type beside it, so a fix that simply stopped
			// reporting anything foreign would fail here.
			scan("aws_security_group", 1),
		},
		SweepGaps: []discovery.SweepGap{
			{TypeName: "aws_iam_role", Reason: discovery.SweepGapMarkerUnreadable, Detail: gapDetail},
		},
		Unclaimed: []discovery.UnclaimedResource{
			live("aws_iam_role", "estate-own-role", "estate-own-role", nil, nil),
			live("aws_security_group", "sg-foreign", "someone-elses-sg",
				map[string]string{"team": "payments"},
				map[string]string{"name": "someone-elses-sg"}),
		},
	}})

	for _, f := range res.Foreign {
		if f.TypeName == "aws_iam_role" {
			t.Errorf("a %s was reported foreign on a run that filed MARKER_UNREADABLE for the type: %s\nThis run read no marker off it, so it cannot say nobody owns it - and the object it is saying that about may be the estate's own, correctly stamped resource.\n%s", f.TypeName, f, res)
		}
	}

	// The control must survive: silence over the whole section would be a
	// different defect, not a fix.
	var sawControl bool
	for _, f := range res.Foreign {
		if f.TypeName == "aws_security_group" && f.LiveID == "sg-foreign" {
			sawControl = true
		}
	}
	if !sawControl {
		t.Fatalf("the genuinely foreign aws_security_group stopped being reported too, so this suppression is wider than its reason:\n%s", res)
	}

	// And the operator is told, loudly, at the type level - the object is
	// not merely dropped a second time.
	u, ok := res.UnsweptOf("aws_iam_role")
	if !ok {
		t.Fatalf("aws_iam_role's objects were withheld from the foreign list and the type is not reported unswept either, so the run says nothing at all about it:\n%s", res)
	}
	if u.Reason != UnsweptMarkerUnreadable {
		t.Errorf("aws_iam_role is unswept for %s, want %s", u.Reason, UnsweptMarkerUnreadable)
	}
}

// TestClassifyTagIndexUnavailableIsNotSweptEither extends issue #1132's
// interception to issue #1136's transient reason.
//
// [discovery.SweepGapTagIndexUnavailable] and
// [discovery.SweepGapMarkerUnreadable] differ in what an operator should DO
// - retry, versus do not bother - which is why discovery keeps them apart.
// For coverage they are the same fact: nothing of the type was classified,
// so nothing may be claimed about it. A run that reported the type swept on
// the transient reason would print "every live resource of aws_iam_role
// carries an ownership marker" having checked none of them, which is the
// exact overclaim #1132 closed for the other reason.
func TestClassifyTagIndexUnavailableIsNotSweptEither(t *testing.T) {
	const gapDetail = "the estate's tag index could not be consulted, because this run has no Resource Groups Tagging API endpoint configured"

	res := classifyFixture(t, discovery.Result{Report: discovery.Report{
		Scans: []discovery.TypeScan{
			{TypeName: "aws_iam_role", Scope: discovery.ScopeAll, Listed: 1},
		},
		SweepGaps: []discovery.SweepGap{
			{TypeName: "aws_iam_role", Reason: discovery.SweepGapTagIndexUnavailable, Detail: gapDetail},
		},
		Unclaimed: []discovery.UnclaimedResource{
			live("aws_iam_role", "estate-own-role", "estate-own-role", nil, nil),
		},
	}})

	for _, typeName := range res.Swept {
		if typeName == "aws_iam_role" {
			t.Fatalf("aws_iam_role carries a TAG_INDEX_UNAVAILABLE gap and is still reported swept: %v\nThe run could not consult the index at all, so it checked nothing and must not say it checked everything.", res.Swept)
		}
	}
	u, ok := res.UnsweptOf("aws_iam_role")
	if !ok {
		t.Fatalf("aws_iam_role carries a TAG_INDEX_UNAVAILABLE gap and is reported neither swept nor unswept:\n%s", res)
	}
	if u.Reason != UnsweptMarkerUnreadable {
		t.Errorf("aws_iam_role is unswept for %s, want %s", u.Reason, UnsweptMarkerUnreadable)
	}
	if !strings.Contains(u.Detail, gapDetail) {
		t.Errorf("the unswept detail does not carry the gap's own reason, so an operator cannot tell a retryable outage from a permanent one:\n%s", u.Detail)
	}
	for _, f := range res.Foreign {
		if f.TypeName == "aws_iam_role" {
			t.Errorf("a %s was reported foreign although the index that would have settled its ownership was never consulted: %s", f.TypeName, f)
		}
	}
}
