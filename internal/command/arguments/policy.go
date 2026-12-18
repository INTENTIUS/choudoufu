// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package arguments

// PolicyFlags are GitHub issue #2478's -policies and -policy-command, and
// #2479's -policy-package, on plan, apply and destroy (and on policy-check,
// which binds them itself). Passing -policies or -policy-command is the
// opt-in to the experimental policy check; with none of the three, nothing
// about a run changes.
type PolicyFlags struct {
	// Dir is -policies=DIR, or "" when the flag was not given.
	Dir string

	// Package is -policy-package=NAME, the Rego package read from Dir, or ""
	// when the flag was not given (package main). It is refused without
	// Dir.
	Package string

	// Command is -policy-command=CMD, or "" when the flag was not given.
	Command string
}

// Set reports whether any of the flags was given. -policy-package alone
// counts, so that every place that refuses the flags refuses it too rather
// than ignore it; the check itself then refuses it without -policies.
func (p PolicyFlags) Set() bool {
	return p.Dir != "" || p.Command != "" || p.Package != ""
}

func bindPolicyFlags(cli *CommandLine, p *PolicyFlags) {
	cli.StringVar(&p.Dir, "policies", "", "Experimental. Check the plan against the policy files in this directory before it is saved or applied, and refuse it if a policy denies it. *.rego files run with the opa program on PATH; *.policy.hcl files are read by choudoufu.").SetDisplay("=dir")
	cli.StringVar(&p.Package, "policy-package", "", "Experimental. The Rego package whose rules -policies reads, such as terraform.policies. Defaults to main.").SetDisplay("=name")
	cli.StringVar(&p.Command, "policy-command", "", "Experimental. Check the plan with this command before it is saved or applied: the command reads the plan's JSON on stdin and prints its denials and warnings as JSON. A denial refuses the plan.").SetDisplay("=command")
}
