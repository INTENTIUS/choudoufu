// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
)

func TestVariableConsumers(t *testing.T) {
	dir := t.TempDir()
	src := `
variable "whole" {
  validation {
    condition     = length(var.whole) > 0
    error_message = "set it"
  }
}
variable "twice" {}
variable "local" {}
variable "nested" {}
variable "output" {}
variable "part" {}

locals { l = var.local }
output "o" { value = var.output }

resource "aws_ssm_parameter" "a" {
  value = var.whole
  name  = var.twice
}
resource "aws_ssm_parameter" "b" {
  value = var.twice
  name  = "x-${var.part}"
  dynamic "x" {
    for_each = []
    content { v = var.nested }
  }
}
resource "aws_ssm_parameter" "c" {
  value = var.nested
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	unset := map[string]bool{"whole": true, "twice": true, "local": true, "nested": true, "output": true, "part": true}
	got, err := VariableConsumers(&configs.Module{SourceDir: dir}, unset)
	if err != nil {
		t.Fatal(err)
	}
	// nested is read back from aws_ssm_parameter.c.value; its use in a
	// dynamic block's content is another reader, with no bearing on it.
	if len(got) != 3 || len(got["whole"]) != 1 || len(got["twice"]) != 2 || len(got["nested"]) != 1 {
		t.Fatalf("consumers = %+v; want whole (one), twice (two) and nested (one) only", got)
	}
	if c := got["nested"][0]; c.Resource.String() != "aws_ssm_parameter.c" || c.Attribute != "value" {
		t.Errorf("nested = %+v", c)
	}
	if c := got["whole"][0]; c.Resource.String() != "aws_ssm_parameter.a" || c.Attribute != "value" {
		t.Errorf("whole = %+v", c)
	}

	// A .tf.json file is not read for references, so nothing qualifies.
	if err := os.WriteFile(filepath.Join(dir, "extra.tf.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := VariableConsumers(&configs.Module{SourceDir: dir}, unset); len(got) != 0 {
		t.Errorf("with a .tf.json file, consumers = %+v", got)
	}
}

func TestLiveValueReturned(t *testing.T) {
	for name, tc := range map[string]struct {
		v    LiveValue
		want bool
		text string
	}{
		"string":     {LiveValue{Read: true, Value: cty.StringVal("x")}, true, "x"},
		"empty":      {LiveValue{Read: true, Value: cty.StringVal("")}, false, ""},
		"null":       {LiveValue{Read: true, Value: cty.NullVal(cty.String)}, false, ""},
		"sensitive":  {LiveValue{Read: true, Value: cty.StringVal("x").Mark("sensitive")}, true, "x"},
		"not read":   {LiveValue{Value: cty.StringVal("x")}, false, ""},
		"number":     {LiveValue{Read: true, Value: cty.NumberIntVal(3)}, true, "3"},
		"empty list": {LiveValue{Read: true, Value: cty.ListValEmpty(cty.String)}, false, ""},
		"list":       {LiveValue{Read: true, Value: cty.ListVal([]cty.Value{cty.StringVal("a")})}, true, `["a"]`},
	} {
		if got := tc.v.Returned(); got != tc.want {
			t.Errorf("%s: Returned() = %v", name, got)
		}
		if got := tc.v.Text(); got != tc.text {
			t.Errorf("%s: Text() = %q", name, got)
		}
	}
}

// A variable that is exactly a map entry or a list element of an argument
// built in place is read back from that entry of the paired object, as
// soundly as from a whole argument.
func TestVariableConsumers_mapEntryAndListElement(t *testing.T) {
	dir := t.TempDir()
	src := `
variable "token" {}
variable "first" {}
variable "mixed" {}

resource "kubernetes_secret" "s" {
  data = {
    token = var.token
    other = "fixed"
    both  = "x-${var.mixed}"
  }
}
resource "x_thing" "t" {
  names = [var.first, "b"]
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := VariableConsumers(&configs.Module{SourceDir: dir}, map[string]bool{"token": true, "first": true, "mixed": true})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got["token"]) != 1 || len(got["first"]) != 1 {
		t.Fatalf("consumers = %+v; want token and first only", got)
	}
	tok, first := got["token"][0], got["first"][0]
	if tok.Where() != `data["token"]` || first.Where() != "names[0]" {
		t.Errorf("token at %s, first at %s", tok.Where(), first.Where())
	}

	sAddr := mustInstance(t, "kubernetes_secret.s")
	tAddr := mustInstance(t, "x_thing.t")
	p := &PairsRatification{
		Results: []PairResult{{Pair: Pair{Addr: sAddr}}, {Pair: Pair{Addr: tAddr}}},
		reads: map[string]cty.Value{
			sAddr.String(): cty.ObjectVal(map[string]cty.Value{"data": cty.MapVal(map[string]cty.Value{"token": cty.StringVal("live-token"), "other": cty.StringVal("fixed")}).Mark("sensitive")}),
			tAddr.String(): cty.ObjectVal(map[string]cty.Value{"names": cty.ListVal([]cty.Value{cty.StringVal("a"), cty.StringVal("b")})}),
		},
	}
	vals := p.LiveValues(got)
	if len(vals) != 2 {
		t.Fatalf("live values = %+v", vals)
	}
	for _, v := range vals {
		want := map[string]string{"first": "a", "token": "live-token"}[v.Variable]
		if v.Text() != want {
			t.Errorf("%s from %s %s = %q, want %q", v.Variable, v.Address, v.Attribute, v.Text(), want)
		}
	}
	if !vals[1].Value.IsMarked() {
		t.Errorf("the entry of a sensitive map lost its sensitivity")
	}
}

func mustInstance(t *testing.T, s string) addrs.AbsResourceInstance {
	t.Helper()
	a, diags := addrs.ParseAbsResourceInstanceStr(s)
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	return a
}
