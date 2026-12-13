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
)

// A lock file another tool wrote and the project committed.
const foreignLockFile = `# This file is maintained automatically by "terraform init".
# Manual edits may be lost in future updates.

provider "registry.terraform.io/hashicorp/aws" {
  version = "5.0.0"
  hashes = [
    "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
  ]
}
`

// With CHOUDOUFU_DATA_HOME set, init -backend=false and the cold-start read
// modes leave the project's lock file byte-identical and create no
// .terraform in the root; the engine's own lock and data directory are in
// the root's directory under the setting.
func TestOutsideRoot_readPathLeavesTheRootAlone(t *testing.T) {
	home := t.TempDir()
	t.Setenv(workdir.OutsideRootEnvVar, home)
	t.Setenv("TF_DATA_DIR", "")

	// newLiveImportCommand changes into a fresh copy of live-import-basic.
	c, done := newLiveImportCommand(t, importsTestCloud())
	if err := os.WriteFile(".terraform.lock.hcl", []byte(foreignLockFile), 0o644); err != nil {
		t.Fatal(err)
	}
	writeImportsTestPairs(t)
	wd, err := workdir.NewWorkdirExplicit("")
	if err != nil {
		t.Fatal(err)
	}
	outside, _ := workdir.OutsideRootDir(".")
	if wd.DataDir() != filepath.Join(outside, "data") {
		t.Fatalf("data directory %s, want %s", wd.DataDir(), filepath.Join(outside, "data"))
	}

	// init -backend=false
	source, closeSource := newMockProviderSource(t, map[string][]string{"aws": {"5.0.0"}})
	defer closeSource()
	view, initDone := testView(t)
	code := RunCommander(t, InitCommander(), Meta{WorkingDir: wd, View: view, ProviderSource: source}, []string{"-backend=false", "-no-color"})
	out := initDone(t)
	if code != 0 {
		t.Fatalf("init exit %d\n%s\n%s", code, out.Stdout(), out.Stderr())
	}
	engineLock, err := os.ReadFile(filepath.Join(outside, ".terraform.lock.hcl"))
	if err != nil || !strings.Contains(string(engineLock), "registry.opentofu.org/hashicorp/aws") {
		t.Fatalf("the engine's lock file under %s: %v\n%s", outside, err, engineLock)
	}

	// The read modes, in the same folder.
	c.WorkingDir = wd
	for _, args := range [][]string{
		{"-no-color", "-ids=pairs.jsonl"},
		{"-no-color", "-ids=pairs.jsonl", "-imports-out=imports.tf"},
	} {
		if code := c.Run(args); code != 0 {
			out := done(t)
			t.Fatalf("%v exit %d\n%s\n%s", args, code, out.Stdout(), out.Stderr())
		}
	}
	done(t)
	lc, lcDone := newLiveCheckCommand(t)
	lc.WorkingDir = wd
	lc.Run([]string{"-json", "."})
	lcDone(t)

	got, err := os.ReadFile(".terraform.lock.hcl")
	if err != nil || string(got) != foreignLockFile {
		t.Errorf("the project's lock file changed (%v):\n%s", err, got)
	}
	if _, err := os.Stat(".terraform"); !os.IsNotExist(err) {
		t.Errorf("the run created .terraform in the root (%v)", err)
	}
}

// Without the setting, the lock file is the root's own, as always.
func TestOutsideRoot_unsetKeepsTheLockInTheRoot(t *testing.T) {
	t.Setenv(workdir.OutsideRootEnvVar, "")
	if got := dependencyLockPath("."); got != dependencyLockFilename {
		t.Errorf("lock path %q, want %q", got, dependencyLockFilename)
	}
	if got := dependencyLockPath("some/root"); got != filepath.Join("some/root", dependencyLockFilename) {
		t.Errorf("lock path %q", got)
	}
}
