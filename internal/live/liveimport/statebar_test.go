// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plugins"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/terminal"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

// The plan bar on live-import -state: the root is planned with every
// instance -approve would leave in place, through the planner the -ids tests
// use (a real plan of a real configuration against a mock provider), and
// -approve writes nothing unless that plan has no create, destroy or
// replace.

const stateBarConfig = `
resource "aws_s3_bucket" "logs" {
  bucket = "acme-logs"
}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}
`

// stateObject is one instance of a test state: type, name and the
// attributes the state recorded, as JSON.
type stateObject struct {
	typeName, name, attrs string
}

func stateOf(objs ...stateObject) *states.State {
	aws := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("aws")}
	state := states.NewState()
	for _, o := range objs {
		state.RootModule().SetResourceInstanceCurrent(
			addrs.Resource{Mode: addrs.ManagedResourceMode, Type: o.typeName, Name: o.name}.Instance(addrs.NoKey),
			&states.ResourceInstanceObjectSrc{AttrsJSON: []byte(o.attrs), Status: states.ObjectReady},
			aws, addrs.NoKey,
		)
	}
	return state
}

var (
	stateLogs  = stateObject{"aws_s3_bucket", "logs", `{"id":"acme-logs","bucket":"acme-logs","tags":null}`}
	stateMain  = stateObject{"aws_vpc", "main", `{"id":"vpc-0abc","cidr_block":"10.0.0.0/16","tags":null}`}
	stateStale = stateObject{"aws_s3_bucket", "stale", `{"id":"acme-stale","bucket":"acme-stale","tags":null}`}
)

// stateBarCloud holds every object the states above name, unmarked and as
// the states recorded them.
func stateBarCloud() *idsCloud {
	cloud := &idsCloud{}
	cloud.put("aws_s3_bucket", liveBucket("acme-logs", nil))
	cloud.put("aws_s3_bucket", liveBucket("acme-stale", nil))
	cloud.put("aws_vpc", liveVPC("vpc-0abc", "10.0.0.0/16", nil))
	return cloud
}

func ratifyStateFor(t *testing.T, cloud *idsCloud, cfg *configs.Config, state *states.State, plan PlanFunc) *StateRatification {
	t.Helper()
	rat, diags := RatifyState(context.Background(), StateRequest{
		Request: Request{Estate: testEstate, Config: cfg, State: state, Providers: &fakeProviders{provider: cloud.provider()}},
		Plan:    plan,
	})
	if diags.HasErrors() {
		t.Fatalf("RatifyState: %s", diags.Err())
	}
	if len(cloud.applied) != 0 {
		t.Fatalf("the dry run wrote %v; it must never write", cloud.applied)
	}
	return rat
}

func approveState(t *testing.T, rat *StateRatification) *StampReport {
	t.Helper()
	rep, diags := rat.Approve(context.Background())
	if diags.HasErrors() {
		t.Fatalf("Approve: %s", diags.Err())
	}
	return rep
}

// replacingPlanner is [idsPlanner] with a provider that, like the real
// one, replaces a VPC whose cidr_block changes.
func replacingPlanner(cfg *configs.Config) PlanFunc {
	return func(ctx context.Context, state *states.State) (*plans.Plan, tfdiags.Diagnostics) {
		factory := func() (providers.Interface, error) {
			p := &tofu.MockProvider{
				GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
					Provider:      providers.Schema{Block: &configschema.Block{}},
					ResourceTypes: idsSchemas(),
				},
			}
			p.PlanResourceChangeFn = func(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
				resp := providers.PlanResourceChangeResponse{PlannedState: r.ProposedNewState}
				if r.TypeName == "aws_vpc" && !r.PriorState.IsNull() && !r.ProposedNewState.IsNull() &&
					!r.PriorState.GetAttr("cidr_block").RawEquals(r.ProposedNewState.GetAttr("cidr_block")) {
					resp.RequiresReplace = []cty.Path{cty.GetAttrPath("cidr_block")}
				}
				return resp
			}
			return p, nil
		}
		core, diags := tofu.NewContext(&tofu.ContextOpts{
			Plugins: plugins.NewLibrary(map[addrs.Provider]providers.Factory{
				addrs.NewDefaultProvider("aws"): factory,
			}, nil),
		})
		if diags.HasErrors() {
			return nil, diags
		}
		return core.Plan(ctx, cfg, state, &tofu.PlanOpts{Mode: plans.NormalMode, SkipRefresh: true})
	}
}

// A state that covers every declared instance plans with no create,
// destroy or replace, and -approve stamps it. The undeclared instance
// beside them is withheld and is not in the planned state, so the plan does
// not destroy it.
func TestStateBar_coveringStatePassesAndStamps(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": stateBarConfig})
	cloud := stateBarCloud()
	rat := ratifyStateFor(t, cloud, cfg, stateOf(stateLogs, stateMain, stateStale), idsPlanner(cfg))

	if !rat.Plan.Ran {
		t.Fatalf("no plan was made: %s", rat.Plan.Error)
	}
	if !rat.BarHolds || rat.BarReason != "" {
		t.Fatalf("the bar does not hold: %s (plan %+v)", rat.BarReason, rat.Plan)
	}
	if len(rat.Plan.Deletes) != 0 {
		t.Errorf("the plan destroys %v; an undeclared state instance is not in the planned state", rat.Plan.Deletes)
	}
	for _, a := range []string{"aws_s3_bucket.logs", "aws_vpc.main"} {
		if !rat.InPlan[a] {
			t.Errorf("%s is not in the planned state", a)
		}
	}
	if rat.InPlan["aws_s3_bucket.stale"] {
		t.Errorf("the undeclared instance is in the planned state")
	}

	rep := approveState(t, rat)
	if rep == nil {
		t.Fatalf("Approve wrote nothing with the bar holding")
	}
	for a, want := range map[string]Outcome{
		"aws_s3_bucket.logs":  OutcomeStamped,
		"aws_vpc.main":        OutcomeStamped,
		"aws_s3_bucket.stale": OutcomeSkipped,
	} {
		if got := outcomeFor(rep, a); got != want {
			t.Errorf("%s: outcome %s, want %s", a, got, want)
		}
	}
	if tags := cloud.liveTags(t, "aws_s3_bucket/acme-stale"); tags["tofu-estate"] != "" {
		t.Errorf("the undeclared bucket was marked: %v", tags)
	}
}

// A declared block with no instance in the state, and one whose object is
// gone, each plan as a create: the bar fails, the reason names both and the
// course for a resource not built yet, and -approve writes nothing.
func TestStateBar_missingDeclaredInstanceIsACreateAndApproveWritesNothing(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": stateBarConfig + `
resource "aws_s3_bucket" "extra" {
  bucket = "acme-extra"
}

resource "aws_s3_bucket" "gone" {
  bucket = "acme-gone"
}
`})
	cloud := stateBarCloud()
	gone := stateObject{"aws_s3_bucket", "gone", `{"id":"acme-gone","bucket":"acme-gone","tags":null}`}
	rat := ratifyStateFor(t, cloud, cfg, stateOf(stateLogs, stateMain, gone), idsPlanner(cfg))

	if e := entryAt(t, rat.Ratification, "aws_s3_bucket.gone"); e.Status != StatusMissing {
		t.Fatalf("gone = %+v, want MISSING", e)
	}
	want := []string{"aws_s3_bucket.extra", "aws_s3_bucket.gone"}
	if !slices.Equal(rat.Plan.Creates, want) {
		t.Fatalf("creates = %v, want %v", rat.Plan.Creates, want)
	}
	if rat.BarHolds {
		t.Fatalf("the bar holds with two creates")
	}
	for _, w := range []string{"2 to create (aws_s3_bucket.extra, aws_s3_bucket.gone)", "the state is incomplete", "not built yet", "comment its block out"} {
		if !strings.Contains(rat.BarReason, w) {
			t.Errorf("bar reason %q does not contain %q", rat.BarReason, w)
		}
	}

	if rep := approveState(t, rat); rep != nil {
		t.Errorf("Approve returned a report with the bar not holding: %+v", rep)
	}
	if len(cloud.applied) != 0 {
		t.Errorf("Approve wrote %v with the bar not holding", cloud.applied)
	}
}

// A DRIFTED instance whose drift is an argument the configuration sets
// plans as an in-place update. It is listed, the bar holds, and -approve
// stamps it as it stamps a VERIFIED one.
func TestStateBar_driftedInPlaceIsListedAndStamped(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": stateBarConfig})
	cloud := stateBarCloud()
	cloud.put("aws_s3_bucket", liveBucket("acme-logs", map[string]string{"team": "ops"}))
	rat := ratifyStateFor(t, cloud, cfg, stateOf(stateLogs, stateMain), idsPlanner(cfg))

	if e := entryAt(t, rat.Ratification, "aws_s3_bucket.logs"); e.Status != StatusDrifted {
		t.Fatalf("logs = %+v, want DRIFTED", e)
	}
	if !slices.Contains(rat.Plan.Updates, "aws_s3_bucket.logs") {
		t.Errorf("updates = %v, want aws_s3_bucket.logs listed", rat.Plan.Updates)
	}
	if !rat.BarHolds {
		t.Fatalf("an in-place update failed the bar: %s", rat.BarReason)
	}
	rep := approveState(t, rat)
	if rep == nil {
		t.Fatalf("Approve wrote nothing with the bar holding")
	}
	if got := outcomeFor(rep, "aws_s3_bucket.logs"); got != OutcomeStamped {
		t.Errorf("logs: outcome %s, want STAMPED", got)
	}
}

// A DRIFTED instance whose drift the configuration settles by replacing
// the object fails the bar, and the reason says so.
func TestStateBar_driftedReplaceFailsTheBar(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": stateBarConfig})
	cloud := stateBarCloud()
	cloud.put("aws_vpc", liveVPC("vpc-0abc", "10.1.0.0/16", nil))
	rat := ratifyStateFor(t, cloud, cfg, stateOf(stateLogs, stateMain), replacingPlanner(cfg))

	if e := entryAt(t, rat.Ratification, "aws_vpc.main"); e.Status != StatusDrifted {
		t.Fatalf("main = %+v, want DRIFTED", e)
	}
	if !slices.Equal(rat.Plan.Replaces, []string{"aws_vpc.main"}) {
		t.Fatalf("replaces = %v, want [aws_vpc.main]", rat.Plan.Replaces)
	}
	if rat.BarHolds {
		t.Fatalf("the bar holds with a replace")
	}
	for _, w := range []string{"1 to replace (aws_vpc.main)", "forces a new one"} {
		if !strings.Contains(rat.BarReason, w) {
			t.Errorf("bar reason %q does not contain %q", rat.BarReason, w)
		}
	}
	if rep := approveState(t, rat); rep != nil || len(cloud.applied) != 0 {
		t.Errorf("Approve wrote with the bar not holding: report %+v, applied %v", rep, cloud.applied)
	}
}

// The `live-import -state -json` document. Other repositories parse it, so
// its shape is pinned by testdata/state-report: dry-run.json (a verified
// pair, an undeclared instance and a declared block with no instance, so the
// plan has a create and the bar does not hold) and approve.json (the bar
// holds and the writes are reported). Keys and structural values are
// compared exactly, prose for presence only, as for the -ids document.
func TestStateJSON_dryRun(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": stateBarConfig + `
resource "aws_s3_bucket" "extra" {
  bucket = "acme-extra"
}
`})
	rat := ratifyStateFor(t, stateBarCloud(), cfg, stateOf(stateLogs, stateMain, stateStale), idsPlanner(cfg))
	assertStateDocument(t, rat.Document("import.tfstate", false, nil), "dry-run.json")

	rep := approveState(t, rat)
	doc := rat.Document("import.tfstate", true, rep)
	if !doc.Approve || doc.Wrote || doc.Stamped != nil || doc.IdentitiesRecorded != nil || doc.BarHolds {
		t.Errorf("approve with the bar not holding: approve %v wrote %v stamped %+v bar %v", doc.Approve, doc.Wrote, doc.Stamped, doc.BarHolds)
	}
	for _, e := range doc.Entries {
		if e.Outcome != "" {
			t.Errorf("%s: outcome %q with nothing written", e.Address, e.Outcome)
		}
	}
}

func TestStateJSON_approve(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": stateBarConfig})
	rat := ratifyStateFor(t, stateBarCloud(), cfg, stateOf(stateLogs, stateMain, stateStale), idsPlanner(cfg))
	rep := approveState(t, rat)
	if rep == nil {
		t.Fatalf("nothing written; bar: %s", rat.BarReason)
	}
	assertStateDocument(t, rat.Document("import.tfstate", true, rep), "approve.json")
}

// The text report of the same dry run prints the plan and the bar, and
// keeps the lines readers of the report already match.
func TestStateHuman_barFails(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": stateBarConfig + `
resource "aws_s3_bucket" "extra" {
  bucket = "acme-extra"
}
`})
	rat := ratifyStateFor(t, stateBarCloud(), cfg, stateOf(stateLogs, stateMain, stateStale), idsPlanner(cfg))
	for _, approve := range []bool{false, true} {
		rep := views.LiveImportReport{Estate: rat.Estate, StatePath: "import.tfstate"}
		for _, e := range rat.Entries {
			rep.Entries = append(rep.Entries, views.LiveImportEntry{Addr: e.Addr.String(), TypeName: e.TypeName, Status: string(e.Status), Detail: e.Detail, LiveID: e.LiveID, Undeclared: string(e.Undeclared)})
		}
		rep.Bar = &views.LiveImportBar{Plan: rat.PlanView(), Holds: rat.BarHolds, Reason: rat.BarReason, Approve: approve}

		streams, done := terminal.StreamsForTesting(t)
		views.NewLiveImport(views.NewView(streams)).Ratification(rep)
		out := done(t).Stdout()
		wants := []string{
			"VERIFIED (2)",
			"UNDECLARED (1)",
			"2 of 3 resource instance(s) are eligible for stamping (VERIFIED or DRIFTED).",
			"1 to create, 0 to update in place, 0 to destroy, 0 to replace.",
			"  create: aws_s3_bucket.extra",
		}
		if approve {
			wants = append(wants, "Nothing was written: with every instance")
		} else {
			wants = append(wants, "No tag has been written, and -approve would write none: with every instance")
		}
		for _, want := range wants {
			if !strings.Contains(out, want) {
				t.Errorf("approve=%v: output does not contain %q:\n%s", approve, want, out)
			}
		}
		if strings.Contains(out, "Rerun with -approve to stamp") {
			t.Errorf("approve=%v: the report invites -approve with the bar not holding:\n%s", approve, out)
		}
		if strings.Contains(out, "failed, ") {
			t.Errorf("approve=%v: the report carries a stamp count line with nothing stamped:\n%s", approve, out)
		}
	}
}

func assertStateDocument(t *testing.T, doc views.LiveImportStateDocument, fixture string) {
	t.Helper()
	encoded, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var got any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "state-report", fixture))
	if err != nil {
		t.Fatal(err)
	}
	var want any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatalf("%s: %s", fixture, err)
	}
	var problems []string
	compareIDsJSON("", got, want, &problems)
	if len(problems) > 0 {
		pretty, _ := json.MarshalIndent(doc, "", "  ")
		t.Errorf("the document does not match testdata/state-report/%s:\n  %s\n\ngot:\n%s", fixture, strings.Join(problems, "\n  "), pretty)
	}
}
