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

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/live/strict"
	"github.com/intentius/choudoufu/pkg/staterecord"
)

// A marker write that carries a co-change the unread proof accepts
// records that co-change as residue, from the state the provider returned,
// so the next plan under the estate fills it and plans no change for it.
// An unproven or sensitive co-change is refused and records nothing, and
// an instance stamped already records nothing new.
//
// Proving it red: drop the recordCoChanges call in entryWork and
// TestIDsCoChangeResidue_nextPlanIsClean finds no flag in the record and
// the plan setting flag from null to true.

const coChangeResidueConfig = `
resource "aws_s3_bucket" "plain" {
  bucket = "example-plain"
}

resource "aws_s3_bucket" "filled" {
  bucket = "` + coChangeFilled + `"
}
`

const coChangeResiduePairs = `{"address":"aws_s3_bucket.plain","id":"example-plain","from":"hand"}
{"address":"aws_s3_bucket.filled","id":"` + coChangeFilled + `","from":"hand"}`

// ratifyCoChange runs the -ids dry run over cloud with a record store over
// raw.
func ratifyCoChange(t *testing.T, cfg *configs.Config, cloud *coChangeCloud, raw staterecord.Store) *PairsRatification {
	t.Helper()
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+coChangeResiduePairs+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{
			Estate:      testEstate,
			Config:      cfg,
			Providers:   &fakeProviders{provider: cloud.provider()},
			RecordStore: projection.NewRecordEnvelopeStore(raw, idsRecordPrefix()),
		},
		Pairs: pf,
		Plan:  coChangePlanner(cfg),
	})
	if diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", diags.Err())
	}
	return rat
}

// storedResidue is the residue record raw holds for address.
func storedResidue(t *testing.T, raw staterecord.Store, address string) (map[string]cty.Value, string) {
	t.Helper()
	attrs, version, _, _, err := projection.NewRecordEnvelopeStore(raw, idsRecordPrefix()).GetResidueFresh(context.Background(), mustAddr(t, address))
	if err != nil {
		t.Fatalf("reading the residue record of %s: %s", address, err)
	}
	return attrs, version
}

// planFlag builds the projection of address under the estate the way a
// plan -estate does (import, read, fill from the record store) and plans
// the configuration against it, returning flag before and after.
func planFlag(t *testing.T, cfg *configs.Config, cloud *coChangeCloud, raw staterecord.Store, address, id string) (before, after cty.Value) {
	t.Helper()
	ctx := context.Background()
	addr := mustAddr(t, address)
	provAddr := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("aws")}
	res, diags := projection.BuildWith(ctx, cfg, []identity.Resolution{
		{Addr: addr, Class: identity.ClassConcrete, ImportID: id},
	}, projection.SingleProvider(provAddr, cloud.provider()), projection.Options{RecordStore: projection.NewRecordEnvelopeStore(raw, idsRecordPrefix())})
	if diags.HasErrors() {
		t.Fatalf("building the projection: %s", diags.Err())
	}
	plan, planDiags := coChangePlanner(cfg)(ctx, res.State)
	if planDiags.HasErrors() {
		t.Fatalf("planning: %s", planDiags.Err())
	}
	src := plan.Changes.ResourceInstance(addr)
	if src == nil {
		t.Fatalf("the plan holds nothing for %s", address)
	}
	schema := coChangeBucketSchemas()["aws_s3_bucket"]
	change, err := src.Decode(&schema)
	if err != nil {
		t.Fatalf("decoding the change: %s", err)
	}
	b, _ := change.Before.UnmarkDeep()
	a, _ := change.After.UnmarkDeep()
	return b.GetAttr("flag"), a.GetAttr("flag")
}

func coChangeResidueCloud(stateOnly bool) *coChangeCloud {
	return &coChangeCloud{stateOnly: stateOnly, objects: map[string]cty.Value{
		"example-plain": coChangeBucket("example-plain"),
		coChangeFilled:  coChangeBucket(coChangeFilled),
	}}
}

func TestIDsCoChangeResidue_nextPlanIsClean(t *testing.T) {
	const plain, filled = "aws_s3_bucket.plain", "aws_s3_bucket.filled"
	cfg := loadIDsConfig(t, map[string]string{"main.tf": coChangeResidueConfig})

	// The control: before any marker write, the plan fills flag.
	{
		cloud, raw := coChangeResidueCloud(true), idsRecordStore(t)
		if b, a := planFlag(t, cfg, cloud, raw, filled, coChangeFilled); !b.IsNull() || !a.RawEquals(cty.True) {
			t.Fatalf("control: flag %#v -> %#v, want null -> true, so this fixture reproduces the update", b, a)
		}
	}

	cloud, raw := coChangeResidueCloud(true), idsRecordStore(t)
	rat := ratifyCoChange(t, cfg, cloud, raw)
	if !rat.BarHolds {
		t.Fatalf("the bar does not hold: %s", rat.BarReason)
	}
	rep := approvePairs(t, rat)
	if outcomeFor(rep, filled) != OutcomeStamped || outcomeFor(rep, plain) != OutcomeStamped {
		t.Fatalf("outcomes %+v, want both STAMPED", rep.Outcomes)
	}

	attrs, version := storedResidue(t, raw, filled)
	if len(attrs) != 1 || !attrs["flag"].RawEquals(cty.True) {
		t.Fatalf("residue of %s = %#v, want exactly flag = true, the proven co-change", filled, attrs)
	}
	if got, _ := storedResidue(t, raw, plain); len(got) != 0 {
		t.Errorf("residue of %s = %#v, want none: its write carried no co-change", plain, got)
	}

	if b, a := planFlag(t, cfg, cloud, raw, filled, coChangeFilled); !b.RawEquals(cty.True) || !a.RawEquals(cty.True) {
		t.Errorf("after the marker write: flag %#v -> %#v, want true -> true (no change)", b, a)
	}

	t.Run("an instance stamped already records nothing new", func(t *testing.T) {
		applied := len(cloud.applied)
		rat := ratifyCoChange(t, cfg, cloud, raw)
		rep := approvePairs(t, rat)
		if rep == nil {
			t.Fatalf("the bar does not hold on the second run: %s", rat.BarReason)
		}
		if got := outcomeFor(rep, filled); got != OutcomeAlreadyStamped {
			t.Fatalf("%s: %s, want ALREADY_STAMPED", filled, got)
		}
		if len(cloud.applied) != applied {
			t.Errorf("the second run wrote %v", cloud.applied[applied:])
		}
		again, v2 := storedResidue(t, raw, filled)
		if v2 != version || len(again) != 1 || !again["flag"].RawEquals(cty.True) {
			t.Errorf("residue after the second run = %#v at version %q, want flag = true unchanged at %q", again, v2, version)
		}
		if b, a := planFlag(t, cfg, cloud, raw, filled, coChangeFilled); !b.RawEquals(cty.True) || !a.RawEquals(cty.True) {
			t.Errorf("after the second run: flag %#v -> %#v, want no change", b, a)
		}
	})
}

func TestIDsCoChangeResidue_unprovenRecordsNothing(t *testing.T) {
	const filled = "aws_s3_bucket.filled"
	cfg := loadIDsConfig(t, map[string]string{"main.tf": coChangeResidueConfig})
	cloud, raw := coChangeResidueCloud(false), idsRecordStore(t)
	rat := ratifyCoChange(t, cfg, cloud, raw)
	if r := resultFor(t, rat, filled); r.Status != StatusRefused {
		t.Fatalf("%s: %s, want REFUSED: the provider reads flag from the cloud", filled, r.Status)
	}
	if rep := approvePairs(t, rat); rep != nil {
		t.Errorf("-approve reported %+v, want no write", rep.Outcomes)
	}
	if got, _ := storedResidue(t, raw, filled); len(got) != 0 {
		t.Errorf("residue of %s = %#v, want none", filled, got)
	}
}

// The Kubernetes label and Google label carriers share the provider-plan
// write path, and each hands the proven co-change to the record.
func TestApproveCoChangeResidue_eachCarrierNamesTheProvenSet(t *testing.T) {
	t.Run("kubernetes labels", func(t *testing.T) {
		p := coChangeProvider(coChangeObject(), map[string]cty.Value{"flag": cty.True}, "flag")
		out := approveOne(context.Background(), testEstate, mustAddr(t, "example_labelled.app"), coChangeEligible(p), "")
		if out.Outcome != OutcomeStamped || len(out.coChanges) != 1 || out.coChanges[0] != "flag" || !out.written.GetAttr("flag").RawEquals(cty.True) {
			t.Fatalf("outcome %s (%s) co-changes %v, want STAMPED carrying flag = true", out.Outcome, out.Detail, out.coChanges)
		}
	})
	t.Run("google labels", func(t *testing.T) {
		e, p := googleBucketEligible(nil)
		e.schema.Block.Attributes["flag"] = &configschema.Attribute{Type: cty.Bool, Optional: true, Computed: true}
		vals := e.applied.AsValueMap()
		vals["flag"] = cty.NullVal(cty.Bool)
		e.applied = cty.ObjectVal(vals)
		p.cloud = cty.NilVal // reads echo the prior: flag is kept only in state
		p.planHook = func(v cty.Value) cty.Value {
			m := v.AsValueMap()
			if m["flag"].IsNull() {
				m["flag"] = cty.True
			}
			return cty.ObjectVal(m)
		}
		out := approveOne(context.Background(), testEstate, mustAddr(t, "google_storage_bucket.logs"), e, "")
		if out.Outcome != OutcomeStamped || len(out.coChanges) != 1 || out.coChanges[0] != "flag" {
			t.Fatalf("outcome %s (%s) co-changes %v, want STAMPED carrying flag", out.Outcome, out.Detail, out.coChanges)
		}
	})
	t.Run("a write with no co-change", func(t *testing.T) {
		e, _ := googleBucketEligible(nil)
		out := approveOne(context.Background(), testEstate, mustAddr(t, "google_storage_bucket.logs"), e, "")
		if out.Outcome != OutcomeStamped || len(out.coChanges) != 0 {
			t.Fatalf("outcome %s co-changes %v, want STAMPED with none", out.Outcome, out.coChanges)
		}
	})
}

// A sensitive value kept only in state is refused at the write, and
// nothing reaches the record; recordCoChanges refuses it again if handed
// one.
func TestApproveCoChangeResidue_sensitiveIsNeverRecorded(t *testing.T) {
	p := coChangeProvider(coChangeObject(), map[string]cty.Value{"secret": cty.StringVal("example")}, "secret")
	e := coChangeEligible(p)
	addr := mustAddr(t, "example_labelled.app")
	out := approveOne(context.Background(), testEstate, addr, e, "")
	if out.Outcome != OutcomeFailed || len(out.coChanges) != 0 {
		t.Fatalf("outcome %s (%s) co-changes %v, want FAILED carrying none", out.Outcome, out.Detail, out.coChanges)
	}

	raw := idsRecordStore(t)
	store := projection.NewRecordEnvelopeStore(raw, idsRecordPrefix())
	vals := coChangeObject().AsValueMap()
	vals["secret"] = cty.StringVal("example")
	forced := StampOutcome{Addr: addr, Outcome: OutcomeStamped, coChanges: []string{"secret"}, written: cty.ObjectVal(vals)}
	for _, secrets := range []strict.Secrets{strict.Store, strict.Refuse, strict.SSM} {
		if diags := recordCoChanges(context.Background(), store, secrets, addr, e, forced); diags.HasErrors() {
			t.Fatalf("recordCoChanges: %s", diags.Err())
		}
		if got, _ := storedResidue(t, raw, addr.String()); len(got) != 0 {
			t.Errorf("secrets %q: residue = %#v, want nothing recorded for a sensitive attribute", secrets, got)
		}
	}
}
