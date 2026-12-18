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
	"github.com/intentius/choudoufu/internal/policy/policytest"
)

// GitHub issue #2479: -policy-package names the Rego package -policies
// reads, main when absent.

// writePolicyFile writes body to name under dir, creating dir.
func writePolicyFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPolicyPackageReadsTheNamedPackage(t *testing.T) {
	policytest.NeedOPA(t)
	td := policyFixture(t)
	dir := filepath.Join(td, "policy")
	writePolicyFile(t, dir, "ami.rego", `package terraform.policies

deny contains {"msg": "only approved AMIs", "resource": rc.address} if {
	some rc in input.resource_changes
	rc.type == "test_instance"
	rc.change.after.ami != "approved"
}
`)
	outPath := filepath.Join(td, "p")

	// Without the flag, package main has no rule and the directory is
	// refused; the refusal says how to name the package.
	meta, _, stderr, _ := policyMeta(t)
	if code := RunCommander(t, PlanCommander(), meta, []string{"-policies=" + dir, "-out=" + outPath}); code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, stderr(t))
	}
	for _, want := range []string{"package main in the policy directory has no deny", "Packages found: terraform.policies", "-policy-package=terraform.policies"} {
		if !strings.Contains(policyUnwrapped(stderr(t)), want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr(t))
		}
	}

	meta, _, stderr, _ = policyMeta(t)
	if code := RunCommander(t, PlanCommander(), meta, []string{"-policies=" + dir, "-policy-package=terraform.policies", "-out=" + outPath}); code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, stderr(t))
	}
	if !strings.Contains(policyUnwrapped(stderr(t)), "deny (test_instance.foo): only approved AMIs") {
		t.Fatalf("denial not reported:\n%s", stderr(t))
	}
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Fatal("a denied plan left a plan file")
	}
}

func TestPolicyPackageRefusals(t *testing.T) {
	cases := map[string]struct {
		args func(td string) []string
		want string
	}{
		"without -policies": {
			args: func(td string) []string {
				return []string{"-policy-package=terraform.policies", "-policy-command=" + policyScript(t, policyPasses)}
			},
			want: "-policies was not given",
		},
		"alone": {
			args: func(td string) []string { return []string{"-policy-package=terraform.policies"} },
			want: "-policies was not given",
		},
		"not a package name": {
			args: func(td string) []string {
				dir := filepath.Join(td, "policy")
				writePolicyFile(t, dir, "a.rego", "package main\ndeny contains \"x\" if true\n")
				return []string{"-policies=" + dir, "-policy-package=terraform/policies"}
			},
			want: "-policy-package=terraform/policies is not a Rego package name",
		},
		"with the data. prefix": {
			args: func(td string) []string {
				dir := filepath.Join(td, "policy")
				writePolicyFile(t, dir, "a.rego", "package main\ndeny contains \"x\" if true\n")
				return []string{"-policies=" + dir, "-policy-package=data.main"}
			},
			want: "without the data. prefix",
		},
		"no Rego files to read it from": {
			args: func(td string) []string {
				dir := filepath.Join(td, "policy")
				writePolicyFile(t, dir, "a.policy.hcl", "policy {}\n")
				return []string{"-policies=" + dir, "-policy-package=terraform.policies"}
			},
			want: "holds no *.rego files",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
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

// -policy-package is refused wherever the other two flags are.
func TestPolicyPackageRefusedElsewhere(t *testing.T) {
	policyFixture(t)
	meta, _, stderr, _ := policyMeta(t)
	if code := RunCommander(t, LivePlanCommander(), meta, []string{"-policy-package=main", "-estate=x"}); code != 1 || !strings.Contains(policyUnwrapped(stderr(t)), "not available on live-plan") {
		t.Fatalf("live-plan accepted -policy-package: exit %d\n%s", code, stderr(t))
	}
	meta, _, stderr, _ = policyMeta(t)
	if code := RunCommander(t, RefreshCommander(), meta, []string{"-policy-package=main"}); code == 0 || !strings.Contains(policyUnwrapped(stderr(t)), "flag provided but not defined: -policy-package") {
		t.Fatalf("refresh accepted -policy-package: exit %d\n%s", code, stderr(t))
	}
}

// GitHub issue #2490: a Rego policy that calls a builtin choudoufu removes
// is refused before the plan is made: the provider is never asked to plan
// and nothing is rendered.
func TestPolicyRegoRemovedBuiltinRefusedBeforePlan(t *testing.T) {
	policytest.NeedOPA(t)
	for name, body := range map[string]string{
		"http.send":         "package main\ndeny contains r.body if { r := http.send({\"method\": \"GET\", \"url\": \"http://127.0.0.1:1\"}) }\n",
		"json.match_schema": "package main\ndeny contains \"s\" if { json.match_schema({}, {\"type\": \"object\"})[0] }\n",
	} {
		t.Run(name, func(t *testing.T) {
			td := policyFixture(t)
			dir := filepath.Join(td, "policy")
			writePolicyFile(t, dir, "a.rego", body)
			outPath := filepath.Join(td, "p")
			p := applyFixtureProvider()
			view, done := testView(t)
			meta := Meta{
				WorkingDir:       workdir.NewDir("."),
				testingOverrides: metaOverridesForProvider(p),
				View:             view,
			}
			code := RunCommander(t, PlanCommander(), meta, []string{"-policies=" + dir, "-out=" + outPath})
			o := done(t)
			if code != 1 {
				t.Fatalf("exit %d, want 1\n%s\n%s", code, o.Stdout(), o.Stderr())
			}
			if !strings.Contains(policyUnwrapped(o.Stderr()), name) {
				t.Errorf("stderr does not name %s:\n%s", name, o.Stderr())
			}
			if p.PlanResourceChangeCalled {
				t.Error("the provider was asked to plan before the refusal")
			}
			if strings.Contains(o.Stdout(), "will be created") {
				t.Errorf("a plan was rendered before the refusal:\n%s", o.Stdout())
			}
			if _, err := os.Stat(outPath); !os.IsNotExist(err) {
				t.Error("a refused run left a plan file")
			}
		})
	}
}
