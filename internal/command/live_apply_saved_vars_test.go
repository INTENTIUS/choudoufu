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
)

// A saved plan carries its root variables. Under a live block the apply of a
// saved plan plans again and compares (live_approval.go), and that second
// plan takes its variable values from the file, so `apply <planfile>` needs
// no -var or -var-file, the same as upstream.

// savedVarsFixture is the unnamed-estate fixture with the bucket's name read
// from a required variable and, with sensitive, a tag read from a required
// sensitive one, and a prod.tfvars that sets them.
func savedVarsFixture(t *testing.T, sensitive bool) string {
	t.Helper()
	block := "variable \"suffix\" {\n  type = string\n}\n\n" +
		"resource \"aws_s3_bucket\" \"data\" {\n  bucket = \"tofu-live-unit-${var.suffix}\"\n}"
	tfvars := "suffix = \"prod\"\n"
	if sensitive {
		block = "variable \"suffix\" {\n  type = string\n}\n\n" +
			"variable \"owner\" {\n  type      = string\n  sensitive = true\n}\n\n" +
			"resource \"aws_s3_bucket\" \"data\" {\n  bucket = \"tofu-live-unit-${var.suffix}\"\n  tags = {\n    owner = var.owner\n  }\n}"
		tfvars += "owner = \"team-a\"\n"
	}
	dir := unnamedEstateFixture(t, block)
	if err := os.WriteFile(filepath.Join(dir, "prod.tfvars"), []byte(tfvars), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLiveApply_savedPlanCarriesItsVariables(t *testing.T) {
	for name, sensitive := range map[string]bool{
		"var-file at plan, nothing at apply": false,
		"a sensitive variable":               true,
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(savedVarsFixture(t, sensitive))
			cloud := newLiveTestCloud()
			code, stdout, stderr := runPlan(t, cloud, "-input=false", "-estate=web-blue", "-var-file=prod.tfvars", "-out=p.tfplan")
			if code != 0 {
				t.Fatalf("plan exit code %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}

			code, output := runApply(t, cloud, "-input=false", "p.tfplan")
			if code != 0 {
				t.Fatalf("apply exit code %d, want 0\n%s", code, output)
			}
			if strings.Contains(output, "No value for required variable") {
				t.Errorf("the apply asked for a variable the saved plan carries:\n%s", output)
			}
			if got := cloud.applied["aws_s3_bucket.data"]["tofu-estate"]; got != "web-blue" {
				t.Errorf("aws_s3_bucket.data was created with tofu-estate %q, want web-blue; applied: %v", got, cloud.applied)
			}
		})
	}

	t.Run("a different value at apply is refused", func(t *testing.T) {
		// Upstream refuses a saved-plan apply given a value that differs from
		// the plan's; here the second plan with that value would not match
		// the approval, so the run is refused and writes nothing.
		t.Chdir(savedVarsFixture(t, false))
		cloud := newLiveTestCloud()
		code, stdout, stderr := runPlan(t, cloud, "-input=false", "-estate=web-blue", "-var-file=prod.tfvars", "-out=p.tfplan")
		if code != 0 {
			t.Fatalf("plan exit code %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
		}
		code, output := runApply(t, cloud, "-input=false", "-var=suffix=stage", "p.tfplan")
		if code != ExitApprovalRefused {
			t.Fatalf("apply with another value exit code %d, want %d\n%s", code, ExitApprovalRefused, output)
		}
		if len(cloud.applied) != 0 {
			t.Errorf("a refused apply wrote to the cloud: %v", cloud.applied)
		}
	})

	t.Run("an ephemeral variable is given again", func(t *testing.T) {
		// Upstream records no value for an ephemeral variable in a saved
		// plan, so its apply is given the value again. The same holds here.
		dir := unnamedEstateFixture(t, "variable \"token\" {\n  type      = string\n  ephemeral = true\n}\n\nresource \"aws_s3_bucket\" \"data\" {\n  bucket = \"tofu-live-unit-data\"\n}")
		t.Chdir(dir)
		cloud := newLiveTestCloud()
		code, stdout, stderr := runPlan(t, cloud, "-input=false", "-estate=web-blue", "-var=token=abc", "-out=p.tfplan")
		if code != 0 {
			t.Fatalf("plan exit code %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
		}
		code, output := runApply(t, cloud, "-input=false", "p.tfplan")
		if code != 1 || !strings.Contains(output, "No value for required variable") {
			t.Fatalf("apply with no ephemeral value: exit code %d, want 1 naming the variable\n%s", code, output)
		}
		if len(cloud.applied) != 0 {
			t.Errorf("an apply missing its ephemeral variable wrote to the cloud: %v", cloud.applied)
		}

		code, output = runApply(t, cloud, "-input=false", "-var=token=abc", "p.tfplan")
		if code != 0 {
			t.Fatalf("apply given the ephemeral value: exit code %d, want 0\n%s", code, output)
		}
	})
}
