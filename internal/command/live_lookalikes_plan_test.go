// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/live/check"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/live/foreign"
	"github.com/intentius/choudoufu/internal/plans"
)

// lookalikeRunner builds a runner holding the classification the sweep would
// have produced for one declared aws_route_table and the given unowned live
// route tables.
func lookalikeRunner(t *testing.T, unowned ...discovery.UnclaimedResource) *liveRunner {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("resource \"aws_route_table\" \"main\" {\n  vpc_id = \"vpc-1\"\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	load := check.Load(context.Background(), dir)
	if load.Config == nil {
		t.Fatalf("configuration did not load: %v", load.Diags)
	}
	addr := lookalikeAddr(t)
	report := discovery.Report{
		Scans:     []discovery.TypeScan{{TypeName: "aws_route_table", Filtering: discovery.FilterClientSide, Scope: discovery.ScopeAll, Listed: len(unowned)}},
		Unbound:   []addrs.AbsResourceInstance{addr},
		Unclaimed: unowned,
	}
	req := foreign.Request{Estate: "demo", Config: load.Config, Report: &report}
	res, diags := foreign.Classify(context.Background(), req)
	if diags.HasErrors() {
		t.Fatalf("classification failed: %s", diags.Err())
	}
	return &liveRunner{lookalikeClassified: res, lookalikeReq: req}
}

func lookalikeAddr(t *testing.T) addrs.AbsResourceInstance {
	t.Helper()
	addr, diags := addrs.ParseAbsResourceInstanceStr("aws_route_table.main")
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	return addr
}

func createPlanFor(addr addrs.AbsResourceInstance) *plans.Plan {
	return &plans.Plan{Changes: &plans.Changes{Resources: []*plans.ResourceInstanceChangeSrc{{
		Addr:      addr,
		ChangeSrc: plans.ChangeSrc{Action: plans.Create},
	}}}}
}

// GitHub issue #2452: the findings travel with the plan as JSON under
// "live_lookalikes"; a plan with none carries nothing.
func TestRecordLookalikes_CarriesFindingsOnThePlan(t *testing.T) {
	r := lookalikeRunner(t, discovery.UnclaimedResource{
		TypeName:     "aws_route_table",
		ImportID:     "rtb-stripped",
		IdentityAttr: "id",
		Resource:     cty.NilVal,
	})
	plan := createPlanFor(lookalikeAddr(t))
	r.recordLookalikes(nil, plan)

	var got []struct {
		Address       string `json:"address"`
		Type          string `json:"type"`
		LiveID        string `json:"live_id"`
		Basis         string `json:"basis"`
		MarkerEstate  string `json:"marker_estate"`
		MarkerAddress string `json:"marker_address"`
	}
	if err := json.Unmarshal(plan.LiveLookalikes, &got); err != nil {
		t.Fatalf("plan.LiveLookalikes = %q is not a JSON array: %s", plan.LiveLookalikes, err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d finding(s), want 1: %s", len(got), plan.LiveLookalikes)
	}
	f := got[0]
	if f.Address != "aws_route_table.main" || f.Type != "aws_route_table" || f.LiveID != "rtb-stripped" {
		t.Errorf("finding = %+v", f)
	}
	if f.Basis != "single_unowned" || f.MarkerEstate != "demo" || f.MarkerAddress != "aws_route_table.main" {
		t.Errorf("finding = %+v, want basis single_unowned and the demo marker pair", f)
	}
}

func TestRecordLookalikes_NothingFoundLeavesThePlanAlone(t *testing.T) {
	r := lookalikeRunner(t)
	plan := createPlanFor(lookalikeAddr(t))
	r.recordLookalikes(nil, plan)
	if plan.LiveLookalikes != nil {
		t.Errorf("a plan with no lookalike carries %q", plan.LiveLookalikes)
	}

	// A run that did not sweep has nothing to match against.
	plan = createPlanFor(lookalikeAddr(t))
	(&liveRunner{}).recordLookalikes(nil, plan)
	if plan.LiveLookalikes != nil {
		t.Errorf("a run with no sweep carries %q", plan.LiveLookalikes)
	}
}
