// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/workdir"
	"github.com/intentius/choudoufu/internal/policy/policytest"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/zclconf/go-cty/cty"
)

// GitHub issue #2478: the policy flags on plan, apply and destroy, on stock
// roots. The command evaluator stands in for every evaluator here: it needs
// only a shell, and what the guard does with a verdict does not depend on
// which evaluator gave it.

// policyScript writes a -policy-command that reads the plan on stdin and
// denies when the plan's JSON contains match, and returns the command line.
func policyScript(t *testing.T, match string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the policy commands here are POSIX shell scripts")
	}
	p := filepath.Join(t.TempDir(), "judge.sh")
	body := `#!/bin/sh
plan=$(cat)
case "$plan" in
  *'` + match + `'*) echo '{"denials":[{"rule":"no-foo","resource":"test_instance.foo","message":"test_instance.foo is not allowed"}],"warnings":[]}' ;;
  *) echo '{"denials":[],"warnings":[{"rule":"note","resource":"","message":"checked"}]}' ;;
esac
`
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// A policy that matches "test_instance.foo" denies every plan of the apply
// fixture; one that matches "no-such-thing" passes every plan.
const (
	policyDenies = `"address":"test_instance.foo"`
	policyPasses = "no-such-thing"
)

func policyMeta(t *testing.T) (Meta, func(*testing.T) string, func(*testing.T) string, *bool) {
	t.Helper()
	p := applyFixtureProvider()
	view, done := testView(t)
	var out, errOut string
	finished := false
	finish := func(t *testing.T) {
		if !finished {
			o := done(t)
			out, errOut = o.Stdout(), o.Stderr()
			finished = true
		}
	}
	meta := Meta{
		WorkingDir:       workdir.NewDir("."),
		testingOverrides: metaOverridesForProvider(p),
		View:             view,
	}
	return meta, func(t *testing.T) string { finish(t); return out }, func(t *testing.T) string { finish(t); return errOut }, &p.ApplyResourceChangeCalled
}

// policyANSI matches a colour sequence: a colour view puts one on each side
// of the box drawing, between the words of a folded message.
var policyANSI = regexp.MustCompile("\x1b\\[[0-9;]*m")

// policyUnwrapped is a rendered diagnostic as one line: the box drawing is
// gone and every run of space is one space. The renderer folds a message at
// a width, and where it folds depends on the length of the temp directory's
// name, which differs from one machine to the next (#2493's CI run).
func policyUnwrapped(rendered string) string {
	rendered = policyANSI.ReplaceAllString(rendered, "")
	rendered = strings.NewReplacer("│", " ", "╷", " ", "╵", " ").Replace(rendered)
	return strings.Join(strings.Fields(rendered), " ")
}

func policyFixture(t *testing.T) string {
	td := t.TempDir()
	testCopyDir(t, testFixturePath("apply"), td)
	t.Chdir(td)
	return td
}

func TestPolicyPlanDeniedLeavesNoPlanFile(t *testing.T) {
	td := policyFixture(t)
	outPath := filepath.Join(td, "p")
	// An older plan file at the path must not survive either: an apply
	// could still take it.
	if err := os.WriteFile(outPath, []byte("an older plan"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, stdout, stderr, _ := policyMeta(t)
	code := RunCommander(t, PlanCommander(), meta, []string{"-policy-command=" + policyScript(t, policyDenies), "-out=" + outPath, "-detailed-exitcode"})
	if code != 1 {
		t.Fatalf("exit %d, want 1 (with -detailed-exitcode too)\n%s\n%s", code, stdout(t), stderr(t))
	}
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Fatalf("a denied plan left a plan file at %s (%v)", outPath, err)
	}
	if !strings.Contains(stdout(t), "test_instance.foo") || !strings.Contains(stdout(t), "will be created") {
		t.Errorf("a denied plan must still be rendered:\n%s", stdout(t))
	}
	if !strings.Contains(policyUnwrapped(stdout(t)+stderr(t)), policyExperimentalSummary) {
		t.Error("no experimental warning")
	}
	if !strings.Contains(policyUnwrapped(stderr(t)), policyDeniedSummary) || !strings.Contains(policyUnwrapped(stderr(t)), "no-foo (test_instance.foo): test_instance.foo is not allowed") {
		t.Errorf("denial not reported:\n%s", stderr(t))
	}
	if strings.Contains(stdout(t), "choudoufu apply") {
		t.Errorf("a refused plan printed the next-step hint:\n%s", stdout(t))
	}
}

func TestPolicyPassingPlanAndApply(t *testing.T) {
	td := policyFixture(t)
	outPath := filepath.Join(td, "p")
	cmd := policyScript(t, policyPasses)

	meta, stdout, stderr, _ := policyMeta(t)
	if code := RunCommander(t, PlanCommander(), meta, []string{"-policy-command=" + cmd, "-out=" + outPath, "-detailed-exitcode"}); code != 2 {
		t.Fatalf("plan exit %d, want 2\n%s", code, stderr(t))
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("a passing plan wrote no plan file: %v", err)
	}
	if !strings.Contains(stdout(t), policyWarningSummary) || !strings.Contains(stdout(t), "note: checked") {
		t.Errorf("warning not shown:\n%s", stdout(t))
	}

	meta, _, stderr, applied := policyMeta(t)
	statePath := filepath.Join(td, "out.tfstate")
	if code := RunCommander(t, ApplyCommander(), meta, []string{"-policy-command=" + cmd, "-state-out=" + statePath, outPath}); code != 0 {
		t.Fatalf("apply exit %d\n%s", code, stderr(t))
	}
	if !*applied {
		t.Fatal("a passing apply applied nothing")
	}
}

func TestPolicyApplySavedPlanDenied(t *testing.T) {
	td := policyFixture(t)
	outPath := filepath.Join(td, "p")

	// The plan file is made without a policy flag...
	meta, _, stderr, _ := policyMeta(t)
	if code := RunCommander(t, PlanCommander(), meta, []string{"-out=" + outPath}); code != 0 {
		t.Fatalf("plan exit %d\n%s", code, stderr(t))
	}
	// ...and applied with one that denies it.
	meta, _, stderr, applied := policyMeta(t)
	statePath := filepath.Join(td, "out.tfstate")
	code := RunCommander(t, ApplyCommander(), meta, []string{"-policy-command=" + policyScript(t, policyDenies), "-state-out=" + statePath, outPath})
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, stderr(t))
	}
	if *applied {
		t.Fatal("a denied saved plan was applied")
	}
	if !strings.Contains(policyUnwrapped(stderr(t)), policyDeniedSummary) {
		t.Errorf("denial not reported:\n%s", stderr(t))
	}
}

func TestPolicyAutoApproveDenied(t *testing.T) {
	td := policyFixture(t)
	meta, _, stderr, applied := policyMeta(t)
	code := RunCommander(t, ApplyCommander(), meta, []string{"-auto-approve", "-policy-command=" + policyScript(t, policyDenies), "-state=" + filepath.Join(td, "s.tfstate")})
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, stderr(t))
	}
	if *applied {
		t.Fatal("-auto-approve applied a denied plan")
	}
}

func TestPolicyDestroyDenied(t *testing.T) {
	policyFixture(t)
	state := states.BuildState(func(s *states.SyncState) {
		s.SetResourceInstanceCurrent(
			addrs.Resource{Mode: addrs.ManagedResourceMode, Type: "test_instance", Name: "foo"}.Instance(addrs.NoKey).Absolute(addrs.RootModuleInstance),
			&states.ResourceInstanceObjectSrc{AttrsJSON: []byte(`{"id":"bar","ami":"bar"}`), Status: states.ObjectReady},
			addrs.AbsProviderConfig{Provider: addrs.NewDefaultProvider("test"), Module: addrs.RootModule},
			addrs.NoKey,
		)
	})
	statePath := testStateFile(t, state)
	meta, _, stderr, applied := policyMeta(t)
	code := RunCommander(t, DestroyCommander(), meta, []string{"-auto-approve", "-policy-command=" + policyScript(t, `"delete"`), "-state=" + statePath})
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, stderr(t))
	}
	if *applied {
		t.Fatal("a denied destroy destroyed something")
	}
	if got := testStateRead(t, statePath); got.Empty() {
		t.Fatal("the state lost the instance")
	}
}

func TestPolicyRefreshOnlyChecked(t *testing.T) {
	policyFixture(t)
	meta, _, stderr, _ := policyMeta(t)
	// A refresh-only plan has no resource changes, so it is judged on its
	// mode: the script denies on the plan's configuration, which every plan
	// carries.
	code := RunCommander(t, PlanCommander(), meta, []string{"-refresh-only", "-policy-command=" + policyScript(t, `"configuration"`)})
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, stderr(t))
	}
}

func TestPolicyFailsClosed(t *testing.T) {
	cases := map[string]struct {
		args func(td string) []string
		want string
	}{
		"missing directory": {
			args: func(td string) []string { return []string{"-policies=" + filepath.Join(td, "nope")} },
			want: "does not exist",
		},
		"no policy files": {
			args: func(td string) []string {
				dir := filepath.Join(td, "policy")
				_ = os.MkdirAll(dir, 0o755)
				_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("x"), 0o644)
				return []string{"-policies=" + dir}
			},
			want: "holds no policy files",
		},
		"a symlink inside the directory (#2485)": {
			args: func(td string) []string {
				dir := filepath.Join(td, "policy")
				_ = os.MkdirAll(filepath.Join(td, "shared"), 0o755)
				_ = os.WriteFile(filepath.Join(td, "shared", "deny.rego"), []byte("x"), 0o644)
				_ = os.MkdirAll(dir, 0o755)
				_ = os.WriteFile(filepath.Join(dir, "main.policy.hcl"), []byte("x"), 0o644)
				_ = os.Symlink(filepath.Join(td, "shared"), filepath.Join(dir, "shared"))
				return []string{"-policies=" + dir}
			},
			want: "shared is a symlink",
		},
		"a policy suffix in another case (#2485)": {
			args: func(td string) []string {
				dir := filepath.Join(td, "policy")
				_ = os.MkdirAll(dir, 0o755)
				_ = os.WriteFile(filepath.Join(dir, "main.policy.hcl"), []byte("x"), 0o644)
				_ = os.WriteFile(filepath.Join(dir, "extra.Rego"), []byte("x"), 0o644)
				return []string{"-policies=" + dir}
			},
			want: "extra.Rego ends in .rego in another case",
		},
		"command crashes": {
			args: func(td string) []string {
				p := filepath.Join(td, "crash.sh")
				_ = os.WriteFile(p, []byte("#!/bin/sh\ncat >/dev/null\nexit 7\n"), 0o755)
				return []string{"-policy-command=" + p}
			},
			want: "failed with exit status 7",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("POSIX shell")
			}
			td := policyFixture(t)
			outPath := filepath.Join(td, "p")
			meta, _, stderr, _ := policyMeta(t)
			code := RunCommander(t, PlanCommander(), meta, append(tc.args(td), "-out="+outPath))
			if code != 1 {
				t.Fatalf("exit %d, want 1\n%s", code, stderr(t))
			}
			if !strings.Contains(policyUnwrapped(stderr(t)), tc.want) {
				t.Fatalf("stderr does not say %q:\n%s", tc.want, stderr(t))
			}
			if _, err := os.Stat(outPath); !os.IsNotExist(err) {
				t.Fatal("a refused plan left a plan file")
			}
		})
	}
}

func TestPolicyErroredPlanNotEvaluated(t *testing.T) {
	td := policyFixture(t)
	marker := filepath.Join(td, "ran")
	script := filepath.Join(td, "judge.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch "+marker+"\necho '{\"denials\":[],\"warnings\":[]}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := applyFixtureProvider()
	p.PlanResourceChangeFn = func(req providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
		var resp providers.PlanResourceChangeResponse
		resp.Diagnostics = resp.Diagnostics.Append(errors.New("the provider cannot plan this"))
		return resp
	}
	view, done := testView(t)
	meta := Meta{WorkingDir: workdir.NewDir("."), testingOverrides: metaOverridesForProvider(p), View: view}
	code := RunCommander(t, PlanCommander(), meta, []string{"-policy-command=" + script})
	output := done(t)
	if code != 1 || !strings.Contains(policyUnwrapped(output.Stderr()), "the provider cannot plan this") {
		t.Fatalf("exit %d\n%s", code, output.Stderr())
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a plan that errored was evaluated")
	}
}

func TestPolicyRedactsSensitiveValues(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell")
	}
	td := t.TempDir()
	t.Chdir(td)
	cfg := `
variable "secret" {
  type      = string
  sensitive = true
  default   = "hunter2-very-secret"
}
resource "test_instance" "foo" {
  ami = var.secret
}
`
	if err := os.WriteFile(filepath.Join(td, "main.tf"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(td, "judge.sh")
	// The command quotes the sensitive value back in its message.
	body := "#!/bin/sh\nv=$(sed -n 's/.*\"ami\":\"\\([^\"]*\\)\".*/\\1/p' | head -n 1)\necho \"{\\\"denials\\\":[{\\\"rule\\\":\\\"r\\\",\\\"resource\\\":\\\"test_instance.foo\\\",\\\"message\\\":\\\"ami is $v\\\"}],\\\"warnings\\\":[]}\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	meta, stdout, stderr, _ := policyMeta(t)
	if code := RunCommander(t, PlanCommander(), meta, []string{"-policy-command=" + script}); code != 1 {
		t.Fatalf("exit %d\n%s\n%s", code, stdout(t), stderr(t))
	}
	if strings.Contains(policyUnwrapped(stdout(t)+stderr(t)), "hunter2") {
		t.Fatalf("a sensitive value reached the output:\n%s\n%s", stdout(t), stderr(t))
	}
	if !strings.Contains(policyUnwrapped(stderr(t)), "ami is (sensitive value)") {
		t.Fatalf("the message was not redacted as expected:\n%s", stderr(t))
	}
}

func TestPolicyRefusedElsewhere(t *testing.T) {
	policyFixture(t)
	meta, _, stderr, _ := policyMeta(t)
	if code := RunCommander(t, LivePlanCommander(), meta, []string{"-policy-command=true", "-estate=x"}); code != 1 {
		t.Fatalf("live-plan accepted the flag: exit %d\n%s", code, stderr(t))
	}
	if !strings.Contains(policyUnwrapped(stderr(t)), "not available on live-plan") {
		t.Errorf("stderr:\n%s", stderr(t))
	}
	meta, _, stderr, _ = policyMeta(t)
	// Any other command does not define the flags, and refuses them as it
	// refuses any unknown flag.
	if code := RunCommander(t, RefreshCommander(), meta, []string{"-policies=."}); code == 0 || !strings.Contains(policyUnwrapped(stderr(t)), "flag provided but not defined: -policies") {
		t.Fatalf("refresh accepted -policies: exit %d\n%s", code, stderr(t))
	}
}

func TestPolicyHCLDeniesThroughTheFlag(t *testing.T) {
	td := policyFixture(t)
	dir := filepath.Join(td, "policy")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pol := `
policy {
  required_providers {
    test = {
      source = "hashicorp/test"
    }
  }
}

resource_policy "test_instance" "ami" {
  enforcement_level = "mandatory"
  enforce {
    condition     = attrs.ami == "approved"
    error_message = "test_instance must use the approved AMI."
  }
}
`
	if err := os.WriteFile(filepath.Join(dir, "ami.policy.hcl"), []byte(pol), 0o644); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(td, "p")
	meta, _, stderr, _ := policyMeta(t)
	if code := RunCommander(t, PlanCommander(), meta, []string{"-policies=" + dir, "-out=" + outPath}); code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, stderr(t))
	}
	if !strings.Contains(policyUnwrapped(stderr(t)), "test_instance must use the approved AMI.") {
		t.Fatalf("denial not reported:\n%s", stderr(t))
	}
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Fatal("a denied plan left a plan file")
	}
}

func TestPolicyRegoDeniesThroughTheFlag(t *testing.T) {
	policytest.NeedOPA(t)
	td := policyFixture(t)
	dir := filepath.Join(td, "policy")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pol := `package main

deny contains {"msg": "only approved AMIs", "resource": rc.address} if {
	some rc in input.resource_changes
	rc.type == "test_instance"
	rc.change.after.ami != "approved"
}
`
	if err := os.WriteFile(filepath.Join(dir, "ami.rego"), []byte(pol), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, _, stderr, applied := policyMeta(t)
	if code := RunCommander(t, ApplyCommander(), meta, []string{"-auto-approve", "-policies=" + dir, "-state=" + filepath.Join(td, "s.tfstate")}); code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, stderr(t))
	}
	if *applied {
		t.Fatal("a denied apply applied")
	}
	if !strings.Contains(policyUnwrapped(stderr(t)), "deny (test_instance.foo): only approved AMIs") {
		t.Fatalf("denial not reported:\n%s", stderr(t))
	}
}

// GitHub issue #2489: a plan the policy check refuses, by a denial or
// because a policy could not run, writes no -generate-config-out file. A
// plan it passes writes it as before.
func TestPolicyRefusedPlanWritesNoGeneratedConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell")
	}
	for name, tc := range map[string]struct {
		script string
		code   int
		want   string
	}{
		"denied": {
			script: `cat >/dev/null; echo '{"denials":[{"rule":"r","resource":"","message":"no imports"}],"warnings":[]}'`,
			code:   1,
			want:   "no imports",
		},
		"a policy that cannot run": {
			script: `cat >/dev/null; exit 5`,
			code:   1,
			want:   "failed with exit status 5",
		},
		"passed": {
			script: `cat >/dev/null; echo '{"denials":[],"warnings":[]}'`,
			code:   0,
		},
	} {
		t.Run(name, func(t *testing.T) {
			td := t.TempDir()
			testCopyDir(t, testFixturePath("plan-import-config-gen"), td)
			t.Chdir(td)
			judge := filepath.Join(td, "judge.sh")
			if err := os.WriteFile(judge, []byte("#!/bin/sh\n"+tc.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			genPath := filepath.Join(td, "generated.tf")

			p := planFixtureProvider()
			p.ImportResourceStateResponse = &providers.ImportResourceStateResponse{
				ImportedResources: []providers.ImportedResource{{
					TypeName: "test_instance",
					State:    cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("bar")}),
				}},
			}
			view, done := testView(t)
			meta := Meta{WorkingDir: workdir.NewDir("."), testingOverrides: metaOverridesForProvider(p), View: view}
			code := RunCommander(t, PlanCommander(), meta, []string{"-generate-config-out", genPath, "-policy-command=" + judge})
			output := done(t)
			if code != tc.code {
				t.Fatalf("exit %d, want %d\n%s\n%s", code, tc.code, output.Stdout(), output.Stderr())
			}
			_, err := os.Stat(genPath)
			if tc.code == 0 {
				if err != nil {
					t.Fatalf("a passing plan wrote no generated configuration: %v", err)
				}
				testFileEquals(t, genPath, filepath.Join(td, "generated.tf.expected"))
				return
			}
			if !os.IsNotExist(err) {
				t.Fatalf("a refused plan wrote %s (%v)", genPath, err)
			}
			if !strings.Contains(policyUnwrapped(output.Stderr()), tc.want) {
				t.Errorf("stderr does not say %q:\n%s", tc.want, output.Stderr())
			}
		})
	}
}
