// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
)

// A read back of a variable takes its value from the arguments that are
// exactly it on a paired object. Every other reader of the variable reads
// the same value the last apply gave it, so none of them stops the read;
// each is listed so a refusal can name it.

func variableUses(t *testing.T, src string, unset ...string) VariableUsesResult {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, name := range unset {
		want[name] = true
	}
	got, err := VariableUses(&configs.Module{SourceDir: dir}, want)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestVariableUses_otherReadersAreIgnored(t *testing.T) {
	const holder = `
variable "v" {}
resource "x_net" "fw" {
  ranges = [var.v]
}
`
	for name, tc := range map[string]struct {
		code   string
		reader string
	}{
		"output":                               {`output "o" { value = var.v }`, "output.o"},
		"local":                                {`locals { l = var.v }`, "local.l"},
		"module argument":                      {"module \"m\" {\n  source = \"./m\"\n  cidr   = cidrsubnet(var.v, 4, 0)\n}", "module.m"},
		"module argument that is the variable": {"module \"m\" {\n  source = \"./m\"\n  cidr   = var.v\n}", "module.m"},
		"part of another argument":             {"resource \"x_thing\" \"t\" {\n  name = \"n-${var.v}\"\n}", "x_thing.t.name"},
		"a function in another argument":       {"resource \"x_thing\" \"t\" {\n  name = upper(var.v)\n}", "x_thing.t.name"},
		"a meta-argument":                      {"resource \"x_thing\" \"t\" {\n  count = var.v\n}", "x_thing.t.count"},
		"a language block":                     {"resource \"x_thing\" \"t\" {\n  connection {\n    host = var.v\n  }\n}", "x_thing.t.connection"},
		"provider block":                       {"provider \"x\" {\n  region = var.v\n}", "provider.x"},
		"data source":                          {"data \"x_zone\" \"z\" {\n  name = var.v\n}", "data.x_zone.z"},
		"another variable's validation":        {"variable \"w\" {\n  validation {\n    condition     = var.w != var.v\n    error_message = \"differ\"\n  }\n}", "var.w"},
	} {
		t.Run(name, func(t *testing.T) {
			got := variableUses(t, holder+tc.code+"\n", "v")
			uses := got.Readable["v"]
			if len(uses) != 1 || uses[0].Resource.String() != "x_net.fw" || uses[0].Where() != "ranges" || !uses[0].Single {
				t.Errorf("readable = %+v", got.Readable)
			}
			if !reflect.DeepEqual(got.Others["v"], []string{tc.reader}) {
				t.Errorf("others = %v, want [%s]", got.Others["v"], tc.reader)
			}
		})
	}
}

// The recovery walk's shape: a firewall's source_ranges holds the variable
// alone, and an output and four module arguments read it too.
func TestVariableUses_recoveryWalkShape(t *testing.T) {
	src := `
variable "vpc_cidr" {
  type = string
  validation {
    condition     = can(cidrhost(var.vpc_cidr, 0))
    error_message = "a CIDR"
  }
}
resource "x_firewall" "internal" {
  source_ranges = [var.vpc_cidr]
}
output "vpc_cidr" {
  value = var.vpc_cidr
}
module "subnets" {
  source = "./subnets"
  a      = cidrsubnet(var.vpc_cidr, 4, 0)
  b      = cidrsubnet(var.vpc_cidr, 4, 1)
  c      = cidrsubnet(var.vpc_cidr, 4, 2)
  d      = cidrsubnet(var.vpc_cidr, 4, 3)
}
`
	got := variableUses(t, src, "vpc_cidr")
	if uses := got.Readable["vpc_cidr"]; len(uses) != 1 || ConsumerAddresses(uses) != "x_firewall.internal.source_ranges" {
		t.Fatalf("readable = %+v", got.Readable)
	}
	if want := []string{"module.subnets", "output.vpc_cidr"}; !reflect.DeepEqual(got.Others["vpc_cidr"], want) {
		t.Errorf("others = %v, want %v", got.Others["vpc_cidr"], want)
	}

	// The read: the one element of the live list is the value, converted
	// to the declared type.
	addr := mustInstance(t, "x_firewall.internal")
	c := got.Readable["vpc_cidr"][0]
	c.Type = cty.String
	p := &PairsRatification{
		Results: []PairResult{{Pair: Pair{Addr: addr}}},
		reads: map[string]cty.Value{addr.String(): cty.ObjectVal(map[string]cty.Value{
			"source_ranges": cty.SetVal([]cty.Value{cty.StringVal("10.7.0.0/16")}),
		})},
	}
	vals := p.LiveValues(map[string][]VariableConsumer{"vpc_cidr": {c}})
	if len(vals) != 1 || vals[0].Text() != "10.7.0.0/16" || vals[0].Reason != "" {
		t.Errorf("live values = %+v", vals)
	}
}

// With no readable use, nothing is read, and the readers are named.
func TestVariableUses_noReadableUse(t *testing.T) {
	src := `
variable "v" {}
output "o" { value = var.v }
locals { l = "x-${var.v}" }
resource "x_thing" "t" {
  name = upper(var.v)
}
`
	got := variableUses(t, src, "v")
	if _, ok := got.Readable["v"]; ok {
		t.Errorf("readable = %+v", got.Readable)
	}
	if want := []string{"local.l", "output.o", "x_thing.t.name"}; !reflect.DeepEqual(got.Others["v"], want) {
		t.Errorf("others = %v, want %v", got.Others["v"], want)
	}
	if c, _ := VariableConsumers(&configs.Module{SourceDir: t.TempDir()}, map[string]bool{"v": true}); len(c) != 0 {
		t.Errorf("an empty root gives %+v", c)
	}
}

// A readable use whose resource the pairs file does not name has no
// bearing on a paired one: the paired object is read. When several are
// paired, they agree or nothing is read (-read-variable compares them).
func TestLiveValues_anUnpairedUseLeavesThePairedOneRead(t *testing.T) {
	paired := mustInstance(t, "x_net.a")
	a := VariableConsumer{Resource: paired.Resource.Resource, Attribute: "cidr"}
	b := VariableConsumer{Resource: addrs.Resource{Mode: addrs.ManagedResourceMode, Type: "x_net", Name: "b"}, Attribute: "cidr"}
	p := &PairsRatification{
		Results: []PairResult{{Pair: Pair{Addr: paired}}},
		reads: map[string]cty.Value{paired.String(): cty.ObjectVal(map[string]cty.Value{
			"cidr": cty.StringVal("10.7.0.0/16"),
		})},
	}
	vals := p.LiveValues(map[string][]VariableConsumer{"v": {a, b}})
	if len(vals) != 1 || vals[0].Address.String() != "x_net.a" || vals[0].Text() != "10.7.0.0/16" {
		t.Errorf("live values = %+v", vals)
	}
	if vals := p.LiveValues(map[string][]VariableConsumer{"v": {b}}); len(vals) != 0 {
		t.Errorf("with no paired use, live values = %+v", vals)
	}
}

// The generated-value derivation is a separate question, where a value is
// invented or derived: every paired argument that holds the generated value
// counts, and two that disagree give no value, whatever else reads it.
// Reading a variable back changes none of that.
func TestRecovered_everyHolderCountsWhenDeriving(t *testing.T) {
	for _, env := range liveLogVariables {
		t.Setenv(env, "")
	}
	config := recoveredConfig + `
resource "aws_ssm_parameter" "copy" {
  name  = "/acme/copy"
  type  = "SecureString"
  value = random_password.signing.result
}

output "signing" {
  value     = random_password.signing.result
  sensitive = true
}
`
	cloud := recoveredCloud(recoveredSecret)
	cloud.put("aws_ssm_parameter", cty.ObjectVal(map[string]cty.Value{
		"id": cty.StringVal("/acme/copy"), "name": cty.StringVal("/acme/copy"),
		"type": cty.StringVal("SecureString"), "value": cty.StringVal("Xx7Rk2mW9xTb"),
	}))
	cfg := loadIDsConfig(t, map[string]string{"main.tf": config})
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+
		`{"address":"aws_ssm_parameter.signing","id":"/acme/signing","from":"hand"}`+"\n"+
		`{"address":"aws_ssm_parameter.copy","id":"/acme/copy","from":"hand"}`+"\n"+
		`{"address":"aws_s3_bucket.uploads","id":"acme-uploads-3a7a8ef5","from":"hand"}`+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
		Pairs:   pf, Plan: idsPlanner(cfg), Imports: true,
	})
	if diags.HasErrors() || rat == nil {
		t.Fatalf("RatifyPairs: %v", diags.Err())
	}
	pw, ok := derivedFor(rat, "random_password.signing")
	if !ok || pw.ID != "" || pw.Variable != "" || !strings.Contains(pw.Error, "hold different values") {
		t.Errorf("random_password = %+v", pw)
	}
	if _, ok := rat.DerivedVariable("import_random_password_signing"); ok {
		t.Errorf("a disagreeing value is offered for read-back")
	}
}
