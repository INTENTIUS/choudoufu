// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hcldec"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/backend"
	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/encryption"
	"github.com/intentius/choudoufu/internal/live/check"
	"github.com/intentius/choudoufu/internal/live/dataread"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/live/foreign"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/lint"
	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/live/policy"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/live/providerscope"
	"github.com/intentius/choudoufu/internal/live/strict"
	"github.com/intentius/choudoufu/internal/live/substrate"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plugins"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
	"github.com/intentius/choudoufu/pkg/azsweep"
	"github.com/intentius/choudoufu/pkg/cloudcontrol"
	"github.com/intentius/choudoufu/pkg/gcpsweep"
	"github.com/intentius/choudoufu/pkg/kubesweep"
	"github.com/intentius/choudoufu/pkg/registry"
	"github.com/intentius/choudoufu/pkg/staterecord"
	tfversion "github.com/intentius/choudoufu/version"
)

// LivePlanCommand plans a configuration with no authoritative state: no
// backend, no lock. Prior state is a projection, rebuilt by reading the
// live system at the start of the run and discarded when the run ends -
// this standalone command neither reads nor writes the #685 state cache,
// which belongs to plain plan/apply's LiveRun seam (live_mode.go's
// runner wires it); a diagnostic command that wrote the cache would
// overwrite the last real run's snapshot with its own.
//
// The pipeline is lint -> identity -> discovery -> projection -> the ordinary
// plan engine:
//
//  1. The configuration is loaded exactly as the plan command loads it, and
//     no backend is prepared. There is deliberately no state manager of any
//     kind, not even an in-memory one, because there is no operation here
//     that reads or writes a state snapshot: the prior state is passed to
//     [tofu.Context.Plan] as a value and the resulting plan is rendered and
//     dropped. Avoiding the backend rather than stubbing it is what makes
//     "no state was read or written" a structural property instead of a
//     promise, and it is why this command works in a directory whose backend
//     was never initialized.
//  2. The providers the configuration names are launched from the ordinary
//     plugin library (the providercache that "choudoufu init" populated),
//     unconfigured, far enough to read their resource identity schemas.
//  3. [lint.CheckWith] decides whether the configuration is in the live-mode
//     subset at all, with those schemas in hand: a type absent from the v0
//     admission table still passes when the schemas describe it completely
//     enough (see [identity.SynthesizeTypeIdentity]), and a refused type is
//     explained in the identity layer's own words. Any remaining issue is
//     fatal.
//  4. [identity.Resolve] classifies every instance, from the same schemas
//     lint just used. Error diagnostics are fatal, because a partial
//     identity map plans creates for things that already exist. The
//     providers are configured only later, once a projection needs to make
//     provider calls.
//  5. [discovery.Discover] lists the live resources of every type that has an
//     instance waiting on marker discovery, binds the ones carrying this
//     estate's markers, and - because it is asked for unclaimed resources
//     too - brings back everything of those types that carries no marker at
//     all. A count block's instances are bound as a set rather than one
//     address at a time, so the live members past the declared count come
//     back at the instance addresses above it and the plan below destroys
//     them the way it destroys any shrunken count's leftovers. When the
//     estate's managed resources span more than one provider configuration
//     (aliased providers, typically multi-region), liveDiscover runs
//     this step once per distinct provider configuration and
//     [discovery.Merge] combines the results into one, so this step still
//     reads as "discovery ran" even though it may have run several times
//     under the hood (issue #69).
//  6. [foreign.Classify] sorts those unclaimed resources into foreign, bind
//     candidate and other-estate, and reports the owned resources sitting at a
//     for_each key the configuration no longer declares as rename candidates.
//     All of it goes into one section.
//     Nothing it finds is ever fed back into the run: an unclaimed resource
//     has no declared address, so it never enters the prior state, and the
//     plan engine has nothing to propose destroying. That is the protection
//     property, and it holds by construction rather than by a filter someone
//     has to remember to apply.
//  7. [projection.BuildFrom] materializes the prior state from the merged
//     resolutions, admitting a live object only when it carries this estate's
//     ownership marker or discovery already bound it by one. That check is
//     what keeps a client-named resource - whose identity comes out of the
//     configuration and which therefore never passes through step 5 or step 6
//     at all - from being adopted on the strength of a name. Whatever it could
//     not read, and whatever it refused, is reported in its own section above
//     the plan, which is the transparency surface for "why does this plan
//     propose a create".
//  8. [stamp.Stamp] injects this estate's ownership markers into every
//     taggable resource whose configuration does not already declare them, by
//     rewriting the resource bodies before the plan reads them. That is what
//     makes markers a property of the tool rather than of the author's
//     discipline: the plan below shows the tags being added, and an apply of
//     it writes them. A marker the configuration declares and this run
//     disagrees with is fatal rather than overwritten. Count instances also
//     get their tofu-slot tag here, from the assignment discovery worked out
//     in step 5 - which is why stamping runs after discovery and not before.
//  9. The plan runs with refresh disabled, because the projection was built
//     from live reads moments earlier and refreshing it would read every
//     object a second time to learn the same thing.
type LivePlanCommand struct {
	Meta

	// fromPlan is set when plain "choudoufu plan -json" handed this run
	// over (PlanCommand.run), so the run is plan's and takes plan's policy
	// flags (GitHub issue #2478). "choudoufu live-plan" refuses them.
	fromPlan bool

	// policy is the prepared policy check of a run that passed a policy
	// flag, or nil.
	policy *policyRun
}

// LivePlanCommander is live-plan's entry in the new CLI's command tree
// ([RootCommander]). The legacy CLI reaches the same Execute through
// [LivePlanCommand.Run].
func LivePlanCommander() Command {
	cmd := Command{
		Name:  "live-plan",
		Short: (&LivePlanCommand{}).Synopsis(),
	}

	args := arguments.BindLivePlan(&cmd.CommandLine)
	applyLegacyHelp(&cmd, (&LivePlanCommand{}).Help())
	cmd.Run = func(meta Meta) int {
		return (&LivePlanCommand{Meta: meta}).Execute(args)
	}
	return cmd
}

func (c *LivePlanCommand) Run(rawArgs []string) int {
	return RunCommand(LivePlanCommander(), c.Meta, rawArgs)
}

// Execute runs live-plan over already-parsed arguments. Its view is built
// here rather than handed in, unlike most Execute methods in this package,
// because which view it may build depends on -json in a way the caller
// cannot settle: see jsonRequested below.
func (c *LivePlanCommand) Execute(args *arguments.LivePlan) int {
	ctx := c.CommandContext()
	var diags tfdiags.Diagnostics

	// See liveEstateName for what -estate is for and what happens when
	// it is absent. Options this command cannot honor are rejected below
	// rather than silently ignored.
	estateFlag := args.Estate

	c.View.SetVerbose(args.Verbose)

	// jsonRequested is read before view is built, from the untouched
	// args.View, because view itself is never allowed to become
	// [views.NewPlan]'s ViewJSON branch here: constructing a [views.PlanJSON]
	// calls [views.NewJSONView], which prints an NDJSON "version" message
	// the instant it exists - before this command even knows whether the
	// run will reach a plan at all, let alone which surface it is on. That
	// message belongs to the general UI-message stream every other "-json"
	// command in this package speaks, and GitHub issue #788's document is
	// deliberately not one more line of that stream: it is a single object,
	// printed once, and only once the run has something to say (see
	// [views.LivePlanDocument]'s own doc comment).
	// renderOpts is a copy for exactly that reason - forced Human whatever
	// -json asked for, so this command's own diagnostics and (for a
	// surface or an error this issue does not touch) its ordinary
	// human-readable plan keep rendering exactly as they always have. The
	// document itself is [LivePlanJSON.Document]'s job, called from
	// [LivePlanCommand.livePlan] below.
	jsonRequested := args.View.ViewType == arguments.ViewJSON
	renderOpts := *args.View
	renderOpts.ViewType = arguments.ViewHuman
	// GitHub issue #894's stream half. Under -json this command's stdout
	// carries exactly one thing - the document, printed by liveView
	// below over the REAL streams - so every human-prose renderer built
	// here is given a view whose stdout IS stderr instead. Forcing
	// renderOpts to Human above was never enough on its own: the plan view
	// also supplies [views.UiHook] through view.Hooks(), and that hook
	// prints its per-instance lines to streams.Stdout unconditionally, so
	// a configuration with a data source put "data.x.y: Reading..." on
	// stdout ahead of the document and a consumer piping stdout into a
	// JSON parser failed on the first one. See [views.View.StdoutOnStderr].
	renderView := c.View
	if jsonRequested || args.Resource != nil {
		// GitHub issue #2245: -resource's stdout is the drift stream, so it
		// takes the same route.
		renderView = c.View.StdoutOnStderr()
	}
	view := views.NewPlan(&renderOpts, renderView)

	var err error
	if c.pluginPath, err = c.loadPluginPath(); err != nil {
		diags = diags.Append(err)
		view.Diagnostics(diags)
		return 1
	}

	c.Meta.input = args.View.InputEnabled
	c.Meta.parallelism = args.Operation.Parallelism
	c.Meta.variableArgs = args.Vars.All()

	// GitHub issue #2478: the policy flags belong to plan. They reach this
	// command when "choudoufu plan -json" under a live block hands its run
	// here (fromPlan); "choudoufu live-plan" refuses them.
	if args.Policy.Set() {
		if !c.fromPlan {
			diags = diags.Append(policyFlagsRefused("on live-plan", "they check the plan of \"choudoufu plan\", \"apply\" and \"destroy\". Run \"choudoufu plan\" with the flag instead."))
			view.Diagnostics(diags)
			return 1
		}
		var policyDiags tfdiags.Diagnostics
		c.policy, policyDiags = c.preparePolicyCheck(ctx, args.Policy)
		diags = diags.Append(policyDiags)
		if policyDiags.HasErrors() {
			view.Diagnostics(diags)
			return 1
		}
	}

	// Alias. When the configuration carries a live block, plain
	// "choudoufu plan" is this pipeline, so this command is that command - down to
	// the flag set, since live-plan's arguments are the plan command's
	// ([arguments.BindLivePlan]) and the delegate is handed them as parsed.
	// The only difference is -estate, which the
	// block replaces: accepting it here would let a run name an estate the
	// configuration disagrees with, which is the ambiguity the block exists
	// to remove.
	//
	// This is as early as the check can happen and no earlier. Reading the
	// configuration means resolving the root module call, which is cached and
	// which needs the -var values above; asking before they are set would
	// answer the rest of the run's questions with the wrong variables.
	//
	// Load errors are tolerated rather than reported: a configuration that
	// will not load is not evidence either way, and the ordinary path below
	// reports the problem in its own voice.
	//
	// GitHub issue #894 put one shape through the alias instead of past it:
	// -json over a configuration that names its own estate. PlanCommand
	// cannot answer that - its pipeline is liveBegin/LiveRun
	// (live_mode.go), which has nothing that builds #788's document - so
	// delegating there refused a document the docs' own recommended
	// configuration shape is the one that could never get. See
	// configDeclaresEstate below.
	var configDeclaresEstate bool
	// Under a live block -estate means what it means on plain plan: the
	// estate of a root whose live configuration declares none, handed to
	// the loader before the configuration is read (live_run_estate.go).
	// With no live block this changes nothing, and the flag keeps its
	// meaning here: the estate whose markers the run looks for.
	c.useRunEstate(estateFlag)
	if settings, _ := c.liveSettings(ctx, true); settings != nil {
		// A configuration that declares its estate keeps it. Half of this
		// conflict is the flag and half is the block; the block is the half
		// with a source range, so it is what the diagnostic points at.
		// Unchanged by #894: two names that can disagree is still the
		// ambiguity the block exists to remove, whatever the output format.
		if moreDiags := liveRunEstateCheck(settings, estateFlag, "-estate"); moreDiags.HasErrors() {
			diags = diags.Append(moreDiags)
			view.Diagnostics(diags)
			return 1
		}
		if !jsonRequested && args.Resource == nil {
			// The plan command's own Execute, handed the plan half of this
			// command's arguments: live-plan's option set is the plan
			// command's plus -resource, and -estate is the plan command's
			// own. Not [PlanCommand.run], whose only job is the opposite
			// alias and which cannot apply here without -json.
			return PlanCommand{Meta: c.Meta}.Execute(args.Plan, views.NewPlan(args.View, c.View))
		}
		// GitHub issue #894's document route. This function's own pipeline
		// ([LivePlanCommand.livePlan]) is the ONLY thing in the fork that
		// builds [views.LivePlanDocument], and it already reads everything
		// a live block carries - record_store, policy, guided discovery -
		// off config.Module.Live rather than off the flag (see its own
		// hintStore, livePolicy and liveApplyGuidedDiscovery call
		// sites, all written this way before this route existed). What it
		// did NOT have was the estate name, because liveEstateFor
		// reads the -estate value and then the tofu-estate tags the
		// configuration stamps, never the live block. Handing it
		// settings.Estate here is exactly what
		// [liveRunner.estateName] already does on the other pipeline,
		// so both pipelines settle the name from the same two sources in
		// the same order, and an empty settings.Estate still falls through
		// to the tag derivation on both.
		//
		// The refusal this replaces (live_mode.go's "Machine-readable
		// output is not available under live resource markers yet") was
		// guarding a real gap rather than an unwired flag - nothing on
		// PlanCommand's pipeline renders the document, and it still does
		// not - so it stays exactly where it is for every other -json run
		// under a live block ("choudoufu apply -json", "-json-into"). What
		// changes is that a plan asking for the document no longer reaches
		// that pipeline at all.
		configDeclaresEstate = true
		estateFlag = settings.Estate
		if estateFlag != "" && !discovery.ValidEstateName(estateFlag) {
			// liveEstateFor would report this too, but as
			// -estate=%q, naming a flag this run never passed. The live
			// block is what named it and the live block has a source
			// range, so this is [liveBegin]'s own wording for the
			// same fact.
			diags = diags.Append(&hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Invalid estate name",
				Detail:   fmt.Sprintf("The live block names estate %q, which does not match the tofu-estate marker grammar in live/MARKERS.md: a lowercase letter followed by lowercase letters, digits or hyphens, at most 128 characters.", estateFlag),
				Subject:  settings.DeclRange.Ptr(),
			})
			view.Diagnostics(diags)
			return 1
		}
	}

	// GitHub issue #2051: this route answers terraform_estate_outputs too.
	if len(args.EstateOutputsFrom) > 0 {
		if moreDiags := c.liveEstateOutputs().usePlanned(args.EstateOutputsFrom); moreDiags.HasErrors() {
			diags = diags.Append(moreDiags)
			view.Diagnostics(diags)
			return 1
		}
	}

	// GitHub issue #2245: -resource plans one resource's cone on this
	// pipeline, on both routes, and prints drift records. It is its own
	// branch from here: see live_plan_resource.go.
	if args.Resource != nil {
		diags = diags.Append(c.providerDevOverrideRuntimeWarnings())
		diags = diags.Append(c.liveStateFileNote())
		diags = diags.Append(c.checkAWSProviderVersionSkew())
		return c.executeResource(ctx, args, estateFlag, renderView, diags)
	}

	// GitHub issue #894. The surface below is [surfaceEstateFlag] on both
	// routes, because it names a pipeline rather than a flag: livePlan is
	// what runs either way, and what it can and cannot honour does not
	// change with where the estate name came from. Two of that surface's
	// refusals explain themselves by "this configuration has no live
	// block", though, which is exactly false on the document route, so
	// both are answered first here in this command's own voice and for
	// this route's own reason. Refusing before liveRejections runs is
	// what keeps its wording off this route entirely and keeps the
	// "-estate" form's own answers byte-identical to what they were.
	if configDeclaresEstate {
		if args.OutPath != "" {
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"-out and -json cannot be combined",
				"-json asks for GitHub issue #788's bound/omissions/unowned document, which is printed instead of the plan; -out asks for a saved plan file, which records the plan itself. This run cannot produce both. Rerun with one of the two: \"choudoufu plan -out=FILE\" under a live block writes the file and \"choudoufu apply FILE\" re-plans the live system against it (GitHub issue #878), and \"choudoufu plan -json\" prints the document.",
			))
		}
		if args.Operation != nil && args.Operation.PlanMode == plans.DestroyMode {
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"-destroy and -json cannot be combined",
				"GitHub issue #788's document is built by calling the planner directly in the normal planning mode, so -destroy here would be accepted and then ignored. Rerun without -json to plan the destroy - \"choudoufu plan -destroy\" and \"choudoufu destroy\" run this same pipeline in destroy mode (GitHub issue #320, ruled in #425) - or without -destroy to get the document.",
			))
		}
		if diags.HasErrors() {
			view.Diagnostics(diags)
			return 1
		}
	}

	// Past the alias, so this run is livePlan's own pipeline for certain,
	// and [surfaceEstateFlag] is the surface whose refusals apply. GitHub issue
	// #619: this check used to run BEFORE the alias above, out of one of two
	// refusal sets that had already drifted apart on -destroy. That put the
	// wrong list in front of a live-block configuration - "choudoufu
	// live-plan -destroy" was refused where "choudoufu plan -destroy" in the
	// same directory ran, from a command whose whole contract is that it IS
	// that command - and printed a -out diagnostic asserting "this
	// configuration has no live block" over one that had a live block. Both
	// go away by asking after the surface is known, from the one list.
	//
	// Rendered through the base view rather than the plan view: one of the
	// things this can still reject is -json-into, and reporting "no JSON
	// output" as JSON-into would be a strange way to say it. -json itself
	// is no longer on this list for livePlan's pipeline - GitHub issue #788
	// gave it a document of its own (see [views.LivePlanDocument] and this
	// function's own jsonRequested handling below) - but liveRejections
	// is the ONE shared list plain "choudoufu plan"/"apply" under a live
	// block use too (surfaceLiveBlock, in plan.go and apply.go), and that
	// pipeline still renders no document: it stays rejected there, so
	// surfaceEstateFlag is what liveRejections switches on to tell the
	// two apart. GitHub issue #894 did not widen the live-block surface's
	// answer; it moved the runs that want a document onto this pipeline,
	// which is the one that has always had that answer.
	//
	// renderView, not c.View: under -json every word this command speaks
	// belongs on stderr (#894).
	if moreDiags := liveRejections(surfaceEstateFlag, args.Operation, args.State, args.View, args.OutPath, args.GenerateConfigPath, ""); moreDiags.HasErrors() {
		renderView.Diagnostics(moreDiags)
		return 1
	}

	// GitHub issue #1956: a cone plan runs on plain plan's pipeline only.
	// The -json document and the -estate form would accept it and plan in
	// full, which is worse than saying so.
	if args.Cone != "" {
		renderView.Diagnostics(tfdiags.Diagnostics{}.Append(tfdiags.Sourceless(tfdiags.Error,
			"-cone is not available with -json or -estate",
			"A cone plan runs as plain \"choudoufu plan -cone=BASE\" under a live block. \"choudoufu live-cone -json BASE\" prints the cone and the guard's verdict as JSON.")))
		return 1
	}

	diags = diags.Append(c.providerDevOverrideRuntimeWarnings())
	diags = diags.Append(c.liveStateFileNote())
	diags = diags.Append(c.checkAWSProviderVersionSkew())

	// -adoption-only and -json are two different reports over the same
	// run (GitHub issue #587's ledger versus #788's document), and nothing
	// says how to render one inside the other: refusing the combination is
	// this file's own rule for exactly this shape of conflict (see
	// planRejectAdoptionOnly's doc comment, "ignoring it would be worse
	// than refusing it") rather than letting one flag silently win.
	// GitHub issue #1197. This form has no live block by definition (see
	// the alias above), but it IS a live-markers run, so only the
	// -adoption-only conflict can apply.
	if moreDiags := planRejectReportFilter(args.Filter, args.AdoptionOnly, true); moreDiags.HasErrors() {
		diags = diags.Append(moreDiags)
		view.Diagnostics(diags)
		return 1
	}

	if jsonRequested && args.AdoptionOnly {
		diags = diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"-adoption-only and -json cannot be combined",
			"-adoption-only asks for the adoption ledger and -json asks for GitHub issue #788's bound/omissions/unowned document; this run cannot produce both reports at once. Rerun with only one of the two flags.",
		))
		view.Diagnostics(diags)
		return 1
	}

	// GitHub issue #587. This is the "-estate" form, which by definition has
	// no live block (a configuration that has one was delegated to
	// PlanCommand above), so the flag is honoured here rather than refused:
	// this pipeline IS a live-markers run. Both halves of the mode are
	// picked here - the ledger renderer, and the wrapper that drops the
	// resource diff.
	//
	// jsonRequested takes the same slot: [views.LivePlanJSON] is
	// [livePlanView]'s own two renderers' sibling rather than a third
	// thing bolted on beside them, because all three satisfy
	// [views.LivePlan] and this command only ever holds one at a time.
	// It is picked here rather than inside livePlanView (live_adoption.go)
	// because that function is GitHub issue #587's own and this issue has no
	// business teaching it a flag #587 never had.
	var liveView views.LivePlan
	switch {
	case jsonRequested:
		liveView = views.NewLivePlanJSON(c.View)
	default:
		liveView = livePlanView(c.View, args.AdoptionOnly, args.Filter)
		if args.AdoptionOnly {
			view = views.NewAdoptionOnlyPlan(view, c.View)
		}
	}

	// preDiags: everything accumulated so far (the three warnings above,
	// plus a parse-time diagnostic from earlier still, if diags carries
	// one that did not already return). livePlan takes it as a SEPARATE
	// argument rather than folding it into its own internal diags, so
	// that this function's own diags = diags.Append(moreDiags) below stays
	// exactly what it always was - moreDiags does not also carry a second
	// copy of preDiags - while [LivePlanDocument]'s own Diagnostics field
	// (built from preDiags plus livePlan's internal diags together, see
	// that function's own tail) still ends up naming everything this
	// command would otherwise have printed as prose.
	preDiags := diags
	code, nextStep, moreDiags := c.livePlan(ctx, args.Plan, estateFlag, view, liveView, preDiags, jsonRequested)
	diags = diags.Append(moreDiags)
	// Skipped under -json on the success path only: [LivePlanDocument]'s
	// own Diagnostics field (built inside livePlan from these same two
	// pieces - preDiags and moreDiags) already told a JSON reader
	// everything this call would otherwise print as human text, and
	// printing both would mean either duplicating it or leaving stdout
	// half prose and half document. On the error path there IS no
	// document (every early return inside livePlan happens exactly when
	// diags.HasErrors() is about to be true - see that function's own
	// early returns), so the diagnostics below are the only account of
	// the failure there is, and they print exactly as they always have.
	if !(jsonRequested && !diags.HasErrors()) {
		view.Diagnostics(diags)
	}
	if diags.HasErrors() {
		return 1
	}
	// Ordered as a stock plan orders it: the plan, then the diagnostics
	// gathered along the way, then the next-step hint. Skipped outright
	// under -json: the hint is an interactive nudge toward -out, which
	// this command already refuses (liveRejections, above), and
	// [LivePlanDocument] is what a script reads instead of a hint meant
	// for a human's next keystroke.
	if nextStep && !jsonRequested {
		view.Operation().PlanNextStep("", "")
	}
	return code
}

// livePlan runs the pipeline and returns the exit code the run earns if
// no diagnostics turn out to be errors, along with whether the caller should
// print the next-step hint. Diagnostics accumulated along the way are returned
// rather than rendered, except for the plan itself, which is rendered here so
// that it appears before the trailing diagnostics exactly as it does in a
// stock plan.
func (c *LivePlanCommand) livePlan(ctx context.Context, args *arguments.Plan, estateFlag string, view views.Plan, liveView views.LivePlan, preDiags tfdiags.Diagnostics, jsonRequested bool) (int, bool, tfdiags.Diagnostics) {
	// When the live read starts: the -json document's observed_at (#2285).
	readStart := time.Now().UTC()
	var diags tfdiags.Diagnostics

	// GitHub issue #626's knob, resolved once here and used by both of this
	// function's read paths - the projection built below and the
	// provider-configuration fixpoint's own [projection.ReadInstances] calls,
	// which [liveProviderDataReads] takes it as an argument for. Once,
	// because resolving it at each construction site would report a bad
	// setting twice; here, because reading an environment variable costs
	// nothing and a setting this run cannot honour should be refused before a
	// provider process is started or a single live call is made. See
	// [readParallelismSetting] for the setting, the refusal and the default
	// decision.
	if moreDiags := c.liveRefusesNewRuntime(); moreDiags.HasErrors() {
		return 1, false, diags.Append(moreDiags)
	}

	readPar, readParDiags := readParallelismSetting()
	diags = diags.Append(readParDiags)
	if readParDiags.HasErrors() {
		return 1, false, diags
	}

	config, cfgDiags := c.loadConfig(ctx, ".")
	diags = diags.Append(cfgDiags)
	if cfgDiags.HasErrors() {
		return 1, false, diags
	}

	enc, encDiags := c.Encryption(ctx)
	diags = diags.Append(encDiags)
	if encDiags.HasErrors() {
		return 1, false, diags
	}

	coreOpts, err := c.contextOpts(ctx)
	if err != nil {
		diags = diags.Append(err)
		return 1, false, diags
	}
	coreOpts.Hooks = view.Hooks()
	ctx = encryption.ContextWithEncryption(ctx, enc)

	// GitHub issue #388's plan-node seam, on by default since 2026-08-25 and
	// opted out of with CHOUDOUFU_NODE_RESOLVE=0 (see
	// internal/command/live_mode.go's nodeResolveEnabled, which this
	// command shares - the flag is a build-migration switch, not a
	// property of one pipeline). This is the "-estate" flag form's own
	// seam: it never goes through liveBegin/backend_local.go's
	// LiveRun at all (see this file's own doc comment), so it needs
	// the identical construct-empty-then-populate wiring live_mode.go
	// uses, independently. Constructed here, before tofu.NewContext, for
	// the same reason: this is the last point coreOpts can still be
	// mutated.
	//
	// GitHub issue #388's stamp half rides the same object but, since
	// GitHub issue #644, NOT the same flag: the HCL-rewriting stamp that
	// used to write markers for an opted-out run is gone, so gating the
	// adjuster would leave that run with no marker writer at all. See
	// live_mode.go's identical wiring for the whole argument, and
	// [projection.NodeResolver.AdjustConfigValue]'s own doc comment for why
	// one resolver serves both interfaces.
	resolver := &projection.NodeResolver{}
	coreOpts.ConfigValueAdjuster = resolver
	if nodeResolveEnabled() {
		coreOpts.ResourceIdentityResolver = resolver
	}

	// Built here rather than just before the plan, where it used to be,
	// because the targeting scope below is read off the plan graph and the
	// plan graph is this object's to build. Constructing it starts nothing:
	// provider processes are launched lazily, when a schema is first asked
	// for, so an untargeted run pays exactly what it paid before.
	tfCtx, ctxDiags := tofu.NewContext(coreOpts)
	diags = diags.Append(ctxDiags)
	if ctxDiags.HasErrors() {
		return 1, false, diags
	}
	// Every later read of tfCtx (the scope, the schemas, the root outputs,
	// the plan) happens inside this function, so its providers go down when
	// it returns, on every path.
	defer func() {
		if err := tfCtx.Close(context.WithoutCancel(ctx)); err != nil {
			log.Printf("[WARN] live-plan: closing the provider plugins: %s", err)
		}
	}()

	// GitHub issue #352's targeting scope, and nil unless this run passed
	// -target or -exclude. See [liveTargetScope].
	scope, scopeDiags := liveTargetScope(ctx, tfCtx, config, args.Operation.Targets, args.Operation.Excludes)
	diags = diags.Append(scopeDiags)
	if scopeDiags.HasErrors() {
		return 1, false, diags
	}

	provs := newProjectionProviders(config, coreOpts.Plugins)

	// Read once and handed to both the subset check and resolution below, so
	// that a type the schemas admit reads the same answer at both points.
	// Named apart from the tofu.Schemas the plan itself reads further down -
	// same provider processes, a different shape - so the two never collide.
	resourceSchemas := provs.resourceSchemas(ctx)

	// Subset check first: a configuration outside the live-mode subset has
	// to fail with an explanation rather than as a confusing plan. It runs
	// after the providers are launched now, schemas in hand, so a type with
	// no admission-table row can still pass when the provider's own identity
	// schema describes it completely enough, and a type schemas do refuse is
	// explained in the identity layer's own words rather than only "not in
	// the table". See [lint.CheckWith].
	// Warning-severity issues (GitHub issue #210: [lint.RuleStateBackend] is
	// the first) are rendered but do not stop the run - only an error-
	// severity issue does, via [lint.HasErrors] rather than a bare len check.
	// GitHub issue #1256's half of the scope: the per-resource rules narrow
	// to the blocks the plan graph still holds, and every whole-
	// configuration rule ignores it. See [lint.Context].
	lctx := lint.Context{Schemas: resourceSchemas, Scope: scope}
	if issues := lint.CheckWith(ctx, config, lctx); len(issues) > 0 {
		diags = diags.Append(lint.Diagnostics(issues))
		if lint.HasErrors(issues) {
			diags = diags.Append(provs.close(ctx))
			return 1, false, diags
		}
	}
	// GitHub issue #126's ruling: setting a write-only or sensitive argument
	// warns, never refuses, so it rides alongside the subset check rather
	// than gating on it. See [lint.CheckResidueAttributes].
	diags = diags.Append(lint.CheckResidueAttributes(config, lctx))

	// The estate name, read from the same two sources discovery and stamping
	// read it from. Their diagnostics about it are raised below, in their own
	// voices; this call is for the ownership rule the projection needs, which
	// has to know the estate before anything is materialized. Moved ahead of
	// [liveProviderDataReads] (it used to sit between that call and
	// [liveDiscover]) because that fixpoint's own record-rung read
	// needs the record store before it, not after - see recordStoreForReads'
	// own comment below. Moved again, ahead of [liveDataReads], by
	// GitHub issue #1575: an identity-bearing argument may read
	// data "terraform_estate_outputs", which that phase now reads through
	// the store opened here, so the store has to be open before it runs.
	// live_mode.go's PriorState already opens it in this order.
	estate, _, _ := liveEstateFor(ctx, estateFlag, config)
	// GitHub issue #2293: under a live block, say where records go and which
	// estate they belong to.
	if config.Module != nil && config.Module.Live != nil && !config.Module.Live.IsComposed() {
		printLiveSetup(c.View, liveSetupFor(ctx, estateFlag, config))
	}

	// The estate's record store, when the live block names one - opened
	// here originally only as guided discovery's hint source (issue #109),
	// now also read from directly by liveProviderDataReads. This command
	// previews, so a store that could not be REACHED does not stop it: it
	// goes on hintless and recordless and says so as a warning. A store that
	// REFUSED stops it. See [openRecordStoreAsOneMoreSource] and GitHub issue
	// #1376, before which both kinds were a log line.
	var hintStore staterecord.Store
	if config.Module != nil && config.Module.Live != nil {
		store, storeDiags := openRecordStoreAsOneMoreSource(ctx, livePlanRecordStoreOpener, config.Module.Live.RecordStore, config.Module.Live.Retry, estate, "live-plan")
		diags = diags.Append(storeDiags)
		if storeDiags.HasErrors() {
			diags = diags.Append(provs.close(ctx))
			return 1, false, diags
		}
		hintStore = store
		// GitHub issue #1371: terraform_estate_outputs reads through the
		// same store. A store this command went on without refuses every
		// such read, naming why, rather than answering "not recorded".
		unavailable := ""
		if store == nil {
			unavailable = "this live-plan could not open the record store (see the warning about it)"
		}
		c.liveEstateOutputs().open(store, config.Module.Live.RecordStore, estate, unavailable)
	}

	// GitHub issue #179's data-read phase, between the subset check and
	// resolution: when an identity, a count or a for_each needs a data
	// source's value, read it now, from the same configured provider
	// instances the projection uses, so resolution works from the
	// provider's own answer rather than refusing it as dynamic. Free when
	// nothing is demanded, fatal when a demanded source cannot be read.
	dataResults, drDiags := liveDataReads(ctx, config, provs, resourceSchemas, scope)
	diags = diags.Append(drDiags)
	if drDiags.HasErrors() {
		diags = diags.Append(provs.close(ctx))
		return 1, false, diags
	}

	// Resolution runs ahead of the providers being configured, as it always
	// has, and is handed their schemas: a resource type the hand table has
	// never heard of resolves anyway when the provider's own identity schema
	// describes it completely enough. See [identity.SynthesizeTypeIdentity].
	// A run whose providers will not start gets no schemas and the hand
	// table's answers, which is exactly what it got before.
	//
	// A first pass that refuses is no longer fatal on its own: see
	// [liveResolve] for the second pass and the bound on it.
	resolutions, idDiags := liveResolve(ctx, config, provs, resourceSchemas, dataResults, scope)
	if nodeResolveEnabled() {
		// #364 unit B's landing note (item 3), mirrored from
		// live_mode.go's PriorState: a per-instance static refusal
		// becomes a warning under the flag, and the instance - still
		// absent from resolutions - reaches the node resolver instead of
		// aborting the run. See identity.DowngradeForNodeResolution.
		//
		// Gated on the FLAG, not on resolver != nil. Since GitHub issue
		// #644 the resolver is built for every run, because it is also
		// the marker writer, so a nil check here would downgrade a fatal
		// static refusal on the opt-out path - where nothing downstream
		// resolves the instance at all and the run would plan a create
		// over an object it could not identify. live_mode.go's own copy
		// reads r.nodeResolve for the same reason.
		//
		// GitHub issue #1539: the refusals reach the resolver first, so
		// on a marker surface that carries no address the static refusal
		// stands at the node. See projection.NodeResolver.StaticRefusals.
		resolver.StaticRefusals = identity.InstanceRefusals(idDiags)
		idDiags = identity.DowngradeForNodeResolution(idDiags)
	}
	diags = diags.Append(idDiags)
	if idDiags.HasErrors() {
		// Fatal on purpose. An identity map with holes in it produces a
		// projection with holes in it, and the plan would propose creating
		// objects that already exist.
		diags = diags.Append(provs.close(ctx))
		return 1, false, diags
	}

	// recordStoreForReads is the same wrapper [liveDiscover] gets below
	// as recordShrinkStore, built once here and unconditionally (unlike
	// recordShrinkStore, never gated on GitHub issue #388's migration
	// flag): [liveProviderDataReads] reads only GitHub issue #364's
	// already-resolved ClassRecordBacked instances that a PARENT_DERIVED
	// formula names as a parent, by their own address, which costs nothing
	// when the store holds none and changes nothing about ordinary marker
	// discovery's own demand either way, so there is no byte-identical-
	// flag-off property to preserve here. NewRecordEnvelopeStore(nil, ...)
	// is nil, so a hintStore that would not open leaves this nil and
	// [projection.ReadInstances] omits a record-backed parent exactly as
	// it always did.
	recordStoreForReads := projection.NewRecordEnvelopeStore(hintStore, recordKeyPrefixFor(config, estate))

	// GitHub issue #313's provider-configuration dependency-order fixpoint,
	// now that resolution has settled: a provider block whose own arguments
	// read a data source - which may itself read a managed resource this
	// estate already owns - gets exactly the same value stock OpenTofu's
	// ordinary plan graph would supply once prior state exists. Free when
	// no provider block names a data source at all, which is every estate
	// before this existed. Never fatal on its own: the same "Provider
	// unavailable" diagnostic providerConfigValue has always raised for
	// what this cannot resolve fires unchanged, later, when something
	// actually tries to configure that provider.
	//
	// GitHub issue #1113: one exception to "never fatal", by the
	// maintainer's ruling. A cluster a provider block reads directly that
	// exists and could not be read is an error here, rather than a
	// provider quietly left unconfigured and a cluster leg swept as empty.
	var pdDiags tfdiags.Diagnostics
	provs.providerDataResults, provs.providerManagedResults, pdDiags = liveProviderDataReads(ctx, config, provs, resourceSchemas, resolutions, recordStoreForReads, readPar, scope, nil, false)
	diags = diags.Append(pdDiags)
	if pdDiags.HasErrors() {
		diags = diags.Append(provs.close(ctx))
		return 1, false, diags
	}

	// Resolved now that lint has passed and the estate name is settled, so
	// that any verb here is already known valid for its quadrant (see
	// internal/live/lint's checkLivePolicy).
	var pol *policy.Policy
	if config.Module != nil {
		pol = livePolicy(config.Module.Live, estate)
		log.Printf("[TRACE] live: ownership policy: %s", pol)
	}

	// GitHub issue #388's plan-node seam, edge 3: the same record-store
	// wrapper recordStoreForReads is built above, unconditionally now, so
	// this is a reuse rather than a second construction. Gated on the
	// migration flag rather than just on hintStore being non-nil: a
	// flag-off run must see a byte-identical marker-sweep demand no matter
	// what the record store holds, so this stays nil whenever the flag
	// itself is off. Read from [nodeResolveEnabled] rather than from
	// resolver != nil since GitHub issue #644, which made the resolver
	// unconditional because it is also the marker writer.
	var recordShrinkStore *projection.RecordStore
	if nodeResolveEnabled() {
		recordShrinkStore = recordStoreForReads
	}

	// GitHub issue #361's crash-window recovery: one GetDeposed read per
	// needs-discovery address (and, since #1683, per Kubernetes address -
	// see deposedRecordAddrs), from recordStoreForReads - the same
	// unconditionally-open envelope store [liveProviderDataReads]
	// already reads directly, above, and NOT recordShrinkStore, which
	// stays gated on the CHOUDOUFU_NODE_RESOLVE=1 migration flag for edge
	// 3's own unrelated reason. Read here, before [discovery.Discover]
	// ever runs, and handed to it through [discovery.Request.DeposedRecords]
	// - see that field's own doc comment for what consumes it.
	deposedRecords := collectDeposedRecords(ctx, recordStoreForReads, config, resolutions.All(), nodeRefusedAddrs(resolver.StaticRefusals))

	// Marker discovery, when anything is waiting on it. Its output is a
	// resolution list with the discovered instances made concrete, plus the
	// unclaimed live resources the classifier below sorts out.
	merged := resolutions.All()
	disco, discoProvider, undeclaredProviders, discoDiags := liveDiscover(ctx, config, resolutions, nodeRefusedAddrs(resolver.StaticRefusals), estateFlag, provs, pol, hintStore, liveView, recordShrinkStore, deposedRecords, nil, args.AdoptionOnly, scope)
	diags = diags.Append(discoDiags)
	if discoDiags.HasErrors() {
		// A marker problem means the estate's ownership records disagree with
		// each other, and a projection built on them would act on the wrong
		// resource. Never proceed past one.
		diags = diags.Append(provs.close(ctx))
		return 1, false, diags
	}
	if disco != nil {
		merged = disco.Resolutions
	}

	// GitHub issue #388's plan-node seam: populate the resolver constructed
	// empty above, now that both its data sources exist. hintStore/estate
	// give it the same record store the projection below reads (nil for
	// this command's own "-estate" form whenever the configuration
	// declares no live block at all - see hintStore's own doc comment a
	// few lines up - which is the ordinary case for this flag-only form
	// and simply means step (a) never has anything to find); merged is
	// the marker sweep's own resolutions, snapshotted into an index.
	{
		resolver.RecordStore = recordShrinkStore
		resolver.MarkerIndex = projection.NewMarkerIndex(merged)
		// GitHub issue #1641: the sweep's account of objects without the
		// address annotation, which decides whether #1617's refusal
		// stands for an instance the static evaluator refused.
		resolver.UnaddressedObjects = disco.UnaddressedAccount()
		resolver.NoSourceCreate = strict.CreatesFromNoSource(identity.NoSourceCreateFor(config))
		// GitHub issue #388's stamp half: the estate name and the
		// markers-record selection the node writer stamps with, plus the
		// slot table discovery worked out (disco.SlotTable handles a nil
		// disco already).
		resolver.Estate = estate
		resolver.Selection = identity.SelectionFor(config)
		resolver.Config = config
		resolver.Slots = disco.SlotTable()
		// GitHub issue #1084: the registry flag the create path keys on (the
		// AWS family's facts, #1708),
		// and the client the post-create marker write goes through.
		resolver.Facts = markerFacts()
		resolver.MarkerWriter = provs.markerTagger
	}

	// GitHub issue #67's undeclared_untagged = "delete" scoped account
	// reconciliation, when the policy asks for it. See live_mode.go's
	// PriorState for why the roster merges in the same way a swept orphan
	// does, and why a threshold refusal stops here after the report has a
	// chance to show what tripped it.
	reconcile, reconcileExtra, reconcileVerified, reconcileDiags := livePolicyReconcile(ctx, estate, pol, provs, discoProvider, scope)
	diags = diags.Append(reconcileDiags)
	if len(reconcileExtra) > 0 {
		merged = append(merged, reconcileExtra...)
	}
	if reconcileDiags.HasErrors() {
		liveView.Policy(livePolicyReport(nil, disco, reconcile, nil))
		diags = diags.Append(provs.close(ctx))
		return 1, false, diags
	}

	projResult, projDiags := projection.BuildWith(ctx, config, merged, provs, projection.Options{
		UndeclaredProvider:  discoProvider,
		UndeclaredProviders: undeclaredProviders,
		// GitHub issue #906. Empty unless this estate spans provider
		// configurations AND `strict { provider_change = "recreate" }` let a
		// repointed block through: it names the object left behind, so the
		// coverage line for the instance being created in its place says so
		// instead of promising that marker discovery will find it.
		StrandedByProviderChange: disco.StrandedByProviderChange(),
		Ownership:                liveOwnershipWith(estate, disco, pol, reconcileVerified),
		// GitHub issue #1176: the same [identity.Scope] resolution and
		// discovery were given. Nil for an untargeted run. An instance
		// the plan graph will not hold is omitted rather than read, so a
		// provider is never asked about a resource this run cannot act
		// on - a lookup that can fail the whole plan when it errors.
		Scope: scope,
		// GitHub issue #364: one store for GitHub issue #270's record-located
		// instances (the reason this is wired at all - without it nothing
		// can say which live object the instance owns, so live-plan would
		// report the resource as uncreated rather than showing what it is),
		// #275's residue (live-plan never applies, so it never WRITES
		// residue; reading it is what makes live-plan's report agree with
		// what `plan` would show for the same estate) and #353's
		// provisioner taint - the last unreachable today for the same
		// structural reason as before the merge: hintStore is opened only
		// when the root module's live block declares a record_store, and a
		// configuration WITH a live block never reaches this function at
		// all - Run delegates it to PlanCommand, whose own
		// projection.Options (internal/command/live_mode.go) is the one
		// that carries this store for real. What arrives here is the
		// -estate form, which by definition has no live block and
		// therefore no record_store.
		//
		// Kept rather than omitted, and stated rather than left to be
		// rediscovered: the day that delegation stops covering some
		// live-block shape, a missing store here would make this report
		// call a live, marked, half-provisioned object healthy while the
		// real plan proposed replacing it - and this report is what every
		// crossing's stage 3 reads. NewRecordEnvelopeStore(nil, ...) is
		// nil, so a hintStore that would not open leaves this nil and the
		// projection raises its own named refusal for the located half,
		// which is the right answer there, unlike for the hint, where a
		// missing store only costs time.
		RecordStore: projection.NewRecordEnvelopeStore(hintStore, recordKeyPrefixFor(config, estate)),
		// dataResults (liveDataReads, above) is issue #179's own
		// data-read phase output - already read, already paid for. See
		// [projection.Options.DataResults]'s doc comment for why the
		// projection's own tags/attrs seeding wants it too.
		DataResults: dataResults,
		// GitHub issue #361's crash-window recovery, wired for the same
		// "kept rather than omitted" reason this Options block's own
		// RecordStore comment gives: this form never reaches it today
		// (hintStore is nil whenever this function does), but the day
		// that stops being true, this path should not silently regress.
		DeposedBindings: disco.DeposedBindingsList(),
		// GitHub issue #626's knob, resolved from the environment at the top
		// of this function. This is the read pass issue #585 made concurrent
		// and the bulk of what this command spends its time on, so this is the
		// construction site the variable exists for.
		ReadParallelism: readPar,
		// GitHub issue #1211's safety rail: which metadata.labels and
		// metadata.annotations keys this estate's own field manager owns
		// on each live kubernetes_manifest object, read through the
		// marker sweep's cluster clients. See live_mode.go's own copy of
		// this comment and live_plan_kubernetes_ownedkeys.go for why it
		// is a rail and not the source of a removal.
		ManifestOwnedKeys: liveManifestOwnedKeys(config, provs),
	})
	// Issue #349. Same store again, sixth namespace, and unreachable today
	// for the same structural reason ProvisionedStore is: hintStore is
	// opened only when the root module's live block declares a record_store,
	// and a configuration with a live block is delegated to PlanCommand
	// before it ever reaches here. Read and wired anyway rather than left
	// out, so that the day that delegation stops covering some shape, this
	// path answers about root outputs the same way the other one does
	// instead of quietly regressing every estate that reaches it to "every
	// output is new".
	recordedRootOutputs := projection.ReadRootOutputValues(ctx, projection.NewRootOutputStore(hintStore, estate), config)
	// GitHub issue #349's root-output data reads, taken here because this is
	// the last moment the provider instances that read the live system are
	// still open - the output evaluation itself happens after the plan
	// context exists, several steps below. Scoped: whatever this cannot read
	// costs one root output its prior value and nothing else.
	rootOutputData, rootOutputDataDiags := liveRootOutputDataReads(ctx, config, provs, resourceSchemas, scope)
	diags = diags.Append(rootOutputDataDiags)

	// The provider processes started for the projection have done their job
	// by this point; the plan below starts its own from the same library.
	diags = diags.Append(provs.close(ctx))
	diags = diags.Append(projDiags)
	if projDiags.HasErrors() {
		return 1, false, diags
	}

	oms := liveOmissions(projResult)
	unownedItems := liveUnownedReport(projResult, estate)
	liveView.Omissions(oms)
	liveView.Unowned(unownedItems)

	// GitHub issue #788: bound[] is worked out right here rather than at
	// this function's tail alongside the document it feeds - everything it
	// reports comes from projResult and the resolutions that fed it, both
	// of which are fully settled by this point and never revisited, so
	// there is nothing later in the run for it to wait on. The document
	// ITSELF is still built and printed at the tail, alongside the plan -
	// see this function's own jsonRequested branch there - because its
	// Diagnostics field wants everything this run raised, including
	// whatever the plan graph below still has left to say.
	var boundReport []views.LivePlanBound
	if jsonRequested {
		boundReport = liveBoundReport(projResult, merged, liveNeedsDiscoverySet(resolutions))
	}

	// GitHub issue #388's plan-node seam: resolver's ownership guard
	// (NodeResolver.Unowned, noderesolver.go step (c)'s own doc comment)
	// can only be set now, not alongside RecordStore/MarkerIndex/Estate
	// above, because projResult - the pre-walk projection that actually
	// decided ownership - did not exist yet at that point in this
	// function. See that field's own doc comment for why leaving it unset
	// would let the node adopt a client-named resource this run does not
	// own.
	resolver.Unowned = nodeResolverUnownedSet(projResult.Unowned)

	// GitHub issue #949: internal/live/stamp.Request.PolicyUntag's node-path
	// port, set here for the identical reason Unowned two lines up is. See
	// live_mode.go's own identical call for the fuller comment and
	// nodeResolverUntagMap's doc comment for what it builds.
	resolver.PolicyUntag = nodeResolverUntagMap(projResult.Policy, livePolicyTagKey(pol))

	// classified and foreignReq are kept in outer scope, past the section
	// they were computed for: the lookalike guard below needs the same
	// classification and the same request (for its region and endpoint) once
	// the plan is in hand and it knows which addresses are actually about to
	// be created.
	var classified *foreign.Result
	var foreignReq foreign.Request
	var lookalikes []views.LiveLookalike
	if disco != nil {
		foreignReq = foreign.Request{
			Estate:  disco.Estate,
			Config:  config,
			Report:  &disco.Report,
			Orphans: disco.Orphans,
			// GitHub issue #2444: a type matched through a bound
			// neighbour reads its parent's live id from here.
			Bound: disco.Bindings,
			// A type whose relation only a data source shows reads it
			// through the provider discovery listed with, read-only.
			Read: provs.relationReader(discoProvider),
			// The adoption hint carries the region and endpoint the
			// resources were listed through, so that pasting it talks to
			// the same cloud the plan just read. discoProvider is the
			// "primary" provider configuration (liveDiscover's own doc
			// comment): in a multi-provider estate (issue #69) a hint for a
			// candidate or foreign resource found under a different provider
			// configuration may name the wrong region here. That is a known
			// v0 simplification, not a silent wrong answer - internal/live/
			// foreign's Request has no per-item region yet, and splitting it
			// is future work rather than something this fix's acceptance bar
			// (the alias-e2e fixture, which owns both its resources and
			// produces nothing in this section at all) requires.
			Region:      provs.region(discoProvider),
			EndpointURL: provs.endpointURL(discoProvider),
		}
		var foreignDiags tfdiags.Diagnostics
		classified, foreignDiags = foreign.Classify(ctx, foreignReq)
		diags = diags.Append(foreignDiags)
		if foreignDiags.HasErrors() {
			return 1, false, diags
		}
		liveView.Foreign(liveForeignReport(classified, disco))
		liveView.GuidedFallback(disco.GuidedFallback)
	} else {
		liveNoSweepAnswer(liveView, args.Filter)
	}

	// GitHub issue #587's adoption ledger, built from the three values just
	// rendered above rather than from anything of its own. Called on every
	// run; only the adoption-only view renders it.
	liveView.Adoption(liveAdoptionReport(
		projResult,
		liveForeignReport(classified, disco),
		liveUnownedReport(projResult, estate),
		resourceSchemas,
		config,
		estate,
		disco != nil,
	))

	rawVariables, varDiags := c.collectVariableValues()
	diags = diags.Append(varDiags)
	variables, parseDiags := backend.ParseVariableValues(rawVariables, config.Module.Variables)
	diags = diags.Append(parseDiags)
	if diags.HasErrors() {
		return 1, false, diags
	}

	// The schemas are read before the plan rather than after it because
	// stamping needs them: which resource types can carry an ownership marker
	// is a question only the provider's schema answers. The same object
	// renders the plan below.
	schemas, schemaDiags := tfCtx.Schemas(ctx, config, projResult.State)
	diags = diags.Append(schemaDiags)
	if schemaDiags.HasErrors() {
		return 1, false, diags
	}

	// The marker writer's estate name, said out loud when there is not one.
	// Writing the markers themselves is [projection.NodeResolver.AdjustConfigValue]'s
	// job, per instance, during the plan walk below; this is the one thing
	// that seam cannot say for itself. See [liveMarkerEstate], and
	// GitHub issue #644 for what used to be here.
	diags = diags.Append(liveMarkerEstate(ctx, config, estateFlag))
	if diags.HasErrors() {
		return 1, false, diags
	}

	// GitHub issue #950: the node-path equivalent of the retired
	// liveStampGaps' plan-time "Unstamped marker-only resource"
	// error. See [liveUnmarkedApplyGaps]'s own doc comment. Read from
	// recordStoreForReads rather than recordShrinkStore - this check is
	// unconditional, not gated on [nodeResolveEnabled] the way edge 3's
	// sweep-demand shrink is.
	// A plan applies nothing, so it has no write-back to hand the
	// record-only instances to.
	gapDiags, _ := liveUnmarkedApplyGaps(ctx, config, resolutions, resourceSchemas, recordStoreForReads, estate, scope)
	diags = diags.Append(gapDiags)
	if diags.HasErrors() {
		return 1, false, diags
	}

	liveView.Policy(livePolicyReport(projResult, disco, reconcile, nil))

	// GitHub issue #348: evaluate the configuration's root-level `output`
	// blocks against the projection now, in place, the same way a real
	// refresh recomputes them before a plan diffs "prior" output values
	// against "planned" ones. Without this, projResult.State carries no
	// output values at all, and every declared output shows as newly
	// created on every run regardless of whether the underlying resources
	// changed. See [projection.ApplyRootOutputValues]. rootOutputData is
	// issue #349's second half: the data sources those outputs reach, read
	// live a few steps above while the projection's providers were open.
	// recordedRootOutputs is what the estate remembers each output was,
	// and with a record store it is the prior value (GitHub issue #2073).
	diags = diags.Append(projection.ApplyRootOutputValues(ctx, tfCtx, config, projResult.State, variables, rootOutputData, recordedRootOutputs))
	if diags.HasErrors() {
		return 1, false, diags
	}

	plan, planDiags := tfCtx.Plan(ctx, config, projResult.State, &tofu.PlanOpts{
		Mode: plans.NormalMode,
		// The projection was built from live reads a moment ago, so a
		// refresh walk would read every object again to learn what it
		// already knows.
		SkipRefresh:  true,
		SetVariables: variables,
		Targets:      args.Operation.Targets,
		Excludes:     args.Operation.Excludes,
		ForceReplace: args.Operation.ForceReplace,
	})
	diags = diags.Append(planDiags)
	if plan == nil {
		return 1, false, diags
	}

	// The lookalike guard: now that the plan is in hand, ask which of its
	// creates might be duplicating a live resource this estate does not own
	// - most often because a resource's tofu-estate and tofu-address tags
	// were stripped out of band, off a server-assigned type no marker means
	// no other way to find. It reuses the classification computed above
	// rather than sweeping a second time, and it never touches the plan: a
	// create beside a genuine lookalike is still a create, and this only
	// makes sure the warning sits right above it.
	if classified != nil {
		lookalikes = liveLookalikeReport(foreign.Lookalikes(foreignReq, classified, livePlannedCreates(plan)), livePostCreateMarker(config, resourceSchemas, markerFacts()))
		liveView.Lookalikes(lookalikes)
	}

	// GitHub issue #1002: which instances declared_tagged = "untag" really
	// released a marker key from. Only readable now - the release happens
	// inside the walk tfCtx.Plan just ran - which is why this is a second
	// Policy call and not part of the one above. See
	// [livePolicyReport]'s own doc comment.
	liveView.Policy(livePolicyReport(nil, nil, nil, resolver.UntagReleases()))

	// The server-side dry run (GitHub issue #1081, item 3): every planned
	// create or update of a kubernetes_manifest instance, sent to the
	// cluster as the apply would write it with dryRun=All. The evidence
	// prints above the plan; a rejection is a refusal by name, and the
	// run stops here with nothing applied rather than rendering a plan
	// the server has already said it will not take.
	dryRunEvidence, dryRunDiags := liveKubernetesDryRun(ctx, provs.kubernetesSweepers(), config, plan, schemas)
	diags = diags.Append(dryRunDiags)
	liveView.KubernetesDryRun(dryRunEvidence)
	if dryRunDiags.HasErrors() {
		return 1, false, diags
	}

	// GitHub issue #1191: the field-granular boundary. A planned write
	// under this estate's field manager over a field another estate's
	// manager owns is named here, and refused when it sets force = true;
	// two blocks of this estate patching one object are refused. See
	// live_plan_kubernetes_fieldowners.go.
	var fieldGranularMissing map[string]string
	if disco != nil {
		fieldGranularMissing = disco.FieldGranularMissing
	}
	fieldOwnerDiags := collectKubernetesFieldOwners(ctx, provs.kubernetesSweepers(), config, plan, schemas, resolver.Estate, fieldGranularMissing)
	diags = diags.Append(fieldOwnerDiags)
	if fieldOwnerDiags.HasErrors() {
		return 1, false, diags
	}

	// GitHub issue #2478: the experimental policy check, on a plan that did
	// not error, before the plan or the document is printed. A refusal is
	// printed after them, and the run exits 1.
	if c.policy != nil && !diags.HasErrors() && !plan.Errored {
		policyCtx, cancel := c.InterruptibleContext(ctx)
		diags = diags.Append(c.policy.evaluate(policyCtx, plan, config, schemas))
		cancel()
	}

	// The ordinary resource-diff rendering is skipped under -json rather
	// than switched to [views.PlanJSON]'s own general JSON representation:
	// GitHub issue #788's document below already told a JSON reader
	// everything this run promises it, and mixing this fork's one document
	// with the stock plan-representation stream on the same stdout is
	// exactly the ambiguity Run()'s own jsonRequested doc comment explains
	// avoiding. Enabling that stock format for this command is future work,
	// not this issue's Ask ("The stock plan's -json ... can stay
	// separate").
	//
	// The document itself is built and printed here, at the very end,
	// rather than earlier alongside bound/omissions/unowned themselves
	// (boundReport's own doc comment, above): its Diagnostics field wants
	// diags as it stands right NOW - preDiags plus everything this
	// function has raised since, planDiags included - so that Run()'s own
	// choice to skip printing this diags value as prose under -json (see
	// its own doc comment on that skip) never means dropping something a
	// human-mode run would have said. Nothing above this point ever
	// returns while jsonRequested is true without diags.HasErrors() also
	// being true (every early return here fires immediately after a
	// .HasErrors() check), so a run that reaches this line ordinarily
	// either has a document to print or is already on its way to Run()'s
	// own diagnostics fallback for the error case. The one exception is
	// structural rather than this issue's own: tfCtx.Plan can return a
	// non-nil plan alongside error diagnostics (the "if plan == nil"
	// check just above is the only gate stock's own Plan call has ever
	// had here), and this branch does not re-check .HasErrors() before
	// printing - it never did, for the human rendering this replaces
	// either, so a document and Run()'s own error text can both appear in
	// that narrow case. Neither one is wrong about what happened; nothing
	// is silently dropped.
	//
	// GitHub issue #2393: what the SSM secrets store announced while this
	// run read the records, taken here so the document carries it too.
	diags = diags.Append(projection.SSMSecretsDiagnostics(hintStore))
	if jsonRequested {
		foreignReport := liveForeignReport(classified, disco)
		adoptable, swept := livePlanAdoptable(foreignReport)
		liveView.Document(livePlanFilterDocument(views.LivePlanDocument{
			Estate:           estate,
			ChoudoufuVersion: tfversion.Fork,
			UpstreamVersion:  tfversion.String(),
			ObservedAt:       readStart.Format(time.RFC3339),
			Bound:            boundReport,
			Omissions:        oms,
			Unowned:          unownedItems,
			Foreign:          livePlanForeign(foreignReport),
			Adoptable:        adoptable,
			Swept:            swept,
			ControllerHeld:   livePlanControllerHeld(foreignReport),
			LiveLookalikes:   views.LivePlanLookalikes(lookalikes),
			Diagnostics:      livePlanDiagnostics(append(append(tfdiags.Diagnostics(nil), preDiags...), diags...)),
		}, args.Filter))
	} else {
		view.Operation().Plan(plan, schemas)
	}

	if diags.HasErrors() {
		return 1, false, diags
	}
	if !plan.CanApply() {
		return 0, false, diags
	}
	if args.DetailedExitCode {
		return 2, true, diags
	}
	return 0, true, diags
}

// livePlanRecordStoreOpener opens the record store for livePlan's own
// pipeline. A package variable for one reason: GitHub issue #2245's test
// runs the whole-estate plan over a fake store as its control, to show the
// fake sees the List the -resource path must not make.
var livePlanRecordStoreOpener recordStoreOpener = projection.NewRecordStore

// ---------------------------------------------------------------------------
// Discovery and foreign classification
// ---------------------------------------------------------------------------

// liveRecordBackedNeedsDiscoveryAddrs is edge 3 of the plan-node seam
// (the foundation-order ruling (#388), ruling 3; GitHub issue #388):
// among needs (a ClassNeedsDiscovery resolution list, ordinarily
// resolutions.NeedsDiscovery()), the subset whose estate record already
// holds an identity - read the same way
// [projection.NodeResolver.ResolveResourceIdentity]'s own step (a) reads
// it - no longer needs the marker sweep to bind it: under
// CHOUDOUFU_NODE_RESOLVE=1, the node resolver answers that instance's
// identity directly from the same record, at plan time, so a scan-and-match
// attempt for it here is wasted work. The returned set is
// [discovery.Request.RecordBackedAddrs]; see that field's own doc comment
// for what it does and does not skip (never the estate-wide sweep).
//
// store is nil whenever the caller has not both opened a record store AND
// turned the migration flag on - see this function's two call sites in
// liveDiscover's own callers - which is what keeps a flag-off run's
// demand byte-identical: this returns (nil, nil) immediately, without
// reading anything, exactly as if edge 3 did not exist. needs empty is the
// same shortcut for a configuration with nothing waiting on discovery at
// all.
//
// A read error is fatal, the same severity
// [projection.NodeResolver.ResolveResourceIdentity] gives a corrupted
// record: a demand this pass cannot safely shrink is not something to
// guess about, and continuing with a stale or partial exclusion set risks
// skipping the sweep for an instance whose record turns out unusable,
// which would leave it with neither a marker binding nor a resolved
// identity.
func liveRecordBackedNeedsDiscoveryAddrs(ctx context.Context, store *projection.RecordStore, needs []identity.Resolution) (map[string]bool, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	if store == nil || len(needs) == 0 {
		return nil, diags
	}
	var out map[string]bool
	for _, r := range needs {
		_, _, _, found, err := store.GetIdentity(ctx, r.Addr)
		if err != nil {
			diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, "Cannot read a persisted record", fmt.Sprintf(
				"Reading the record for %s failed: %s.", r.Addr, err,
			)))
			continue
		}
		if found {
			if out == nil {
				out = make(map[string]bool)
			}
			out[r.Addr.String()] = true
		}
	}
	return out, diags
}

// collectDeposedRecords is GitHub issue #361's crash-window recovery: one
// [projection.RecordStore.GetDeposed] read per address [deposedRecordAddrs]
// names (the needs-discovery addresses, and since #1683 the Kubernetes ones),
// from the estate's already-open record envelope store, well before
// [discovery.Discover] ever runs - see discovery.Request.DeposedRecords'
// own doc comment for what consumes the result. A store that will not open
// (nil, the same "the run proceeds hintless" fallback every other read of
// recordStoreForReads in this file already takes) or an address with
// nothing recorded simply contributes nothing: this is a hint discovery's
// collision branch may use to disambiguate, never authority, the same
// discipline [liveRecordBackedNeedsDiscoveryAddrs] just above already
// follows for the identity half. Unlike that function, a read error here
// is not raised as a diagnostic: this recovery is best-effort by design
// (#361's design comment, section 4 - "a stale Deposed entry ... simply
// fails to match any claimant"), and failing the whole plan over an
// unreadable deposed-object hint would turn a recovery path into a new way
// for an estate to be blocked.
func collectDeposedRecords(ctx context.Context, store *projection.RecordStore, config *configs.Config, all []identity.Resolution, nodeRefused map[string]bool) map[string]map[string]projection.DeposedRecord {
	if store == nil {
		return nil
	}
	var out map[string]map[string]projection.DeposedRecord
	for _, addr := range deposedRecordAddrs(config, all, nodeRefused) {
		deposed, _, _, err := store.GetDeposed(ctx, addr)
		if err != nil || len(deposed) == 0 {
			continue
		}
		if out == nil {
			out = make(map[string]map[string]projection.DeposedRecord)
		}
		out[addr.String()] = deposed
	}
	return out
}

// deposedRecordAddrs is the addresses [collectDeposedRecords] reads a
// deposed record for, in address order.
//
// Every needs-discovery instance: the population the AWS collision branch
// consults (#361). And, since GitHub issue #1683, every other declared
// instance whose block's provider the label-list sweep serves (Kubernetes):
// that leg's two-claimant collision (#1641) arises at a concrete address
// whose object is not listed, or at an instance the static evaluator
// refused and the plan node took over (nodeRefused, #1539's shape), and
// neither is ever needs-discovery. An AWS instance outside needs-discovery
// is not asked: nothing would read its answer, and each read is a record
// store GET.
func deposedRecordAddrs(config *configs.Config, all []identity.Resolution, nodeRefused map[string]bool) []addrs.AbsResourceInstance {
	seen := map[string]bool{}
	var out []addrs.AbsResourceInstance
	add := func(addr addrs.AbsResourceInstance) {
		if key := addr.String(); !seen[key] {
			seen[key] = true
			out = append(out, addr)
		}
	}
	for _, r := range all {
		if r.Class == identity.ClassNeedsDiscovery || deposedSweptByLabel(config, r.Addr) {
			add(r.Addr)
		}
	}
	for key := range nodeRefused {
		addr, diags := addrs.ParseAbsResourceInstanceStr(key)
		if diags.HasErrors() || !deposedSweptByLabel(config, addr) {
			continue
		}
		add(addr)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// deposedSweptByLabel reports whether addr's block resolves to a provider
// the label-list sweep serves ([substrate.Sweeps]), asked of the block's
// own resolved provider the way the sweep itself is built.
func deposedSweptByLabel(config *configs.Config, addr addrs.AbsResourceInstance) bool {
	if config == nil {
		return false
	}
	modCfg, ok := identity.ConfigForModule(config, addr.Module)
	if !ok || modCfg.Module == nil {
		return false
	}
	rc := modCfg.Module.ManagedResources[addr.Resource.Resource.String()]
	if rc == nil {
		return false
	}
	return substrate.Sweeps(providerscope.ResolveResource(modCfg, rc).Provider.Type)
}

// liveDiscover runs the marker discovery pass, wide enough to see the
// resources nobody owns, and returns its result. It returns a nil result
// with no error diagnostics in the two cases where discovery is not run at
// all: nothing in the configuration is waiting on it, or the estate's name
// could not be established (a warning, not an error - see
// liveEstateName).
//
// [discovery.Request.CollectUnclaimed] is always set here. It trades the
// server-side estate filter for a wider list, which is the price of being
// able to say anything at all about resources that carry no marker, and
// live mode's central safety claim is a claim about exactly those.
// The pass also sweeps: every admitted resource type the configuration does
// not declare is listed for this estate's markers, which is the only way a
// resource whose block was deleted can be seen at all. That is why discovery
// now runs even when nothing is waiting to be found - a configuration of
// entirely client-named resources still has an estate, and deleting one of
// those blocks is exactly as much a removal as deleting a marker-discovered
// one.
//
// Provider selection runs one pass per provider configuration
// ([liveDiscoveryPassProviders]: the estate-wide sweep's candidates,
// [liveManagedResourceProviders], union the ones the needs-discovery
// resolutions themselves use, [liveNeedsDiscoveryProviders]), and
// [discovery.Merge] combines the results. Every pass carries
// [discovery.Request.ScopeProvider], which is what keeps it from listing
// for - and so from ever binding - a resource whose own block names a
// different provider configuration: an estate spanning two regions gets each
// of its resources looked for in the region that resource's own
// configuration names, rather than all of them looked for in one. A
// single-provider configuration takes the direct path with no merge step at
// all, which is what keeps that case byte-identical to every run before any
// of this existed.
//
// Issue #69 built that mechanism for the sweep alone and left the
// needs-discovery scan refused outright whenever it spanned more than one
// configuration; issue #283 is that refusal being lifted onto the same
// mechanism, because a scoped per-configuration pass answers the hazard the
// refusal existed for - see [liveNeedsDiscoveryProviders].
//
// The second return value is the "primary" provider configuration: the first
// of the needs-discovery resolutions' own configurations in address order,
// or - when nothing needed discovery - the first pass's. It is what a caller uses
// for the one thing this pass cannot honestly split by provider without a
// larger refactor of internal/live/foreign: the adoption hint's --region
// and --endpoint-url flags. In a multi-provider estate that hint may name
// the wrong region for a foreign resource found under a different provider
// configuration - a known, documented v0 simplification, not a silent wrong
// answer, and the third return value is what a caller uses instead for
// materializing undeclared instances correctly, per-address, regardless of
// which provider found them.
func liveDiscover(ctx context.Context, config *configs.Config, resolutions *identity.Result, nodeRefused map[string]bool, estateFlag string, provs *projectionProviders, pol *policy.Policy, hintStore staterecord.Store, liveView views.LivePlan, recordShrinkStore *projection.RecordStore, deposedRecords map[string]map[string]projection.DeposedRecord, cacheVouchTypes []string, adoptionOnly bool, scope identity.Scope) (*discovery.Result, addrs.AbsProviderConfig, map[string]addrs.AbsProviderConfig, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	var noProvider addrs.AbsProviderConfig

	// GitHub issue #612's knob, resolved once here and passed down. Here,
	// because this function is the single funnel every entry point that
	// sweeps goes through - live-plan's "-estate" form above, and the
	// live-block path plain "choudoufu plan" and "choudoufu apply" run
	// (live_mode.go's own call). Once, because liveDiscoverOne runs a
	// pass per provider configuration, and resolving it there would report a
	// bad setting once per pass. See [sweepParallelismSetting] for the
	// setting, the refusal and the default decision.
	sweepPar, sweepParDiags := sweepParallelismSetting()
	diags = diags.Append(sweepParDiags)
	if sweepParDiags.HasErrors() {
		return nil, noProvider, nil, diags
	}

	// GitHub issue #1120: every Azure pass below queries the subscriptions
	// its own block names, and this is what makes that one Resource Graph
	// query per subscription for the whole run.
	if provs != nil {
		provs.beginResourceGraphSweep()
	}

	// the CollectUnclaimed ruling (#604),
	// resolved here for the same two reasons the parallelism knob above is:
	// this function is the single funnel every sweeping entry point goes
	// through, and a bad setting must be reported once rather than once per
	// provider pass. See [collectUnclaimedSetting].
	collectUnclaimed, collectDiags := collectUnclaimedSetting(adoptionOnly)
	diags = diags.Append(collectDiags)
	if collectDiags.HasErrors() {
		return nil, noProvider, nil, diags
	}

	// GitHub issue #1514: the needs-discovery set is the run's own, so a
	// block -target or -exclude leaves out of the plan graph is not in it -
	// the same placement #1256 gave lint and #1470 gave collectSignal. It
	// feeds the estate-name note, the record-backed shrink and the provider
	// set whose failure is fatal ([liveDiscoverProviderUnavailable]'s
	// needsSet), all three questions about what THIS run must find. What
	// discovery is handed below is still resolutions.All(): the estate
	// sweep's declared set stays whole, or an excluded block's live
	// objects would read as orphans (see [identity.Scope]), and
	// [discovery.Request.Scope] is what keeps an excluded block out of the
	// binding demand itself. A nil scope returns the list unchanged.
	needs := liveInScopeResolutions(resolutions.NeedsDiscovery(), scope)

	estate, estateDiags := liveEstateName(ctx, estateFlag, config, needs)
	diags = diags.Append(estateDiags)
	if estate == "" {
		return nil, noProvider, nil, diags
	}

	// Edge 3 of the plan-node seam (the foundation-order ruling (#388),
	// ruling 3; issue #388): recordShrinkStore is nil unless the caller has
	// both opened a record store AND turned CHOUDOUFU_NODE_RESOLVE=1 on -
	// see [liveRecordBackedNeedsDiscoveryAddrs]'s own doc comment for
	// why the flag has to gate it here, at the call site, rather than
	// inside this function: a byte-identical demand with the flag off is
	// the migration contract, and a nil store is what keeps this call a
	// no-op whenever that contract applies.
	recordBacked, recordDiags := liveRecordBackedNeedsDiscoveryAddrs(ctx, recordShrinkStore, needs)
	diags = diags.Append(recordDiags)
	if recordDiags.HasErrors() {
		return nil, noProvider, nil, diags
	}

	needsProviders, needsDiags := liveNeedsDiscoveryProviders(config, needs)
	diags = diags.Append(needsDiags)
	if needsDiags.HasErrors() {
		return nil, noProvider, nil, diags
	}
	// needsSet is [needsProviders] as a membership test, built once: it is
	// what tells [liveDiscoverProviderUnavailable] whether a provider
	// that could not be configured is one some declared instance's own
	// IDENTITY depends on (fatal - see that function's doc comment) or one
	// the estate-wide sweep alone would have used (downgradable).
	needsSet := make(map[string]bool, len(needsProviders))
	for _, addr := range needsProviders {
		needsSet[addr.String()] = true
	}

	sweepProviders := liveManagedResourceProviders(config)
	if len(sweepProviders) == 0 {
		// No managed resources at all: nothing to find, nothing that could
		// be undeclared.
		return nil, noProvider, nil, diags
	}

	passProviders := liveDiscoveryPassProviders(sweepProviders, needsProviders)

	// GitHub issue #1513: #1052's ruling is one warning for every Cloud
	// Control listing the run was refused, and each pass below defers its
	// own ([discovery.Request.DeferDeniedSweepWarning], set by
	// liveDiscoverOne). ran is every pass that returned a result,
	// kept even when a later pass fails, and denied raises the one warning
	// over all of them on every return from here on, so an early return
	// loses no denial a pass already recorded.
	var ran []*discovery.Result
	denied := func(diags tfdiags.Diagnostics) tfdiags.Diagnostics {
		return diags.Append(discovery.DeniedSweepWarning(ran...))
	}

	if len(passProviders) == 1 {
		providerAddr := passProviders[0]
		// No ScopeProvider: the single-provider path is the exact call
		// every caller made before issue #69 existed.
		res, discoDiags := liveDiscoverOne(ctx, config, resolutions.All(), nodeRefused, estate, providerAddr, addrs.AbsProviderConfig{}, provs, pol, hintStore, liveView, recordBacked, deposedRecords, cacheVouchTypes, sweepPar, collectUnclaimed, scope)
		if warn, ok := liveDiscoverProviderUnavailable(providerAddr, needsSet, discoDiags); ok {
			diags = diags.Append(warn)
			return nil, noProvider, nil, diags
		}
		ran = append(ran, res)
		diags = diags.Append(discoDiags)
		if discoDiags.HasErrors() {
			return nil, noProvider, nil, denied(diags)
		}
		// What discovery.Merge does for every pass of the multi-provider
		// path below, done here because this path skips Merge: GitHub
		// issue #1657.
		res.AttributeOrphans(providerAddr)
		return res, providerAddr, nil, denied(diags)
	}

	// More than one provider configuration among the estate's managed
	// resources: issue #69. Every pass sees the *whole* estate's
	// resolutions - not a filtered subset - because a live resource's
	// marker can be visible through more than one provider configuration
	// even when its declared instance is not: a type whose list operation is
	// account-global rather than region-scoped (aws_s3_bucket, the
	// alias-e2e fixture's own choice; also IAM and Route53) hands every
	// pass every account's population of it, including objects declared
	// under a different provider configuration. Request.ScopeProvider is
	// what keeps a pass from *binding* through the wrong account while
	// still letting it recognize (via [declared.declares], built from every
	// resolution regardless of provider) that such an object is somebody
	// else's declared, owned resource rather than an orphan to remove.
	passes := make([]discovery.Pass, 0, len(passProviders))
	for _, providerAddr := range passProviders {
		res, discoDiags := liveDiscoverOne(ctx, config, resolutions.All(), nodeRefused, estate, providerAddr, providerAddr, provs, pol, hintStore, liveView, recordBacked, deposedRecords, cacheVouchTypes, sweepPar, collectUnclaimed, scope)
		if warn, ok := liveDiscoverProviderUnavailable(providerAddr, needsSet, discoDiags); ok {
			// Sweep-only provider, unusable for the same reason stock never
			// asks this question in one shot either: its own configuration
			// depends on a managed resource this run has not created yet.
			// Nothing under it could have been swept for before this
			// moment - there is no way to have listed a Kubernetes object
			// in a cluster that does not exist - so this pass contributes
			// no orphans and binds nothing, exactly like a pass over an
			// estate with zero managed resources of its own. The real
			// resource graph configures this provider for real once its
			// dependency is known, the same deferred order stock's own
			// graph already gives it; skipping the pass here does not
			// change what gets created, only when its identity is verified.
			diags = diags.Append(warn)
			continue
		}
		ran = append(ran, res)
		diags = diags.Append(discoDiags)
		if discoDiags.HasErrors() {
			return nil, noProvider, nil, denied(diags)
		}
		passes = append(passes, discovery.Pass{
			Provider: providerAddr,
			Region:   provs.region(providerAddr),
			Result:   res,
		})
	}
	if len(passes) == 0 {
		// Every provider configuration among the sweep's candidates was
		// downgraded above: none of them could be reached, and none of
		// them was needed for any declared instance's own identity either,
		// or this loop would have returned fatally already. [discovery.
		// Merge] with zero passes hands back a Result whose Resolutions is
		// nil, and the caller's `if disco != nil { merged =
		// disco.Resolutions }` would then overwrite the estate's whole,
		// already-config-derived resolution set with nothing - so this
		// case is reported exactly like "nothing waiting on discovery"
		// (len(sweepProviders) == 0 above) rather than handed to Merge.
		return nil, noProvider, nil, denied(diags)
	}

	// GitHub issue #906's toggle, resolved here rather than inside the
	// merge for the same reason internal/live/projection's
	// NodeResolver.NoSourceCreate is resolved at this layer: the strict
	// schema is the command's to read, and the package that acts takes the
	// answer as a plain bool.
	merged, providerOf, mergeDiags := discovery.Merge(estate, passes,
		strict.RecreatesOnProviderChange(identity.ProviderChangeFor(config)))
	diags = diags.Append(mergeDiags)
	if mergeDiags.HasErrors() {
		return merged, noProvider, providerOf, denied(diags)
	}

	// The primary is the first needs-discovery configuration in address
	// order, or the first pass's when nothing needs discovery. It is only
	// ever used for the one thing this pass cannot split by provider - the
	// adoption hint's --region and --endpoint-url flags, see this function's
	// own doc comment - and taking the first in a sorted order rather than
	// whichever the map happened to yield is what keeps a multi-provider
	// estate's rendered hint identical from run to run.
	primary := passProviders[0]
	if len(needsProviders) > 0 {
		primary = needsProviders[0]
	}
	return merged, primary, providerOf, denied(diags)
}

// summaryProviderConfigNotEvaluableForSweep is [liveDiscoverOne]'s
// diagnostic Summary specifically for a [projection.
// ProviderConfigNotEvaluable] failure - never for a schema-read or
// plugin-launch failure, which keep the generic "Provider unavailable for
// marker discovery" summary and stay fatal regardless of needsSet. It
// exists so [liveDiscoverProviderUnavailable] matches on a summary
// this file alone produces for exactly this typed error, rather than on
// rendered error text.
const summaryProviderConfigNotEvaluableForSweep = "Provider configuration not evaluable for marker discovery"

// liveDiscoverProviderUnavailable is [liveDiscover]'s single
// downgrade rule, generic over every provider a config can name rather than
// specific to any one of them: a provider configuration that could not be
// built for the marker-discovery pass is fatal for the whole estate UNLESS
// every one of these holds -
//
//   - no declared instance's own IDENTITY resolution depends on this
//     provider (providerAddr is absent from needsSet, [liveDiscover]'s
//     own needsProviders membership test, which since GitHub issue #1514
//     counts only the blocks this run's -target / -exclude keeps: an
//     excluded block is not planned, so its identity is not this run's to
//     verify) - if it did, "could not verify"
//     really does mean "cannot tell whether this instance already exists",
//     which stays the fatal case ratifyOne (internal/live/liveimport/
//     ratify.go) is the migrate-time analogue of, per instance rather than
//     per pass;
//   - discoDiags carries errors at all;
//   - and the diagnostic is [liveDiscoverOne]'s own "Provider
//     unavailable for marker discovery" - not some other failure (a bad
//     schema read, a plugin crash) this function must not paper over.
//
// The estate-wide sweep exists to find live objects a declared block does
// not mention; a provider whose own configuration cannot yet be evaluated
// because it reads a managed resource this same run has not created has
// necessarily never been reachable by any tool before this moment either -
// there is no way to have listed a Kubernetes object in a cluster that does
// not exist - so skipping its pass loses no coverage anything could have
// had. This is [liveDiscover]'s side of GitHub issue #313's
// provider-configuration dependency-order boundary: [liveProviderData
// Reads] already resolves such a provider's config once its dependency has
// SOME prior identity to read (a record, a migrated marker); when it has
// none - the first-ever create, corpus-eks-basic's own greenfield stage -
// the real resource graph still configures the provider for real once its
// dependency is known, the same deferred order stock's own graph gives it,
// and this function is what keeps the live PRE-pass from refusing a
// question stock never has to answer either.
//
// ok is false whenever discoDiags carries no error, or carries an error
// this function does not recognize as downgradable; the caller's existing
// fatal handling is unchanged in both cases. warn is meaningful only when
// ok is true: the same information as a Warning instead of an Error, so an
// operator still sees exactly what could not be swept and why.
func liveDiscoverProviderUnavailable(providerAddr addrs.AbsProviderConfig, needsSet map[string]bool, discoDiags tfdiags.Diagnostics) (tfdiags.Diagnostics, bool) {
	if needsSet[providerAddr.String()] {
		return nil, false
	}
	if !discoDiags.HasErrors() {
		return nil, false
	}
	for _, d := range discoDiags {
		if d.Severity() != tfdiags.Error || d.Description().Summary != summaryProviderConfigNotEvaluableForSweep {
			return nil, false
		}
	}
	var warn tfdiags.Diagnostics
	for _, d := range discoDiags {
		desc := d.Description()
		warn = warn.Append(tfdiags.Sourceless(
			tfdiags.Warning,
			"Provider unavailable for the estate-wide sweep",
			fmt.Sprintf(
				"%s No declared instance this run acts on depends on this provider configuration for its identity, so this is not fatal: nothing under it could have been swept before now either, since the provider itself could not be reached. Its declared instances proceed; the real apply configures this provider once its own dependency is known, the same order stock's plan graph already gives it.",
				desc.Detail,
			),
		))
	}
	return warn, true
}

// liveDiscoverOne runs [discovery.Discover] through one provider
// configuration: the shared body of both liveDiscover's single-provider
// path and each iteration of its multi-provider loop. scopeProvider is
// [discovery.Request.ScopeProvider]; its zero value means unscoped, which is
// what the single-provider path passes.
// recordKeyPrefixFor is the key namespace this estate's one record envelope
// store (GitHub issue #364) lives under - [projection.RecordKeyPrefix](estate)
// by default, or a record_store block's key_prefix override - or "" for a
// configuration with no live block or no record_store, matching hintStore
// being nil in the same case.
func recordKeyPrefixFor(config *configs.Config, estate string) string {
	if config == nil || config.Module == nil || config.Module.Live == nil || config.Module.Live.RecordStore == nil {
		return ""
	}
	return projection.RecordStoreKeyPrefix(config.Module.Live.RecordStore, estate)
}

// sweepPar is [discovery.Request.SweepParallelism] for this pass, already
// resolved and validated by [liveDiscover] - see
// [sweepParallelismSetting].
func liveDiscoverOne(ctx context.Context, config *configs.Config, resolutions []identity.Resolution, nodeRefused map[string]bool, estate string, providerAddr, scopeProvider addrs.AbsProviderConfig, provs *projectionProviders, pol *policy.Policy, hintStore staterecord.Store, liveView views.LivePlan, recordBacked map[string]bool, deposedRecords map[string]map[string]projection.DeposedRecord, cacheVouchTypes []string, sweepPar int, collectUnclaimed bool, scope identity.Scope) (*discovery.Result, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics

	provider, err := provs.ConfiguredProvider(ctx, providerAddr)
	if err != nil {
		// A distinct Summary for the one class [liveDiscoverProvider
		// Unavailable] may downgrade ([projection.ProviderConfigNotEvaluable]:
		// this provider's own block could not be statically evaluated, not
		// a broken plugin or missing credentials) so that function's match
		// is on the typed error, not on rendered text; every other failure
		// keeps the summary it has always had and stays fatal.
		summary := "Provider unavailable for marker discovery"
		var notEvaluable *projection.ProviderConfigNotEvaluable
		if errors.As(err, &notEvaluable) {
			summary = summaryProviderConfigNotEvaluableForSweep
		}
		return nil, diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			summary,
			fmt.Sprintf("Finding the live resources of this estate needs provider %s, which could not be used: %s.", providerAddr, err),
		))
	}

	req := discovery.Request{
		Estate:            estate,
		Config:            config,
		RecordBackedAddrs: recordBacked,
		DeposedRecords:    deposedRecords,
		Resolutions:       resolutions,
		// GitHub issue #1640: the instances the node took over from the
		// static evaluator are declared though absent from Resolutions,
		// and the Kubernetes leg binds an object whose address
		// annotation names one.
		NodeRefused: nodeRefused,
		// GitHub issue #1176: the same [identity.Scope] resolution was
		// given, carried one pass further. Nil for an untargeted run, and
		// then nothing in discovery behaves differently. It does NOT
		// narrow Resolutions - see [discovery.Request.Scope] for the two
		// questions that do consult it and why the sweep's own listing
		// is not one of them.
		Scope:    scope,
		Provider: provider,
		Region:   provs.region(providerAddr),
		// the stale-state ruling's (#604) ruling: this is the
		// account-inventory question ("what is in my account that this
		// estate does not know about"), and it does not stay
		// unconditional. [collectUnclaimedSetting] is where the run picks
		// it; internal/live/discovery/nativesweep.go is what it costs and
		// what leaving it unset gives up. Sweep itself is untouched -
		// every removal leg runs on every plan, which is the correctness
		// half and is not what the charter reopened.
		CollectUnclaimed: collectUnclaimed,
		// Issue #692 increment 2: one list per type the state cache holds
		// concrete-declared candidates for, so a -refresh=false hit's
		// existence-and-identity evidence comes from this run rather than
		// from trust. Nil on every path that is not serving from cache.
		CacheVouchTypes: cacheVouchTypes,
		// Issue #745: which provider configuration this pass's sightings
		// are evidence about. It is providerAddr, not scopeProvider,
		// because the single-provider path leaves scopeProvider at its
		// zero value and its sightings still have to name the one
		// configuration that produced them.
		VouchProvider: providerAddr,
		// GitHub issue #1513: [liveDiscover] raises #1052's one
		// AccessDenied warning over every pass it ran, so a second
		// provider configuration does not raise a second one.
		DeferDeniedSweepWarning: true,
		Sweep:                   true,
		// GitHub issue #612. The estate-wide sweep's list calls run
		// concurrently (issue #605), and this is the only place in the
		// command layer that says how many at once: without this line the
		// engine's default is the only reachable setting, which is the
		// defect #612 reports. [sweepParallelismSetting] resolved it.
		SweepParallelism: sweepPar,
		Policy:           pol,
		ScopeProvider:    scopeProvider,
		Progress:         liveProgress(liveView),
		// Independent of the Guided cost decision below: HintStore also
		// backs discovery's per-instance located-record fallback for a type
		// with no tags argument and no list route at all
		// (scanTypeLocatedFallback), which has nothing to do with the
		// estate-wide sweep's cost and must not wait on
		// liveApplyGuidedDiscovery's "was a record_store DECLARED,
		// not merely implied" gate - an implied store (#364) is still a
		// real store an earlier migration may have written a located
		// identity into. A nil hintStore (no live block, or one that could
		// not open its store) leaves this nil too, exactly as before.
		HintStore: hintStore,
		// GitHub issue #364: the located identity scanTypeLocatedFallback
		// reads now lives in the same envelope, and the same namespace, an
		// ordinary record-backed instance's value does - see
		// [discovery.Request.KeyPrefix]. Empty when this config declares no
		// record_store (recordKeyPrefixFor's own nil-safety), which matches
		// hintStore being nil in the same case.
		KeyPrefix: recordKeyPrefixFor(config, estate),
	}
	liveApplyGuidedDiscovery(config, hintStore, &req)

	// The sweep legs (GitHub issue #1580): chosen by the provider family's
	// sweep property, never by its name. See [liveSweepLegs].
	sub, known := substrate.ForProvider(providerAddr.Provider.Type)
	legs, sweep, legDiags := provs.liveSweepLegs(ctx, sub, known, providerAddr)
	diags = diags.Append(legDiags)
	req.Sweepers = legs
	req.Sweep = sweep
	req.RecordRemoval = known && recordRemovalLegs[sub.Sweep()]

	// The Cloud Control fallback (issue #47): a type with no native provider
	// list resource can still be enumerated when its mapped CFN type is
	// listable. The engine has carried this since #47 landed, but no command
	// ever constructed the client or the roster, so every run kept the
	// pre-#47 refusal - found when #124's media cohort cleared apply and
	// then refused on aws_medialive_multiplex at replan.
	//
	// The client is built only when the run names an endpoint override
	// (AWS_ENDPOINT_URL*, every emulator and acceptance run) or opts in
	// explicitly for real AWS (cloudControlOptInEnvVar). An unconditional
	// client turned every offline run into per-type network attempts -
	// credential-chain IMDS probes plus a real HTTPS call for each
	// roster-mapped type the mock provider cannot list - which is how the
	// command package's own unit suite blew its 10-minute timeout the first
	// time this wiring landed.
	if ep, on := cloudControlTarget(); on && known && sub.Sweep() == substrate.SweepTaggingIndex {
		if roster, err := registry.Embedded(); err != nil {
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Warning,
				"Cloud Control fallback unavailable",
				fmt.Sprintf("The embedded mapping/registry artifacts did not parse (%s), so types without a native list resource cannot fall back to Cloud Control enumeration this run.", err),
			))
		} else {
			req.Roster = roster
			// Both clients sign as THIS provider configuration's principal
			// (GitHub issue #957): the block's static keys, profile or
			// assume_role, the same identity the plugin leg already runs
			// as, so a two-account estate fetches its tag index once per
			// account rather than twice as the process environment. When
			// the block names a principal the request is signed even
			// against an endpoint override: the emulator verifies no
			// signature, but it resolves the calling account from the
			// access key id in the credential scope, and an unsigned
			// request lands in its default account whatever the block
			// said. A block that names nothing keeps the old behaviour -
			// the default chain, unsigned against an override.
			sweepCreds, explicit := provs.credentials(providerAddr, ep)
			sweepCfg := cloudcontrol.Config{
				Endpoint:             ep,
				Region:               provs.region(providerAddr),
				Credentials:          sweepCreds,
				SignEndpointOverride: explicit,
			}
			req.CloudControl = cloudcontrol.New(sweepCfg)
			// The tagging sweep (issue #51) rides the same gate (#128): one
			// estate-filtered GetResources call replaces the sweep's
			// per-type listing. Absence of either client falls back to the
			// pre-#51 per-type sweep, so the gate's off state is unchanged
			// behavior, same as the Cloud Control fallback above.
			req.Tagging = cloudcontrol.NewTagging(sweepCfg)
			// TaggingSweep is on for every endpoint, real AWS and
			// emulator alike.
			//
			// It was conditional for a while (issue #229): through
			// ghcr.io/lex00/floci@sha256:1362e856..., the emulator served
			// GetResources on the wire but answered from an index fed by
			// only 2 of its 64 services, so a tagged resource came back
			// from its own service's describe call and not from the
			// tagging API. On such an endpoint TaggingSweep=true does not
			// degrade removal detection, it silently disables it: every
			// type the sweep would have covered comes back with zero
			// candidates and no diagnostic says so. The gate that bought
			// safety from that was "off against any loopback endpoint",
			// which is a premise about an emulator dressed up as a
			// property of a host.
			//
			// It cost the whole emulator tier its coverage of this branch.
			// Loopback is exactly what the e2e harnesses and
			// internal/live/flocitest.Endpoint both use, so with the gate
			// in place every e2e run, every cohort-acceptance run and
			// every local run took the per-type List fallback, and
			// discovery.go's sweepViaTagging leg was never reached outside
			// a unit test. Then the emulator was fixed (lex00/floci#229
			// unions the private tag map with a live read of every
			// service's stores), the pin moved, and the gate outlived its
			// reason with a test pinning it.
			//
			// So the premise moved out of this comment and into a
			// measurement: TestTaggingSweepPremiseHoldsForThePinnedEmulator
			// (tagging_sweep_premise_test.go) reads
			// live/floci-capabilities.json's tagging-sweep rows for
			// whatever digest live/floci-image pins and fails if any of
			// them is not "implemented" with no recorded exception - and
			// fails the other way too, if an exception is recorded while
			// this line stays unconditional. A future pin that regresses
			// says so on its own rather than waiting for someone to
			// re-read a comment.
			//
			// The residual case a gate here would have covered is a
			// third-party emulator whose own tagging index is blind. The
			// lever for that is cloudControlEnvVar ("off"), which skips
			// this whole block and returns the run to the pre-#51 per-type
			// sweep. The Cloud Control client above is untouched either
			// way: its own per-candidate GetResource refinement does not
			// go through resourcegroupstaggingapi at all, and #47's
			// fallback for types with no native list resource is
			// unaffected.
			req.TaggingSweep = true
			// GitHub issue #1131's per-service tag-read leg, the repair
			// for #881. Built beside the other two clients and behind the
			// same gate, because it answers the question they cannot:
			// AWS::IAM::InstanceProfile carries no Tags property in its
			// CloudFormation schema, so Cloud Control can never return its
			// marker however it is tagged, and #1134 measured the Resource
			// Groups Tagging API's coverage of IAM differing by target.
			// iam:ListInstanceProfileTags returns the marker on both.
			//
			// The leg's own gate (internal/live/discovery/servicetagread.go)
			// is what keeps it off the runs that do not need it, so
			// building the client here is unconditional within this block:
			// nothing is called until an object's marker has already gone
			// unread by every other route.
			//
			// Through [newServiceTagsReader], which internal/command/
			// live_mv.go also calls: #1274 was live-mv missing this exact
			// leg, and a second construction of it there would have been
			// the same defect waiting on the next command.
			svc := newServiceTagsReader(sweepCfg.Region, ep, sweepCreds)
			req.ServiceTags = svc
			// GitHub issue #1477: the same client is the service LIST leg
			// for a type no other route enumerates
			// (aws_iam_service_linked_role through iam:ListRoles). Wired
			// beside the reader because every object it lists needs the
			// reader to establish ownership; see
			// internal/live/discovery/servicelist.go for the leg and
			// its cost.
			req.ServiceList = svc
		}
	}

	res, discoDiags := discovery.Discover(ctx, req)
	diags = diags.Append(discoDiags)
	return res, diags
}

// cloudControlEnvVar turns the Cloud Control enumeration fallback (and the
// #51 tagging sweep riding the same gate) OFF: set it to "off", "0" or
// "false". The default is ON - against an endpoint override and against
// real AWS alike - because a user with unlistable types is exactly who the
// fallback exists for, and both clients' real-AWS paths (SigV4 through the
// default credential chain, the 30s per-attempt bound) are validated by
// tools/cloudcontrol-probe against a live account (2026-08-14, both the
// Cloud Control and -tag-key modes). Offline test suites that must never
// touch the network set the off value in their TestMain - see
// internal/command's - since a discovery run over roster-mapped types
// otherwise turns into per-type HTTPS calls.
const cloudControlEnvVar = "TOFU_LIVE_CLOUDCONTROL"

// cloudControlTarget resolves where the Cloud Control fallback client
// should point, and whether one should exist at all: the SDK's
// service-specific override first, then the all-services override every
// emulator run (floci, the acceptance tier) sets, then real AWS unless
// cloudControlEnvVar switches the fallback off. The AWS provider resolves
// its own endpoints from the same variables, so a run pointed at an
// emulator sends both the provider's list calls and the fallback's to the
// same place without extra configuration.
func cloudControlTarget() (endpoint string, on bool) {
	switch os.Getenv(cloudControlEnvVar) {
	case "off", "0", "false":
		return "", false
	}
	if v := os.Getenv("AWS_ENDPOINT_URL_CLOUDCONTROL"); v != "" {
		return v, true
	}
	return os.Getenv("AWS_ENDPOINT_URL"), true
}

// guidedDiscoveryDisableEnvVar opts every estate this process plans or
// applies out of the default-on guided discovery
// [liveApplyGuidedDiscovery] turns on, forcing today's full sweep
// regardless of what the "live" block configures. Set it to any non-empty
// value.
//
// The name and shape follow this fork's existing convention for a
// default-on behavior with an environment-variable escape hatch -
// TF_DISABLE_PLUGIN_TLS in meta_providers.go is the precedent - rather than
// a new "live" block attribute: turning guided discovery off is an
// operational lever for a run that is misbehaving, not a decision a team
// checks in and reviews the way estate and record_store are, so it does not
// belong beside them in configuration.
const guidedDiscoveryDisableEnvVar = "TOFU_DISABLE_GUIDED_DISCOVERY"

// defaultAutoGuidedMaxAge is the GuidedMaxAge [liveApplyGuidedDiscovery]
// sets when it turns guided discovery on automatically: a stored hint has
// up to a week to keep narrowing the estate-wide sweep before it is treated
// as though it were never written at all, and discovery falls all the way
// back to full enumeration (see [discovery.Result.GuidedFallback]). A week
// is deliberately generous compared to [defaultGuidedMaxAge] in
// internal/live/discovery/guided.go (24h, the fallback for a direct API
// caller that sets Request.Guided with no GuidedMaxAge of its own): an
// operator who configured a record store already pays for the hint's
// carrier, and defaultAutoGuidedVerifyAge below is what keeps a week-old
// hint from also meaning "drift can hide for a week" - the freshness ceiling
// here only decides when a hint is too old to be worth reading at all.
const defaultAutoGuidedMaxAge = 7 * 24 * time.Hour

// defaultAutoGuidedVerifyAge is the GuidedVerifyAge
// [liveApplyGuidedDiscovery] sets: a hint that is still trusted (younger
// than defaultAutoGuidedMaxAge) but has gone a full day without a fresh sweep
// runs this pass as a full, verifying sweep anyway, exactly as
// Request.GuidedVerify would. This is the policy's own safety valve - a
// standing orphan of a hinted type can surface no later than a day after it
// appears, under these defaults, no matter how generous defaultAutoGuidedMaxAge
// is about trusting the hint for narrowing.
const defaultAutoGuidedVerifyAge = 24 * time.Hour

// liveApplyGuidedDiscovery is issue #64's default-on policy: it turns
// req.Guided on, with req.HintStore, req.GuidedMaxAge and
// req.GuidedVerifyAge populated, whenever all of the following hold -
//
//   - the configuration's "live" block DECLARES a record_store block, the
//     hint's one carrier since issue #109 removed the observational snapshot;
//   - the caller actually opened that store (hintStore non-nil - the same
//     handle the run's record-backed resources and hint write go through,
//     see [liveRunner.PriorState] and [projection.Manager.EnableHint]);
//   - guidedDiscoveryDisableEnvVar is not set to a non-empty value.
//
// Nothing here invents a hint source: a configuration with no record_store
// leaves req untouched, and discovery.Discover behaves exactly as it always
// has for it (Request.Guided's own zero value is false). A run that writes
// the hint and a run that reads one back always agree on where it lives,
// because both go through the one store the record_store block names and
// the one key [projection.HintKey] derives.
//
// See internal/live/discovery/guided.go's file doc comment for the full
// policy statement from the discovery package's own side, including why its
// defaults (defaultGuidedMaxAge, and no automatic GuidedVerifyAge at all) stay
// unchanged for a direct caller of Discover.
func liveApplyGuidedDiscovery(config *configs.Config, hintStore staterecord.Store, req *discovery.Request) {
	if os.Getenv(guidedDiscoveryDisableEnvVar) != "" {
		return
	}
	if config == nil || config.Module == nil || config.Module.Live == nil {
		return
	}
	if config.Module.Live.RecordStore == nil || config.Module.Live.RecordStore.Implied || hintStore == nil {
		// No record store DECLARED (or none could be opened): there is no
		// hint carrier this run was asked to use, and today's full
		// enumeration is exactly right.
		//
		// The Implied clause is issue #364's blast radius held where the
		// issue put it. Every live block now carries a record store
		// (internal/configs.impliedRecordStore), so without this clause
		// guided discovery - an opt-in cost optimization that was reached
		// by declaring a store - would silently become the default for
		// every estate that has a live block at all, which is not
		// something #364 asked for and not something any estate's crossing
		// has measured. It also visibly diverges the two entry points:
		// `plan` under a live block would print discovery's
		// hint-fallback stanza on every first run while
		// `live-plan -estate=<name>` on the same configuration would not,
		// and TestLiveMode_planParity holds those two outputs
		// identical.
		//
		// Whether the implied store should carry the hint too is a real
		// question and a separate one: it is a pure cost decision (guided
		// discovery is defined to produce byte-identical output to a full
		// sweep), so it can be turned on later without changing any plan.
		return
	}

	req.Guided = true
	req.HintStore = hintStore
	req.GuidedMaxAge = defaultAutoGuidedMaxAge
	req.GuidedVerifyAge = defaultAutoGuidedVerifyAge
}

// liveProgressInterval is the minimum time between two heartbeat lines
// [liveProgress] forwards. Discovery reports every single type it
// scans, which for a fast-listing provider can be many per second; printing
// all of them would turn a heartbeat into a scrolling log, which is the
// opposite of unobtrusive. Half a second is frequent enough that a large,
// slow-listing estate never looks hung, and coarse enough that a small,
// fast one prints once or twice and gets out of the way.
const liveProgressInterval = 500 * time.Millisecond

// liveProgress adapts a [views.LivePlan] into a
// [discovery.ProgressFunc], throttling how often it actually renders a
// heartbeat: [discovery.Discover] calls back after every resource type it
// scans, which is finer-grained than anything worth printing, so this is
// where the "how often" decision is made rather than in the discovery
// package or the view. The first event always passes through unthrottled,
// since that is a reader's first evidence the run has not hung, which
// matters more than any timing rule.
//
// The view renders to stderr (see [views.LivePlanHuman.Progress] and,
// under -json, [views.LivePlanJSON.Progress], which is a no-op for the
// same "never stdout" reason), never stdout, so nothing this prints can end
// up in output a script reads from this command - GitHub issue #788's own
// document included: [views.LivePlanDocument] carries no progress
// heartbeat, on purpose, for the same reason it exists in the first place -
// a heartbeat proves a run is alive, it is not a fact about the estate.
func liveProgress(liveView views.LivePlan) discovery.ProgressFunc {
	var last time.Time
	return func(ev discovery.ProgressEvent) {
		now := time.Now()
		if !last.IsZero() && now.Sub(last) < liveProgressInterval {
			return
		}
		last = now
		liveView.Progress(views.LiveProgress{
			TypeName:       ev.TypeName,
			TypesScanned:   ev.TypesScanned,
			ResourcesFound: ev.ResourcesFound,
		})
	}
}

// liveEstateName establishes which estate this run is about.
//
// Two sources, in order. An explicit -estate=<name> wins and is checked
// against the marker grammar. Otherwise the name is read out of the
// configuration itself: every resource that stamps a tofu-estate tag is
// asked what value it stamps, and if they all agree on one, that is the
// estate. That derivation is not a guess about ownership - it is reading the
// same statement the configuration already makes to the cloud on every
// apply, and requiring the whole configuration to agree is what keeps it
// from becoming one.
//
// When neither source answers, the return is an empty name and a warning:
// discovery does not run, the instances that needed it stay unresolved, and
// the omissions section already explains each one. That is the pre-discovery
// behaviour of this command rather than a new failure mode, and turning it
// into an error would make a configuration that never used markers
// unplannable.
func liveEstateName(ctx context.Context, flagValue string, config *configs.Config, needs []identity.Resolution) (string, tfdiags.Diagnostics) {
	name, found, diags := liveEstateFor(ctx, flagValue, config)
	if diags.HasErrors() || name != "" {
		return name, diags
	}

	switch len(found) {
	case 1:
		return "", diags.Append(tfdiags.Sourceless(
			tfdiags.Warning,
			"Invalid estate name in configuration",
			fmt.Sprintf(
				"The configuration stamps tofu-estate = %q, which does not match the marker grammar in live/MARKERS.md, so it cannot be used to find this estate's resources. %s Pass -estate=<name> to name the estate explicitly.",
				found[0], liveUndiscoveredNote(needs),
			),
		))
	case 0:
		return "", diags.Append(tfdiags.Sourceless(
			tfdiags.Warning,
			"No estate name to search by",
			fmt.Sprintf(
				"%s Finding them means listing live resources and reading their tofu-estate markers, and this run has no estate name to look for: no resource in the configuration stamps a tofu-estate tag with a value that can be read from configuration alone. Pass -estate=<name> to name it. Nothing was read from the live system for those instances, and nothing was classified as foreign - which is not a report that no foreign resources exist.",
				liveUndiscoveredNote(needs),
			),
		))
	default:
		return "", diags.Append(tfdiags.Sourceless(
			tfdiags.Warning,
			"Several estates named by the configuration",
			fmt.Sprintf(
				"Resources in this configuration stamp tofu-estate with %s. An estate is the unit of ownership and a run covers exactly one, so which of these to search for is not something this command will pick. %s Pass -estate=<name> to say which.",
				strings.Join(quoteAll(found), " and "), liveUndiscoveredNote(needs),
			),
		))
	}
}

// liveEstateFor resolves the estate name without deciding what a run
// should do when there is not one.
//
// The two sources are the same two [liveEstateName] documents, and this
// is where they are actually read: an explicit -estate=<name>, checked against
// the marker grammar, then the distinct tofu-estate values the configuration
// stamps. The second return is those values, so that a caller with no answer
// can say why - "the configuration names no estate" and "the configuration
// names three" call for different sentences, and only the caller knows what
// its half of the run gave up.
//
// GitHub issue #2293 adds two later sources for a configuration with a live
// block, reached only when the configuration stamps no tofu-estate value at
// all: the backend block's state key, then the root's path in the
// repository. See [liveResolveEstate].
func liveEstateFor(ctx context.Context, flagValue string, config *configs.Config) (string, []string, tfdiags.Diagnostics) {
	estate, _, found, diags := liveResolveEstate(ctx, flagValue, config)
	return estate, found, diags
}

// liveResolveEstate is [liveEstateFor] that also says where the name came
// from: one of the liveEstateSource* values. Precedence is explicit (the flag
// or the live block's estate argument), then the configuration's own
// tofu-estate tags, then the backend key, then the root path, so a root that
// had a name before #2293 keeps it.
func liveResolveEstate(ctx context.Context, flagValue string, config *configs.Config) (string, string, []string, tfdiags.Diagnostics) {
	estate, found, diags := liveEstateDeclared(ctx, flagValue, config)
	if diags.HasErrors() {
		return "", liveEstateSourceNone, found, diags
	}
	if estate != "" {
		if liveEstateFromRun(config, estate) {
			return estate, liveEstateSourceFlag, found, diags
		}
		if flagValue != "" {
			return estate, liveEstateSourceExplicit, found, diags
		}
		return estate, liveEstateSourceTags, found, diags
	}
	if len(found) != 0 || config == nil || config.Module == nil || config.Module.Live == nil {
		return "", liveEstateSourceNone, found, diags
	}
	if name, source := liveDerivedEstate(config.Module); name != "" {
		return name, source, found, diags
	}
	return "", liveEstateSourceNone, found, diags
}

func liveEstateDeclared(ctx context.Context, flagValue string, config *configs.Config) (string, []string, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics

	if flagValue == "" && config != nil && config.Module != nil && config.Module.Live != nil && config.Module.Live.EstateSet {
		flagValue = config.Module.Live.Estate
	}
	if flagValue != "" {
		if !discovery.ValidEstateName(flagValue) {
			return "", nil, diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"Invalid estate name",
				fmt.Sprintf("-estate=%q does not match the tofu-estate marker grammar in live/MARKERS.md: a lowercase letter followed by lowercase letters, digits or hyphens, at most 128 characters.", flagValue),
			))
		}
		// A name -estate gave a root that declares none still has to agree
		// with the tofu-estate tags the configuration stamps, which are the
		// other way a configuration declares its estate.
		if liveEstateFromRun(config, flagValue) {
			found, evalDiags := liveEstateFromConfig(ctx, config)
			diags = diags.Append(evalDiags)
			if tagDiags := liveRunEstateTags(flagValue, found); tagDiags.HasErrors() {
				return "", found, diags.Append(tagDiags)
			}
		}
		return flagValue, nil, diags
	}

	found, evalDiags := liveEstateFromConfig(ctx, config)
	diags = diags.Append(evalDiags)

	if len(found) == 1 && discovery.ValidEstateName(found[0]) {
		return found[0], found, diags
	}
	return "", found, diags
}

// liveMarkerEstate resolves the estate name the run's marker writer
// will stamp with, and says out loud when there is not one.
//
// GitHub issue #644 is what is left of this function. It used to be
// liveStamp: it called internal/live/stamp, which injected the two
// ownership marker tags by rewriting each resource's own HCL body, and it
// re-read that pass's report for resources it had silently failed to mark.
// That engine is gone. The marker writer is
// [projection.NodeResolver.AdjustConfigValue], wired in as
// tofu.ConfigValueAdjuster, which is handed one concrete instance's
// already-evaluated configuration value and writes the two tags into it -
// no HCL rewrite, no per-instance template, and no second implementation
// of "which resources can carry a marker".
//
// What did NOT move to that seam is this: the resolver needs an estate
// name, and a run that has none has to be told so once, in words that say
// which of the three ways it got there. AdjustConfigValue's own Estate ==
// "" branch writes nothing and stays silent precisely because this
// function has already spoken (see that method's doc comment). So this
// runs unconditionally, before the plan walk reaches the first instance,
// exactly where the stamping pass used to.
//
// It still runs after the estate-name derivation for the reason the
// rewrite made load-bearing and that has not gone away: the derivation
// reads tofu-estate values out of the configuration, and a marker writer
// that had already put some there would be the tool reading its own
// handwriting and calling it the author's. The node path never writes into
// the configuration at all, so the ordering is now merely correct rather
// than critical.
//
// With no estate name this is a warning rather than an error - the same
// graceful degradation discovery makes. A configuration that has never
// used markers still plans; it just does not gain them, and the warning
// says what to pass.
func liveMarkerEstate(ctx context.Context, config *configs.Config, estateFlag string) tfdiags.Diagnostics {
	estate, declared, diags := liveEstateFor(ctx, estateFlag, config)
	if diags.HasErrors() || estate != "" {
		return diags
	}

	switch {
	case len(declared) == 0:
		return diags.Append(tfdiags.Sourceless(
			tfdiags.Warning,
			"Ownership markers not stamped",
			fmt.Sprintf(
				"This run has no estate name, so the %s and %s tags from live/MARKERS.md were not added to the resources that do not already carry them: nothing in the configuration stamps a tofu-estate tag with a value readable from configuration alone, and no -estate=<name> was given. Resources this configuration creates or updates will carry no ownership marker, which means a later run cannot find them by marker and will report them as foreign. Pass -estate=<name> to stamp them.",
				discovery.TagEstate, discovery.TagAddress,
			),
		))
	case len(declared) == 1:
		return diags.Append(tfdiags.Sourceless(
			tfdiags.Warning,
			"Ownership markers not stamped",
			fmt.Sprintf(
				"The configuration stamps %s = %q, which does not match the marker grammar in live/MARKERS.md, so this run has no estate name to stamp missing markers with. Pass -estate=<name> to name the estate explicitly.",
				discovery.TagEstate, declared[0],
			),
		))
	default:
		return diags.Append(tfdiags.Sourceless(
			tfdiags.Warning,
			"Ownership markers not stamped",
			fmt.Sprintf(
				"Resources in this configuration stamp %s with %s. An estate is the unit of ownership and a run covers exactly one, so which of these to stamp the unmarked resources with is not something this command will pick. Pass -estate=<name> to say which.",
				discovery.TagEstate, strings.Join(quoteAll(declared), " and "),
			),
		))
	}
}

// liveUnmarkedApplyGaps is GitHub issue #950's node-path equivalent of
// the retired HCL-rewrite stamp's own plan-time "Unstamped marker-only
// resource" error (liveStampGaps, deleted by GitHub issue #644/#944 -
// see that function's own final form, git history over this file).
//
// The gap: [projection.NodeResolver.AdjustConfigValue] - the marker writer
// every plan and apply now goes through unconditionally (GitHub issue
// #644's safety fix) - writes NO diagnostic at all when a needs-discovery
// resource's type has nowhere to carry a marker
// ([markers.Taggable] false): it returns the evaluated configuration
// unchanged, silently. Nothing before this call ever said so on the live
// plan/apply path either - [lint.CheckWith]'s markerless-type veto only
// catches the population GitHub issue #698's hand-curated table already
// knows about (internal/live/identity/markerless_generated.go), and a real
// provider schema can say "no tags" for a type that table has never heard
// of. The only place that ever reported the remainder was
// `choudoufu live-check`, run separately, after a plan proposing to create
// the same object had already been approved and applied. This wires the
// identical predicate ([check.NodeStampUnmarkedApply], the same function
// GitHub issue #454 built for the offline report) into the plan itself, so
// the run that would create the unfindable object is the one that refuses.
//
// store is read whenever a record store is open, never gated on
// [nodeResolveEnabled]: unlike the sweep-demand shrink
// [liveRecordBackedNeedsDiscoveryAddrs] itself exists for (edge 3,
// gated so a flag-off run sees byte-identical discovery demand), this
// check is answering "would the writer succeed", and the writer it is
// asking about already runs unconditionally, flag on or off. Called from
// both live_plan.go's own "-estate" pipeline and live_mode.go's
// PriorState, at the same point each already calls
// [liveMarkerEstate] - after schemas, resolutions and the estate name
// are all settled, before the plan walk reaches the first instance.
//
// scope is GitHub issue #1203's addition, the same [identity.Scope] the
// resolution, discovery and projection passes are already given and nil for
// every untargeted run. It narrows this pass twice, at two different costs:
//
//   - the record reads below, which are one GetIdentity per needs-discovery
//     instance and FATAL on a read failure. A -target run has no business
//     failing on a record it was never going to consult, so an out-of-scope
//     instance is dropped before the store is asked about it.
//   - the refusal itself, inside [check.NodeStampUnmarkedApply]. See that
//     function's own doc comment for the ruling and for why an in-scope
//     block still refuses.
//
// GitHub issue #1637 (ruled 2026-09-27) narrows it once more: when the
// refusal would fire and store is open, this asks whether the store is
// writable ([projection.RecordStore.ProbeWritable]). If it is, the apply
// records each such instance's identity and a later run finds the object
// by that record, so the refusal is skipped for every type whose identity
// the apply can record ([projection.ApplyRecordsIdentity]). With no store,
// or a store this run may only read, it fires as before.
//
// The second return is every instance that exemption let through
// ([check.NodeStampUnmarkedApplyRecordOnly]). An apply passes it to
// [projection.WriteBackRequest.UnmarkedApplyAddrs] so a record it cannot
// derive for one of them fails the run (GitHub issue #1743).
func liveUnmarkedApplyGaps(ctx context.Context, config *configs.Config, resolutions *identity.Result, resourceSchemas map[string]providers.Schema, store *projection.RecordStore, estate string, scope identity.Scope) (tfdiags.Diagnostics, []addrs.AbsResourceInstance) {
	var diags tfdiags.Diagnostics
	needs := liveInScopeResolutions(resolutions.NeedsDiscovery(), scope)
	recordBacked, recordDiags := liveRecordBackedNeedsDiscoveryAddrs(ctx, store, needs)
	diags = diags.Append(recordDiags)
	if recordDiags.HasErrors() {
		return diags, nil
	}
	refusals := check.NodeStampUnmarkedApply(config, resolutions, resourceSchemas, estate, recordBacked, scope, false)
	if !refusals.HasErrors() || store == nil {
		return diags.Append(refusals), nil
	}
	// GitHub issue #1637, ruled 2026-09-27: a run whose record store is
	// writable records the identity of what it cannot mark, so the refusal
	// steps aside for it. Asked only now, with a refusal in hand, because
	// the answer costs a write (see [projection.RecordStore.ProbeWritable]).
	writable, err := store.ProbeWritable(ctx)
	if err != nil {
		diags = diags.Append(tfdiags.Sourceless(tfdiags.Warning, "Could not tell whether the record store is writable", fmt.Sprintf(
			"A resource below has nowhere to carry an ownership marker, and this run could create it anyway if it could record the identity in the estate's record store. Writing to the store to find out failed: %s. The run treats the store as read-only.", err,
		)))
	}
	if !writable {
		return diags.Append(refusals), nil
	}
	exempted, recordOnly := check.NodeStampUnmarkedApplyRecordOnly(config, resolutions, resourceSchemas, estate, recordBacked, scope, true)
	return diags.Append(exempted), recordOnly
}

// liveInScopeResolutions drops the resolutions whose block a
// -target / -exclude run leaves out of the plan graph.
//
// It exists because the resolution list deliberately keeps an out-of-scope
// block - see [identity.Scope]'s own doc comment: that list is also the
// estate sweep's declared set, and dropping a block from it would turn
// every live object it owns into an orphan. So each pass that would ACT on
// a resolution narrows for itself, at the point it acts, which is the same
// placement [projection.Options.Scope] and [discovery.Request.Scope] use.
//
// A nil scope - every untargeted run - returns the input unchanged rather
// than a copy, so nothing about an ordinary run's allocation or ordering
// moves.
func liveInScopeResolutions(in []identity.Resolution, scope identity.Scope) []identity.Resolution {
	if scope == nil {
		return in
	}
	out := make([]identity.Resolution, 0, len(in))
	for _, r := range in {
		if scope(r.Addr.ConfigResource()) {
			out = append(out, r)
		}
	}
	return out
}

// liveUndiscoveredNote names what a run without discovery leaves
// unresolved, so that every warning above says what it costs.
func liveUndiscoveredNote(needs []identity.Resolution) string {
	addrs := make([]string, 0, len(needs))
	for _, r := range needs {
		addrs = append(addrs, r.Addr.String())
	}
	sort.Strings(addrs)
	if len(addrs) > 6 {
		addrs = append(addrs[:6], fmt.Sprintf("and %d more", len(addrs)-6))
	}
	if len(needs) == 0 {
		return "Nothing in this configuration needs an ownership marker to be found, but the estate-wide sweep does: it is what finds resources this estate owns and no longer declares, and it did not run."
	}
	noun := "instances have"
	if len(needs) == 1 {
		noun = "instance has"
	}
	return fmt.Sprintf(
		"%d resource %s an identity the provider assigned at create time (%s), which only an ownership marker can recover; the plan below proposes creating them.",
		len(needs), noun, strings.Join(addrs, ", "))
}

// liveEstateFromConfig reads the distinct tofu-estate values the
// configuration stamps, sorted, over the whole static module tree.
//
// The walk itself is [discovery.DeclaredEstateNames]. It used to be written
// out here and again, body for body, in internal/live/check - the two have
// to give the same answer, since they report on the same run, and nothing
// was watching either of them. Issue #285.
func liveEstateFromConfig(ctx context.Context, config *configs.Config) ([]string, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	return discovery.DeclaredEstateNames(ctx, config), diags
}

// liveNeedsDiscoveryProviders is the set of provider configurations
// marker discovery's config-driven scan has to list through: every distinct
// one among the needs-discovery resolutions' own resource blocks, sorted so
// the caller's loop and its choice of primary are the same on every run.
//
// GitHub issue #283. This used to return exactly one, and refuse outright
// when the needs-discovery resolutions spanned more than one - "Marker
// discovery across several provider configurations" - on the reasoning that
// a list issued against the wrong account or region reports an estate as
// missing rather than as unreachable, which is a worse failure than a
// refusal. That reasoning is still exactly right; what changed is that it no
// longer implies a single configuration per run. Issue #69 had already built
// the mechanism that satisfies it: [discovery.Request.ScopeProvider] narrows
// which resolutions a pass treats as waiting to be found to the ones whose
// own resource block uses that pass's provider configuration, so a pass
// never lists for - and can never bind - a resource belonging to another
// account or region. Running one scoped pass per configuration and merging
// ([discovery.Merge]) issues every list against the configuration the
// resource itself names, which is stronger than the old rule rather than a
// relaxation of it: the old rule guaranteed one right answer and refused
// everything else, this one gives every resource its own right answer.
//
// The estate that made the difference matter is a CloudFront estate. WAFv2
// web ACLs for CloudFront and ACM certificates for CloudFront must live in
// one particular region while the rest of the estate does not, so AWS's own
// guidance produces a default provider configuration plus an aliased one,
// with discovery-needing resources on both sides. That is the ordinary shape
// of a CDN estate, not an exotic one.
//
// An empty result alongside no error means nothing needs discovery at all -
// a configuration entirely of client-named resources, for instance - which
// tells the caller the sweep alone gets to pick a provider.
func liveNeedsDiscoveryProviders(config *configs.Config, needs []identity.Resolution) ([]addrs.AbsProviderConfig, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics

	seen := make(map[string]addrs.AbsProviderConfig)
	for _, r := range needs {
		modCfg, ok := identity.ConfigForModule(config, r.Addr.Module)
		if !ok || modCfg.Module == nil {
			continue
		}
		rc, ok := modCfg.Module.ManagedResources[r.Addr.Resource.Resource.String()]
		if !ok {
			continue
		}
		addr := providerConfigAddr(modCfg, rc)
		seen[addr.String()] = addr
	}

	if len(seen) == 0 {
		if len(needs) == 0 {
			return nil, diags
		}
		return nil, diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"No provider for marker discovery",
			"Resource instances are waiting on marker discovery, but none of them could be traced back to a resource block in the configuration. The resolutions and the configuration come from different runs; this is a bug.",
		))
	}

	return sortedProviderConfigs(seen), diags
}

// sortedProviderConfigs flattens a set of provider configurations keyed by
// their own address string into a slice in address order, so every loop over
// them and every "first one" taken from them is the same on every run
// regardless of Go's map iteration order.
func sortedProviderConfigs(seen map[string]addrs.AbsProviderConfig) []addrs.AbsProviderConfig {
	out := make([]addrs.AbsProviderConfig, 0, len(seen))
	for _, addr := range seen {
		out = append(out, addr)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// liveManagedResourceProviders is the estate-wide sweep's candidate
// set: every distinct provider configuration among the configuration's
// managed resources, sorted for a deterministic loop order. A configuration
// with one entry here behaves exactly as it always has - a single call to
// [discovery.Discover], no merge step at all. More than one is issue #69's
// case: liveDiscover loops the sweep once per entry and
// [discovery.Merge] combines the results, rather than refusing the way this
// package used to whenever an estate's managed resources spanned more than
// one provider configuration regardless of whether marker discovery was
// even implicated.
func liveManagedResourceProviders(config *configs.Config) []addrs.AbsProviderConfig {
	seen := make(map[string]addrs.AbsProviderConfig)
	walkManagedResources(config, func(rc *configs.Resource, modCfg *configs.Config) {
		if ti, ok := identity.LookupType(rc.Type); ok && ti.RecordBacked {
			// GitHub issue #73's record-backed resources (null_resource,
			// terraform_data, and the time_*, random_*, tls_* and local_*
			// families - including the secret-bearing ones since issue #365
			// slice 3, which are record-backed exactly as their siblings are
			// and differ only in whether the operator asked for the record to
			// be written) have no
			// cloud object and no marker of any kind, so they are never a
			// candidate for the estate-wide sweep's provider set: there is
			// nothing for a sweep issued through their provider to find,
			// and no discovery.Discover call makes sense against a
			// provider with no listable, taggable resources at all.
			return
		}
		addr := providerConfigAddr(modCfg, rc)
		seen[addr.String()] = addr
	})
	if len(seen) == 0 {
		// day2_remove's own shape (live/GAUNTLET.md #7), not a configuration
		// with nothing to sweep: this walk answers "which providers does a
		// managed resource use right now", and a block that WAS declared
		// and got deleted this run is exactly the case a removal sweep
		// exists to catch - it can never show up in this walk by
		// construction, because the walk only ever sees what is still
		// declared. Before this fallback, an estate whose last non-record-
		// backed resource had just been removed (this walk's only
		// remaining candidate) skipped liveDiscover's sweep entirely,
		// silently: the caller's own "nothing to find, nothing that could
		// be undeclared" comment was true of the walk's OWN candidate set
		// but false of the estate, whose orphan the sweep exists precisely
		// to find. Falling back to the root module's own declared provider
		// blocks - present whether or not anything currently uses them -
		// keeps the estate-wide sweep running against the same provider(s)
		// this estate has always planned through, the same way stock's own
		// state-based orphan handling never depends on the CURRENT config
		// still declaring an instance of the removed block's type. Found
		// crossing corpus-lambda-simple's own day2_remove: the estate's
		// sole module call is its only non-record-backed resource source,
		// so deleting it left ONLY random_pet.this declared - record-
		// backed, and excluded above by construction - and the sweep for
		// the function, the role and the log group never ran at all.
		for _, pc := range config.Module.ProviderConfigs {
			addr := config.ResolveAbsProviderAddr(addrs.LocalProviderConfig{LocalName: pc.Name, Alias: pc.Alias}, addrs.RootModule)
			seen[addr.String()] = addr
		}
	}
	return sortedProviderConfigs(seen)
}

// liveDiscoveryPassProviders is the set of provider configurations
// [liveDiscover] runs one scoped [discovery.Discover] pass through: the
// union of the estate-wide sweep's candidates and the configurations the
// needs-discovery resolutions themselves use.
//
// The union rather than the sweep set alone is what makes "every
// needs-discovery resolution has exactly one pass scoped to it" a property
// of the construction. Both sets are derived the same way - every managed
// resource block's own [providerConfigAddr] - so in every case that can
// actually arise the needs set is already contained in the sweep set and the
// union changes nothing. The one difference between them is
// [liveManagedResourceProviders]'s record-backed filter, and taking the
// union means a resolution that ever ends up both record-backed and waiting
// on marker discovery still gets a pass instead of being silently skipped by
// every one of them, which would leave it unbound with nothing said about
// why. A pass that finds nothing is visible in the run's own report; a
// resolution with no pass at all is a resource nobody looked for, and
// nothing says so.
func liveDiscoveryPassProviders(sweep, needs []addrs.AbsProviderConfig) []addrs.AbsProviderConfig {
	seen := make(map[string]addrs.AbsProviderConfig, len(sweep)+len(needs))
	for _, addr := range sweep {
		seen[addr.String()] = addr
	}
	for _, addr := range needs {
		seen[addr.String()] = addr
	}
	return sortedProviderConfigs(seen)
}

// livePlanAdoptable is [views.LivePlanDocument.Adoptable] and .Swept, read
// off the same foreign report the human "Adoptable" and "Foreign
// resources" sections render (GitHub issue #962). Both slices are non-nil
// so the document prints `[]` rather than `null` for an empty section, the
// way Bound, Omissions and Unowned already do.
// livePlanForeign projects the sweep's unclaimed items into the document's
// own shape (#1197).
//
// A separate projection rather than a field on the adoptable one, because the
// two answer different questions: an adoptable resource matched a declared
// instance exactly and carries the marker pair that would claim it, and a
// foreign one matched nothing. Collapsing them would need an adoptable row
// with its identifying fields empty, which reads as a match that failed
// rather than a resource nobody declared.
//
// Returns nil rather than an empty slice for a run that sweep nothing, so the
// document's own "foreign": null is distinguishable from "foreign": [] by a
// reader that cares - and [LivePlanDocument.Swept] says which types were
// listed, which is the field that decides what an empty list means.
func livePlanForeign(rep views.LiveForeign) []views.LivePlanForeign {
	if len(rep.Items) == 0 {
		return nil
	}
	out := make([]views.LivePlanForeign, 0, len(rep.Items))
	for _, item := range rep.Items {
		row := views.LivePlanForeign{
			TypeName:    item.TypeName,
			LiveID:      item.LiveID,
			DisplayName: item.DisplayName,
			Why:         item.Why,
		}
		for _, tag := range item.Tags {
			if tag.Key == markers.TagEstate {
				row.HeldBy = tag.Value
				break
			}
		}
		out = append(out, row)
	}
	return out
}

// livePlanControllerHeld projects the controller-held rows, AWS and
// Kubernetes alike (#1606, #1607), into the document; nil for none, which the field omits.
func livePlanControllerHeld(rep views.LiveForeign) []views.LivePlanControllerHeld {
	if len(rep.ControllerHeld) == 0 {
		return nil
	}
	out := make([]views.LivePlanControllerHeld, 0, len(rep.ControllerHeld))
	for _, h := range rep.ControllerHeld {
		out = append(out, views.LivePlanControllerHeld{
			TypeName:    h.TypeName,
			LiveID:      h.LiveID,
			DisplayName: h.DisplayName,
			Kind:        h.Kind,
			Controller:  h.Controller,
			HeldBy:      h.HeldBy,
			Addr:        h.Addr,
		})
	}
	return out
}

func livePlanAdoptable(rep views.LiveForeign) ([]views.LivePlanAdoptable, []string) {
	adoptable := make([]views.LivePlanAdoptable, 0, len(rep.Candidates))
	for _, c := range rep.Candidates {
		matched := make([]views.LivePlanMatchedArgument, 0, len(c.Matched))
		for _, m := range c.Matched {
			matched = append(matched, views.LivePlanMatchedArgument{Attribute: m.Key, Value: m.Value})
		}
		adoptable = append(adoptable, views.LivePlanAdoptable{
			Addr:          c.Addr,
			TypeName:      c.TypeName,
			LiveID:        c.LiveID,
			Matched:       matched,
			MarkerEstate:  c.MarkerEstate,
			MarkerAddress: c.MarkerAddress,
			AdoptCommand:  c.Hint,
		})
	}
	swept := make([]string, 0, len(rep.Swept))
	swept = append(swept, rep.Swept...)
	return adoptable, swept
}

// liveForeignReport converts the classification into the view's wire
// format. It carries data across, never rendered text: the wording of the
// section is the view's business, and this function producing sentences
// would put half the output in the wrong package.
func liveForeignReport(res *foreign.Result, disco *discovery.Result) views.LiveForeign {
	if res == nil {
		return views.LiveForeign{}
	}

	rep := views.LiveForeign{
		Estate:       res.Estate,
		Swept:        res.Swept,
		SweepCovered: res.SweepCovered,
	}
	if disco != nil {
		// the CollectUnclaimed ruling (#604):
		// a run that did not ask the account-inventory question must say
		// so rather than let "nothing was swept" read as "there is
		// nothing". See [discovery.Result.NativeSweepSkipped].
		rep.NativeSweepSkipped = disco.NativeSweepSkipped
	}
	for _, rm := range res.Removals {
		rep.Removals = append(rep.Removals, views.LiveRemoval{
			Addr:        rm.Addr.String(),
			TypeName:    rm.TypeName,
			LiveID:      rm.LiveID,
			DisplayName: rm.DisplayName,
			Marker:      rm.Normalized,
			BlockGone:   rm.BlockGone,
			Swept:       rm.Swept,
			Why:         rm.Why,
		})
	}
	for _, g := range res.SweepGaps {
		rep.SweepGaps = append(rep.SweepGaps, views.LiveSweepGap{
			TypeName: g.TypeName,
			Reason:   string(g.Reason),
			Detail:   g.Detail,
		})
	}
	for _, f := range res.Foreign {
		rep.Items = append(rep.Items, views.LiveForeignItem{
			TypeName:    f.TypeName,
			LiveID:      f.LiveID,
			DisplayName: f.DisplayName,
			Tags:        liveTags(f.Tags),
			Why:         f.Why,
		})
	}
	for _, c := range res.Candidates {
		matched := make([]views.LiveTag, 0, len(c.Matched))
		for _, m := range c.Matched {
			matched = append(matched, views.LiveTag{Key: m.Attr, Value: m.Value})
		}
		rep.Candidates = append(rep.Candidates, views.LiveBindCandidate{
			Addr:          c.Addr.String(),
			TypeName:      c.TypeName,
			LiveID:        c.LiveID,
			DisplayName:   c.DisplayName,
			Tags:          liveTags(c.Tags),
			Matched:       matched,
			MarkerEstate:  c.MarkerEstate,
			MarkerAddress: c.MarkerAddress,
			Hint:          c.Hint,
		})
	}
	for _, r := range res.Renames {
		rep.Renames = append(rep.Renames, views.LiveRename{
			OldAddr:     r.Old.String(),
			NewAddr:     r.New.String(),
			TypeName:    r.TypeName,
			LiveID:      r.LiveID,
			DisplayName: r.DisplayName,
			Command:     r.Command,
		})
	}
	for _, a := range res.Ambiguous {
		live := make([]string, 0, len(a.Live))
		for _, l := range a.Live {
			id := l.LiveID
			if id == "" {
				id = "no identity"
			}
			if l.DisplayName != "" && l.DisplayName != l.LiveID {
				id += ", " + l.DisplayName
			}
			live = append(live, fmt.Sprintf("%s (%s)", l.Marker, id))
		}
		rep.AmbiguousRenames = append(rep.AmbiguousRenames, views.LiveRenameAmbiguity{
			Block:    a.Block,
			Live:     live,
			Declared: a.Declared,
			Detail:   a.Detail,
		})
	}
	for _, e := range res.OtherEstates {
		rep.OtherEstates = append(rep.OtherEstates, views.LiveEstateCount{
			Estate: e.Estate,
			Count:  e.Count,
			Types:  e.Types,
		})
	}
	for _, u := range res.Unswept {
		rep.Unswept = append(rep.Unswept, views.LiveUnsweptType{
			TypeName: u.TypeName,
			Reason:   string(u.Reason),
			Detail:   u.Detail,
		})
	}
	for _, h := range res.ControllerHeld {
		row := views.LiveControllerHeld{
			TypeName:    h.TypeName,
			LiveID:      h.ImportID,
			DisplayName: h.DisplayName,
			Kind:        h.Kind,
			Controller:  h.Controller,
			HeldBy:      h.HeldBy,
		}
		if h.Marked {
			row.Addr = h.Addr.String()
		}
		rep.ControllerHeld = append(rep.ControllerHeld, row)
	}
	for _, f := range res.ParentReads {
		rep.ParentReads = append(rep.ParentReads, views.LiveParentRead{
			TypeName:    f.TypeName,
			Parent:      f.Parent,
			ParentAddr:  f.ParentAddr.String(),
			ParentValue: f.ParentValue,
			LiveID:      f.LiveID,
			DisplayName: f.DisplayName,
			Removal:     f.Removal,
			Withheld:    f.Withheld,
		})
	}
	return rep
}

// livePlannedCreates is every address the plan actually proposes to
// create, in the order [plans.Changes.Resources] carries them - the input
// the lookalike guard needs, since it warns about the plan's own actions
// rather than about what discovery merely left unbound. A replace (however
// it is spelled: [plans.Replace], [plans.DeleteThenCreate],
// [plans.CreateThenDelete], [plans.ForgetThenCreate]) is deliberately
// excluded: the address already has a prior-state entry, so there is no
// question of it duplicating a live resource nobody owns.
func livePlannedCreates(plan *plans.Plan) []addrs.AbsResourceInstance {
	if plan == nil || plan.Changes == nil {
		return nil
	}
	var out []addrs.AbsResourceInstance
	for _, rc := range plan.Changes.Resources {
		if rc.Action == plans.Create {
			out = append(out, rc.Addr)
		}
	}
	return out
}

// liveLookalikeReport converts the lookalike guard's findings into the
// view's wire format, the same split [liveForeignReport] and
// [liveUnownedReport] keep: data across the package boundary, never
// rendered text. postCreate answers [views.LiveLookalike.PostCreateMarker]
// per create; nil answers false for every one.
func liveLookalikeReport(warnings []foreign.Lookalike, postCreate func(addrs.AbsResourceInstance) bool) []views.LiveLookalike {
	if len(warnings) == 0 {
		return nil
	}
	out := make([]views.LiveLookalike, 0, len(warnings))
	for _, w := range warnings {
		matched := make([]views.LiveTag, 0, len(w.Matched))
		for _, m := range w.Matched {
			matched = append(matched, views.LiveTag{Key: m.Attr, Value: m.Value})
		}
		out = append(out, views.LiveLookalike{
			Addr:             w.Addr.String(),
			TypeName:         w.TypeName,
			LiveID:           w.LiveID,
			DisplayName:      w.DisplayName,
			Matched:          matched,
			MarkerEstate:     w.MarkerEstate,
			MarkerAddress:    w.MarkerAddress,
			Hint:             w.Hint,
			HeldBy:           w.HeldBy,
			PostCreateMarker: postCreate != nil && postCreate(w.Addr),
		})
	}
	return out
}

// livePostCreateMarker answers, per planned create, whether its type's
// create call withholds the marker so that it is written only after the
// create returns (GitHub issue #1084): the same [substrate.PostCreateWrite]
// question the create and write sides of the apply ask, with only the
// address set as the create side asks it, so the lookalike warning cannot
// disagree with what the apply will do. It names no type: at provider
// 6.59.0 the AWS family answers true for aws_route53_zone and
// aws_route53_health_check, the two declarable types whose CloudFormation
// counterparts are tag_on_create false (GitHub issue #2009).
func livePostCreateMarker(config *configs.Config, schemas map[string]providers.Schema, facts substrate.Facts) func(addrs.AbsResourceInstance) bool {
	return func(addr addrs.AbsResourceInstance) bool {
		schema, ok := schemas[addr.Resource.Resource.Type]
		if !ok || schema.Block == nil {
			return false
		}
		surface, ok := substrate.SurfaceOf(identity.ProviderTypeOf(config, addr), schema.Block)
		if !ok {
			return false
		}
		_, _, needed, _ := substrate.PostCreateWrite(surface, substrate.Created{Addr: addr}, facts)
		return needed
	}
}

func liveTags(tags []foreign.Tag) []views.LiveTag {
	out := make([]views.LiveTag, 0, len(tags))
	for _, t := range tags {
		out = append(out, views.LiveTag{Key: t.Key, Value: t.Value})
	}
	return out
}

func quoteAll(names []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, fmt.Sprintf("%q", n))
	}
	return out
}

// providerConfigAddr is the absolute provider configuration a resource block
// uses: [providerscope.ResolveResource] walking every ancestor module call's
// `providers = {...}` mapping between modCfg (the static module the block
// itself is declared in) and the root, honouring an aliased mapping instead
// of ignoring it. GitHub issue #188; the resolution core is
// internal/live/providerscope, built and tested separately from this
// wiring.
func providerConfigAddr(modCfg *configs.Config, rc *configs.Resource) addrs.AbsProviderConfig {
	return providerscope.ResolveResource(modCfg, rc)
}

// walkManagedResources calls fn once for every managed resource in cfg's
// whole static module tree, root first, then children in name order - the
// command-layer counterpart of the five walkers' own traversal, for the
// handful of places here that still need to look a resource block up by
// hand rather than through an identity.Resolution's already module-
// qualified address. fn is given the [configs.Config] node the resource is
// declared in, not just its path, because [providerConfigAddr] needs the
// node itself to walk ancestor module calls' providers mappings.
func walkManagedResources(cfg *configs.Config, fn func(rc *configs.Resource, modCfg *configs.Config)) {
	if cfg == nil || cfg.Module == nil {
		return
	}
	for _, rc := range cfg.Module.ManagedResources {
		fn(rc, cfg)
	}
	for _, name := range identity.SortedChildNames(cfg.Children) {
		walkManagedResources(cfg.Children[name], fn)
	}
}

// liveUnownedReport converts the projection's refused live resources
// into the view's wire format. estate is this run's estate name: with one, an
// unmarked resource is adoptable and the exact tag values to write travel
// along; without one there is nothing to offer, and the entry renders as in
// the way with the reason. Like liveForeignReport, this carries data
// across and never rendered text.
func liveUnownedReport(res *projection.Result, estate string) []views.LiveUnowned {
	if res == nil {
		return nil
	}
	items := make([]views.LiveUnowned, 0, len(res.Unowned))
	for _, u := range res.Unowned {
		item := views.LiveUnowned{
			Addr:     u.Addr.String(),
			TypeName: u.TypeName,
			LiveID:   u.ImportID,
			HeldBy:   u.Estate,
		}
		if u.Estate == "" && estate != "" {
			item.MarkerEstate = estate
			if u.AddressMarker {
				// GitHub issue #1108: only a tag surface carries a
				// tofu-address. On a Kubernetes label surface the
				// adoption is the one estate label and nothing else
				// (#1016), so the field stays empty and the view
				// offers the write that would actually adopt it.
				item.MarkerAddress = markers.EscapeAddress(u.Addr.String())
			}
		}
		items = append(items, item)
	}
	return items
}

// liveOmissions converts the projection's omissions into the view's
// wire format, preserving the builder's ordering.
func liveOmissions(res *projection.Result) []views.LiveOmission {
	if res == nil {
		return nil
	}
	oms := make([]views.LiveOmission, 0, len(res.Omitted))
	for _, om := range res.Omitted {
		oms = append(oms, views.LiveOmission{
			Addr:   om.Addr.String(),
			Reason: string(om.Reason),
			Detail: om.Detail,
		})
	}
	return oms
}

// liveBoundReport builds live-plan -json's "bound[]" section (GitHub
// issue #788): one entry per DECLARED instance the projection actually
// admitted into prior state (res.Materialized), naming the identity it
// bound to and which of this fork's own admission paths supplied it.
// Unowned and Omitted already have their own JSON-ready reports
// (liveUnownedReport, liveOmissions, both marshaled straight
// through by [views.LivePlanDocument]); this is the third section the
// issue asks for, and the one with no existing report to reuse - see the
// issue's own text for why: nothing before this recorded "bound" as its
// own list, only "not bound, and here is why" (Omitted) and "in the way of
// binding" (Unowned).
//
// merged is the resolutions [projection.BuildWith] actually consumed
// (identical to res.Materialized/res.Omitted's own inputs - see
// livePlan's own "merged" local), and preSweep is
// [liveNeedsDiscoverySet]'s pre-discovery address set: the only way
// left, once discovery has run, to tell "the marker sweep is what bound
// this address" apart from "this address was always concrete". Binding a
// ClassNeedsDiscovery resolution REWRITES it to identity.ClassConcrete
// (internal/live/discovery's declaredInstances and multiprovider.go bind
// steps both construct the replacement with exactly that class), so by the
// time this function runs, Class alone can no longer tell a marker-bound
// aws_vpc apart from a client-named aws_s3_bucket that was concrete from
// the moment identity.Resolve first saw it - both are ClassConcrete here.
// preSweep is what still remembers the difference.
//
// Two of [views.LivePlanBoundSource]'s four values - record and cache -
// are never produced by this function, not because the classification
// logic is wrong but because this command's own "-estate" form never opens
// what either one needs. A record source needs a live block's own
// record_store, and the "-estate" form by definition has no live block at
// all (a configuration that has one is delegated to PlanCommand - see this
// file's own doc comment on LivePlanCommand.Execute's alias); a cache source
// needs [projection.Options.StateCache], which livePlan's own BuildWith
// call above never sets, on purpose (this diagnostic command "neither
// reads nor writes the #685 state cache", this file's top-of-file doc
// comment). Both constants stay defined for the day a plain "choudoufu
// plan"/"apply" under a live block (live_mode.go's own pipeline, which
// DOES open a record store and DOES read the #685 cache) grows the same
// -json document; a caller reading this command's own output should not
// expect to see either value today.
func liveBoundReport(res *projection.Result, merged []identity.Resolution, preSweep map[string]bool) []views.LivePlanBound {
	if res == nil {
		return nil
	}
	byAddr := make(map[string]identity.Resolution, len(merged))
	for _, r := range merged {
		byAddr[r.Addr.String()] = r
	}
	items := make([]views.LivePlanBound, 0, len(res.Materialized))
	for _, addr := range res.Materialized {
		key := addr.String()
		r, ok := byAddr[key]
		if !ok || r.Undeclared {
			// !ok should not happen - every materialized address came from
			// a resolution in this same merged list - but skipping rather
			// than panicking turns a future bug into a missing row instead
			// of a crashed plan. Undeclared instances are the marker
			// sweep's own orphans (no resource block of their own), never
			// one of the "declared instance"s bound[] is defined over.
			continue
		}
		// GitHub issue #967: the identity comes from the PROJECTION, not
		// from the resolution that fed it. r.ImportID is what the
		// pre-projection resolver had settled before anything read the
		// live system, and three of the four admission paths this
		// function classifies have nothing there: a record-located
		// instance's id lives in the record store, a parent-derived
		// one's only exists once its parents are materialized, and a
		// needs-discovery one the marker sweep failed to bind keeps its
		// empty ClassNeedsDiscovery resolution even when GitHub issue
		// #364's record-first read materializes it anyway. Every one of
		// those still bound to a real live object, and the row that
		// omitted its identity was the one shape a reader most needs it
		// on - see [projection.Result.BoundIdentity].
		//
		// r.ImportID stays as the fallback rather than being dropped:
		// for a ClassConcrete resolution the two agree by construction,
		// and if a future materialization route ever lands an instance
		// in Materialized without recording what it bound to, saying
		// what the resolver settled is better than saying nothing. It
		// is never a DIFFERENT object - the projection refuses to
		// materialize an instance at an identity it did not verify - so
		// this can go stale, never wrong.
		boundIdentity, recorded := res.BoundIdentity(addr)
		if !recorded {
			boundIdentity = r.ImportID
		}
		item := views.LivePlanBound{
			Addr:           key,
			TypeName:       addr.Resource.Resource.Type,
			Identity:       boundIdentity,
			IdentityValues: r.IdentityValues,
		}
		switch {
		case preSweep[key]:
			item.Source = views.LivePlanBoundMarker
		case liveClassTable[r.Class].boundFromRecord:
			item.Source = views.LivePlanBoundRecord
		default:
			item.Source = views.LivePlanBoundDerived
		}
		items = append(items, item)
	}
	return items
}

// liveNeedsDiscoverySet is [liveBoundReport]'s own preSweep
// argument: the address set of every instance identity.Resolve classified
// ClassNeedsDiscovery BEFORE [liveDiscover] ran, read from the same
// *identity.Result livePlan's own "resolutions" local already holds at
// that point (liveDiscover takes it by value and returns a separate
// []identity.Resolution in disco.Resolutions, so resolutions itself is
// never mutated - reading NeedsDiscovery() off it after discovery has run
// is exactly as safe as reading it before).
func liveNeedsDiscoverySet(resolutions *identity.Result) map[string]bool {
	needs := resolutions.NeedsDiscovery()
	if len(needs) == 0 {
		return nil
	}
	set := make(map[string]bool, len(needs))
	for _, r := range needs {
		set[r.Addr.String()] = true
	}
	return set
}

// livePlanDiagnostics converts a run's accumulated diagnostics into
// [views.LivePlanDocument.Diagnostics]'s own wire format, sorted the same
// way [View.Diagnostics] sorts before rendering them as prose - so that a
// diff between a human-mode run's diagnostic order and this document's own
// carries no meaning by itself.
func livePlanDiagnostics(diags tfdiags.Diagnostics) []views.LivePlanDiagnostic {
	if len(diags) == 0 {
		return nil
	}
	diags.Sort()
	out := make([]views.LivePlanDiagnostic, 0, len(diags))
	for _, d := range diags {
		severity := "error"
		if d.Severity() == tfdiags.Warning {
			severity = "warning"
		}
		desc := d.Description()
		out = append(out, views.LivePlanDiagnostic{
			Severity: severity,
			Summary:  desc.Summary,
			Detail:   desc.Detail,
		})
	}
	return out
}

// liveStateFileNote reports a state file sitting in the working
// directory. Live mode does not read it, does not write it, and does not
// care what it says, but silently ignoring a file that every other OpenTofu
// command treats as authoritative would be a nasty surprise.
func (c *LivePlanCommand) liveStateFileNote() tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics
	path := filepath.Join(c.WorkingDir.RootModuleDir(), arguments.DefaultStateFilename)
	if _, err := os.Stat(path); err != nil {
		return diags
	}
	return diags.Append(tfdiags.Sourceless(
		tfdiags.Warning,
		"State file present but not consulted",
		fmt.Sprintf(
			"%s exists in this directory and was not read. A live-markers run has no authoritative state: prior state for this plan was built by reading the live system, and nothing was written back. Whatever that file records has no effect on the plan below, and the file itself is left untouched.",
			path,
		),
	))
}

// liveDataReads is GitHub issue #179's pre-resolution data-read phase,
// shared by every command that resolves identity: live-plan, plain
// plan/apply under a live block (live_mode.go), and live-mv. It analyzes
// offline which data sources identity resolution demands, and when there
// are any, reads the eligible ones through the same configured provider
// instances the projection builder uses. The returned map feeds
// [identity.Context.DataResults].
//
// An error is fatal to the run: either a demanded data source is not
// readable before the plan (the analysis's class-specific refusal says
// why), or a read itself failed (the provider's error, quoted). Proceeding
// past one would just re-refuse the same sites with the generic wording.
//
// The common case - a configuration whose identities need no data source -
// takes the analysis's probe and nothing else: no provider configured, no
// network call, no behavior change.
//
// # The provider boundary, and why this path has one now
//
// This call site handed the read phase the UNRESTRICTED provider seam until
// an adversarial audit on 2026-08-21. The root-output class one function
// down had had [liveProviderReads] since the class was built, and the
// reasoning written down for leaving this one alone was that identity's
// contract is fatal, so confining it would turn a read into a refusal.
//
// That reasoning had the sign backwards. HANDOFF.md's "a wrong marker
// outranks a missing one" says a refusal is the better of the two outcomes,
// and the thing being refused here is running an arbitrary local program -
// data "external"'s whole contract - to work out where to write a marker,
// before discovery, before lint, before anything in the run could stop it.
// This is also the path with the reach: live/LIMITATIONS.md counts the
// identity read class in the thousands of sites, against the root-output
// class's handful.
//
// So both classes now pass through the same seam, built from the same
// derivation ([dataread.ReadableProviders]), and the analysis draws the same
// line a second time ([dataread.Options.ProviderManagedTypes]). What still
// differs between them is only what an excluded source COSTS: here it is
// [dataread.Read]'s existing fatal refusal, naming the data source and the
// provider; there it is one output rendering as "+".
func liveDataReads(ctx context.Context, config *configs.Config, provs livePlanProviders, resourceSchemas map[string]providers.Schema, scope identity.Scope) (map[string]cty.Value, tfdiags.Diagnostics) {
	managedTypes := provs.managedTypesByProvider(ctx)
	analysis := dataread.Analyze(ctx, config, dataread.Options{
		Schemas:              resourceSchemas,
		Scope:                scope,
		ProviderManagedTypes: managedTypes,
	})
	if analysis.Empty() {
		return nil, nil
	}
	return dataread.Read(ctx, config, analysis, liveProviderReads{
		inner: provs,
		live:  dataread.ReadableProviders(config, analysis, managedTypes),
	})
}

// liveRootOutputDataReads is the same phase's SECOND demand class,
// GitHub issue #349's sub-problem 2: the data sources a root-level `output`
// block's value reaches, read live so that [projection.ApplyRootOutputValues]
// can compute the output's prior value instead of leaving it unset and
// letting every run render it as newly created.
//
// It is scoped, not fatal, in both halves. The analysis
// ([dataread.AnalyzeRootOutputs]) skips what it cannot read rather than
// refusing the configuration, and the read ([dataread.ReadForOutputs])
// carries on past a source that fails. Nothing this function returns can
// stop a run: the worst case is the one an operator already had, an output
// showing "+".
//
// The provider seam it hands the read phase is [liveProviderReads], the same
// one the identity class above uses since the boundary was widened to cover
// both.
//
// Cost: one ReadDataSource per data BLOCK a root output reaches, shared
// across that block's instances, and none at all for a configuration whose
// outputs reach no data source - which is every estate the plan-call budget
// ratchet (live/plan-budget.json) measures, since tools/estate-gen's
// generated estates declare no root outputs.
//
// # Known limitation: the same data source is read twice per run
//
// This pre-plan read and the plan graph's own read of the same data block are
// two separate ReadDataSource calls to the provider. For an ordinary data
// source that costs one extra remote GET. For a data source whose read has a
// SIDE EFFECT - data.vault_aws_access_credentials mints a fresh STS
// credential per call is the clearest example - it means two credentials get
// minted where an operator running stock OpenTofu would see one.
//
// It is not cheaply avoidable, and the reason is upstream rather than here.
// internal/tofu's planDataSource sets priorVal to cty.NullVal
// unconditionally: the plan graph never consults prior state for a data
// source, so there is no value to seed and no cache to prime. Suppressing the
// second read would mean changing stock OpenTofu's own data-source planning,
// which is exactly what HANDOFF.md's "parity is the bar" rules out - and the
// failure mode of getting it wrong is a plan rendered against a stale read.
//
// Nor can the phase avoid it by declining to read side-effecting sources:
// nothing in a provider schema says a data source has a side effect, so the
// only way to know is a hand-list of type names, which the standing bar
// ("everything must be derived") refuses and which would buy exactly the
// types someone thought of.
//
// The identity read class has had the same property since #179 and for the
// same reason; this is a note about both, written here because this is the
// class that widened the population it applies to.
func liveRootOutputDataReads(ctx context.Context, config *configs.Config, provs livePlanProviders, resourceSchemas map[string]providers.Schema, scope identity.Scope) (map[string]cty.Value, tfdiags.Diagnostics) {
	managedTypes := provs.managedTypesByProvider(ctx)
	analysis := dataread.AnalyzeRootOutputs(ctx, config, dataread.Options{
		Schemas:              resourceSchemas,
		Scope:                scope,
		ProviderManagedTypes: managedTypes,
	})
	if analysis.Empty() {
		return nil, nil
	}
	return dataread.ReadForOutputs(ctx, config, analysis, liveProviderReads{
		inner: provs,
		live:  dataread.ReadableProviders(config, analysis, managedTypes),
	})
}

// livePlanProviders is what both read classes need from the command layer's
// provider pool: a configured provider per provider configuration, plus which
// managed resource types each provider's own schema declares.
//
// It is an interface rather than [*projectionProviders] for the reason
// [liveResolve] takes one: the whole hazard these two functions carry is
// WHICH provider answers, and a test that cannot substitute one cannot see
// that. Before this existed, the two seams had no command-layer test at all
// and a revert of the confinement below would have gone unnoticed by CI.
type livePlanProviders interface {
	dataread.Providers

	// managedTypesByProvider feeds [dataread.Options.ProviderManagedTypes]
	// and [dataread.LiveProviders]. Unexported so the interface stays this
	// package's own seam rather than a general one.
	managedTypesByProvider(ctx context.Context) map[addrs.Provider]map[string]bool
}

// liveProviderReads is the structural half of the data-read phase's safety
// boundary: a [dataread.Providers] seam that can only ever hand back a
// provider this configuration manages live objects through
// ([dataread.LiveProviders]), or one of the two separately-ruled cross-stack
// read classes' own providers ([dataread.ReadableProviders]).
//
// The analysis draws the same line, and this draws it again at the one point
// where it becomes a real process doing a real thing. That redundancy is the
// point. The rule being enforced is that live-plan's pre-plan phase makes
// read-only calls to the same remote APIs the projection is already reading
// and does nothing else - and the shape that would violate it,
// data "external", runs a program named by its own arguments on the machine
// running the plan. A boundary that exists only as a classification is one
// refactor away from being bypassed by a caller that constructs an analysis
// some other way; a boundary that also owns the provider handle cannot be.
//
// Both demand classes pass through it. The identity class did not until an
// adversarial audit found it unconfined - see [liveDataReads] - which is
// the reason the redundancy paragraph above is not decoration: the
// classification half of the boundary had been correct all along for a class
// whose call site did not use it.
type liveProviderReads struct {
	inner dataread.Providers
	live  map[addrs.Provider]bool
}

func (p liveProviderReads) ConfiguredProvider(ctx context.Context, addr addrs.AbsProviderConfig) (providers.Interface, error) {
	if !p.live[addr.Provider] {
		return nil, fmt.Errorf(
			"%s manages no live object in this configuration, so the pre-plan data-read phase will not configure it: this phase reads only the remote APIs this run is already reading the estate through",
			addr.Provider)
	}
	return p.inner.ConfiguredProvider(ctx, addr)
}

// liveTargetScope is GitHub issue #352: which resource blocks a
// -target or -exclude run still evaluates, for the passes that run in front
// of the plan and so have no graph of their own to prune.
//
// It is nil - and costs nothing at all - for a run that passed neither flag,
// which is every run this fork has made until now and every run of an estate
// that does not scope itself.
//
// For a run that did pass one, the answer comes from the plan graph, through
// [tofu.Context.TargetedResources], rather than from a rule this package
// works out for itself. Targeting includes a targeted resource's
// dependencies, transitively, over the same reference edges the graph is
// built from; re-deriving that here would be a second set of targeting
// semantics, and the failure mode when two such sets drift is a projection
// missing a resource the plan does act on, which plans a create over
// something that already exists.
//
// The state passed to the graph build is empty on purpose. This asks which
// CONFIGURATION blocks survive, and the projection that would fill a state in
// is three passes further down - it is the thing this scope exists to let run
// at all.
func liveTargetScope(ctx context.Context, tfCtx *tofu.Context, config *configs.Config, targets, excludes []addrs.Targetable) (identity.Scope, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	if len(targets) == 0 && len(excludes) == 0 {
		return nil, diags
	}

	kept, graphDiags := tfCtx.TargetedResources(ctx, config, states.NewState(), &tofu.PlanOpts{
		Mode:        plans.NormalMode,
		SkipRefresh: true,
		Targets:     targets,
		Excludes:    excludes,
	})
	diags = diags.Append(graphDiags)
	if graphDiags.HasErrors() {
		return nil, diags
	}
	log.Printf("[TRACE] live: -target/-exclude leaves %d resource block(s) in the plan graph", len(kept))

	return func(addr addrs.ConfigResource) bool {
		_, ok := kept[addr.String()]
		return ok
	}, diags
}

// liveResolve is the identity resolution every live-mode command runs -
// live-plan, plain plan/apply under a live block, and live-mv - with GitHub
// issue #284's second pass folded in. All three call it rather than resolving
// for themselves, because a rename computed over a different identity map
// from the plan's would rewrite a marker the plan then disputes.
//
// # The two passes
//
// A first pass refuses the ACM/Route53 validation shape, and every shape like
// it, for a value the PROVIDER knows and the configuration cannot state:
//
//	resource "aws_route53_record" "cert_validation" {
//	  for_each = { for dvo in aws_acm_certificate.cert.domain_validation_options : ... }
//	}
//
// [identity.DemandedManagedReads] reads that pass's own refusals back as the
// managed resource blocks whose values would settle them.
// [projection.PlanInstances] then asks each block's own provider what it
// would fill in for a create - no cloud, no marker, no discovery, only a
// configured provider process - and a second pass resolves with those values
// in hand.
//
// # The bound: exactly one retry, and it is structural
//
// This is straight-line code rather than a loop, and the bound is a property
// of PlanInstances rather than a budget someone could raise.
// [projection.PlanInstances] plans a CREATE from a null prior state and never
// consults the resolution at all, so a third pass would be handed the
// identical value map the second was, and would produce the identical answer.
// A counter would suggest otherwise.
//
// # Why the second pass has to earn its place
//
// The first pass's diagnostics are kept unless the second pass raises
// strictly fewer errors. A second pass is given MORE information, so it
// ordinarily refuses less; but supplying [identity.Context.ManagedResults]
// also changes which references resolution treats as symbolic, and a
// reference that took the symbolic formula route on the first pass can take
// the evaluate-and-refuse route on the second. Without this test, wiring the
// second pass in would trade a class of refusals away for another class of
// refusals somewhere else, and the totals would hide it.
//
// The common case pays nothing at all: a first pass that resolved cleanly
// returns immediately, and one that refused for reasons naming no managed
// block never configures a provider.
// provs is the interface rather than [*projectionProviders] on purpose: the
// second pass's whole hazard is which provider answers, and a test that
// cannot substitute one cannot see that.
func liveResolve(ctx context.Context, config *configs.Config, provs projection.Providers, resourceSchemas map[string]providers.Schema, dataResults map[string]cty.Value, scope identity.Scope) (*identity.Result, tfdiags.Diagnostics) {
	ictx := identity.Context{
		// GitHub issue #2133, finding 4: the subscription an azurerm or
		// azapi block that names none is configured with, read by the same
		// function the Resource Graph sweep's environment fallback is
		// ([projectionProviders.resourceGraphClientFor], through
		// azsweep.Attrs.WithEnv), so identity and the sweep cannot
		// disagree about it.
		Cloud:       identity.CloudContext{SubscriptionID: azsweep.EnvSubscriptionID(os.Getenv), Environment: azsweep.EnvEnvironment(os.Getenv)},
		Schemas:     resourceSchemas,
		DataResults: dataResults,
		// GitHub issue #352, and nil for an untargeted run. See
		// [liveTargetScope] and [identity.Scope].
		Scope: scope,
	}
	first, firstDiags := identity.ResolveWith(ctx, config, ictx)
	if !firstDiags.HasErrors() {
		return first, firstDiags
	}

	// Offline, and free: this reads the first pass's own refusals. Nothing
	// demanded means a second pass has nothing new to work from, so no
	// provider is configured and no plan call is made.
	if len(identity.DemandedManagedReads(first, firstDiags)) == 0 {
		return first, firstDiags
	}

	// Narrowed to the target set since GitHub issue #1258; see
	// [projection.PlanInstancesIn] for why nothing an in-scope block needs
	// is lost, and TestProviderWorkOverTargetExcludedBlocks for the count.
	planned, planDiags := projection.PlanInstancesIn(ctx, config, provs, scope)
	// PlanInstances never fails its caller - a resource it cannot plan is
	// simply absent - so these are logged rather than raised. Raising them
	// would turn a run that refuses today into a run that refuses today plus
	// an aside about a provider.
	for _, d := range planDiags {
		log.Printf("[TRACE] live: planning managed values for the second resolution pass: %s", d.Description().Summary)
	}
	if len(planned) == 0 {
		return first, firstDiags
	}

	ictx.ManagedResults = planned
	second, secondDiags := identity.ResolveWith(ctx, config, ictx)
	if errorCount(secondDiags) >= errorCount(firstDiags) {
		log.Printf("[TRACE] live: the second resolution pass refused %d site(s) against the first pass's %d; keeping the first pass",
			errorCount(secondDiags), errorCount(firstDiags))
		return first, firstDiags
	}
	if downgraded := downgradedToDiscovery(first, second); downgraded != "" {
		log.Printf("[TRACE] live: the second resolution pass downgraded %s to needs-discovery; keeping the first pass", downgraded)
		return first, firstDiags
	}
	return second, secondDiags
}

// errorCount is the number of error-severity diagnostics, which is what
// [liveResolve] compares its two passes on. Warnings are excluded
// deliberately: a pass that resolved more and warned more about what it
// resolved is the better pass.
func errorCount(diags tfdiags.Diagnostics) int {
	n := 0
	for _, d := range diags {
		if d.Severity() == tfdiags.Error {
			n++
		}
	}
	return n
}

// downgradedToDiscovery names an instance the first pass resolved to a
// computable identity and the second pass demoted to [identity.
// ClassNeedsDiscovery], or "" when there is none. It is the half of the
// ratchet that counting error diagnostics cannot see, and it is measured
// rather than hypothetical.
//
// Supplying [identity.Context.ManagedResults] makes a reference to a covered
// managed resource evaluable, so [identity.resolver.isSymbolic] stops routing
// it down the symbolic-formula path. For an argument whose covered value is
// UNKNOWN that trades a working formula for a discovery request. Measured on
// simpleinfra's shared acm-certificate module against the real AWS provider
// 6.59.0: aws_acm_certificate_validation.cert resolves
// "PARENT_DERIVED ${aws_acm_certificate.cert.arn}" on a first pass and
// NEEDS_DISCOVERY/SIBLING_APPLY on a second. That type is untaggable, so the
// demotion turns into a hard stamp refusal one stage later - a refusal this
// function's caller never sees, because internal/live/stamp runs downstream
// of it. Counting identity's own errors would therefore have called a net
// LOSS a net win.
//
// The right fix is in internal/live/identity: a covered reference whose value
// is unknown should fall back to the symbolic path, so the formula survives.
// Until it does, this keeps the second pass from being enabled at a cost.
func downgradedToDiscovery(first, second *identity.Result) string {
	if first == nil || second == nil {
		return ""
	}
	was := make(map[string]identity.Class, first.Len())
	for _, r := range first.All() {
		was[r.Addr.String()] = r.Class
	}
	for _, r := range second.All() {
		if !liveClassTable[r.Class].needsDiscovery {
			continue
		}
		if prior, ok := was[r.Addr.String()]; ok && !liveClassTable[prior].needsDiscovery {
			return r.Addr.String()
		}
	}
	return ""
}

// liveProviderDataReads is GitHub issue #313's provider-configuration
// dependency-order fixpoint: whatever a PROVIDER BLOCK's own arguments need
// - `provider "kubernetes" { host = data.aws_eks_cluster.cluster.endpoint }`
// is the corpus-eks-basic shape this exists for - read ahead of time, so
// [projectionProviders.providerConfigValue] can configure a provider whose
// configuration reads another provider's already-existing live object, the
// same value stock OpenTofu's ordinary plan graph would supply once prior
// state exists.
//
// It is [liveResolve]'s own two-pass shape run one layer over, and it
// reuses that fixpoint's exact machinery rather than a new one:
// [dataread.AnalyzeProviderConfigs] classifies (a demand class of its own,
// never probed by identity resolution because a provider block is not an
// identity-bearing position); [identity.DemandedManagedReads] - already
// built for identity's own refusals - reads [dataread.Analysis.
// ManagedRefusals] just as well, because both raise the identical
// [configs.RefusedReference]-tagged diagnostic; [projection.ReadInstances] -
// #187's read half, built and tested, never wired to a production caller
// until this one - performs the one narrow live read the demand names,
// using resolutions' own already-settled identity for it; a second analyze-
// and-read pass with that value supplied closes the loop.
//
// A source neither pass can read costs nothing new: [dataread.
// AnalyzeProviderConfigs] is SCOPED, so an unreadable one is simply absent
// from the result, and providerConfigValue sees exactly the same "Provider
// unavailable" diagnostic it always has for that provider configuration -
// unchanged, not a new refusal. Bounded to maxProviderDataReadPasses passes,
// never unbounded: a pass that gains nothing new over the pass before it
// has nothing left to offer a further one, so the loop always stops itself
// well before the cap in the overwhelmingly common case (zero or one
// provider-config data source at all), and the cap is a backstop for a
// demand chain deeper than anything measured yet.
//
// A later pass does not re-read what an earlier one answered (GitHub issue
// #1537): every pass shares one [dataread.ReadMemo], which hands back an
// earlier pass's answer for a source instance whose decoded request is
// unchanged and reads only the rest - sources newly readable on this pass,
// and sources whose arguments the managed values just read have changed.
// Before it, data.aws_region.current on the live-target-provider-work
// fixture was read once per pass; see
// TestProviderConfigFixpointReadsEachSourceOncePerRequest.
//
// A pass beyond the first closes a read-side chain more than one hop deep:
// corpus-eks-basic's own provider "kubernetes" block reads
// data.aws_eks_cluster.cluster, which reads module.eks.cluster_id (a module
// output), which reads aws_eks_cluster.this[0].id - the shape the original
// single retry closed. That instance's own identity is GitHub issue #364's
// PARENT_DERIVED shape (name = local.cluster_name =
// "test-eks-${random_string.suffix.result}"), so reading it needs its own
// parent's value first - [expandFormulaParents] pulls that parent
// (random_string.suffix, record-backed, no live object at all) into the
// SAME [projection.ReadInstances] call, and recordStore is what lets that
// call materialize it (see [ReadInstances]'s own recordBacked branch)
// instead of omitting it as before. Once that parent is read, a pass this
// loop's cap makes possible - not the original single retry - is what
// reads aws_eks_cluster.this[0]'s own live attributes in turn.
//
// provs is confined through [liveProviderReads] for the data-read half,
// exactly as [liveDataReads] confines its own - the 2026-08-21 audit's
// finding was that this package's OWN wiring, not internal/live/dataread's
// classification, is where an unconfined seam let an ordinary configuration
// run a local-execution provider from an identity-bearing position, and a
// second demand class built the same way inherits the same duty to draw
// the line again at this call site rather than trust classification alone.
// [projection.ReadInstances]'s own call is not similarly wrapped, matching
// [liveResolve]'s identical, already-audited call to
// [projection.PlanInstances]: a managed resource's provider comes from its
// own declared block, never from this phase's data-source boundary.
// readPar is GitHub issue #626's knob, resolved once by the caller (both
// callers do it at the top of the run, before any provider process starts) and
// taken as an argument rather than read from the environment here, so that one
// run cannot use two different bounds and a bad setting is reported once.
//
// scope is GitHub issue #1258's second leg, the run's own [identity.Scope],
// and it narrows this pass in two places. [dataread.Options.Scope] drops a
// provider-configuration data source the plan graph does not contain, which
// is where nearly all of the saving is: a source the plan will not read is
// one whose value would sit in front of a diff that cannot match it, the
// same rule [analyzer.classify] already applies to the other two demand
// classes. The demand list underneath it needs no second filter, which is
// the one thing GitHub issue #1258 asked for that turned out not to be
// there; the loop below says why.
//
// What it gives up, on the one run that can notice: a provider whose own
// configuration needs a source this now declines to read cannot be
// configured for the rest of that run. Nothing in the plan graph wants it -
// the same targeting that dropped the source dropped every block using that
// provider, or the source would be in scope - but the estate-wide sweep
// still asks for it, since [liveManagedResourceProviders] is read off
// the whole configuration. GitHub issue #1514 is what makes that safe: such
// a pass is the "Provider unavailable for the estate-wide sweep" warning,
// fatal only for a provider a needs-discovery instance THIS RUN ACTS ON
// uses, and such an instance is in scope by construction. The sweep set is
// left whole on purpose - narrowing it would give up unclaimed inventory
// and vouching for that provider's objects, which is an estate-wide
// question a -target flag was never asked about.
//
// It is inert on this path today, and stated rather than left to be
// rediscovered: [projection.ReadInstances] reads its concrete instances through
// the same sequential materialize loop it always has - only
// [projection.BuildWith]'s own concrete phase starts a read prefetch - so
// nothing here is concurrent at any setting. It is passed anyway because this
// is a projection read pass built from a [projection.Options], and the day
// ReadInstances grows the same prefetch, it should inherit the bound the
// operator set for the run rather than silently take ten.
//
// priorManaged is GitHub issue #1543's leg: managed instance values a caller
// ALREADY HAS, in the same shape [projection.ReadInstances] returns, seeded
// into the first analysis and into the read loop's own live map so that
// neither asks the cloud for what is already in hand. Nil on the plan paths,
// which have no prior state by construction and read every value they need.
// live-import is the one caller that does have it: the stock state file it is
// migrating IS prior state, and it holds a value for every managed instance in
// the estate, including the record-backed ones whose record the migration has
// not written yet. That last part is not a saving but the whole point -
// corpus-eks-basic's data.aws_eks_cluster.cluster reaches
// module.eks.aws_eks_cluster.this[0], whose own identity is
// [identity.ClassParentDerived] on random_string.suffix, which is
// [identity.ClassRecordBacked]; [projection.ReadInstances] materializes a
// record-backed instance from recordStore, the migration is what SEEDS that
// store, and at the point this runs it is still empty, so without a seed the
// read returns nothing and the chain stops one hop short. Measured: the plan
// path reads both instances and the migrate path read neither, from the same
// demand list of the same two addresses.
//
// GitHub issue #1113 widened what the loop reads and what it returns. A
// provider block that reads a managed value itself - `host =
// aws_eks_cluster.this.endpoint`, or `host = module.eks.cluster_endpoint`,
// the terraform-aws-modules/eks v19+ shape - demands that instance exactly
// as a data source's argument does ([dataread.Analysis.ProviderManagedRefusals]),
// and the second return value is every managed value the loop holds, for
// [projectionProviders.providerConfigValue] to answer that reference from
// through [dataread.ProviderConfigEvaluator]. The maintainer's ruling on
// that issue fixes the cost of each outcome, and the diagnostics returned
// carry it: an instance a provider block demands that the provider reports
// ABSENT is a cluster not created yet, and configures nothing, as stock's
// graph would not either; one whose read FAILED is an error, because a
// cluster that exists and could not be read must not be reported as one
// that is not there. A failed read of an instance only a data source
// demands is unchanged - traced, not raised - since that is the path every
// estate before this issue ran on.
//
// serving is [dataread.Options.ServingProviders]: live-import passes true.
func liveProviderDataReads(ctx context.Context, config *configs.Config, provs livePlanProviders, resourceSchemas map[string]providers.Schema, resolutions *identity.Result, recordStore *projection.RecordStore, readPar int, scope identity.Scope, priorManaged map[string]cty.Value, serving bool) (map[string]cty.Value, map[string]cty.Value, tfdiags.Diagnostics) {
	var fatal tfdiags.Diagnostics
	managedTypes := provs.managedTypesByProvider(ctx)
	opts := dataread.Options{Schemas: resourceSchemas, ProviderManagedTypes: managedTypes, Scope: scope, LiveManagedResults: priorManaged, ServingProviders: serving}
	confined := func(a *dataread.Analysis) dataread.Providers {
		return liveProviderReads{inner: provs, live: dataread.ReadableProviders(config, a, managedTypes)}
	}

	// GitHub issue #1537: one memo for every pass of this run, so a pass
	// reads only the sources an earlier pass has not already answered with
	// the same request. A source whose arguments the newly read managed
	// values change is read again; see [dataread.ReadMemo] for the rule.
	memo := dataread.NewReadMemo()
	analysis := dataread.AnalyzeProviderConfigs(ctx, config, opts)
	results, diags := dataread.ReadProviderConfigsMemo(ctx, config, analysis, confined(analysis), memo)
	for _, d := range diags {
		log.Printf("[TRACE] live: provider-configuration data reads: %s", d.Description().Summary)
	}

	live := make(map[string]cty.Value, len(priorManaged))
	for addr, val := range priorManaged {
		live[addr] = val
	}
	readOpts := projection.Options{RecordStore: recordStore, ReadParallelism: readPar}
	const maxProviderDataReadPasses = 5
	for pass := 1; pass < maxProviderDataReadPasses; pass++ {
		demand := identity.DemandedManagedReads(resolutions, analysis.ManagedRefusals())
		providerDemanded := make(map[string]bool)
		for _, d := range identity.DemandedManagedReads(resolutions, analysis.ProviderManagedRefusals()) {
			for _, inst := range d.Instances {
				providerDemanded[inst.Addr.String()] = true
			}
		}
		var instances []identity.Resolution
		for _, d := range demand {
			if !d.Complete {
				continue
			}
			for _, inst := range d.Instances {
				if _, already := live[inst.Addr.String()]; !already {
					instances = append(instances, inst)
				}
			}
		}
		// No liveInScopeResolutions here, deliberately: GitHub issue
		// #1258 names it for this list and it is unreachable. Every entry
		// comes from analysis.ManagedRefusals(), and both sites that record
		// one ([analyzer.recordManagedRefusal] and [analyzer.classify]'s
		// own CategoryManagedResource arm) sit PAST the out-of-scope early
		// return the option above installs, so an out-of-scope source
		// demands nothing at all. An in-scope source's own managed
		// dependency is in scope by construction - it is a reference edge,
		// and the plan graph this scope is read off keeps a kept node's
		// dependencies and drops an excluded node's dependents. The one
		// state that would need the filter, an in-scope block reading an
		// out-of-scope one, is the state this file's own instrument says
		// targeting cannot produce. Reverting the filter changes no count
		// on the fixture; reverting the option above turns the record row
		// red.
		instances = expandFormulaParents(resolutions, instances)
		if len(instances) == 0 {
			// Nothing new demanded that a prior pass has not already read;
			// see [projection.ReadInstances]'s own completeness rule for
			// why a block already fully read never re-appears here.
			break
		}

		read, readDiags := projection.ReadInstances(ctx, config, instances, provs, readOpts)
		for _, d := range readDiags {
			log.Printf("[TRACE] live: reading managed values for provider-configuration data reads (pass %d): %s", pass, d.Description().Summary)
		}
		if read != nil {
			fatal = fatal.Append(providerManagedReadFailures(read.Unread, providerDemanded))
		}
		if read == nil || len(read.Values) == 0 {
			break
		}
		gained := false
		for k, v := range read.Values {
			if _, already := live[k]; !already {
				live[k] = v
				gained = true
			}
		}
		if !gained {
			// Every value this pass could name was already known; another
			// pass would ask the identical question and get the identical
			// answer.
			break
		}

		opts.LiveManagedResults = live
		nextAnalysis := dataread.AnalyzeProviderConfigs(ctx, config, opts)
		nextResults, nextDiags := dataread.ReadProviderConfigsMemo(ctx, config, nextAnalysis, confined(nextAnalysis), memo)
		for _, d := range nextDiags {
			log.Printf("[TRACE] live: provider-configuration data reads, pass %d: %s", pass+1, d.Description().Summary)
		}
		if len(nextResults) < len(results) {
			// This pass answered fewer sources than the pass before it
			// somehow; never regress on the strength of a later attempt.
			// See [liveResolve]'s own errorCount comparison for the
			// same rule applied to its own passes.
			break
		}
		analysis, results = nextAnalysis, nextResults
	}
	return results, live, fatal
}

// providerManagedReadFailures turns every FAILED omission among the
// instances a provider block's own arguments demanded into an error - GitHub
// issue #1113's ruling that a read failure against a cluster that exists
// stays an error. ABSENT (the provider answered that no such object exists:
// a greenfield cluster) and every other reason are not failures here: they
// leave the reference unanswered and the provider unconfigured, which the
// caller already handles as "provider configuration not evaluable", the
// same order stock's graph configures that provider in.
func providerManagedReadFailures(unread []projection.Omission, providerDemanded map[string]bool) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics
	for _, o := range unread {
		if o.Reason != projection.ReasonFailed || !providerDemanded[o.Addr.String()] {
			continue
		}
		diags = diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			summaryProviderConfigManagedReadFailed,
			fmt.Sprintf(
				"A provider block in this configuration reads %s, which could not be read: %s "+
					"The provider that block configures is not configured from a guess, and this run does not "+
					"treat an object it could not reach as one that does not exist. Fix the read and run again.",
				o.Addr, o.Detail,
			),
		))
	}
	return diags
}

// summaryProviderConfigManagedReadFailed is [providerManagedReadFailures]'
// summary, named so a test can find it without matching prose.
const summaryProviderConfigManagedReadFailed = "Cannot read a value a provider configuration needs"

// expandFormulaParents adds every [identity.ClassParentDerived] instance's
// formula parents, transitively, to instances - the closure
// [projection.ReadInstances] needs already in hand before it runs, since it
// materializes strictly from what it is given and never looks a parent up
// itself (see its own doc comment: "only the caller knows the block's real
// expansion"). [identity.DemandedManagedReads] names only the instance a
// refused reference directly named, never the parents ITS OWN identity
// formula depends on, so without this a demanded PARENT_DERIVED instance's
// formula has nothing in [projection.ReadInstances]'s b.live to render
// against and is silently omitted - the corpus-eks-basic shape this exists
// for, aws_eks_cluster.this[0] needing random_string.suffix's own value
// read alongside it, in the same call, before its own live attributes can
// be read at all.
//
// Parents are looked up in resolutions - already fully resolved, no I/O -
// so this costs nothing beyond a few map reads even when every instance is
// [identity.ClassConcrete] and the loop below never executes. A visited set
// keyed by address makes this safe against a formula that names the same
// parent twice, or - should identity resolution ever admit one - a cycle;
// [projection.ReadInstances]'s own orderWork raises a proper diagnostic for
// an actual cycle in whatever this hands it.
func expandFormulaParents(resolutions *identity.Result, instances []identity.Resolution) []identity.Resolution {
	seen := make(map[string]bool, len(instances))
	out := make([]identity.Resolution, 0, len(instances))
	var add func(r identity.Resolution)
	add = func(r identity.Resolution) {
		key := r.Addr.String()
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, r)
		if !liveClassTable[r.Class].formulaParents || r.Formula == nil {
			return
		}
		for _, p := range r.Formula.Parents {
			parentRes, ok := resolutions.Get(p)
			if !ok {
				continue
			}
			add(parentRes)
		}
	}
	for _, r := range instances {
		add(r)
	}
	return out
}

// ---------------------------------------------------------------------------
// Providers
// ---------------------------------------------------------------------------

// projectionProviders implements [projection.Providers] over the ordinary
// plugin library, which is the same library the plan afterwards uses: real
// plugin executables from the providercache that "choudoufu init" populated, or
// whatever the test overrides supplied.
//
// The projection builder needs providers that are already configured, because
// it calls ImportResourceState and ReadResource on them. Configuring a
// provider means evaluating its configuration block, which this type does
// through the module's static evaluator: constants, variables, locals and
// functions all work, and anything that would need a full evaluation context
// (a reference to a resource or a data source in a provider block) fails with
// the evaluator's own diagnostic. That is the v0 line, and it is where the
// estate fixture sits: its provider block carries only literal flags, with
// region, credentials and endpoint reaching the plugin through the process
// environment, which the plugin inherits.
//
// One plugin process is started per provider configuration, on demand, and
// they are closed as soon as the projection is built. That is a second set of
// provider processes for a run that will also start the plan's own set; a
// single set would mean handing configured instances to tofu.Context, which
// has no seam for that today.
type projectionProviders struct {
	config *configs.Config
	mgr    plugins.ProviderManager

	mu    sync.Mutex
	cache map[string]providers.Interface

	// configVals holds the value each provider configuration was configured
	// with, so that discovery can ask what region a list should go to
	// without evaluating the block a second time.
	configVals map[string]cty.Value

	// providerDataResults is GitHub issue #313's provider-configuration
	// dependency-order fixpoint's own answer: the data-source values a
	// provider block's own arguments need, read by
	// [liveProviderDataReads] once resolution has settled, keyed by
	// absolute instance address exactly as [dataread.Read]'s own result is.
	// providerConfigValue consults it the same way [liveModuleEvaluator]
	// consults [dataread]'s own results for a data source's own argument.
	//
	// Nil until [liveProviderDataReads] runs (every provider
	// configuration behaves exactly as before until then), and nil is also
	// what most estates keep it at: a provider block whose arguments are
	// var/local/literal - the overwhelming common case - never has an
	// entry here to consult, so this field costs nothing when it is not
	// needed.
	providerDataResults map[string]cty.Value

	// providerManagedResults is GitHub issue #1113's half of the same
	// fixpoint: the managed instances [liveProviderDataReads] read, in
	// [projection.ReadValues]' shape, for a provider block that reads a
	// managed value itself rather than through a data source. Nil leaves
	// providerConfigValue exactly as it was.
	providerManagedResults map[string]cty.Value

	// resourceGraphMemo is the Azure sweep's one answer per subscription
	// for the current discovery run (GitHub issue #1120), opened by
	// [projectionProviders.beginResourceGraphSweep] at the top of
	// liveDiscover. Nil outside one.
	resourceGraphMemo *resourceGraphMemo

	// labelListSweepers is the label-list sweep's client
	// ([substrate.SweepLabelList], the Kubernetes cluster client) per provider
	// configuration (GitHub issue #1065; named for the capability by #1705),
	// kept past the sweep for the post-plan server-side dry run (#1081, item
	// 3), which runs after the provider plugins are closed and needs the same
	// cluster. Keyed by [providerCacheKey]; absent for a configuration no
	// client could be built from, which the sweep already warned about.
	labelListSweepers map[string]kubesweep.Sweeper

	// markerPatchers is the same client again for live-import's one-label
	// merge patch, the [substrate.WriteAPIPatch] marker write (GitHub issue
	// #1109), cached per provider configuration with the error that stood in
	// the way of building one - a migration asks once per resource instance,
	// and a cluster that cannot be reached must not be re-dialled once per
	// custom resource in the state file. See live_import_kubernetes.go.
	markerPatchers map[string]labelPatcher

	// resourceGraphClients is the Resource Graph sweep's client
	// ([substrate.SweepResourceGraph]) per azurerm or azapi provider
	// configuration, with the subscription its block names (GitHub issue
	// #1120): every pass's leg covers every block's subscription, so each
	// client is built once and kept. Keyed by [providerCacheKey]. See
	// live_plan_resourcegraph.go.
	resourceGraphClients map[string]resourceGraphClient
}

var _ projection.Providers = (*projectionProviders)(nil)

// providerCacheKey is what a configured provider instance is cached and
// looked up under: the provider, its alias, AND the module
// [providerscope.Resolve] settled on - addr.Module.String(), empty for
// root. GitHub issue #201: before it, [providerscope.Resolve] returned
// addrs.RootModule on every path, so the module dimension was redundant
// (always "") and omitting it changed nothing; now that Resolve can
// terminate at a non-root module's own local provider block (see its own
// doc comment), two AbsProviderConfig values with the same provider and
// alias but different modules are genuinely different configurations - a
// root default aws config and module.compute's own local aws block both key
// as (aws, "") without the module dimension, and the second lookup would
// silently reuse the first's already-configured instance: whichever
// resource asked first would decide the account and region for every
// resource in both modules, no diagnostic, no cache miss. Two distinct
// provider scopes cannot collide here because addrs.Module.String() is
// exactly the dotted "module.a.module.b" path [providerscope.Resolve]
// returned, unique per module node, and this key changes for root
// (addr.Module.String() == "") only in that it now carries one more
// trailing separator - every existing root-only cache entry still lands on
// a distinct key from any non-root one, never a different key from its own
// previous root-only self.
func providerCacheKey(addr addrs.AbsProviderConfig) string {
	return addr.Provider.String() + "\x00" + addr.Alias + "\x00" + addr.Module.String()
}

func newProjectionProviders(config *configs.Config, lib plugins.Library) *projectionProviders {
	return &projectionProviders{
		config:     config,
		mgr:        lib.NewProviderManager(),
		cache:      make(map[string]providers.Interface),
		configVals: make(map[string]cty.Value),
	}
}

// resourceSchemas is every managed resource type schema the providers this
// configuration requires serve, merged, for identity resolution's schema
// fallback ([identity.Context.Schemas]).
//
// It reads them from unconfigured plugins, which is the only reason it can
// run this early: GetProviderSchema needs a plugin process, not a configured
// one, and the manager memoizes the answer, so the projection's own schema
// read a few steps later is the same one rather than a second launch.
// Resolution itself stays what it has always been - no provider, no cloud,
// nothing evaluated against a running plugin - and is handed a map.
//
// Every failure here is silent, and the result may be partial or empty. That
// is the fallback's contract: absent schemas mean the hand table is all this
// run knows, which is what every run did before the fallback existed. A
// provider that will not start is reported properly a few steps later, with
// the resource it was reading named, rather than as an aside about schemas.
//
// A type name two providers both serve is dropped rather than resolved by
// order. Resolution is handed one map with no provider attached to each
// entry, so it has nothing to choose with, and a schema from the wrong
// provider would describe some other cloud's idea of the same name.
func (p *projectionProviders) resourceSchemas(ctx context.Context) map[string]providers.Schema {
	out := make(map[string]providers.Schema)
	ambiguous := make(map[string]bool)

	for _, addr := range p.config.ProviderTypes() {
		schema, diags := p.mgr.GetProviderSchema(ctx, addr)
		if diags.HasErrors() {
			log.Printf("[TRACE] live: no schemas from %s for identity resolution: %s", addr, diags.Err())
			continue
		}
		for name, resourceSchema := range schema.ResourceTypes {
			if _, seen := out[name]; seen {
				ambiguous[name] = true
				continue
			}
			out[name] = resourceSchema
		}
	}
	for name := range ambiguous {
		delete(out, name)
	}
	return out
}

// managedTypesByProvider is which managed resource types each provider this
// configuration requires actually declares, attributed to the provider that
// declares it - which is the one thing [projectionProviders.resourceSchemas]'
// merged map cannot say, since it drops the provider and drops a name two
// providers both serve.
//
// It feeds [dataread.LiveProviders]' third half. That boundary asks "does
// this estate manage live objects through this provider", answers it from
// the configuration's own managed resource blocks, and resolves each block to
// a provider through [configs.Module.ProviderForLocalConfig] - which returns
// whatever source address a `required_providers` entry bound the local name
// to, checking nothing. Without this map, a configuration could bind the
// local name "aws" to hashicorp/external, declare an aws_ resource under it,
// and vote the local-execution provider into the set on the strength of a
// type it does not serve.
//
// It costs nothing beyond what resourceSchemas already spent: the same
// GetProviderSchema calls, memoized by the provider manager.
//
// A provider whose schema will not load is ABSENT from the result rather than
// present and empty, and [dataread.LiveProviders] reads that as "no evidence
// either way" and skips the cross-check for it. Empty would read as "declares
// nothing", which would silently un-live every provider whose plugin failed
// to start and turn a plugin problem into a wall of data-read refusals.
func (p *projectionProviders) managedTypesByProvider(ctx context.Context) map[addrs.Provider]map[string]bool {
	out := make(map[addrs.Provider]map[string]bool)
	for _, addr := range p.config.ProviderTypes() {
		schema, diags := p.mgr.GetProviderSchema(ctx, addr)
		if diags.HasErrors() {
			log.Printf("[TRACE] live: no schemas from %s for the data-read provider boundary: %s", addr, diags.Err())
			continue
		}
		types := make(map[string]bool, len(schema.ResourceTypes))
		for name := range schema.ResourceTypes {
			types[name] = true
		}
		out[addr] = types
	}
	return out
}

// region is the region a list call for one provider configuration should go
// to: whatever the provider block sets, or the region the environment
// supplies, which is how the estate fixture configures itself. An empty
// answer leaves the list configuration's region unset, and the provider's
// own resolution stands.
func (p *projectionProviders) region(addr addrs.AbsProviderConfig) string {
	p.mu.Lock()
	val, ok := p.configVals[providerCacheKey(addr)]
	p.mu.Unlock()

	// ContainsMarked, not IsMarked, and before anything reads inside the
	// value: the mark lands on the ATTRIBUTE rather than on the object the
	// provider block decodes to, and AsString below panics rather than errors
	// on a marked receiver.
	//
	// The value cached here comes from StaticEvaluator.DecodeBlock over the
	// provider block (see providerConfigValue), and DecodeBlock has no guard
	// refusing a sensitive value the way DecodeExpression does - so
	// `provider "aws" { region = var.region }` for a `sensitive = true`
	// region arrives marked, and this used to panic the whole command. The
	// RPC leg of the same value is already safe: internal/plugins/provider.go
	// unmarks before ConfigureProvider. This is the non-RPC leg of the same
	// defect, and it sits in the one tree internal/live/marksafe does not
	// scan.
	//
	// Refused rather than unmarked, unlike the seams that put a value to a
	// provider: this answer becomes an operator-facing hint string, and a
	// secret does not belong in one. Falling through to the environment is
	// what an unset region already does.
	if ok && val != cty.NilVal && !val.ContainsMarked() && !val.IsNull() && val.Type().IsObjectType() && val.Type().HasAttribute("region") {
		region := val.GetAttr("region")
		if !region.IsNull() && region.IsKnown() && region.Type() == cty.String && region.AsString() != "" {
			return region.AsString()
		}
	}
	for _, name := range []string{"AWS_REGION", "AWS_DEFAULT_REGION"} {
		if v := os.Getenv(name); v != "" {
			return v
		}
	}
	return ""
}

// endpointURL is the custom endpoint one provider configuration reaches EC2
// through, for the adoption hint's --endpoint-url flag: whatever the provider
// block's endpoints block sets for ec2, or the endpoint the environment
// supplies, which is how the estate fixture reaches its emulator. An empty
// answer means no custom endpoint is in play and the flag is left off.
func (p *projectionProviders) endpointURL(addr addrs.AbsProviderConfig) string {
	p.mu.Lock()
	val, ok := p.configVals[addr.String()]
	p.mu.Unlock()

	// ContainsMarked for the reason [projectionProviders.region] states above,
	// and for one more: IsWhollyKnown and ElementIterator just below both
	// iterate, and both panic on a marked receiver. Unreachable today only
	// because this lookup misses the cache - it reads addr.String() while
	// ConfiguredProvider writes providerCacheKey(addr), so the endpoint hint
	// always falls through to the environment. That key mismatch is a real
	// defect and is deliberately NOT fixed here, because fixing it is what
	// would make this branch live; the guard goes in first so that whoever
	// fixes the key does not inherit a panic with it.
	if ok && val != cty.NilVal && !val.ContainsMarked() && !val.IsNull() && val.Type().IsObjectType() && val.Type().HasAttribute("endpoints") {
		endpoints := val.GetAttr("endpoints")
		if !endpoints.IsNull() && endpoints.IsWhollyKnown() && endpoints.CanIterateElements() {
			for it := endpoints.ElementIterator(); it.Next(); {
				_, ep := it.Element()
				if ep.IsNull() || !ep.Type().IsObjectType() || !ep.Type().HasAttribute("ec2") {
					continue
				}
				ec2 := ep.GetAttr("ec2")
				if !ec2.IsNull() && ec2.Type() == cty.String && ec2.AsString() != "" {
					return ec2.AsString()
				}
			}
		}
	}
	// The AWS CLI resolves the service-specific variable ahead of the
	// general one, so the hint is read from them in the same order.
	for _, name := range []string{"AWS_ENDPOINT_URL_EC2", "AWS_ENDPOINT_URL"} {
		if v := os.Getenv(name); v != "" {
			return v
		}
	}
	return ""
}

// ConfiguredProvider implements [projection.Providers].
func (p *projectionProviders) ConfiguredProvider(ctx context.Context, addr addrs.AbsProviderConfig) (providers.Interface, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	// The cache and every lookup below key on addr.Module too, not just the
	// provider and its alias (see [providerCacheKey]'s own comment for why:
	// GitHub issue #201). The overwhelmingly common case is still one
	// configured instance per provider+alias regardless of which module a
	// resource sits in: a static module call with no provider block of its
	// own inherits the root's default (unaliased) configuration for its
	// implied provider, and [providerscope.Resolve] returns
	// addrs.RootModule for every one of those, so they all still land on
	// the same key. The exception is a module that declares its own
	// content-bearing provider block, admitted now that
	// [internal/live/lint.checkModuleProviderBlocks] refuses it only when
	// the call chain reaching it uses count, for_each, enabled or
	// depends_on: Resolve returns that module's own path for those, and
	// [projectionProviders.providerConfigValue] below reads addr.Module's
	// own provider block rather than the root's unconditionally.
	key := providerCacheKey(addr)
	if provider, ok := p.cache[key]; ok {
		return provider, nil
	}

	schema, schemaDiags := p.mgr.GetProviderSchema(ctx, addr.Provider)
	if schemaDiags.HasErrors() {
		return nil, fmt.Errorf("cannot read the schema of provider %s: %w", addr.Provider, schemaDiags.Err())
	}
	// A nil Provider.Block means the provider declares no provider-level
	// configuration schema at all - the builtin "terraform" provider
	// (terraform_data's provider, admitted by GitHub issue #73's
	// record-backed types) is the one this fork has ever needed to
	// configure that shape, since every other provider a live estate has
	// used until now was AWS. An empty block is the correct
	// nothing-to-configure substitute: decoding an empty provider body
	// against it produces the same all-null/empty value an ordinary
	// provider with zero configuration arguments would get from
	// providerConfigValue below, rather than treating "nothing to
	// configure" as a fatal error.
	block := schema.Provider.Block
	if block == nil {
		block = &configschema.Block{}
	}

	configVal, cfgDiags := p.providerConfigValue(ctx, addr, block.DecoderSpec())
	if cfgDiags.HasErrors() {
		// A typed error, not just a wrapped one: [projection.
		// ProviderConfigNotEvaluable]'s own doc comment is the caller-side
		// half of this - it is what lets liveDiscoverProviderUnavailable
		// and internal/live/projection's materialize family tell "this
		// provider's own block depends on a value nothing has yet" apart
		// from a genuinely broken plugin or missing credentials (the two
		// error paths below, both left as plain errors on purpose).
		return nil, &projection.ProviderConfigNotEvaluable{Provider: addr, Err: cfgDiags.Err()}
	}

	provider, diags := p.mgr.NewConfiguredProvider(ctx, addr.Provider, configVal)
	if diags.HasErrors() {
		return nil, fmt.Errorf("cannot configure provider %s: %w", addr, diags.Err())
	}

	p.cache[key] = provider
	p.configVals[key] = configVal
	return provider, nil
}

// providerBlockFor is mod's own provider block for addr, or nil when mod
// declares none: the lookup [projectionProviders.providerConfigValue] runs
// before evaluating a block, and the one live-ls runs to read a root's
// region (GitHub issue #1044), so the two cannot pick different blocks for
// the same address.
//
// Each block's own local name is resolved to a provider FQN, rather than the
// FQN round-tripped through LocalNameForProvider: when required_providers
// gives one provider two local names, ProviderLocalNames holds one winner
// chosen by Go map order, and the first version of this lookup refused a
// configuration stock terraform accepts - at random, one parse in a few -
// claiming a block that exists under the other name was not declared. Keys
// are scanned in sorted order so two blocks that both resolve here pick the
// same one every run.
func providerBlockFor(mod *configs.Module, addr addrs.AbsProviderConfig) *configs.Provider {
	keys := make([]string, 0, len(mod.ProviderConfigs))
	for k := range mod.ProviderConfigs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		pc := mod.ProviderConfigs[k]
		if pc.Alias != addr.Alias {
			continue
		}
		if mod.ProviderForLocalConfig(addrs.LocalProviderConfig{LocalName: pc.Name}) != addr.Provider {
			continue
		}
		return pc
	}
	return nil
}

// providerConfigValue evaluates the provider block for the given address, or
// - for the default (unaliased) configuration only - produces the all-null
// value that an absent provider block implies, which is how a provider that
// takes everything from the environment is configured.
//
// addr.Module names which module's own provider blocks to search - almost
// always addrs.RootModule, since [providerscope.Resolve] only ever returns a
// non-root module when that module declares its own content-bearing
// provider block (GitHub issue #201; [checkModuleProviderBlocks] in
// internal/live/lint is what admits that shape, and only when no call in
// the chain reaching it uses count, for_each, enabled or depends_on). The
// evaluator used below is addr.Module's own, not the root's: a non-root
// block's expressions - simpleinfra/terraform/shared/modules/gha-iam-user's
// `provider "github" { owner = var.org }` is the corpus site that drove
// this - reference that module's own variables, which only its own
// configs.Module.StaticEvaluator has bound to the values its caller passed,
// not the root's.
//
// An ALIASED address with no matching provider block in that module is an
// error, never an empty body. GitHub issue #123: the fallback used to cover
// that miss too, so a root resource with provider = aws.nope - which stock
// OpenTofu's graph refuses outright - had its provider configured from the
// environment alone, silently, and discovery read the live system through
// it. lint.RuleUndeclaredProviderAlias refuses the root-resource route
// before any cloud read and checkModuleProviderMapping the module-mapping
// one, so this diagnostic is the backstop for any address those rules did
// not see, not a message a user is expected to reach.
func (p *projectionProviders) providerConfigValue(ctx context.Context, addr addrs.AbsProviderConfig, spec hcldec.Spec) (cty.Value, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics

	cfg := p.config
	moduleText := "the root module"
	if !addr.Module.IsRoot() {
		moduleText = addr.Module.String()
		if cfg != nil {
			if c := cfg.Descendent(addr.Module); c != nil && c.Module != nil {
				cfg = c
			}
		}
		// A miss here means addr names a module this configuration tree
		// does not have - [providerscope.Resolve] was given a *configs.Config
		// from some other tree, or the tree changed between resolution and
		// this call. Falling back to cfg = p.config (root) rather than
		// returning early keeps the found/not-found logic below as the one
		// place that decides between a real block, the environment
		// fallback, and the "not declared" diagnostic, instead of adding a
		// second, differently-worded error path for what is already an
		// internal inconsistency the diagnostic below still reports
		// correctly (as "not declared in <module>", just checked against
		// the wrong module's blocks).
	}
	// A projectionProviders built with no configuration (a caller that only
	// sweeps, as the sweep-family tests build it) has no module and so no
	// provider block: the address takes the no-block path below, exactly as
	// a configuration that declares none, environment fallback for the
	// default configuration and the "not declared" error for an alias.
	var mod *configs.Module
	if cfg != nil {
		mod = cfg.Module
	}

	// See providerBlockFor for why the lookup resolves each block's own
	// local name rather than round-tripping the FQN.
	var found *configs.Provider
	localName := addr.Provider.Type
	if mod != nil {
		found = providerBlockFor(mod, addr)
		localName = mod.LocalNameForProvider(addr.Provider)
	}

	displayName := localName
	if addr.Alias != "" {
		displayName = displayName + "." + addr.Alias
	}

	body := hcl.EmptyBody()
	ident := configs.StaticIdentifier{
		Module:  addr.Module,
		Subject: fmt.Sprintf("provider.%s", displayName),
	}
	switch {
	case found != nil:
		body = found.Config
		ident.DeclRange = found.DeclRange
		subject := found.Name
		if found.Alias != "" {
			subject = subject + "." + found.Alias
		}
		ident.Subject = fmt.Sprintf("provider.%s", subject)
	case addr.Alias != "":
		diags = diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"Provider configuration is not declared",
			fmt.Sprintf(
				"This run needs the provider configuration %q, and %s declares no such provider block. "+
					"Configuring it from the environment instead would read and write the live system against whatever "+
					"account and region the environment names, which is not what the configuration says. Declare "+
					"provider %q with that alias, or remove the reference to it.",
				displayName, moduleText, localName,
			),
		))
		return cty.NilVal, diags
	}

	// GitHub issue #313: a data-resource reference this provider block's own
	// arguments make - `host = data.aws_eks_cluster.cluster.endpoint` - is
	// answered from [liveProviderDataReads]'s own read, exactly the
	// seam [liveModuleEvaluator] already gives a data source's own
	// arguments in internal/live/dataread. addr.Module is the block's own
	// declaring module (see this function's doc comment on which module's
	// blocks apply), matching [identity.DataLookupFor]'s own "provider
	// blocks are almost always root, and #201 already restricts a non-root
	// one to a shape with no repeated call chain" assumption. Nil
	// providerDataResults - every estate before this fixpoint existed, and
	// every provider block whose arguments name no data source - leaves
	// this evaluator byte-identical to the bare one.
	if mod == nil {
		// No module, so no evaluator and nothing to evaluate: the empty body
		// decodes to the all-null value an absent block implies.
		val, hclDiags := hcldec.Decode(body, spec, nil)
		diags = diags.Append(hclDiags)
		return val, diags
	}
	eval := mod.StaticEvaluator
	if lookup, _ := identity.DataLookupFor(p.providerDataResults, addr.Module); lookup != nil {
		eval = eval.WithDataResults(lookup)
	}
	// GitHub issue #1113: a block that reads a managed value - `host =
	// aws_eks_cluster.this.endpoint`, `host = module.eks.cluster_endpoint` -
	// is decoded through the live evaluator instead, which answers the
	// managed reference from the instance the fixpoint read and the module
	// output from the child module's own expression. A block that reaches
	// neither gets nil here and keeps the evaluator above. A cluster that
	// does not exist yet was not read, so the reference still refuses and
	// the provider is "not evaluable" exactly as before: stock's graph
	// configures that provider only after the cluster is created, and so
	// does this one's.
	if found != nil {
		if live := dataread.ProviderConfigEvaluator(ctx, p.config, addr.Module, found, p.providerDataResults, p.providerManagedResults); live != nil {
			eval = live
		}
	}

	val, hclDiags := eval.DecodeBlock(ctx, body, spec, ident)
	diags = diags.Append(hclDiags)
	return val, diags
}

// close shuts down every plugin process this type started.
func (p *projectionProviders) close(ctx context.Context) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics
	if err := p.mgr.Shutdown(ctx); err != nil {
		diags = diags.Append(tfdiags.Sourceless(
			tfdiags.Warning,
			"Failed to shut down a provider plugin",
			fmt.Sprintf("The providers used to read the live system could not all be shut down cleanly: %s.", err),
		))
	}
	return diags
}

func (c *LivePlanCommand) Help() string {
	helpText := `
Usage: choudoufu [global options] live-plan [options]

  Plans against the live system rather than a stored record.
  Prior state is a projection, built by reading the live system at the start
  of the run and discarded at the end.

  A terraform.tfstate in the working directory is never read and never
  written. The working directory does still need "choudoufu init" to have
  installed the providers.

  Above the plan, this command prints the resource instances it could not
  read from the live system, with a reason for each. Those instances are
  missing from the prior state, which is why the plan proposes to create
  them.

  A live resource found at an identity this configuration declares, carrying
  no ownership marker for this estate, gets its own Unowned section as well
  as its [UNOWNED] omission: each entry says whether a deliberate tag write
  adopts it, with the exact tofu-estate and tofu-address values to write, or
  whether it belongs elsewhere and is simply in the way of the create the
  plan proposes.

  Every taggable resource that does not already declare the ownership markers
  from live/MARKERS.md gets them injected into its planned tags, so the
  plan shows them being added rather than a later run finding the resource
  unowned. A marker already there and naming another estate or another address
  is an error: renaming is "choudoufu live-mv", not a side effect of planning.

  Below that it prints the live resources this estate does not own: resources
  carrying no ownership marker, the ones that exactly match a resource this
  configuration declares and could be adopted, and which resource types were
  swept at all. Nothing unowned is ever part of the plan, and no plan this
  command produces can destroy any of it. The types a provider version simply
  cannot list or tag are a standing fact rather than run-specific news, so
  "Not swept for removal" names only the count by default; pass -verbose for
  every type by name.

  The same section pairs a changed for_each key with the live resource still
  marked with the old one: the plan proposes creating the new key either way,
  and beside it you get the "choudoufu live-mv" command that rewrites the
  marker instead. Nothing is renamed for you - a pairing this run cannot make
  one-to-one is reported as ambiguous, with no command.

  During a migration the only question is which live resources this estate
  can claim, and the sections above answer it in pieces inside a report that
  is mostly about other things. Pass -adoption-only for that question alone:
  one ledger splitting every declared instance into the half whose identity
  comes from an ownership marker and the half whose identity comes from its
  own declaration, then a section per thing you can act on. On a real estate
  the declaration half is usually the larger of the two, and it needs nothing
  done to it.

Options:

  -adoption-only          Print only the adoption ledger: what can be
                          adopted, what cannot, and why. The resource diff
                          and the sections above are suppressed, and each
                          warning is compacted to one line naming it, with a
                          pointer to this same command without the flag.
                          Errors are never touched. The plan itself is
                          unchanged and every verdict in it is the one an
                          ordinary run would have printed. What does change
                          is what the run goes and looks at: this asks the
                          estate-wide sweep which live resources carry no
                          ownership marker at all, a question bounded by the
                          account rather than by the estate, so it costs more
                          than an ordinary plan rather than less. Set
                          TOFU_LIVE_COLLECT_UNCLAIMED=1 to ask it on an
                          ordinary plan, or 0 to skip it here.

  -filter=category        Print only the named report sections: unowned,
                          adoptable or foreign, the same words as the -json
                          document's keys. Repeat the flag to show several;
                          the categories union. Read-only: the plan, the
                          resource diff and the exit code are the same with
                          or without it, and the omissions, removals and
                          other sections still print. A category that
                          matches nothing says so ("No unowned resources.")
                          rather than printing nothing. Under -json the
                          document gains a "filter" key naming the kept
                          categories, and each one left out is null. Any
                          other word is a usage error. Cannot be combined
                          with -adoption-only.

  -estate=name            The estate whose ownership markers this run looks
                          for, matching the tofu-estate tag grammar in
                          live/MARKERS.md. Defaults to the value the
                          configuration itself stamps in its tofu-estate
                          tags, when every resource that stamps one agrees.
                          Without either, resources whose identity is
                          assigned by the provider are not looked for, the
                          plan proposes creating them, and no markers are
                          stamped.

                          Under a live block or estate.chdf.hcl that
                          declares no estate, -estate names the estate for
                          this run, as it does on "choudoufu plan" and
                          "choudoufu apply". A configuration that declares
                          an estate keeps it: the same name is accepted and
                          another is an error.

  -resource=address       Plan one managed resource or resource instance
                          and what it reads, with no estate-wide marker
                          sweep and no record-store listing, and print one
                          drift record per instance as NDJSON instead of a
                          plan. The last line counts what the run read.
                          See live/PLAN-RESOURCE.md.

  -target=resource        Limit the planning operation to only the given
                          module, resource, or resource instance and all of
                          its dependencies. You can use this option multiple
                          times to include more than one object.

  -target-file=filename   Similar to -target, but specifies zero or more
                          resource addresses from a file.

  -exclude=resource       Limit the planning operation to not operate on the
                          given module, resource, or resource instance and all
                          of the resources and modules that depend on it.

  -exclude-file=filename  Similar to -exclude, but specifies zero or more
                          resource addresses from a file.

  -replace=resource       Force replacement of a particular resource instance
                          using its resource address.

  -var 'foo=bar'          Set a value for one of the input variables in the
                          root module of the configuration. Use this option
                          more than once to set more than one variable.

  -var-file=filename      Load variable values from the given file, in
                          addition to the default files terraform.tfvars and
                          *.auto.tfvars.

  -detailed-exitcode      Return detailed exit codes when the command exits.
                          This will change the meaning of exit codes to:
                          0 - Succeeded, diff is empty (no changes)
                          1 - Errored
                          2 - Succeeded, there is a diff

  -compact-warnings       Show warnings in a more compact form.

  -input=true             Ask for input for variables if not directly set.

  -no-color               If specified, output won't contain any color.

  -verbose                Print every type the removal sweep could not cover
                          by name, rather than the default one-line count.
                          See "Not swept for removal" above the plan.

  -parallelism=n          Limit the number of concurrent operations as the
                          plan graph is walked, exactly as it does for a
                          stock plan. Defaults to 10. It does not bound the
                          marker sweep, which runs before there is a graph;
                          that is TOFU_LIVE_SWEEP_PARALLELISM below. Nor does
                          it bound the read pass that builds prior state,
                          which also runs before there is a graph; that is
                          TOFU_LIVE_READ_PARALLELISM below.

  -json                   Print bound, omissions and unowned as one JSON
                          document instead of the plan above (GitHub issue
                          #788): which declared instances bound to a live
                          resource and how (marker, record, derived or
                          cache), which could not be read and why, and which
                          live resources sit at a declared identity carrying
                          another estate's marker or none, with the tag
                          write that would adopt each one. This is NOT the
                          stock plan-representation JSON format ("choudoufu
                          show -json" of a saved plan) - this command has no
                          saved plan to show, by design (-out is rejected
                          below) - it is this fork's own live sections, the
                          ones a stock plan has no notion of at all. Cannot
                          be combined with -adoption-only, -out or -destroy.

                          The estate can come from -estate or from the
                          configuration's own live block or estate.chdf.hcl
                          sidecar; the document is the same either way, and
                          "choudoufu plan -json" prints it too on a
                          configuration that declares its estate (GitHub
                          issue #894). Stdout carries the document and
                          nothing else - progress and diagnostics go to
                          stderr - so it can be piped straight into a
                          parser.

  The following stock plan options are rejected rather than ignored, because
  live resource markers remove what they operate on or have not built them
  yet: -out, -state, -state-out, -backup, -refresh-only,
  -generate-config-out and -json-into. That list is the same one plain
  "choudoufu plan" and "choudoufu apply" use under a live block; there is
  one list, not one per command. -refresh is accepted and has no effect: the
  projection is already fresh, so the plan never refreshes.

  -json is this command's own "-estate" form's one exception to that shared
  list (see -json above): under a live block, plain "choudoufu plan -json"
  and "choudoufu apply -json" still refuse it, because #788's document is
  this command's own report and the shared list is what keeps every other
  option answered identically on both entry points.

  -destroy is the single option the two entry points answer differently, and
  only this command's -estate form refuses it. Under a live block, "choudoufu
  plan -destroy" and "choudoufu destroy" run this same pipeline in destroy
  mode. The -estate form builds its plan by calling the planner directly in
  the normal planning mode, so accepting -destroy here would hand you a normal
  plan labelled as a destroy.

Environment variables:

  TOFU_LIVE_SWEEP_PARALLELISM=n
                          How many of the estate-wide marker sweep's list
                          calls run at once. Defaults to 10. Turn it down if
                          a real account throttles the sweep: 1 makes it
                          sequential, one list call at a time. A value below
                          1 is refused rather than read as "no limit". It is
                          a variable rather than a flag because the same
                          pipeline runs under plain "choudoufu plan" and
                          "choudoufu apply" whenever the configuration has a
                          live block, and one name has to reach all three.

                          It bounds the calls in flight, not the listings
                          waiting to be used. Those are bounded too - ten per
                          slot, so a hundred at the default - because the
                          sweep lists ahead of the loop that consumes the
                          answers in universe order. Before GitHub issue #839
                          one number did both jobs, and a single list call in
                          a provider backoff stopped the sweep from starting
                          anything at all until it answered.

  TOFU_LIVE_READ_PARALLELISM=n
                          How many of the read pass's per-instance provider
                          round trips run at once. Defaults to 10. This is
                          the phase between the sweep and the graph: one
                          import and one read per managed instance, which are
                          the same calls a stock refresh of this estate would
                          make, at the same 10. Turn it down if a real
                          account throttles those reads: 1 makes the pass
                          sequential, one instance at a time in loop order. A
                          value below 1 is refused rather than read as "no
                          limit". A variable rather than a flag for the same
                          reason as the sweep's.

                          It bounds the calls in flight, not the answers
                          waiting to be used. Those are bounded too - a
                          hundred per slot, so a thousand at the default -
                          because the pass reads ahead of the loop that
                          consumes them in instance order. Before GitHub
                          issue #683 one number did both jobs, and a single
                          read in a provider backoff stopped the pass from
                          starting anything at all until it answered.

  The three bounds are separate on purpose: -parallelism is the graph walk,
  TOFU_LIVE_SWEEP_PARALLELISM is the marker sweep, TOFU_LIVE_READ_PARALLELISM
  is the read pass that builds prior state. Setting one does not move the
  others.
`
	return strings.TrimSpace(helpText)
}

func (c *LivePlanCommand) Synopsis() string {
	return "Show changes required by the configuration, read from the live system"
}

// sweepLegBuilder builds the leg one [substrate.Sweep] is served by, for
// one provider configuration of a family that asks for it, and says
// whether the pass also runs [discovery.Request.Sweep]'s admission-table
// loops and removal legs.
type sweepLegBuilder func(ctx context.Context, p *projectionProviders, sub substrate.Substrate, addr addrs.AbsProviderConfig) (leg discovery.Sweeper, sweep bool, diags tfdiags.Diagnostics)

// sweepLegBuilders is every sweep a leg serves (GitHub issue #1580). A
// family whose [substrate.Sweep] has no entry here gets
// [discovery.NoSweepLeg], a named gap in the plan's sweep coverage, so
// a third family written before its leg is visible rather than silently
// unswept. TestEverySubstrateSweepHasALeg holds this table to
// [substrate.All].
var sweepLegBuilders = map[substrate.Sweep]sweepLegBuilder{
	// The AWS legs run through the configured provider itself, so
	// nothing is built from the block, and they are the ones Request.Sweep
	// switches on.
	substrate.SweepTaggingIndex: func(context.Context, *projectionProviders, substrate.Substrate, addrs.AbsProviderConfig) (discovery.Sweeper, bool, tfdiags.Diagnostics) {
		return discovery.TaggingIndexSweep{}, true, nil
	},
	// The Kubernetes leg (GitHub issue #1065): a cluster client built from
	// the same arguments the provider itself connects with, and the
	// object-metadata types as its universe. The AWS sweep loops draw
	// their universe from the admission table, which a kubernetes
	// provider handle cannot list, so this leg is the pass's whole sweep.
	substrate.SweepLabelList: func(ctx context.Context, p *projectionProviders, sub substrate.Substrate, addr addrs.AbsProviderConfig) (discovery.Sweeper, bool, tfdiags.Diagnostics) {
		leg, diags := p.labelListLeg(ctx, sub, addr)
		return leg, false, diags
	},
	// The Azure leg (GitHub issue #1120): one Resource Graph query per
	// subscription the estate's resources resolve to, through clients built
	// from the azurerm and azapi provider blocks' own connection arguments
	// (live_plan_resourcegraph.go). Like the Kubernetes leg it is the pass's
	// whole sweep: the AWS loops' admission-table universe is nothing an
	// azurerm provider handle can list.
	substrate.SweepResourceGraph: func(ctx context.Context, p *projectionProviders, sub substrate.Substrate, addr addrs.AbsProviderConfig) (discovery.Sweeper, bool, tfdiags.Diagnostics) {
		leg, diags := p.resourceGraphLeg(ctx, sub, addr)
		return leg, false, diags
	},
	// The GCP leg (GitHub issue #1119): a Cloud Asset Inventory client
	// built from the provider block's own credential arguments, searching
	// each project the estate's google resources resolve to. The Asset
	// search only reports what it finds and plans no removal, so the
	// record leg destroys a deleted google block: through
	// [recordRemovalLegs], not Request.Sweep (GitHub issue #2139).
	substrate.SweepAssetSearch: func(ctx context.Context, p *projectionProviders, sub substrate.Substrate, addr addrs.AbsProviderConfig) (discovery.Sweeper, bool, tfdiags.Diagnostics) {
		leg, diags := p.assetSearchLeg(ctx, sub, addr)
		return leg, false, diags
	},
	// A record-only family (Cloudflare): its objects carry no marker, so
	// there is nothing to list them by, and its pass lists nothing. Every
	// one of its types is untaggable, so a deleted block is found by its
	// record, through [recordRemovalLegs], as an untaggable AWS type's is.
	// No NO_SWEEP_LEG gap is filed: that gap says a deleted block is not
	// proposed for removal, and here the record leg proposes it.
	substrate.SweepRecordOnly: func(context.Context, *projectionProviders, substrate.Substrate, addrs.AbsProviderConfig) (discovery.Sweeper, bool, tfdiags.Diagnostics) {
		return nil, false, nil
	},
}

// assetSearchLeg builds the GCP leg through the family's own
// [substrate.Substrate.NewSweeper]. A client that cannot be built is the
// leg's named warning and a leg with no searcher, which searches nothing
// and still files the unlabelled types' gaps.
func (p *projectionProviders) assetSearchLeg(ctx context.Context, sub substrate.Substrate, addr addrs.AbsProviderConfig) (discovery.Sweeper, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	p.mu.Lock()
	val, ok := p.configVals[providerCacheKey(addr)]
	p.mu.Unlock()
	built, err := sub.NewSweeper(val, ok)
	if err == nil && built == nil {
		err = fmt.Errorf("provider family %s built no client", sub.Name())
	}
	var client substrate.AssetSearchSweeper
	if err == nil {
		var isAsset bool
		if client, isAsset = built.(substrate.AssetSearchSweeper); !isAsset || client.Client == nil {
			err = fmt.Errorf("provider family %s built a %s client that cannot search Cloud Asset Inventory", sub.Name(), built.SweepKind())
		}
	}
	leg := discovery.GCPAssetSweep{Searcher: client.Client, Project: client.Project}
	// INTENTIUS/choudoufu#2264: the same credential lists the covered
	// server-assigned types through their own services.
	if lister, ok := client.Client.(gcpsweep.TypeLister); ok && err == nil {
		leg.Lister = lister
		if r, hasRegion := client.Client.(interface{ Region() string }); hasRegion {
			leg.Region = r.Region()
		}
		if z, hasZone := client.Client.(interface{ Zone() string }); hasZone {
			leg.Zone = z.Zone()
		}
	}
	if err != nil {
		// GitHub issue #2134, item 2: no client is a named warning and a leg
		// that searches nothing, never no leg at all, so the unlabelled
		// types the configuration declares are still filed as
		// TYPE_NOT_TAGGABLE gaps below.
		leg.Searcher = nil
		leg.Lister = nil
		diags = diags.Append(tfdiags.Sourceless(tfdiags.Warning, discovery.SummaryGCPSweepIncomplete,
			fmt.Sprintf("No Cloud Asset Inventory client could be built from provider configuration %s, so no labelled GCP resource owned by this estate is searched this run; a deleted block is still removed from its record: %s.", addr, err)))
	}
	if p.mgr != nil {
		if schema, schemaDiags := p.mgr.GetProviderSchema(ctx, addr.Provider); !schemaDiags.HasErrors() {
			leg.Labelled, leg.Unlabelled = googleLabelSplit(schema)
		}
	}
	return leg, diags
}

// googleLabelSplit sorts every resource type of a hashicorp/google schema
// by whether it carries the google-labels surface: the labelled types the
// GCP leg finds by label, and the unlabelled ones it files as
// TYPE_NOT_TAGGABLE when the configuration declares them (GitHub issue
// #2119, D3; #2139, item 8).
func googleLabelSplit(schema providers.ProviderSchema) (labelled, unlabelled map[string]bool) {
	labelled, unlabelled = map[string]bool{}, map[string]bool{}
	for name, rs := range schema.ResourceTypes {
		if _, ok := markers.GoogleLabelSurface(rs.Block); ok {
			labelled[name] = true
		} else {
			unlabelled[name] = true
		}
	}
	return labelled, unlabelled
}

// recordRemovalLegs are the sweeps whose pass runs the record-store
// removal leg without [discovery.Request.Sweep] (GitHub issue #2119). The
// tagging-index sweep needs no entry: its builder turns Sweep on, which
// runs every removal leg. The Resource Graph sweep lists only tagged
// objects, so an untaggable azurerm object whose block was removed is
// found by its record or not at all, as an untaggable AWS one is; the
// leg is AWS's, run alone. The Asset Inventory sweep is GCP's equivalent:
// it plans no removal of its own, so every deleted google block, labelled
// or not, is destroyed from its record (GitHub issue #2139), a labelled
// one only once this run's search saw its live labels. The label-list
// sweep has no entry: every admitted Kubernetes kind carries the label
// (live/readiness.json counts no untaggable one), so the label sweep
// finds a removed block's object itself. The record-only sweep has no
// leg of its own, and every type it covers is untaggable, so the record leg
// is its whole removal pass.
var recordRemovalLegs = map[substrate.Sweep]bool{
	substrate.SweepAssetSearch:   true,
	substrate.SweepResourceGraph: true,
	// A record-only family's objects carry no marker, so its record is the
	// only way a removed block's object is ever found.
	substrate.SweepRecordOnly: true,
}

// liveSweepLegs is one provider configuration's sweep legs and its
// [discovery.Request.Sweep]: the leg its family's sweep is served by, or
// [discovery.NoSweepLeg] when none is. A provider no family claims (known
// false) is [projectionProviders.unclaimedSweepLegs]'s.
func (p *projectionProviders) liveSweepLegs(ctx context.Context, sub substrate.Substrate, known bool, addr addrs.AbsProviderConfig) ([]discovery.Sweeper, bool, tfdiags.Diagnostics) {
	if !known {
		return p.unclaimedSweepLegs(ctx, addr)
	}
	build, ok := sweepLegBuilders[sub.Sweep()]
	if !ok {
		return []discovery.Sweeper{discovery.NoSweepLeg{Family: sub.Name(), Kind: sub.Sweep()}}, false, nil
	}
	leg, sweep, diags := build(ctx, p, sub, addr)
	if sub.Sweep() == substrate.SweepResourceGraph {
		// The Key Vault data-plane leg runs beside the Resource Graph leg,
		// never instead of it (GitHub issue #2205).
		dp, dpDiags := p.dataPlaneLeg(ctx, addr)
		diags = diags.Append(dpDiags)
		if dp != nil {
			legs := []discovery.Sweeper{}
			if leg != nil {
				legs = append(legs, leg)
			}
			return append(legs, dp), sweep, diags
		}
	}
	if leg == nil {
		// No leg could be built (the Kubernetes leg's cluster client, say),
		// or the family has nothing to list (a record-only one): the
		// builder's warning, if any, already says so, and the pass lists
		// nothing through this family, exactly as a nil client always meant. The
		// list is empty rather than nil, which discovery would read as
		// "the AWS legs" (GitHub issue #1707).
		return []discovery.Sweeper{}, sweep, diags
	}
	return []discovery.Sweeper{leg}, sweep, diags
}

// unclaimedSweepLegs is the sweep for a provider configuration no family
// claims (GitHub issue #1707): azurerm, google, helm, or the provider
// blocks a record-only root falls back to. It used to get the AWS
// tagging-index legs, which list the admission table's types through a
// provider that serves none of them and file one TYPE_NOT_LISTABLE gap
// per AWS type (1009 on the discovery fixture), all of them false.
//
// No leg lists such a provider's objects, so the answer is what its
// schema says could need listing. The node stamp writes a marker onto any
// type [substrate.SurfaceOf] answers for, whichever provider serves it,
// so a schema with one such type gets [discovery.NoSweepLeg] naming the
// provider: a deleted block of that type is a named gap, not an estate
// with nothing to remove. A schema with none gets no leg at all, since
// nothing it holds carries a marker to be found by. A schema that cannot
// be read is treated as one that might, and gets the gap.
//
// Sweep stays on in both cases. It also gates the removal legs that read
// the estate's record store and its resolved parents
// ([discovery.Request.Sweep]), which belong to no family: a google-only
// estate, or a root whose only resources are record-backed and whose pass
// is its random or null provider block, finds its deleted blocks through
// them and nothing else.
func (p *projectionProviders) unclaimedSweepLegs(ctx context.Context, addr addrs.AbsProviderConfig) ([]discovery.Sweeper, bool, tfdiags.Diagnostics) {
	if !p.mayCarryMarkers(ctx, addr.Provider) {
		return []discovery.Sweeper{}, true, nil
	}
	return []discovery.Sweeper{discovery.NoSweepLeg{Family: addr.Provider.ForDisplay()}}, true, nil
}

// mayCarryMarkers reports whether provider's schema has a resource type
// [substrate.SurfaceOf] answers for, which is every type the node stamp
// writes a marker onto whatever provider serves it. A schema that cannot
// be read answers true: the question is whether something might be
// missed, and an unread schema cannot say nothing would be. It is the
// question [projectionProviders.unclaimedSweepLegs] and live-ls's
// not-listed warning both ask of a provider no family claims (GitHub
// issue #1707).
func (p *projectionProviders) mayCarryMarkers(ctx context.Context, provider addrs.Provider) bool {
	if p.mgr == nil {
		return true
	}
	schema, diags := p.mgr.GetProviderSchema(ctx, provider)
	if diags.HasErrors() {
		return true
	}
	for _, rs := range schema.ResourceTypes {
		if _, ok := substrate.SurfaceOf(provider.Type, rs.Block); ok {
			return true
		}
	}
	return false
}

// labelListLeg builds the Kubernetes estate sweep for one provider
// configuration (GitHub issue #1065): the client from the provider block's
// own connection arguments (kubesweep.Attrs mirrors hashicorp/kubernetes'
// precedence), and the universe from the provider's resource types that
// identity.ObjectMetaShape admits. A block this run cannot connect with
// yields no leg and one warning: the plan still runs, with no Kubernetes
// removals proposed, and says so.
func (p *projectionProviders) labelListLeg(ctx context.Context, sub substrate.Substrate, addr addrs.AbsProviderConfig) (discovery.Sweeper, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	client, types, manifestType, schemaDiags, err := p.labelListClient(ctx, sub, addr)
	if schemaDiags.HasErrors() {
		return nil, diags.Append(schemaDiags)
	}
	if err != nil {
		return nil, diags.Append(tfdiags.Sourceless(tfdiags.Warning, discovery.SummaryKubernetesSweepUnavailable,
			fmt.Sprintf("No cluster client could be built from provider configuration %s, so no Kubernetes object owned by this estate is listed this run and an object whose block was deleted is not proposed for removal: %s.", addr, err)))
	}
	p.rememberKubernetesSweeper(addr, client)
	leg := discovery.KubernetesSweep{Client: client, Types: types, ManifestType: manifestType}
	if schema, schemaDiags := p.mgr.GetProviderSchema(ctx, addr.Provider); !schemaDiags.HasErrors() {
		// GitHub issue #1863: the field-granular types, whose deleted
		// blocks the sweep finds by field manager rather than by label.
		leg.FieldGranular = kubernetesFieldGranularTypes(schema)
	}
	return leg, diags
}

// kubernetesFieldGranularTypes is every resource type of schema of the
// field-granular shape ([discovery.FieldGranularTypeOf]), sorted by name.
func kubernetesFieldGranularTypes(schema providers.ProviderSchema) []discovery.FieldGranularType {
	var out []discovery.FieldGranularType
	for name, rs := range schema.ResourceTypes {
		if t, ok := discovery.FieldGranularTypeOf(name, rs.Block); ok {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TypeName < out[j].TypeName })
	return out
}

// kubernetesClient is [projectionProviders.labelListLeg] before the
// warning is phrased: the type universe read off the provider's schema
// (schemaDiags carries a schema that would not load), and the client or
// the error that stood in its way, for a caller - live-ls (GitHub issue
// #1081) - whose sentence about a cluster it cannot reach is not the
// plan's. A nil client with a nil error does not happen: err is set on
// every path that returns no client.
func (p *projectionProviders) kubernetesClient(ctx context.Context, addr addrs.AbsProviderConfig) (client kubesweep.Sweeper, types []string, manifestType string, schemaDiags tfdiags.Diagnostics, err error) {
	sub, _ := substrate.ForProvider(addr.Provider.Type)
	return p.labelListClient(ctx, sub, addr)
}

// labelListClient builds the cluster client through the family's own
// [substrate.Substrate.NewSweeper] (GitHub issue #1580) and takes it
// through the [substrate.Sweeper] interface (GitHub issue #1742): the
// client must name its family's own sweep and list a cluster
// (kubesweep.Sweeper), whatever its type. sub nil, or a client failing
// either, is an error, never a nil client.
func (p *projectionProviders) labelListClient(ctx context.Context, sub substrate.Substrate, addr addrs.AbsProviderConfig) (client kubesweep.Sweeper, types []string, manifestType string, schemaDiags tfdiags.Diagnostics, err error) {
	schema, schemaDiags := p.mgr.GetProviderSchema(ctx, addr.Provider)
	if schemaDiags.HasErrors() {
		return nil, nil, "", schemaDiags, schemaDiags.Err()
	}
	types, manifestType = kubernetesTypeUniverse(schema)

	if sub == nil {
		return nil, types, manifestType, nil, fmt.Errorf("provider %s belongs to no family that builds a cluster client", addr.Provider)
	}
	// The client is built from the provider configuration the provider
	// itself was configured with, evaluated with the pre-plan data reads
	// ([liveProviderDataReads]). A caller that asks before anything has
	// configured this provider configures it here first, so the client
	// never falls back to the machine's ambient kubeconfig for a block that
	// names its own cluster. A block that cannot be evaluated gives no
	// client, with the reason the provider itself could not be configured.
	p.mu.Lock()
	val, ok := p.configVals[providerCacheKey(addr)]
	p.mu.Unlock()
	if !ok {
		if _, cfgErr := p.ConfiguredProvider(ctx, addr); cfgErr != nil {
			return nil, types, manifestType, nil, cfgErr
		}
		p.mu.Lock()
		val, ok = p.configVals[providerCacheKey(addr)]
		p.mu.Unlock()
	}
	built, err := sub.NewSweeper(val, ok)
	if err != nil {
		return nil, types, manifestType, nil, err
	}
	if built == nil {
		return nil, types, manifestType, nil, fmt.Errorf("provider family %s built no cluster client", sub.Name())
	}
	if built.SweepKind() != sub.Sweep() {
		return nil, types, manifestType, nil, fmt.Errorf("provider family %s built a client for the %s sweep, not its own %s sweep", sub.Name(), built.SweepKind(), sub.Sweep())
	}
	lister, isCluster := built.(kubesweep.Sweeper)
	if !isCluster {
		return nil, types, manifestType, nil, fmt.Errorf("provider family %s built a %s client that cannot list a cluster", sub.Name(), built.SweepKind())
	}
	return lister, types, manifestType, nil, nil
}

// kubernetesSweepAttrs is the Kubernetes substrate's reading of the
// provider block's connection arguments, which moved to
// internal/live/substrate with the sweep-client choice (GitHub issue
// #1118). It stays under this name for this package's tests of it.
func kubernetesSweepAttrs(val cty.Value, ok bool) kubesweep.Attrs {
	return substrate.KubernetesSweepAttrs(val, ok)
}

// nodeRefusedAddrs is the set of instance addresses the static evaluator
// refused and the #388 plan-node seam took over - the keys of
// [projection.NodeResolver.StaticRefusals] - as
// [discovery.Request.NodeRefused] wants them (GitHub issue #1640). Nil for
// nil.
func nodeRefusedAddrs(refusals map[string]tfdiags.Diagnostics) map[string]bool {
	if len(refusals) == 0 {
		return nil
	}
	out := make(map[string]bool, len(refusals))
	for addr := range refusals {
		out[addr] = true
	}
	return out
}
