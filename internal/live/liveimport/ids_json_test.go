// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/terminal"
)

// GitHub issue #2446: the `live-import -ids -json` document. Other
// repositories parse it, so its shape is pinned by the two example files in
// testdata/ids-report, which they copy as their fixtures: dry-run.json (a
// refused, a missing and a record-carried entry, slots, an in-place update
// and two creates, so the bar does not hold), approve.json (the bar holds
// and the writes are reported), record-approve.json (GitHub issue #2454:
// a record-carried pair whose record -approve writes) and imports.json
// (GitHub issue #2445: an -imports-out run, with no carrier, tag or record).
//
// The shape only grows. #2454 added counts.would_record, each entry's
// record (null unless a record is written), and stamped.recorded,
// stamped.sensitivity_recorded and stamped.already_recorded; nothing was
// renamed or removed. #2445 added imports (null unless -imports-out wrote a
// file). The cold start added plan.generated (absent unless the plan
// creates a value that existed only in the lost state; generated.json, from
// generated_test.go, pins it with consumers). #2463 added each entry's
// id_proof (absent unless the pair was read from a log, show -json or a
// state file).
//
// Every key and every structural value is compared exactly. The prose
// fields are compared for presence only (empty in the fixture means empty
// here, and the reverse), so a reworded sentence does not break a reader's
// fixture.

var idsProseKeys = map[string]bool{
	"reason":         true,
	"identity":       true,
	"bar_reason":     true,
	"slot_note":      true,
	"outcome_detail": true,
	"error":          true,
	// The -state document's entry prose (statebar_test.go).
	"detail": true,
}

const idsJSONBaseConfig = `
resource "aws_s3_bucket" "logs" {
  bucket = "acme-logs"
  tags = {
    team = "web"
  }
}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}

resource "aws_vpc" "pool" {
  count      = 2
  cidr_block = "10.${count.index + 1}.0.0/16"
}
`

const idsJSONDryRunExtra = `
resource "aws_s3_bucket" "site" {
  for_each = toset(["eu"])
  bucket   = "acme-site-${each.key}"
}

resource "random_id" "suffix" {
  byte_length = 4
}
`

func idsJSONCloud() *idsCloud {
	c := &idsCloud{}
	c.put("aws_s3_bucket", liveBucket("acme-logs", map[string]string{"team": "ops"}))
	c.put("aws_vpc", liveVPC("vpc-0abc", "10.0.0.0/16", nil))
	c.put("aws_vpc", liveVPC("vpc-0p1", "10.1.0.0/16", nil))
	c.put("aws_vpc", liveVPC("vpc-0p2", "10.2.0.0/16", nil))
	c.put("aws_s3_bucket", liveBucket("acme-ghost", nil))
	c.put("random_id", cty.ObjectVal(map[string]cty.Value{
		"id":          cty.StringVal("q2rTkA"),
		"byte_length": cty.NumberIntVal(4),
	}))
	return c
}

var idsJSONPairs = []string{
	`{"address":"aws_s3_bucket.logs","id":"acme-logs","from":"log:ci.log:15"}`,
	`{"address":"aws_vpc.main","id":"vpc-0abc","from":"show-json:show.json"}`,
	`{"address":"aws_vpc.pool[0]","id":"vpc-0p1","from":"hand"}`,
	`{"address":"aws_vpc.pool[1]","id":"vpc-0p2","from":"hand"}`,
}

const idsJSONGhost = `{"address":"aws_s3_bucket.ghost","id":"acme-ghost","from":"hand"}`

func TestIDsJSON_dryRun(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": idsJSONBaseConfig + idsJSONDryRunExtra})
	lines := append(append([]string{}, idsJSONPairs...),
		`{"address":"aws_s3_bucket.site[\"eu\"]","id":"acme-site-eu","from":"index:aws/000000000000/eu-west-1/AWS::S3::Bucket/acme-site-eu"}`,
		`{"address":"random_id.suffix","id":"q2rTkA","from":"hand"}`,
		idsJSONGhost,
	)
	rat := ratifyPairsFor(t, idsJSONCloud(), cfg, lines...)
	assertIDsDocument(t, rat.Document(false, nil), "dry-run.json")

	// The same gate under -approve with the bar not holding: the document
	// says so and nothing was written.
	rep := approvePairs(t, rat)
	doc := rat.Document(true, rep)
	if !doc.Approve || doc.Wrote || doc.Stamped != nil || doc.BarHolds {
		t.Errorf("approve with the bar not holding: approve %v wrote %v stamped %+v bar %v", doc.Approve, doc.Wrote, doc.Stamped, doc.BarHolds)
	}
	for _, e := range doc.Entries {
		if e.Outcome != "" || len(e.TagsWritten) != 0 {
			t.Errorf("%s: outcome %q tags written %v with nothing written", e.Address, e.Outcome, e.TagsWritten)
		}
	}
}

func TestIDsJSON_approve(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": idsJSONBaseConfig})
	cloud := idsJSONCloud()
	rat := ratifyPairsFor(t, cloud, cfg, append(append([]string{}, idsJSONPairs...), idsJSONGhost)...)
	rep := approvePairs(t, rat)
	if rep == nil {
		t.Fatalf("nothing written; bar: %s", rat.BarReason)
	}
	assertIDsDocument(t, rat.Document(true, rep), "approve.json")
}

// GitHub issue #2454: with a record store, the record-carried pair's
// record is listed with its kind, store, key and value, the plan holds it as
// recorded, and -approve reports it RECORDED.
func TestIDsJSON_record(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": idsRecordConfig})
	rat := ratifyPairsWithStore(t, idsRecordCloud("q2rTkA"), cfg, idsRecordStore(t), idsRecordLogsPair, idsRecordSuffixPair)
	rep := approvePairs(t, rat)
	if rep == nil {
		t.Fatalf("nothing written; bar: %s", rat.BarReason)
	}
	assertIDsDocument(t, rat.Document(true, rep), "record-approve.json")
}

// The human rendering of the same document names every pair and the bar.
func TestIDsHuman(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": idsJSONBaseConfig + idsJSONDryRunExtra})
	rat := ratifyPairsFor(t, idsJSONCloud(), cfg, append(append([]string{}, idsJSONPairs...), idsJSONGhost)...)
	doc := rat.Document(false, nil)

	streams, done := terminal.StreamsForTesting(t)
	views.NewLiveImport(views.NewView(streams)).IDs(doc)
	out := done(t).Stdout()
	for _, want := range []string{"REFUSED (1)", "TAGS (4)", "aws_s3_bucket.ghost", "tofu-slot=1", "to create", "-approve would write none"} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
}

func assertIDsDocument(t *testing.T, doc views.LiveImportIDsDocument, fixture string) {
	t.Helper()
	encoded, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var got any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "ids-report", fixture))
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
		t.Errorf("the document does not match testdata/ids-report/%s:\n  %s\n\ngot:\n%s", fixture, strings.Join(problems, "\n  "), pretty)
	}
}

func compareIDsJSON(path string, got, want any, problems *[]string) {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			*problems = append(*problems, fmt.Sprintf("%s: got %T, want an object", path, got))
			return
		}
		keys := map[string]bool{}
		for k := range w {
			keys[k] = true
		}
		for k := range g {
			keys[k] = true
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			gv, gok := g[k]
			wv, wok := w[k]
			switch {
			case !gok:
				*problems = append(*problems, fmt.Sprintf("%s.%s: missing", path, k))
			case !wok:
				*problems = append(*problems, fmt.Sprintf("%s.%s: not in the fixture", path, k))
			case idsProseKeys[k]:
				gs, _ := gv.(string)
				ws, _ := wv.(string)
				if (gs == "") != (ws == "") {
					*problems = append(*problems, fmt.Sprintf("%s.%s: got %q, want %q (compared for presence)", path, k, gs, ws))
				}
			default:
				compareIDsJSON(path+"."+k, gv, wv, problems)
			}
		}
	case []any:
		g, ok := got.([]any)
		if !ok {
			*problems = append(*problems, fmt.Sprintf("%s: got %T, want an array", path, got))
			return
		}
		if len(g) != len(w) {
			*problems = append(*problems, fmt.Sprintf("%s: %d elements, want %d", path, len(g), len(w)))
			return
		}
		for i := range w {
			compareIDsJSON(fmt.Sprintf("%s[%d]", path, i), g[i], w[i], problems)
		}
	default:
		if fmt.Sprint(got) != fmt.Sprint(want) {
			*problems = append(*problems, fmt.Sprintf("%s: got %v, want %v", path, got, want))
		}
	}
}
