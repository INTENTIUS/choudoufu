// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package arguments

import (
	"fmt"

	"github.com/intentius/choudoufu/internal/tfdiags"
)

// PolicyCheck is the parsed command line of "choudoufu policy-check", the
// experimental policy check over a plan's JSON read on stdin.
type PolicyCheck struct {
	// Policy is -policies, -policy-package and -policy-command, with the
	// meaning they have on plan.
	Policy PolicyFlags

	// JSON asks for the result as one JSON document on stdout.
	JSON bool
}

// BindPolicyCheck registers policy-check's options on cli: the shared view
// options, the three policy flags and -json. It takes no arguments; the plan
// comes on stdin.
func BindPolicyCheck(cli *CommandLine) *PolicyCheck {
	pc := &PolicyCheck{}
	BindView(cli, viewFlagNone)

	cli.StringVar(&pc.Policy.Dir, "policies", "", "Check the plan against the policy files in this directory. *.rego files run with the opa program on PATH; *.policy.hcl files are read by choudoufu.").SetDisplay("=dir")
	cli.StringVar(&pc.Policy.Package, "policy-package", "", "The Rego package whose rules -policies reads, such as terraform.policies. Defaults to main.").SetDisplay("=name")
	cli.StringVar(&pc.Policy.Command, "policy-command", "", "Check the plan with this command: it reads the plan's JSON on stdin and prints its denials and warnings as JSON.").SetDisplay("=command")
	cli.BoolVar(&pc.JSON, "json", false, "Print the denials and warnings as one JSON document on stdout.")

	var rest []string
	cli.VariadicArg(&rest, "ARG")

	cli.PreHook(func() tfdiags.Diagnostics {
		var diags tfdiags.Diagnostics
		if len(rest) > 0 {
			diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, "Unexpected argument",
				fmt.Sprintf("policy-check takes no arguments and reads the plan's JSON on stdin; got %q. Pipe the plan in: choudoufu show -json PLANFILE | choudoufu policy-check -policies=DIR", rest[0])))
		}
		return diags
	})
	return pc
}

// ParsePolicyCheck processes CLI arguments through [BindPolicyCheck].
func ParsePolicyCheck(args []string) (*PolicyCheck, tfdiags.Diagnostics) {
	cli := new(CommandLine)
	pc := BindPolicyCheck(cli)
	closer, diags := cli.parseWithHooks("policy-check", args)
	closer()
	return pc, diags
}
