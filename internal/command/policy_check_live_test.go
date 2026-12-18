// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// GitHub issue #2478 on live roots: a denial exits 1 from plan, plan -json,
// apply and an apply of a saved plan, and applies nothing. The live test
// cloud stands in for AWS; the command evaluator for the policies.

// liveDenies matches every plan of the live-block fixture: its
// configuration names aws_vpc.main.
const liveDenies = `"aws_vpc"`

func liveBlockFixture(t *testing.T) string {
	t.Helper()
	td := t.TempDir()
	testCopyDir(t, testFixturePath("live-block"), td)
	t.Chdir(td)
	return td
}

func TestPolicyLivePlanDenied(t *testing.T) {
	td := liveBlockFixture(t)
	cmd := policyScript(t, liveDenies)
	c, done := newLiveBlockPlanCommand(t, newLiveTestCloud())
	outPath := filepath.Join(td, "p")
	code := c.Run([]string{"-no-color", "-detailed-exitcode", "-out=" + outPath, "-policy-command=" + cmd})
	out := done(t)
	if code != 1 {
		t.Fatalf("exit %d, want 1\nstdout:\n%s\nstderr:\n%s", code, out.Stdout(), out.Stderr())
	}
	if !strings.Contains(policyUnwrapped(out.Stderr()), policyDeniedSummary) {
		t.Fatalf("no denial:\n%s", out.Stderr())
	}
	if !strings.Contains(out.Stdout(), "aws_vpc.main") {
		t.Errorf("the denied plan was not rendered:\n%s", out.Stdout())
	}
	if _, err := os.Stat(outPath); err == nil {
		t.Error("a denied live plan left a plan file")
	}
}

func TestPolicyLivePlanJSONDenied(t *testing.T) {
	liveBlockFixture(t)
	cmd := policyScript(t, liveDenies)
	c, done := newLiveBlockPlanCommand(t, liveBlockCloud())
	code := c.Run([]string{"-no-color", "-json", "-policy-command=" + cmd})
	out := done(t)
	if code != 1 {
		t.Fatalf("exit %d, want 1\nstdout:\n%s\nstderr:\n%s", code, out.Stdout(), out.Stderr())
	}
	// The document is still printed, alone on stdout, and carries the
	// denial among its diagnostics.
	var doc map[string]any
	if err := json.Unmarshal([]byte(out.Stdout()), &doc); err != nil {
		t.Fatalf("stdout is not the document: %v\n%s", err, out.Stdout())
	}
	if !strings.Contains(out.Stdout(), policyDeniedSummary) || !strings.Contains(out.Stdout(), policyExperimentalSummary) {
		t.Errorf("the document does not carry the denial and the warning:\n%s", out.Stdout())
	}
	if !strings.Contains(policyUnwrapped(out.Stderr()), policyDeniedSummary) {
		t.Errorf("stderr does not carry the denial:\n%s", out.Stderr())
	}
}

func TestPolicyLivePlanJSONPasses(t *testing.T) {
	liveBlockFixture(t)
	c, done := newLiveBlockPlanCommand(t, liveBlockCloud())
	code := c.Run([]string{"-no-color", "-json", "-policy-command=" + policyScript(t, policyPasses)})
	out := done(t)
	if code != 0 {
		t.Fatalf("exit %d, want 0\nstdout:\n%s\nstderr:\n%s", code, out.Stdout(), out.Stderr())
	}
}

func TestPolicyLiveApplyDenied(t *testing.T) {
	td := liveBlockFixture(t)
	cmd := policyScript(t, liveDenies)
	cloud := newLiveTestCloud()
	view, done := testView(t)
	c := &ApplyCommand{Meta: liveBlockMeta(view, cloud)}
	code := c.Run([]string{"-no-color", "-auto-approve", "-policy-command=" + cmd})
	out := done(t)
	if code != 1 {
		t.Fatalf("exit %d, want 1\nstdout:\n%s\nstderr:\n%s", code, out.Stdout(), out.Stderr())
	}
	if len(cloud.applied) != 0 {
		t.Fatalf("a denied live apply applied %v", cloud.applied)
	}
	assertNoStateArtifacts(t, td)
}

func TestPolicyLiveApplySavedPlanDenied(t *testing.T) {
	td := liveBlockFixture(t)
	cloud := newLiveTestCloud()
	outPath := filepath.Join(td, "p")

	c, done := newLiveBlockPlanCommand(t, cloud)
	if code := c.Run([]string{"-no-color", "-out=" + outPath}); code != 0 {
		out := done(t)
		t.Fatalf("plan exit %d\n%s", code, out.Stderr())
	}
	done(t)

	view, done2 := testView(t)
	a := &ApplyCommand{Meta: liveBlockMeta(view, cloud)}
	code := a.Run([]string{"-no-color", "-policy-command=" + policyScript(t, liveDenies), outPath})
	out := done2(t)
	if code != 1 {
		t.Fatalf("exit %d, want 1 (not %d)\nstdout:\n%s\nstderr:\n%s", code, ExitApprovalRefused, out.Stdout(), out.Stderr())
	}
	if len(cloud.applied) != 0 {
		t.Fatalf("a denied live apply of a saved plan applied %v", cloud.applied)
	}
	if !strings.Contains(policyUnwrapped(out.Stderr()), policyDeniedSummary) {
		t.Errorf("no denial:\n%s", out.Stderr())
	}
}
