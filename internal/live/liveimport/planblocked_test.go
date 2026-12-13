// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/tfdiags"
)

// GitHub issue #2445, the cold-start walk: a root that reads another root's
// state through a platform that is gone cannot be planned. The report says
// so as one condition naming each read and where it is declared, not as a
// list of problems, and a warning is never counted as a reason.
func TestPlanFailure_remoteStateUnreachable(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{
		"main.tf": `
resource "aws_s3_bucket" "data" {
  bucket = "acme-data"
}
`,
		"remote.tf": `
data "terraform_remote_state" "network" {
  backend = "remote"
  config = {
    organization = "acme"
    workspaces   = { name = "network" }
  }
}

data "terraform_remote_state" "identity" {
  backend = "remote"
  config = {
    organization = "acme"
    workspaces   = { name = "identity" }
  }
}
`,
	})
	gone := "Failed to request discovery document: Get \"https://platform.example.com/.well-known/terraform.json\": no such host"
	var diags tfdiags.Diagnostics
	diags = diags.Append(tfdiags.SimpleWarning("Value derived from a deprecated source"))
	diags = diags.Append(errors.New(gone))
	diags = diags.Append(errors.New("data.terraform_remote_state.network: Unable to read remote state"))
	diags = diags.Append(errors.New(gone))
	diags = diags.Append(errors.New("data.terraform_remote_state.identity: Unable to read remote state"))

	sum := planFailure(context.Background(), cfg, diags)
	if sum.Ran {
		t.Fatal("a plan that failed is reported as run")
	}
	if len(sum.Unreachable) != 2 {
		t.Fatalf("unreachable = %+v, want both reads", sum.Unreachable)
	}
	want := []UnreachableRead{
		{Address: "data.terraform_remote_state.identity", File: "remote.tf", Line: 10, Backend: "remote", Reason: gone},
		{Address: "data.terraform_remote_state.network", File: "remote.tf", Line: 2, Backend: "remote", Reason: gone},
	}
	for i, w := range want {
		if sum.Unreachable[i] != w {
			t.Errorf("read %d = %+v, want %+v", i, sum.Unreachable[i], w)
		}
	}
	if len(sum.Other) != 0 {
		t.Errorf("other = %v, want none: the backend errors belong to the reads and the warning is not a problem", sum.Other)
	}
	wantLine := "the root's plan cannot run until it can read another root's state: data.terraform_remote_state.identity (remote.tf:10), data.terraform_remote_state.network (remote.tf:2) could not be read."
	if sum.Error != wantLine {
		t.Errorf("error = %q, want %q", sum.Error, wantLine)
	}
	if strings.Contains(sum.Error, "\n") || strings.Contains(sum.Error, "deprecated") {
		t.Errorf("the condition is not one plain line: %q", sum.Error)
	}

	v := sum.view()
	if v.Blocked == nil || v.Blocked.Condition != views.LiveImportPlanBlockedRemoteState || len(v.Blocked.Reads) != 2 || v.Blocked.Reads[1].Line != 2 {
		t.Errorf("blocked = %+v, want the remote-state condition with both reads", v.Blocked)
	}
	// One field a consumer shows as is: not run, why, and what to do.
	if !strings.HasPrefix(v.NotRun, "The plan was not run (") || !strings.Contains(v.NotRun, "no update is classified") ||
		!strings.Contains(v.NotRun, "-classify-plan") || strings.Contains(v.NotRun, "\n") {
		t.Errorf("not_run = %q", v.NotRun)
	}
	if ok, why := sum.bar(); ok || !strings.Contains(why, wantLine) {
		t.Errorf("bar = %v %q, want it not to hold, naming the reads", ok, why)
	}
}

// Any other error stays listed, and warnings never are.
func TestPlanFailure_warningsAreNotProblems(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `resource "aws_s3_bucket" "a" {}`})
	var diags tfdiags.Diagnostics
	diags = diags.Append(tfdiags.SimpleWarning("Value derived from a deprecated source"))
	diags = diags.Append(errors.New("Invalid reference"))
	sum := planFailure(context.Background(), cfg, diags)
	if sum.Error != "the root could not be planned: Invalid reference" || sum.view().Blocked != nil {
		t.Errorf("summary = %+v, want the one error and no condition", sum)
	}
}
