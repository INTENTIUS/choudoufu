// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"bytes"
	"strings"
	"testing"
)

// GitHub issue #2446: the pairs v1 parser.

func TestParsePairs_valid(t *testing.T) {
	src := `{"pairs":"v1"}
{"address":"module.net.aws_vpc.main","id":"vpc-0abc","from":"log:ci.log:42"}

{"address":"aws_s3_bucket.logs[\"eu\"]","id":"acme-logs-eu","from":"hand"}
{"address":"aws_instance.web[0]","id":"i-0abc","from":"show-json:show.json"}
{"address":"aws_s3_bucket.data","id":"acme-data","from":"index:aws/000000000000/us-east-1/AWS::S3::Bucket/acme-data"}
{"address":"aws_iam_role.app","id":"app"}
{"address":"aws_s3_bucket.app","id":"app"}
`
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(src))
	if err != nil {
		t.Fatalf("ParsePairs: %s", err)
	}
	if len(pf.Pairs) != 6 {
		t.Fatalf("pairs = %+v, want 6", pf.Pairs)
	}
	first := pf.Pairs[0]
	if first.Addr.String() != "module.net.aws_vpc.main" || first.ID != "vpc-0abc" || first.FromKind() != PairFromLog || first.Line != 2 {
		t.Errorf("first pair = %+v", first)
	}
	if got := pf.Pairs[1].Addr.String(); got != `aws_s3_bucket.logs["eu"]` {
		t.Errorf("keyed address = %s", got)
	}
	if pf.Pairs[1].FromKind() != PairFromHand || pf.Pairs[2].FromKind() != PairFromShowJSON || pf.Pairs[3].FromKind() != PairFromIndex || pf.Pairs[4].FromKind() != "" {
		t.Errorf("from kinds = %q %q %q %q", pf.Pairs[1].FromKind(), pf.Pairs[2].FromKind(), pf.Pairs[3].FromKind(), pf.Pairs[4].FromKind())
	}
	if pf.Path != "pairs.jsonl" {
		t.Errorf("path = %q", pf.Path)
	}
}

func TestParsePairs_refusesTheWholeFile(t *testing.T) {
	for name, tc := range map[string]struct {
		src, want string
	}{
		"missing header": {
			`{"address":"aws_s3_bucket.a","id":"a"}` + "\n",
			`first line of a pairs file is {"pairs":"v1"}`,
		},
		"empty file": {"\n\n", "the file is empty"},
		"other version": {
			`{"pairs":"v2"}` + "\n",
			`pairs format "v2"`,
		},
		"duplicate address": {
			`{"pairs":"v1"}
{"address":"aws_s3_bucket.a","id":"a"}
{"address":"aws_s3_bucket.a","id":"b"}
`,
			"aws_s3_bucket.a is paired twice, here and on line 2",
		},
		"duplicate id": {
			`{"pairs":"v1"}
{"address":"aws_s3_bucket.a","id":"same"}
{"address":"aws_s3_bucket.b","id":"same"}
`,
			`aws_s3_bucket id "same" is paired twice, here and on line 2`,
		},
		"bad line": {
			`{"pairs":"v1"}
{"address":"aws_s3_bucket.a","id":"a"
`,
			"pairs.jsonl:2: not a pair",
		},
		"unknown field": {
			`{"pairs":"v1"}
{"address":"aws_s3_bucket.a","id":"a","node":"x"}
`,
			"not a pair",
		},
		"no id": {
			`{"pairs":"v1"}
{"address":"aws_s3_bucket.a"}
`,
			"names no id",
		},
		"no address": {
			`{"pairs":"v1"}
{"id":"a"}
`,
			"names no address",
		},
		"not an address": {
			`{"pairs":"v1"}
{"address":"not an address","id":"a"}
`,
			"is not a resource instance address",
		},
		"bad from": {
			`{"pairs":"v1"}
{"address":"aws_s3_bucket.a","id":"a","from":"memory"}
`,
			`from "memory" is not one of`,
		},
		"log from without a line": {
			`{"pairs":"v1"}
{"address":"aws_s3_bucket.a","id":"a","from":"log:ci.log"}
`,
			"names no line",
		},
	} {
		t.Run(name, func(t *testing.T) {
			pf, err := ParsePairs("pairs.jsonl", strings.NewReader(tc.src))
			if err == nil {
				t.Fatalf("parsed %+v, want an error", pf)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to contain %q", err, tc.want)
			}
		})
	}
}

// What WritePairs writes, ParsePairs reads back unchanged.
func TestWritePairs_roundTrip(t *testing.T) {
	in := []Pair{
		{Address: `aws_s3_bucket.logs["a&b"]`, ID: "acme-logs", From: "log:ci.log:3"},
		{Address: "module.net.aws_vpc.main", ID: "vpc-0abc"},
	}
	var buf bytes.Buffer
	if err := WritePairs(&buf, in); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(buf.String(), `{"pairs":"v1"}`+"\n") || !strings.Contains(buf.String(), `[\"a&b\"]`) {
		t.Errorf("written:\n%s", buf.String())
	}
	pf, err := ParsePairs("x", &buf)
	if err != nil {
		t.Fatalf("reading back: %s", err)
	}
	if len(pf.Pairs) != 2 || pf.Pairs[0].ID != "acme-logs" || pf.Pairs[0].From != "log:ci.log:3" || pf.Pairs[1].From != "" {
		t.Errorf("read back %+v", pf.Pairs)
	}
}
