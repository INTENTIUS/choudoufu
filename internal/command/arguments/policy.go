// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package arguments

// PolicyFlags are GitHub issue #2478's -policies and -policy-command, on
// plan, apply and destroy. Passing either one is the opt-in to the
// experimental policy check; with neither, nothing about a run changes.
type PolicyFlags struct {
	// Dir is -policies=DIR, or "" when the flag was not given.
	Dir string

	// Command is -policy-command=CMD, or "" when the flag was not given.
	Command string
}

// Set reports whether either flag was given.
func (p PolicyFlags) Set() bool {
	return p.Dir != "" || p.Command != ""
}

func bindPolicyFlags(cli *CommandLine, p *PolicyFlags) {
	cli.StringVar(&p.Dir, "policies", "", "Experimental. Check the plan against the policy files in this directory before it is saved or applied, and refuse it if a policy denies it. *.rego files run with the opa program on PATH; *.policy.hcl files are read by choudoufu.").SetDisplay("=dir")
	cli.StringVar(&p.Command, "policy-command", "", "Experimental. Check the plan with this command before it is saved or applied: the command reads the plan's JSON on stdin and prints its denials and warnings as JSON. A denial refuses the plan.").SetDisplay("=command")
}
