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

	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/pkg/staterecord"
)

// GitHub issue #2454: under -ids -approve, a pair for a record-carried type
// that passes the whole gate seeds its record, through the writer -state
// uses. random_id is the record-backed type here: its value is its identity
// and nothing on the object can show who owns it, so the seed stands behind
// exactly the gate a tag write does.

const idsRecordConfig = `
resource "aws_s3_bucket" "logs" {
  bucket = "acme-logs"
}

resource "random_id" "suffix" {
  byte_length = 4
}
`

func idsRecordCloud(randomIDs ...string) *idsCloud {
	c := &idsCloud{}
	c.put("aws_s3_bucket", liveBucket("acme-logs", nil))
	for _, id := range randomIDs {
		c.put("random_id", cty.ObjectVal(map[string]cty.Value{
			"id":          cty.StringVal(id),
			"byte_length": cty.NumberIntVal(4),
		}))
	}
	return c
}

func idsRecordStore(t *testing.T) staterecord.Store {
	t.Helper()
	store, err := staterecord.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %s", err)
	}
	return store
}

func idsRecordPrefix() string { return projection.RecordKeyPrefix(testEstate) }

// ratifyPairsWithStore is [ratifyPairsFor] with a record store, opened over
// raw the way the command opens one for each run.
func ratifyPairsWithStore(t *testing.T, cloud *idsCloud, cfg *configs.Config, raw staterecord.Store, lines ...string) *PairsRatification {
	t.Helper()
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+strings.Join(lines, "\n")+"\n"))
	if err != nil {
		t.Fatalf("ParsePairs: %s", err)
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{
			Estate:      testEstate,
			Config:      cfg,
			Providers:   &fakeProviders{provider: cloud.provider()},
			RecordStore: projection.NewRecordEnvelopeStore(raw, idsRecordPrefix()),
		},
		Pairs: pf,
		Plan:  idsPlanner(cfg),
	})
	if diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", diags.Err())
	}
	if len(cloud.applied) != 0 {
		t.Fatalf("the dry run wrote %v; it must never write", cloud.applied)
	}
	return rat
}

// storedRandomID is the id the record store holds for random_id.suffix, or
// "" when it holds no object there.
func storedRandomID(t *testing.T, raw staterecord.Store) string {
	t.Helper()
	return storedRandomIDAt(t, raw, "random_id.suffix")
}

func storedRandomIDAt(t *testing.T, raw staterecord.Store, address string) string {
	t.Helper()
	addr := mustAddr(t, address)
	val, _, found, err := projection.NewRecordEnvelopeStore(raw, idsRecordPrefix()).GetObjectFresh(context.Background(), addr)
	if err != nil {
		t.Fatalf("reading the record: %s", err)
	}
	if !found {
		return ""
	}
	val, _ = val.UnmarkDeep()
	return liveIDFrom("random_id", val)
}

const (
	idsRecordLogsPair   = `{"address":"aws_s3_bucket.logs","id":"acme-logs","from":"hand"}`
	idsRecordSuffixPair = `{"address":"random_id.suffix","id":"q2rTkA","from":"hand"}`
)

// A verified pair for a record-backed type: the dry run lists the record
// with its store and key, writes nothing, and plans the instance as
// recorded, so the bar holds. -approve writes exactly one record.
func TestIDsRecord_verifiedPairSeedsItsRecord(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": idsRecordConfig})
	cloud := idsRecordCloud("q2rTkA")
	raw := idsRecordStore(t)

	rat := ratifyPairsWithStore(t, cloud, cfg, raw, idsRecordLogsPair, idsRecordSuffixPair)

	r := resultFor(t, rat, "random_id.suffix")
	if r.Carrier != CarrierRecord || r.Record == nil {
		t.Fatalf("random_id.suffix = %+v, want carrier record with a record to write", r)
	}
	want := RecordSeed{
		Kind:     RecordKindObject,
		Key:      projection.RecordKey(idsRecordPrefix(), mustAddr(t, "random_id.suffix")),
		Store:    "record_store",
		Value:    "q2rTkA",
		Existing: RecordExistingNone,
	}
	if *r.Record != want {
		t.Errorf("record = %+v, want %+v", *r.Record, want)
	}
	if !strings.Contains(r.Identity, "Not compared") || !strings.Contains(r.Identity, "What was checked") {
		t.Errorf("identity %q does not say what was and was not compared", r.Identity)
	}
	if !rat.BarHolds {
		t.Fatalf("the bar does not hold with the record planned: %s (plan %+v)", rat.BarReason, rat.Plan)
	}
	if contains(rat.Plan.Creates, "random_id.suffix") {
		t.Errorf("the plan creates random_id.suffix; the dry run must plan it as recorded")
	}
	if got := storedRandomID(t, raw); got != "" {
		t.Fatalf("the dry run wrote a record (%q); it must write nothing", got)
	}

	doc := rat.Document(false, nil)
	if doc.Counts.WouldRecord != 1 || doc.Counts.RecordCarried != 1 {
		t.Errorf("counts %+v, want one record-carried entry with a record to write", doc.Counts)
	}

	rep := approvePairs(t, rat)
	if rep == nil {
		t.Fatal("Approve wrote nothing with the bar holding")
	}
	if got := outcomeFor(rep, "random_id.suffix"); got != OutcomeRecorded {
		t.Errorf("random_id.suffix: outcome %s, want RECORDED", got)
	}
	if got := outcomeFor(rep, "aws_s3_bucket.logs"); got != OutcomeStamped {
		t.Errorf("aws_s3_bucket.logs: outcome %s, want STAMPED", got)
	}
	if got := storedRandomID(t, raw); got != "q2rTkA" {
		t.Errorf("the record holds id %q, want q2rTkA", got)
	}
	doc = rat.Document(true, rep)
	if doc.Stamped == nil || doc.Stamped.Recorded != 1 || doc.Stamped.Stamped != 1 {
		t.Errorf("stamped %+v, want one stamped and one recorded", doc.Stamped)
	}

	// The same pairs again: the record is there and the same, so the dry
	// run says so and -approve writes nothing new.
	again := ratifyPairsWithStore(t, idsRecordCloud("q2rTkA"), cfg, raw, idsRecordLogsPair, idsRecordSuffixPair)
	if r := resultFor(t, again, "random_id.suffix"); r.Record == nil || r.Record.Existing != RecordExistingSame {
		t.Fatalf("second run: %+v, want the record listed as already there", r)
	}
	if got := outcomeFor(approvePairs(t, again), "random_id.suffix"); got != OutcomeAlreadyRecorded {
		t.Errorf("second run: outcome %s, want ALREADY_RECORDED", got)
	}
}

// A refused pair, a MISSING pair and a root whose plan fails the bar write
// no record.
func TestIDsRecord_noRecordWithoutTheWholeGate(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		cfg := loadIDsConfig(t, map[string]string{"main.tf": idsRecordConfig})
		cloud := idsRecordCloud("q2rTkA")
		raw := idsRecordStore(t)
		// The refused pair names an address no block declares; the two
		// beside it pass, so the bar holds and Approve runs.
		rat := ratifyPairsWithStore(t, cloud, cfg, raw, idsRecordLogsPair, idsRecordSuffixPair,
			`{"address":"random_id.other","id":"b3RoZXI","from":"hand"}`)
		wantRefused(t, rat, "random_id.other", "No resource block random_id.other")
		if r := resultFor(t, rat, "random_id.other"); r.Record != nil {
			t.Errorf("a refused pair lists a record: %+v", r.Record)
		}
		if !rat.BarHolds {
			t.Fatalf("the bar does not hold: %s", rat.BarReason)
		}
		rep := approvePairs(t, rat)
		if got := outcomeFor(rep, "random_id.other"); got != "" {
			t.Errorf("the refused pair has an outcome %s; it never reaches a write", got)
		}
		if got := storedRandomIDAt(t, raw, "random_id.other"); got != "" {
			t.Errorf("a record was written (%q) for a refused pair", got)
		}
		if got := storedRandomID(t, raw); got != "q2rTkA" {
			t.Errorf("the verified pair beside it recorded %q, want q2rTkA", got)
		}
	})

	t.Run("missing", func(t *testing.T) {
		cfg := loadIDsConfig(t, map[string]string{"main.tf": idsRecordConfig})
		cloud := idsRecordCloud()
		raw := idsRecordStore(t)
		rat := ratifyPairsWithStore(t, cloud, cfg, raw, idsRecordLogsPair, idsRecordSuffixPair)
		if r := resultFor(t, rat, "random_id.suffix"); r.Status != StatusMissing || r.Record != nil {
			t.Fatalf("random_id.suffix = %+v, want MISSING with no record", r)
		}
		if rat.BarHolds {
			t.Fatalf("the bar holds with the record-backed instance missing")
		}
		if rep := approvePairs(t, rat); rep != nil {
			t.Errorf("Approve wrote with the bar not holding: %+v", rep)
		}
		if got := storedRandomID(t, raw); got != "" {
			t.Errorf("a record was written (%q) for a MISSING pair", got)
		}
	})

	t.Run("bar fails", func(t *testing.T) {
		cfg := loadIDsConfig(t, map[string]string{"main.tf": idsRecordConfig + `
resource "aws_s3_bucket" "unpaired" {
  bucket = "acme-unpaired"
}
`})
		cloud := idsRecordCloud("q2rTkA")
		raw := idsRecordStore(t)
		rat := ratifyPairsWithStore(t, cloud, cfg, raw, idsRecordLogsPair, idsRecordSuffixPair)
		if r := resultFor(t, rat, "random_id.suffix"); r.Record == nil {
			t.Fatalf("random_id.suffix = %+v, want its record listed", r)
		}
		if rat.BarHolds || !contains(rat.Plan.Creates, "aws_s3_bucket.unpaired") {
			t.Fatalf("bar holds %v, plan %+v; want a create of aws_s3_bucket.unpaired", rat.BarHolds, rat.Plan)
		}
		if rep := approvePairs(t, rat); rep != nil || len(cloud.applied) != 0 {
			t.Errorf("Approve wrote with the bar not holding: %+v, applied %v", rep, cloud.applied)
		}
		if got := storedRandomID(t, raw); got != "" {
			t.Errorf("a record was written (%q) with the bar not holding", got)
		}
	})
}

// A stored record with a different value refuses the pair with both values,
// and the stored record is left as it was.
func TestIDsRecord_differentStoredRecordIsRefused(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": idsRecordConfig})
	raw := idsRecordStore(t)

	first := ratifyPairsWithStore(t, idsRecordCloud("q2rTkA"), cfg, raw, idsRecordLogsPair, idsRecordSuffixPair)
	if rep := approvePairs(t, first); rep == nil || outcomeFor(rep, "random_id.suffix") != OutcomeRecorded {
		t.Fatalf("setup: the first run did not record random_id.suffix (bar: %s)", first.BarReason)
	}

	cloud := idsRecordCloud("q2rTkA", "Zm9vYg")
	rat := ratifyPairsWithStore(t, cloud, cfg, raw, idsRecordLogsPair,
		`{"address":"random_id.suffix","id":"Zm9vYg","from":"hand"}`)
	wantRefused(t, rat, "random_id.suffix", `"q2rTkA"`, `"Zm9vYg"`, "never overwritten")
	if rat.BarHolds {
		t.Fatalf("the bar holds with the record-carried pair refused")
	}
	if rep := approvePairs(t, rat); rep != nil {
		t.Errorf("Approve wrote with the bar not holding: %+v", rep)
	}
	if got := storedRandomID(t, raw); got != "q2rTkA" {
		t.Errorf("the record holds %q, want the earlier q2rTkA untouched", got)
	}
}

func TestRecordStoreLabel(t *testing.T) {
	for _, tc := range []struct {
		rs   *configs.LiveRecordStore
		want string
	}{
		{nil, "record_store"},
		{&configs.LiveRecordStore{Type: "s3", Bucket: "acme-records"}, `record_store "s3" (bucket acme-records)`},
		{&configs.LiveRecordStore{Type: "local", Path: ".tofu-records"}, `record_store "local" (.tofu-records)`},
		{&configs.LiveRecordStore{Type: "kubernetes"}, `record_store "kubernetes"`},
	} {
		cfg := &configs.Config{Module: &configs.Module{}}
		if tc.rs != nil {
			cfg.Module.Live = &configs.Live{RecordStore: tc.rs}
		}
		if got := recordStoreLabel(cfg); got != tc.want {
			t.Errorf("recordStoreLabel = %q, want %q", got, tc.want)
		}
	}
}
