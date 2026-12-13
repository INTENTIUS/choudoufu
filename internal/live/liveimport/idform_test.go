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

// Two spellings of one id: an event rule on the default bus imports as
// "default/nightly" and as "nightly", and the provider keeps the form it
// was given.

const idFormConfig = `
resource "aws_cloudwatch_event_rule" "nightly" {
  name = "nightly"
}
`

func liveRule(id, name, arn string) cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"id":             cty.StringVal(id),
		"arn":            cty.StringVal(arn),
		"name":           cty.StringVal(name),
		"event_bus_name": cty.StringVal("default"),
	})
}

const nightlyARN = "arn:aws:events:us-east-2:123456789012:rule/nightly"

func idFormCloud() *idsCloud {
	c := &idsCloud{}
	c.put("aws_cloudwatch_event_rule", liveRule("default/nightly", "nightly", nightlyARN))
	c.put("aws_cloudwatch_event_rule", liveRule("nightly", "nightly", nightlyARN))
	c.put("aws_cloudwatch_event_rule", liveRule("weekly", "weekly", "arn:aws:events:us-east-2:123456789012:rule/weekly"))
	return c
}

func ratifyIDForm(t *testing.T, cloud *idsCloud, id string, imports bool) *PairsRatification {
	t.Helper()
	cfg := loadIDsConfig(t, map[string]string{"main.tf": idFormConfig})
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+`{"address":"aws_cloudwatch_event_rule.nightly","id":"`+id+`","from":"hand"}`+"\n"))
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

// A pair in the other spelling passes: both forms read the same object.
func TestIDForm_otherSpellingOfTheSameObjectPasses(t *testing.T) {
	for _, imports := range []bool{false, true} {
		rat := ratifyIDForm(t, idFormCloud(), "nightly", imports)
		r := rat.Results[0]
		if r.Status == StatusRefused || r.Status == StatusMissing {
			t.Fatalf("imports=%v: %s %q", imports, r.Status, r.Reason)
		}
		if !strings.Contains(r.Identity, `"default/nightly" reads the same object as id "nightly"`) {
			t.Errorf("imports=%v: identity note = %q", imports, r.Identity)
		}
	}
}

// A pair naming another object is still refused.
func TestIDForm_anotherObjectIsRefused(t *testing.T) {
	rat := ratifyIDForm(t, idFormCloud(), "weekly", true)
	if r := rat.Results[0]; r.Status != StatusRefused || !strings.Contains(r.Reason, "does not name the object") {
		t.Errorf("got %s %q, want the refusal", r.Status, r.Reason)
	}
}

// -imports-out writes the form a create keeps: the shorter one that is the
// object's own name and reads the same object.
func TestIDForm_importsOutWritesTheShorterForm(t *testing.T) {
	cloud := idFormCloud()
	rat := ratifyIDForm(t, cloud, "default/nightly", true)
	blocks, left := rat.ImportBlocks()
	if len(left) != 0 || len(blocks) != 1 || blocks[0].ID != "nightly" {
		t.Fatalf("blocks %+v, left %+v; want nightly", blocks, left)
	}
	if !strings.Contains(rat.Results[0].Identity, `The import block uses id "nightly"`) {
		t.Errorf("identity note = %q", rat.Results[0].Identity)
	}

	// A marker run keeps the pair's id: nothing else is read.
	marker := ratifyIDForm(t, cloud, "default/nightly", false)
	if marker.Results[0].ImportID != "" {
		t.Errorf("a marker run chose %q", marker.Results[0].ImportID)
	}
}

// A shorter form that reads another object, or that the provider rewrites,
// is never written.
func TestIDForm_shorterFormMustReadTheSameObject(t *testing.T) {
	cloud := &idsCloud{}
	cloud.put("aws_cloudwatch_event_rule", liveRule("default/nightly", "nightly", nightlyARN))
	cloud.put("aws_cloudwatch_event_rule", liveRule("nightly", "nightly", "arn:aws:events:us-east-2:123456789012:rule/other/nightly"))
	rat := ratifyIDForm(t, cloud, "default/nightly", true)
	if blocks, _ := rat.ImportBlocks(); len(blocks) != 1 || blocks[0].ID != "default/nightly" {
		t.Errorf("blocks %+v, want the pair's own id", blocks)
	}
}

// An id that is the object's own attribute value is kept without a read.
func TestIDForm_ownValueIsKeptWithoutARead(t *testing.T) {
	cloud := idFormCloud()
	rat := ratifyIDForm(t, cloud, "nightly", true)
	n := 0
	for _, imp := range cloud.imports {
		if imp == "aws_cloudwatch_event_rule/nightly" {
			n++
		}
	}
	if blocks, _ := rat.ImportBlocks(); len(blocks) != 1 || blocks[0].ID != "nightly" || n != 1 {
		t.Errorf("blocks %+v, %d imports of nightly (%v)", blocks, n, cloud.imports)
	}
}
