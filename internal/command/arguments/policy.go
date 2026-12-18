// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package arguments

import (
	"github.com/urfave/cli/v3"
)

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
	bindPolicyFlagsOnce(cli, p,
		"Experimental. Check the plan against the policy files in this directory before it is saved or applied, and refuse it if a policy denies it. *.rego files run with the opa program on PATH; *.policy.hcl files are read by choudoufu.",
		"Experimental. The Rego package whose rules -policies reads, such as terraform.policies. Defaults to main.",
		"Experimental. Check the plan with this command before it is saved or applied: the command reads the plan's JSON on stdin and prints its denials and warnings as JSON. A denial refuses the plan.",
	)
}

// bindPolicyFlagsOnce registers the three policy flags so that giving one of
// them twice is an error (GitHub issue #2494). A plain string flag keeps the
// last value, so `-policies=a -policies=b` would check b alone and say
// nothing about a: a plan could pass with a policy directory never read.
func bindPolicyFlagsOnce(c *CommandLine, p *PolicyFlags, dirUsage, packageUsage, commandUsage string) {
	stringVarOnce(c, &p.Dir, "policies", dirUsage).SetDisplay("=dir")
	stringVarOnce(c, &p.Package, "policy-package", packageUsage).SetDisplay("=name")
	stringVarOnce(c, &p.Command, "policy-command", commandUsage).SetDisplay("=command")
}

// stringVarOnce is [CommandLine.StringVar] for a flag that may be given once:
// a second one is a parse error that names the flag.
func stringVarOnce(c *CommandLine, p *string, name string, usage string) *Flag {
	f := c.Flag(&Flag{Name: name, Usage: usage})
	f.Cli = func() cli.Flag {
		return &cli.StringFlag{Name: f.Name, Category: f.GroupID, DefaultText: f.Display, Local: true, Usage: f.Usage, Hidden: f.Hidden, Destination: p, OnlyOnce: true}
	}
	return f
}
