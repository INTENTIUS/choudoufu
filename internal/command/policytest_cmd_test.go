// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/command/workdir"
)

// "choudoufu policy-test" (GitHub issue #2496). The policy and test file are
// HashiCorp's "Prevent EBS volume downsizing" example
// (https://developer.hashicorp.com/terraform/policy/write/examples), whose
// run passes every case.

const policyTestPolicy = `
policy {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 6.0.0, < 7.0.0"
    }
  }
}

resource_policy "aws_ebs_volume" "prevent_downsize" {
  operations = ["update"]

  enforce {
    condition     = attrs.size >= prior_attrs.size
    error_message = "EBS volume size cannot be reduced from ${prior_attrs.size}GB to ${attrs.size}GB. Downsizing volumes can cause data loss."
  }
}
`

const policyTestFile = `
policytest {
  targets = ["../policies/prevent_downsize.policy.hcl"]
}

resource "aws_ebs_volume" "pass_increase" {
  prior_attrs = {
    availability_zone = "us-east-1a"
    size              = 50
    encrypted         = true
  }

  attrs = {
    availability_zone = "us-east-1a"
    size              = 100
    encrypted         = true
  }
}

resource "aws_ebs_volume" "fail_decrease" {
  expect_failure = true

  prior_attrs = {
    availability_zone = "us-east-1a"
    size              = 100
    encrypted         = true
  }

  attrs = {
    availability_zone = "us-east-1a"
    size              = 50
    encrypted         = true
  }
}
`

func policyTestTree(t *testing.T, test string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"policies/prevent_downsize.policy.hcl":  policyTestPolicy,
		"tests/prevent_downsize.policytest.hcl": test,
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runPolicyTest(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	view, done := testView(t)
	meta := Meta{WorkingDir: workdir.NewDir("."), View: view}
	code := RunCommander(t, PolicyTestCommander(), meta, args)
	out := done(t)
	return code, out.Stdout(), out.Stderr()
}

func TestPolicyTestCommandPasses(t *testing.T) {
	dir := policyTestTree(t, policyTestFile)
	code, stdout, stderr := runPolicyTest(t, "-policies="+filepath.Join(dir, "policies"), "-tests="+filepath.Join(dir, "tests"))
	if code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	for _, want := range []string{
		"resource.aws_ebs_volume.pass_increase: pass",
		"resource.aws_ebs_volume.fail_decrease: pass (failed as expected)",
		"2 passed, 0 failed.",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
	if !strings.Contains(stderr, "experimental") {
		t.Errorf("stderr lacks the experimental warning:\n%s", stderr)
	}
}

func TestPolicyTestCommandFails(t *testing.T) {
	// Without expect_failure, the decreasing volume fails the case.
	dir := policyTestTree(t, strings.Replace(policyTestFile, "expect_failure = true\n", "", 1))
	code, stdout, _ := runPolicyTest(t, "-policies="+filepath.Join(dir, "policies"), "-tests="+filepath.Join(dir, "tests"))
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, stdout)
	}
	for _, want := range []string{
		"resource.aws_ebs_volume.fail_decrease: fail: expected the policies to pass, and they failed:",
		"EBS volume size cannot be reduced from 100GB to 50GB.",
		"1 passed, 1 failed.",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
}

func TestPolicyTestCommandFailsClosed(t *testing.T) {
	// A test file that cannot run exits 1 and says why.
	dir := policyTestTree(t, `
policytest {
  targets = ["../policies/missing.policy.hcl"]
}
`)
	code, stdout, stderr := runPolicyTest(t, "-policies="+filepath.Join(dir, "policies"), "-tests="+filepath.Join(dir, "tests"))
	if code != 1 || !strings.Contains(stderr, "missing.policy.hcl") || !strings.Contains(stdout, "could not run") {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}

	// A directory with no test files has nothing to run.
	code, _, stderr = runPolicyTest(t, "-policies="+filepath.Join(dir, "policies"))
	if code != 1 || !strings.Contains(stderr, "no .policytest.hcl files") {
		t.Fatalf("exit %d\nstderr:\n%s", code, stderr)
	}

	// Inputs from the environment are refused rather than ignored.
	dir = policyTestTree(t, policyTestFile)
	t.Setenv("TFPOLICY_INPUT_size", "1")
	code, _, stderr = runPolicyTest(t, "-policies="+filepath.Join(dir, "policies"), "-tests="+filepath.Join(dir, "tests"))
	if code != 1 || !strings.Contains(stderr, "TFPOLICY_INPUT_size") {
		t.Fatalf("exit %d\nstderr:\n%s", code, stderr)
	}
}

// policy-check reads provider_policy from the plan's configuration (GitHub
// issue #2496). The policy is HashiCorp's "Ensure only the official AWS
// provider is used" example; a plan made by tofu records the OpenTofu
// registry, so it is denied.
func TestPolicyCheckReadsProviderPolicy(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "aws_provider.policy.hcl"), []byte(`
policy {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 6.0.0, < 7.0.0"
    }
  }
}

provider_policy "aws" "official_source" {
  enforce {
    condition     = meta.source == "registry.terraform.io/hashicorp/aws"
    error_message = "Only the official HashiCorp AWS provider is permitted."
  }
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := `{
  "format_version": "1.2",
  "planned_values": {"root_module": {}},
  "configuration": {
    "provider_config": {"aws": {"name": "aws", "full_name": "registry.opentofu.org/hashicorp/aws", "version_constraint": "6.1.0"}},
    "root_module": {}
  }
}`
	code, stdout, stderr := runPolicyCheck(t, plan, "-policies="+dir, "-json")
	if code != 1 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	doc := policyCheckDoc(t, stdout)
	if len(doc.Denials) != 1 || doc.Denials[0].Message != "Only the official HashiCorp AWS provider is permitted." ||
		doc.Denials[0].Resource != `provider["registry.opentofu.org/hashicorp/aws"]` {
		t.Fatalf("unexpected result %+v", doc)
	}
}
