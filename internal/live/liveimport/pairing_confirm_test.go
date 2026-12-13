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
)

// runRoundsWith is runRounds over a changed configuration and a pairs file
// to start from.
func runRoundsWith(t *testing.T, config string, existing []byte) *PairingResult {
	t.Helper()
	return runRoundsIn(t, roundsCloudObjects(), config, existing)
}

func runRoundsIn(t *testing.T, cloud *roundsCloud, config string, existing []byte) *PairingResult {
	t.Helper()
	var calls []string
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config:      loadIDsConfig(t, map[string]string{"main.tf": config}),
		Estate:      testEstate,
		Index:       roundsVersion(t),
		IndexScope:  "cloud/aws/" + pairAccount + "/x",
		IndexName:   "v.json",
		RootAccount: pairAccount,
		Providers:   pairingProviders,
		Models:      roundsModels(&calls),
		Schemas:     roundsSchemas(),
		DataResults: map[string]cty.Value{
			"data.aws_caller_identity.me": cty.ObjectVal(map[string]cty.Value{"account_id": cty.StringVal(pairAccount)}),
		},
		Live:      &fakeProviders{provider: cloud.provider()},
		PairsPath: "pairs.jsonl",
		Existing:  existing,
	})
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	return res
}

// A block whose only evidence is its tags is asked, never paired: the one
// listed object they match is its candidate, with the tags it matched on,
// and the candidate's line kept by hand pairs it.
func TestPairing_tagsAloneAreAskedNotPaired(t *testing.T) {
	const withCIDR = "  cidr_block = \"10.0.0.0/16\"\n  tags = {\n    Name = \"main\""
	if !strings.Contains(roundsConfig, withCIDR) {
		t.Fatal("the rounds configuration changed; this test no longer drops the VPC's CIDR")
	}
	tagsOnly := strings.Replace(roundsConfig, withCIDR, "  tags = {\n    Name = \"main\"", 1)

	rep := runRoundsWith(t, tagsOnly, nil)
	if _, ok := pairedOf(rep.Report)["aws_vpc.main"]; ok {
		t.Fatalf("aws_vpc.main paired on its tags alone:\n%s", reportText(t, rep.Report))
	}
	if strings.Contains(string(rep.File), "aws_vpc.main") {
		t.Errorf("the pairs file has a line for aws_vpc.main:\n%s", rep.File)
	}
	if len(rep.Report.NeedsConfirmation) != 1 || rep.Report.Counts.NeedsConfirmation != 1 {
		t.Fatalf("needs_confirmation = %+v, want aws_vpc.main alone:\n%s", rep.Report.NeedsConfirmation, reportText(t, rep.Report))
	}
	c := rep.Report.NeedsConfirmation[0]
	if c.Address != "aws_vpc.main" || !c.OnlyCandidate || c.Candidate.ID != "vpc-0main" || c.Tags["Name"] != "main" || c.Tags["team"] != "platform" {
		t.Errorf("needs_confirmation entry = %+v, want vpc-0main on Name = main, team = platform", c)
	}
	if c.Candidate.Line == "" || !strings.Contains(c.Reason, "tags alone") {
		t.Errorf("the entry has no line to keep or no reason: %+v", c)
	}
	for _, n := range rep.Report.Unclaimed {
		if n.ID == "vpc-0main" && !strings.Contains(n.Reason, "aws_vpc.main") {
			t.Errorf("the candidate is listed as unclaimed with no word of the block asked about it: %+v", n)
		}
	}
	// Every other pair stands.
	if _, ok := pairedOf(rep.Report)["aws_sns_topic_subscription.to_queue"]; !ok {
		t.Errorf("the subscription no longer pairs on its relation")
	}

	// The person confirms: the candidate's line, kept as a hand pair.
	again := runRoundsWith(t, tagsOnly, []byte("{\"pairs\":\"v1\"}\n"+c.Candidate.Line+"\n"))
	if len(again.Report.NeedsConfirmation) != 0 {
		t.Errorf("a kept line still asks: %+v", again.Report.NeedsConfirmation)
	}
	if !strings.Contains(string(again.File), `"address":"aws_vpc.main","id":"vpc-0main"`) {
		t.Errorf("the kept line is not in the pairs file:\n%s", again.File)
	}
}
