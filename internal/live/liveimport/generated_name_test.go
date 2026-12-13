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
	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// Walk 3: a bucket named "<known text>-${random_id.x.hex}" pairs with the
// one listed bucket that fits, and the random_id pairs with the import id
// read out of the bucket's name.

const generatedNameConfig = `
locals {
  name = "acme-prod"
}

resource "random_id" "suffix" {
  byte_length = 4
}

resource "aws_s3_bucket" "uploads" {
  bucket = "${local.name}-uploads-${random_id.suffix.hex}"
}
`

func generatedNameVersion(t *testing.T, buckets ...string) *adoption.IndexVersion {
	t.Helper()
	east := "us-east-1"
	var nodes []adoption.Node
	for _, b := range buckets {
		nodes = append(nodes, pairNode(east, "AWS::S3::Bucket", b, map[string]any{"BucketName": b}, nil))
	}
	scope := map[string]any{"kind": "cloud", "substrate": "aws", "scopeId": pairAccount, "locations": []any{east}, "types": "*"}
	raw, _, _, err := adoption.EncodeIndexVersion(scope, adoption.Source{Kind: "cloud", Name: "behold-lister"}, "2026-12-12T10:00:00Z",
		[]adoption.CoverageEntry{{ListedType: "AWS::S3::Bucket", Location: east, Verdict: "listed"}}, nodes)
	if err != nil {
		t.Fatal(err)
	}
	v, err := adoption.ParseIndexVersion(raw)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func runGeneratedName(t *testing.T, existing string, buckets ...string) (*PairingResult, string) {
	t.Helper()
	cloud := &idsCloud{}
	for _, b := range buckets {
		cloud.put("aws_s3_bucket", liveBucket(b, nil))
	}
	cloud.put("random_id", cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("OnqO9Q"), "byte_length": cty.NumberIntVal(4)}))
	cfg := loadIDsConfig(t, map[string]string{"main.tf": generatedNameConfig})
	var ex []byte
	if existing != "" {
		ex = []byte(`{"pairs":"v1"}` + "\n" + existing + "\n")
	}
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: generatedNameVersion(t, buckets...), IndexScope: "s", IndexName: "v.json",
		RootAccount: pairAccount, Providers: pairingProviders, Schemas: idsSchemas(),
		Live: &fakeProviders{provider: cloud.provider()}, PairsPath: "pairs.jsonl", Existing: ex,
	})
	if diags.HasErrors() || res == nil {
		t.Fatalf("PairDeclared: %v", diags.Err())
	}
	return res, string(res.File)
}

func TestGeneratedName_oneFitPairsAndTheValueIsDerived(t *testing.T) {
	res, file := runGeneratedName(t, "", "acme-prod-uploads-3a7a8ef5", "acme-prod-uploads-old", "acme-dev-uploads-0011aabb", "other")
	got := pairedOf(res.Report)
	b, ok := got["aws_s3_bucket.uploads"]
	if !ok || b.ID != "acme-prod-uploads-3a7a8ef5" || b.On != "import id fits acme-prod-uploads-<random_id.suffix.hex>" {
		t.Fatalf("bucket = %+v (ok %v)\n%s", b, ok, file)
	}
	r, ok := got["random_id.suffix"]
	if !ok || r.ID != "OnqO9Q" || !strings.Contains(r.On, `aws_s3_bucket.uploads's id "acme-prod-uploads-3a7a8ef5"`) {
		t.Fatalf("random_id = %+v (ok %v)\n%s", r, ok, file)
	}
	if !strings.Contains(file, `{"address":"random_id.suffix","id":"OnqO9Q","from":"config"}`) {
		t.Errorf("the pairs file has no derived line:\n%s", file)
	}
}

// Two fits never pair: both are candidates, and nothing is derived.
func TestGeneratedName_twoFitsAreCandidates(t *testing.T) {
	res, _ := runGeneratedName(t, "", "acme-prod-uploads-3a7a8ef5", "acme-prod-uploads-0011aabb", "other")
	e, ok := instanceIn(res.Report.Ambiguous, "aws_s3_bucket.uploads")
	if !ok || len(e.Candidates) != 2 {
		t.Fatalf("ambiguous = %+v", res.Report.Ambiguous)
	}
	if _, paired := pairedOf(res.Report)["random_id.suffix"]; paired {
		t.Error("a value was derived from an ambiguous name")
	}
}

// No fit leaves the content match as it was: every listed bucket is a
// candidate.
func TestGeneratedName_noFitFallsBack(t *testing.T) {
	res, _ := runGeneratedName(t, "", "acme-prod-uploads-old", "other")
	e, ok := instanceIn(res.Report.Unmatched, "aws_s3_bucket.uploads")
	if !ok || len(e.Candidates) != 2 {
		t.Fatalf("unmatched = %+v", res.Report.Unmatched)
	}
}

// A hand line for the bucket gives the value too.
func TestGeneratedName_aKeptLineGivesTheValue(t *testing.T) {
	res, _ := runGeneratedName(t, `{"address":"aws_s3_bucket.uploads","id":"acme-prod-uploads-3a7a8ef5","from":"hand"}`,
		"acme-prod-uploads-3a7a8ef5", "acme-prod-uploads-0011aabb")
	if r, ok := pairedOf(res.Report)["random_id.suffix"]; !ok || r.ID != "OnqO9Q" {
		t.Fatalf("random_id = %+v (ok %v)", r, ok)
	}
}

// The forms: what each generated attribute looks like in a name, and the
// import id read out of it.
func TestGeneratedName_forms(t *testing.T) {
	cases := []struct {
		gen, ref, name, wantText, wantImport string
		fits                                 bool
	}{
		{`resource "random_id" "x" { byte_length = 4 }`, "random_id.x.hex", "n-3a7a8ef5", "n-<random_id.x.hex>", "OnqO9Q", true},
		{`resource "random_id" "x" { byte_length = 4 }`, "random_id.x.hex", "n-3a7a8ef", "", "", false},
		{`resource "random_id" "x" {
  byte_length = 4
  prefix      = "p-"
}`, "random_id.x.hex", "n-p-3a7a8ef5", "n-<random_id.x.hex>", "p-,OnqO9Q", true},
		{`resource "random_id" "x" { byte_length = 4 }`, "random_id.x.b64_url", "n-OnqO9Q", "n-<random_id.x.b64_url>", "OnqO9Q", true},
		{`resource "random_id" "x" { byte_length = 4 }`, "random_id.x.dec", "n-981110517", "n-<random_id.x.dec>", "OnqO9Q", true},
		{`resource "random_string" "x" { length = 6 }`, "random_string.x.result", "n-ab12cd", "n-<random_string.x.result>", "ab12cd", true},
		{`resource "random_string" "x" { length = 6 }`, "random_string.x.result", "n-ab12c", "", "", false},
		{`resource "random_pet" "x" {}`, "random_pet.x.id", "n-happy-otter", "n-<random_pet.x.id>", "", true},
		{`resource "random_integer" "x" {
  min = 1
  max = 99
}`, "random_integer.x.result", "n-42", "n-<random_integer.x.result>", "42,1,99", true},
	}
	for _, c := range cases {
		cfg := loadIDsConfig(t, map[string]string{"main.tf": c.gen + "\n" + `resource "aws_s3_bucket" "b" {
  bucket = "n-${` + c.ref + `}"
}
`})
		addr := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: "aws_s3_bucket", Name: "b"}.Instance(addrs.NoKey).Absolute(addrs.RootModuleInstance)
		inst, why := staticeval.ForInstance(context.Background(), cfg, addr)
		if why != "" {
			t.Fatal(why)
		}
		p, ok := generatedNamePattern(context.Background(), inst, addr, nil)
		if !ok {
			t.Fatalf("%s: no pattern", c.ref)
		}
		_, fits := p.fit(c.name)
		if fits != c.fits {
			t.Errorf("%s: %q fits %v, want %v (%s)", c.ref, c.name, fits, c.fits, p.re)
			continue
		}
		if !fits {
			continue
		}
		if p.text != c.wantText {
			t.Errorf("%s: text %q, want %q", c.ref, p.text, c.wantText)
		}
		imp, _ := p.importID(c.name)
		if imp != c.wantImport {
			t.Errorf("%s: import id %q, want %q", c.ref, imp, c.wantImport)
		}
	}
}

// -ids refuses a pair whose id does not fit the name around the generated
// value.
func TestGeneratedName_idsRefusesAMisfit(t *testing.T) {
	cloud := &idsCloud{}
	cloud.put("aws_s3_bucket", liveBucket("someone-else", nil))
	cfg := loadIDsConfig(t, map[string]string{"main.tf": generatedNameConfig})
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+`{"address":"aws_s3_bucket.uploads","id":"someone-else","from":"hand"}`+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
		Pairs:   pf, Plan: idsPlanner(cfg), Imports: true,
	})
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	if r := rat.Results[0]; r.Status != StatusRefused || !strings.Contains(r.Reason, "acme-prod-uploads-<random_id.suffix.hex>") {
		t.Errorf("got %s %q", r.Status, r.Reason)
	}
}
