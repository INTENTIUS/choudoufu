// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/states"
)

// GitHub issue #2455: live-import -state and an address the configuration
// does not declare. The state is older than the code: it holds
// aws_s3_bucket.stale, which no block declares any more, and aws_vpc.lots[0],
// whose block's count cannot be expanded from configuration alone. Both
// objects are there in the fake live system and match what the state
// recorded, so the live read verifies them.

const undeclaredStateConfig = `
resource "aws_s3_bucket" "logs" {
  bucket = "acme-logs"
}

resource "aws_vpc" "lots" {
  count      = length(aws_s3_bucket.logs.bucket)
  cidr_block = "10.0.0.0/16"
}
`

func undeclaredStateFixture() (*states.State, *idsCloud) {
	cloud := &idsCloud{}
	cloud.put("aws_s3_bucket", liveBucket("acme-logs", nil))
	cloud.put("aws_s3_bucket", liveBucket("acme-stale", nil))
	cloud.put("aws_vpc", liveVPC("vpc-lots", "10.0.0.0/16", nil))

	aws := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("aws")}
	state := states.NewState()
	put := func(typeName, name string, key addrs.InstanceKey, attrs string) {
		state.RootModule().SetResourceInstanceCurrent(
			addrs.Resource{Mode: addrs.ManagedResourceMode, Type: typeName, Name: name}.Instance(key),
			&states.ResourceInstanceObjectSrc{AttrsJSON: []byte(attrs), Status: states.ObjectReady},
			aws, addrs.NoKey,
		)
	}
	put("aws_s3_bucket", "logs", addrs.NoKey, `{"id":"acme-logs","bucket":"acme-logs","tags":null}`)
	put("aws_s3_bucket", "stale", addrs.NoKey, `{"id":"acme-stale","bucket":"acme-stale","tags":null}`)
	put("aws_vpc", "lots", addrs.IntKey(0), `{"id":"vpc-lots","cidr_block":"10.0.0.0/16","tags":null}`)
	return state, cloud
}

func undeclaredStateRatify(t *testing.T, requireDeclared bool) (*Ratification, *idsCloud) {
	t.Helper()
	cfg := loadIDsConfig(t, map[string]string{"main.tf": undeclaredStateConfig})
	state, cloud := undeclaredStateFixture()
	rat, diags := Ratify(context.Background(), Request{
		Estate:          testEstate,
		Config:          cfg,
		State:           state,
		Providers:       &fakeProviders{provider: cloud.provider()},
		RequireDeclared: requireDeclared,
	})
	if diags.HasErrors() {
		t.Fatalf("Ratify: %s", diags.Err())
	}
	if len(cloud.applied) != 0 {
		t.Fatalf("Ratify wrote %v; it must never write", cloud.applied)
	}
	return rat, cloud
}

func entryAt(t *testing.T, rat *Ratification, addr string) Entry {
	t.Helper()
	for _, e := range rat.Entries {
		if e.Addr.String() == addr {
			return e
		}
	}
	t.Fatalf("no entry for %s", addr)
	return Entry{}
}

func verifiedOrDrifted(s Status) bool { return s == StatusVerified || s == StatusDrifted }

// Without the declared check, the read verifies the undeclared instance and
// -approve stamps it: the gap the issue describes, through Ratify's loop
// (ratifyOne reads every instance the state names and never consults the
// configuration's blocks) and Approve's (entryWork stamps every eligible
// entry). It is what the check below is measured against.
func TestStateImport_withoutTheDeclaredCheckStampsAnUndeclaredAddress(t *testing.T) {
	rat, cloud := undeclaredStateRatify(t, false)
	if e := entryAt(t, rat, "aws_s3_bucket.stale"); !verifiedOrDrifted(e.Status) || e.Undeclared != "" {
		t.Fatalf("stale = %+v, want it verified and not withheld", e)
	}
	rep, diags := rat.Approve(context.Background())
	if diags.HasErrors() {
		t.Fatalf("Approve: %s", diags.Err())
	}
	if got := outcomeFor(rep, "aws_s3_bucket.stale"); got != OutcomeStamped {
		t.Fatalf("stale outcome %s; this test pins that the unchecked path stamps it", got)
	}
	if cloud.liveTags(t, "aws_s3_bucket/acme-stale")["tofu-address"] != "aws_s3_bucket.stale" {
		t.Fatalf("the unchecked path did not write the marker it reported")
	}
}

// With the check live-import -state runs, the undeclared instance and the
// one whose count cannot be expanded keep their live verdicts, are listed
// as undeclared with a reason, and -approve writes nothing for either. The
// declared instance beside them is stamped as before.
func TestStateImport_writesNothingForAnUndeclaredAddress(t *testing.T) {
	rat, cloud := undeclaredStateRatify(t, true)

	stale := entryAt(t, rat, "aws_s3_bucket.stale")
	if !verifiedOrDrifted(stale.Status) || stale.Undeclared != Undeclared {
		t.Errorf("stale = %+v, want a live verdict and Undeclared %q", stale, Undeclared)
	}
	if !strings.Contains(stale.Detail, "No resource block aws_s3_bucket.stale") || !strings.Contains(stale.Detail, "Nothing is written for it") {
		t.Errorf("stale detail %q does not say why nothing is written", stale.Detail)
	}

	lots := entryAt(t, rat, "aws_vpc.lots[0]")
	if !verifiedOrDrifted(lots.Status) || lots.Undeclared != DeclaredUndetermined {
		t.Errorf("lots[0] = %+v, want a live verdict and Undeclared %q", lots, DeclaredUndetermined)
	}
	if !strings.Contains(lots.Detail, "count is not statically known") {
		t.Errorf("lots[0] detail %q does not name the count", lots.Detail)
	}

	logs := entryAt(t, rat, "aws_s3_bucket.logs")
	if !verifiedOrDrifted(logs.Status) || logs.Undeclared != "" {
		t.Errorf("logs = %+v, want it verified and declared", logs)
	}

	rep, diags := rat.Approve(context.Background())
	if diags.HasErrors() {
		t.Fatalf("Approve: %s", diags.Err())
	}
	for _, a := range []string{"aws_s3_bucket.stale", "aws_vpc.lots[0]"} {
		if got := outcomeFor(rep, a); got != OutcomeSkipped {
			t.Errorf("%s: outcome %s, want SKIPPED", a, got)
		}
	}
	if got := outcomeFor(rep, "aws_s3_bucket.logs"); got != OutcomeStamped {
		t.Errorf("logs: outcome %s, want STAMPED", got)
	}
	if len(cloud.applied) != 1 || cloud.applied[0] != "aws_s3_bucket/acme-logs" {
		t.Errorf("applied %v, want only aws_s3_bucket/acme-logs", cloud.applied)
	}
	for _, key := range []string{"aws_s3_bucket/acme-stale", "aws_vpc/vpc-lots"} {
		if tags := cloud.liveTags(t, key); tags["tofu-estate"] != "" || tags["tofu-address"] != "" {
			t.Errorf("%s carries markers %v; nothing may be written for it", key, tags)
		}
	}
}
