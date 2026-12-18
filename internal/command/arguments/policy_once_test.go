// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package arguments

import (
	"strings"
	"testing"
)

// GitHub issue #2494: a policy flag given twice is refused. Before, the last
// value won, so the first directory's policies never ran and nothing said so.
func TestPolicyFlagsGivenTwiceAreRefused(t *testing.T) {
	for _, flag := range []string{"policies", "policy-package", "policy-command"} {
		t.Run("policy-check/"+flag, func(t *testing.T) {
			_, diags := ParsePolicyCheck([]string{"-" + flag + "=a", "-" + flag + "=b"})
			if !diags.HasErrors() || !strings.Contains(diags.Err().Error(), "for flag -"+flag+": can't duplicate this flag") {
				t.Fatalf("want a refusal naming -%s, got %v", flag, diags.Err())
			}
		})
		t.Run("plan/"+flag, func(t *testing.T) {
			_, _, diags := ParsePlan([]string{"-" + flag + "=a", "-" + flag + "=b"})
			if !diags.HasErrors() || !strings.Contains(diags.Err().Error(), "for flag -"+flag+": can't duplicate this flag") {
				t.Fatalf("want a refusal naming -%s, got %v", flag, diags.Err())
			}
		})
	}
}

// One of each still reads whole, commas and spaces included.
func TestPolicyFlagsGivenOnceReadWhole(t *testing.T) {
	pc, diags := ParsePolicyCheck([]string{"-policies=a,b", "-policy-package=x.y", "-policy-command=sh -c 'a, b'"})
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	if pc.Policy.Dir != "a,b" || pc.Policy.Package != "x.y" || pc.Policy.Command != "sh -c 'a, b'" {
		t.Fatalf("got %#v", pc.Policy)
	}
}
