// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/command/jsonplan"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/engine/forkport/checkrules"
	"github.com/intentius/choudoufu/internal/engine/forkport/sensitive"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plugins"
	policycheck "github.com/intentius/choudoufu/internal/policy"
	"github.com/intentius/choudoufu/internal/policy/cmdpolicy"
	"github.com/intentius/choudoufu/internal/policy/hclpolicy"
	"github.com/intentius/choudoufu/internal/policy/regopolicy"
	"github.com/intentius/choudoufu/internal/states/statefile"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

// The experimental policy check (GitHub issue #2478): -policies and
// -policy-command on plan, apply and destroy.
//
// This is not the ownership "policy" block inside a live block
// (internal/configs/live.go); every message here says "policy check" or
// names the flag.

// policyKinds are the file kinds a -policies directory may hold, and the
// evaluator for each. regoPackage is -policy-package, already validated, or
// "" for package main. dataSources, when not nil, answers
// core::getdatasource in .policy.hcl files; when nil the function is
// refused.
//
// A kind whose New is nil would be recognised and refused, so a directory
// holding such a file is refused rather than having it ignored; every kind
// listed here has an evaluator.
func policyKinds(regoPackage string, dataSources hclpolicy.DataSourceReader) []policycheck.Kind {
	newHCL := hclpolicy.New
	if dataSources != nil {
		newHCL = func() policycheck.Evaluator { return hclpolicy.NewWithDataSources(dataSources) }
	}
	return []policycheck.Kind{
		{Suffix: ".rego", New: func() policycheck.Evaluator { return regopolicy.NewPackage(regoPackage) }},
		{Suffix: ".policy.hcl", New: newHCL},
	}
}

// policyTimeout is the time limit on one policy check, which runs while the
// state lock is held. A variable so tests can shorten it.
var policyTimeout = 2 * time.Minute

const (
	policyExperimentalSummary = "Policy checks are experimental"
	policyDeniedSummary       = "Policy check denied the plan"
	policyFailedSummary       = "Policy check failed"
	policyWarningSummary      = "Policy check warning"
	policyUnavailableSummary  = "Policy check unavailable"
)

// policyRun is a prepared policy check for one run.
type policyRun struct {
	check *policycheck.Check

	// dataSources is -policy-data-sources' reader, nil without the flag.
	dataSources *policyDataSources
}

// preparePolicyCheck reads the policy flags. With neither flag it returns
// nil and no diagnostics, and the run is exactly what it was. Otherwise it
// returns the experimental warning and, unless something refuses, the
// prepared check: the directory read, the evaluators built, and each one's
// preflight (opa installed, files that parse) run.
func (m *Meta) preparePolicyCheck(ctx context.Context, flags arguments.PolicyFlags) (*policyRun, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	if !flags.Set() {
		return nil, diags
	}
	diags = diags.Append(tfdiags.Sourceless(tfdiags.Warning, policyExperimentalSummary,
		"-policies and -policy-command are experimental: what they read and print may change in a later release. A plan a policy denies is refused, and a policy that cannot run refuses the plan too."))

	if moreDiags := policyRefusesNewRuntime(); moreDiags.HasErrors() {
		return nil, diags.Append(moreDiags)
	}

	var lib plugins.Library
	if flags.DataSources {
		var err error
		lib, err = m.pluginsForDir(".")
		if err != nil {
			return nil, diags.Append(tfdiags.Sourceless(tfdiags.Error, policyFailedSummary,
				fmt.Sprintf("-policy-data-sources needs the root module's providers, which cannot be read: %s.", err)))
		}
	}
	run, moreDiags := newPolicyRun(ctx, flags, lib)
	return run, diags.Append(moreDiags)
}

// newPolicyRun checks the flags against each other, reads the policy
// directory, builds the evaluators and runs each one's preflight. It is
// shared by the plan-time check and policy-check, so both refuse the same
// things. lib is the root module's provider plugins for
// -policy-data-sources, nil for policy-check, which refuses that flag.
func newPolicyRun(ctx context.Context, flags arguments.PolicyFlags, lib plugins.Library) (*policyRun, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	failed := func(msg string) (*policyRun, tfdiags.Diagnostics) {
		return nil, diags.Append(tfdiags.Sourceless(tfdiags.Error, policyFailedSummary, msg))
	}
	if flags.Package != "" {
		if flags.Dir == "" {
			return failed("-policy-package names the Rego package read from the -policies directory, and -policies was not given.")
		}
		if err := regopolicy.ValidatePackage(flags.Package); err != nil {
			return failed(err.Error())
		}
	}
	var dataSources *policyDataSources
	if flags.DataSources {
		if lib == nil {
			return failed("-policy-data-sources is not available on policy-check: it reads a plan on stdin and runs no provider, so core::getdatasource cannot read. Pass the flag to \"choudoufu plan\" or \"choudoufu apply\" instead.")
		}
		if flags.Dir == "" {
			return failed("-policy-data-sources lets core::getdatasource in the -policies directory's *.policy.hcl files read data sources, and -policies was not given.")
		}
		dataSources = newPolicyDataSources(lib)
	}
	if flags.Dir == "" && flags.Command == "" {
		return failed("Give -policies=<dir>, -policy-command=<command>, or both.")
	}

	var reader hclpolicy.DataSourceReader
	if dataSources != nil {
		reader = dataSources
	}
	check, err := policycheck.Prepare(policycheck.Config{
		Dir:        flags.Dir,
		Command:    flags.Command,
		Kinds:      policyKinds(flags.Package, reader),
		NewCommand: cmdpolicy.New,
	})
	if err != nil {
		return failed(err.Error())
	}
	if flags.Package != "" && !slices.Contains(check.Evaluators(), regopolicy.New().Name()) {
		// The flag would be ignored; refuse it instead.
		return failed(fmt.Sprintf("-policy-package=%s names a Rego package, and the policy directory %s holds no *.rego files.", flags.Package, flags.Dir))
	}
	if dataSources != nil && !slices.Contains(check.Evaluators(), hclpolicy.New().Name()) {
		return failed(fmt.Sprintf("-policy-data-sources lets core::getdatasource in *.policy.hcl files read data sources, and the policy directory %s holds no *.policy.hcl files.", flags.Dir))
	}
	pctx, cancel := context.WithTimeout(ctx, policyTimeout)
	defer cancel()
	if err := check.Preflight(pctx); err != nil {
		return failed(err.Error())
	}
	return &policyRun{check: check, dataSources: dataSources}, diags
}

// policyRefusesNewRuntime refuses the policy flags on the new runtime
// (TOFU_X_EXPERIMENTAL_RUNTIME) when its plan JSON would be incomplete. The
// new runtime's plan carries checks and sensitive marks through the fork
// ports checkrules and sensitive; with either port switched off the plan's
// JSON lacks them, so a policy would judge an incomplete plan and the
// redaction would miss values.
func policyRefusesNewRuntime() tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics
	if !tofu.ExperimentalRuntimeEnabled() {
		return diags
	}
	var off []string
	if !checkrules.Enabled() {
		off = append(off, "checks and conditions")
	}
	if !sensitive.Enabled() {
		off = append(off, "sensitive values")
	}
	if len(off) == 0 {
		return diags
	}
	return diags.Append(tfdiags.Sourceless(tfdiags.Error, policyUnavailableSummary, fmt.Sprintf(
		"TOFU_X_EXPERIMENTAL_RUNTIME is set and the new runtime's support for %s is switched off, so its plan's JSON form would leave them out and a policy would judge an incomplete plan. Unset the switch, or TOFU_X_EXPERIMENTAL_RUNTIME, to use the policy flags.",
		strings.Join(off, " and "))))
}

// backendCheck is the [backend.Operation.PolicyCheck] for this run.
func (p *policyRun) backendCheck() func(ctx context.Context, plan *plans.Plan, config *configs.Config, schemas *tofu.Schemas) tfdiags.Diagnostics {
	if p == nil {
		return nil
	}
	return p.evaluate
}

// evaluate judges a plan: its JSON form, as "show -json" prints it, goes to
// every evaluator, under the time limit. Denials and errors are error
// diagnostics; warnings are warnings. Every message has the plan's
// sensitive values replaced.
func (p *policyRun) evaluate(ctx context.Context, plan *plans.Plan, config *configs.Config, schemas *tofu.Schemas) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics
	planJSON, err := marshalPlanForPolicy(config, plan, schemas)
	if err != nil {
		return diags.Append(tfdiags.Sourceless(tfdiags.Error, policyFailedSummary,
			fmt.Sprintf("The plan's JSON form, which the policies read, could not be built: %s.", err)))
	}
	if p.dataSources != nil {
		p.dataSources.begin(config)
	}
	res, moreDiags := p.judge(ctx, planJSON, "A policy that cannot run refuses the plan.")
	if moreDiags.HasErrors() {
		return diags.Append(moreDiags)
	}
	return policyResultDiags(res, "Nothing was saved or applied.")
}

// marshalPlanForPolicy builds the plan's JSON form. A panic while building it
// is returned as an error, so that a plan the JSON form cannot express
// refuses the check with a message instead of ending the process: the
// experimental runtime can plan values the JSON form does not yet read
// (#2493's CI run found one on a live plan).
func marshalPlanForPolicy(config *configs.Config, plan *plans.Plan, schemas *tofu.Schemas) (out []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("building it stopped with %v", r)
		}
	}()
	return jsonplan.Marshal(config, plan, statefile.New(plan.PriorState, "", 0), schemas)
}

// judge runs every evaluator over a plan's JSON form, under the time limit,
// and returns the result with the plan's sensitive values replaced, or an
// error diagnostic (also redacted) when a policy could not run. failNote
// ends the error's detail.
func (p *policyRun) judge(ctx context.Context, planJSON []byte, failNote string) (*policycheck.Result, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	doc, err := policycheck.DecodePlan(planJSON)
	if err != nil {
		return nil, diags.Append(tfdiags.Sourceless(tfdiags.Error, policyFailedSummary,
			fmt.Sprintf("The plan's JSON form does not decode: %s.", err)))
	}
	redactor := policycheck.NewRedactor(doc)

	ctx, cancel := context.WithTimeout(ctx, policyTimeout)
	defer cancel()
	res, err := p.check.Run(ctx, planJSON)
	if p.dataSources != nil {
		// The providers the reads started stop here, and what the data
		// sources returned as sensitive is redacted like the plan's.
		redactor.Add(p.dataSources.end(ctx)...)
	}
	if err != nil {
		return nil, diags.Append(tfdiags.Sourceless(tfdiags.Error, policyFailedSummary,
			redactor.Redact(err.Error())+"\n\n"+failNote))
	}
	return redactor.RedactResult(res), diags
}

// policyResultDiags turns a redacted result into diagnostics: one warning per
// warning finding, and one error listing every denial, ending with
// deniedNote when it is not empty.
func policyResultDiags(res *policycheck.Result, deniedNote string) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics
	for _, w := range res.Warnings {
		diags = diags.Append(tfdiags.Sourceless(tfdiags.Warning, policyWarningSummary, policyFindingLine(w)))
	}
	if len(res.Denials) > 0 {
		lines := make([]string, 0, len(res.Denials))
		for _, d := range res.Denials {
			lines = append(lines, "  - "+policyFindingLine(d))
		}
		noun := "denial"
		if len(res.Denials) != 1 {
			noun = "denials"
		}
		detail := fmt.Sprintf("%d %s:\n%s", len(res.Denials), noun, strings.Join(lines, "\n"))
		if deniedNote != "" {
			detail += "\n\n" + deniedNote
		}
		diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, policyDeniedSummary, detail))
	}
	return diags
}

func policyFindingLine(f policycheck.Finding) string {
	var b strings.Builder
	b.WriteString(f.Rule)
	if f.Resource != "" {
		b.WriteString(" (")
		b.WriteString(f.Resource)
		b.WriteString(")")
	}
	b.WriteString(": ")
	b.WriteString(f.Message)
	return b.String()
}

// policyFlagsRefused is the refusal for a policy flag on a run that cannot
// check a plan with it.
func policyFlagsRefused(where, why string) tfdiags.Diagnostics {
	return tfdiags.Diagnostics{}.Append(tfdiags.Sourceless(tfdiags.Error, policyUnavailableSummary,
		fmt.Sprintf("-policies and -policy-command are not available %s: %s", where, why)))
}
