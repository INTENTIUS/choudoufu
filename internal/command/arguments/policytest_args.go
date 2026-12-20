// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package arguments

import (
	"fmt"

	"github.com/intentius/choudoufu/internal/tfdiags"
)

// PolicyTest is the parsed command line of "choudoufu policy-test", which
// runs .policytest.hcl files against .policy.hcl files.
type PolicyTest struct {
	// Policies is -policies=DIR, the directory of .policy.hcl files; the
	// current directory when absent.
	Policies string

	// Tests is -tests=DIR, the directory of .policytest.hcl files; the
	// policies directory when absent.
	Tests string
}

// BindPolicyTest registers policy-test's options on cli.
func BindPolicyTest(cli *CommandLine) *PolicyTest {
	pt := &PolicyTest{}
	BindView(cli, viewFlagNone)
	stringVarOnce(cli, &pt.Policies, "policies", "The directory of .policy.hcl files to test. Defaults to the current directory.").SetDisplay("=dir")
	stringVarOnce(cli, &pt.Tests, "tests", "The directory of .policytest.hcl files to run. Defaults to the -policies directory.").SetDisplay("=dir")

	var rest []string
	cli.VariadicArg(&rest, "ARG")
	cli.PreHook(func() tfdiags.Diagnostics {
		var diags tfdiags.Diagnostics
		if len(rest) > 0 {
			diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, "Unexpected argument",
				fmt.Sprintf("policy-test takes no arguments; got %q. Name the directories with -policies=DIR and -tests=DIR.", rest[0])))
		}
		return diags
	})
	return pt
}

// ParsePolicyTest processes CLI arguments through [BindPolicyTest].
func ParsePolicyTest(args []string) (*PolicyTest, tfdiags.Diagnostics) {
	cli := new(CommandLine)
	pt := BindPolicyTest(cli)
	closer, diags := cli.parseWithHooks("policy-test", args)
	closer()
	return pt, diags
}
