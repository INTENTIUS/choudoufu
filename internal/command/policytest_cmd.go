// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/command/views"
	policycheck "github.com/intentius/choudoufu/internal/policy"
	"github.com/intentius/choudoufu/internal/policy/hclpolicy"
	"github.com/intentius/choudoufu/internal/tfdiags"
)

// PolicyTestCommand is "choudoufu policy-test": it runs the .policytest.hcl
// files in a directory against .policy.hcl files (GitHub issue #2496). It
// reads no configuration, state or backend and plans nothing. Each mock
// provider, resource or module that a policy matches is a case; a case
// passes when the matching policies fail and the mock sets expect_failure,
// or pass and it does not.
type PolicyTestCommand struct {
	Meta
}

// PolicyTestCommander is policy-test's entry in the new CLI's command tree.
// See [LiveCommanders].
func PolicyTestCommander() Command {
	cmd := Command{
		Name:  "policy-test",
		Short: (&PolicyTestCommand{}).Synopsis(),
	}
	args := arguments.BindPolicyTest(&cmd.CommandLine)
	applyLegacyHelp(&cmd, (&PolicyTestCommand{}).Help())
	cmd.Run = func(meta Meta) int {
		return (&PolicyTestCommand{Meta: meta}).Execute(args)
	}
	return cmd
}

func (c *PolicyTestCommand) Run(rawArgs []string) int {
	return RunCommand(PolicyTestCommander(), c.Meta, rawArgs)
}

// policyTestInputPrefix is the prefix of the environment variables another
// test runner reads inputs from. policy-test sets inputs only from inputs
// blocks, so it refuses rather than ignore one.
const policyTestInputPrefix = "TFPOLICY_INPUT_"

func (c *PolicyTestCommand) Execute(args *arguments.PolicyTest) int {
	ctx, done := c.InterruptibleContext(c.CommandContext())
	defer done()

	var diags tfdiags.Diagnostics
	diags = diags.Append(tfdiags.Sourceless(tfdiags.Warning, "Policy tests are experimental",
		"policy-test is experimental: what it reads and prints may change in a later release."))
	fail := func(msg string) int {
		c.View.DiagnosticsToStderr(diags.Append(tfdiags.Sourceless(tfdiags.Error, "Policy test failed", msg)))
		return 1
	}

	var set []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, policyTestInputPrefix) {
			set = append(set, strings.SplitN(kv, "=", 2)[0])
		}
	}
	if len(set) > 0 {
		sort.Strings(set)
		return fail(fmt.Sprintf("%s is set, and policy-test does not read inputs from the environment. Unset it, and set the input in an inputs block of the test file.", strings.Join(set, ", ")))
	}

	policiesDir := args.Policies
	if policiesDir == "" {
		policiesDir = "."
	}
	testsDir := args.Tests
	if testsDir == "" {
		testsDir = policiesDir
	}
	policyFiles, err := policycheck.FindFiles(policiesDir, hclpolicy.PolicySuffix)
	if err != nil {
		return fail(err.Error())
	}
	testFiles, err := policycheck.FindFiles(testsDir, hclpolicy.TestSuffix)
	if err != nil {
		return fail(err.Error())
	}
	tests := testFiles[hclpolicy.TestSuffix]
	if len(tests) == 0 {
		return fail(fmt.Sprintf("the directory %s holds no %s files, so there is nothing to run", testsDir, hclpolicy.TestSuffix))
	}

	cwd, _ := os.Getwd()
	display := func(p string) string {
		if cwd != "" {
			if rel, err := filepath.Rel(cwd, p); err == nil && !strings.HasPrefix(rel, "..") {
				return filepath.ToSlash(rel)
			}
		}
		return p
	}

	out := views.NewPolicyCheck(c.View)
	passed, failed, errored := 0, 0, 0
	for _, path := range tests {
		r := hclpolicy.RunTestFile(ctx, path, policyFiles[hclpolicy.PolicySuffix], display)
		if ctx.Err() != nil {
			return fail("policy-test was interrupted.")
		}
		out.Output(display(path))
		if r.Err != nil {
			errored++
			out.Output("  error")
			diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, "Policy test file could not run", r.Err.Error()))
			continue
		}
		if len(r.Cases) == 0 {
			// A file with no case tests nothing; it fails rather than pass
			// unseen.
			errored++
			out.Output("  error: no mock in this file matches a policy")
			diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, "Policy test file tests nothing",
				fmt.Sprintf("%s: no mock provider, resource or module in it matches a policy it tests.", display(path))))
			continue
		}
		for _, tc := range r.Cases {
			if tc.Passed() {
				passed++
				if tc.ExpectFailure {
					out.Output(fmt.Sprintf("  %s: pass (failed as expected)", tc.Name))
				} else {
					out.Output(fmt.Sprintf("  %s: pass", tc.Name))
				}
				continue
			}
			failed++
			if tc.ExpectFailure {
				out.Output(fmt.Sprintf("  %s: fail: expected a policy to fail, and none did", tc.Name))
				continue
			}
			out.Output(fmt.Sprintf("  %s: fail: expected the policies to pass, and they failed:", tc.Name))
			for _, f := range tc.Failures {
				out.Output(fmt.Sprintf("      %s: %s", f.Rule, f.Message))
			}
		}
	}
	summary := fmt.Sprintf("%d passed, %d failed", passed, failed)
	if errored > 0 {
		summary += fmt.Sprintf(", %d test files could not run", errored)
	}
	out.Output(summary + ".")
	c.View.DiagnosticsToStderr(diags)
	if failed > 0 || errored > 0 {
		return 1
	}
	return 0
}

func (c *PolicyTestCommand) Help() string {
	return strings.TrimSpace(`
Usage: choudoufu [global options] policy-test [options]

  Experimental. Runs the .policytest.hcl files in a directory against the
  .policy.hcl files they test, with mock providers, resources, data sources
  and modules. It reads no configuration, state or backend, and plans and
  applies nothing.

  A test file's policytest block may name its targets, policy files or
  directories relative to the test file; without targets it tests every
  .policy.hcl file under -policies. Inputs are set with inputs blocks in
  the test file.

  Exit status: 0 when every case passed; 1 when a case failed or a test
  file could not run.

Options:

  -policies=dir  The directory of .policy.hcl files to test. Defaults to
                 the current directory.

  -tests=dir     The directory of .policytest.hcl files to run. Defaults
                 to the -policies directory.
`)
}

func (c *PolicyTestCommand) Synopsis() string {
	return "Experimental: run .policytest.hcl files against .policy.hcl files"
}
