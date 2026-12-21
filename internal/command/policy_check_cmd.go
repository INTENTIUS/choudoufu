// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/command/views"
	policycheck "github.com/intentius/choudoufu/internal/policy"
	"github.com/intentius/choudoufu/internal/tfdiags"
)

// PolicyCheckCommand is "choudoufu policy-check": the experimental policy
// check of -policies, -policy-package and -policy-command (GitHub issues
// #2478 and #2479), run over a plan that already exists. It reads one plan
// document, in the form "show -json PLANFILE" prints, on stdin, from
// terraform, tofu or choudoufu alike. It reads no plan file, configuration,
// state or backend, needs no init, and plans and applies nothing.
// terragucci runs it to evaluate .policy.hcl and Rego over the plan of a
// root planned by any binary (INTENTIUS/terragucci#1578).
//
// The check is the plan-time check's own: the same evaluators through the
// same driver (newPolicyRun, policyRun.judge), so the same refusals, time
// limit and redaction. Sensitive values come from the document's own
// sensitivity fields, which is where the plan-time check reads them too.
//
// Every diagnostic goes to stderr. Under -json, stdout is exactly one
// document, {"denials":[...],"warnings":[...]}, printed when the policies
// ran, and nothing when they could not run or the input was bad; so exit 1
// with a document is a denial and exit 1 without one is an error.
type PolicyCheckCommand struct {
	Meta

	// stdin is where the plan is read; nil means os.Stdin.
	stdin io.Reader
}

// PolicyCheckCommander is policy-check's entry in the new CLI's command
// tree. See [LiveCommanders].
func PolicyCheckCommander() Command {
	return policyCheckCommander(nil)
}

// policyCheckCommander builds the commander; stdin, when non-nil, is what
// the command reads, which is how a test feeds it.
func policyCheckCommander(stdin io.Reader) Command {
	cmd := Command{
		Name:  "policy-check",
		Short: (&PolicyCheckCommand{}).Synopsis(),
		// Under -json stdout is the result document; a usage error must
		// leave it empty (GitHub issue #2488).
		UsageErrorsToStderr: true,
	}
	args := arguments.BindPolicyCheck(&cmd.CommandLine)
	applyLegacyHelp(&cmd, (&PolicyCheckCommand{}).Help())
	cmd.Run = func(meta Meta) int {
		return (&PolicyCheckCommand{Meta: meta, stdin: stdin}).Execute(args)
	}
	return cmd
}

func (c *PolicyCheckCommand) Run(rawArgs []string) int {
	return RunCommand(policyCheckCommander(c.stdin), c.Meta, rawArgs)
}

func (c *PolicyCheckCommand) Execute(args *arguments.PolicyCheck) int {
	ctx, done := c.InterruptibleContext(c.CommandContext())
	defer done()

	var diags tfdiags.Diagnostics
	diags = diags.Append(tfdiags.Sourceless(tfdiags.Warning, policyExperimentalSummary,
		"policy-check is experimental: what it reads and prints may change in a later release."))
	fail := func(more tfdiags.Diagnostics) int {
		c.View.DiagnosticsToStderr(diags.Append(more))
		return 1
	}

	if args.Policy.Dir == "" && args.Policy.Command == "" || args.Policy.DataSources {
		var none tfdiags.Diagnostics
		if args.Policy.Package != "" || args.Policy.DataSources {
			// newPolicyRun's own refusal says why the flag needs -policies,
			// or that policy-check refuses -policy-data-sources.
			_, none = newPolicyRun(ctx, args.Policy, nil)
		} else {
			none = none.Append(tfdiags.Sourceless(tfdiags.Error, policyFailedSummary,
				"policy-check needs -policies=<dir>, -policy-command=<command>, or both."))
		}
		return fail(none)
	}

	planJSON, err := c.readPlan()
	if err != nil {
		return fail(tfdiags.Diagnostics{}.Append(tfdiags.Sourceless(tfdiags.Error, "Invalid plan input", err.Error())))
	}

	run, moreDiags := newPolicyRun(ctx, args.Policy, nil)
	if moreDiags.HasErrors() {
		return fail(moreDiags)
	}
	diags = diags.Append(moreDiags)

	res, moreDiags := run.judge(ctx, planJSON, "A policy that cannot run fails the check.")
	if moreDiags.HasErrors() {
		return fail(moreDiags)
	}
	if res.Denials == nil {
		res.Denials = []policycheck.Finding{}
	}
	if res.Warnings == nil {
		res.Warnings = []policycheck.Finding{}
	}

	out := views.NewPolicyCheck(c.View)
	if args.JSON {
		doc, err := json.Marshal(res)
		if err != nil {
			return fail(tfdiags.Diagnostics{}.Append(tfdiags.Sourceless(tfdiags.Error, policyFailedSummary,
				fmt.Sprintf("The result could not be written as JSON: %s.", err))))
		}
		c.View.DiagnosticsToStderr(diags)
		out.Output(string(doc))
	} else {
		c.View.DiagnosticsToStderr(diags.Append(policyResultDiags(res, "")))
		if !res.Denied() {
			out.Output(policyPassedLine(res))
		}
	}
	if res.Denied() {
		return 1
	}
	return 0
}

func policyPassedLine(res *policycheck.Result) string {
	switch n := len(res.Warnings); n {
	case 0:
		return "Policy check passed."
	case 1:
		return "Policy check passed, with 1 warning."
	default:
		return fmt.Sprintf("Policy check passed, with %d warnings.", n)
	}
}

// readPlan reads stdin and checks that it is one plan document.
func (c *PolicyCheckCommand) readPlan() ([]byte, error) {
	r := c.stdin
	if r == nil {
		if !c.View.StdinPiped() {
			return nil, errors.New("policy-check reads a plan's JSON on stdin, and stdin is a terminal. Pipe the plan in: choudoufu show -json PLANFILE | choudoufu policy-check -policies=DIR")
		}
		r = os.Stdin
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("reading the plan from stdin: %w", err)
	}
	if err := checkPlanDocument(b); err != nil {
		return nil, err
	}
	return b, nil
}

// checkPlanDocument refuses input that is not one plan document in "show
// -json PLANFILE" form. The test: the input is exactly one JSON object, with
// no object anywhere in it holding a key twice, with
// a non-empty string "format_version" and an object "planned_values", which
// every plan document carries (terraform's, tofu's and choudoufu's
// alike, changes or none; "resource_changes" is left out of a plan with no
// changes, so it cannot be the test), and "errored" not true. "show -json"
// of a state has "values" and no "planned_values", so it is refused; so is
// a plan that errored, which the plan-time check never evaluates either.
func checkPlanDocument(b []byte) error {
	const want = `policy-check reads one plan document, as "show -json PLANFILE" prints it`
	if len(bytes.TrimSpace(b)) == 0 {
		return fmt.Errorf("stdin was empty; %s", want)
	}
	// Decoded strictly: a key given twice would be read one way here, and
	// perhaps another way by an evaluator (GitHub issue #2488).
	v, err := policycheck.DecodeStrictJSON(b)
	var dup *policycheck.DuplicateKeyError
	switch {
	case errors.As(err, &dup):
		return fmt.Errorf("stdin is ambiguous: %s; %s", err, want)
	case errors.Is(err, policycheck.ErrTrailingData):
		return fmt.Errorf("stdin holds more than one JSON value; %s", want)
	case err != nil:
		return fmt.Errorf("stdin is not JSON (%s); %s", err, want)
	}
	doc, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("stdin is JSON but not an object; %s", want)
	}
	var missing []string
	if s, _ := doc["format_version"].(string); s == "" {
		missing = append(missing, `"format_version"`)
	}
	if _, ok := doc["planned_values"].(map[string]any); !ok {
		missing = append(missing, `"planned_values"`)
	}
	if len(missing) > 0 {
		hint := ""
		if _, ok := doc["values"]; ok {
			hint = ` It looks like "show -json" of a state, not of a plan.`
		}
		return fmt.Errorf("stdin is not a plan document: it has no %s.%s %s", strings.Join(missing, " or "), hint, want)
	}
	if errored, _ := doc["errored"].(bool); errored {
		return errors.New(`the plan on stdin errored ("errored": true), and a plan that errored is not checked`)
	}
	return nil
}

func (c *PolicyCheckCommand) Help() string {
	return strings.TrimSpace(`
Usage: choudoufu [global options] policy-check [options] < PLAN.json

  Experimental. Checks a plan against your policies, as -policies and
  -policy-command do on plan, and plans and applies nothing. The plan is
  read on stdin, in the form "show -json PLANFILE" prints, from terraform,
  tofu or choudoufu:

    choudoufu show -json p | choudoufu policy-check -policies=./policy

  It reads no plan file, configuration, state or backend, and needs no
  init. Give -policies, -policy-command, or both.

  Exit status: 0 when the policies ran and none denied the plan; 1 when one
  denied it, when a policy could not run, or when stdin is not a plan.
  Every message goes to stderr.

Options:

  -policies=dir        Check the plan against the policy files in this
                       directory: *.rego files with the opa program on
                       PATH, *.policy.hcl files read by choudoufu.

  -policy-package=name The Rego package -policies reads. Defaults to main.

  -policy-command=cmd  Check the plan with this command, which reads the
                       plan's JSON on stdin and prints its denials and
                       warnings as JSON.

  -json                Print {"denials":[...],"warnings":[...]} on stdout
                       when the policies ran, denied or not, and nothing on
                       stdout when they could not run.
`)
}

func (c *PolicyCheckCommand) Synopsis() string {
	return "Experimental: check a plan's JSON on stdin against policies"
}
