// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
)

// GitHub issue #2445: -imports-out writes one stock import block per pair the
// dry run checked, and none for a pair it refused or could not find.

// Every address shape renders so that a stock parser reads back the same
// instance: plain, count, for_each, module, keyed module, and keys holding
// HCL's own metacharacters.
func TestRenderImportBlocks_addressesParseBack(t *testing.T) {
	cases := []struct {
		addr, id, line string
	}{
		{`aws_s3_bucket.plain`, "acme-plain", `to = aws_s3_bucket.plain`},
		{`aws_s3_bucket.logs[0]`, "acme-logs-0", `to = aws_s3_bucket.logs[0]`},
		{`aws_s3_bucket.data["raw"]`, "acme-raw", `to = aws_s3_bucket.data["raw"]`},
		{`module.archive.aws_s3_bucket.this`, "acme-archive", `to = module.archive.aws_s3_bucket.this`},
		{`module.zone["eu west"].aws_vpc.main[1]`, "vpc-0eu", `to = module.zone["eu west"].aws_vpc.main[1]`},
		// A key with a quote, a backslash and both template introducers,
		// built directly: as an address string it would not parse.
		{"", `id "with" ${quotes}`, `to = aws_s3_bucket.odd["q\"b\\s$${x}%%{y}"]`},
	}
	var blocks []ImportBlock
	for _, c := range cases {
		if c.addr == "" {
			odd := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: "aws_s3_bucket", Name: "odd"}.
				Instance(addrs.StringKey(`q"b\s${x}%{y}`)).Absolute(addrs.RootModuleInstance)
			blocks = append(blocks, ImportBlock{Addr: odd, ID: c.id})
			continue
		}
		addr, diags := addrs.ParseAbsResourceInstanceStr(c.addr)
		if diags.HasErrors() {
			t.Fatalf("%s: %s", c.addr, diags.Err())
		}
		blocks = append(blocks, ImportBlock{Addr: addr, ID: c.id})
	}
	out := RenderImportBlocks("pairs.jsonl", blocks)
	text := string(out)
	if !strings.HasPrefix(text, "# Written by choudoufu live-import -imports-out from pairs.jsonl.\n") {
		t.Errorf("the header does not name the writer and the pairs file:\n%s", text)
	}
	for _, c := range cases {
		if !strings.Contains(text, c.line) {
			t.Errorf("the file does not contain %q:\n%s", c.line, text)
		}
	}

	path := filepath.Join(t.TempDir(), "imports.tf")
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	file, diags := configs.NewParser(nil).LoadConfigFile(path)
	if diags.HasErrors() {
		t.Fatalf("a stock parser refuses the file: %s\n%s", diags.Error(), text)
	}
	if len(file.Import) != len(cases) {
		t.Fatalf("%d import blocks parsed, want %d", len(file.Import), len(cases))
	}
	for i, imp := range file.Import {
		want := blocks[i]
		if imp.ResolvedTo == nil || !imp.ResolvedTo.Equal(want.Addr) {
			t.Errorf("block %d: to resolves to %v, want %s", i, imp.ResolvedTo, want.Addr)
		}
		id, idDiags := imp.ID.Value(nil)
		if idDiags.HasErrors() || id.Type() != cty.String || id.AsString() != want.ID {
			t.Errorf("block %d: id = %#v (%s), want %q", i, id, idDiags.Error(), want.ID)
		}
	}
}

const importsConfig = `
resource "aws_s3_bucket" "logs" {
  bucket = "acme-logs"
}

resource "aws_vpc" "pool" {
  count      = 2
  cidr_block = "10.${count.index + 1}.0.0/16"
}

resource "aws_s3_bucket" "site" {
  for_each = toset(["eu", "us"])
  bucket   = "acme-site-${each.key}"
}

resource "random_id" "suffix" {
  byte_length = 4
}

module "archive" {
  source = "./archive"
}
`

const importsArchive = `
resource "aws_s3_bucket" "this" {
  bucket = "acme-archive"
}
`

func importsCloud() *idsCloud {
	c := &idsCloud{}
	c.put("aws_s3_bucket", liveBucket("acme-logs", nil))
	c.put("aws_s3_bucket", liveBucket("acme-site-eu", nil))
	c.put("aws_s3_bucket", liveBucket("acme-archive", nil))
	c.put("aws_s3_bucket", liveBucket("acme-ghost", nil))
	c.put("aws_vpc", liveVPC("vpc-0p1", "10.1.0.0/16", nil))
	c.put("aws_vpc", liveVPC("vpc-0p2", "10.2.0.0/16", nil))
	c.put("random_id", cty.ObjectVal(map[string]cty.Value{
		"id":          cty.StringVal("q2rTkA"),
		"byte_length": cty.NumberIntVal(4),
	}))
	return c
}

var importsPairs = []string{
	`{"address":"module.archive.aws_s3_bucket.this","id":"acme-archive","from":"hand"}`,
	`{"address":"aws_vpc.pool[1]","id":"vpc-0p2","from":"hand"}`,
	`{"address":"aws_s3_bucket.site[\"eu\"]","id":"acme-site-eu","from":"hand"}`,
	`{"address":"aws_vpc.pool[0]","id":"vpc-0p1","from":"hand"}`,
	`{"address":"random_id.suffix","id":"q2rTkA","from":"hand"}`,
	`{"address":"aws_s3_bucket.logs","id":"acme-logs","from":"log:ci.log:15"}`,
	// Not declared: refused, so no block.
	`{"address":"aws_s3_bucket.ghost","id":"acme-ghost","from":"hand"}`,
	// Declared, but the cloud has no such object: MISSING, so no block.
	`{"address":"aws_s3_bucket.site[\"us\"]","id":"acme-site-us","from":"hand"}`,
}

func ratifyImports(t *testing.T, cloud *idsCloud) *PairsRatification {
	t.Helper()
	cfg := loadIDsConfig(t, map[string]string{"main.tf": importsConfig, "archive/main.tf": importsArchive})
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+strings.Join(importsPairs, "\n")+"\n"))
	if err != nil {
		t.Fatalf("ParsePairs: %s", err)
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
		Pairs:   pf,
		Plan:    idsPlanner(cfg),
		Imports: true,
	})
	if diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", diags.Err())
	}
	return rat
}

// A block for each checked pair, in address order, the record-carried
// random_id included; none for the undeclared or the missing pair; no tag
// or record listed, nothing written, and Approve writes nothing.
func TestImportBlocks_checkedPairsOnly(t *testing.T) {
	cloud := importsCloud()
	rat := ratifyImports(t, cloud)

	blocks, left := rat.ImportBlocks()
	var got []string
	for _, b := range blocks {
		got = append(got, b.Addr.String()+" = "+b.ID)
	}
	want := []string{
		`aws_s3_bucket.logs = acme-logs`,
		`aws_s3_bucket.site["eu"] = acme-site-eu`,
		`aws_vpc.pool[0] = vpc-0p1`,
		`aws_vpc.pool[1] = vpc-0p2`,
		`random_id.suffix = q2rTkA`,
		`module.archive.aws_s3_bucket.this = acme-archive`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("blocks:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	leftOut := map[string]Status{}
	for _, l := range left {
		leftOut[l.Addr] = l.Status
		if l.Reason == "" {
			t.Errorf("%s is left out with no reason", l.Addr)
		}
	}
	if leftOut["aws_s3_bucket.ghost"] != StatusRefused || leftOut[`aws_s3_bucket.site["us"]`] != StatusMissing || len(leftOut) != 2 {
		t.Errorf("left out = %v, want the undeclared pair REFUSED and the gone one MISSING", leftOut)
	}

	for _, r := range rat.Results {
		if len(r.Tags) != 0 || r.Record != nil {
			t.Errorf("%s: an -imports-out run lists tags %v / record %+v", r.Pair.Addr, r.Tags, r.Record)
		}
	}

	// The plan holds every import, so only the missing for_each member is
	// a create: the record-carried random_id is not one.
	if !rat.Plan.Ran || strings.Join(rat.Plan.Creates, ",") != `aws_s3_bucket.site["us"]` {
		t.Errorf("plan creates = %v (ran %v, %s), want only the missing member", rat.Plan.Creates, rat.Plan.Ran, rat.Plan.Error)
	}
	if rat.BarHolds || !strings.Contains(rat.BarReason, "import block") {
		t.Errorf("bar holds %v, reason %q", rat.BarHolds, rat.BarReason)
	}

	if rep, diags := rat.Approve(context.Background()); rep != nil || diags.HasErrors() {
		t.Errorf("Approve on an -imports-out run returned %+v, %v", rep, diags)
	}
	if len(cloud.applied) != 0 {
		t.Errorf("an -imports-out run wrote %v", cloud.applied)
	}

	sum := rat.ImportsSummary("imports.tf")
	if sum.File != "imports.tf" || sum.Blocks != 6 || sum.LeftOut != 2 {
		t.Errorf("summary = %+v", sum)
	}
}

// With every pair present the bar holds even for the record-carried type,
// which a marker run without a record store plans as a create.
func TestImportBlocks_barHoldsWithRecordCarriedImport(t *testing.T) {
	cloud := importsCloud()
	cloud.put("aws_s3_bucket", liveBucket("acme-site-us", nil))
	rat := ratifyImports(t, cloud)
	if !rat.BarHolds {
		t.Fatalf("bar does not hold: %s", rat.BarReason)
	}
	if blocks, _ := rat.ImportBlocks(); len(blocks) != 7 {
		t.Errorf("%d blocks, want 7", len(blocks))
	}
}

// The -json document of an -imports-out run: the imports field, and the
// entries with no tags or records listed.
func TestIDsJSON_imports(t *testing.T) {
	rat := ratifyImports(t, importsCloud())
	doc := rat.Document(false, nil)
	doc.Imports = rat.ImportsSummary("imports.tf")
	assertIDsDocument(t, doc, "imports.json")
}

// A bucket named from a generated suffix: the configuration cannot give its
// name, so nothing is compared. -imports-out still writes its block, since
// the person's plan with the block in place is the check and no tag is
// written. A marker run still refuses it.
func TestImportBlocks_aPairTheConfigurationCannotNameKeepsItsBlock(t *testing.T) {
	config := `
resource "random_id" "suffix" {
  byte_length = 4
}

resource "aws_s3_bucket" "uploads" {
  bucket = "acme-uploads-${random_id.suffix.hex}"
}
`
	run := func(imports bool) *PairsRatification {
		cloud := &idsCloud{}
		cloud.put("aws_s3_bucket", liveBucket("acme-uploads-3a7a8ef5", nil))
		cloud.put("random_id", cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("OnqO9Q"), "byte_length": cty.NumberIntVal(4)}))
		cfg := loadIDsConfig(t, map[string]string{"main.tf": config})
		pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+`{"address":"aws_s3_bucket.uploads","id":"acme-uploads-3a7a8ef5","from":"hand"}`+"\n"))
		if err != nil {
			t.Fatal(err)
		}
		rat, diags := RatifyPairs(context.Background(), PairsRequest{
			Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
			Pairs:   pf,
			Plan:    idsPlanner(cfg),
			Imports: imports,
		})
		if diags.HasErrors() {
			t.Fatalf("RatifyPairs: %s", diags.Err())
		}
		return rat
	}

	rat := run(true)
	blocks, left := rat.ImportBlocks()
	// The suffix is read back out of the bucket's name (generated_value.go).
	if len(blocks) != 2 || blocks[0].ID != "acme-uploads-3a7a8ef5" || blocks[1].Addr.String() != "random_id.suffix" || blocks[1].ID != "OnqO9Q" || len(left) != 0 {
		t.Fatalf("blocks = %+v, left out = %+v; want the bucket's block and the suffix's", blocks, left)
	}
	if id := rat.Results[0].Identity; !strings.HasPrefix(id, "Not compared: ") || !strings.Contains(id, "plan with this import block is the check") {
		t.Errorf("identity note = %q", id)
	}

	marker := run(false)
	if r := marker.Results[0]; r.Status != StatusRefused || !strings.Contains(r.Reason, "cannot be evaluated") {
		t.Errorf("a marker run gives %s %q, want the refusal kept", r.Status, r.Reason)
	}
}
