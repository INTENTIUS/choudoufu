// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/lint"
	"github.com/intentius/choudoufu/internal/live/mv"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/live/servicetags"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/pkg/cloudcontrol"
	"github.com/intentius/choudoufu/pkg/staterecord"
)

// LiveMvCommand renames a resource in a live-mode estate: it rewrites the
// tofu-address ownership marker on the live resource that carries the old
// address.
//
// This is the whole replacement for `moved` blocks and state surgery. There is
// no record to edit, because there is no record - a resource's address lives in
// one tag value on the resource itself, and overwriting that value is the move
// (live/MARKERS.md, "The rename rule"). Nothing about the old address
// survives the write, because a single tag value cannot hold two addresses.
//
// The order of operations is config first, marker second: rename the resource
// block, then run this. That is the ordering that never leaves a marker naming
// an address nothing declares, and it is why a destination address absent from
// configuration is refused rather than written (-allow-missing-config is the
// deliberate opt out, for the operator who wants both halves in one change).
//
// The write is a real, minimal apply through the provider, on one instance:
// the resource is materialized exactly as a projection materializes it, the
// same object is synthesized with one tag changed, and PlanResourceChange and
// ApplyResourceChange run for that instance alone. No cloud CLI, no
// provider-specific code, and no plan over the rest of the configuration.
type LiveMvCommand struct {
	Meta
}

// LiveMvCommander is live-mv's entry in the new CLI's command tree. See
// [LiveCommanders].
func LiveMvCommander() Command {
	cmd := Command{
		Name:  "live-mv",
		Short: (&LiveMvCommand{}).Synopsis(),
	}

	args := arguments.BindLiveMv(&cmd.CommandLine)
	applyLegacyHelp(&cmd, (&LiveMvCommand{}).Help())
	cmd.Run = func(meta Meta) int {
		return (&LiveMvCommand{Meta: meta}).Execute(args)
	}
	return cmd
}

func (c *LiveMvCommand) Run(rawArgs []string) int {
	return RunCommand(LiveMvCommander(), c.Meta, rawArgs)
}

func (c *LiveMvCommand) Execute(args *arguments.LiveMv) int {
	ctx := c.CommandContext()
	var diags tfdiags.Diagnostics

	oldAddr, oldDiags := addrs.ParseAbsResourceInstanceStr(args.RawOldAddr)
	diags = diags.Append(oldDiags)
	newAddr, newDiags := addrs.ParseAbsResourceInstanceStr(args.RawNewAddr)
	diags = diags.Append(newDiags)
	if diags.HasErrors() {
		c.View.Diagnostics(diags)
		return 1
	}

	var err error
	if c.pluginPath, err = c.loadPluginPath(); err != nil {
		diags = diags.Append(err)
		c.View.Diagnostics(diags)
		return 1
	}
	c.Meta.input = false
	if c.SystemCfg.E2ETestingFeaturesEnabled {
		installLiveMvInterrupt()
	}

	diags = diags.Append(c.providerDevOverrideRuntimeWarnings())
	diags = diags.Append(c.checkAWSProviderVersionSkew())

	// GitHub issue #2063: -progress-json's lines go to stderr as the write
	// lands - from inside mv.Move, through OnWritten - and, for a refusal or
	// a skip, once Move has returned without writing. Nil writes nothing.
	var progress *views.LiveWriteProgress
	var onWritten func(*mv.Result)
	if args.ProgressJSON {
		progress = views.NewLiveWriteProgress(c.View)
		onWritten = func(res *mv.Result) { liveMvProgressMoved(progress, res) }
	}

	res, moveDiags := c.liveMv(ctx, liveMvArgs{
		old:          oldAddr,
		new:          newAddr,
		estate:       args.Estate,
		fromEstate:   args.FromEstate,
		dryRun:       args.DryRun,
		allowMissing: args.AllowMissingConfig,
		onWritten:    onWritten,
	})
	diags = diags.Append(moveDiags)
	liveMvProgressUnwritten(progress, res, moveDiags, args, newAddr)

	switch {
	case args.JSON:
		// Unlike the human report below, this renders on every path past
		// this point, not only a clean success: GitHub issue #791 asks for
		// the move as one document "with and without -dry-run", and a
		// refusal is exactly the other half of what a preview or a receipt
		// reader needs to show - see views.LiveMvJSONReport's own doc
		// comment. res can be nil here (liveMv failed before mv.Move ever
		// ran - a bad estate name, a lint refusal, an identity resolution
		// that never settled), and liveMvJSONReport degrades to the two
		// addresses this run was given and whatever diags says, exactly the
		// way the case below already tolerates res == nil by skipping the
		// human report entirely.
		views.NewLiveMvJSON(c.View).Report(liveMvJSONReport(res, diags, oldAddr, newAddr, args.DryRun))
	case !diags.HasErrors() && res != nil:
		views.NewLiveMv(c.View).Report(liveMvReport(res))
	}
	if args.JSON {
		// The ordinary Diagnostics call below sends warnings to Stdout by
		// design, so that they read alongside the human report they
		// annotate - but -json's Stdout is the one document above, and a
		// warning landing there too (the "Configuration still naming the
		// old address" -allow-missing-config warning, or mover.verify's
		// "Unreadable marker after the rewrite" when a provider does not
		// serve tags back on the read) would corrupt it. See
		// [views.View.DiagnosticsToStderr]'s own doc comment; what the
		// warning would have said is not lost, only moved - Verified in the
		// document above says the same thing "Unreadable marker" would have.
		c.View.DiagnosticsToStderr(diags)
	} else {
		c.View.Diagnostics(diags)
	}
	if diags.HasErrors() {
		return 1
	}
	return 0
}

// liveMvSweepClients builds the two clients mv.Move's sweep can reach a
// marker through when a list call did not carry one, or returns nil for
// both when this run has no AWS endpoint to reach them at.
//
// They are a pair and not two independent decisions, which is the whole
// reason this is a function. The first (GitHub issue #266) is the estate's
// tag index: some list operations drop tags entirely - iam:ListRoles,
// iam:ListPolicies - so without it a needs-discovery instance of such a
// type can never be found by a sweep, however correctly it is tagged. The
// second (#1125/#1131, added here by #1274) is the service's own tag API,
// and it exists because the first one is not a fallback for every service:
// #1134 measured the Resource Groups Tagging API serving no iam:role on
// real AWS, and the pinned emulator serves no IAM at all (lex00/floci#205,
// #1152). On such a target the index answers nothing about an
// aws_iam_policy that carries this estate's marker, and before this
// live-mv had nothing left to ask - so it refused a rename live-plan, which
// has had the second leg since #1125, performed happily.
//
// Both ride [cloudControlTarget]'s gate, the same gate live-plan builds its
// own copies behind. Nil for both is the pre-#266 behavior, exactly as an
// ordinary discovery pass degrades when it has neither.
//
// The service reader is built with nil credentials, matching the Tagging
// client beside it: live-mv has never resolved the provider block's
// principal for its sweep clients the way live-plan does (#957 landed on
// the plan path only), and widening that is its own change. A nil becomes
// aws-sdk-go-v2's default chain, lazily - see [sweepServiceCredentials].
func liveMvSweepClients(region string) (*cloudcontrol.Client, servicetags.Reader) {
	ep, on := cloudControlTarget()
	if !on {
		return nil, nil
	}
	return cloudcontrol.NewTagging(cloudcontrol.Config{Endpoint: ep, Region: region}),
		newServiceTagsReader(region, ep, nil)
}

type liveMvArgs struct {
	old, new     addrs.AbsResourceInstance
	estate       string
	fromEstate   string
	dryRun       bool
	allowMissing bool

	// onWritten is [mv.Request.OnWritten]; nil without -progress-json.
	onWritten func(*mv.Result)
}

// liveMv is the pipeline: load, lint, resolve identities, establish the
// estate, start the provider, and hand the whole thing to the mv package.
//
// It is the same front half live-plan runs, for the same reason: the
// estate name and the identity map are what turn two addresses on a command
// line into one live resource, and a rename that derived them differently
// from a plan would eventually rewrite a marker a plan then disputes.
//
// Lint runs after the provider is launched, schemas in hand, exactly as
// live-plan's does: a type with no admission-table row can still pass when
// the provider's own identity schema describes it completely enough. See
// [lint.CheckWith]. Nothing between the config load and the lint check below
// reads or writes the live system: liveMvEstate only reads tag values back
// out of the configuration, contextOpts only resolves which plugin binaries
// are available, and newProjectionProviders only builds the struct - the
// first live-system call of any kind is resourceSchemas, whose answer lint
// consumes immediately.
func (c *LiveMvCommand) liveMv(ctx context.Context, args liveMvArgs) (result *mv.Result, diags tfdiags.Diagnostics) {
	// GitHub issue #640's knob, resolved here for the same reason livePlan
	// and PriorState resolve theirs at the top of their own functions: a
	// setting this run cannot honour should be refused before a provider
	// process is started or a single live call is made, and reading an
	// environment variable costs nothing. See [readParallelismSetting] for
	// the setting, the refusal and the default, and [mv.Request.
	// ReadParallelism] for why a rename honours it at all - materialize hands
	// the whole resolution list to the projection builder for a
	// parent-derived identity, which is the same estate-wide read pass a plan
	// makes.
	readPar, readParDiags := readParallelismSetting()
	diags = diags.Append(readParDiags)
	if readParDiags.HasErrors() {
		return nil, diags
	}

	config, cfgDiags := c.loadConfig(ctx, ".")
	diags = diags.Append(cfgDiags)
	if cfgDiags.HasErrors() {
		return nil, diags
	}

	estate, estateDiags := c.liveMvEstate(ctx, args.estate, config)
	diags = diags.Append(estateDiags)
	if estateDiags.HasErrors() {
		return nil, diags
	}

	// The estate's record store, opened the same way live-plan opens its
	// own (recordStoreForReads, live_plan.go) - GitHub issue #364's
	// consult point for a provider-assigned type this provider cannot
	// list: mv.Move reads it, keyed by the OLD address, before refusing
	// for lack of a marker search path. A store that will not open is not
	// this command's error to fail on: the record consult is one more way
	// to find a resource, not the only one, and a run with no live block
	// or no record_store block leaves recordStore nil, which degrades
	// live-mv to exactly its pre-existing behavior for such a type.
	// A store that REFUSED does stop it. See [openRecordStoreForMove] and
	// GitHub issues #1376 and #1448: a rename that will write also asserts
	// the store's contract here, before the write, and -dry-run does not.
	var recordStore staterecord.Store
	if config.Module != nil && config.Module.Live != nil {
		store, storeDiags := openRecordStoreForMove(ctx, projection.NewRecordStore, config.Module.Live.RecordStore, config.Module.Live.Retry, estate, args.dryRun)
		diags = diags.Append(storeDiags)
		if storeDiags.HasErrors() {
			return nil, diags
		}
		recordStore = store
		// GitHub issue #1859: the data-read phase below reads
		// terraform_estate_outputs through the same store when an identity
		// needs one (GitHub issue #1575), exactly as live-plan's does. A
		// store this command went on without refuses every such read,
		// naming why, rather than answering "needs a live block" to a
		// configuration that has one.
		unavailable := ""
		if store == nil {
			unavailable = "this live-mv could not open the record store (see the warning about it)"
		}
		c.liveEstateOutputs().open(store, config.Module.Live.RecordStore, estate, unavailable)
	}

	coreOpts, err := c.contextOpts(ctx)
	if err != nil {
		diags = diags.Append(err)
		return nil, diags
	}

	provs := newProjectionProviders(config, coreOpts.Plugins)
	// A named return, so that the shutdown warning still reaches the caller.
	defer func() { diags = diags.Append(provs.close(ctx)) }()
	// GitHub issue #2393: the SSM secrets store's warnings (an advanced-tier
	// value, a waived contract assertion), in the command's own output.
	defer func() { diags = diags.Append(projection.SSMSecretsDiagnostics(recordStore)) }()

	// Read once and handed to both the subset check and resolution below, so
	// that a type the schemas admit reads the same answer at both points. See
	// internal/command/live_plan.go, which does the same.
	resourceSchemas := provs.resourceSchemas(ctx)

	// Subset check first: a configuration outside the live-mode subset has to
	// fail with an explanation, and it has to fail before anything else is
	// read from or written to the cloud. See [lint.CheckWith].
	if issues := lint.CheckWith(ctx, config, lint.Context{Schemas: resourceSchemas}); len(issues) > 0 {
		diags = diags.Append(lint.Diagnostics(issues))
		return nil, diags
	}
	// GitHub issue #126's ruling: setting a write-only or sensitive argument
	// warns, never refuses, so it rides alongside the subset check rather
	// than gating on it. See [lint.CheckResidueAttributes].
	// No Scope: live-mv has no -target / -exclude flag, so GitHub issue
	// #1256's narrowing has nothing to narrow by here and every block is in
	// scope, exactly as it was before that field existed.
	diags = diags.Append(lint.CheckResidueAttributes(config, lint.Context{Schemas: resourceSchemas}))

	// Resolved now that lint has passed and the estate name is settled, so
	// that any verb here is already known valid for its quadrant (see
	// internal/live/lint's checkLivePolicy). Nothing downstream reads this
	// yet - GitHub issue #67's config/lint half only, see [livePolicy].
	if config.Module != nil {
		log.Printf("[TRACE] live-mv: ownership policy: %s", livePolicy(config.Module.Live, estate))
	}

	// GitHub issue #179's data-read phase, exactly as a plan runs it, and
	// for the same reason the resolution below matches a plan's: a rename
	// computed over different data values than the plan's would rewrite a
	// marker the plan then disputes.
	//
	// The nil scope is live-mv having no -target flag to honor (issue #352):
	// a rename is about the whole configuration's identity map, and scoping
	// it to a subset would rewrite a marker against a map the next full plan
	// disagrees with.
	dataResults, drDiags := liveDataReads(ctx, config, provs, resourceSchemas, nil)
	diags = diags.Append(drDiags)
	if drDiags.HasErrors() {
		return nil, diags
	}

	// The same resolution a plan runs, with the same inputs, for the reason
	// the comment above gives: a rename that derived the identity map
	// differently from a plan would rewrite a marker a plan then disputes.
	// Through the same helper a plan uses, second pass and all: see
	// [liveResolve].
	resolutions, idDiags := liveResolve(ctx, config, provs, resourceSchemas, dataResults, nil)
	diags = diags.Append(idDiags)
	if idDiags.HasErrors() {
		// Fatal for the same reason it is fatal in a plan: an identity map
		// with holes in it cannot say which live resource an address means.
		return nil, diags
	}

	// The provider-configuration reads a plan runs ([liveProviderDataReads]),
	// before the first provider is configured below: a provider block that
	// takes its cluster's address or credential from a data source - one
	// reading another estate's published outputs, or the cloud that hosts
	// the cluster - is configured from those reads rather than refused in a
	// static context. Serving, as live-import's and live-release's: the
	// rename reads and writes through that provider. Its diagnostics are
	// traced rather than raised, as live-import's are: what the reads
	// cannot supply leaves the provider as unconfigurable as it was before
	// they ran, with the diagnostic the move has always given for it.
	envelope := projection.NewRecordEnvelopeStore(recordStore, recordKeyPrefixFor(config, estate))
	var pdDiags tfdiags.Diagnostics
	provs.providerDataResults, provs.providerManagedResults, pdDiags = liveProviderDataReads(ctx, config, provs, resourceSchemas, resolutions, envelope, readPar, nil, nil, true)
	for _, d := range pdDiags {
		log.Printf("[TRACE] live-mv: provider-configuration reads: %s", d.Description().Summary)
	}

	// Starting the provider here rather than leaving it to the mv package is
	// what lets the region a list call goes to come from the provider block
	// this run evaluated, exactly as discovery gets it in a plan.
	region := c.liveMvRegion(ctx, config, provs, args.new, args.old)

	tagging, serviceTags := liveMvSweepClients(region)

	res, moveDiags := mv.Move(ctx, mv.Request{
		Estate:             estate,
		FromEstate:         args.fromEstate,
		Old:                args.old,
		New:                args.new,
		Config:             config,
		Resolutions:        resolutions.All(),
		Providers:          provs,
		Region:             region,
		DryRun:             args.dryRun,
		AllowMissingConfig: args.allowMissing,
		Tagging:            tagging,
		ServiceTags:        serviceTags,
		RecordStore:        envelope,
		ReadParallelism:    readPar,
		// GitHub issues #1639 and #1104: a manifest-declared object's
		// rename and cross-estate move are a marker patch through the
		// cluster's own client, the one live-import's adoption of the same
		// shape builds.
		Clusters:  provs,
		OnWritten: args.onWritten,
		// GitHub issue #1119: a GCP move's destination search, through the
		// client a plan's GCP sweep leg builds.
		AssetSearch: provs,
	})
	diags = diags.Append(moveDiags)
	return res, diags
}

// liveMvProgressMoved is -progress-json's line for a write that landed
// (GitHub issue #2063), then one line for each follower that moved with it.
// It runs inside mv.Move, the moment the write returns.
func liveMvProgressMoved(progress *views.LiveWriteProgress, res *mv.Result) {
	liveMvProgressLines(progress, res, views.LiveProgressMoved, "")
}

// liveMvProgressUnwritten is -progress-json's line for a run that wrote
// nothing: refused when diags carries an error, skipped when the resource
// already carried the marker or there was no marker to rewrite. A dry run
// writes nothing by request and prints no line; a run that wrote has had
// its line already, from [liveMvProgressMoved], even if something after the
// write failed.
func liveMvProgressUnwritten(progress *views.LiveWriteProgress, res *mv.Result, diags tfdiags.Diagnostics, args *arguments.LiveMv, newAddr addrs.AbsResourceInstance) {
	if progress == nil || args.DryRun || (res != nil && res.Written) {
		return
	}
	if diags.HasErrors() {
		reason := ""
		for _, d := range diags {
			if d.Severity() == tfdiags.Error {
				reason = d.Description().Summary
				break
			}
		}
		if res == nil {
			// liveMv failed before mv.Move ran, so all this run knows is
			// what it was asked.
			from := args.FromEstate
			if from == "" {
				from = args.Estate
			}
			progress.Line(views.LiveProgressLine{
				EstateFrom: from,
				EstateTo:   args.Estate,
				Address:    newAddr.String(),
				Outcome:    views.LiveProgressRefused,
				Reason:     reason,
			})
			return
		}
		liveMvProgressLines(progress, res, views.LiveProgressRefused, reason)
		return
	}
	if res == nil {
		return
	}
	reason := "nothing to write"
	switch {
	case res.AlreadyMarked:
		reason = "already carries the new address"
	case res.NothingToWrite:
		reason = "no address marker on this object to rewrite"
	}
	liveMvProgressLines(progress, res, views.LiveProgressSkipped, reason)
}

// liveMvProgressLines writes res's own line and one per follower, each
// follower naming the parent it follows.
func liveMvProgressLines(progress *views.LiveWriteProgress, res *mv.Result, outcome, reason string) {
	if progress == nil || res == nil {
		return
	}
	from := res.FromEstate
	if from == "" {
		from = res.Estate
	}
	progress.Line(views.LiveProgressLine{
		EstateFrom: from,
		EstateTo:   res.Estate,
		Address:    res.New.String(),
		LiveID:     res.LiveID,
		Outcome:    outcome,
		Reason:     reason,
	})
	for _, f := range res.Followers {
		progress.Line(views.LiveProgressLine{
			EstateFrom: from,
			EstateTo:   res.Estate,
			Address:    f.Addr.String(),
			Outcome:    outcome,
			Reason:     reason,
			Follows:    res.New.String(),
		})
	}
}

// liveMvEstate establishes the estate, from -estate, from a live
// block, or from the tofu-estate values the configuration itself stamps.
//
// Unlike a plan, this cannot degrade. A plan with no estate name still plans -
// it just cannot find the resources whose identity only a marker recovers. A
// rename with no estate name has nothing to look for at all, and picking a
// resource without checking which estate owns it is exactly the mistake the
// marker exists to prevent.
//
// The live block is consulted because of where this command is printed
// from. A plan of a live-block configuration prints the exact rename
// command beside a renamed for_each key, and that configuration stamps no
// tofu-estate tag of its own - stamping is what puts the markers on, and it
// happens to the configuration the plan reads rather than to the file on
// disk. Without this, the command an operator is told to run would be a
// command that cannot run.
func (c *LiveMvCommand) liveMvEstate(ctx context.Context, flagValue string, config *configs.Config) (string, tfdiags.Diagnostics) {
	name, found, diags := liveEstateFor(ctx, flagValue, config)
	if diags.HasErrors() {
		return "", diags
	}
	if name != "" {
		return name, diags
	}

	if config != nil && config.Module != nil && config.Module.Live != nil {
		settings := config.Module.Live
		if estate := settings.Estate; estate != "" {
			if !discovery.ValidEstateName(estate) {
				// The configuration is what is wrong, so the diagnostic points
				// at the argument that named the estate.
				return "", diags.Append(&hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  "Invalid estate name",
					Detail:   fmt.Sprintf("The live block names estate %q, which does not match the tofu-estate marker grammar in live/MARKERS.md: a lowercase letter followed by lowercase letters, digits or hyphens, at most 128 characters.", estate),
					Subject:  settings.EstateRange.Ptr(),
				})
			}
			return estate, diags
		}
	}

	switch len(found) {
	case 0:
		return "", diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"No estate name",
			"A rename rewrites the tofu-address marker on the one live resource this estate owns at the old address, so it has to know which estate that is. This configuration has no live block naming one, and nothing in it stamps a tofu-estate tag with a value readable from configuration alone. Pass -estate=<name>.",
		))
	case 1:
		return "", diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"Invalid estate name in configuration",
			fmt.Sprintf(
				"The configuration stamps tofu-estate = %q, which does not match the marker grammar in live/MARKERS.md, so it cannot be used to find this estate's resources. Pass -estate=<name>.",
				found[0]),
		))
	default:
		return "", diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"Several estates named by the configuration",
			fmt.Sprintf(
				"Resources in this configuration stamp tofu-estate with %s. An estate is the unit of ownership and a rename happens within exactly one, so which of these to search is not something this command will pick. Pass -estate=<name>.",
				strings.Join(quoteAll(found), " and ")),
		))
	}
}

// liveMvRegion configures the provider the renamed resource uses and
// reports the region its list calls should go to. Failures are silent on
// purpose: the mv package asks for the same provider a moment later and
// reports the failure with the context to explain it.
func (c *LiveMvCommand) liveMvRegion(ctx context.Context, config *configs.Config, provs *projectionProviders, candidates ...addrs.AbsResourceInstance) string {
	for _, addr := range candidates {
		modCfg, ok := identity.ConfigForModule(config, addr.Module)
		if !ok || modCfg.Module == nil {
			continue
		}
		rc, ok := modCfg.Module.ManagedResources[addr.Resource.Resource.String()]
		if !ok {
			continue
		}
		providerAddr := providerConfigAddr(modCfg, rc)
		if _, err := provs.ConfiguredProvider(ctx, providerAddr); err != nil {
			return ""
		}
		return provs.region(providerAddr)
	}
	return ""
}

// liveMvReport turns what the rename did into the shape the view renders. It
// is a fixed set of labelled facts rather than prose: the operator needs to be
// able to see, and to grep, which live resource was written to and what its
// marker says now.
func liveMvReport(res *mv.Result) views.LiveMvReport {
	return views.LiveMvReport{
		Estate:      res.Estate,
		FromEstate:  res.FromEstate,
		TypeName:    res.TypeName,
		LiveID:      res.LiveID,
		DisplayName: res.DisplayName,
		OldAddr:     res.Old.String(),
		NewAddr:     res.New.String(),
		OldMarker:   res.OldMarker,
		NewMarker:   res.NewMarker,
		FoundBy:     liveMvFoundBy(res),
		DryRun:      res.DryRun,

		LabelSurface:   !res.MarkerCarriesAddress(),
		NothingToWrite: res.NothingToWrite,
		Reannotated:    !res.MarkerCarriesAddress() && res.FromEstate == "" && !res.NothingToWrite,
		AlreadyMarked:  res.AlreadyMarked,
	}
}

func liveMvFoundBy(res *mv.Result) string {
	switch res.Path {
	case mv.PathList:
		return fmt.Sprintf("listing every %s and reading its ownership markers", res.TypeName)
	case mv.PathIdentity:
		return fmt.Sprintf("reading the %s whose identity this configuration names", res.TypeName)
	default:
		return "(unknown)"
	}
}

// liveMvJSONReport builds -json's single document (GitHub issue #791) from
// whatever this run got: res may be nil (liveMv failed before mv.Move ran
// at all), and diags may or may not carry one of mv.RefusalCode's five
// stable shapes. old and new are the two addresses as parsed from the
// command line, which is all this can report when res is nil - they are
// what liveMv was called with, not what a live resource turned out to
// carry.
//
// Unlike liveMvReport, this is called on every path once the two addresses
// parse, refusal included: the whole point of a stable JSON document is
// that a preview reads the same shape whether the rename it describes
// happened or was refused, rather than a caller having to fall back to
// stderr parsing the moment something goes wrong.
func liveMvJSONReport(res *mv.Result, diags tfdiags.Diagnostics, old, new addrs.AbsResourceInstance, dryRun bool) views.LiveMvJSONReport {
	rep := views.LiveMvJSONReport{
		From:   views.LiveMvJSONEndpoint{Address: old.String()},
		To:     views.LiveMvJSONEndpoint{Address: new.String()},
		DryRun: dryRun,
	}

	if res != nil {
		fromEstate := res.FromEstate
		if fromEstate == "" {
			fromEstate = res.Estate
		}
		rep.Resource = views.LiveMvJSONResource{
			TypeName:    res.TypeName,
			LiveID:      res.LiveID,
			DisplayName: res.DisplayName,
		}
		rep.From = views.LiveMvJSONEndpoint{Estate: fromEstate, Address: res.Old.String(), Marker: res.OldMarker}
		rep.To = views.LiveMvJSONEndpoint{Estate: res.Estate, Address: res.New.String(), Marker: res.NewMarker}
		rep.Followers = liveMvJSONFollowers(res.Followers)
		rep.DryRun = res.DryRun
		rep.Written = res.Written
		rep.Verified = res.Verified
		rep.FoundBy = string(res.Path)
		rep.NothingToWrite = res.NothingToWrite
		rep.AlreadyMarked = res.AlreadyMarked
		if !res.MarkerCarriesAddress() {
			rep.MarkerSurface = "label"
			if res.NothingToWrite {
				// No address on the object: the escaped markers the tag
				// surface would have written are not what this object
				// carries, so the document does not claim them. Every
				// other Kubernetes object carries them in its address
				// annotation (GitHub issue #1639).
				rep.From.Marker, rep.To.Marker = "", ""
			}
		}
	}

	if code, diag, ok := mv.CodedRefusal(diags); ok {
		rep.Refusal = &views.LiveMvJSONRefusal{
			Code:    string(code),
			Summary: diag.Description().Summary,
			Detail:  diag.Description().Detail,
		}
	} else if diags.HasErrors() {
		// A refusal outside the five stable shapes still gets a document:
		// Code stays empty, but a JSON reader is never left to fall back to
		// stderr just because this run's error was a lint failure or a
		// provider hiccup rather than one of the five mv.RefusalCode names.
		for _, d := range diags {
			if d.Severity() != tfdiags.Error {
				continue
			}
			rep.Refusal = &views.LiveMvJSONRefusal{
				Summary: d.Description().Summary,
				Detail:  d.Description().Detail,
			}
			break
		}
	}

	return rep
}

// liveMvJSONFollowers unpacks mv.Result.Followers into the JSON shape,
// nil-safe so an anchor with none reports an omitted key rather than [].
func liveMvJSONFollowers(followers []mv.Follower) []views.LiveMvJSONFollower {
	if len(followers) == 0 {
		return nil
	}
	out := make([]views.LiveMvJSONFollower, len(followers))
	for i, f := range followers {
		out[i] = views.LiveMvJSONFollower{Address: f.Addr.String(), TypeName: f.TypeName}
	}
	return out
}

func (c *LiveMvCommand) Help() string {
	helpText := `
Usage: choudoufu [global options] live-mv [options] <old-address> <new-address>

  Renames a resource in a marker-managed estate by rewriting the
  tofu-address ownership marker on the live resource that carries the old
  address. That tag write is the move: there is no state to edit and no
  "moved" block to author, and the old address is gone the instant the new
  one is written, because one tag value cannot hold both.

  Rename the resource block in your configuration first, then run this. A
  destination address that is not in the configuration is refused, since a
  marker naming an address nothing declares is an orphan; pass
  -allow-missing-config if you want to rewrite the marker now and rename the
  block in the same change.

  Both addresses must name the same resource type and the same estate. The
  live resource is found by its marker - by listing the type where the
  provider can list it, and by the identity the configuration names where it
  cannot - and it is an error, never a guess, when nothing carries the old
  address, when two live resources carry it, or when something already
  carries the new one.

  The write itself is a minimal apply of a tags-only change through the
  provider, on that one resource instance. A plan that would replace the
  resource, or that would change anything other than its tags, is refused
  rather than applied.

  With -from-estate the same write moves a resource into this estate from
  another one: the live resource is found under the source estate's tag and
  the old address, and rewritten to carry this configuration's estate and
  the new address, which may be the same address. That is how an estate is
  split - move the resource block into the new estate's configuration, then
  run this there. The destination's configuration must declare the address,
  nothing in the destination estate may already carry it, and the source's
  record for the resource stays behind: the first apply here records it.

  On Kubernetes the ownership marker is one label, tofu-estate, and the
  object is bound to its block by its own kind, namespace and name. The
  block address sits beside the label in the annotation
  choudoufu.intentius.io/tofu-address. So a rename within one estate
  rewrites that annotation and nothing else, through the provider for an
  object with a metadata block and as one annotation patch for an object
  declared through a manifest block. -from-estate rewrites the tofu-estate
  label and the annotation together: through the provider, as a
  markers-only plan and apply, for an object with a metadata block, and as
  one merge patch through the cluster's API for an object declared through
  a manifest block, sent first as a server-side dry run (so -dry-run prints
  the server's verdict). Either way the cluster's admission policy
  (live/kubernetes/estate-boundary.yaml) judges it under this run's
  credential exactly as it judges a plain kubectl label; the policy reads
  the label, never the annotation.

  This command reads and writes the live system. It never reads or writes a
  state file, and it does not run a plan over the rest of the configuration.

Options:

  -estate=name            The estate that owns the resource, matching the
                          tofu-estate tag grammar in live/MARKERS.md.
                          Defaults to the value the configuration itself
                          stamps in its tofu-estate tags, when every resource
                          that stamps one agrees. Unlike live-plan, this
                          command cannot run without one.

  -from-estate=name       Move the resource into this estate from the named
                          one, rewriting tofu-estate along with tofu-address.
                          Run in the destination's configuration directory.

  -dry-run                Find the resource and make every check, then stop
                          before writing. Reports what would be rewritten.

  -allow-missing-config   Permit a destination address that the configuration
                          does not declare, for a rename whose configuration
                          edit has not happened yet.

  -json                   Print the move as one JSON document instead of the
                          labelled report: the resource, both endpoints
                          (unescaped address and escaped marker), the
                          children that follow with no write of their own,
                          and, on a refusal, a stable code alongside the
                          text. Prints on -dry-run too, and on a refusal -
                          the one case the labelled report never renders at
                          all.

  -progress-json          Write one JSON line to stderr for each resource as
                          its marker write returns: {at, estate_from,
                          estate_to, address, live_id, outcome, reason,
                          follows}. outcome is moved, refused or skipped; a
                          child that moves with its parent's write gets a
                          moved line naming the parent in follows. A
                          refusal or a skip gets a line too. -dry-run
                          writes nothing and prints no line. Stdout is
                          unchanged.

  -no-color               If specified, output won't contain any color.

  -compact-warnings       Show warnings in a more compact form.

Environment variables:

  TOFU_LIVE_READ_PARALLELISM=n
                          How many of this rename's per-instance provider
                          round trips run at once. Defaults to 10, the same
                          bound live-plan's read pass takes, and set by the
                          same variable so that one name covers both. Most
                          renames materialize a single resource and no bound
                          can matter; a resource whose identity is derived
                          from its parents materializes the whole
                          configuration's resolutions, which is the same read
                          pass a plan makes. Turn it down if a real account
                          throttles those reads: 1 makes the pass sequential.
                          A value below 1 is refused rather than read as "no
                          limit", and the refusal lands before anything is
                          read or written. It bounds the calls in flight; the
                          answers read ahead of the consuming loop have their
                          own bound of a hundred per slot (GitHub issue
                          #683), so one slow read does not stop the rest.
`
	return strings.TrimSpace(helpText)
}

func (c *LiveMvCommand) Synopsis() string {
	return "Rename a resource by rewriting its ownership marker; the marker is the record"
}
