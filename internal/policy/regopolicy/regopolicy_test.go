// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package regopolicy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/intentius/choudoufu/internal/policy"
)

// needOPA skips a test when opa is not on PATH: the evaluator runs the
// program and does not link it.
func needOPA(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("opa"); err != nil {
		t.Skip("opa is not on PATH")
	}
}

const plan = `{
  "format_version": "1.2",
  "resource_changes": [
    {"address": "aws_instance.web", "type": "aws_instance", "change": {"actions": ["create"], "after": {"instance_type": "m5.large", "ami": "ami-1"}}}
  ],
  "prior_state": {"values": {"root_module": {"resources": [
    {"address": "data.aws_ami.base", "mode": "data", "type": "aws_ami", "values": {"id": "ami-1", "name": "base"}}
  ]}}}
}`

func policyDir(t *testing.T, files map[string]string) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return dir, paths
}

func run(t *testing.T, files map[string]string) (*policy.Result, error) {
	t.Helper()
	dir, paths := policyDir(t, files)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return New().Evaluate(ctx, &policy.Input{Dir: dir, Files: paths, PlanJSON: []byte(plan)})
}

func TestRegoDeniesAndWarns(t *testing.T) {
	needOPA(t)
	res, err := run(t, map[string]string{
		"main.rego": `package main

# A rule reads a data source's value and another resource in the root.
deny contains {"msg": sprintf("%s uses AMI %s, not the base AMI's", [rc.address, rc.change.after.ami]), "resource": rc.address} if {
	some rc in input.resource_changes
	rc.type == "aws_instance"
	some ds in input.prior_state.values.root_module.resources
	ds.type == "aws_ami"
	rc.change.after.ami == ds.values.id
	rc.change.after.instance_type != "t3.micro"
}

violation_size contains "instances must be t3.micro" if {
	some rc in input.resource_changes
	rc.change.after.instance_type != "t3.micro"
}

warn contains "consider tags" if true
`,
		"main_test.rego": `package main
test_nothing if { false }
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Denials) != 2 {
		t.Fatalf("denials %+v", res.Denials)
	}
	if res.Denials[0].Rule != "deny" || res.Denials[0].Resource != "aws_instance.web" || !strings.Contains(res.Denials[0].Message, "ami-1") {
		t.Errorf("deny finding %+v", res.Denials[0])
	}
	if res.Denials[1].Rule != "violation_size" {
		t.Errorf("violation finding %+v", res.Denials[1])
	}
	if len(res.Warnings) != 1 || res.Warnings[0].Message != "consider tags" {
		t.Errorf("warnings %+v", res.Warnings)
	}
}

func TestRegoPasses(t *testing.T) {
	needOPA(t)
	res, err := run(t, map[string]string{"p.rego": `package main
deny contains "never" if { false }
`})
	if err != nil || res.Denied() {
		t.Fatalf("res %+v err %v", res, err)
	}
}

func TestRegoRefusals(t *testing.T) {
	needOPA(t)
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"does not parse": {
			files: map[string]string{"bad.rego": "package main\ndeny contains msg if {\n"},
			want:  "does not parse",
		},
		"does not compile": {
			files: map[string]string{"bad.rego": "package main\ndeny contains msg if { msg := no_such_function(1) }\n"},
			want:  "opa eval failed",
		},
		"builtin error": {
			files: map[string]string{"b.rego": "package main\ndeny contains \"too big\" if { to_number(input.resource_changes[0].change.after.instance_type) > 1 }\n"},
			want:  "eval_builtin_error",
		},
		"no matching rule": {
			files: map[string]string{"a.rego": "package main\nallow if true\n", "b.rego": "package terraform.rules\ndeny contains \"x\" if true\n"},
			want:  "Packages found: main, terraform.rules",
		},
		"only tests": {
			files: map[string]string{"a_test.rego": "package main\ndeny contains \"x\" if true\n"},
			want:  "only *_test.rego",
		},
		"hold": {
			files: map[string]string{"a.rego": "package main\ndeny contains \"x\" if false\nhold contains \"wait\" if true\n"},
			want:  "has no hold",
		},
		"http.send is not available": {
			files: map[string]string{"a.rego": "package main\ndeny contains r.body if { r := http.send({\"method\": \"GET\", \"url\": \"http://127.0.0.1:1\"}) }\n"},
			want:  "http.send",
		},
		"net.lookup_ip_addr is not available": {
			files: map[string]string{"a.rego": "package main\ndeny contains \"dns\" if { net.lookup_ip_addr(\"localhost\") }\n"},
			want:  "net.lookup_ip_addr",
		},
		"json.match_schema is not available": {
			files: map[string]string{"a.rego": "package main\ndeny contains \"s\" if { json.match_schema({}, {\"type\": \"object\"})[0] }\n"},
			want:  "json.match_schema",
		},
		"json.verify_schema is not available": {
			files: map[string]string{"a.rego": "package main\ndeny contains \"s\" if { json.verify_schema({\"type\": \"object\"})[0] }\n"},
			want:  "json.verify_schema",
		},
		"opa.runtime is not available": {
			files: map[string]string{"a.rego": "package main\ndeny contains \"env\" if { opa.runtime().env.HOME }\n"},
			want:  "opa.runtime",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			res, err := run(t, tc.files)
			if err == nil {
				t.Fatalf("accepted: %+v", res)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q, want %q", err, tc.want)
			}
		})
	}
}

func TestRegoMissingOPA(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := run(t, map[string]string{"a.rego": "package main\ndeny contains \"x\" if true\n"})
	if err == nil || !strings.Contains(err.Error(), "not on PATH") || !strings.Contains(err.Error(), "Install OPA") {
		t.Fatalf("got %v", err)
	}
}

func TestRegoOldOPA(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell stand-in")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "opa"), []byte("#!/bin/sh\necho 'Version: 0.70.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	_, err := run(t, map[string]string{"a.rego": "package main\ndeny contains \"x\" if true\n"})
	if err == nil || !strings.Contains(err.Error(), "needs 1.0 or later") {
		t.Fatalf("got %v", err)
	}
}

// GitHub issue #2479: -policy-package names the package read instead of
// main.
func TestRegoReadsTheNamedPackage(t *testing.T) {
	needOPA(t)
	dir, paths := policyDir(t, map[string]string{
		"a.rego": "package main\ndeny contains \"from main\" if true\n",
		"b.rego": "package terraform.policies\ndeny contains \"from terraform.policies\" if true\nwarn contains \"careful\" if true\n",
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ev := NewPackage("terraform.policies")
	if err := ev.(policy.Preflighter).Preflight(ctx, dir, paths); err != nil {
		t.Fatal(err)
	}
	res, err := ev.Evaluate(ctx, &policy.Input{Dir: dir, Files: paths, PlanJSON: []byte(plan)})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Denials) != 1 || res.Denials[0].Message != "from terraform.policies" {
		t.Errorf("denials %+v, want only package terraform.policies's", res.Denials)
	}
	if len(res.Warnings) != 1 || res.Warnings[0].Message != "careful" {
		t.Errorf("warnings %+v", res.Warnings)
	}

	// An empty name is main, as New is.
	res, err = NewPackage("").Evaluate(ctx, &policy.Input{Dir: dir, Files: paths, PlanJSON: []byte(plan)})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Denials) != 1 || res.Denials[0].Message != "from main" {
		t.Errorf("denials %+v, want only package main's", res.Denials)
	}
}

// The refusal for a package with no rule names the packages found and says
// how to read another one.
func TestRegoNoRuleSaysHowToNameAPackage(t *testing.T) {
	needOPA(t)
	_, err := run(t, map[string]string{"b.rego": "package terraform.policies\ndeny contains \"x\" if true\n"})
	if err == nil {
		t.Fatal("a directory with no rule in package main was accepted")
	}
	for _, want := range []string{"package main", "Packages found: terraform.policies", "-policy-package=terraform.policies"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}

	dir, paths := policyDir(t, map[string]string{"a.rego": "package main\ndeny contains \"x\" if true\n"})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err = NewPackage("other").Evaluate(ctx, &policy.Input{Dir: dir, Files: paths, PlanJSON: []byte(plan)})
	if err == nil || !strings.Contains(err.Error(), "package other in the policy directory has no deny") || !strings.Contains(err.Error(), "-policy-package=main") {
		t.Fatalf("error %v", err)
	}
}

func TestValidatePackage(t *testing.T) {
	for _, ok := range []string{"main", "terraform.policies", "a_b.c1", "_x"} {
		if err := ValidatePackage(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for name, want := range map[string]string{
		"":                  "is empty",
		"data.main":         "without the data. prefix",
		"terraform..rules":  "is not a Rego package name",
		"1main":             "is not a Rego package name",
		"main.":             "is not a Rego package name",
		"a-b":               "is not a Rego package name",
		`a["b"]`:            "is not a Rego package name",
		"main; deny":        "is not a Rego package name",
		"terraform/polices": "is not a Rego package name",
	} {
		err := ValidatePackage(name)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want %q", name, err, want)
		}
	}
}

// GitHub issue #2484: no builtin a policy may call reaches the network. A
// policy that would contact a local listener through each builtin that can
// is refused, and the listener is never contacted.
func TestRegoReachesNoNetwork(t *testing.T) {
	needOPA(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"type": "object"}`))
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	for name, expr := range map[string]string{
		"http.send":          `http.send({"method": "GET", "url": "` + srv.URL + `/send"}).status_code == 200`,
		"json.match_schema":  `json.match_schema({}, {"$ref": "` + srv.URL + `/match.json"})[0]`,
		"json.verify_schema": `json.verify_schema({"$ref": "` + srv.URL + `/verify.json"})[0]`,
		"net.lookup_ip_addr": `count(net.lookup_ip_addr("` + strings.Split(host, ":")[0] + `")) > 0`,
	} {
		t.Run(name, func(t *testing.T) {
			before := hits.Load()
			res, err := run(t, map[string]string{"a.rego": "package main\ndeny contains \"reached\" if { " + expr + " }\n"})
			if err == nil {
				t.Errorf("accepted: %+v", res)
			} else if !strings.Contains(err.Error(), name) {
				t.Errorf("error %q does not name %s", err, name)
			}
			if n := hits.Load() - before; n != 0 {
				t.Errorf("the policy contacted the listener %d times", n)
			}
		})
	}
}

// The capabilities file is opa's own less exactly the removed builtins.
func TestRegoCapabilitiesFile(t *testing.T) {
	needOPA(t)
	opa, err := exec.LookPath("opa")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	path, cleanup, err := capabilitiesFile(ctx, opa)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	names := func(body []byte) map[string]bool {
		var caps struct {
			Builtins []struct {
				Name string `json:"name"`
			} `json:"builtins"`
		}
		if err := json.Unmarshal(body, &caps); err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, b := range caps.Builtins {
			out[b.Name] = true
		}
		return out
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	kept := names(body)
	var net struct {
		AllowNet *[]string `json:"allow_net"`
	}
	if err := json.Unmarshal(body, &net); err != nil || net.AllowNet == nil || len(*net.AllowNet) != 0 {
		t.Errorf("allow_net is not an empty list: %v %v", net.AllowNet, err)
	}
	full, err := exec.Command(opa, "capabilities", "--current").Output()
	if err != nil {
		t.Fatal(err)
	}
	for name := range names(full) {
		if kept[name] == removedBuiltin(name) {
			t.Errorf("%s: kept %v, removed %v", name, kept[name], removedBuiltin(name))
		}
	}
	for _, name := range []string{"http.send", "net.lookup_ip_addr", "opa.runtime", "json.match_schema", "json.verify_schema"} {
		if kept[name] {
			t.Errorf("%s is in the capabilities file", name)
		}
	}
	for _, name := range []string{"sprintf", "to_number", "json.marshal", "io.jwt.decode_verify", "time.now_ns", "graphql.parse_schema"} {
		if !kept[name] {
			t.Errorf("%s is missing from the capabilities file", name)
		}
	}
}
