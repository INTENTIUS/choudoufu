// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/encryption"
	"github.com/intentius/choudoufu/internal/live/dataread"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/liveimport"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tracing"
	"github.com/intentius/choudoufu/internal/tracing/traceattrs"
	"github.com/intentius/choudoufu/pkg/adoption"
	"github.com/intentius/choudoufu/pkg/staterecord"
)

// LiveImportCommand is the bulk migration path from a state-backed estate to
// live resource markers (issue #61): read an existing tfstate file once,
// verify every root-module managed resource it names against the live
// system, print the ratification report, and - only on a second run given
// -approve - stamp this estate's markers onto everything that verified.
//
// The pipeline is the observe/stamp split
// [github.com/intentius/choudoufu/internal/live/liveimport]'s package doc
// describes, adapted from chant's carve: liveImportRatify is entirely
// read-only (it opens the state file exactly once, and calls only
// GetProviderSchema and ReadResource on every provider it reaches), and its
// report is what gets printed whether or not -approve was given. Only when
// it was does this command call [liveimport.Ratification.Approve], which is
// the one thing in the whole command that writes.
type LiveImportCommand struct {
	Meta

	// store is the record store the run opened, kept so the SSM secrets
	// store's warnings can be taken into the output (GitHub issue #2393).
	store staterecord.Store

	// consumers is, on an -ids run, each root variable with no value that a
	// resource argument set to exactly it reads, with those arguments
	// ([liveimport.VariableUses]). readers is the other places that read
	// each such variable, for a refusal to name. consumersErr is why the
	// configuration could not be read for them.
	consumers    map[string][]liveimport.VariableConsumer
	readers      map[string][]string
	consumersErr error
}

// LiveImportCommander is live-import's entry in the new CLI's command tree. See
// [LiveCommanders].
func LiveImportCommander() Command {
	cmd := Command{
		Name:  "live-import",
		Short: (&LiveImportCommand{}).Synopsis(),
	}

	args := arguments.BindLiveImport(&cmd.CommandLine)
	applyLegacyHelp(&cmd, (&LiveImportCommand{}).Help())
	cmd.Run = func(meta Meta) int {
		return (&LiveImportCommand{Meta: meta}).Execute(args)
	}
	return cmd
}

func (c *LiveImportCommand) Run(rawArgs []string) int {
	return RunCommand(LiveImportCommander(), c.Meta, rawArgs)
}

func (c *LiveImportCommand) Execute(args *arguments.LiveImport) int {
	// The adopt stage's root span: "live-adopt", whose children are the
	// "live-adopt.ratify" and, under -approve, "live-adopt.approve" spans
	// opened in internal/live/liveimport.
	ctx, span := tracing.Tracer().Start(c.CommandContext(), "live-adopt",
		tracing.SpanAttributes(traceattrs.Bool("live.approve", args.Approve)),
	)
	defer span.End()
	var diags tfdiags.Diagnostics
	if args.JSON {
		// Stdout holds the one JSON document and nothing else.
		c.View.DiagnosticsOnStderr()
	}

	// GitHub issue #2446: -pairs-from reads text and the folder's
	// configuration, and prints pairs; it needs no provider or credential.
	if len(args.PairsFrom) > 0 {
		return c.printPairsFrom(ctx, args.PairsFrom)
	}
	// GitHub issue #2445: -pair-out pairs the root with a local listing and
	// writes a pairs file; it starts no provider plugin.
	if args.PairOut != "" {
		c.Meta.input = false
		return c.executePair(ctx, args, diags)
	}

	var err error
	if c.pluginPath, err = c.loadPluginPath(); err != nil {
		diags = diags.Append(err)
		c.View.Diagnostics(diags)
		return 1
	}
	c.Meta.input = false

	diags = diags.Append(c.providerDevOverrideRuntimeWarnings())

	if args.ClassifyPlan != "" {
		return c.executeClassifyPlan(ctx, args, diags)
	}
	if args.IDsPath != "" {
		return c.executeIDs(ctx, args, diags)
	}

	rat, adopted, _, stated, closeProviders, ratDiags := c.liveImportRatify(ctx, args)
	diags = diags.Append(ratDiags)
	diags = diags.Append(projection.SSMSecretsDiagnostics(c.store))

	if stated != nil {
		return c.executeState(ctx, args, stated, closeProviders, diags)
	}
	if adopted != nil {
		views.NewLiveImport(c.View).Ratification(liveImportAdoptReport(args, adopted))
	}
	if diags.HasErrors() || rat == nil {
		if closeProviders != nil {
			diags = diags.Append(closeProviders())
		}
		c.View.Diagnostics(diags)
		return 1
	}

	if !args.Approve {
		diags = diags.Append(closeProviders())
		c.View.Diagnostics(diags)
		return 0
	}

	// -adopt from here on. The providers Ratify configured are still
	// running - approveOne reuses them rather than reconnecting, so Approve's
	// write is the only new call this run makes. They are closed only now,
	// once Approve has had its chance to use them.
	stampRep, stampDiags := rat.Approve(ctx)
	diags = diags.Append(stampDiags)
	diags = diags.Append(projection.SSMSecretsDiagnostics(c.store))
	diags = diags.Append(closeProviders())
	if stampRep != nil {
		views.NewLiveImport(c.View).Stamped(liveImportStampReport(stampRep))
	}
	c.View.Diagnostics(diags)
	if diags.HasErrors() {
		return 1
	}
	return 0
}

// executeState is a run from a state: -state, or the state the backend
// block names. The report, then under -approve the writes, made only when
// the plan bar held in this same run ([liveimport.RatifyState]). As on -ids,
// the exit status is 0 whenever the state was read and the gate ran and no
// write failed; a bar that does not hold is in the report, and nothing is
// written. It is 2 when the bar held and at least one write ended FAILED.
func (c *LiveImportCommand) executeState(ctx context.Context, args *arguments.LiveImport, st *liveimport.StateRatification, closeProviders func() tfdiags.Diagnostics, diags tfdiags.Diagnostics) int {
	view := views.NewLiveImport(c.View)
	if !args.JSON {
		// The report comes first, before any write, as it always has.
		view.Ratification(liveImportStateReport(args, st))
	}
	if diags.HasErrors() {
		diags = diags.Append(closeProviders())
		c.View.Diagnostics(diags)
		return 1
	}

	var stamp *liveimport.StampReport
	if args.Approve {
		// Approve writes nothing unless the bar held; the gate it stands
		// behind ran above, in this process, from fresh reads. The
		// providers Ratify configured are still running and are reused.
		var stampDiags tfdiags.Diagnostics
		stamp, stampDiags = st.Approve(ctx)
		diags = diags.Append(stampDiags)
		diags = diags.Append(projection.SSMSecretsDiagnostics(c.store))
	}
	diags = diags.Append(closeProviders())

	if args.JSON {
		view.StateJSON(st.Document(args.StatePath, args.Approve, stamp))
	} else if stamp != nil {
		view.Stamped(liveImportStampReport(stamp))
	}
	c.View.Diagnostics(diags)
	if diags.HasErrors() {
		return 1
	}
	if stamp.Failed() > 0 {
		return liveImportExitWriteFailed
	}
	return 0
}

// liveImportRatify is the whole observe half: read the state file exactly
// once, launch the configuration's providers, and hand both to
// [liveimport.Ratify]. Nothing after this function returns ever reads the
// state file again - the state.State value returned inside rat came from
// this one read, and rat carries forward everything Approve could possibly
// need instead.
//
// The provider processes it starts are not shut down here: Approve, called
// later in Run only when -approve was given, reuses the exact same
// connections rather than reconnecting for one write. The returned closer is
// what shuts them down, and the caller is responsible for calling it exactly
// once, after Approve has had its chance to run (or immediately, when there
// is no Approve call to wait for).
func (c *LiveImportCommand) liveImportRatify(ctx context.Context, args *arguments.LiveImport) (*liveimport.Ratification, *liveimport.AdoptRatification, *liveimport.PairsRatification, *liveimport.StateRatification, func() tfdiags.Diagnostics, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	noop := func() tfdiags.Diagnostics { return nil }

	enc, encDiags := c.Encryption(ctx)
	diags = diags.Append(encDiags)
	if encDiags.HasErrors() {
		return nil, nil, nil, nil, noop, diags
	}

	// -estate goes in at the loader, as on plan and apply, so the
	// configuration's live block carries the name this run writes for.
	c.useRunEstate(args.Estate)
	config, cfgDiags := c.loadConfig(ctx, ".")
	diags = diags.Append(cfgDiags)
	if cfgDiags.HasErrors() {
		return nil, nil, nil, nil, noop, diags
	}

	// GitHub issue #2293: with no -estate, the name a live run of this
	// configuration resolves; with no -state and no -adopt, the state the
	// backend block names, read once through the backend's own client, so
	// a migration needs no "state pull" first. With -estate, the name must
	// be one this root's plans would run under (liveImportRunEstate).
	if args.Estate != "" {
		if estateDiags := liveImportRunEstate(ctx, config, args.Estate); estateDiags.HasErrors() {
			return nil, nil, nil, nil, noop, diags.Append(estateDiags)
		}
	} else {
		estate, _, estateDiags := liveEstateFor(ctx, "", config)
		diags = diags.Append(estateDiags)
		// GitHub issue #2445: a read-only -ids run names the estate only as
		// a label, so a root with no live setup runs under a derived one.
		if estate == "" && !estateDiags.HasErrors() && args.IDsPath != "" && !args.Approve {
			estate = liveImportReadOnlyEstate(config)
			if args.ImportsOut == "" && args.ReadVariable == "" {
				diags = diags.Append(liveImportReadOnlyEstateWarning(estate))
			}
		}
		if estate == "" {
			diags = diags.Append(liveNoEstateNamed("live-import"))
		}
		args.Estate = estate
	}
	var backendState *states.State
	if args.StatePath == "" && args.AdoptPath == "" && args.IDsPath == "" {
		st, where, stDiags := liveImportStateFromBackend(ctx, config, enc)
		diags = diags.Append(stDiags)
		if !stDiags.HasErrors() {
			backendState = st
			args.StatePath = where
		}
	}
	if diags.HasErrors() {
		return nil, nil, nil, nil, noop, diags
	}

	// GitHub issue #2287: -adopt reads an adoption file and the index
	// version it names in place of a state file. Both are checked against
	// each other (scope key, version name, digest, every selected node)
	// before any provider is started.
	var priorState *states.State
	var adopt *adoption.Adoption
	var pairs *liveimport.PairsFile
	if args.IDsPath != "" {
		// GitHub issue #2446: the pairs file is parsed whole before any
		// provider is started; a file that does not parse adopts nothing.
		pf, err := liveimport.OpenPairs(args.IDsPath)
		if err != nil {
			return nil, nil, nil, nil, noop, diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"Cannot read the pairs file",
				err.Error(),
			))
		}
		pairs = pf
		c.consumers, c.consumersErr = c.liveValueConsumers(config)
		if consumers, ok := c.consumers[args.ReadVariable]; ok && args.ReadVariable != "" {
			// -read-variable reads the variable's consumers and nothing
			// else. Any other name may be a secret generated value's
			// import id, read back out of whichever paired object holds
			// it, so every pair is read for it.
			pairs = readVariablePairs(pf, consumers)
		}
	} else if args.AdoptPath != "" {
		a, err := adoption.Open(args.AdoptPath, args.IndexStore)
		if err != nil {
			return nil, nil, nil, nil, noop, diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"Cannot read the adoption file",
				err.Error(),
			))
		}
		adopt = a
	} else if backendState != nil {
		priorState = backendState
	} else {
		stateFile, err := getStateFromPath(args.StatePath, enc)
		if err != nil {
			return nil, nil, nil, nil, noop, diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"Cannot read the state file",
				err.Error(),
			))
		}
		if stateFile == nil || stateFile.State == nil {
			return nil, nil, nil, nil, noop, diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"Empty state file",
				args.StatePath+" carries no state, so there is nothing to ratify.",
			))
		}
		priorState = stateFile.State
	}

	coreOpts, err := c.contextOpts(ctx)
	if err != nil {
		diags = diags.Append(err)
		return nil, nil, nil, nil, noop, diags
	}

	provs := newProjectionProviders(config, coreOpts.Plugins)
	closer := func() tfdiags.Diagnostics { return provs.close(ctx) }

	// GitHub issue #327: the same record_store a live plan or apply
	// would open, opened here too, so Approve can classify and record
	// residue (issue #275) from the real object this run reads - see
	// [projection.RecordResidueForInstance]'s doc comment for why a migrate
	// is the one other place besides an apply that has a real, non-null
	// prior to classify with. A configuration with no live block, or a live
	// block with no record_store, yields a nil store, which every consumer
	// below already treats as "nothing to record" rather than an error -
	// the same as a plan or apply run with no record_store declared.
	var recordStoreCfg *configs.LiveRecordStore
	var retryCfg *configs.LiveRetry
	if config.Module != nil && config.Module.Live != nil {
		recordStoreCfg = config.Module.Live.RecordStore
		retryCfg = config.Module.Live.Retry
	}
	// GitHub issue #364: one store now for GitHub issue #340's record-backed
	// half (a record-backed resource's whole object lives directly under
	// projection.RecordKey, and a migration is the only thing that can seed
	// it for an estate that has never been applied by choudoufu), issue
	// #275's residue and issue #365 slice 2's located-identity half (see
	// [liveimport.Request.RecordStore]'s doc comment for the gap a nil
	// value here used to leave open).
	var recordStore *projection.RecordStore
	var rootOutputStore *projection.RootOutputStore
	// GitHub issue #2445: -imports-out records nothing and reads no record,
	// so it opens no store, and a root whose store is out of reach still
	// gets its import blocks.
	if recordStoreCfg != nil && args.ImportsOut == "" && args.ReadVariable == "" {
		// The waiver warnings and, when this run will stamp, the store's
		// contract: see [openRecordStoreForImport], GitHub issues #1340,
		// #1376 and #1448.
		store, storeDiags := openRecordStoreForImport(ctx, projection.NewRecordStore, recordStoreCfg, retryCfg, args.Estate, args.Approve)
		diags = diags.Append(storeDiags)
		if storeDiags.HasErrors() {
			return nil, nil, nil, nil, closer, diags
		}
		c.store = store
		recordStore = projection.NewRecordEnvelopeStore(store, projection.RecordStoreKeyPrefix(recordStoreCfg, args.Estate))
		// GitHub issue #349: the same underlying store again, its own
		// namespace rather than a member of the envelope - an output names
		// no live object at all and orphan discovery never needs to see
		// it, so it keeps the ESTATE rather than the envelope's key prefix
		// for the reason it always did: a key_prefix override must not be
		// able to move it under the record root, where orphan discovery's
		// listing would find it and the plan would propose destroying
		// whatever it names.
		rootOutputStore = projection.NewRootOutputStore(store, args.Estate)
		// GitHub issue #1859: terraform_estate_outputs reads another
		// estate's recorded outputs through the same store, and the
		// identity data-read phase below reads it before resolution
		// (GitHub issue #1575). Without this the builtin provider answered
		// every such read "Estate outputs need a live block" on a
		// configuration that has one. A configuration with no live block
		// never reaches here, and that refusal stays true for it.
		c.liveEstateOutputs().open(store, recordStoreCfg, args.Estate, "")
	} else if args.ImportsOut != "" || args.ReadVariable != "" {
		// -imports-out and -read-variable write nothing and read no record,
		// and a provider block of theirs that takes its cluster's address
		// from another estate's published outputs still needs those
		// outputs to be configured. The store is opened read only for
		// them, as pairing opens it; one that cannot be opened leaves each
		// such read saying why.
		c.pairOpenEstateOutputs(ctx, config, args.Estate)
	}

	// GitHub issue #1543: the provider-configuration data-read phase, which
	// the plan paths have run since GitHub issue #313 and this one never
	// did. Placed here because it must be complete before the first
	// [projectionProviders.ConfiguredProvider] call, and Ratify's own first
	// instance makes one.
	liveImportProviderDataReads(ctx, config, provs, recordStore, priorState)

	req := liveimport.Request{
		Estate: args.Estate,
		// GitHub issue #372's remainder: the same configuration this
		// command already loaded above to find the record_store block, now
		// also handed to Ratify so migrationSlots can settle a client-named
		// count instance's slot from its own declaration instead of
		// leaving it unsettled. See [liveimport.Request.Config].
		Config: config,
		// GitHub issue #2135: what an identity record's subscription_id is
		// answered from when the provider block names none, as for a live
		// plan's identity resolution (live_mode.go's liveRecordCloud).
		Cloud:     liveRecordCloud(),
		State:     priorState,
		Providers: provs,
		// GitHub issue #1109: the cluster client a manifest-shape
		// resource's tofu-estate label is written through. The same
		// projectionProviders the reads go through, so the write lands
		// under the credential the provider block names. See
		// live_import_kubernetes.go.
		Clusters: provs,
		// GitHub issue #365: the strict block's secrets setting, resolved
		// here rather than left to the zero value, because the zero value is
		// "refuse" and an OMITTED argument means "store". This is the one
		// place in the migrate path that resolution happens; see
		// identity.SecretsFor.
		Secrets:         identity.SecretsFor(config),
		RecordStore:     recordStore,
		RootOutputStore: rootOutputStore,
		// GitHub issue #583: -parallelism, spelled and defaulted as stock's
		// apply spells it. Ratify ignores it; Approve is what spends it.
		Parallelism: args.Parallelism,
		// GitHub issue #2063: one stderr line per resource as -approve's
		// write for it returns. Ratify ignores it.
		Progress: liveImportProgress(c.View, args),
	}
	if pairs != nil {
		dataResults, account, region, schemas := pairsResolutionInputs(ctx, config, provs)
		planner := c.barPlanner(config, coreOpts, enc)
		if args.ReadVariable != "" {
			// Only the reads matter; the root is not planned.
			planner = nil
		}
		paired, pairDiags := liveimport.RatifyPairs(ctx, liveimport.PairsRequest{
			Request:     req,
			Pairs:       pairs,
			Plan:        planner,
			Imports:     args.ImportsOut != "" || args.ReadVariable != "",
			DataResults: dataResults,
			Account:     account,
			Region:      region,
			Schemas:     schemas,
		})
		diags = diags.Append(pairDiags)
		if paired == nil {
			return nil, nil, nil, nil, closer, diags
		}
		return paired.Ratification, nil, paired, nil, closer, diags
	}
	if adopt != nil {
		adopted, adoptDiags := liveimport.RatifyAdoption(ctx, liveimport.AdoptRequest{Request: req, Adoption: adopt})
		diags = diags.Append(adoptDiags)
		if adopted == nil {
			return nil, nil, nil, nil, closer, diags
		}
		return adopted.Ratification, adopted, nil, nil, closer, diags
	}
	// GitHub issue #2455: a state instance whose address this configuration
	// does not declare, or cannot be shown to declare, is listed and given
	// no write. A marker there is one the next plan acts on as undeclared.
	// RatifyState sets RequireDeclared, then plans the root with every
	// instance -approve would leave in place, through the planner and
	// variable sources -ids uses, and holds the -ids bar.
	stated, impDiags := liveimport.RatifyState(ctx, liveimport.StateRequest{
		Request: req,
		Plan:    c.barPlanner(config, coreOpts, enc),
	})
	diags = diags.Append(impDiags)
	if stated == nil {
		return nil, nil, nil, nil, closer, diags
	}
	return stated.Ratification, nil, nil, stated, closer, diags
}

// liveImportProviderDataReads runs GitHub issue #313's provider-
// configuration data-read phase on the migrate path, which until GitHub
// issue #1543 only live-plan (live_plan.go:678) and a plan or apply under a
// live block (live_mode.go:1164) ran. Without it
// [projectionProviders.providerConfigValue] decodes a provider block through
// the module's bare static evaluator, so `provider "kubernetes" { host =
// data.aws_eks_cluster.cluster.endpoint }` - corpus-eks-basic's own shape -
// refuses with "Dynamic value in static context", [ratifyOne]'s
// ConfiguredProvider call fails, and every instance that provider serves is
// reported MISSING. An estate could therefore be planned and not migrated,
// and since GitHub issue #1108 made an unlabelled declared Kubernetes object
// read UNOWNED rather than bind by natural key, the marker that migration
// never wrote turned into a proposed create of an object that already
// exists.
//
// Nothing here raises a diagnostic. Every phase it runs is fatal on the plan
// path and best-effort here, for the reason [liveimport.Ratify] already
// drops its own [identity.ResolveWith] diagnostics: this is an input to
// configuring a provider, not a verdict about the estate, and a migration
// that refused where it used to report would be a new refusal on the one
// command whose whole job is to get an existing estate onto markers. What a
// phase cannot supply leaves the provider exactly as unconfigurable as it is
// today, with the same diagnostic ratifyOne has always printed for it.
//
// # What it costs, and who pays it
//
// The gate is offline and exact: [dataread.AnalyzeProviderConfigs] over the
// bare options walks the provider blocks' own argument expressions and
// records every declared data resource they reach, before any eligibility
// rule that would want a schema (see [dataread.Analysis.Demands] and
// analyzer.classify, which stores its record on every path that gets past
// "no such data resource"), and since GitHub issue #1113 every managed value
// they read that their own configuration cannot answer. A configuration whose
// provider blocks name neither - every estate that migrated before this existed - returns
// here having started no plugin, read nothing, and resolved nothing, so its
// report is unchanged by construction rather than by measurement.
//
// A configuration that does pay it pays what a live-plan of the same
// configuration already pays: every provider plugin started for schemas,
// one ReadDataSource per data block identity demands, a second resolution
// pass's PlanResourceChange calls when the first pass refused and named a
// managed block, and then the fixpoint's own reads. Read-only, and the same
// calls the plan the operator is migrating towards makes anyway.
//
// The read-parallelism setting is read for its value and not for its
// refusal: [projection.ReadInstances] materializes sequentially at every
// setting (see [liveProviderDataReads]'s own note), so raising it here
// would add a refusal to live-import over a knob that cannot change what
// live-import does. The plan paths still refuse it, where it is load-bearing.
//
// The nil [identity.Scope] is live-import having no -target or -exclude flag
// to honour, and nil means every block is in scope - the same value
// live-mv and live-ls pass for the same reason.
func liveImportProviderDataReads(ctx context.Context, config *configs.Config, provs *projectionProviders, recordStore *projection.RecordStore, state *states.State) {
	if !dataread.AnalyzeProviderConfigs(ctx, config, dataread.Options{}).Demands() {
		return
	}

	resourceSchemas := provs.resourceSchemas(ctx)

	// GitHub issue #179's identity data-read class, ahead of resolution
	// exactly as the plan paths run it: the fixpoint below reads a managed
	// resource a provider-configuration data source names, and it finds
	// that resource through the resolution map, so an identity that needs a
	// data source of its own has to be resolvable before the chain can be
	// followed.
	dataResults, unread, drDiags := liveDataReadsEach(ctx, config, provs, resourceSchemas)
	for _, d := range drDiags {
		log.Printf("[TRACE] live-import: identity data reads: %s", d.Description().Summary)
	}
	for _, u := range unread {
		log.Printf("[TRACE] live-import: identity data reads: %s was left unread: %s", u.Address, u.Detail)
	}

	resolutions, idDiags := liveResolve(ctx, config, provs, resourceSchemas, dataResults, nil)
	for _, d := range idDiags {
		log.Printf("[TRACE] live-import: identity resolution for the provider-configuration data reads: %s", d.Description().Summary)
	}

	readPar, parDiags := readParallelismSetting()
	for _, d := range parDiags {
		log.Printf("[TRACE] live-import: %s", d.Description().Summary)
	}

	// GitHub issue #1113's managed half rides along: a provider block that
	// reads a managed value itself is answered from the same prior state,
	// so the cluster a migration's kubernetes provider reads is the one the
	// state file names, read from nothing. The failures that are fatal on
	// the plan paths are traced here with everything else, for the reason
	// this function's doc comment gives; a state-held instance is seeded,
	// never read, so it cannot produce one.
	var pdDiags tfdiags.Diagnostics
	provs.providerDataResults, provs.providerManagedResults, pdDiags = liveProviderDataReads(ctx, config, provs, resourceSchemas, resolutions, recordStore, readPar, nil, liveImportPriorManagedValues(state, resourceSchemas), true)
	for _, d := range pdDiags {
		log.Printf("[TRACE] live-import: provider-configuration reads: %s", d.Description().Summary)
	}
}

// liveImportPriorManagedValues is the state file being migrated, decoded into
// [projection.ReadInstances]' own output shape - every managed instance in it,
// keyed by absolute instance address - for [liveProviderDataReads]'
// priorManaged argument.
//
// It is the migrate path's whole answer to a question the plan path never has
// to ask. The fixpoint reads a managed instance a provider-configuration data
// source names, and it reads a record-backed one out of the estate's record
// store; a migration is what WRITES that store, so during Ratify the store is
// empty and such an instance cannot be materialized at all. The state file has
// had the value the whole time. corpus-eks-basic is the measured case:
// data.aws_eks_cluster.cluster needs module.eks.aws_eks_cluster.this[0], whose
// identity is parent-derived from random_string.suffix, which is record-backed
// - the plan path read both and the migrate path read neither.
//
// The state is also the RIGHT source rather than a convenient one. It is the
// prior state stock OpenTofu would hand its own plan graph for this
// configuration, which is exactly what [liveProviderDataReads]' doc
// comment says the phase reproduces, and it is the file this command's whole
// job is to migrate from.
//
// Silent and partial on purpose, like every other input to that phase: a type
// this run has no schema for, an instance with only a deposed object, an
// object that will not decode against the schema it was written with, are each
// left out rather than raised. What is missing costs the one provider
// configuration that wanted it, which then fails to configure with the
// diagnostic it already had.
func liveImportPriorManagedValues(state *states.State, schemas map[string]providers.Schema) map[string]cty.Value {
	if state == nil || len(schemas) == 0 {
		return nil
	}
	out := make(map[string]cty.Value)
	for _, mod := range state.Modules {
		for _, res := range mod.Resources {
			if res.Addr.Resource.Mode != addrs.ManagedResourceMode {
				continue
			}
			schema, ok := schemas[res.Addr.Resource.Type]
			if !ok || schema.Block == nil {
				continue
			}
			ty := schema.Block.ImpliedType()
			for key, inst := range res.Instances {
				if inst == nil || inst.Current == nil {
					continue
				}
				obj, err := inst.Current.Decode(ty)
				if err != nil || obj == nil || obj.Value == cty.NilVal {
					continue
				}
				out[res.Addr.Instance(key).String()] = obj.Value
			}
		}
	}
	return out
}

// liveImportProgress is -progress-json's callback for Approve, or nil when
// the flag is absent or the run will not stamp.
func liveImportProgress(view *views.View, args *arguments.LiveImport) func(liveimport.Entry, liveimport.StampOutcome) {
	if !args.ProgressJSON || !args.Approve {
		return nil
	}
	progress := views.NewLiveWriteProgress(view)
	return func(entry liveimport.Entry, out liveimport.StampOutcome) {
		progress.Line(liveImportProgressLine(args.Estate, entry, out))
	}
}

// liveImportProgressLine maps one Approve outcome onto the four the
// -progress-json line reports. A record write is the marker for a
// record-backed or located instance, so it is "stamped" like a tag write.
func liveImportProgressLine(estate string, entry liveimport.Entry, out liveimport.StampOutcome) views.LiveProgressLine {
	line := views.LiveProgressLine{
		EstateTo: estate,
		Address:  entry.Addr.String(),
		LiveID:   entry.LiveID,
	}
	switch out.Outcome {
	case liveimport.OutcomeStamped, liveimport.OutcomeRecorded, liveimport.OutcomeSensitivityRecorded:
		line.Outcome = views.LiveProgressStamped
	case liveimport.OutcomeFailed:
		line.Outcome = views.LiveProgressRefused
		line.Reason = out.Detail
	case liveimport.OutcomeAlreadyStamped, liveimport.OutcomeAlreadyRecorded:
		line.Outcome = views.LiveProgressSkipped
		line.Reason = string(out.Outcome)
		if out.Detail != "" {
			line.Reason += ": " + out.Detail
		}
	default:
		line.Outcome = views.LiveProgressSkipped
		line.Reason = out.Detail
	}
	return line
}

func liveImportReport(statePath string, rat *liveimport.Ratification) views.LiveImportReport {
	rep := views.LiveImportReport{
		Estate:    rat.Estate,
		StatePath: statePath,
	}
	for _, e := range rat.Entries {
		rep.Entries = append(rep.Entries, views.LiveImportEntry{
			Addr:     e.Addr.String(),
			TypeName: e.TypeName,
			Status:   string(e.Status),
			Detail:   e.Detail,
			LiveID:   e.LiveID,
			Drifted:  e.Drifted,
			// GitHub issue #2455: listed under its own heading.
			Undeclared: string(e.Undeclared),
		})
	}
	return rep
}

// liveImportAdoptReport is the report for a -adopt run (GitHub issue
// #2287): the ratification of what was adopted, the refused selections, and
// every marker write -approve would make, each tags only.
// liveImportStateReport is the text report for a run from a state: the
// ratification, and the plan the bar is judged on.
func liveImportStateReport(args *arguments.LiveImport, st *liveimport.StateRatification) views.LiveImportReport {
	rep := liveImportReport(args.StatePath, st.Ratification)
	rep.Bar = &views.LiveImportBar{
		Plan:    st.PlanView(),
		Holds:   st.BarHolds,
		Reason:  st.BarReason,
		Approve: args.Approve,
	}
	return rep
}

func liveImportAdoptReport(args *arguments.LiveImport, a *liveimport.AdoptRatification) views.LiveImportReport {
	rep := liveImportReport("", a.Ratification)
	ad := &views.LiveImportAdoption{
		AdoptPath:    args.AdoptPath,
		ScopeKey:     a.Index.ScopeKey,
		IndexVersion: a.Index.Version,
	}
	for _, r := range a.Refused {
		ad.Refused = append(ad.Refused, views.LiveImportAdoptRefusal{
			Node:     r.Node,
			As:       r.As,
			TypeName: r.TypeName,
			ImportID: r.ImportID,
			Reason:   r.Reason,
		})
	}
	for _, w := range a.MarkerWrites() {
		tags := make([]string, 0, len(w.Tags))
		for k, v := range w.Tags {
			tags = append(tags, k+"="+v)
		}
		sort.Strings(tags)
		ad.Writes = append(ad.Writes, views.LiveImportMarkerWrite{
			Addr:     w.Addr.String(),
			TypeName: w.TypeName,
			Node:     w.Node,
			ImportID: w.ImportID,
			Tags:     tags,
		})
	}
	rep.Adopt = ad
	return rep
}

func liveImportStampReport(rep *liveimport.StampReport) views.LiveImportStamped {
	out := views.LiveImportStamped{Estate: rep.Estate, IdentitiesRecorded: rep.IdentitiesRecorded}
	for _, o := range rep.Outcomes {
		out.Outcomes = append(out.Outcomes, views.LiveImportOutcome{
			Addr:     o.Addr.String(),
			TypeName: o.TypeName,
			Outcome:  string(o.Outcome),
			Detail:   o.Detail,
		})
	}
	return out
}

func (c *LiveImportCommand) Help() string {
	helpText := `
Usage: choudoufu [global options] live-import [-state=PATH] [-estate=NAME] [-json] [-approve]
       choudoufu [global options] live-import -adopt=PATH -index-store=DIR [-estate=NAME] [-approve]
       choudoufu [global options] live-import -ids=PATH [-estate=NAME] [-json] [-approve]
       choudoufu [global options] live-import -ids=PATH -imports-out=PATH [-json]
       choudoufu [global options] live-import -ids=PATH -read-variable=NAME
       choudoufu [global options] live-import -pairs-from=PATH [-pairs-from=PATH ...]
       choudoufu [global options] live-import -pair-out=PATH -index-store=DIR [-index-scope=SCOPE] [-estate=NAME] [-json]
       choudoufu [global options] live-import -pair-out=PATH -index-store=DIR -imports-out=PATH [-json]

  Migrates an existing, state-backed estate to live resource
  markers in bulk: reads a tfstate file (v4 format) once, read-only, verifies
  every root-module managed resource it names against the live system, and
  prints a ratification report. No tag is written on this run. With no
  -state, the state is the one the configuration's backend block names, read
  through that backend; a configuration with no backend block needs -state,
  -adopt or -ids. With no -estate, the estate is the one a live run of the
  configuration resolves; a configuration that resolves none needs -estate.

  Rerun with the same flags plus -approve to stamp this estate's
  ownership marker onto every resource the report showed as VERIFIED or
  DRIFTED. On AWS that marker is two tags, tofu-estate and tofu-address. On
  Kubernetes it is one label, tofu-estate, and the address in the
  choudoufu.intentius.io/tofu-address annotation. Every other status -
  MISSING, UNTAGGABLE, UNADMITTED_TYPE - is never stamped; the report says
  why for each one.

  DRIFTED means the live object answered and at least one attribute differs
  from what the state recorded; the report names each one. A DRIFTED
  resource is stamped like a VERIFIED one: the marker goes onto the object
  as it is now, the state's recorded values are not written back, and the
  next live-plan shows any difference between the configuration and the
  object. As for every resource, the write is refused if its plan would
  change anything besides tags.

  Every address in the state must be declared by the configuration in the
  working directory, expanded with its count, for_each and module
  instances. One that is not, or whose count or for_each cannot be expanded
  from configuration alone, is listed under UNDECLARED and nothing is
  written for it: a marker at an address no block declares is one the next
  plan acts on as undeclared, and the default policy for that is to
  destroy.

  The expansion uses the root variable values a plan in this directory
  would use: terraform.tfvars, *.auto.tfvars, TF_VAR_ variables, -var and
  -var-file, then each variable's default. A count or for_each that reads a
  resource attribute or a data source still cannot be expanded here.

  Before anything is written, the root is planned as if every resource
  -approve would stamp or record were in place, each as this run read it,
  refreshing nothing, with the same root variable values. The report prints
  that plan. The bar is the one -ids holds: no create, destroy or replace;
  in-place updates are listed and allowed. A declared instance the state
  does not hold, or holds as MISSING, plans as a create: either the state is
  incomplete, or the resource is not built yet, and then its block can be
  commented out until after -approve. A DRIFTED resource whose difference
  the configuration settles by replacing the object fails the bar. An
  UNDECLARED address is not in the planned state, so it is never a destroy.
  -approve runs the whole check again and writes nothing unless the bar
  holds. A bar that does not hold is in the report; the exit status is 0
  whenever the state was read and the check ran, and 2 when the bar held and
  a write failed (the report is complete).

  The state file is opened exactly once, at the start of the run, and is
  never opened again - not to write it, and not to read it a second time,
  whether or not -approve was given. Nothing about the file changes: it
  remains exactly as usable by ordinary state-backed OpenTofu after a stamp
  as it was before. A marker write is additive, not a migration the state
  file's own authority depends on, so there is no separate rollback step -
  the state file is simply still there, untouched, for as long as you keep
  using it.

  A resource's identity for verification comes entirely from what the state
  file already recorded - its own attributes and the provider's private data.
  The configuration is read for its providers and to check that each
  address is declared. Run this in the root the state belongs to, in a
  working directory "choudoufu init" has already prepared, alongside the
  same provider configuration the state was last applied with.

  Only resource types with a row in the live-markers admission table
  (live/LIMITATIONS.md) can be verified or stamped at all, and only those
  whose provider schema offers somewhere to write the marker can carry one:
  an AWS tags argument, a Kubernetes metadata.labels map, or the manifest a
  kubernetes_manifest holds, which is labelled by one merge patch against
  the API server. Every module is considered, root and child alike, and a
  stamped tofu-address carries the resource's full module path.

  An estate name may be up to 128 characters, but a Kubernetes label value
  is capped at 63 and has its own character rules. When the state holds any
  object whose marker is a label, a name that cannot be written as a label
  value is refused once, by the read-only run, rather than once per object
  at -approve.

  With -adopt, the run starts from an adoption file (adopt: v1) instead of
  a state file: an index version, named by scope key, version and digest,
  and the index nodes to adopt, each with the Terraform address to adopt it
  as and, where its listed type maps to more than one Terraform type, which
  one. The index only names each object. Every object is imported and read
  again through its provider, and that read decides: an object carrying
  another estate's marker, a plunge stack's or chant's is refused, and so
  is one whose tags can be set only at create (it would be replaced to mark
  it), a type that cannot be imported, and an ambiguous type the selection
  does not name. The report lists every marker write -approve would make,
  each a tags-only write.

  With -ids, the run adopts one root from a pairs file (pairs v1), for a
  root whose state cannot be read. Run it in the root, after "choudoufu
  init". The file is JSON Lines: a first line {"pairs":"v1"}, then one
  object per line with the resource's address, the id its provider imports
  it by and, optionally, where the pair came from:

    {"pairs":"v1"}
    {"address":"module.net.aws_vpc.main","id":"vpc-0abc","from":"log:ci.log:42"}
    {"address":"aws_s3_bucket.logs[\"eu\"]","id":"acme-logs-eu","from":"hand"}

  "from" is log:<file>:<line>, show-json:<file>, index:<node id> or hand.
  A file that names one address, or one object, twice is refused whole.

  A line may name its id by reference with "value_from" in place of "id",
  so a secret id stays out of the file:

    {"address":"random_password.signing","value_from":"holder","from":"hand"}
    {"address":"random_password.admin","value_from":"env:ADMIN_PASSWORD","from":"hand"}

  "holder" reads the generated value back out of the paired object that
  holds it, on every run. "env:NAME" reads the id from environment
  variable NAME of the run; a run with NAME unset or empty stops with an
  error that names NAME. Either id is resolved in memory: the report names
  var.import_<address> in its place, -imports-out writes the import block
  with that variable, and a TF_LOG setting refuses the pair. A line with
  "id" holds the id in the file itself, on disk.

  Every pair goes through a write gate. Its address must be declared by the
  configuration as expanded with the root variable values above, module
  instances and keys included; a count or for_each that cannot be expanded
  from configuration alone gives no write.
  The id is imported and read through the provider the block uses, and the
  object is refused on the same markers -adopt refuses on. A gone id is
  MISSING. The block's identity arguments, evaluated for that instance in its
  own module, are compared with what was read: the import id where the
  configuration gives one, and the identifying arguments (a VPC's cidr_block,
  a security group's name) where the type has them. A mismatch is refused
  with both values, and an argument that cannot be evaluated gives no write.
  A pair taken from a log or show -json output is refused for a type whose
  logged id is not proven to be its import id; pair it by hand.

  The root is then planned as if every pair that passed were marked,
  refreshing nothing, with the same root variable values. A declared
  instance no pair covers plans as a create. The bar is no create, destroy or
  replace; in-place updates are listed and allowed. The report lists every
  tag -approve would write: tofu-estate and tofu-address, tofu-address-2 to
  -4 when the address does not fit one tag, and tofu-slot for count members
  whose paired indices run from zero without a gap (otherwise the next plan
  adds it, and the report says so).

  A resource whose ownership lives in the record store (a record-backed type
  such as random_id, a type the configuration selects for markers "record",
  or an untaggable type with no identity the configuration gives) is listed
  as record-carried. When its pair passed every check above and the
  configuration has a record_store, the report lists the record -approve
  would write, with its store and key, and the root is planned with that
  record in place. A record-backed type's identity cannot be compared with
  configuration, and its entry says what was checked instead. A store that
  already holds a different record there refuses the pair, with both
  values; one that holds the same record is left as it is.

  -approve runs the whole gate again and writes the tags and records only
  when the bar holds. Refused pairs are listed, not fatal: the exit status is 0 whenever
  the file parsed and the gate ran, and 2 when the bar held and a write failed
  (the report is complete).

  A read-only run (-ids without -approve, or -pair-out) of a root that
  declares no estate runs under a name derived from its backend key or
  path, used only to label the report. It needs no estate.chdf.hcl and no
  record store. -approve needs a declared estate, and a record store for
  record-carried resources.

  With -imports-out, the run ends with stock import blocks instead of tags.
  It runs the same gate and writes PATH: one block
  import { to = <address>  id = "<id>" } for each pair that passed, in
  address order, with the pair's id, which is the id the gate imported by.
  A REFUSED or MISSING pair gets no block and is listed in the report, so no
  block names an address the configuration does not declare or an object
  the cloud does not have. A record-carried resource is imported like any
  other. The root is planned with every block's object in place and the
  report says whether that plan has a create, destroy or replace. Nothing is
  written to the cloud, no record store is opened, and -approve is refused.
  Then run init with a backend of your choice, plan (expect only imports),
  apply, and delete PATH.

  A root variable with no value (no default, and none from the files,
  TF_VAR_<name>, -var or -var-file) may still be held by the cloud, when
  every use of it is a resource argument set to exactly var.<name> or to
  [var.<name>], at the top of the resource or in its nested blocks, and
  each such resource is paired. A list of the variable alone reads the one
  element of the live list or set; a nested block held as several
  instances reads their value when they all hold the same one, and the
  value converts to the variable's declared type. The -ids report (-json) lists those reads under
  live_values: the variable, the address, the argument, and "returned" when
  the read gave the argument a value or "empty" when it did not. The value
  is never in the report. -read-variable=NAME reads only those objects and
  prints one JSON document on stdout, {variable, address, attribute,
  value}, and nothing else; it writes no file, tag or record, needs no
  estate file or record store, and refuses to run while a TF_LOG setting is
  on. When the read gives nothing or no one value, or the variable is not
  one it can read, the document has error in place of value, with the
  reason, and the exit status is 1.

  A generated value (a resource with no cloud object, such as a random
  password or id) is read back out of the paired argument that holds it:
  the argument set to it alone, or to known text around it, at the top of
  the resource, in its nested blocks, or as an entry of a map or element of
  a list built in place there (data = { key = random_password.p.result }).
  A value passed through a function (base64encode and the like) is not
  read back. The report lists each under recovered: the address, found_in
  (the paired address and the argument's path, such as data["key"]), and
  import_id, or error when none was found. -imports-out
  writes its import block. A secret's id is never in the report or the
  file: its block reads var.import_<address>, which the file declares,
  import_id_variable names, live_values lists, and -read-variable prints.
  Arguments the import cannot carry (special = false) are taken from the
  configuration when the value shows them, so the plan keeps the value.

  With -pairs-from, the run reads CI log text (Refreshing state... [id=...],
  Creation complete ... [id=...] and Modifications complete ... [id=...]
  lines), show -json output or an old state file (format version 4, its
  addresses and id attributes only, each line from state:<file>), and
  prints the pairs it finds as a pairs v1 file on stdout for review. Only addresses this root's configuration
  declares are printed, expanded with the root variable values above. An
  address a log names with two or more ids (two deployments, or a replace)
  is not printed. What was left out is counted on stderr. It writes nothing
  else.

  With -pair-out, the run pairs this root's declared instances (expanded with
  the root variable values above) with the objects one local index version
  lists, and writes the pairs as a pairs v1 file at PATH. The version is the
  newest in -index-store listing the account this root's credentials resolve
  to; a listing of another account is refused. An instance pairs when its
  import id renders from configuration and one listed object gives that id,
  when its identifying arguments (a VPC's cidr_block, a security group's
  name) match one listed object, or when its id is built from parents that
  paired. Tags alone never pair: their one object is listed under
  needs_confirmation with the line that pairs it. One to one or nothing:
  two candidates, or one object two instances could claim, pair nothing,
  and the report lists each candidate with the line that would settle it
  by hand. An object whose markers name another
  owner is never paired; one already marked for this estate at the address
  is reported as owned. A re-run rewrites only the lines it wrote before
  ("from":"index:...") and keeps every log and hand line as written,
  reporting a disagreement as a conflict. A line from an old state file
  ("from":"state:...") is evidence: it pairs an instance the listing and
  configuration leave open, once the provider's read of its id finds the
  object, and is otherwise reported under overruled with why. The report is printed (as JSON
  with -json) and written to PATH.report.json. Nothing is written to the
  cloud; the run reads the caller identity and, for a type whose import id
  needs it, an object's Cloud Control model. Check the file with -ids.

  With -pair-out and -imports-out together, the run pairs and writes the
  pairs file and its report, then does what -ids=PATH -imports-out=PATH
  does with the file it wrote. Under -json the one document is the pairing
  report with the -ids report under imports_out.

Options:

  -state=path             The tfstate file to read. Defaults to the state
                          the configuration's backend block names, read
                          through that backend. A configuration with no
                          backend block names -state, -adopt or -ids.

  -adopt=path             An adoption file (adopt: v1) to adopt indexed
                          objects from, in place of -state.

  -ids=path               A pairs file (pairs v1) to adopt one root from,
                          in place of -state.

  -json                   Print the report as one JSON document on
                          stdout: a -state run's (or one from the
                          backend's state), a -ids run's or a -pair-out
                          run's. Not with -adopt.

  -imports-out=path       With -ids or -pair-out, write a stock import
                          block for each pair the gate passed to this
                          file, and no tag or record. Not with -approve.

  -classify-plan=path     Classify the updates of a saved plan, given as the
                          show -json output of the plan file, run in the
                          root it was made in. Prints one JSON document
                          (live-import-classify/v1) whose plan object is the
                          -ids report's: updates, quiet_updates (made
                          with no provider call), no_value_change_updates
                          (the provider's update runs and every value a
                          read shows stays as it is), writing_updates and
                          computed_unknown_updates.
                          Reads each update's object through its provider
                          for the unread-argument proof; writes nothing.
                          unread_replace_paths lists each replace of an
                          imported or managed object with the arguments
                          that force it. A proven argument is one the
                          provider keeps in state alone, so the value
                          before the replace is the provider's own; the
                          live value there is one no read observes, and it
                          may equal the code or differ from it. A path
                          whose planned value is known only after the
                          apply names the planned creates and replaces its
                          expression refers to under follows_from. The -ids
                          report's plan lists the same for its own plan.
                          -classify-plan=- reads the JSON from stdin.

  -read-variable=name     With -ids, print the value the live objects hold
                          for a root variable that has no value, as one
                          JSON document on stdout. Writes nothing. Not
                          with -approve or -imports-out.

  -pairs-from=path        Print pairs v1 lines read from CI log text,
                          show -json output or an old state file, and do
                          nothing else. Repeatable.

  -pair-out=path          Pair this root's declared instances with the
                          newest listing of its account in -index-store,
                          and write the pairs file here and the report to
                          path.report.json.

  -index-store=dir        With -adopt or -pair-out, the index store
                          directory, the one that holds index/: a version
                          is read from <dir>/index/<scopeKey>/<version>.
                          behold index writes under
                          ~/.local/share/behold/index, so the store is
                          ~/.local/share/behold. Required with -adopt and
                          -pair-out.

  -index-scope=scope      With -pair-out, the listing to pair with, as
                          <substrate>/<scope id>[/<scope digest>]:
                          kubernetes/<cluster> pairs with the newest
                          listing of that cluster, and a digest pins one
                          of its scopes. Every provider configuration of
                          that family is taken to reach that scope.
                          Defaults to the account the root's aws
                          credentials resolve to.

  -estate=name            The estate this run verifies against and, with
                          -approve, stamps. Defaults to the estate a live
                          run of this configuration resolves, and is
                          needed only when nothing resolves one. As on
                          plan and apply, a configuration that declares its
                          estate keeps it, and a different name is
                          refused; a root that declares none runs under
                          the name given.

  -approve                Stamp every VERIFIED or DRIFTED resource from the
                          ratification report that is not listed under
                          UNDECLARED, when the root's plan holds the bar.
                          Without it, the report prints and nothing is
                          written.

  -var 'foo=bar'          Set a root variable, as plan does. Repeatable.

  -var-file=filename      Read root variable values from a file, as plan
                          does. Repeatable.

  -parallelism=n          Limit the number of resources stamped at once.
                          Defaults to 10, the same default an apply of this
                          configuration already runs at, over the same kind
                          of work: one provider plan+apply round trip per
                          resource. Lower it if the account's tagging APIs
                          or the cluster's API server push back. No effect
                          without -approve.

  -progress-json          With -approve, write one JSON line to stderr for
                          each resource as its marker write returns, in the
                          order the writes return: {at, estate_from,
                          estate_to, address, live_id, outcome, reason}.
                          outcome is stamped, refused or skipped, and
                          estate_from is empty, since the source is a state
                          file. When the bar holds, every resource in the
                          report gets a line, the ones never stamped
                          included; when it does not, nothing is written
                          and there are no lines. No effect without
                          -approve. Stdout is unchanged.

  -no-color               If specified, output won't contain any color.

  -compact-warnings       Show warnings in a more compact form.
`
	return strings.TrimSpace(helpText)
}

func (c *LiveImportCommand) Synopsis() string {
	return "Migrate a state-backed estate to live resource markers in bulk"
}

// liveImportStateFromBackend reads the old state through the configuration's
// backend block, once, read-only (GitHub issue #2293): the ignored one under
// a live block, or the active one on a root not yet converted. where names
// it for the report in place of a -state path.
//
// It takes no lock. The read is the same one "state pull" makes, and a
// migration that waited on someone else's lock, or held one, would be a
// second writer's behaviour in a command that never writes state.
func liveImportStateFromBackend(ctx context.Context, config *configs.Config, enc encryption.Encryption) (*states.State, string, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	var be *configs.Backend
	if config != nil && config.Module != nil {
		be = config.Module.IgnoredBackend
		if be == nil {
			be = config.Module.Backend
		}
	}
	if be == nil {
		return nil, "", diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"No state file named",
			"live-import reads an existing state once, read-only, and this configuration has no backend block to read it from. Pass -state=<path> naming a tfstate file, -adopt=<path> naming an adoption file, or -ids=<path> naming a pairs file.",
		))
	}
	where := fmt.Sprintf("backend %q at %s", be.Type, configs.RangeFileLine(be.DeclRange))
	fail := func(detail string) (*states.State, string, tfdiags.Diagnostics) {
		return nil, "", diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"Cannot read the state from the backend",
			fmt.Sprintf("live-import read no -state, so it reads the state %s names. %s Pass -state=<path> with a file from \"state pull\" instead.", where, detail),
		))
	}
	if be.Type == "local" {
		path, ok := configs.BackendLiteral(be, "path")
		if !ok || path == "" {
			path = "terraform.tfstate"
		}
		stateFile, err := getStateFromPath(path, enc)
		if err != nil {
			return fail(err.Error())
		}
		if stateFile == nil || stateFile.State == nil {
			return fail(path + " carries no state.")
		}
		return stateFile.State, path, diags
	}
	b, problem := configureBlockBackend(ctx, be, config.Module.StaticEvaluator, enc.State())
	if problem != "" {
		return fail(problem)
	}
	stateFile, err := getStateFromBackend(ctx, b, currentWorkspaceName())
	if err != nil {
		return fail(err.Error())
	}
	if stateFile == nil || stateFile.State == nil {
		return fail("It holds no state, so there is nothing to ratify.")
	}
	return stateFile.State, where, diags
}
