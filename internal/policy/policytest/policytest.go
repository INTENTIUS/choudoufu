// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package policytest holds what the policy check's tests share.
package policytest

import (
	"os"
	"os/exec"
)

// RequireOPAEnv names the environment variable CI sets so that a test which
// needs opa fails, rather than skips, when opa is not on PATH (GitHub issue
// #2487). A guard that skips where it should run is green forever.
const RequireOPAEnv = "CHOUDOUFU_REQUIRE_OPA"

// TB is the part of testing.TB that NeedOPA uses.
type TB interface {
	Helper()
	Skip(args ...any)
	Fatalf(format string, args ...any)
}

// NeedOPA returns when opa is on PATH. Otherwise it fails the test when
// RequireOPAEnv is "1", and skips it when not, as on a workstation without
// opa.
func NeedOPA(t TB) {
	t.Helper()
	if _, err := exec.LookPath("opa"); err == nil {
		return
	}
	if os.Getenv(RequireOPAEnv) == "1" {
		t.Fatalf("opa is not on PATH, and %s=1 says this run must have it", RequireOPAEnv)
		return
	}
	t.Skip("opa is not on PATH")
}
