// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/flags"
	"github.com/intentius/choudoufu/internal/live/liveimport"
)

// The declared-address check (GitHub issue #2455) expands count and
// for_each with the root variable values a plan in the directory would use.
// testdata/live-import-vars sets them in terraform.tfvars; the defaults
// alone would declare one "many" bucket and no "named" one.

func liveImportVarsVerdict(t *testing.T, c *LiveImportCommand, address string) liveimport.DeclaredCheck {
	t.Helper()
	config, diags := c.loadConfig(context.Background(), ".")
	if diags.HasErrors() {
		t.Fatalf("loadConfig: %s", diags.Err())
	}
	addr, addrDiags := addrs.ParseAbsResourceInstanceStr(address)
	if addrDiags.HasErrors() {
		t.Fatalf("%s: %s", address, addrDiags.Err())
	}
	return liveimport.CheckDeclared(context.Background(), config, addr)
}

func TestLiveImport_declaredCheckReadsTfvars(t *testing.T) {
	c, done := newLiveImportCommandIn(t, "live-import-vars", importNewCloud().provider())
	defer done(t)

	for address, want := range map[string]liveimport.DeclaredVerdict{
		`aws_s3_bucket.many[1]`:    liveimport.Declared,
		`aws_s3_bucket.many[2]`:    liveimport.Undeclared,
		`aws_s3_bucket.named["b"]`: liveimport.Declared,
		`aws_s3_bucket.named["c"]`: liveimport.Undeclared,
		// A count that reads a resource attribute stays undetermined.
		`aws_s3_bucket.derived[0]`: liveimport.DeclaredUndetermined,
	} {
		got := liveImportVarsVerdict(t, c, address)
		if got.Verdict != want {
			t.Errorf("%s: %s (%s), want %s", address, got.Verdict, got.Reason, want)
		}
	}
}

func TestLiveImport_declaredCheckReadsVarFlagsAndEnvironment(t *testing.T) {
	t.Run("-var-file", func(t *testing.T) {
		c, done := newLiveImportCommandIn(t, "live-import-vars", importNewCloud().provider())
		defer done(t)
		c.Meta.variableArgs = []flags.RawFlag{{Name: "-var-file", Value: "extra.tfvars"}}
		if got := liveImportVarsVerdict(t, c, `aws_s3_bucket.many[2]`); got.Verdict != liveimport.Declared {
			t.Errorf("many[2] with extra.tfvars (n = 3): %s (%s), want declared", got.Verdict, got.Reason)
		}
	})
	t.Run("-var", func(t *testing.T) {
		c, done := newLiveImportCommandIn(t, "live-import-vars", importNewCloud().provider())
		defer done(t)
		c.Meta.variableArgs = []flags.RawFlag{{Name: "-var", Value: `names=["z"]`}}
		if got := liveImportVarsVerdict(t, c, `aws_s3_bucket.named["z"]`); got.Verdict != liveimport.Declared {
			t.Errorf(`named["z"] with -var: %s (%s), want declared`, got.Verdict, got.Reason)
		}
		if got := liveImportVarsVerdict(t, c, `aws_s3_bucket.named["a"]`); got.Verdict != liveimport.Undeclared {
			t.Errorf(`named["a"] with -var naming only "z": %s (%s), want undeclared`, got.Verdict, got.Reason)
		}
	})
	t.Run("TF_VAR_", func(t *testing.T) {
		t.Setenv("TF_VAR_from_env", `["e"]`)
		c, done := newLiveImportCommandIn(t, "live-import-vars", importNewCloud().provider())
		defer done(t)
		if got := liveImportVarsVerdict(t, c, `aws_s3_bucket.from_env["e"]`); got.Verdict != liveimport.Declared {
			t.Errorf(`from_env["e"] with TF_VAR_from_env: %s (%s), want declared`, got.Verdict, got.Reason)
		}
	})
}

func TestLiveImport_stateDeclaredThroughRootVariables(t *testing.T) {
	cloud := importNewCloud()
	for _, name := range []string{"many-1", "named-b", "derived"} {
		cloud.put("aws_s3_bucket", name, map[string]string{"id": name, "bucket": name}, map[string]string{})
	}
	c, done := newLiveImportCommandIn(t, "live-import-vars", cloud.provider())
	code := c.Run([]string{"-no-color", "-state=vars.tfstate", "-estate=live-unit"})
	output := done(t)
	if code != 0 {
		t.Fatalf("exit code %d\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
	}
	report := output.Stdout()

	start := strings.Index(report, "UNDECLARED (")
	if start < 0 {
		t.Fatalf("no UNDECLARED group; derived[0] should be in it:\n%s", report)
	}
	section := report[start:]
	if end := strings.Index(section, "\n\n"); end >= 0 {
		section = section[:end]
	}
	if !strings.Contains(section, "aws_s3_bucket.derived[0]") {
		t.Errorf("derived[0], whose count reads a resource attribute, is not under UNDECLARED:\n%s", section)
	}
	for _, declared := range []string{"aws_s3_bucket.many[1]", `aws_s3_bucket.named["b"]`} {
		if strings.Contains(section, declared) {
			t.Errorf("%s is declared through terraform.tfvars and is listed under UNDECLARED:\n%s", declared, section)
		}
		if !strings.Contains(report, declared) {
			t.Errorf("%s is not in the report:\n%s", declared, report)
		}
	}
	if !strings.Contains(report, "VERIFIED (2)") {
		t.Errorf("want the two declared buckets VERIFIED:\n%s", report)
	}
}
