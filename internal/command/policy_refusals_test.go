// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/command/workdir"
	"github.com/intentius/choudoufu/internal/engine/forkport"
	"github.com/intentius/choudoufu/internal/engine/forkport/checkrules"
	"github.com/intentius/choudoufu/internal/engine/forkport/sensitive"
)

// GitHub issue #2480: the refusals of the policy flags in a joint run
// (internal/command/joint_cmd.go) and on the new runtime
// (policyRefusesNewRuntime).

// captureOSStderr runs fn with os.Stderr sent to a file, and returns what
// fn wrote there. The joint run writes its messages to os.Stderr itself.
func captureOSStderr(t *testing.T, fn func()) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = f
	func() {
		defer func() { os.Stderr = old }()
		fn()
	}()
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(f)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// policyFlagSets are the ways a run can carry a policy flag; each refuses.
var policyFlagSets = map[string][]string{
	"-policies":       {"-policies=policy"},
	"-policy-command": {"-policy-command=true"},
	"-policy-package": {"-policy-package=main"},
}

// A unit that would join a joint plan refuses the flags before any joint
// session is opened.
func TestPolicyRefusedInJointPlan(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	// A value other than on/off names the run itself: the unit is in a
	// joint run whatever its parent process is.
	t.Setenv(jointEnv, "policy-joint-run")
	unit := filepath.Join(t.TempDir(), "db")
	writeJointTestUnit(t, unit, map[string]string{}, map[string]string{})
	t.Chdir(unit)

	for name, flags := range policyFlagSets {
		t.Run(name, func(t *testing.T) {
			var code int
			var took bool
			stderr := captureOSStderr(t, func() {
				code, took = JointIntercept("plan", Meta{WorkingDir: workdir.NewDir(".")}, append([]string{"-input=false"}, flags...))
			})
			if !took || code != 1 {
				t.Fatalf("JointIntercept = (%d, %v), want (1, true): the flag was not refused\n%s", code, took, stderr)
			}
			if !strings.Contains(policyUnwrapped(stderr), "-policies and -policy-command are not available in a joint run") || !strings.Contains(policyUnwrapped(stderr), "plan this unit on its own") {
				t.Errorf("stderr:\n%s", stderr)
			}
		})
	}
	if entries, err := os.ReadDir(jointSessionsRoot()); err == nil {
		for _, e := range entries {
			t.Errorf("a refused unit opened a joint session: %s", e.Name())
		}
	}
}

// A unit that would not join (here, no live block) takes the ordinary path
// with the flag, which checks its plan.
func TestPolicyJointPlanNonJoiningUnitTakesTheOrdinaryPath(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv(jointEnv, "policy-joint-run")
	policyFixture(t)
	var code int
	var took bool
	stderr := captureOSStderr(t, func() {
		code, took = JointIntercept("plan", Meta{WorkingDir: workdir.NewDir(".")}, []string{"-input=false", "-policy-command=true"})
	})
	if took {
		t.Fatalf("JointIntercept took a unit with no live block (exit %d)\n%s", code, stderr)
	}
	if strings.Contains(policyUnwrapped(stderr), "joint run") {
		t.Errorf("stderr:\n%s", stderr)
	}
}

// "apply" of a joint run's plan file refuses the flags, whether or not the
// apply is itself inside the tool's run.
func TestPolicyRefusedApplyingJointPlanFile(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	body, err := json.Marshal(jointStub{Magic: 1, Session: "/gone", Unit: "db", Serial: 1, Units: []string{"db", "app"}, Run: "run-1", Tool: "terragrunt"})
	if err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(t.TempDir(), "tfplan")
	if err := os.WriteFile(stub, body, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{"off", "policy-joint-run"} {
		for name, flags := range policyFlagSets {
			t.Run(env+"/"+name, func(t *testing.T) {
				t.Setenv(jointEnv, env)
				var code int
				var took bool
				stderr := captureOSStderr(t, func() {
					code, took = JointIntercept("apply", Meta{}, append(append([]string{}, flags...), stub))
				})
				if !took || code != 1 {
					t.Fatalf("JointIntercept = (%d, %v), want (1, true)\n%s", code, took, stderr)
				}
				for _, want := range []string{"not available in a joint run", stub + " is the plan file of a joint run across db, app"} {
					if !strings.Contains(policyUnwrapped(stderr), want) {
						t.Errorf("stderr lacks %q:\n%s", want, stderr)
					}
				}
			})
		}
	}
}

// clearNewRuntimeSwitches empties the variables policyRefusesNewRuntime reads,
// so a test starts from the default: the new runtime off and every
// fork port on.
func clearNewRuntimeSwitches(t *testing.T) {
	t.Helper()
	for _, v := range []string{"TOFU_X_EXPERIMENTAL_RUNTIME", forkport.AllOff, forkport.Switch(checkrules.Name), forkport.Switch(sensitive.Name)} {
		t.Setenv(v, "")
	}
}

func TestPolicyRefusesNewRuntimeSwitches(t *testing.T) {
	cases := map[string]struct {
		env  map[string]string
		want string // "" when the flags are not refused
	}{
		"new runtime, ports on": {
			env: map[string]string{"TOFU_X_EXPERIMENTAL_RUNTIME": "1"},
		},
		"old runtime, ports switched off": {
			env: map[string]string{forkport.Switch(checkrules.Name): "1", forkport.Switch(sensitive.Name): "1", forkport.AllOff: "1"},
		},
		"checks port off": {
			env:  map[string]string{"TOFU_X_EXPERIMENTAL_RUNTIME": "1", forkport.Switch(checkrules.Name): "1"},
			want: "support for checks and conditions is switched off",
		},
		"sensitive port off": {
			env:  map[string]string{"TOFU_X_EXPERIMENTAL_RUNTIME": "1", forkport.Switch(sensitive.Name): "1"},
			want: "support for sensitive values is switched off",
		},
		"both ports off": {
			env:  map[string]string{"TOFU_X_EXPERIMENTAL_RUNTIME": "1", forkport.Switch(checkrules.Name): "1", forkport.Switch(sensitive.Name): "1"},
			want: "support for checks and conditions and sensitive values is switched off",
		},
		"every fork port off": {
			env:  map[string]string{"TOFU_X_EXPERIMENTAL_RUNTIME": "1", forkport.AllOff: "1"},
			want: "support for checks and conditions and sensitive values is switched off",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			clearNewRuntimeSwitches(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			diags := policyRefusesNewRuntime()
			if tc.want == "" {
				if len(diags) != 0 {
					t.Fatalf("refused: %s", diags.Err())
				}
				return
			}
			if !diags.HasErrors() {
				t.Fatal("not refused")
			}
			if got := diags[0].Description(); got.Summary != policyUnavailableSummary || !strings.Contains(got.Detail, tc.want) {
				t.Errorf("diagnostic %q: %s, want %q", got.Summary, got.Detail, tc.want)
			}
		})
	}
}

// Through plan: a switch that refuses stops the run before the plan and
// before any policy runs; with the switches unset the new runtime's plan
// is checked.
func TestPolicyNewRuntimeThroughPlan(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		td := policyFixture(t)
		clearNewRuntimeSwitches(t)
		t.Setenv("TOFU_X_EXPERIMENTAL_RUNTIME", "1")
		t.Setenv(forkport.Switch(sensitive.Name), "1")
		marker := filepath.Join(td, "ran")
		script := filepath.Join(td, "judge.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch "+marker+"\ncat >/dev/null\necho '{\"denials\":[],\"warnings\":[]}'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		meta, _, stderr, _ := policyMeta(t)
		if code := RunCommander(t, PlanCommander(), meta, []string{"-policy-command=" + script, "-out=" + filepath.Join(td, "p")}); code != 1 {
			t.Fatalf("exit %d, want 1\n%s", code, stderr(t))
		}
		if !strings.Contains(policyUnwrapped(stderr(t)), policyUnavailableSummary) || !strings.Contains(policyUnwrapped(stderr(t)), "TOFU_X_EXPERIMENTAL_RUNTIME is set") {
			t.Errorf("stderr:\n%s", stderr(t))
		}
		if _, err := os.Stat(marker); err == nil {
			t.Error("the policy command ran on a refused run")
		}
		if _, err := os.Stat(filepath.Join(td, "p")); !os.IsNotExist(err) {
			t.Error("a refused run left a plan file")
		}
	})
	t.Run("switches unset", func(t *testing.T) {
		td := policyFixture(t)
		clearNewRuntimeSwitches(t)
		t.Setenv("TOFU_X_EXPERIMENTAL_RUNTIME", "1")
		meta, _, stderr, _ := policyMeta(t)
		if code := RunCommander(t, PlanCommander(), meta, []string{"-policy-command=" + policyScript(t, policyDenies), "-out=" + filepath.Join(td, "p")}); code != 1 {
			t.Fatalf("exit %d, want 1\n%s", code, stderr(t))
		}
		if strings.Contains(policyUnwrapped(stderr(t)), policyUnavailableSummary) {
			t.Fatalf("refused with the switches unset:\n%s", stderr(t))
		}
		if !strings.Contains(policyUnwrapped(stderr(t)), "no-foo (test_instance.foo): test_instance.foo is not allowed") {
			t.Fatalf("the new runtime's plan was not checked:\n%s", stderr(t))
		}
	})
}
