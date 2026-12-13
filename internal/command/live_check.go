// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/check"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/lint"
	"github.com/intentius/choudoufu/internal/live/offlineplan"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tracing"
	"github.com/intentius/choudoufu/internal/tracing/traceattrs"
	"github.com/intentius/choudoufu/pkg/azsweep"
)

// LiveCheckCommand answers "will my configuration work under live resource
// markers" from a directory, with no cloud, no state, and no live block
// required in the configuration under test.
//
// It is GitHub issue #114, and it is deliberately a thin renderer over
// internal/live/check rather than an analysis of its own. That package is
// also what tools/corpus-gen runs across a corpus for #102, so the
// compatibility claim this project publishes and the verdict a user gets on
// their own repository are computed by the same code. Two implementations
// would eventually disagree, and the user's would be the one that mattered.
//
// Three things are answered, in the order someone reads them: whether it can
// move at all, what stops it, and what to do about each. The report then
// names the stages it did not check - stamping, discovery and projection all
// need a cloud - because a clean verdict that read as "this ships" while
// three stages went unexamined would be the same overstatement #101 spent a
// campaign removing.
type LiveCheckCommand struct {
	Meta
}

// LiveCheckCommander is live-check's entry in the new CLI's command tree. See
// [LiveCommanders].
func LiveCheckCommander() Command {
	cmd := Command{
		Name:  "live-check",
		Short: (&LiveCheckCommand{}).Synopsis(),
	}

	args := arguments.BindLiveCheck(&cmd.CommandLine)
	applyLegacyHelp(&cmd, (&LiveCheckCommand{}).Help())
	cmd.Run = func(meta Meta) int {
		return (&LiveCheckCommand{Meta: meta}).Execute(args)
	}
	return cmd
}

func (c *LiveCheckCommand) Run(rawArgs []string) int {
	return RunCommand(LiveCheckCommander(), c.Meta, rawArgs)
}

func (c *LiveCheckCommand) Execute(args *arguments.LiveCheck) int {
	ctx := c.CommandContext()
	var diags tfdiags.Diagnostics
	dir, jsonOutput := args.Dir, args.JSON

	// Nothing here prompts: this command's audience is someone evaluating
	// the mode on a repository they may not have written, and a prompt is
	// the wrong thing to meet them with. A required variable with no value
	// is reported in the verdict instead.
	c.Meta.input = false

	report, estateDiags := c.liveCheckAs(ctx, dir, args.Estate, args.VarFiles...)
	if estateDiags.HasErrors() {
		// -estate that the configuration cannot take is refused before any
		// report, as plan refuses it: a report under the wrong name is the
		// report a caller would file under another estate.
		diags = diags.Append(estateDiags)
		c.View.Diagnostics(diags)
		return 1
	}

	if !report.Readable() {
		// A directory that will not parse has no findings either, and
		// printing the clean verdict for it would be a lie of exactly the
		// shape this command exists to stop telling. -json gets the same
		// treatment: a document with an empty roster would read as "zero
		// instances declared" rather than "could not be read", which is a
		// worse lie than printing nothing at all.
		diags = diags.Append(report.Load.Diags)
		c.View.Diagnostics(diags)
		return 1
	}

	rep := liveCheckReport(dir, report)
	// GitHub issue #2293: the resolved estate and record store, with no
	// cloud call, for terragucci's init and chant's local-store lint.
	setup := liveSetupFor(ctx, "", report.Load.Config)
	rep.Setup = &setup
	rep.Estate = setup.Estate
	if jsonOutput {
		// GitHub issue #790: the declared roster, for a caller like behold
		// that parses no HCL of its own. See views.NewLiveCheckJSON's own
		// doc comment for why this did not exist before #790.
		views.NewLiveCheckJSON(c.View).Report(rep)
	} else {
		views.NewLiveCheck(c.View).Report(rep)
	}
	c.View.Diagnostics(diags)

	// Non-zero on "cannot move", so this can gate CI. The verdict is the
	// primary product and it has already been printed either way.
	if report.Blocked() {
		return 1
	}
	return 0
}

// parseLiveCheckArgs reads live-check's own flag set: -json (GitHub issue
// #790) and, unchanged since #114, at most one positional directory
// argument. -json is special-cased rather than folded into the "no options"
// refusal below it precedes, and every other flag still refuses exactly as
// it always has - this command's whole premise is a verdict a human or a
// machine can trust, and a silently-ignored typo'd flag would undermine
// that for either reader.
func parseLiveCheckArgs(rawArgs []string) (dir string, jsonOutput bool, diags tfdiags.Diagnostics) {
	args, diags := arguments.ParseLiveCheck(rawArgs)
	return args.Dir, args.JSON, diags
}

// liveCheck runs the shared analysis over one directory, under the estate
// its configuration resolves.
func (c *LiveCheckCommand) liveCheck(ctx context.Context, dir string) check.Report {
	report, _ := c.liveCheckAs(ctx, dir, "")
	return report
}

// liveCheckAs runs the shared analysis over one directory. estate, when not
// empty, is -estate: the name of a live root whose configuration declares
// none, with plan's rules (live_run_estate.go). It is given to the root
// module's live configuration right after the load, so the analysis, the
// resolved estate and source, and the record store's prefix all read it as
// they would read a declared name. A name the configuration cannot take
// comes back as error diagnostics and no analysis. varFiles are -var-file:
// read on top of the directory's own variables files, so a variable they set
// is not reported unset.
//
// Provider schemas are read first when they can be, from the ordinary plugin
// library "choudoufu init" populates, because the analysis is materially
// more accurate with them: a resource type absent from the generated
// admission table is admitted anyway when the provider's own identity schema
// settles it, and without schemas every such type reads as refused. That is
// the one error this instrument most has to avoid, since it would put a
// false result at the top of the ranking. A directory that was never
// initialized simply has no schemas, the run continues, and the report says
// they were absent rather than presenting the worse answer as the answer.
//
// The run is one "live-check" span with the children "live-check.load",
// "live-check.schemas" and "live-check.analyze", in that order.
func (c *LiveCheckCommand) liveCheckAs(ctx context.Context, dir, estate string, varFiles ...string) (check.Report, tfdiags.Diagnostics) {
	ctx, span := tracing.Tracer().Start(ctx, "live-check")
	defer span.End()

	loadCtx, loadSpan := tracing.Tracer().Start(ctx, "live-check.load")
	load := check.Load(loadCtx, dir, varFiles...)
	loadSpan.End()
	if load.Config == nil {
		span.SetAttributes(traceattrs.Bool("live.readable", false))
		return check.Report{Load: load}, nil
	}
	if diags := liveCheckRunEstate(ctx, load.Config, estate); diags.HasErrors() {
		return check.Report{Load: load}, diags
	}

	// Resolved against DIR rather than against the process working
	// directory - GitHub issue #973 - because the argument is the whole
	// reason this command exists in the shape it does: it is pointed at a
	// repository the caller is not standing in. See [Meta.pluginsForDir].
	lib, err := c.pluginsForDir(dir)
	if err != nil {
		// Logged, not reported. An incomplete library is the ORDINARY case
		// here: a directory that was never initialized, or one carrying a
		// lock file whose packages are not installed beside it, is what
		// this command's own help text says it is meant to be run on. The
		// run continues with whatever is installed, and the report already
		// says out loud whether provider schemas backed its rungs - the
		// "schemas" field under -json since #966, and the init paragraph in
		// the prose report before that. A diagnostic here would say the
		// same thing a second time and, under -json, would say it on
		// stdout, in front of the document a parser reads.
		log.Printf("[WARN] live-check: reading the provider cache for %s: %s", dir, err)
	}
	schemaCtx, schemaSpan := tracing.Tracer().Start(ctx, "live-check.schemas")
	provs := newProjectionProviders(load.Config, lib)
	schemas := provs.resourceSchemas(schemaCtx)
	// managedTypes is the same read, attributed per provider rather than
	// merged: it is what lets this instrument draw the data-read phase's
	// provider boundary where a real live-plan draws it. See
	// [check.Context.ProviderManagedTypes].
	managedTypes := provs.managedTypesByProvider(schemaCtx)
	cloud := identity.CloudContext{SubscriptionID: azsweep.EnvSubscriptionID(os.Getenv), Environment: azsweep.EnvEnvironment(os.Getenv)}
	// GitHub issue #2297: live-plan's second identity pass, offline, when
	// the plugins are installed. liveResolve configures each provider from
	// the configuration's own block and asks it to plan; this asks the same
	// plugins with offlineplan's configuration instead (placeholder
	// credentials, no STS or metadata call, a dead proxy for hashicorp/aws),
	// because this command makes no cloud call. The values are kept only
	// when liveResolve would keep its second pass.
	var managed map[string]cty.Value
	if len(schemas) > 0 {
		second := offlineplan.New(provs.mgr)
		var outcome offlineplan.Outcome
		managed, outcome = offlineplan.ManagedResults(schemaCtx, load.Config, identity.Context{Cloud: cloud, Schemas: schemas}, second)
		second.Close(schemaCtx)
		log.Printf("[TRACE] live-check: offline second identity pass: %s", outcome)
	}
	// A close failure is not this command's news: it read schemas and is
	// done with the plugins. A provider that would not launch already shows
	// up as absent schemas, which the report states.
	_ = provs.close(schemaCtx)
	schemaSpan.End()

	analyzeCtx, analyzeSpan := tracing.Tracer().Start(ctx, "live-check.analyze")
	report := check.Analyze(analyzeCtx, load.Config, check.Context{
		Schemas:              schemas,
		ProviderManagedTypes: managedTypes,
		// As liveResolve does, so live-check and live-plan name the same
		// azurerm and azapi resources (GitHub issue #2133, finding 4).
		Cloud:          cloud,
		ManagedResults: managed,
	})
	analyzeSpan.End()
	report.Load = load
	span.SetAttributes(
		traceattrs.Bool("live.readable", true),
		traceattrs.String("live.estate", report.Estate),
		traceattrs.Int64("live.instances", int64(report.Instances)),
		traceattrs.Int64("live.sites", int64(report.Sites())),
		// A finding is a type this configuration cannot move; refusals
		// counts them.
		traceattrs.Int64("live.refusals", int64(len(report.Findings))),
		traceattrs.Bool("live.schemas", report.Schemas),
	)
	if report.Blocked() {
		tracing.MarkRefused(span, "live-check", "configuration cannot move")
	}
	// After Analyze, not inside it: the static evaluator is lazy, so most
	// variables are first read during identity resolution and the unset set
	// is not complete until now (issue #161).
	report.AttributeUnsetVariables(load.UnsetVariables(), load.Sources())
	// GitHub issue #2448: what the configuration still asks of the hosted
	// platform. After the unset-variable pass for the same reason.
	report.Hosted = check.HostedService(dir, load, check.HostedOptions{Schemas: schemas})
	return report, nil
}

// liveCheckRunEstate names config's root estate for this run when estate is
// not empty, and says whether the configuration can take the name: the same
// checks plan makes ([liveRunEstateCheck], then the tofu-estate tags the
// configuration stamps).
func liveCheckRunEstate(ctx context.Context, config *configs.Config, estate string) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics
	if estate == "" || config == nil {
		return diags
	}
	var settings *configs.Live
	if config.Module != nil {
		settings = config.Module.Live
	}
	settings.NameEstateForRun(estate)
	diags = diags.Append(liveRunEstateCheck(settings, estate, "-estate"))
	if diags.HasErrors() {
		return diags
	}
	if liveEstateFromRun(config, estate) {
		found, foundDiags := liveEstateFromConfig(ctx, config)
		diags = diags.Append(foundDiags)
		diags = diags.Append(liveRunEstateTags(estate, found))
	}
	return diags
}

// liveCheckReport converts the analysis into what the view prints. Every
// decision here is presentational - how many positions to show, how long a
// remedy line runs. What is true was decided in internal/live/check.
func liveCheckReport(dir string, report check.Report) views.LiveCheckReport {
	out := views.LiveCheckReport{
		Dir:            dir,
		Blocked:        report.Blocked(),
		Instances:      report.Instances,
		Sites:          report.Sites(),
		Reads:          report.Reads(),
		Schemas:        report.Schemas,
		Checked:        layerNames(report.Checked),
		Partial:        partialLayerNames(report.Partial),
		Unchecked:      layerNames(report.Unchecked),
		UnsetVariables: report.Load.UnsetVariables(),
		Estate:         report.Estate,
		InstanceRoster: liveCheckInstances(report.Roster),
		References:     liveCheckReferences(report.References),
		Hosted:         liveCheckHosted(report.Hosted),
	}
	// GitHub issue #2296: the store the stamp check assumed writable.
	out.StoreAssumedWritable = report.StoreAssumedWritable
	out.RecordOnly = report.RecordOnly
	for _, finding := range report.Findings {
		if finding.UnsetVarSites > 0 {
			out.VariableDependentFindings++
			if finding.UnsetVarSites == len(finding.Sites) {
				out.FullyVariableDependent++
			}
		}
	}

	// The one-remaining-item case (#175, revised by #215 after #214 demoted
	// state-backend from a fatal finding to a warning): the state-backend
	// rule can no longer reach Findings at all, so it can no longer be what
	// blocks a configuration. What it can still do is be the ONLY warning on
	// an otherwise-clean estate, which is worth naming explicitly rather
	// than folding into an unqualified "nothing is refused". Since #2213 the
	// block stays beside a live block, and since #2293 it is where records
	// go, so the verdict says to keep it. Computed here, where the warning
	// IDs are, per this function's own rule that what is true is decided
	// below the view.
	out.OnlyBackendRemains = !report.Blocked() && len(report.Warnings) > 0
	for _, warning := range report.Warnings {
		if warning.ID != string(lint.RuleStateBackend) {
			out.OnlyBackendRemains = false
			break
		}
	}

	for _, finding := range report.Findings {
		out.Findings = append(out.Findings, liveCheckFinding(finding))
	}
	for _, warning := range report.Warnings {
		out.Warnings = append(out.Warnings, views.LiveCheckCount{
			Label: warning.Title,
			Count: len(warning.Sites),
		})
	}
	for _, mod := range report.Load.UnresolvedModules {
		out.UnresolvedModules = append(out.UnresolvedModules, views.LiveCheckModule{
			Path:   mod.Path,
			Source: mod.Source,
		})
	}
	return out
}

func liveCheckFinding(finding check.Finding) views.LiveCheckFinding {
	out := views.LiveCheckFinding{
		Rule:      finding.ID,
		Title:     finding.Title,
		Layer:     string(finding.Layer),
		SiteCount: len(finding.Sites),
		Remedy:    condense(finding.Remedy()),
		DocsRef:   finding.DocsRef,

		UnsetVarRefs:  finding.UnsetVarRefs,
		UnsetVarSites: finding.UnsetVarSites,
	}

	// A type-shaped rule is summarized by type rather than enumerated by
	// site. #114 asks for this by name, because the identity layer's
	// unadmitted-type refusal once interpolated its whole 800-plus-row admitted
	// list into a single 25KB error, and a report listing every site would
	// be that mistake with more steps.
	if types := finding.Types(); len(types) > 0 {
		for _, tc := range types {
			out.Types = append(out.Types, views.LiveCheckCount{Label: tc.Type, Count: tc.Sites})
		}
		return out
	}

	shown := finding.Sites
	if len(shown) > liveCheckMaxSites {
		shown = shown[:liveCheckMaxSites]
		out.MoreSites = len(finding.Sites) - len(shown)
	}
	for _, site := range shown {
		out.Examples = append(out.Examples, views.LiveCheckSite{
			Location: site.Location(),
			Address:  site.Address,
		})
	}
	return out
}

// liveCheckInstances converts GitHub issue #790's roster into what -json
// prints. Presentational only, the same rule liveCheckReport's own doc
// comment states for the rest of this conversion: what is true was decided
// in internal/live/check, this only reshapes it.
func liveCheckInstances(roster []check.Instance) []views.LiveCheckInstance {
	out := make([]views.LiveCheckInstance, 0, len(roster))
	for _, inst := range roster {
		out = append(out, views.LiveCheckInstance{
			Address: inst.Address,
			Type:    inst.Type,
			Rung:    string(inst.Rung),
			Refused: inst.Refused,
			Rule:    inst.Rule,
			Reason:  inst.Reason,
		})
	}
	return out
}

// liveCheckReferences converts #790's cross-estate edges the same way.
func liveCheckReferences(refs []check.Reference) []views.LiveCheckReference {
	out := make([]views.LiveCheckReference, 0, len(refs))
	for _, ref := range refs {
		out = append(out, views.LiveCheckReference{
			From:    ref.From,
			Estate:  ref.Estate,
			Address: ref.Address,
			ReadBy:  ref.ReadBy,
		})
	}
	return out
}

// liveCheckHosted converts the hosted-service section (GitHub issue #2448).
func liveCheckHosted(h *check.HostedReport) *views.LiveCheckHosted {
	if h == nil {
		return nil
	}
	out := &views.LiveCheckHosted{Host: h.Host, Findings: make([]views.LiveCheckHostedFinding, 0, len(h.Findings))}
	for _, f := range h.Findings {
		out.Findings = append(out.Findings, views.LiveCheckHostedFinding{
			Kind:        f.Kind,
			File:        f.File,
			Line:        f.Line,
			Address:     f.Address,
			Message:     f.Message,
			Replacement: f.Replacement,
		})
	}
	return out
}

// liveCheckMaxSites is how many positions are printed per refusal before the
// rest are counted. The report is a work list, not a log.
const liveCheckMaxSites = 5

// condense trims a remedy down to what answers "what do I do about this".
// The messages it draws on were written to be read as whole diagnostics and
// several run to a paragraph; the whole text is still what the ordinary
// live-plan run prints.
func condense(s string) string {
	s = strings.TrimSpace(strings.Join(strings.Fields(s), " "))
	const limit = 240
	if len(s) <= limit {
		return s
	}
	if idx := strings.LastIndex(s[:limit], ". "); idx > 0 {
		return s[:idx+1]
	}
	return strings.TrimSpace(s[:limit]) + "..."
}

// partialLayerNames renders a partially checked stage as the share it is -
// "projection (2 of 27 refusals; the rest need a cloud)" - rather than as a
// bare name. A reader who sees only the name cannot tell a stage this
// command runs two refusals of from one it runs all but two of, and the
// difference is the whole point of the third list.
func partialLayerNames(layers []check.PartialLayer) []string {
	names := make([]string, 0, len(layers))
	for _, layer := range layers {
		names = append(names, fmt.Sprintf("%s (%d of %d refusals; the rest need a cloud)",
			layer.Layer, len(layer.Refusals), layer.Total))
	}
	return names
}

func layerNames(layers []check.Layer) []string {
	names := make([]string, 0, len(layers))
	for _, layer := range layers {
		names = append(names, string(layer))
	}
	return names
}

func (c *LiveCheckCommand) Help() string {
	helpText := `
Usage: choudoufu [global options] live-check [-json] [-estate=NAME] [-var-file=FILE ...] [DIR]

  Reports whether the configuration in DIR (default ".") can move under live
  resource markers, and what stops it if it cannot.

  Makes no cloud calls, reads no state, and needs no "live" block in the
  configuration under test. It is meant to be run on a repository that has
  never used this fork.

  Three of the six live-path stages are checked: the configuration-subset
  rules, identity resolution, and the data-read phase's eligibility analysis
  (which data-source values a live-plan would read before resolution - the
  analysis only, never the read). Stamping, discovery and projection all need
  a cloud and are not checked, which the report states. A clean result is
  therefore a narrow claim, not a promise that an apply succeeds.

  Running "choudoufu init" in DIR first makes the answer more accurate,
  because provider schemas admit resource types the built-in table does not
  carry. Without them those types read as refused, and the report says so:
  the prose report ends with a paragraph naming init, and -json carries a
  top-level "schemas" field reading "provider" when the provider's own
  schemas backed the rungs below it and "builtin" when they did not. A
  "builtin" answer is the degraded one; run init and ask again.

  Exits non-zero when anything refuses the configuration, so it can gate CI.

  -json prints GitHub issue #790's declared roster instead of the prose
  above: every instance's address, type and rung, every cross-estate
  reference a data source's marker-tag filters make visible
  (live/OUTPUTS.md), and what was and was not checked - for a reader that
  parses no HCL of its own rather than for a terminal.

  When the configuration names a cloud block or a remote backend, the report
  adds a hosted-service section: the modules, remote-state reads, provider
  resources, variables and credentials that still depend on the hosted
  platform, each with file, line and what to do instead. They are warnings
  and never change the exit code. -json carries the section as
  "hosted_service": {"host", "findings": [{"kind", "file", "line",
  "address", "message", "replacement"}]}, and leaves the key out when the
  configuration has no such block.

  -estate=NAME names the estate of a live root whose live block or
  estate.chdf.hcl declares none, the way -estate does on plan and apply, so
  a directory run as several instances is checked once per instance. -json
  then carries the name in "estate" and in the record_store prefix, with
  "estate_source": "flag". A configuration that declares its estate, with
  the estate argument or a tofu-estate tag it stamps, keeps it: the same
  name is accepted and another is an error. A directory with no live block
  and no estate.chdf.hcl is refused.

  -var-file=FILE reads variable values from FILE on top of the directory's
  own terraform.tfvars and *.auto.tfvars, the way plan reads it. Repeat it
  for several files; a later file wins. A directory run as several
  instances passes each instance's own file. A variable set in a file, or
  as TF_VAR_<name> in the environment, is not reported as unset.
`
	return strings.TrimSpace(helpText)
}

func (c *LiveCheckCommand) Synopsis() string {
	return "Check whether a configuration can move under live resource markers"
}
