// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/intentius/choudoufu/internal/command/workdir"
	policycheck "github.com/intentius/choudoufu/internal/policy"
	"github.com/intentius/choudoufu/internal/policy/policytest"
)

// "choudoufu policy-check": the policy check over a plan's JSON on stdin
// (INTENTIUS/terragucci#1578).

// policyCheckPlan is a plan document in the form "terraform show -json"
// prints, with a sensitive attribute and a sensitive root variable, both
// holding policyCheckSecret.
const policyCheckSecret = "hunter2-very-secret"

const policyCheckPlan = `{
  "format_version": "1.2",
  "terraform_version": "1.9.0",
  "variables": {"secret": {"value": "hunter2-very-secret"}},
  "planned_values": {"root_module": {"resources": [{
    "address": "aws_instance.web", "mode": "managed", "type": "aws_instance", "name": "web",
    "provider_name": "registry.terraform.io/hashicorp/aws",
    "values": {"instance_type": "m5.large", "ami": "hunter2-very-secret"},
    "sensitive_values": {"ami": true}
  }]}},
  "resource_changes": [{
    "address": "aws_instance.web", "mode": "managed", "type": "aws_instance", "name": "web",
    "provider_name": "registry.terraform.io/hashicorp/aws",
    "change": {
      "actions": ["create"],
      "before": null,
      "after": {"instance_type": "m5.large", "ami": "hunter2-very-secret"},
      "after_unknown": {"id": true},
      "before_sensitive": false,
      "after_sensitive": {"ami": true}
    }
  }],
  "configuration": {"root_module": {"variables": {"secret": {"sensitive": true}}}},
  "errored": false
}`

// runPolicyCheck runs policy-check with stdin and args, and returns its exit
// status, stdout and stderr.
func runPolicyCheck(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	view, done := testView(t)
	meta := Meta{WorkingDir: workdir.NewDir("."), View: view}
	code := RunCommander(t, policyCheckCommander(strings.NewReader(stdin)), meta, args)
	out := done(t)
	return code, out.Stdout(), out.Stderr()
}

// policyCheckDoc decodes stdout as exactly one result document, with both
// arrays present.
func policyCheckDoc(t *testing.T, stdout string) policycheck.Result {
	t.Helper()
	var raw map[string]json.RawMessage
	dec := json.NewDecoder(strings.NewReader(stdout))
	if err := dec.Decode(&raw); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, stdout)
	}
	if dec.More() {
		t.Fatalf("stdout holds more than one document:\n%s", stdout)
	}
	if len(raw) != 2 {
		t.Errorf("document keys %v, want denials and warnings only", raw)
	}
	for _, k := range []string{"denials", "warnings"} {
		if v := strings.TrimSpace(string(raw[k])); !strings.HasPrefix(v, "[") {
			t.Errorf("%q is %s, want an array", k, v)
		}
	}
	var res policycheck.Result
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatal(err)
	}
	return res
}

// judgeScript writes a -policy-command that reads the plan, denies when it
// holds match and passes with one warning otherwise.
func judgeScript(t *testing.T, match string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the policy commands here are POSIX shell scripts")
	}
	p := filepath.Join(t.TempDir(), "judge.sh")
	body := `#!/bin/sh
plan=$(cat)
case "$plan" in
  *'` + match + `'*) echo '{"denials":[{"rule":"size","resource":"aws_instance.web","message":"aws_instance.web must be t3.micro"}],"warnings":[]}' ;;
  *) echo '{"denials":[],"warnings":[{"rule":"note","resource":"","message":"checked"}]}' ;;
esac
`
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPolicyCheckCommandDenies(t *testing.T) {
	code, stdout, stderr := runPolicyCheck(t, policyCheckPlan, "-policy-command="+judgeScript(t, `"instance_type": "m5.large"`))
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s\n%s", code, stdout, stderr)
	}
	if !strings.Contains(policyUnwrapped(stderr), policyExperimentalSummary) {
		t.Error("no experimental warning on stderr")
	}
	if !strings.Contains(policyUnwrapped(stderr), policyDeniedSummary) || !strings.Contains(policyUnwrapped(stderr), "size (aws_instance.web): aws_instance.web must be t3.micro") {
		t.Errorf("denial not rendered:\n%s", stderr)
	}
	if strings.Contains(policyUnwrapped(stderr), "Nothing was saved or applied") {
		t.Errorf("policy-check saves and applies nothing, and must not say so as if it might:\n%s", stderr)
	}
	if stdout != "" {
		t.Errorf("a denial printed on stdout without -json:\n%s", stdout)
	}
}

func TestPolicyCheckCommandPasses(t *testing.T) {
	code, stdout, stderr := runPolicyCheck(t, policyCheckPlan, "-policy-command="+judgeScript(t, "no-such-thing"))
	if code != 0 {
		t.Fatalf("exit %d, want 0\n%s", code, stderr)
	}
	if strings.TrimSpace(stdout) != "Policy check passed, with 1 warning." {
		t.Errorf("stdout %q", stdout)
	}
	if !strings.Contains(policyUnwrapped(stderr), policyWarningSummary) || !strings.Contains(policyUnwrapped(stderr), "note: checked") {
		t.Errorf("warning not rendered:\n%s", stderr)
	}

	code, stdout, stderr = runPolicyCheck(t, policyCheckPlan, "-json", "-policy-command="+judgeScript(t, "no-such-thing"))
	if code != 0 {
		t.Fatalf("exit %d, want 0\n%s", code, stderr)
	}
	res := policyCheckDoc(t, stdout)
	if len(res.Denials) != 0 || len(res.Warnings) != 1 || res.Warnings[0] != (policycheck.Finding{Rule: "note", Message: "checked"}) {
		t.Errorf("document %+v", res)
	}
	if !strings.Contains(policyUnwrapped(stderr), policyExperimentalSummary) {
		t.Error("no experimental warning on stderr under -json")
	}
}

func TestPolicyCheckCommandJSONDenial(t *testing.T) {
	code, stdout, stderr := runPolicyCheck(t, policyCheckPlan, "-json", "-policy-command="+judgeScript(t, `"instance_type": "m5.large"`))
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, stderr)
	}
	res := policyCheckDoc(t, stdout)
	want := policycheck.Finding{Rule: "size", Resource: "aws_instance.web", Message: "aws_instance.web must be t3.micro"}
	if len(res.Denials) != 1 || res.Denials[0] != want || len(res.Warnings) != 0 {
		t.Errorf("document %+v", res)
	}
	if strings.Contains(policyUnwrapped(stderr), policyDeniedSummary) {
		t.Errorf("under -json the denials are in the document, not repeated as a diagnostic:\n%s", stderr)
	}
	if !strings.Contains(stdout, `"warnings":[]`) {
		t.Errorf("an empty warnings array must be printed as []:\n%s", stdout)
	}
}

func TestPolicyCheckCommandHCLDenies(t *testing.T) {
	dir := t.TempDir()
	writePolicyFile(t, dir, "size.policy.hcl", `
policy {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }
}

resource_policy "aws_instance" "size" {
  enforcement_level = "mandatory"
  enforce {
    condition     = attrs.instance_type == "t3.micro"
    error_message = "aws_instance must be t3.micro."
  }
}
`)
	code, stdout, stderr := runPolicyCheck(t, policyCheckPlan, "-json", "-policies="+dir)
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s\n%s", code, stdout, stderr)
	}
	res := policyCheckDoc(t, stdout)
	if len(res.Denials) != 1 || res.Denials[0].Message != "aws_instance must be t3.micro." || res.Denials[0].Resource != "aws_instance.web" {
		t.Errorf("document %+v", res)
	}
}

func TestPolicyCheckCommandRegoDenies(t *testing.T) {
	policytest.NeedOPA(t)
	dir := t.TempDir()
	writePolicyFile(t, dir, "size.rego", `package terraform.policies

deny contains {"msg": sprintf("%s must be t3.micro", [rc.address]), "resource": rc.address} if {
	some rc in input.resource_changes
	rc.type == "aws_instance"
	rc.change.after.instance_type != "t3.micro"
}
`)
	code, stdout, stderr := runPolicyCheck(t, policyCheckPlan, "-json", "-policies="+dir, "-policy-package=terraform.policies")
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s\n%s", code, stdout, stderr)
	}
	res := policyCheckDoc(t, stdout)
	want := policycheck.Finding{Rule: "deny", Resource: "aws_instance.web", Message: "aws_instance.web must be t3.micro"}
	if len(res.Denials) != 1 || res.Denials[0] != want {
		t.Errorf("document %+v", res)
	}

	// Without -policy-package, package main has no rule: an error, so no
	// document.
	code, stdout, stderr = runPolicyCheck(t, policyCheckPlan, "-json", "-policies="+dir)
	if code != 1 || stdout != "" || !strings.Contains(policyUnwrapped(stderr), "-policy-package=terraform.policies") {
		t.Fatalf("exit %d\nstdout %q\n%s", code, stdout, stderr)
	}
}

// A message that quotes a sensitive value has it replaced, from the plan
// document's own sensitivity fields.
func TestPolicyCheckCommandRedacts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell")
	}
	script := filepath.Join(t.TempDir(), "judge.sh")
	body := "#!/bin/sh\ncat >/dev/null\necho '{\"denials\":[{\"rule\":\"ami\",\"resource\":\"aws_instance.web\",\"message\":\"ami " + policyCheckSecret + " is not approved\"}],\"warnings\":[{\"rule\":\"w\",\"resource\":\"\",\"message\":\"var is " + policyCheckSecret + "\"}]}'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, json := range []bool{true, false} {
		args := []string{"-policy-command=" + script}
		if json {
			args = append(args, "-json")
		}
		code, stdout, stderr := runPolicyCheck(t, policyCheckPlan, args...)
		if code != 1 {
			t.Fatalf("exit %d, want 1\n%s", code, stderr)
		}
		if strings.Contains(policyUnwrapped(stdout+stderr), "hunter2") {
			t.Fatalf("a sensitive value reached the output:\n%s\n%s", stdout, stderr)
		}
		if json {
			res := policyCheckDoc(t, stdout)
			if res.Denials[0].Message != "ami (sensitive value) is not approved" || res.Warnings[0].Message != "var is (sensitive value)" {
				t.Errorf("document %+v", res)
			}
		} else if !strings.Contains(policyUnwrapped(stderr), "ami (sensitive value) is not approved") {
			t.Errorf("stderr:\n%s", stderr)
		}
	}
}

// Every error exits 1 with the error on stderr and, under -json, nothing on
// stdout.
func TestPolicyCheckCommandErrors(t *testing.T) {
	crash := ""
	if runtime.GOOS != "windows" {
		crash = filepath.Join(t.TempDir(), "crash.sh")
		if err := os.WriteFile(crash, []byte("#!/bin/sh\ncat >/dev/null\nexit 7\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	emptyDir := t.TempDir()
	cases := map[string]struct {
		stdin string
		args  []string
		want  string
	}{
		"no flags": {
			stdin: policyCheckPlan,
			want:  "policy-check needs -policies=<dir>, -policy-command=<command>, or both",
		},
		"-policy-package alone": {
			stdin: policyCheckPlan,
			args:  []string{"-policy-package=main"},
			want:  "-policies was not given",
		},
		"an argument": {
			stdin: policyCheckPlan,
			args:  []string{"-policy-command=true", "plan.json"},
			want:  "policy-check takes no arguments",
		},
		"empty stdin": {
			stdin: " \n",
			args:  []string{"-policy-command=true"},
			want:  "stdin was empty",
		},
		"not JSON": {
			stdin: "Plan: 1 to add",
			args:  []string{"-policy-command=true"},
			want:  "stdin is not JSON",
		},
		"two documents": {
			stdin: policyCheckPlan + policyCheckPlan,
			args:  []string{"-policy-command=true"},
			want:  "more than one JSON value",
		},
		"not an object": {
			stdin: `["format_version"]`,
			args:  []string{"-policy-command=true"},
			want:  "not an object",
		},
		"a state document": {
			stdin: `{"format_version":"1.0","terraform_version":"1.9.0","values":{"root_module":{}}}`,
			args:  []string{"-policy-command=true"},
			want:  `"show -json" of a state`,
		},
		"no format_version": {
			stdin: `{"planned_values":{},"resource_changes":[]}`,
			args:  []string{"-policy-command=true"},
			want:  `it has no "format_version"`,
		},
		"an errored plan": {
			stdin: `{"format_version":"1.2","planned_values":{},"errored":true}`,
			args:  []string{"-policy-command=true"},
			want:  "errored",
		},
		"a duplicate key (#2488)": {
			stdin: `{"format_version":"1.2","planned_values":{},"resource_changes":[{"address":"a.b"}],"resource_changes":[]}`,
			args:  []string{"-policy-command=true"},
			want:  `key "resource_changes" appears twice`,
		},
		"a duplicate key deep inside (#2488)": {
			stdin: `{"format_version":"1.2","planned_values":{},"resource_changes":[{"change":{"after_sensitive":{"s":true},"after_sensitive":false}}]}`,
			args:  []string{"-policy-command=true"},
			want:  `resource_changes[0].change: key "after_sensitive"`,
		},
		"no policy files": {
			stdin: policyCheckPlan,
			args:  []string{"-policies=" + emptyDir},
			want:  "holds no policy files",
		},
		"missing directory": {
			stdin: policyCheckPlan,
			args:  []string{"-policies=" + filepath.Join(emptyDir, "nope")},
			want:  "does not exist",
		},
	}
	if crash != "" {
		cases["command crashes"] = struct {
			stdin string
			args  []string
			want  string
		}{stdin: policyCheckPlan, args: []string{"-policy-command=" + crash}, want: "failed with exit status 7"}
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			code, stdout, stderr := runPolicyCheck(t, tc.stdin, append([]string{"-json"}, tc.args...)...)
			if code != 1 {
				t.Fatalf("exit %d, want 1\n%s", code, stderr)
			}
			if stdout != "" {
				t.Errorf("an error printed on stdout under -json:\n%s", stdout)
			}
			if !strings.Contains(policyUnwrapped(stderr), tc.want) {
				t.Errorf("stderr does not say %q:\n%s", tc.want, stderr)
			}
		})
	}
}

// policy-check reads only stdin: run in a directory holding a configuration
// with no init, it neither loads it nor writes anything there.
func TestPolicyCheckCommandTouchesNoWorkingDirectory(t *testing.T) {
	td := policyFixture(t)
	before, err := os.ReadDir(td)
	if err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runPolicyCheck(t, policyCheckPlan, "-json", "-policy-command="+judgeScript(t, "no-such-thing"))
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	after, err := os.ReadDir(td)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Errorf("policy-check wrote to the working directory: %v -> %v", before, after)
	}
}

// The plan JSON choudoufu itself prints is accepted, with its own sensitive
// marks: plan -out, show -json, then policy-check.
func TestPolicyCheckCommandReadsChoudoufuPlanJSON(t *testing.T) {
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
	meta, _, planStderr, _ := policyMeta(t)
	if code := RunCommander(t, PlanCommander(), meta, []string{"-out=" + filepath.Join(td, "p")}); code != 0 {
		t.Fatalf("plan exit %d\n%s", code, planStderr(t))
	}
	meta, showStdout, showStderr, _ := policyMeta(t)
	if code := RunCommander(t, ShowCommander(), meta, []string{"-json", filepath.Join(td, "p")}); code != 0 {
		t.Fatalf("show exit %d\n%s", code, showStderr(t))
	}
	planJSON := showStdout(t)
	if !strings.Contains(planJSON, policyCheckSecret) {
		t.Fatal("show -json does not hold the value this test expects to see redacted")
	}

	script := filepath.Join(td, "judge.sh")
	body := "#!/bin/sh\nv=$(sed -n 's/.*\"ami\":\"\\([^\"]*\\)\".*/\\1/p' | head -n 1)\necho \"{\\\"denials\\\":[{\\\"rule\\\":\\\"r\\\",\\\"resource\\\":\\\"test_instance.foo\\\",\\\"message\\\":\\\"ami is $v\\\"}],\\\"warnings\\\":[]}\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runPolicyCheck(t, planJSON, "-json", "-policy-command="+script)
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s\n%s", code, stdout, stderr)
	}
	res := policyCheckDoc(t, stdout)
	if len(res.Denials) != 1 || res.Denials[0].Message != "ami is (sensitive value)" {
		t.Errorf("document %+v", res)
	}
}

// The time limit is the plan-time check's: a policy that hangs is stopped,
// and it is an error, so no document.
func TestPolicyCheckCommandTimeLimit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell")
	}
	old := policyTimeout
	policyTimeout = 500 * time.Millisecond
	t.Cleanup(func() { policyTimeout = old })
	script := filepath.Join(t.TempDir(), "hang.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat >/dev/null\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	code, stdout, stderr := runPolicyCheck(t, policyCheckPlan, "-json", "-policy-command="+script)
	if code != 1 || stdout != "" {
		t.Fatalf("exit %d, stdout %q\n%s", code, stdout, stderr)
	}
	if !strings.Contains(policyUnwrapped(stderr), "time limit") {
		t.Errorf("stderr:\n%s", stderr)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("the hanging policy was not stopped: %s", d)
	}
}

// GitHub issue #2483: a sensitive value holding characters that quoting
// escapes is redacted in the forms OPA prints it in: %q, %+q, a string
// inside an object printed with %v, json.marshal, and a builtin's error.
func TestPolicyCheckRegoRedactsEscapedForms(t *testing.T) {
	policytest.NeedOPA(t)
	secret := "pw\"<x>&\\y\x01é"
	planDoc, err := json.Marshal(map[string]any{
		"format_version": "1.2",
		"planned_values": map[string]any{"root_module": map[string]any{}},
		"resource_changes": []any{map[string]any{
			"address": "x.a", "type": "x", "change": map[string]any{
				"actions": []any{"create"}, "after": map[string]any{"s": secret}, "after_sensitive": map[string]any{"s": true},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, rule := range map[string]string{
		"%q":            `deny contains sprintf("q=%q", [input.resource_changes[0].change.after.s]) if true`,
		"%+q":           `deny contains sprintf("q=%+q", [input.resource_changes[0].change.after.s]) if true`,
		"%v of object":  `deny contains sprintf("v=%v", [{"k": input.resource_changes[0].change.after.s}]) if true`,
		"json.marshal":  `deny contains json.marshal({"k": input.resource_changes[0].change.after.s}) if true`,
		"builtin error": `deny contains "n" if to_number(input.resource_changes[0].change.after.s) > 1`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writePolicyFile(t, dir, "main.rego", "package main\n"+rule+"\n")
			code, stdout, stderr := runPolicyCheck(t, string(planDoc), "-json", "-policies="+dir)
			if code != 1 {
				t.Fatalf("exit %d, want 1\n%s\n%s", code, stdout, stderr)
			}
			// The value's distinctive middle, in any form: "<x>", "\u003cx" and "pw".
			for _, leak := range []string{"pw", "x>", `x\u003e`, `\u003cx`} {
				if strings.Contains(policyUnwrapped(stdout+stderr), leak) {
					t.Fatalf("the sensitive value reached the output (%q):\nstdout %s\nstderr %s", leak, stdout, stderr)
				}
			}
			if !strings.Contains(policyUnwrapped(stdout+stderr), policycheck.Redacted) {
				t.Fatalf("nothing was redacted:\nstdout %s\nstderr %s", stdout, stderr)
			}
		})
	}
}

// policyCheckDenyHCL is a .policy.hcl file that denies policyCheckPlan.
const policyCheckDenyHCL = `
policy {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }
}

resource_policy "aws_instance" "size" {
  enforcement_level = "mandatory"
  enforce {
    condition     = attrs.instance_type == "t3.micro"
    error_message = "aws_instance must be t3.micro."
  }
}
`

// GitHub issue #2485: policy-check reads a -policies symlink, and refuses a
// symlink inside the directory and a policy suffix in another case.
func TestPolicyCheckCommandDiscovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	writePolicyFile(t, real, "size.policy.hcl", policyCheckDenyHCL)
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runPolicyCheck(t, policyCheckPlan, "-json", "-policies="+link)
	if code != 1 {
		t.Fatalf("exit %d, want 1 (a denial)\n%s\n%s", code, stdout, stderr)
	}
	if res := policyCheckDoc(t, stdout); len(res.Denials) != 1 {
		t.Fatalf("document %+v", res)
	}

	// A symlinked directory inside, holding the rule that denies.
	top := filepath.Join(root, "top")
	if err := os.MkdirAll(top, 0o755); err != nil {
		t.Fatal(err)
	}
	writePolicyFile(t, top, "pass.policy.hcl", strings.Replace(policyCheckDenyHCL, `attrs.instance_type == "t3.micro"`, "true", 1))
	if err := os.Symlink(real, filepath.Join(top, "shared")); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = runPolicyCheck(t, policyCheckPlan, "-json", "-policies="+top)
	if code != 1 || stdout != "" || !strings.Contains(policyUnwrapped(stderr), "shared is a symlink") {
		t.Fatalf("exit %d\nstdout %q\n%s", code, stdout, stderr)
	}

	// A file with the suffix in another case.
	upper := filepath.Join(root, "upper")
	if err := os.MkdirAll(upper, 0o755); err != nil {
		t.Fatal(err)
	}
	writePolicyFile(t, upper, "pass.policy.hcl", strings.Replace(policyCheckDenyHCL, `attrs.instance_type == "t3.micro"`, "true", 1))
	writePolicyFile(t, upper, "extra.Policy.hcl", policyCheckDenyHCL)
	code, stdout, stderr = runPolicyCheck(t, policyCheckPlan, "-json", "-policies="+upper)
	if code != 1 || stdout != "" || !strings.Contains(policyUnwrapped(stderr), "extra.Policy.hcl ends in .policy.hcl in another case") {
		t.Fatalf("exit %d\nstdout %q\n%s", code, stdout, stderr)
	}
}

// GitHub issue #2486: -policies="co:lon" reads co:lon, not the lon/ a ":"
// prefix would make opa load, and a package holding only a function named
// deny is refused.
func TestPolicyCheckRegoColonAndFunctions(t *testing.T) {
	policytest.NeedOPA(t)
	root := t.TempDir()
	t.Chdir(root)
	for dir, body := range map[string]string{
		"co:lon": "package main\ndeny contains \"strict\" if true\n",
		"lon":    "package main\ndeny contains \"lax\" if false\n",
		"fn":     "package main\ndeny(x) := x if { true }\n",
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writePolicyFile(t, dir, "main.rego", body)
	}
	code, stdout, stderr := runPolicyCheck(t, policyCheckPlan, "-json", "-policies=co:lon")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (a denial)\n%s\n%s", code, stdout, stderr)
	}
	if res := policyCheckDoc(t, stdout); len(res.Denials) != 1 || res.Denials[0].Message != "strict" {
		t.Fatalf("document %+v", res)
	}
	code, stdout, stderr = runPolicyCheck(t, policyCheckPlan, "-json", "-policies=fn")
	if code != 1 || stdout != "" || !strings.Contains(policyUnwrapped(stderr), "has no deny, violation") {
		t.Fatalf("exit %d\nstdout %q\n%s", code, stdout, stderr)
	}
}

// GitHub issue #2489: operations = [] in a .policy.hcl file is read as the
// default set, create, update and no-op, so a delete is not evaluated. This
// pins what live/POLICY-CHECKS.md says it does.
func TestPolicyCheckEmptyOperationsIsTheDefaultSet(t *testing.T) {
	dir := t.TempDir()
	writePolicyFile(t, dir, "ops.policy.hcl", `
policy {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }
}

resource_policy "aws_instance" "every" {
  operations        = []
  enforcement_level = "mandatory"
  enforce {
    condition     = false
    error_message = "evaluated"
  }
}
`)
	planWith := func(action string, before, after string) string {
		return `{"format_version":"1.2","planned_values":{"root_module":{}},"resource_changes":[{
  "address":"aws_instance.web","mode":"managed","type":"aws_instance","name":"web",
  "provider_name":"registry.terraform.io/hashicorp/aws",
  "change":{"actions":["` + action + `"],"before":` + before + `,"after":` + after + `,"after_unknown":{},"before_sensitive":{},"after_sensitive":{}}}]}`
	}
	for action, tc := range map[string]struct {
		before, after string
		denied        bool
	}{
		"create": {"null", `{"instance_type":"m5.large"}`, true},
		"update": {`{"instance_type":"t3.micro"}`, `{"instance_type":"m5.large"}`, true},
		"no-op":  {`{"instance_type":"m5.large"}`, `{"instance_type":"m5.large"}`, true},
		"delete": {`{"instance_type":"m5.large"}`, "null", false},
	} {
		t.Run(action, func(t *testing.T) {
			code, stdout, stderr := runPolicyCheck(t, planWith(action, tc.before, tc.after), "-json", "-policies="+dir)
			res := policyCheckDoc(t, stdout)
			if res.Denied() != tc.denied || (code == 1) != tc.denied {
				t.Fatalf("exit %d, document %+v, want denied %v\n%s", code, res, tc.denied, stderr)
			}
		})
	}
}
