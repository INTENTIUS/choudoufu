// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// GitHub issue #2446: the pairs reader over a CI log and show -json output.

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "pairs-read", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

type wantPair struct{ address, id, from string }

func assertPairs(t *testing.T, got []Pair, want []wantPair) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d pairs, want %d:\n%+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.Address != w.address || g.ID != w.id || g.From != w.from {
			t.Errorf("pair %d = {%s %s %s}, want {%s %s %s}", i, g.Address, g.ID, g.From, w.address, w.id, w.from)
		}
		if g.Addr.String() != g.Address {
			t.Errorf("pair %d: Addr %s does not match Address %s", i, g.Addr, g.Address)
		}
	}
}

// Refresh, create and modify lines give pairs, keyed addresses, module
// paths and colour codes included. A data source gives none. A later line
// naming the same id is the pair's source, and a destroyed object is
// dropped. A replace names the old object and the new one: the address is
// ambiguous and gives no pair, whatever the order of the lines.
func TestReadPairsFromLog(t *testing.T) {
	r, err := ReadPairsFile("ci.log", readFixture(t, "ci.log"))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Ambiguous) != 1 || r.Ambiguous[0].Address != "aws_instance.web[0]" || strings.Join(r.Ambiguous[0].IDs, ",") != "i-0old,i-0new" {
		t.Errorf("ambiguous = %+v, want aws_instance.web[0] with i-0old and i-0new", r.Ambiguous)
	}
	got := r.Pairs
	assertPairs(t, got, []wantPair{
		{"aws_s3_bucket.logs", "acme-logs", "log:ci.log:15"},
		{"module.net.aws_vpc.main", "vpc-0abc", "log:ci.log:5"},
		{`module.net.aws_subnet.private["eu-west-1a"]`, "subnet-0aaa", "log:ci.log:6"},
		{`module.team["a b"].aws_iam_role.this`, "team-a-b", "log:ci.log:8"},
		{"aws_iam_role_policy_attachment.app", "app-20261130091406", "log:ci.log:9"},
		{"aws_kms_key.main", "1234abcd-12ab-34cd-56ef-1234567890ab", "log:ci.log:19"},
	})
}

// A state's show -json gives every managed resource with a string id, in
// every module; a data source and a null id give none.
func TestReadPairsFromShowJSON(t *testing.T) {
	got, err := ReadPairsFrom("show.json", readFixture(t, "show.json"))
	if err != nil {
		t.Fatal(err)
	}
	assertPairs(t, got, []wantPair{
		{"aws_s3_bucket.logs", "acme-logs", "show-json:show.json"},
		{`aws_s3_bucket.site["eu"]`, "acme-site-eu", "show-json:show.json"},
		{"module.net.aws_vpc.main", "vpc-0abc", "show-json:show.json"},
		{"module.net.module.flow[0].aws_flow_log.this", "fl-0abc", "show-json:show.json"},
	})

	// A plan's show -json is read from its prior state.
	got, err = ReadPairsFrom("plan.json", readFixture(t, "plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	assertPairs(t, got, []wantPair{
		{"aws_sns_topic.alerts", "arn:aws:sns:eu-west-1:000000000000:alerts", "show-json:plan.json"},
	})

	if _, err := ReadPairsFromShowJSON("x.json", []byte(`{"format_version":"1.0"}`)); err == nil || !strings.Contains(err.Error(), "no values.root_module") {
		t.Errorf("a document with no values: err = %v", err)
	}
}

// The reader's output is a pairs file the parser reads back, and two
// sources naming the same pair print it once.
func TestReadPairs_outputParses(t *testing.T) {
	fromLog, err := ReadPairsFrom("ci.log", readFixture(t, "ci.log"))
	if err != nil {
		t.Fatal(err)
	}
	fromShow, err := ReadPairsFrom("show.json", readFixture(t, "show.json"))
	if err != nil {
		t.Fatal(err)
	}
	merged := MergeReadPairs(fromLog, fromShow)
	// aws_s3_bucket.logs and module.net.aws_vpc.main are in both with the
	// same id: kept once, from the first source.
	if len(merged) != len(fromLog)+len(fromShow)-2 {
		t.Fatalf("merged %d pairs from %d and %d: %+v", len(merged), len(fromLog), len(fromShow), merged)
	}
	var buf bytes.Buffer
	if err := WritePairs(&buf, merged); err != nil {
		t.Fatal(err)
	}
	pf, err := ParsePairs("printed", &buf)
	if err != nil {
		t.Fatalf("the printed pairs do not parse: %s\n%s", err, buf.String())
	}
	if len(pf.Pairs) != len(merged) {
		t.Errorf("parsed %d pairs back, printed %d", len(pf.Pairs), len(merged))
	}
}
