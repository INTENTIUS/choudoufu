// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"fmt"

	"github.com/intentius/choudoufu/internal/backend"
	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs/configload"
	"github.com/intentius/choudoufu/internal/encryption"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plans/planfile"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

func ApplyCommander() Command {
	cmd := Command{
		Name:  "apply",
		Short: "Create or update infrastructure",
		Long: `Creates or updates infrastructure according to OpenTofu configuration files in the current directory.

By default, OpenTofu will generate a new plan and present it for your approval before taking any action. You can optionally provide a plan file created by a previous call to "tofu plan", in which case OpenTofu will take the actions described in that plan without any confirmation prompt.`,

		GroupID: MainCommandGroup.ID,
	}

	args := arguments.BindApply(&cmd.CommandLine)
	cmd.Run = func(meta Meta) int {
		return ApplyCommand{meta, false}.Execute(args, views.NewApply(args.View, false, meta.View))
	}

	return cmd
}

func DestroyCommander() Command {
	cmd := Command{
		Name:  "destroy",
		Short: "Destroy previously-created infrastructure",
		Long: `Destroy OpenTofu-managed infrastructure.

This command is a convenience alias for:
    tofu apply -destroy`,

		GroupID: MainCommandGroup.ID,
	}

	args := arguments.BindApplyDestroy(&cmd.CommandLine)
	cmd.Run = func(meta Meta) int {
		return ApplyCommand{meta, true}.Execute(args, views.NewApply(args.View, true, meta.View))
	}

	return cmd
}

// ApplyCommand is a Command implementation that applies a OpenTofu
// configuration and actually builds or changes infrastructure.
type ApplyCommand struct {
	Meta

	// If true, then this apply command will become the "destroy"
	// command. It is just like apply but only processes a destroy.
	Destroy bool
}

func (c ApplyCommand) Execute(args *arguments.Apply, view views.Apply) int {
	var diags tfdiags.Diagnostics
	ctx := c.CommandContext()
	// This is safe to be done since the execution engine contexts are created by ignoring the cancellation from the parent context.
	// internal/backend/local/backend.go
	ctx, cancel := c.InterruptibleContext(ctx)
	defer cancel()
	// -verbose is this fork's, and per-command rather than a view flag: see
	// views.View's verbose field for why it is set here and not by
	// View.Configure. -show-sensitive needs no such line any more, since
	// v1.13.0 moved it onto arguments.View and RunCli's Configure applies it.
	c.View.SetVerbose(args.Verbose)

	ctx = tfdiags.ContextWithLintFilterHints(ctx, args.View.LintInclude, args.View.LintExclude)
	diags = diags.Append(tfdiags.ExperimentalLintWarn(ctx))

	// Check for user-supplied plugin path
	var err error
	if c.pluginPath, err = c.loadPluginPath(); err != nil {
		diags = diags.Append(err)
		view.Diagnostics(diags)
		return 1
	}

	// Load the encryption configuration
	enc, encDiags := c.Encryption(ctx)
	diags = diags.Append(encDiags)
	if encDiags.HasErrors() {
		view.Diagnostics(diags)
		return 1
	}

	// Live mode is switched on by a "live" block in the
	// configuration, never by a flag, so that a run cannot fall back to
	// writing a state file by forgetting one. Without the block this is nil
	// and nothing below changes.
	//
	// It is read before the plan file is loaded because the two are
	// incompatible whatever the file turns out to contain, and a live-mode
	// configuration should hear why rather than hear that its plan file will
	// not parse. For the same reason a working directory that will not load
	// is tolerated when a plan file was named: the file carries its own
	// configuration, so the directory is not evidence about this run.
	//
	// -estate names the estate of a root whose live configuration declares
	// none (live_run_estate.go). A saved plan made that way records the
	// name, and its apply runs under it: with no flag the file's name is
	// used, and a flag naming another is the same refusal as a plan file
	// for another estate.
	runEstate, runEstateFrom, estateDiags := c.applyRunEstate(args, enc)
	diags = diags.Append(estateDiags)
	if estateDiags.HasErrors() {
		view.Diagnostics(diags)
		if diagsHaveSummary(estateDiags, summaryApprovalWrongEstate) {
			return ExitApprovalRefused
		}
		return 1
	}
	c.useRunEstate(runEstate)
	liveCfg, liveDiags := c.liveSettings(ctx, args.PlanPath != "")
	diags = diags.Append(liveDiags)
	if liveDiags.HasErrors() {
		view.Diagnostics(diags)
		return 1
	}
	if moreDiags := liveRunEstateCheck(liveCfg, runEstate, runEstateFrom); moreDiags.HasErrors() {
		diags = diags.Append(moreDiags)
		view.Diagnostics(diags)
		return 1
	}
	// GitHub issue #878's approval gate. Under a live block a saved plan
	// file is an APPROVAL, not an instruction: it is read here for the
	// change set a human said yes to, and then this run plans the live
	// system for itself. Everything below therefore treats the operation as
	// a plan file was never given - planFile stays nil, so the local backend
	// takes its ordinary path through discovery, projection and stamping -
	// and the comparison happens in a plan guard once the fresh plan exists.
	// See internal/command/live_approval.go.
	var approved *approvedPlan
	approvalRefused := false
	if liveCfg != nil && args.PlanPath != "" {
		var approvalDiags tfdiags.Diagnostics
		approved, approvalDiags = c.readApprovedPlan(ctx, args.PlanPath, liveCfg, enc)
		diags = diags.Append(approvalDiags)
		if approved != nil && c.jointPlanFile != "" {
			approved.Path, approved.Rerun = c.jointPlanFile, c.jointRerun
		}
		if approvalDiags.HasErrors() {
			view.Diagnostics(diags)
			// A file for another estate is the same kind of answer as a
			// mismatched change set - "this artifact does not cover this
			// run" - so it earns the same exit status. A file that will not
			// parse is an ordinary failure and keeps 1.
			if diagsHaveSummary(approvalDiags, summaryApprovalWrongEstate) {
				return ExitApprovalRefused
			}
			return 1
		}
		// The second plan takes the saved plan's variable values, as
		// upstream's saved-plan apply does (live_approval_vars.go).
		if varDiags := c.useApprovedPlanVariables(approved.Plan); varDiags.HasErrors() {
			diags = diags.Append(varDiags)
			view.Diagnostics(diags)
			return 1
		}
	}

	// A joint plan file whose sensitive values were left out (#2277) is only
	// ever an approval: applied as it is, it would write nulls.
	if c.jointSensitive != nil && approved == nil {
		diags = diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"The joint plan cannot be applied as it is",
			"The joint plan this file carries leaves out its sensitive planned values, so it is applied only as the approval of a plan this apply makes again under the composed root's live block, and that block was not found.",
		))
		view.Diagnostics(diags)
		return 1
	}

	// GitHub issue #2478: the experimental policy check. With neither flag
	// this is nil and says nothing. A saved plan is checked as it was saved;
	// under a live block, where the saved plan is an approval, the plan this
	// apply makes and applies is checked, once the approval has matched it.
	policyRun, policyDiags := c.preparePolicyCheck(ctx, args.Policy)
	diags = diags.Append(policyDiags)
	if policyDiags.HasErrors() {
		view.Diagnostics(diags)
		return 1
	}

	// Attempt to load the plan file, if specified. A live-markers run has
	// already read everything it wants from the file and must not hand it to
	// the operation, so this stays nil there.
	planPath := args.PlanPath
	if liveCfg != nil {
		planPath = ""
	}
	planFile, planDiags := c.LoadPlanFile(planPath, enc)
	diags = diags.Append(planDiags)
	if diags.HasErrors() {
		view.Diagnostics(diags)
		return 1
	}

	// Prepare the backend, passing the plan file if present, and the
	// backend-specific arguments
	be, beDiags := c.PrepareBackend(ctx, planFile, args.State, view.Backend(), enc.State())
	diags = diags.Append(beDiags)
	if diags.HasErrors() {
		view.Diagnostics(diags)
		return 1
	}

	// Build the operation request
	opReq, opDiags := c.OperationRequest(ctx, be, view, args, planFile, enc)
	diags = diags.Append(opDiags)
	if opReq != nil {
		opReq.PolicyCheck = policyRun.backendCheck()
	}

	// GitHub issue #1956: an approved cone plan is replanned as the same
	// cone, and the guard below refuses a plan over any other address set.
	// A plan file with no cone record (a full plan, or a person's -target)
	// applies exactly as it always has.
	var approvedCone *coneSidecar
	var applyCone *liveCone
	if approved != nil && !diags.HasErrors() {
		sc, err := readConeSidecar(args.PlanPath)
		if err != nil {
			diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, "Cannot read the plan file's cone record", err.Error()))
		} else if sc != nil {
			approvedCone = sc
			var coneDiags tfdiags.Diagnostics
			applyCone, coneDiags = coneFromSidecar(sc)
			diags = diags.Append(coneDiags)
			if len(opReq.Targets) == 0 && len(opReq.Excludes) == 0 {
				opReq.Targets = applyCone.targets
			}
		}
	}

	if liveCfg != nil && !diags.HasErrors() {
		diags = diags.Append(c.liveRefusesNewRuntime())
	}
	if liveCfg != nil && !diags.HasErrors() {
		// Never adoption-only: GitHub issue #587's flag is a way of READING
		// a plan, and there is no such thing as applying only the adoption
		// question. arguments.Apply does not carry it and this passes false
		// rather than plumbing one.
		diags = diags.Append(liveBegin(be, opReq, liveCfg, c.View, false, nil, c.liveEstateOutputs(),
			liveRejections(surfaceLiveBlock, args.Operation, args.State, args.View, "", "", "")))
		diags = diags.Append(c.checkAWSProviderVersionSkew())
		if runner := liveRunnerOf(be); runner != nil {
			runner.cone = applyCone
		}
		if approved != nil {
			opReq.PlanGuard = approvalGuard(approved, &approvalRefused)
			// GitHub issue #2277: a joint plan file left out its sensitive
			// planned values; they are checked against its hashes, and put
			// back from this plan, before the approval compares the two.
			if c.jointSensitive != nil {
				opReq.PlanGuard = c.jointSensitive.guard(approved, opReq.PlanGuard, &approvalRefused)
			}
			// GitHub issue #2051: a plan made on other estates' planned
			// outputs also needs those estates to have recorded them.
			if len(approved.EstateOutputsFromPlan) > 0 {
				changeSet := opReq.PlanGuard
				outputs := estateOutputsFromPlanGuard(ctx, approved, c.liveEstateOutputs(), &approvalRefused)
				opReq.PlanGuard = func(plan *plans.Plan, schemas *tofu.Schemas) tfdiags.Diagnostics {
					return outputs(plan, schemas).Append(changeSet(plan, schemas))
				}
			}
			// GitHub issue #1956: the cone half of the approval runs first,
			// around both guards above.
			if approvedCone != nil {
				opReq.PlanGuard = coneApprovalGuard(args.PlanPath, approvedCone.Targets, opReq.PlanGuard, &approvalRefused)
			}
			// Stock's "apply <planfile>" does not prompt: the file is the
			// approval. Matching that is the whole point of admitting the
			// stock form, and a pipeline that has already gated on the plan
			// has nobody at a terminal to answer a second question. The
			// guard above runs before this would matter, so a mismatched
			// file is refused rather than auto-approved.
			opReq.AutoApprove = true
		}
	} else if !diags.HasErrors() {
		// GitHub issue #613. A state-backed run is the one that can propose
		// stripping a migrated estate's ownership markers, because it is the
		// one whose prior state has no record of them. Installed for a
		// saved-plan apply too: the plan file was made by a run this one
		// cannot see. See [statefulMarkerGuard].
		opReq.PlanGuard = statefulMarkerGuard()
	}

	// Before we delegate to the backend, we'll print any warning diagnostics
	// we've accumulated here, since the backend will start fresh with its own
	// diagnostics.
	view.Diagnostics(diags)
	if diags.HasErrors() {
		return 1
	}
	diags = nil

	// Run the operation
	op, diags := c.RunOperation(ctx, be, opReq)
	view.Diagnostics(diags)
	if diags.HasErrors() {
		return 1
	}

	if op.Result != backend.OperationSuccess {
		if approvalRefused {
			return ExitApprovalRefused
		}
		return op.Result.ExitStatus()
	}

	// Render the resource count and outputs, unless those counts are being
	// rendered already in a remote OpenTofu process.
	if rb, isRemoteBackend := be.(BackendWithRemoteTerraformVersion); !isRemoteBackend || rb.IsLocalOperations() {
		view.ResourceCount(args.State.StateOutPath)
		if !c.Destroy && op.State != nil {
			view.Outputs(op.State.RootModule().OutputValues)
		}
	}

	view.Diagnostics(diags)

	if diags.HasErrors() {
		return 1
	}

	return 0
}

func (c *ApplyCommand) LoadPlanFile(path string, enc encryption.Encryption) (*planfile.WrappedPlanFile, tfdiags.Diagnostics) {
	var planFile *planfile.WrappedPlanFile
	var diags tfdiags.Diagnostics

	// Try to load plan if path is specified
	if path != "" {
		var err error
		planFile, err = c.PlanFile(path, enc.Plan())
		if err != nil {
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				fmt.Sprintf("Failed to load %q as a plan file", path),
				fmt.Sprintf("Error: %s", err),
			))
			return nil, diags
		}

		// If the path doesn't look like a plan, both planFile and err will be
		// nil. In that case, the user is probably trying to use the positional
		// argument to specify a configuration path. Point them at -chdir.
		if planFile == nil {
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				fmt.Sprintf("Failed to load %q as a plan file", path),
				"The specified path is a directory, not a plan file. You can use the global -chdir flag to use this directory as the configuration root.",
			))
			return nil, diags
		}

		// If we successfully loaded a plan but this is a destroy operation,
		// explain that this is not supported.
		if c.Destroy {
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"Destroy can't be called with a plan file",
				fmt.Sprintf("If this plan was created using plan -destroy, apply it using:\n  choudoufu apply %q", path),
			))
			return nil, diags
		}
	}

	return planFile, diags
}

func (c *ApplyCommand) PrepareBackend(ctx context.Context, planFile *planfile.WrappedPlanFile, args *arguments.State, backendView views.Backend, enc encryption.StateEncryption) (backend.Enhanced, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics

	// Load the backend
	var be backend.Enhanced
	var beDiags tfdiags.Diagnostics
	if lp, ok := planFile.Local(); ok {
		plan, err := lp.ReadPlan()
		if err != nil {
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"Failed to read plan from plan file",
				fmt.Sprintf("Cannot read the plan from the given plan file: %s.", err),
			))
			return nil, diags
		}
		if plan.Backend.Config == nil {
			// Should never happen; always indicates a bug in the creation of the plan file
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"Failed to read plan from plan file",
				"The given plan file does not have a valid backend configuration. This is a bug in the OpenTofu command that generated this plan file.",
			))
			return nil, diags
		}
		be, beDiags = c.BackendForLocalPlan(ctx, plan.Backend, enc)
	} else {
		// Both new plans and saved cloud plans load their backend from config.
		backendConfig, configDiags := c.loadBackendConfig(ctx, ".")
		diags = diags.Append(configDiags)
		if configDiags.HasErrors() {
			return nil, diags
		}

		be, beDiags = c.Backend(ctx, &BackendOpts{
			Config: backendConfig,
			View:   backendView,
		}, enc)
	}

	diags = diags.Append(beDiags)
	if beDiags.HasErrors() {
		return nil, diags
	}
	return be, diags
}

func (c *ApplyCommand) OperationRequest(
	ctx context.Context,
	be backend.Enhanced,
	view views.Apply,
	applyArgs *arguments.Apply,
	planFile *planfile.WrappedPlanFile,
	enc encryption.Encryption,
) (*backend.Operation, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics

	// Applying changes with dev overrides in effect could make it impossible
	// to switch back to a release version if the schema isn't compatible,
	// so we'll warn about it.
	diags = diags.Append(c.providerDevOverrideRuntimeWarnings())

	// Build the operation
	opReq := c.Operation(ctx, be, view.Backend(), enc)
	opReq.AutoApprove = applyArgs.AutoApprove
	opReq.SuppressForgetErrorsDuringDestroy = applyArgs.SuppressForgetErrorsDuringDestroy
	opReq.ConfigDir = "."
	opReq.PlanMode = applyArgs.Operation.PlanMode
	opReq.Hooks = view.Hooks()
	if c.SystemCfg.E2ETestingFeaturesEnabled {
		opReq.Hooks = append(opReq.Hooks, &e2eTestingApplyHook{})
	}
	opReq.PlanFile = planFile
	opReq.PlanRefresh = applyArgs.Operation.Refresh
	opReq.Targets = applyArgs.Operation.Targets
	opReq.Excludes = applyArgs.Operation.Excludes
	opReq.ForceReplace = applyArgs.Operation.ForceReplace
	opReq.Type = backend.OperationTypeApply
	opReq.View = view.Operation()

	var err error
	opReq.ConfigLoader, err = configload.Initialise(c.configLoader())
	if err != nil {
		diags = diags.Append(fmt.Errorf("Failed to initialize config loader: %w", err))
		return nil, diags
	}

	return opReq, diags
}
