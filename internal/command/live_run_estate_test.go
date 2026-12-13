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

// -estate on plan and apply names the estate of a live root whose live
// configuration declares none: one directory run as several instances, each
// under its own name (live_run_estate.go).

// unnamedEstateFixture is the live-block fixture with its estate argument
// taken out, so its live block declares no estate. extra, when non-empty,
// replaces the bucket's block, for the tags case.
//
// The copy sits directly in t.TempDir(), whose base name ("001") derives no
// estate (configs.EstateFromRootPath needs a leading letter), so a plan
// with no -estate here names none at all.
func unnamedEstateFixture(t *testing.T, bucketBlock string) string {
	t.Helper()
	return unnamedEstateFixtureIn(t, t.TempDir(), bucketBlock)
}

// unnamedEstateFixtureIn is [unnamedEstateFixture] copied into td, for a
// test that wants the root's directory name to derive its estate.
func unnamedEstateFixtureIn(t *testing.T, td, bucketBlock string) string {
	t.Helper()
	testCopyDir(t, testFixturePath("live-block"), td)
	path := filepath.Join(td, "main.tf")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the copied fixture: %s", err)
	}
	out := strings.Replace(string(src), `estate = "live-unit"`, ``, 1)
	if out == string(src) {
		t.Fatalf("the fixture no longer names estate live-unit; this test's rewrite is stale")
	}
	if bucketBlock != "" {
		const bucket = "resource \"aws_s3_bucket\" \"data\" {\n  bucket = \"tofu-live-unit-data\"\n}"
		replaced := strings.Replace(out, bucket, bucketBlock, 1)
		if replaced == out {
			t.Fatalf("the fixture's bucket block changed; this test's rewrite is stale")
		}
		out = replaced
	}
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatalf("rewriting the copied fixture: %s", err)
	}
	return td
}

func runPlan(t *testing.T, cloud *liveTestCloud, args ...string) (int, string, string) {
	t.Helper()
	c, done := newLiveBlockPlanCommand(t, cloud)
	code := c.Run(append([]string{"-no-color"}, args...))
	out := done(t)
	return code, out.Stdout(), out.Stderr()
}

func runApply(t *testing.T, cloud *liveTestCloud, args ...string) (int, string) {
	t.Helper()
	view, done := testView(t)
	c := &ApplyCommand{Meta: liveBlockMeta(view, cloud)}
	code := c.Run(append([]string{"-no-color"}, args...))
	out := done(t)
	return code, out.Stdout() + out.Stderr()
}

// TestRunEstate_planNamesAnUndeclaredEstate: the live block declares no
// estate, and -estate names the one the live resources are marked with, so
// discovery finds the marker-identified VPC and the plan is empty. The
// Records line says where the name came from.
func TestRunEstate_planNamesAnUndeclaredEstate(t *testing.T) {
	t.Chdir(unnamedEstateFixture(t, ""))
	cloud := liveBlockCloud()

	code, stdout, stderr := runPlan(t, cloud, "-estate=live-unit")
	if code != 0 {
		t.Fatalf("exit code %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "No changes.") {
		t.Errorf("plan is not empty: the estate -estate named did not reach discovery\n%s", stdout)
	}
	if !cloud.imported("aws_vpc", "vpc-owned") {
		t.Errorf("the VPC marked for live-unit was never read; imports were %v", cloud.imports)
	}
	if !strings.Contains(stderr, `estate "live-unit" (from -estate)`) {
		t.Errorf("the Records line does not name the estate from -estate:\n%s", stderr)
	}
}

// TestRunEstate_livePlanAliasAccepts: live-plan under such a live block is
// the plan command, and takes -estate the same way.
func TestRunEstate_livePlanAliasAccepts(t *testing.T) {
	t.Chdir(unnamedEstateFixture(t, ""))
	cloud := liveBlockCloud()
	view, done := testView(t)
	c := &LivePlanCommand{Meta: liveBlockMeta(view, cloud)}

	code := c.Run([]string{"-no-color", "-estate=live-unit"})
	out := done(t)
	if code != 0 {
		t.Fatalf("exit code %d, want 0\nstdout:\n%s\nstderr:\n%s", code, out.Stdout(), out.Stderr())
	}
	if !strings.Contains(out.Stdout()+out.Stderr(), "No changes.") {
		t.Errorf("plan is not empty:\n%s", out.Stdout())
	}
}

// TestRunEstate_applyStampsTheNamedEstate: two instances of one directory
// stamp their own names. Each apply creates both resources in an empty
// account and marks them with the estate its -estate named.
func TestRunEstate_applyStampsTheNamedEstate(t *testing.T) {
	for _, estate := range []string{"web-blue", "web-green"} {
		t.Run(estate, func(t *testing.T) {
			t.Chdir(unnamedEstateFixture(t, ""))
			cloud := newLiveTestCloud()

			code, output := runApply(t, cloud, "-auto-approve", "-estate="+estate)
			if code != 0 {
				t.Fatalf("exit code %d, want 0\n%s", code, output)
			}
			for _, addr := range []string{"aws_s3_bucket.data", "aws_vpc.main"} {
				tags := cloud.applied[addr]
				if tags == nil {
					t.Fatalf("%s was never applied; applied: %v", addr, cloud.applied)
				}
				if got := tags["tofu-estate"]; got != estate {
					t.Errorf("%s was created with tofu-estate %q, want %q", addr, got, estate)
				}
			}
		})
	}
}

// TestRunEstate_declaredEstateKeepsItsName: a configuration that declares
// its estate accepts the same name and refuses another, on plan, apply and
// live-plan.
func TestRunEstate_declaredEstateKeepsItsName(t *testing.T) {
	t.Run("plan, same name", func(t *testing.T) {
		t.Chdir(approvalFixture(t, ""))
		code, stdout, stderr := runPlan(t, liveBlockCloud(), "-estate=live-unit")
		if code != 0 {
			t.Fatalf("exit code %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
		}
		if !strings.Contains(stdout, "No changes.") {
			t.Errorf("plan is not empty:\n%s", stdout)
		}
	})
	t.Run("plan, another name", func(t *testing.T) {
		t.Chdir(approvalFixture(t, ""))
		code, stdout, stderr := runPlan(t, liveBlockCloud(), "-estate=somewhere-else")
		if code != 1 {
			t.Fatalf("exit code %d, want 1\nstdout:\n%s", code, stdout)
		}
		if !strings.Contains(stderr, summaryRunEstateConflict) {
			t.Errorf("wrong diagnostic:\n%s", stderr)
		}
	})
	t.Run("apply, another name", func(t *testing.T) {
		t.Chdir(approvalFixture(t, ""))
		cloud := newLiveTestCloud()
		code, output := runApply(t, cloud, "-auto-approve", "-estate=somewhere-else")
		if code != 1 {
			t.Fatalf("exit code %d, want 1\n%s", code, output)
		}
		if !strings.Contains(output, summaryRunEstateConflict) {
			t.Errorf("wrong diagnostic:\n%s", output)
		}
		if len(cloud.applied) != 0 {
			t.Errorf("a refused apply wrote to the cloud: %v", cloud.applied)
		}
	})
}

// TestRunEstate_stampedTagsDeclareTheEstate: a configuration that stamps its
// own tofu-estate tag declares its estate as surely as the live block does,
// so -estate naming another is refused.
func TestRunEstate_stampedTagsDeclareTheEstate(t *testing.T) {
	t.Chdir(unnamedEstateFixture(t, "resource \"aws_s3_bucket\" \"data\" {\n  bucket = \"tofu-live-unit-data\"\n  tags = {\n    \"tofu-estate\" = \"live-unit\"\n  }\n}"))
	code, stdout, stderr := runPlan(t, liveBlockCloud(), "-estate=somewhere-else")
	if code == 0 {
		t.Fatalf("exit code 0, want failure\nstdout:\n%s", stdout)
	}
	if !strings.Contains(stderr, summaryRunEstateConflict) {
		t.Errorf("wrong diagnostic:\n%s", stderr)
	}
}

// TestRunEstate_needsALiveBlock: plain plan on a configuration with no live
// block refuses -estate by name; live-plan's own -estate covers that case.
func TestRunEstate_needsALiveBlock(t *testing.T) {
	td := t.TempDir()
	testCopyDir(t, testFixturePath("live-plan"), td)
	t.Chdir(td)

	code, stdout, stderr := runPlan(t, newLiveTestCloud(), "-estate=live-unit")
	if code != 1 {
		t.Fatalf("exit code %d, want 1\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "-estate needs a live block") {
		t.Errorf("wrong diagnostic:\n%s", stderr)
	}
}

// TestRunEstate_savedPlanCarriesItsEstate: a plan saved under -estate
// applies under that name with no flag, the same flag is accepted, and
// another name is refused as a plan for another estate. A plan saved with
// no -estate is refused by an apply that names one.
func TestRunEstate_savedPlanCarriesItsEstate(t *testing.T) {
	plan := func(t *testing.T, dir string, cloud *liveTestCloud, args ...string) {
		t.Helper()
		t.Chdir(dir)
		code, stdout, stderr := runPlan(t, cloud, args...)
		if code != 0 {
			t.Fatalf("plan exit code %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
		}
	}

	t.Run("no flag on apply", func(t *testing.T) {
		dir := unnamedEstateFixture(t, "")
		cloud := newLiveTestCloud()
		plan(t, dir, cloud, "-estate=web-blue", "-out=blue.tfplan")

		code, output := runApply(t, cloud, "blue.tfplan")
		if code != 0 {
			t.Fatalf("apply exit code %d, want 0\n%s", code, output)
		}
		for _, addr := range []string{"aws_s3_bucket.data", "aws_vpc.main"} {
			if got := cloud.applied[addr]["tofu-estate"]; got != "web-blue" {
				t.Errorf("%s was created with tofu-estate %q, want the saved plan's web-blue", addr, got)
			}
		}
	})

	t.Run("same flag on apply", func(t *testing.T) {
		dir := unnamedEstateFixture(t, "")
		cloud := newLiveTestCloud()
		plan(t, dir, cloud, "-estate=web-blue", "-out=blue.tfplan")

		code, output := runApply(t, cloud, "-estate=web-blue", "blue.tfplan")
		if code != 0 {
			t.Fatalf("apply exit code %d, want 0\n%s", code, output)
		}
	})

	t.Run("another flag on apply", func(t *testing.T) {
		dir := unnamedEstateFixture(t, "")
		cloud := newLiveTestCloud()
		plan(t, dir, cloud, "-estate=web-blue", "-out=blue.tfplan")

		code, output := runApply(t, cloud, "-estate=web-green", "blue.tfplan")
		if code != ExitApprovalRefused {
			t.Fatalf("apply exit code %d, want %d\n%s", code, ExitApprovalRefused, output)
		}
		if !strings.Contains(output, summaryApprovalWrongEstate) {
			t.Errorf("wrong diagnostic:\n%s", output)
		}
		if len(cloud.applied) != 0 {
			t.Errorf("a refused apply wrote to the cloud: %v", cloud.applied)
		}
	})

	t.Run("plan without the flag, apply with it", func(t *testing.T) {
		// With no -estate the plan derives its estate from the root's
		// directory name (web-root), as a root with no declared estate
		// does; the saved plan records no -estate name of its own.
		dir := unnamedEstateFixtureIn(t, filepath.Join(t.TempDir(), "web-root"), "")
		cloud := newLiveTestCloud()
		plan(t, dir, cloud, "-out=derived.tfplan")

		code, output := runApply(t, cloud, "-estate=web-green", "derived.tfplan")
		if code != ExitApprovalRefused {
			t.Fatalf("apply exit code %d, want %d\n%s", code, ExitApprovalRefused, output)
		}
		if !strings.Contains(output, summaryApprovalWrongEstate) {
			t.Errorf("wrong diagnostic:\n%s", output)
		}
		if len(cloud.applied) != 0 {
			t.Errorf("a refused apply wrote to the cloud: %v", cloud.applied)
		}
	})
}

// TestRunEstate_liveGraph: live-graph's -estate follows the same rule. On a
// root whose sidecar declares no estate it names the graph's estate; on one
// that declares another it is refused.
func TestRunEstate_liveGraph(t *testing.T) {
	t.Run("declares none", func(t *testing.T) {
		dir := lgCopy(t, lgSmall, map[string]string{"estate.chdf.hcl": "# no estate: each instance names its own\n"})
		code, stdout, stderr := lgRun(t, nil, "-json", "-estate=web-blue", dir)
		if code != 0 {
			t.Fatalf("exit %d\n%s", code, stderr)
		}
		if got := lgDecode(t, stdout).Meta.EngineGraph.Scope.Estate; got != "web-blue" {
			t.Errorf("graph scope estate %q, want web-blue", got)
		}
	})
	t.Run("declares another", func(t *testing.T) {
		dir := lgCopy(t, lgSmall, nil)
		code, stdout, stderr := lgRun(t, nil, "-json", "-estate=web-blue", dir)
		if code == 0 || stdout != "" || !strings.Contains(stderr, summaryRunEstateConflict) {
			t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
		}
	})
	t.Run("declares the same", func(t *testing.T) {
		dir := lgCopy(t, lgSmall, nil)
		code, _, stderr := lgRun(t, nil, "-json", "-estate=web", dir)
		if code != 0 {
			t.Errorf("exit %d\n%s", code, stderr)
		}
	})
}
