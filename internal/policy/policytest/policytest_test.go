// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package policytest

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type recorder struct {
	skipped, failed bool
	msg             string
}

func (r *recorder) Helper()          {}
func (r *recorder) Skip(args ...any) { r.skipped = true; r.msg = fmt.Sprint(args...) }
func (r *recorder) Fatalf(f string, args ...any) {
	r.failed = true
	r.msg = fmt.Sprintf(f, args...)
}

// GitHub issue #2487: CI sets CHOUDOUFU_REQUIRE_OPA=1, and there a missing
// opa fails the test; elsewhere it skips.
func TestNeedOPA(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	t.Setenv(RequireOPAEnv, "")
	var r recorder
	NeedOPA(&r)
	if !r.skipped || r.failed {
		t.Errorf("without %s: %+v, want a skip", RequireOPAEnv, r)
	}

	t.Setenv(RequireOPAEnv, "1")
	r = recorder{}
	NeedOPA(&r)
	if !r.failed || r.skipped {
		t.Errorf("with %s=1: %+v, want a failure", RequireOPAEnv, r)
	}

	if runtime.GOOS == "windows" {
		return
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "opa"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	r = recorder{}
	NeedOPA(&r)
	if r.failed || r.skipped {
		t.Errorf("with opa on PATH: %+v, want neither", r)
	}
}
