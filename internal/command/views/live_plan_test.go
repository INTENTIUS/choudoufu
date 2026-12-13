// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package views

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/terminal"
)

// TestLivePlan_progressGoesToStderr pins the property the "sweep
// progress" feature depends on: a heartbeat is stderr-only, never stdout,
// so it can never end up in anything a script reads from this command's
// output - today that is everything live-plan prints on success, since it
// has no -json mode. It also checks the line names the type just scanned
// and both running counts, since those are what makes it a heartbeat rather
// than decoration.
func TestLivePlan_progressGoesToStderr(t *testing.T) {
	streams, done := terminal.StreamsForTesting(t)
	v := NewLivePlan(NewView(streams).SetRunningInAutomation(true))

	v.Progress(LiveProgress{
		TypeName:       "aws_cloudwatch_log_group",
		TypesScanned:   12,
		ResourcesFound: 37,
	})

	out := done(t)
	if got := out.Stdout(); got != "" {
		t.Errorf("a progress heartbeat wrote to stdout: %q", got)
	}
	stderr := out.Stderr()
	for _, want := range []string{"12", "37", "aws_cloudwatch_log_group"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
	}
}

// TestLivePlan_unownedSection renders one of each disposition and pins
// the shape: the heading with its at-a-glance split, the copyable adoption
// line with the exact tag values, and the in-the-way entries naming what
// blocks them. The wording of the intro is the section's own business; the
// lines an operator acts on are not.
func TestLivePlan_unownedSection(t *testing.T) {
	streams, done := terminal.StreamsForTesting(t)
	v := NewLivePlan(NewView(streams).SetRunningInAutomation(true))

	v.Unowned([]LiveUnowned{
		{
			Addr:          "aws_iam_role.app",
			TypeName:      "aws_iam_role",
			LiveID:        "app-role",
			MarkerEstate:  "dev",
			MarkerAddress: "aws_iam_role.app",
		},
		{
			Addr:     "aws_s3_bucket.data",
			TypeName: "aws_s3_bucket",
			LiveID:   "shared-data",
			HeldBy:   "prod",
		},
		{
			Addr:     "aws_s3_bucket.logs",
			TypeName: "aws_s3_bucket",
			LiveID:   "orphan-logs",
		},
	})

	got := done(t).Stdout()

	for _, want := range []string{
		"Unowned: 3 live resources hold identities this configuration declares (1 adoptable, 2 in the way)",
		"aws_iam_role.app [ADOPTABLE] <- aws_iam_role app-role",
		"      adopt by writing: tofu-estate=dev tofu-address=aws_iam_role.app",
		"aws_s3_bucket.data [IN_THE_WAY] <- aws_s3_bucket shared-data",
		`held by estate "prod"`,
		"aws_s3_bucket.logs [IN_THE_WAY] <- aws_s3_bucket orphan-logs",
		"Pass -estate=<name>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the section does not contain %q:\n%s", want, got)
		}
	}

	// No line of this section may parse as an omission entry: the test
	// harnesses read "<address> [REASON]" lines out of the plan output, and a
	// section entry masquerading as one would be counted as an omission.
	for _, line := range strings.Split(got, "\n") {
		trimmed := strings.TrimRight(line, " ")
		if strings.HasSuffix(trimmed, "[UNOWNED]") {
			t.Errorf("a section line ends in [UNOWNED], which only an omission entry may: %q", line)
		}
	}
}

// TestLivePlan_unownedSectionEmpty: nothing refused, nothing rendered.
// The ownership check runs on every instance the projection reads, so an
// empty list carries no coverage question the way an empty sweep does, and a
// standing empty section would bury the sections that do say something.
func TestLivePlan_unownedSectionEmpty(t *testing.T) {
	streams, done := terminal.StreamsForTesting(t)
	v := NewLivePlan(NewView(streams).SetRunningInAutomation(true))

	v.Unowned(nil)

	if got := done(t).Stdout(); got != "" {
		t.Errorf("an empty unowned list rendered output:\n%s", got)
	}
}

// TestLivePlan_guidedFallback pins the one-sentence note a configured
// but fallen-back guided-discovery pass renders: the heading names what
// happened, and discovery's own reason - passed through unedited - is the
// body.
func TestLivePlan_guidedFallback(t *testing.T) {
	streams, done := terminal.StreamsForTesting(t)
	v := NewLivePlan(NewView(streams).SetRunningInAutomation(true))

	v.GuidedFallback(`the record store's hint for estate "unit" is stale (72h0m0s old, over the 168h0m0s limit); falling back to full enumeration`)

	got := done(t).Stdout()
	for _, want := range []string{
		"Guided discovery: fell back to a full sweep",
		`the record store's hint for estate "unit" is stale`,
		"falling back to full enumeration",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the note does not contain %q:\n%s", want, got)
		}
	}
}

// TestLivePlan_lookalikesSection pins the lookalike guard's exact
// wording: a matchTable-confirmed warning names what it matched on, a
// generic warning (no matchTable entry) says only that a live resource
// exists, and both name the live ID and print the adoption remedy.
func TestLivePlan_lookalikesSection(t *testing.T) {
	streams, done := terminal.StreamsForTesting(t)
	v := NewLivePlan(NewView(streams).SetRunningInAutomation(true))

	v.Lookalikes([]LiveLookalike{
		{
			Addr:          "aws_security_group.main",
			TypeName:      "aws_security_group",
			LiveID:        "sg-0abc",
			Matched:       []LiveTag{{Key: "name", Value: "live-e2e-main"}},
			MarkerEstate:  "live-e2e",
			MarkerAddress: "aws_security_group.main",
			Hint:          "aws ec2 create-tags --resources 'sg-0abc' --tags 'Key=tofu-estate,Value=live-e2e' 'Key=tofu-address,Value=aws_security_group.main'",
		},
		{
			Addr:          "aws_route_table.main",
			TypeName:      "aws_route_table",
			LiveID:        "rtb-stripped",
			MarkerEstate:  "live-e2e",
			MarkerAddress: "aws_route_table.main",
		},
	})

	got := done(t).Stdout()

	for _, want := range []string{
		"Possible duplicates: 2 planned creates may duplicate a live resource this estate does not own",
		"aws_security_group.main [POSSIBLE DUPLICATE] ~ aws_security_group sg-0abc",
		"matched on: name=live-e2e-main",
		"a live aws_security_group this estate does not own matches this create",
		"exactly (sg-0abc); if this create duplicates it, adopt instead:",
		"adopt with: aws ec2 create-tags --resources 'sg-0abc'",
		"aws_route_table.main [POSSIBLE DUPLICATE] ~ aws_route_table rtb-stripped",
		"a live aws_route_table this estate does not own exists (rtb-stripped);",
		"if this create duplicates it, adopt instead:",
		"adopt by writing: tofu-estate=live-e2e tofu-address=aws_route_table.main",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the section does not contain %q:\n%s", want, got)
		}
	}
}

// TestLivePlan_guidedFallbackEmpty: an empty reason renders nothing,
// which is the case for every pass that never configured guided discovery at
// all and for every pass where it engaged successfully - neither is
// something an operator needs told about on every run.
func TestLivePlan_guidedFallbackEmpty(t *testing.T) {
	streams, done := terminal.StreamsForTesting(t)
	v := NewLivePlan(NewView(streams).SetRunningInAutomation(true))

	v.GuidedFallback("")

	if got := done(t).Stdout(); got != "" {
		t.Errorf("an empty fallback reason rendered output:\n%s", got)
	}
}

// TestLivePlan_lookalikesSectionEmpty: no warnings, nothing rendered -
// the ordinary case, since a plan with nothing to warn about should print
// nothing about it.
func TestLivePlan_lookalikesSectionEmpty(t *testing.T) {
	streams, done := terminal.StreamsForTesting(t)
	v := NewLivePlan(NewView(streams).SetRunningInAutomation(true))

	v.Lookalikes(nil)

	if got := done(t).Stdout(); got != "" {
		t.Errorf("an empty lookalike list rendered output:\n%s", got)
	}
}

// TestLivePlanDocument_topLevelShapeIsPinned pins GitHub issue #788's
// document by VALUE, not by field access, because its whole point is being
// somebody else's wire format: INTENTIUS/chant's terraform lexicon (chant
// #2104) and behold both read it, and neither of them recompiles when this
// struct does. A renamed json tag, a reordered field, an omitempty added or
// dropped, a section quietly becoming an object - each is invisible to a
// test that reads doc.Bound[0].Addr and each breaks those readers.
//
// GitHub issue #894 is why this exists now: that issue made the document
// reachable from three command shapes instead of one, and its own text says
// "Nothing about the document's shape needs to change". This is what makes
// that a check rather than an intention.
//
// If a field is deliberately added, this test fails and the fix is to
// update `want` below AND to say in the pull request which consumers were
// told. Do not update it to make a red run green.
//
// GitHub issue #967 moved it once, additively: "identity" lost its
// omitempty, so it is on the wire for every bound row. The second bound
// entry below is what pins that - a row with no live id at all still
// renders the key, as "". Restore the omitempty and this test goes red on
// that row alone, which is the check being load-bearing.
//
// The shape it models is a record-backed instance
// (identity.ClassRecordBacked, GitHub issue #73): its values live in the
// estate's record store and it names no cloud object, so there is no live
// id to state. No run produces one today - lint's RuleLogicalResource
// refuses a record-admitted type before resolution runs, per
// [identity.ClassRecordBacked]'s own doc comment - which is precisely why
// it is pinned HERE, by hand, rather than left to a command-level test: a
// consumer's parser must not start depending on the key's presence being
// the same thing as the estate having no record-backed resources in it.
func TestLivePlanDocument_topLevelShapeIsPinned(t *testing.T) {
	streams, done := terminal.StreamsForTesting(t)
	v := NewLivePlanJSON(NewView(streams))

	// Every field populated, including the three that carry omitempty
	// somewhere inside them, so that this pins what a full document looks
	// like rather than what an empty one does.
	if !v.Document(LivePlanDocument{
		Estate:           "dev",
		ChoudoufuVersion: "0.6.0",
		UpstreamVersion:  "1.13.0",
		Bound: []LivePlanBound{
			{
				Addr:           "aws_vpc.main",
				TypeName:       "aws_vpc",
				Identity:       "vpc-42",
				IdentityValues: map[string]string{"id": "vpc-42"},
				Source:         LivePlanBoundMarker,
			},
			{
				Addr:     "random_pet.suffix",
				TypeName: "random_pet",
				Source:   LivePlanBoundRecord,
			},
		},
		Omissions: []LiveOmission{
			{Addr: "aws_s3_bucket.data", Reason: "UNOWNED", Detail: "somebody else holds it"},
		},
		Unowned: []LiveUnowned{
			{
				Addr:          "aws_s3_bucket.data",
				TypeName:      "aws_s3_bucket",
				LiveID:        "tofu-dev-data",
				MarkerEstate:  "dev",
				MarkerAddress: "aws_s3_bucket.data",
			},
		},
		Adoptable: []LivePlanAdoptable{
			{
				Addr:          "aws_vpc.adoptable",
				TypeName:      "aws_vpc",
				LiveID:        "vpc-997b17c0",
				Matched:       []LivePlanMatchedArgument{{Attribute: "cidr_block", Value: "10.77.0.0/16"}},
				MarkerEstate:  "dev",
				MarkerAddress: "aws_vpc.adoptable",
				AdoptCommand:  "aws ec2 create-tags --resources 'vpc-997b17c0' --tags 'Key=tofu-estate,Value=dev' 'Key=tofu-address,Value=aws_vpc.adoptable'",
			},
		},
		Swept: []string{"aws_vpc"},
		Diagnostics: []LivePlanDiagnostic{
			{Severity: "warning", Summary: "State file present but not consulted", Detail: "it was left untouched"},
		},
	}) {
		t.Fatal("Document reported a marshalling failure")
	}

	const want = `{
  "estate": "dev",
  "choudoufu_version": "0.6.0",
  "upstream_version": "1.13.0",
  "bound": [
    {
      "addr": "aws_vpc.main",
      "type": "aws_vpc",
      "identity": "vpc-42",
      "identity_values": {
        "id": "vpc-42"
      },
      "source": "marker"
    },
    {
      "addr": "random_pet.suffix",
      "type": "random_pet",
      "identity": "",
      "source": "record"
    }
  ],
  "omissions": [
    {
      "addr": "aws_s3_bucket.data",
      "reason": "UNOWNED",
      "detail": "somebody else holds it"
    }
  ],
  "unowned": [
    {
      "addr": "aws_s3_bucket.data",
      "type": "aws_s3_bucket",
      "identity": "tofu-dev-data",
      "adopt_tofu_estate": "dev",
      "adopt_tofu_address": "aws_s3_bucket.data"
    }
  ],
  "foreign": null,
  "adoptable": [
    {
      "addr": "aws_vpc.adoptable",
      "type": "aws_vpc",
      "identity": "vpc-997b17c0",
      "matched": [
        {
          "attribute": "cidr_block",
          "value": "10.77.0.0/16"
        }
      ],
      "adopt_tofu_estate": "dev",
      "adopt_tofu_address": "aws_vpc.adoptable",
      "adopt_command": "aws ec2 create-tags --resources 'vpc-997b17c0' --tags 'Key=tofu-estate,Value=dev' 'Key=tofu-address,Value=aws_vpc.adoptable'"
    }
  ],
  "swept": [
    "aws_vpc"
  ],
  "diagnostics": [
    {
      "severity": "warning",
      "summary": "State file present but not consulted",
      "detail": "it was left untouched"
    }
  ]
}
`
	out := done(t)
	if got := out.Stdout(); got != want {
		t.Errorf("the document's wire shape moved.\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	if got := out.Stderr(); got != "" {
		t.Errorf("Document wrote to stderr on a successful marshal: %q", got)
	}
}

// TestLivePlan_unownedAdoptionHintOnALabelSurface: GitHub issue
// #1108's consequence for this view. Reading a Kubernetes object's label
// is what makes it possible for one to appear in this section at all, and
// the adoption hint an operator copies out of it has to be the write that
// would actually adopt it. On a label surface that is one estate label:
// #1016 ruled there is no tofu-address on this substrate, so a hint naming
// one sends the reader to write a marker nothing reads - and, with the
// MarkerAddress field empty, would print a bare trailing "tofu-address=".
//
// Proved red by restoring the single-branch body of the ADOPTABLE case in
// [LivePlanView.Unowned]:
//
//	out("      adopt by writing: tofu-estate=" + u.MarkerEstate + " tofu-address=" + u.MarkerAddress + "\n")
func TestLivePlan_unownedAdoptionHintOnALabelSurface(t *testing.T) {
	streams, done := terminal.StreamsForTesting(t)
	v := NewLivePlan(NewView(streams).SetRunningInAutomation(true))

	v.Unowned([]LiveUnowned{
		{
			Addr:         "kubernetes_config_map.app",
			TypeName:     "kubernetes_config_map",
			LiveID:       "smoke-k8s/app-config",
			MarkerEstate: "smoke-k8s",
		},
	})

	got := done(t).Stdout()

	if want := "      adopt by writing: tofu-estate=smoke-k8s\n"; !strings.Contains(got, want) {
		t.Errorf("the section does not carry the label-only adoption hint %q:\n%s", want, got)
	}
	if strings.Contains(got, "tofu-address") {
		t.Errorf("the adoption hint for a label surface names tofu-address, which #1016 ruled does not exist there:\n%s", got)
	}
	if strings.Contains(got, "Write both tags") {
		t.Errorf("the adoption hint for a label surface says to write two tags:\n%s", got)
	}
}

// TestLivePlan_lookalikesPostCreateWindow is GitHub issue #2009's option D:
// a create whose type is marked only after its create returns says that an
// apply killed in between leaves an unmarked object this guard cannot tell
// apart from any other unowned one, and still prints the adopt command; a
// create of any other type keeps the wording it had.
func TestLivePlan_lookalikesPostCreateWindow(t *testing.T) {
	streams, done := terminal.StreamsForTesting(t)
	v := NewLivePlan(NewView(streams).SetRunningInAutomation(true))

	v.Lookalikes([]LiveLookalike{
		{
			Addr:             "aws_route53_zone.dns",
			TypeName:         "aws_route53_zone",
			LiveID:           "Z0KILLED",
			MarkerEstate:     "live-e2e",
			MarkerAddress:    "aws_route53_zone.dns",
			Hint:             "aws resourcegroupstaggingapi tag-resources --resource-arn-list 'arn:aws:route53:::hostedzone/Z0KILLED'",
			PostCreateMarker: true,
		},
		{
			Addr:             "aws_route53_health_check.web",
			TypeName:         "aws_route53_health_check",
			LiveID:           "hc-killed",
			Matched:          []LiveTag{{Key: "fqdn", Value: "web.example."}},
			MarkerEstate:     "live-e2e",
			MarkerAddress:    "aws_route53_health_check.web",
			PostCreateMarker: true,
		},
		{
			Addr:          "aws_route_table.main",
			TypeName:      "aws_route_table",
			LiveID:        "rtb-stripped",
			MarkerEstate:  "live-e2e",
			MarkerAddress: "aws_route_table.main",
		},
	})

	got := done(t).Stdout()
	flat := strings.Join(strings.Fields(got), " ")

	for _, want := range []string{
		"a live aws_route53_zone this estate does not own exists (Z0KILLED). aws_route53_zone cannot take its tofu-estate and tofu-address tags in its create call; they are written only after the create returns, so an apply killed between the create and that write leaves an unmarked aws_route53_zone, which this check cannot tell apart from any other unowned one. If this create duplicates it, adopt instead:",
		"adopt with: aws resourcegroupstaggingapi tag-resources --resource-arn-list 'arn:aws:route53:::hostedzone/Z0KILLED'",
		"matched on: fqdn=web.example.",
		"a live aws_route53_health_check this estate does not own matches this create exactly (hc-killed). aws_route53_health_check cannot take its tofu-estate and tofu-address tags in its create call; they are written only after the create returns, so an apply killed between the create and that write leaves an unmarked aws_route53_health_check, which this check cannot tell apart from any other unowned one. If this create duplicates it, adopt instead:",
		"adopt by writing: tofu-estate=live-e2e tofu-address=aws_route53_health_check.web",
		"a live aws_route_table this estate does not own exists (rtb-stripped); if this create duplicates it, adopt instead: adopt by writing: tofu-estate=live-e2e tofu-address=aws_route_table.main",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("the section does not contain %q:\n%s", want, got)
		}
	}
	if n := strings.Count(flat, "apply killed"); n != 2 {
		t.Errorf("the killed-apply sentence appears %d times, want 2 (once per post-create type, never for aws_route_table):\n%s", n, got)
	}
}

// TestLivePlan_untaggableGapStatesTheRecordRuling pins the grouped
// TYPE_NOT_TAGGABLE paragraph to GitHub issue #2119's D3 ruling, which is
// the same on every platform: with the record present a removed untaggable
// block plans its destroy, and with the record lost the resource is left
// running unowned, unwarned, with live/RECOVERY.md's recovery. It used to
// tell the reader to destroy before removing the block, which the record
// leg made untrue. One AWS gap and one Azure gap share the paragraph.
func TestLivePlan_untaggableGapStatesTheRecordRuling(t *testing.T) {
	streams, done := terminal.StreamsForTesting(t)
	view := NewView(streams).SetRunningInAutomation(true)
	view.SetVerbose(true)
	v := NewLivePlan(view)

	v.Foreign(LiveForeign{SweepGaps: []LiveSweepGap{
		{TypeName: "aws_iam_role_policy", Reason: "TYPE_NOT_TAGGABLE", Detail: "per-gap detail"},
		{TypeName: "azurerm_subnet", Reason: "TYPE_NOT_TAGGABLE", Detail: "per-gap detail"},
	}})

	got := strings.Join(strings.Fields(done(t).Stdout()), " ")
	for _, want := range []string{
		"aws_iam_role_policy, azurerm_subnet [TYPE_NOT_TAGGABLE]",
		"removing its block still plans the destroy",
		"left running unowned, and no plan warns about it",
		`live/RECOVERY.md, "A removed block of an untaggable type, record lost"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the untaggable paragraph does not say %q:\n%s", want, got)
		}
	}
	for _, stale := range []string{"deletes the only record", "Destroy it before removing its block"} {
		if strings.Contains(got, stale) {
			t.Errorf("the untaggable paragraph still says %q, which #2119's D3 ruling contradicts:\n%s", stale, got)
		}
	}
}

// GitHub issue #2452: the lookalike guard's findings as data. One entry per
// finding, a basis that says why it matched, and a document with no key when
// there are none.
func TestLivePlanLookalikes_Shape(t *testing.T) {
	got := LivePlanLookalikes([]LiveLookalike{
		{Addr: "aws_vpc.main", TypeName: "aws_vpc", LiveID: "vpc-1", Matched: []LiveTag{{Key: "cidr_block", Value: "10.0.0.0/16"}}, MarkerEstate: "demo", MarkerAddress: "aws_vpc.main", Hint: "choudoufu live-tag ..."},
		{Addr: "aws_route_table.main", TypeName: "aws_route_table", LiveID: "rtb-1", MarkerEstate: "demo", MarkerAddress: "aws_route_table.main"},
		{Addr: "aws_eip.a", TypeName: "aws_eip", LiveID: "eipalloc-1", HeldBy: "ACK"},
	})
	if len(got) != 3 {
		t.Fatalf("got %d entries, want 3", len(got))
	}
	if got[0].Basis != "matched_attributes" || len(got[0].MatchedOn) != 1 || got[0].MatchedOn[0].Attribute != "cidr_block" || got[0].AdoptCommand == "" {
		t.Errorf("first entry = %+v", got[0])
	}
	if got[1].Basis != "single_unowned" || got[1].MarkerAddress != "aws_route_table.main" {
		t.Errorf("second entry = %+v", got[1])
	}
	if got[2].Basis != "controller_held" || got[2].HeldBy != "ACK" {
		t.Errorf("third entry = %+v", got[2])
	}
	if LivePlanLookalikes(nil) != nil {
		t.Errorf("no findings must give nil")
	}

	raw, err := json.Marshal(LivePlanDocument{LiveLookalikes: got[:1]})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"live_lookalikes":[{"address":"aws_vpc.main"`) {
		t.Errorf("document does not carry the key: %s", raw)
	}
	raw, err = json.Marshal(LivePlanDocument{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "live_lookalikes") {
		t.Errorf("a document with no findings carries the key: %s", raw)
	}
}
