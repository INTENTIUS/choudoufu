// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package policy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type fakeEval struct {
	name  string
	res   *Result
	err   error
	saw   *Input
	calls int
}

func (f *fakeEval) Name() string { return f.name }
func (f *fakeEval) Evaluate(ctx context.Context, in *Input) (*Result, error) {
	f.calls++
	f.saw = in
	return f.res, f.err
}

func writeFiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		p := filepath.Join(dir, n)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const tinyPlan = `{"format_version":"1.2","resource_changes":[]}`

func TestPrepareFailsClosed(t *testing.T) {
	rego := &fakeEval{name: "rego", res: &Result{}}
	kinds := []Kind{
		{Suffix: ".rego", New: func() Evaluator { return rego }},
		{Suffix: ".policy.hcl"},
	}

	t.Run("missing directory", func(t *testing.T) {
		_, err := Prepare(Config{Dir: filepath.Join(t.TempDir(), "nope"), Kinds: kinds})
		if err == nil || !strings.Contains(err.Error(), "does not exist") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("a file, not a directory", func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(t, dir, "a.rego")
		_, err := Prepare(Config{Dir: filepath.Join(dir, "a.rego"), Kinds: kinds})
		if err == nil || !strings.Contains(err.Error(), "not a directory") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("no policy files", func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(t, dir, "README.md", "policy.hcl.bak")
		_, err := Prepare(Config{Dir: dir, Kinds: kinds})
		if err == nil || !strings.Contains(err.Error(), "holds no policy files") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("a kind with no evaluator refuses the directory", func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(t, dir, "a.rego", "sub/b.policy.hcl")
		_, err := Prepare(Config{Dir: dir, Kinds: kinds})
		if err == nil || !strings.Contains(err.Error(), "does not evaluate *.policy.hcl") || !strings.Contains(err.Error(), filepath.Join("sub", "b.policy.hcl")) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("blank command", func(t *testing.T) {
		_, err := Prepare(Config{Command: "  ", NewCommand: func(string) Evaluator { return rego }})
		if err == nil {
			t.Fatal("a blank -policy-command was accepted")
		}
	})
}

func TestRunGivesEachEvaluatorItsFiles(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, "b.rego", "a.rego", "nested/c.rego", "x.policy.hcl", "notes.txt")
	rego := &fakeEval{name: "rego", res: &Result{Denials: []Finding{{Rule: "deny", Message: "no"}}}}
	hcl := &fakeEval{name: "hcl", res: &Result{Warnings: []Finding{{Rule: "w", Message: "careful"}}}}
	cmd := &fakeEval{name: "command", res: &Result{Denials: []Finding{{Rule: "ts", Message: "also no"}}}}
	check, err := Prepare(Config{
		Dir:     dir,
		Command: "judge",
		Kinds: []Kind{
			{Suffix: ".rego", New: func() Evaluator { return rego }},
			{Suffix: ".policy.hcl", New: func() Evaluator { return hcl }},
		},
		NewCommand: func(c string) Evaluator {
			if c != "judge" {
				t.Errorf("command %q", c)
			}
			return cmd
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := check.Run(context.Background(), []byte(tinyPlan))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Denials) != 2 || len(res.Warnings) != 1 {
		t.Fatalf("result %+v: every evaluator must run and a denial from any refuses", res)
	}
	abs, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(abs, "a.rego"), filepath.Join(abs, "b.rego"), filepath.Join(abs, "nested", "c.rego")}
	if strings.Join(rego.saw.Files, ",") != strings.Join(want, ",") {
		t.Errorf("rego files %v, want %v", rego.saw.Files, want)
	}
	if rego.saw.Dir != abs || len(hcl.saw.Files) != 1 {
		t.Errorf("dir %q, hcl files %v", rego.saw.Dir, hcl.saw.Files)
	}
	if cmd.saw.Dir != "" || cmd.saw.Files != nil {
		t.Errorf("the command evaluator got a directory: %+v", cmd.saw)
	}
	if string(cmd.saw.PlanJSON) != tinyPlan || cmd.saw.Plan["format_version"] != "1.2" {
		t.Errorf("plan input %+v", cmd.saw)
	}
}

func TestRunStopsOnAnError(t *testing.T) {
	bad := &fakeEval{name: "rego", err: errors.New("boom")}
	cmd := &fakeEval{name: "command", res: &Result{}}
	dir := t.TempDir()
	writeFiles(t, dir, "a.rego")
	check, err := Prepare(Config{Dir: dir, Command: "x", Kinds: []Kind{{Suffix: ".rego", New: func() Evaluator { return bad }}}, NewCommand: func(string) Evaluator { return cmd }})
	if err != nil {
		t.Fatal(err)
	}
	_, err = check.Run(context.Background(), []byte(tinyPlan))
	if err == nil || err.Error() != "rego: boom" {
		t.Fatalf("got %v", err)
	}
	if cmd.calls != 0 {
		t.Error("evaluation went on after an error")
	}
}

func TestRunRefusesACancelledEvaluation(t *testing.T) {
	ok := &fakeEval{name: "command", res: &Result{}}
	check, err := Prepare(Config{Command: "x", NewCommand: func(string) Evaluator { return ok }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := check.Run(ctx, []byte(tinyPlan)); !errors.Is(err, context.Canceled) {
		t.Fatalf("an evaluator that ignored the interrupt passed: %v", err)
	}
}

func TestLongestSuffixWins(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, "a.policy.hcl", "b.hcl")
	got, err := findPolicyFiles(dir, dir, []Kind{{Suffix: ".hcl"}, {Suffix: ".policy.hcl"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got[0]) != 1 || len(got[1]) != 1 || filepath.Base(got[1][0]) != "a.policy.hcl" {
		t.Fatalf("got %v", got)
	}
}

// GitHub issue #2485: no policy file is skipped without a word.
func TestPrepareSymlinksAndCase(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	rego := &fakeEval{name: "rego", res: &Result{}}
	kinds := []Kind{
		{Suffix: ".rego", New: func() Evaluator { return rego }},
		{Suffix: ".policy.hcl", New: func() Evaluator { return rego }},
	}

	t.Run("the named directory is a symlink", func(t *testing.T) {
		root := t.TempDir()
		writeFiles(t, root, "real/main.rego")
		link := filepath.Join(root, "link")
		if err := os.Symlink(filepath.Join(root, "real"), link); err != nil {
			t.Fatal(err)
		}
		check, err := Prepare(Config{Dir: link, Kinds: kinds})
		if err != nil {
			t.Fatal(err)
		}
		real, err := filepath.EvalSymlinks(filepath.Join(root, "real"))
		if err != nil {
			t.Fatal(err)
		}
		if check.dir != real || len(check.steps) != 1 || len(check.steps[0].files) != 1 || check.steps[0].files[0] != filepath.Join(real, "main.rego") {
			t.Fatalf("dir %q steps %+v", check.dir, check.steps)
		}
	})
	t.Run("a symlinked directory inside", func(t *testing.T) {
		root := t.TempDir()
		writeFiles(t, root, "top/main.rego", "shared/deny.rego")
		if err := os.Symlink(filepath.Join(root, "shared"), filepath.Join(root, "top", "shared")); err != nil {
			t.Fatal(err)
		}
		_, err := Prepare(Config{Dir: filepath.Join(root, "top"), Kinds: kinds})
		if err == nil || !strings.Contains(err.Error(), "symlink") || !strings.Contains(err.Error(), "shared") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("a symlinked file inside", func(t *testing.T) {
		root := t.TempDir()
		writeFiles(t, root, "top/main.rego", "top/sub/keep.txt", "elsewhere/x.rego")
		if err := os.Symlink(filepath.Join(root, "elsewhere", "x.rego"), filepath.Join(root, "top", "sub", "x.rego")); err != nil {
			t.Fatal(err)
		}
		_, err := Prepare(Config{Dir: filepath.Join(root, "top"), Kinds: kinds})
		if err == nil || !strings.Contains(err.Error(), filepath.Join("sub", "x.rego")) {
			t.Fatalf("got %v", err)
		}
	})
	for _, name := range []string{"extra.Rego", "extra.REGO", "b.Policy.hcl", "b.policy.HCL", "sub/c_test.Rego"} {
		t.Run("suffix in another case: "+name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, "main.rego", name)
			_, err := Prepare(Config{Dir: dir, Kinds: kinds})
			if err == nil || !strings.Contains(err.Error(), filepath.FromSlash(name)) {
				t.Fatalf("got %v", err)
			}
		})
	}
	t.Run("files that are not policy files stay ignored", func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(t, dir, "main.rego", "main_test.rego", "vars.hcl", "VARS.HCL", "notes.txt", "x.regoish")
		check, err := Prepare(Config{Dir: dir, Kinds: kinds})
		if err != nil {
			t.Fatal(err)
		}
		if len(check.steps) != 1 || len(check.steps[0].files) != 2 {
			t.Fatalf("steps %+v", check.steps)
		}
	})
}

func TestDecodeStrictJSON(t *testing.T) {
	v, err := DecodeStrictJSON([]byte(` {"a":[1,{"b":null}],"A":"x"} `))
	if err != nil {
		t.Fatal(err)
	}
	if m := v.(map[string]any); len(m) != 2 || m["A"] != "x" {
		t.Fatalf("got %#v", v)
	}
	var dup *DuplicateKeyError
	if _, err := DecodeStrictJSON([]byte(`{"a":[{"b":1,"b":2}]}`)); !errors.As(err, &dup) || dup.Path != "a[0]" || dup.Key != "b" {
		t.Fatalf("got %v", err)
	}
	if _, err := DecodeStrictJSON([]byte(`{} {}`)); !errors.Is(err, ErrTrailingData) {
		t.Fatalf("got %v", err)
	}
	for _, bad := range []string{``, `{`, `{"a":}`, `[1,]`} {
		if _, err := DecodeStrictJSON([]byte(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
