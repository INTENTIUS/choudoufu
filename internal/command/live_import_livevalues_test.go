// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/command/views"
)

// A variable whose value the hosted platform held may still live in the
// object a paired resource argument sent it to. The -ids report says
// whether each such read gave a value, and -read-variable prints it.

const liveValuesTestConfig = `
terraform {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }
}

provider "aws" {
  region = "us-east-1"
}

variable "held" {
  type      = string
  sensitive = true
}

variable "mixed" {
  type = string
}

variable "given" {
  type = string
}

resource "aws_s3_bucket" "data" {
  bucket = var.held
}

resource "aws_s3_bucket" "logs" {
  bucket = "logs-${var.mixed}"
}

resource "aws_s3_bucket" "given" {
  bucket = var.given
}
`

const liveValuesTestPairs = `{"pairs":"v1"}
{"address":"aws_s3_bucket.data","id":"lv-data","from":"hand"}
{"address":"aws_s3_bucket.logs","id":"lv-logs","from":"hand"}
{"address":"aws_s3_bucket.given","id":"lv-given","from":"hand"}
`

const liveValuesTestSecret = "s3cr3t-held-by-the-platform"

func liveValuesTestSetup(t *testing.T, held string) (*LiveImportCommand, func(*testing.T) string, func(*testing.T) (string, string)) {
	t.Helper()
	cloud := importNewCloud()
	cloud.put("aws_s3_bucket", "lv-data", map[string]string{"bucket": held}, map[string]string{})
	cloud.put("aws_s3_bucket", "lv-logs", map[string]string{"bucket": "logs-x"}, map[string]string{})
	cloud.put("aws_s3_bucket", "lv-given", map[string]string{"bucket": "given-x"}, map[string]string{})
	c, done := newLiveImportCommand(t, cloud)
	for name, body := range map[string]string{
		"main.tf":          liveValuesTestConfig,
		"pairs.jsonl":      liveValuesTestPairs,
		"terraform.tfvars": "given = \"given-x\"\n",
	} {
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	all := func(t *testing.T) string { return done(t).All() }
	split := func(t *testing.T) (string, string) {
		o := done(t)
		return o.Stdout(), o.Stderr()
	}
	return c, all, split
}

func TestLiveImport_idsReportsLiveValues(t *testing.T) {
	for name, tc := range map[string]struct {
		held string
		want string
	}{
		"returned": {liveValuesTestSecret, "returned"},
		"empty":    {"", "empty"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, extra := range [][]string{nil, {"-imports-out=imports.tf"}} {
				c, _, split := liveValuesTestSetup(t, tc.held)
				code := c.Run(append([]string{"-no-color", "-json", "-ids=pairs.jsonl"}, extra...))
				stdout, stderr := split(t)
				if code != 0 {
					t.Fatalf("%v: exit %d\nstdout:\n%s\nstderr:\n%s", extra, code, stdout, stderr)
				}
				var doc views.LiveImportIDsDocument
				if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
					t.Fatalf("%v: %s\n%s", extra, err, stdout)
				}
				want := []views.LiveImportIDsLiveValue{{Variable: "held", Address: "aws_s3_bucket.data", Attribute: "bucket", Read: tc.want}}
				if len(doc.LiveValues) != 1 || doc.LiveValues[0] != want[0] {
					t.Errorf("%v: live_values = %+v, want %+v", extra, doc.LiveValues, want)
				}
				if strings.Contains(stdout+stderr, liveValuesTestSecret) {
					t.Errorf("%v: the report carries the value", extra)
				}
			}
		})
	}
}

func TestLiveImport_idsOmitsLiveValuesWhenNone(t *testing.T) {
	c, _, split := liveValuesTestSetup(t, liveValuesTestSecret)
	if err := os.WriteFile("pairs.jsonl", []byte(`{"pairs":"v1"}
{"address":"aws_s3_bucket.given","id":"lv-given","from":"hand"}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	code := c.Run([]string{"-no-color", "-json", "-ids=pairs.jsonl"})
	stdout, stderr := split(t)
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
	if strings.Contains(stdout, "live_values") {
		t.Errorf("live_values is present with no paired consumer:\n%s", stdout)
	}
}

func TestLiveImport_readVariable(t *testing.T) {
	c, _, split := liveValuesTestSetup(t, liveValuesTestSecret)
	code := c.Run([]string{"-no-color", "-ids=pairs.jsonl", "-read-variable=held"})
	stdout, stderr := split(t)
	if code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	var doc views.LiveImportReadVariable
	dec := json.NewDecoder(strings.NewReader(stdout))
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("%s\n%s", err, stdout)
	}
	if dec.More() {
		t.Errorf("stdout holds more than one document:\n%s", stdout)
	}
	if doc.Variable != "held" || doc.Address != "aws_s3_bucket.data" || doc.Attribute != "bucket" || doc.Value == nil || *doc.Value != liveValuesTestSecret || doc.Error != "" {
		t.Errorf("document = %+v", doc)
	}
	if strings.Contains(stderr, liveValuesTestSecret) {
		t.Errorf("the value is on stderr:\n%s", stderr)
	}
	for _, f := range []string{"imports.tf", "pairs.jsonl.report.json"} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("-read-variable wrote %s", f)
		}
	}
}

func TestLiveImport_readVariableRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		held, variable, want string
	}{
		"empty read":     {"", "held", "gave this argument no value"},
		"read elsewhere": {liveValuesTestSecret, "mixed", "is not one this can read: it is read by aws_s3_bucket.logs.bucket, and"},
		"already given":  {liveValuesTestSecret, "given", "is not one this can read"},
		"not declared":   {liveValuesTestSecret, "nope", "is not one this can read"},
	} {
		t.Run(name, func(t *testing.T) {
			c, _, split := liveValuesTestSetup(t, tc.held)
			code := c.Run([]string{"-no-color", "-ids=pairs.jsonl", "-read-variable=" + tc.variable})
			stdout, stderr := split(t)
			if code == 0 {
				t.Fatalf("exit 0\n%s", stdout)
			}
			var doc views.LiveImportReadVariable
			if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
				t.Fatalf("%s\n%s", err, stdout)
			}
			if doc.Value != nil || !strings.Contains(doc.Error, tc.want) || doc.Variable != tc.variable {
				t.Errorf("document = %+v, want an error containing %q", doc, tc.want)
			}
			if strings.Contains(stdout+stderr, liveValuesTestSecret) {
				t.Errorf("a refusal carries the value")
			}
		})
	}
}

func TestLiveImport_readVariableRefusesWithLogging(t *testing.T) {
	t.Setenv("TF_LOG_PROVIDER", "debug")
	c, _, split := liveValuesTestSetup(t, liveValuesTestSecret)
	code := c.Run([]string{"-no-color", "-ids=pairs.jsonl", "-read-variable=held"})
	stdout, _ := split(t)
	if code == 0 || !strings.Contains(stdout, "TF_LOG_PROVIDER is set") || strings.Contains(stdout, liveValuesTestSecret) {
		t.Errorf("exit %d\n%s", code, stdout)
	}
}

// A value the live object holds that does not convert to the variable's
// declared type is refused with the reason, under the same error document.
func TestLiveImport_readVariableRefusesTypeItCannotTake(t *testing.T) {
	c, _, split := liveValuesTestSetup(t, liveValuesTestSecret)
	cfg := strings.Replace(liveValuesTestConfig, "variable \"held\" {\n  type      = string", "variable \"held\" {\n  type      = number", 1)
	if cfg == liveValuesTestConfig {
		t.Fatal("the fixture's held variable moved")
	}
	if err := os.WriteFile("main.tf", []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	code := c.Run([]string{"-no-color", "-ids=pairs.jsonl", "-read-variable=held"})
	stdout, stderr := split(t)
	if code != 1 {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
	var doc views.LiveImportReadVariable
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("%s\n%s", err, stdout)
	}
	if doc.Value != nil || doc.Address != "aws_s3_bucket.data" || !strings.Contains(doc.Error, "the variable is declared number") {
		t.Errorf("document = %+v", doc)
	}
	if strings.Contains(stdout+stderr, liveValuesTestSecret) {
		t.Errorf("the refusal carries the value")
	}
}

// A variable a paired argument holds exactly is read back whatever else
// reads it: an output, a local and part of another argument's expression
// each read the value the last apply gave it, and the live object holds
// that value too.
func TestLiveImport_readVariableIgnoresOtherReaders(t *testing.T) {
	c, _, split := liveValuesTestSetup(t, liveValuesTestSecret)
	extra := `
output "held" {
  value     = var.held
  sensitive = true
}

locals {
  held_upper = upper(var.held)
}

resource "aws_s3_bucket" "copy" {
  bucket = "copy-${var.held}"
}
`
	if err := os.WriteFile("main.tf", []byte(liveValuesTestConfig+extra), 0o600); err != nil {
		t.Fatal(err)
	}
	code := c.Run([]string{"-no-color", "-ids=pairs.jsonl", "-read-variable=held"})
	stdout, stderr := split(t)
	if code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	var doc views.LiveImportReadVariable
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("%s\n%s", err, stdout)
	}
	if doc.Address != "aws_s3_bucket.data" || doc.Attribute != "bucket" || doc.Value == nil || *doc.Value != liveValuesTestSecret || doc.Error != "" {
		t.Errorf("document = %+v", doc)
	}
	if strings.Contains(stderr, liveValuesTestSecret) {
		t.Errorf("the value is on stderr:\n%s", stderr)
	}
}

// With no readable use, the refusal names the places that read the
// variable.
func TestLiveImport_readVariableNamesTheOtherReaders(t *testing.T) {
	c, _, split := liveValuesTestSetup(t, liveValuesTestSecret)
	extra := `
variable "cidr" {
  type = string
}

output "cidr" {
  value = var.cidr
}

locals {
  subnet = cidrsubnet(var.cidr, 8, 1)
}
`
	if err := os.WriteFile("main.tf", []byte(liveValuesTestConfig+extra), 0o600); err != nil {
		t.Fatal(err)
	}
	code := c.Run([]string{"-no-color", "-ids=pairs.jsonl", "-read-variable=cidr"})
	stdout, _ := split(t)
	if code != 1 {
		t.Fatalf("exit %d\n%s", code, stdout)
	}
	var doc views.LiveImportReadVariable
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("%s\n%s", err, stdout)
	}
	if doc.Value != nil || !strings.Contains(doc.Error, `Variable "cidr" is not one this can read: it is read by local.subnet, output.cidr, and a value is read back`) {
		t.Errorf("document = %+v", doc)
	}
}
