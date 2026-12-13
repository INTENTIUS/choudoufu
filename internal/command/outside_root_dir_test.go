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

func TestOutsideRootDir_unsetChangesNothing(t *testing.T) {
	t.Setenv(workdir.OutsideRootEnvVar, "")
	t.Setenv("TF_DATA_DIR", "")
	if _, ok := workdir.OutsideRootDir("."); ok {
		t.Fatal("OutsideRootDir is set with the variable empty")
	}
	if got := workdir.ProcessDataDir(); got != workdir.DefaultDataDir {
		t.Fatalf("ProcessDataDir = %q, want %q", got, workdir.DefaultDataDir)
	}
}

// Two roots get two directories; one root reached through a symlink gets
// its own one again.
func TestOutsideRootDir_oneDirectoryPerRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv(workdir.OutsideRootEnvVar, home)
	t.Setenv("TF_DATA_DIR", "")

	parent := t.TempDir()
	a := filepath.Join(parent, "stage", "app")
	b := filepath.Join(parent, "prod", "app")
	for _, d := range []string{a, b} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(parent, "link")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}

	da, _ := workdir.OutsideRootDir(a)
	db, _ := workdir.OutsideRootDir(b)
	dl, _ := workdir.OutsideRootDir(link)
	if da == db {
		t.Errorf("two roots share %s", da)
	}
	if da != dl {
		t.Errorf("one root through a symlink: %s and %s", da, dl)
	}
	if !strings.HasPrefix(da, home) || !strings.HasPrefix(filepath.Base(da), "app-") {
		t.Errorf("directory %s is not under %s with the root's name", da, home)
	}

	data, ok := workdir.OutsideDataDir(a)
	if !ok || data != filepath.Join(da, "data") {
		t.Errorf("OutsideDataDir = %q %v", data, ok)
	}
	t.Setenv("TF_DATA_DIR", "/elsewhere")
	if _, ok := workdir.OutsideDataDir(a); ok {
		t.Error("OutsideDataDir overrides TF_DATA_DIR")
	}
}
