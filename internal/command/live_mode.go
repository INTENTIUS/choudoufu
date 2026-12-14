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
	"path/filepath"
	"sort"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/backend"
	backendLocal "github.com/intentius/choudoufu/internal/backend/local"
	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/command/clistate"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/command/workdir"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/encryption"
	"github.com/intentius/choudoufu/internal/live/cone"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/live/foreign"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/lint"
	"github.com/intentius/choudoufu/internal/live/policy"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/live/retry"
	"github.com/intentius/choudoufu/internal/live/strict"
	"github.com/intentius/choudoufu/internal/live/untag"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plugins"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/states/statefile"
	"github.com/intentius/choudoufu/internal/states/statemgr"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
	"github.com/intentius/choudoufu/pkg/azsweep"
	"github.com/intentius/choudoufu/pkg/kubesweep"
	"github.com/intentius/choudoufu/pkg/staterecord"
)

// This file turns plain "choudoufu plan" and plain "choudoufu apply" into live mode when the
// configuration says so, and leaves both of them exactly as they were when it
// does not.
//
// The activation is a configuration block and never a flag. See
// [configs.Live] for why. The consequence for the code here is that
// every entry point has to answer "is this a live-mode configuration" before
// it does anything else with state, which is what liveSettings is for.
//
// # The seam
//
// A live run is an ordinary local run with two things replaced, both
// through [backendLocal.LiveRun]:
//
//   - the state manager, replaced with [projection.Manager], which persists
//     nothing and locks nothing;
//   - the prior state, replaced with a projection built by reading the live
//     system, supplied by [liveRunner.PriorState] at the one moment the
//     configuration and the OpenTofu context both exist and nothing has been
//     planned yet.
//
// Everything else - the plan renderer, the approval prompt, the apply hooks
// and progress counts, interrupt handling, the resource-count summary - is
// stock, because a live run differs from an ordinary one only in where
// prior state comes from and where the result goes (nowhere).
//
// # The provider double-launch
//
// P1.4 hoped a projection state manager would let the run start one set of
// provider plugin processes instead of two. It does not, and the reason is
// structural rather than an unfinished piece of wiring. [statemgr.Full] has
// no access to configuration or to providers, so it cannot build a
// projection; and wherever the projection is built, it must be complete
// before [tofu.Context.Plan] is called, while the plan's own provider
// instances are created by provider nodes during the graph walk that Plan
// starts. There is no seam today for handing tofu.Context an already
// configured provider instance, so the projection's providers are a separate
// set, started before the walk and closed before it begins. Sharing them
// would mean a change to how tofu.Context obtains providers, which is a
// deeper refactor than this task, and it is not contorted into place here.
// What the seam does buy is the schema cache: the projection uses the same
// [plugins.Library] the plan will use, so the provider schemas are fetched
// once.

// liveSettings reads the "live" block from the root module, or nil
// if this is an ordinary configuration.
//
// Loading is the same selective load that finds the backend block, so this
// costs no more than the backend lookup every command already does, and a
// configuration with a backend block alongside a live block fails here
// - in the decoder - rather than later.
//
// tolerateLoadErrors is for callers that have another source of
// configuration, namely an apply given a saved plan file: for those, a
// working directory that will not load is not evidence about live mode
// and is not this function's error to report.
func (m *Meta) liveSettings(ctx context.Context, tolerateLoadErrors bool) (*configs.Live, tfdiags.Diagnostics) {
	mod, diags := m.loadSingleModule(ctx, ".", configs.SelectiveLoadBackend)
	if diags.HasErrors() {
		if tolerateLoadErrors {
			return nil, nil
		}
		return nil, diags
	}
	if mod == nil {
		return nil, nil
	}
	// Warnings are dropped rather than returned, matching loadBackendConfig:
	// the full configuration load inside the operation raises them again, and
	// reporting them twice is worse than reporting them late.
	if mod.Live != nil {
		return mod.Live, nil
	}
	return m.composedSettings(ctx), nil
}

// liveBegin prepares a plan or apply operation to run in live mode, and
// is called only when the configuration has a live block.
//
// It refuses everything live mode v0 cannot honor (see
// liveRejections), replaces the operation's state manager and prior
// state through the backend's seam, and makes the state lock a no-op at the
// CLI layer as well as at the manager - two independent reasons no lock file
// can appear, because one of them being wrong should not be enough.
func liveBegin(
	be backend.Enhanced,
	opReq *backend.Operation,
	settings *configs.Live,
	view *views.View,
	adoptionOnly bool,
	filter arguments.ReportFilter,
	estateOutputs *liveEstateOutputs,
	rejections tfdiags.Diagnostics,
) tfdiags.Diagnostics {
	if settings.IsComposed() {
		return liveBeginComposed(be, opReq, settings, view, adoptionOnly, filter, estateOutputs, rejections)
	}
	diags := rejections

	if settings.EstateSet && !discovery.ValidEstateName(settings.Estate) {
		// Configuration content is at fault, so the diagnostic carries the
		// range of the argument that named the estate rather than being
		// sourceless; the environment-versus-content split is the one
		// meta_backend.go follows.
		diags = diags.Append(&hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Invalid estate name",
			Detail:   fmt.Sprintf("The live block names estate %q, which does not match the tofu-estate marker grammar in live/MARKERS.md: a lowercase letter followed by lowercase letters, digits or hyphens, at most 128 characters.", settings.Estate),
			Subject:  settings.EstateRange.Ptr(),
		})
	}

	// GitHub issue #2221: a non-default workspace is accepted and ignored.
	// The run goes on exactly as the default workspace's would, so the
	// operation's workspace is reset here; the name is kept for the warning
	// and the shared-estate check in PriorState, where the estate is settled.
	runWorkspace := ignoreLiveWorkspace(opReq)

	local, ok := be.(*backendLocal.Local)
	if !ok || local.ContextOpts == nil {
		// The live block is the half of this conflict that lives in the
		// configuration, so it is the half the diagnostic can point at.
		diags = diags.Append(&hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Live resource markers require local operations",
			Detail:   "The live block puts this configuration under live resource markers, which run plan and apply in this process against a projection of the live system. The backend selected for this run performs its operations elsewhere, out of the live block's reach.",
			Subject:  settings.DeclRange.Ptr(),
		})
	}

	if diags.HasErrors() {
		return diags
	}

	// The manager's optional side effects: guided discovery's hint (issue
	// #109) is enabled later, in PriorState, once the estate name is settled
	// and the live block's record store (its carrier) is open.
	mgr := projection.NewManager()

	// Issue #685: the state cache. It used to be off unless
	// CHOUDOUFU_STATE_CACHE named a path, pending a maintainer decision;
	// that decision is now on record (maintainer, 2026-08-30, recorded on
	// #685 and pinned by live/stale_state_ruling_test.go): the state file
	// is a cache, never consulted for ownership, live wins any
	// disagreement, and losing it costs a slower run and nothing else. So
	// the cache is on by default, at a path under the data dir every
	// OpenTofu gitignore already covers, and the env var becomes the
	// override - see stateCachePath for the full contract.
	//
	// GitHub issue #1375: under strict { secrets = "refuse" } the file is not
	// written. It is a stock state file, unencrypted, holding every sensitive
	// attribute and output, and an operator who set "refuse" has been told the
	// tool keeps no secret material.
	secretsSetting := identity.SecretsFor(&configs.Config{Module: &configs.Module{Live: settings}})
	cachePath, cacheOffForSecrets := stateCachePathFor(secretsSetting)
	if cachePath != "" {
		mgr.EnableStateCache(cachePath)
		log.Printf("[DEBUG] live: state cache enabled at %s", cachePath)
	}
	if cacheOffForSecrets {
		log.Printf("[INFO] live: strict { secrets = %q } is set, so no state cache is written or read; set %s to a path to keep one on purpose", secretsSetting, EnvStateCache)
		diags = diags.Append(stateCacheOffForSecretsDiags(secretsSetting))
	}

	// Issue #732's estate-level toggle, resolved before the runner
	// captures its read flags. "full" makes every plan pay every read:
	// -refresh=false stops serving anything, and the log line below says
	// so once rather than leaving a flag user to wonder why nothing hit.
	readsSelective := readsPolicyFor(settings.Reads) != "full"
	if !readsSelective && !opReq.PlanRefresh {
		log.Printf("[INFO] live: reads=\"full\" is set for this estate, so -refresh=false serves nothing from the state cache on this run")
	}

	runner := &liveRunner{
		settings: settings,
		// Issue #712: -refresh=false is the only door to cache-served
		// reads; a default plan or apply (PlanRefresh true) reads every
		// instance, so drift is always visible.
		cacheServesReads: !opReq.PlanRefresh && readsSelective,
		// #692 increment 3: -refresh=false keeps the full sweep whatever the
		// reads policy, so a reads="selective" run and a reads="full" run
		// discover identically and only their SERVING differs - which is
		// what unchanged-is-free's "the toggle prices the plan, never
		// changes it" requires. Keyed on the refresh flag, not on
		// cacheServesReads (which also folds in the reads policy).
		refreshFalse:  !opReq.PlanRefresh,
		envelopeVouch: !opReq.PlanRefresh && readsSelective && opReq.Type == backend.OperationTypePlan,
		workspace:     runWorkspace,
		applying:      opReq.Type == backend.OperationTypeApply,
		lib:           local.ContextOpts.Plugins,
		mgr:           mgr,
		// GitHub issue #587: the one place the adoption-only mode picks a
		// different renderer. Both implement the same interface and the
		// pipeline calls the same methods either way, so nothing below
		// this line knows which mode it is in.
		view:         livePlanView(view, adoptionOnly, filter),
		setupView:    view,
		filter:       filter,
		adoptionOnly: adoptionOnly,
		// GitHub issue #352. The operation carries the run's -target and
		// -exclude addresses; PriorState is where they turn into a scope,
		// because that is where the core context that can answer what the
		// plan graph keeps is finally in hand.
		targets:  opReq.Targets,
		excludes: opReq.Excludes,
		// GitHub issue #1371: filled in by PriorState once the record store
		// is open, and read by terraform_estate_outputs during the walk.
		estateOutputs: estateOutputs,
	}
	if testLiveRunner != nil {
		testLiveRunner(runner)
	}
	local.LiveRun = runner

	// GitHub issue #388's plan-node seam, behind its migration flag (see
	// [nodeResolveEnabled]). The resolver is constructed HERE, empty, and
	// handed to ContextOpts before tofu.NewContext is ever called - the
	// only point in the whole call chain where that field can still be
	// set (backend_local.go's localRunDirect takes a *copy* of
	// local.ContextOpts before calling NewContext, so this write has to
	// land before that copy is taken, and PriorState - the step that
	// actually knows the record store and the marker sweep's index - does
	// not run until well after NewContext has returned). runner.resolver
	// is populated a few steps later, at the end of PriorState, once both
	// of those exist; managedResourceExecute never calls into it before
	// then, because Plan()'s own graph walk is later still. When the flag
	// is off (CHOUDOUFU_NODE_RESOLVE=0, the opt-out since the 2026-08-25
	// default flip), ContextOpts.ResourceIdentityResolver is never touched
	// and stays nil, which is the scaffold's own proven nil contract
	// (TestContext2Plan_resourceIdentityResolverNilContract) - an estate
	// run with the opt-out is unaffected byte for byte by anything this
	// seam does.
	//
	// ConfigValueAdjuster rides the same object - GitHub issue #388's stamp
	// half, [projection.NodeResolver.AdjustConfigValue] - for the reason
	// that method's own doc comment gives: one resolver serves both
	// tofu.ResourceIdentityResolver and tofu.ConfigValueAdjuster so the two
	// seams can never read a different estate name or a different
	// markers-record selection from each other.
	//
	// It does NOT ride the same flag, as of GitHub issue #644. Until then,
	// CHOUDOUFU_NODE_RESOLVE=0 selected the static identity path AND the
	// HCL-rewriting stamp in internal/live/stamp, so an opted-out run still
	// had a marker writer. #644 deleted that engine. Leaving the adjuster
	// behind the flag would therefore have made the opt-out a run that
	// writes NO ownership markers at all - every created resource
	// unmarked, silently, which is the failure HANDOFF's safety rule is
	// about pointed at the write side. So the marker writer is now
	// unconditional and the flag governs only what it always named:
	// whether identity RESOLUTION goes through the node
	// ([nodeResolveEnabled], and runner.nodeResolve below).
	//
	// Populating the resolver unconditionally is safe for the same reason:
	// the fields the identity path reads (RecordStore, MarkerIndex,
	// NoSourceCreate, Unowned) are only ever read from
	// ResolveResourceIdentity, which an opted-out run never installs.
	runner.resolver = &projection.NodeResolver{}
	local.ContextOpts.ConfigValueAdjuster = runner.resolver
	if nodeResolveEnabled() {
		runner.nodeResolve = true
		local.ContextOpts.ResourceIdentityResolver = runner.resolver
	}

	// The manager's Lock is already a no-op, so this is redundant on purpose.
	// It also spares the operator the "Acquiring state lock" message for a
	// lock that does not exist.
	opReq.StateLocker = clistate.NewNoopLocker()

	return diags
}

// nodeResolveEnabled reports whether GitHub issue #388's plan-node seam
// (the foundation-order ruling (#388), ruling 3) routes identity
// resolution through the node - internal/live/projection.NodeResolver,
// installed as the run's tofu.ResourceIdentityResolver - instead of the
// pre-walk static path.
//
// Default ON since 2026-08-25 (GitHub issue #388's comment thread carries
// the measurement): two flag-on sweeps compared all 26 protocol-speaking
// estates flag-on against flag-off, and the alb-flagon follow-up resolved
// the one estate that had genuinely differed. Every estate is now either
// byte-identical between the two paths, or - corpus-alb-complete - clears
// more stages flag-on than flag-off with nothing that regressed. Nothing
// about that measurement retires the static path: HANDOFF.md foundation
// item 3's own "Done when" is the gauntlet holding with the node path on
// AND the static path off, TestIdentityGolden re-pinned against the node
// path, and the refusal registry smaller by the retired stage, none of
// which has happened. This flip only changes which path an operator gets
// with nothing set in the environment; CHOUDOUFU_NODE_RESOLVE=0 is the
// opt-out, and it selects the static identity evaluator. Since GitHub
// issue #644 it selects nothing else: the HCL-rewriting stamp it once also
// chose is deleted, and the node-path marker writer (the run's
// ConfigValueAdjuster, installed unconditionally above) runs either way.
// Any other value, including "1" (the flag's old
// spelling from when it defaulted off, kept working so nobody's existing
// override silently changes meaning) and unset, resolves to the node path.
// Read once per liveBegin so a single CLI invocation cannot see the
// flag change mid-run.
//
// It is an environment variable and not a live-block toggle for the same
// reason [Live] itself is a configuration block and everything else here is
// not: this one is not a property of an estate's configuration, reviewed
// and checked in with it, but a property of the BUILD an operator is
// running - "does this binary's engine resolve identity the new way yet" -
// which is a fact about migration progress, not about ownership. Every
// toggle that IS a property of an estate (marker_repair, secrets,
// no_source_create) stays in the live block's strict { } schema exactly as
// #365 defines it.
func nodeResolveEnabled() bool {
	return os.Getenv("CHOUDOUFU_NODE_RESOLVE") != "0"
}

// nodeResolverUnownedSet builds a [projection.NodeResolver.Unowned] set from
// a completed projection's own [projection.Result.Unowned] list, keyed by
// [addrs.AbsResourceInstance.String] - the shared helper both
// liveBegin (live_mode.go) and LivePlanCommand's "-estate" form
// (live_plan.go) call once projResult exists, at the two population sites
// that field's own doc comment points to.
func nodeResolverUnownedSet(unowned []projection.Unowned) map[string]bool {
	if len(unowned) == 0 {
		return nil
	}
	out := make(map[string]bool, len(unowned))
	for _, u := range unowned {
		out[u.Addr.String()] = true
	}
	return out
}

// nodeResolverUntagMap builds a [projection.NodeResolver.PolicyUntag] map
// from a completed projection's own [projection.Result.Policy] outcomes,
// keyed by [addrs.AbsResourceInstance.String] - the shared helper both
// liveBegin (live_mode.go) and LivePlanCommand's "-estate" form
// (live_plan.go) call once projResult exists, mirroring
// [nodeResolverUnownedSet] immediately above.
//
// Every outcome in the list already reached checkOwnership's declared,
// tagged branch (ownership.go), so a policy.Untag verb here is always
// GitHub issue #67's declared_tagged = "untag" - the quadrant #949 ports -
// never the undeclared_tagged reading the same verb carries for a sweep
// orphan, which reaches the live system through
// internal/command's liveUntagTargets/AfterApply instead and was never
// something a resource block's own configuration could stamp in the first
// place. tagKey is the single key the run's policy names for every governed
// instance - [policy.Policy.TagKey], resolved once by
// [livePolicyTagKey] - not a per-outcome value, because one Policy has
// exactly one TagKey for the whole run.
func nodeResolverUntagMap(outcomes []projection.PolicyOutcome, tagKey string) map[string]string {
	if len(outcomes) == 0 || tagKey == "" {
		return nil
	}
	var out map[string]string
	for _, o := range outcomes {
		if o.Verb != policy.Untag {
			continue
		}
		if out == nil {
			out = make(map[string]string, len(outcomes))
		}
		out[o.Addr.String()] = tagKey
	}
	return out
}

// testLiveRunner, when set, is handed every runner as it is built. It
// exists so that a test can assert about the state manager afterwards - in
// particular that PersistState was called and still wrote nothing, which is
// the half of the no-persistence proof that walking the filesystem cannot
// make. Nil in every real run.
var testLiveRunner func(*liveRunner)

// liveSurface names which of the fork's two live-markers entry points is
// asking [liveRejections] for its refusals.
//
// There are two because there are two PIPELINES, not two judgements. A
// configuration carrying a live block runs the ordinary plan/apply command,
// which hands a backend.Operation to the local backend; [liveBegin]
// swaps the state manager underneath it and the operation's own PlanMode is
// what reaches tofu.Context.Plan. "choudoufu live-plan -estate=name" has no
// such operation: [LivePlanCommand.livePlan] assembles the pipeline in
// process and calls tofu.Context.Plan itself. Everything either surface
// refuses, it refuses for the same reason - and the one clause below that
// reads this value says exactly why it is the exception.
type liveSurface int

// stateCachePathFor resolves where this run's state cache lives.
//
// The default is choudoufu-cache.tfstate under the working directory's data
// dir (.terraform, or TF_DATA_DIR when set): a derived, disposable file in
// the directory every OpenTofu gitignore already ignores, per the ruling
// recorded on issue #685. CHOUDOUFU_STATE_CACHE overrides the path, and the
// literal value "off" disables persistence entirely - for a run that must
// leave no file behind, such as an audit from a read-only working copy.
//
// Ruled on issue #1170 (maintainer, 2026-09-26): the cache stays local, by
// ruling rather than by default. It is disposable, it belongs to one
// working copy, and it is never consulted for ownership (#685); a shared
// cache would make a thing the ruling calls disposable look durable and
// shared, which is a different feature with its own name, not something
// this path grows into. Records - what an estate must remember beyond what
// a marker can hold - are what record_store is for; the cache is not a
// second, smaller record store.
//
// The estate's secrets setting is taken into account. offForSecrets is true
// only when the cache is off BECAUSE of the secrets setting, so the caller
// can say so; an operator who set CHOUDOUFU_STATE_CACHE=off already knows.
//
// Maintainer's ruling on GitHub issue #1375, 2026-09-19: "refuse" also turns
// the cache off, as if CHOUDOUFU_STATE_CACHE=off. The cache is a stock state
// file written unencrypted, so it holds every sensitive attribute and every
// sensitive root output in clear on each machine that applies, and "refuse"
// is an operator saying the tool keeps no secret material. Naming a path in
// CHOUDOUFU_STATE_CACHE is still honoured under "refuse": that is a person
// asking for the file on purpose, and it is what keeps the cache-as-the-exit
// route (copy it to terraform.tfstate and leave) open for such an estate.
//
// GitHub issue #1515's ruling 4, 2026-09-22, puts "ssm" on the same side,
// and strict.NoStateCache is the predicate that says which settings those
// are. The reasoning is the ruling's own: moving the values out of the
// bucket and into Parameter Store under a customer managed key, while the
// same values carried on landing in clear in the working directory of every
// laptop and runner that applied, would buy a key policy on the copy nobody
// was worried about.
func stateCachePathFor(secrets strict.Secrets) (path string, offForSecrets bool) {
	switch v := os.Getenv(EnvStateCache); v {
	case "":
		if strict.NoStateCache(secrets) {
			return "", true
		}
		return defaultStateCachePath(), false
	case "off":
		return "", false
	default:
		return v, false
	}
}

func defaultStateCachePath() string {
	return filepath.Join(workdir.ProcessDataDir(), "choudoufu-cache.tfstate")
}

// stateCacheOffForSecretsDiags is what a run under a no-cache secrets
// setting - "refuse" or "ssm", see [strict.NoStateCache] - owes the operator
// about the cache: nothing, unless a cache file from before the setting is
// still on disk. Turning the cache off stops the next write. It does nothing
// about a file an earlier run left, which still holds what it held, and the
// run is the only thing that knows both facts. It is not deleted: the file is
// the operator's, and it is also the way out to stock.
func stateCacheOffForSecretsDiags(secrets strict.Secrets) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics
	leftover := defaultStateCachePath()
	if _, err := os.Stat(leftover); err != nil {
		return diags
	}
	return diags.Append(tfdiags.Sourceless(tfdiags.Warning,
		"An earlier state cache is still on disk",
		fmt.Sprintf("The live block sets strict { secrets = %q }, so this run writes no state cache and reads none. The file %s was written by an earlier run. It is a stock state file, unencrypted, and it holds every sensitive attribute and output that run saw, in clear. Delete it, or move it somewhere built to hold it. To keep a state cache on purpose under this setting, name a path in %s.", secrets, leftover, EnvStateCache),
	))
}

// loadStateCache reads the cache stateCachePath resolves, or returns nil.
//
// Every failure path returns nil and logs: no file yet (the ordinary state
// before the first apply), an unreadable file, a file that is not a statefile.
// None of them can fail the run, because the projection reads live for
// anything the cache does not answer, and because a cache that could fail a
// plan would be a record rather than a cache.
//
// Under strict { secrets = "refuse" } there is no path to read from either
// (#1375): a run that writes no cache must not quietly go on serving reads
// out of one an earlier run left behind.
func loadStateCache(secrets strict.Secrets) *states.State {
	path, _ := stateCachePathFor(secrets)
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		log.Printf("[DEBUG] live: no state cache at %s (%s); the projection will read live", path, err)
		return nil
	}
	defer f.Close()
	sf, err := statefile.Read(f, encryption.StateEncryptionDisabled())
	if err != nil || sf == nil || sf.State == nil {
		log.Printf("[WARN] live: the state cache at %s could not be read (%v); the projection will read live", path, err)
		return nil
	}
	log.Printf("[DEBUG] live: loaded the state cache from %s", path)
	return sf.State
}

// EnvStateCache names a path where a live-block run writes its state
// snapshot as an ordinary statefile, for the next run to start from. Empty or
// unset writes none, which is the behaviour every release up to and including
// v0.5.0 had. Issue #685.
const EnvStateCache = "CHOUDOUFU_STATE_CACHE"

const (
	// surfaceLiveBlock is plain "choudoufu plan" and "choudoufu apply" over a
	// configuration carrying a live block. This is the surface the product
	// promise is written against: an existing configuration, run with the
	// commands its operators already run.
	surfaceLiveBlock liveSurface = iota

	// surfaceEstateFlag is LivePlanCommand.livePlan's own pipeline: the
	// planner called directly, with no operation, no backend and no plan
	// file. It is named for the shape that has always reached it -
	// "choudoufu live-plan -estate=name" over a configuration with no live
	// block, the preview form, which can plan an estate but cannot apply
	// one, since plain apply in such a directory is an ordinary
	// state-backed apply - and its -out clause below is still written for
	// that shape.
	//
	// GitHub issue #894 gave the same pipeline a second caller: "-json"
	// over a configuration that DOES name its own estate, where the
	// estate name comes from the live block or the estate.chdf.hcl
	// sidecar instead of the flag. The surface is the same because what
	// the pipeline can honour is the same - the estate name's source
	// changes nothing about it - and LivePlanCommand.Execute answers -out and
	// -destroy on that route before this function ever sees them, so
	// neither of the two clauses below that explain themselves by "this
	// configuration has no live block" can be reached with a live block
	// in hand. Everything else here is worded without reference to either
	// shape and applies unchanged.
	//
	// A live-block run that is NOT asking for the document still delegates
	// to PlanCommand and gets surfaceLiveBlock's answers, because there
	// live-plan simply is that command (see LivePlanCommand.Execute's alias).
	surfaceEstateFlag
)

// liveRejections lists the options a live-markers run cannot honor, in
// the shared vocabulary of the plan and apply flag sets. Everything here is
// refused with an explanation rather than accepted and quietly ignored.
//
// It is the fork's ONE list. It used to be two - this function for plan and
// apply, livePlanRejectUnsupported for live-plan - and the two had already
// drifted apart on -destroy, which #320 lifted from one and not the other
// (GitHub issue #619). That is the shape markers.Taggable's three copies had
// before every caller was made to delegate to one definition, and it is why
// the surface is a parameter here rather than a second function: a divergence
// has to be written down as a clause that names its reason, where
// TestLiveRejections_surfacesAgree can see it.
//
// planOut and planFile were the two the fork thought hardest about, and both
// are now admitted under a live block - GitHub issue #878, ruled 2026-09-05.
// The old reasoning refused them because a saved plan file records the state
// snapshot the plan was made against, and acting on that record would be
// acting on how the world was rather than how it is. That reasoning is kept
// and the conclusion is not: a live-markers "apply <planfile>" reads the live
// system and plans against it exactly as a bare apply does, and the file is
// compared against the result rather than executed. See
// internal/command/live_approval.go and internal/live/approval. So there is
// no clause here for planFile at all, and -out is refused on ONE surface:
// live-plan's "-estate" form, where plain apply in the same directory is an
// ordinary state-backed command and the file it wrote would be applied by
// something that has never heard of the estate.
func liveRejections(surface liveSurface, op *arguments.Operation, state *arguments.State, viewOpts *arguments.View, planOut, generateConfigOut, planFile string) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics

	reject := func(summary, detail string) {
		diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, summary, detail))
	}

	switch {
	// GitHub issue #788 gave LivePlanCommand.livePlan's pipeline a JSON
	// document (bound, omissions, unowned - [views.LivePlanDocument]),
	// built and printed by that function itself once this function lets
	// -json through. surfaceLiveBlock is still deliberately NOT included,
	// and for the reason it always was rather than a stale one: plain
	// "choudoufu plan"/"apply" under a live block run through
	// liveBegin/backend_local.go's LiveRun seam, which has no
	// hook that builds or prints that document, so accepting -json here
	// would promise something nothing renders.
	//
	// What GitHub issue #894 changed is which runs arrive here at all.
	// "choudoufu plan -json" and "choudoufu live-plan -json" over a
	// configuration that names its own estate are now handed to livePlan's
	// pipeline before either command builds a view (PlanCommand.run's
	// alias, and LivePlanCommand.Execute's), so they reach this function as
	// surfaceEstateFlag and are accepted by the case below. What still
	// reaches the reject is what genuinely has nowhere to be rendered: an
	// apply, and -json-into on either surface - the general JSON
	// UI-message stream written to a second file, a different feature and,
	// per [arguments.BindView], mutually exclusive with -json
	// itself, so a run can never satisfy this case and the next one at
	// once.
	case surface == surfaceEstateFlag && viewOpts.ViewType == arguments.ViewJSON && viewOpts.JSONInto == nil:
		// Nothing to reject.
	case viewOpts.ViewType != arguments.ViewHuman || viewOpts.JSONInto != nil:
		reject("Machine-readable output is not available under live resource markers yet",
			"A live-markers run prints sections describing what it could not read from the live system and what it found that nobody owns, and an apply has no JSON representation of them. Rerun without -json or -json-into. Planning is the one exception: \"choudoufu plan -json\" and \"choudoufu live-plan -json\" print GitHub issue #788's own document instead of the plan, both on a configuration that names its own estate in a live block or an estate.chdf.hcl sidecar (GitHub issue #894) and on \"choudoufu live-plan -estate=... -json\". -json-into has no representation on either pipeline.")
	}
	if planOut != "" && surface == surfaceEstateFlag {
		// The one surface -out is still refused on. A configuration with a
		// live block accepts it since GitHub issue #878: "plan -out" writes
		// stock's own plan file and "apply <planfile>" re-plans live and
		// compares. Here there is no live block, so plain "choudoufu plan"
		// and "choudoufu apply" in this directory are ORDINARY state-backed
		// commands - a file written from this form would be applied by
		// something that has never heard of the estate, and would propose
		// creating resources the estate already owns.
		reject("Saved plan files are not available under live resource markers",
			"A saved plan file records the state snapshot the plan was made against so that apply can check the state has not moved since. Here prior state is rebuilt from the live system every run, so an apply plans against the live system at the moment it runs. Rerun without -out. Note that this configuration has no live block, so plain \"choudoufu plan\" and \"choudoufu apply\" here are ORDINARY state-backed commands rather than live-markers ones, and they would write a state file and propose creating resources this estate already owns. Under a live block \"choudoufu plan -out=FILE\" is accepted, and \"choudoufu apply FILE\" re-plans the live system and refuses if what it finds is not what that file describes (GitHub issue #878).")
	}
	if generateConfigOut != "" {
		reject("Config generation is not available under live resource markers yet",
			"-generate-config-out writes generated configuration for import blocks into a file, and that generated form has not been checked against the live-markers configuration subset yet. Rerun without -generate-config-out.")
	}
	if op != nil {
		switch {
		// -refresh-only is refused on BOTH surfaces: it is a genuinely
		// different operation (compare a stored record against the live
		// system) that has no meaning here, where both sides of that
		// comparison are the live system - not a verification gap the
		// orphan sweep already closes.
		case op.PlanMode == plans.RefreshOnlyMode:
			reject("Only the normal planning mode is available under live resource markers",
				"Live resource markers produce and apply normal plans. -refresh-only compares a stored record against the live system, and here both sides of that comparison are the live system. Rerun without -refresh-only.")

		// GitHub issue #320, ruled in #425: DestroyMode is a
		// generalization of the orphan sweep, not a separate mechanism, so
		// a live block no longer refuses it. The sweep already merges any
		// owned instance with no matching config block into the change set
		// as a destroy (see internal/live/untag/doc.go); DestroyMode's own
		// contract - "destroy all remote objects... even if the
		// configuration for those instances is still present"
		// (plans.DestroyMode's doc comment) - asks for exactly that same
		// merge applied to every owned instance the projection built,
		// declared or not. Nothing downstream of liveBegin branches
		// on PlanMode: PriorState builds the same projection of every
		// owned instance regardless of mode, and the plan and apply that
		// follow are stock, so it is stock's own destroy-graph walker -
		// unmodified - that orders the result.
		//
		// THE ONE SURFACE-CONDITIONAL VERDICT IN THIS FUNCTION, and the
		// reason is mechanical rather than a principle. #425's "nothing
		// branches on PlanMode" holds because the operation carries the
		// mode into the planner. live-plan's -estate form has no
		// operation: LivePlanCommand.livePlan calls tofu.Context.Plan
		// itself with Mode hardcoded to plans.NormalMode. Accepting
		// -destroy there would print a normal plan and call it a destroy,
		// which is the silent-ignore this whole function exists to
		// prevent, so refusing is the only honest answer while that call
		// site ignores the flag. Delete this clause the run after that
		// call site takes args.Operation.PlanMode; nothing else has to
		// move with it, and TestLiveRejections_surfacesAgree's
		// expectation is the one line to update.
		case op.PlanMode != plans.NormalMode && surface == surfaceEstateFlag:
			reject("Only the normal planning mode is available under live resource markers yet",
				"live-plan's -estate form builds its plan by calling the planner directly in the normal planning mode, so -destroy here would be accepted and then ignored. A configuration carrying a live block has no such gap: \"choudoufu plan -destroy\" and \"choudoufu destroy\" run this same pipeline in destroy mode (GitHub issue #320, ruled in #425). Deleting a resource block from the configuration also has its live resource destroyed, since the estate sweep plans an owned-but-undeclared resource as a destroy. Rerun without -destroy.")
		}
	}
	if state != nil && (state.StatePath != "" || state.StateOutPath != "" || state.BackupPath != "") {
		reject("State file options are not available under live resource markers",
			"Prior state is a projection, built from the live system and discarded when the run ends, so these options have no file to act on. Rerun without -state, -state-out and -backup.")
	}

	return diags
}

// ---------------------------------------------------------------------------
// The runner
// ---------------------------------------------------------------------------

// liveRunner is the live pipeline, wearing the interface the local
// backend calls it through. One runner serves one operation.
type liveRunner struct {
	// setupView is where the record store line goes (GitHub issue #2293),
	// printed once per run in PriorState. Nil prints nothing: a composed
	// estate's runner and a test that builds a runner by hand.
	setupView *views.View

	// publishWorkspace is the workspace a composed estate's outputs are
	// published under: the one its tool selected for it when it joined a
	// joint run (#2231). "" means this run's own workspace.
	publishWorkspace string

	// estateOutputs is the command's terraform_estate_outputs holder
	// (GitHub issue #1371), opened over this run's record store in
	// PriorState. Nil only in a test that builds a runner by hand.
	estateOutputs *liveEstateOutputs

	// baseDir is the directory the estate's local record store is opened in:
	// empty (the working directory) for every run but a composed one, where it
	// is the called estate's directory.
	baseDir string

	// settings is the live block this run was started from. The whole block
	// is kept, not just its estate name, so that a diagnostic raised once the
	// run is under way can still point at the configuration that asked for
	// live mode - which is the thing at fault when the estate cannot be
	// settled.
	settings *configs.Live

	// policy is the live block's optional policy block, resolved to a
	// [policy.Policy] once the estate name is settled below. It is GitHub
	// issue #67's config/lint half only: nothing in this struct's own
	// methods reads it yet. See [livePolicy].
	policy *policy.Policy

	// untagGroups, untagKey and untagConfig are GitHub issue
	// #67's undeclared_tagged = "untag" verb's apply-time work, captured by
	// PriorState and consumed by AfterApply. They cannot be worked out
	// inside AfterApply itself: by the time it runs, the providers
	// PriorState listed through are already closed (see this file's "The
	// provider double-launch" doc comment), and the orphans that need
	// releasing were only known once discovery and the policy pass had run.
	// Empty on any run with nothing for the untag verb to do, which is
	// every run with no policy block and most runs with one. Grouped by the
	// provider configuration whose sweep found each target, which is the
	// one that can reach it (GitHub issue #1657).
	untagGroups []untagGroup
	untagKey    string
	// untagValue is the value untagKey must still carry for a release to
	// touch it (GitHub issue #1743): the policy's tag_value, the estate
	// name by default.
	untagValue  string
	untagConfig *configs.Config

	// providerDataResults and providerManagedResults are PriorState's
	// provider-configuration reads ([liveProviderDataReads]), kept for the
	// providers this run opens again after the apply: WriteBack's residue
	// classifier and AfterApply's tag release. A provider block that reads
	// another estate's published outputs (`host =
	// data.terraform_estate_outputs.platform.values.host`) configures from
	// these exactly as it did for the plan; without them it could not be
	// configured at all after the apply, and the record of the instances it
	// serves was never written. Nil when PriorState read nothing for a
	// provider block.
	providerDataResults    map[string]cty.Value
	providerManagedResults map[string]cty.Value

	lib  plugins.Library
	mgr  *projection.Manager
	view views.LivePlan

	// labelListSweepers is the label-list sweep's client
	// ([substrate.SweepLabelList], the Kubernetes cluster client) per provider
	// configuration, keyed by [providerCacheKey] and named for the capability
	// rather than the family (GitHub issue #1705), captured by PriorState once
	// discovery has built them and consumed by AfterPlan for the server-side
	// dry run (GitHub issue #1081, item 3) - the same reason untagGroups above
	// is carried across: by the time the plan exists the providers PriorState
	// read through are closed, and the sweep's client is not one of them.
	labelListSweepers map[string]kubesweep.Sweeper

	// sweeperDeletes is GitHub issue #1184's capture: the deletes this run's
	// plan scheduled through a provider configuration labelListSweepers holds
	// a client for, keyed the same way, read by AfterPlan - the plan is
	// drained as it applies, so AfterApply could not read them - and consumed
	// by AfterApply, which asks each cluster which of them it only accepted.
	// Nil for a plan with no such delete, which is what makes that check free.
	sweeperDeletes map[string]*kubernetesDeleteSet

	// fieldHandovers is GitHub issue #1863's capture: the planned updates
	// that hand a field-granular instance's fields from stock's default
	// field manager to this estate's, keyed by provider configuration the
	// way the sweep's clients are. Read in AfterPlan, carried out in
	// BeforeApply. See live_apply_kubernetes_handover.go.
	fieldHandovers map[string][]discovery.FieldGranularWrite

	// lookalikeClassified, lookalikeReq and lookalikeSchemas are what the
	// lookalike guard needs once the plan exists (GitHub issue #2452):
	// PriorState's classification of the sweep, the request it was made
	// with, and the resource schemas. AfterPlan reads them; nil
	// lookalikeClassified means the run did not sweep, so there is nothing
	// to match against.
	lookalikeClassified *foreign.Result
	lookalikeReq        foreign.Request
	lookalikeSchemas    map[string]providers.Schema

	// adoptionOnly is GitHub issue #587's flag, kept as well as folded
	// into view above. It selected only the renderer until
	// the CollectUnclaimed ruling (#604); now
	// it also selects whether this run asks the estate-wide sweep's
	// account-inventory question at all. See [collectUnclaimedSetting],
	// which this is the default argument to.
	adoptionOnly bool

	// filter is GitHub issue #1197's -filter, kept as well as folded into
	// view above for one reason: a run that swept nothing never calls
	// view.Foreign, and a filter that asked for adoptable or foreign must
	// still get an answer rather than silence. See [liveNoSweepAnswer].
	filter arguments.ReportFilter

	// envelopeVouch is issue #692 increment 2's capture of the operation
	// SHAPE, alongside cacheServesReads' capture of its refresh setting:
	// the maintainer ruling (recorded on #692, 2026-09-01) admits
	// record-attested ownership in place of the C1 tags read only on the
	// -refresh=false path, and bounds it so no mutation ever acts on
	// record-vouched ownership. A plan-shaped operation may serve the
	// envelope arm; an apply rebuilds its projection with it off, so
	// every instance an apply touches took the full read, tags check
	// included.
	envelopeVouch bool

	// cacheServesReads is issue #712's capture of the operation's refresh
	// setting: true only when the user passed -refresh=false, which is the
	// sole condition under which the state cache may stand in for a
	// verified instance's per-instance read. Captured at [liveBegin]
	// from opReq.PlanRefresh because the runner never sees the operation
	// again - the same reason targets and excludes below are copied.
	cacheServesReads bool

	// refreshFalse is true whenever the operation skips the refresh
	// (-refresh=false), independent of the reads policy. #692 increment 3
	// uses it to keep the marker sweep unshrunk on that path.
	refreshFalse bool

	// fieldGranularMissing is discovery's Result.FieldGranularMissing for
	// this run (#1885): declared field-granular instances whose patched
	// object does not exist. AfterPlan refuses a planned create of one
	// unless the same plan creates its object.
	fieldGranularMissing map[string]string

	// targets and excludes are this operation's -target and -exclude
	// addresses (GitHub issue #352), copied out of the backend operation at
	// [liveBegin] because the runner never sees it again. Both empty
	// for an untargeted run, which is what makes the scope below nil and the
	// whole pipeline byte-identical to what it was.
	targets  []addrs.Targetable
	excludes []addrs.Targetable

	// cone is GitHub issue #1956's cone plan, nil for every other run. Its
	// targets are already in targets above; it adds the deleted and
	// refactored addresses to the scope, narrows the vouch legs, and holds
	// the sweep guard's fallback once that trips.
	cone *liveCone

	// recordStore and recordVersions are GitHub issue #73's write-back
	// state, both set by PriorState once the estate name and the live
	// block's record_store (if any) are settled. recordStore is nil for a
	// run with no record_store block, which is what makes WriteBack (and,
	// upstream of it, RECORD_ADMITTED admission at lint) a no-op.
	//
	// GitHub issue #364 folded what used to be three more (co-opened) store
	// handles - locatedStore, residueStore, provisionedStore - into this
	// same field: they are now the same [*projection.RecordStore], reading
	// and writing kind=identity envelopes for the same physical key
	// recordStore reads and writes kind=object ones for. What is still
	// genuinely separate is the version bookkeeping - see envelopeVersions.
	recordStore    *projection.RecordStore
	recordVersions []projection.RecordVersion

	// retryCfg and recordBackend carry the estate's retry settings and the
	// record store's backend name to WriteBack, which needs both only to
	// explain a throttling failure in terms an operator can act on rather
	// than as an attempt count they must translate (#1196, #1148). Zero
	// values are legitimate and yield the general advice.
	retryCfg      retry.Config
	recordBackend string

	// rawStore is the same underlying [staterecord.Store] recordStore
	// wraps, kept separately because two callers still need the raw
	// interface rather than the envelope view: guided discovery's hint
	// (issue #109, r.mgr.EnableHint and discovery.Request.HintStore) and
	// GitHub issue #349's root-output namespace (rootOutputStore), neither
	// of which is a per-instance record and so neither of which moved into
	// [projection.RecordStore]'s envelope.
	rawStore staterecord.Store

	// recordStoreCfg and recordEstate are what [liveRunner.BeforeApply]
	// needs to assert the bucket contract (#1339) against the same store,
	// bucket and namespaces this run opened. Nil / "" with no record_store.
	recordStoreCfg *configs.LiveRecordStore
	recordEstate   string
	waiverWarned   bool

	// workspace is the non-default workspace this run selected and ignored,
	// "" for the default (GitHub issue #2221). applying is true for an apply,
	// the only operation that records the workspace's claim on the estate.
	// workspaceNoted keeps the warning to once per runner.
	workspace      string
	applying       bool
	workspaceNoted bool

	// envelopeVersions is GitHub issue #364's merge of what used to be
	// three separate fields (locatedVersions, residueVersions,
	// provisionedVersions) for GitHub issues #270, #275 and #353: the
	// plan-time version of every kind=identity envelope that already
	// existed. One field rather than three because the three concerns now
	// share one physical key per instance - see
	// [projection.Result.EnvelopeVersions].
	envelopeVersions []projection.RecordVersion

	// recordFallbackAddrs is GitHub issue #1675's write-back signal: every
	// instance this run's plan resolved through the record-fallback door
	// (identity.Resolution.RecordFallback), read off
	// [projection.Result.RecordFallbackAddrs] at the same point
	// recordVersions and envelopeVersions are, and passed through to
	// WriteBack unchanged for the same reason those two are - this runner's
	// own WriteBack call has no plan of its own to re-derive it from.
	recordFallbackAddrs []addrs.AbsResourceInstance

	// unmarkedApplyAddrs is GitHub issue #1743's write-back signal: every
	// instance #1637's writable-store exemption let this run create with
	// no marker, from [liveUnmarkedApplyGaps]. Passed to WriteBack as
	// [projection.WriteBackRequest.UnmarkedApplyAddrs].
	unmarkedApplyAddrs []addrs.AbsResourceInstance

	// liveConfig is the configuration WriteBack works from. The residue
	// classifier re-opens providers from it - the ones PriorState read
	// through are closed before the plan graph starts (see this file's
	// "The provider double-launch" comment), and it is the only write-back
	// half that needs a live provider, because there is no static answer to
	// which arguments a provider's read manages. The provisioned half needs
	// it for a different reason: whether an instance gets a taint record
	// turns on whether its resource block declares a create-time
	// provisioner, which is a fact about the configuration and is not
	// recoverable from the final state.
	liveConfig *configs.Config

	// rootOutputData holds the live data-source values PriorState read for
	// the configuration's root outputs (GitHub issue #349's sub-problem 2),
	// keyed by absolute resource instance address. Set by PriorState, read
	// once by the caller through [liveRunner.RootOutputData] at the one
	// moment root outputs are evaluated - which is after PriorState has
	// returned and the provider instances that produced these values are
	// closed, which is the whole reason the values are carried on the runner
	// rather than read where they are used. Nil for a configuration whose
	// outputs reach no data source, which is nearly all of them.
	rootOutputData map[string]cty.Value

	// rootOutputStore is GitHub issue #349's sixth namespace in the record
	// store: what this estate remembers each root output's value to be. Set
	// wherever the record store itself is opened, nil for a run with no
	// record_store block. Written by the apply's write-back; read by
	// PriorState into recordedRootOutputs.
	rootOutputStore *projection.RootOutputStore

	// recordedRootOutputs is what rootOutputStore held for the outputs this
	// configuration declares, read by PriorState and handed to the caller
	// through [liveRunner.RecordedRootOutputs] at the one moment root
	// outputs are evaluated. Carried on the runner for rootOutputData's
	// reason: it is read where the store is open and used a step later.
	recordedRootOutputs *projection.RootOutputRecords

	// priorStateCalls counts how many times PriorState has run for this
	// runner. GitHub issue #80's pin: one runner serves one operation (see
	// this type's own doc comment), and backend_local.go's localRunDirect
	// calls PriorState exactly once per operation - one CLI invocation of
	// plain "choudoufu plan" or "choudoufu apply" must cost exactly one
	// PriorState cycle, never two, or the estate sweep and per-resource read
	// cost it pays are paid twice. Read only by tests, through
	// PriorStateCalls; not reset between calls, since a runner never outlives
	// the one operation that constructed it. Plain int, not atomic: PriorState
	// runs on the single goroutine backend_local.go's localRunDirect calls it
	// from, never concurrently with itself.
	priorStateCalls int
	cacheHits       int

	// nodeResolve and resolver are GitHub issue #388's plan-node seam,
	// set once in liveBegin from [nodeResolveEnabled] and populated
	// at the end of PriorState. resolver is nil whenever nodeResolve is
	// false (the default), which is also when it is never installed on
	// ContextOpts at all - see liveBegin's own comment on why the
	// two are set together, in that order, before tofu.NewContext runs.
	nodeResolve bool
	resolver    *projection.NodeResolver
}

var _ backendLocal.LiveRun = (*liveRunner)(nil)

// StateMgr implements [backendLocal.LiveRun].
func (r *liveRunner) StateMgr() statemgr.Full {
	return r.mgr
}

// RootOutputData implements [backendLocal.LiveRun].
func (r *liveRunner) RootOutputData() map[string]cty.Value {
	return r.rootOutputData
}

// RecordedRootOutputs implements [backendLocal.LiveRun].
func (r *liveRunner) RecordedRootOutputs() *projection.RootOutputRecords {
	return r.recordedRootOutputs
}

// PriorStateCalls returns how many times PriorState has run on this runner.
// Exists for the GitHub issue #80 regression pin (see priorStateCalls):
// a passing plan or apply must report exactly one.
// CacheHitsForTest reports how many instances the most recent projection
// answered from the state cache instead of a provider read. Issue #685's
// proof surface: a cache that is written, loaded and then ignored is
// indistinguishable from a working one without this number.
func (r *liveRunner) CacheHitsForTest() int { return r.cacheHits }

func (r *liveRunner) PriorStateCalls() int {
	return r.priorStateCalls
}

// liveRecordStoreOpener opens the record store for plan and apply. A
// package variable for one reason: GitHub issue #2288's test of the waiver
// warning runs an s3-configured estate twice over a local store, to pin that
// the warning is on every run and not only the first (#1340).
var liveRecordStoreOpener recordStoreOpener = projection.NewRecordStore

// PriorState implements [backendLocal.LiveRun]: it runs the whole
// live pipeline and returns the projection.
//
// The order is the one internal/command/live_plan.go documents and for
// the same reasons - lint before anything reads the cloud, the estate name
// read out of the configuration before stamping writes into it, discovery
// before stamping so that count instances get the slots the live set already
// uses, and the projection before the schemas that stamping needs. Lint runs
// after the providers are launched, schemas in hand, for the same reason
// live-plan's does: a type with no admission-table row can still pass when
// the provider's own identity schema describes it completely enough. See
// [lint.CheckWith]. The difference from live-plan is the ending: instead of
// planning here, the projection is handed back and the ordinary operation
// plans (and applies) with it.
func (r *liveRunner) PriorState(ctx context.Context, config *configs.Config, core *tofu.Context) (*states.State, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics

	r.priorStateCalls++

	// GitHub issue #626's knob, resolved once here for the same two reasons
	// live-plan's own call resolves it at the top of livePlan: this function
	// has two read paths that each build a [projection.Options] - the
	// projection below and [liveProviderDataReads]'s own
	// [projection.ReadInstances] calls - and resolving at each construction
	// site would report a bad setting twice; and a setting this run cannot
	// honour should be refused before a provider process is started or a
	// single live call is made. This is the path that matters most for it: a
	// configuration with a live block runs plain "choudoufu plan" and
	// "choudoufu apply" through here, which is why the knob is an environment
	// variable rather than a flag. See [readParallelismSetting].
	readPar, readParDiags := readParallelismSetting()
	diags = diags.Append(readParDiags)
	if readParDiags.HasErrors() {
		return nil, diags
	}

	estate, estateDiags := r.estateName(ctx, config)
	diags = diags.Append(estateDiags)
	if estateDiags.HasErrors() {
		return nil, diags
	}
	if r.priorStateCalls == 1 && r.setupView != nil {
		printLiveSetup(r.setupView, liveSetupFor(ctx, r.settings.Estate, config))
	}
	// GitHub issue #352's targeting scope, nil unless this run passed
	// -target or -exclude, and read off the same core context that will
	// build the real plan graph a moment from now. See
	// [liveTargetScope].
	scope, scopeDiags := liveTargetScope(ctx, core, config, r.targets, r.excludes)
	diags = diags.Append(scopeDiags)
	if scopeDiags.HasErrors() {
		return nil, diags
	}
	// GitHub issue #1956: a cone plan's scope also holds its deleted and
	// refactored addresses, so their removals are proposed, not withheld.
	scope = r.cone.scope(scope)

	provs := newProjectionProviders(config, r.lib)

	// Read once and handed to both the subset check and resolution below, so
	// that a type the schemas admit reads the same answer at both points. See
	// internal/command/live_plan.go, which does the same.
	resourceSchemas := provs.resourceSchemas(ctx)

	// Subset check first: a configuration outside the live-mode subset has to
	// fail with an explanation, and it has to fail before anything is read
	// from or written to the cloud. It runs after the providers are launched
	// now, schemas in hand, so a type with no admission-table row can still
	// pass when the provider's own identity schema describes it completely
	// enough, and a type schemas do refuse is explained in the identity
	// layer's own words. See [lint.CheckWith]. Nothing above this point reads
	// or writes the live system: newProjectionProviders only builds the
	// struct, and resourceSchemas reads unconfigured provider schemas, the
	// same schema-only call live-plan makes ahead of its own lint check.
	// GitHub issue #1256's half of the scope: the per-resource rules narrow
	// to the blocks the plan graph still holds, and every whole-
	// configuration rule ignores it. See [lint.Context].
	//
	// GitHub issue #1268, the maintainer's ruling of 2026-09-21: lint
	// warnings are advisory. This gate reads [lint.HasErrors] the way
	// live-plan's does, so a warning-severity issue ([lint.RuleStateBackend]
	// is the only one today, GitHub issue #210) is rendered and the run
	// continues, and only an error-severity issue refuses. The bare len
	// check that stood here was never the stricter position it looked like:
	// it returned a nil projection beside warning-only diagnostics, the
	// caller (internal/backend/local, localRunDirect) gates on HasErrors, and
	// so the ordinary operation carried on with an empty prior state and none
	// of the pipeline below - no discovery, no stamping, no record store -
	// and an apply created unmarked resources under the warning. Never return
	// nil from this function beside diagnostics that carry no error.
	lctx := lint.Context{Schemas: resourceSchemas, Scope: scope}
	if issues := lint.CheckWith(ctx, config, lctx); len(issues) > 0 {
		diags = diags.Append(lint.Diagnostics(issues))
		if lint.HasErrors(issues) {
			diags = diags.Append(provs.close(ctx))
			return nil, diags
		}
	}
	// GitHub issue #126's ruling: setting a write-only or sensitive argument
	// warns, never refuses, so it rides alongside the subset check rather
	// than gating on it. See [lint.CheckResidueAttributes].
	diags = diags.Append(lint.CheckResidueAttributes(config, lctx))

	// Resolved now that lint has passed and the estate name is settled, so
	// that any verb here is already known valid for its quadrant.
	if config.Module != nil {
		r.policy = livePolicy(config.Module.Live, estate)
	}

	// GitHub issue #73's record store, built now that lint has already
	// passed - which means every RECORD_ADMITTED resource in this
	// configuration either has one configured or was refused before this
	// point was ever reached - and the estate name is settled, which the
	// "s3" backend's default key namespace needs. A nil RecordStore
	// (a run with no record_store block) makes the hydration and
	// write-back paths below no-ops, exactly like a run with no live block
	// at all skips this whole file.
	if r.workspace != "" && !r.workspaceNoted {
		r.workspaceNoted = true
		diags = diags.Append(liveWorkspaceIgnoredWarning(r.workspace, fmt.Sprintf("%q", estate)))
	}
	var recordStoreCfg *configs.LiveRecordStore
	var retryCfg *configs.LiveRetry
	if config.Module != nil && config.Module.Live != nil {
		recordStoreCfg = config.Module.Live.RecordStore
		retryCfg = config.Module.Live.Retry
	}
	if recordStoreCfg != nil {
		var store staterecord.Store
		storeOpts, storeErr := recordStoreOpenOptions()
		if storeErr == nil {
			dir := "."
			if r.baseDir != "" {
				// A composed run opens an estate's local record store in the
				// estate's own directory, where the estate finds it when it
				// runs alone (GitHub issue #2059).
				dir = r.baseDir
			}
			store, storeErr = liveRecordStoreOpener(ctx, recordStoreCfg, retryCfg, estate, dir, storeOpts...)
		}
		if storeErr != nil {
			diags = diags.Append(recordStoreOpenDiag(recordStoreCfg.Type, storeErr))
			diags = diags.Append(provs.close(ctx))
			return nil, diags
		}
		r.rawStore = store
		r.recordStoreCfg = recordStoreCfg
		r.recordEstate = estate
		// #1340: loud on every run. Here and not in BeforeApply, because a
		// plan never reaches BeforeApply and a waiver that only an apply
		// mentions is quiet on most of the runs an operator sees.
		if !r.waiverWarned {
			r.waiverWarned = true
			diags = diags.Append(bucketWaiverWarnings(recordStoreCfg))
		}
		recordKeyPrefix := projection.RecordStoreKeyPrefix(recordStoreCfg, estate)
		// GitHub issue #364: one store now, for the record-backed
		// (kind=object), record-located (issue #270), residue (issue #275)
		// and provisioner-taint (issue #353) halves alike - all four read
		// and write through the same envelope at the same key. Before this
		// merge, the located/residue/provisioned namespaces deliberately
		// ignored any key_prefix override and stayed pinned to the estate
		// name alone; that asymmetry cannot survive the merge, since there
		// is only one key per instance now - an override moves all four
		// facts together, consistently, which is the intended consequence
		// of collapsing four namespace roots into one.
		r.recordStore = projection.NewRecordEnvelopeStore(store, recordKeyPrefix)
		r.retryCfg = retry.Build(retryCfg)
		r.recordBackend = recordStoreCfg.Type
		// Issue #349's root-output namespace rides the same underlying
		// store, but stays a namespace of its own rather than joining the
		// envelope: orphan discovery never needs to see it, so it keeps the
		// ESTATE rather than recordKeyPrefix for the reason it always did -
		// a key_prefix override must not be able to move it under the
		// record root, where orphan discovery's listing would find it and
		// the plan would propose destroying whatever it names. An output
		// names no live object at all, so that would be a destroy proposal
		// for something that never existed.
		//
		// Read immediately, while the estate name is settled and the store
		// is open: [projection.ApplyRootOutputValues] runs several steps
		// later, from the backend, and needs the values then.
		r.rootOutputStore = projection.NewRootOutputStore(store, estate)
		r.recordedRootOutputs = projection.ReadRootOutputValues(ctx, r.rootOutputStore, config)
		// GitHub issue #1371: another estate's recorded outputs are read
		// from this same store, by the terraform_estate_outputs data source
		// during the plan walk. Unlike the read above, every failure there
		// is a diagnostic; see [projection.ReadEstateOutputs].
		r.estateOutputs.open(store, recordStoreCfg, estate, "")
		r.liveConfig = config
		// Guided discovery's hint (issue #109) rides the same store: from
		// the apply's final persist onward, the estate's type roster and a
		// timestamp land at [projection.HintKey](estate), where the next
		// run's guided sweep reads them back. Enabled here rather than in
		// liveBegin because the store and the settled estate name both
		// exist only now. A plan never persists, so a plan never writes one.
		// The exception is an interrupted plan: the local backend's opWait
		// (internal/backend/local/backend.go) answers a stop signal with a
		// PersistState on the operation's state manager, which is this
		// runner's mgr (StateMgr below), so the hint can be written once
		// there. That write is warning-only at both ends - opWait reports
		// a failed PersistState as a diagnostic and carries on, and the
		// hint write itself never fails PersistState (HintWarning) - so an
		// interrupted plan can at most warn about the hint.
		r.mgr.EnableHint(store, estate, time.Now)
		// GitHub issue #2221: stacks that differ only by workspace share this
		// estate's records. Say so, naming both, rather than share silently.
		if r.workspace != "" {
			diags = diags.Append(projection.NoteWorkspaceClaim(ctx, store, estate, r.workspace, r.applying, time.Now))
		}
	} else {
		r.estateOutputs.open(nil, nil, estate, "this configuration's live block has no record store")
	}

	// GitHub issue #179's data-read phase, exactly as live-plan runs it:
	// data-source values that identity resolution demands are read now,
	// from the same configured provider instances the projection uses.
	// Fatal when a demanded source cannot be read; free when none is.
	dataResults, drDiags := liveDataReads(ctx, config, provs, resourceSchemas, scope)
	diags = diags.Append(drDiags)
	if drDiags.HasErrors() {
		diags = diags.Append(provs.close(ctx))
		return nil, diags
	}

	// Resolution runs ahead of the providers being configured and is handed
	// their schemas, so that a type with no hand-written table row resolves
	// when the provider's own identity schema describes it completely enough.
	// See [identity.SynthesizeTypeIdentity].
	// The same two-pass resolution live-plan runs, through the same helper:
	// see [liveResolve].
	resolutions, idDiags := liveResolve(ctx, config, provs, resourceSchemas, dataResults, scope)
	if r.nodeResolve {
		// GitHub issue #388's plan-node seam, #364 unit B's own landing
		// note (item 3): a per-instance refusal here is the static
		// evaluator giving up, not proof the instance has no identity -
		// see identity.DowngradeForNodeResolution's own doc comment for
		// why only an InstanceFailure-tagged diagnostic is touched. The
		// instance stays absent from resolutions (Resolve's contract:
		// "an instance that could not be classified is absent from the
		// Result"), so it reaches the node with no prior state and
		// r.resolver gets the chance the static path never had.
		//
		// The refusals are handed to the resolver first (GitHub issue
		// #1539): on a marker surface that carries no address the node
		// has no way to find the object this block already created, so
		// there the static refusal stands. See
		// projection.NodeResolver.StaticRefusals.
		r.resolver.StaticRefusals = identity.InstanceRefusals(idDiags)
		idDiags = identity.DowngradeForNodeResolution(idDiags)
	}
	diags = diags.Append(idDiags)
	if idDiags.HasErrors() {
		// Fatal on purpose. An identity map with holes in it produces a
		// projection with holes in it, and the run would create objects that
		// already exist.
		diags = diags.Append(provs.close(ctx))
		return nil, diags
	}

	// GitHub issue #313's provider-configuration dependency-order fixpoint,
	// now that resolution has settled: a provider block whose own arguments
	// read a data source - which may itself read a managed resource this
	// estate already owns - gets exactly the same value stock OpenTofu's
	// ordinary plan graph would supply once prior state exists. See
	// [liveProviderDataReads]'s own doc comment for the mechanism and
	// for corpus-eks-basic, the estate this closes: this call was missing
	// here entirely until now - live-plan's own "-estate" form
	// (LivePlanCommand.livePlan) has carried it since 1c1b00324f, but a
	// configuration WITH a live block, which is what plain "choudoufu plan"/
	// "apply" and "live-plan" both run through for such a configuration
	// (LivePlanCommand.Execute's own alias, above liveBegin), reaches this
	// function instead, and nothing here ever called it. r.recordStore is
	// opened unconditionally above whenever the live block names a
	// record_store, regardless of the migration flag - unlike
	// recordShrinkStore below, this is not gated on r.nodeResolve, for the
	// same reason live-plan's own equivalent construction is not: reading a
	// GitHub issue #364 record-backed value that a PARENT_DERIVED formula
	// already names as a parent is not the #388 migration's concern.
	// GitHub issue #1113: a failed read of a cluster a provider block reads
	// directly is an error, by the maintainer's ruling - see
	// [liveProviderDataReads].
	var pdDiags tfdiags.Diagnostics
	provs.providerDataResults, provs.providerManagedResults, pdDiags = liveProviderDataReads(ctx, config, provs, resourceSchemas, resolutions, r.recordStore, readPar, scope, nil, false)
	diags = diags.Append(pdDiags)
	if pdDiags.HasErrors() {
		diags = diags.Append(provs.close(ctx))
		return nil, diags
	}
	r.providerDataResults = provs.providerDataResults
	r.providerManagedResults = provs.providerManagedResults

	merged := resolutions.All()
	// GitHub issue #388's plan-node seam, edge 3: r.recordStore is opened
	// unconditionally above whenever the live block names a record_store,
	// regardless of the migration flag, so it is gated here rather than at
	// that assignment - only a flag-on run passes it to liveDiscover
	// at all, which is what keeps a flag-off run's sweep demand
	// byte-identical no matter what the record store holds. See
	// liveRecordBackedNeedsDiscoveryAddrs's own doc comment.
	var recordShrinkStore *projection.RecordStore
	if r.nodeResolve {
		recordShrinkStore = r.recordStore
	}
	// #692 increment 3: the sweep-shrink (#388) excludes recorded
	// needs-discovery instances from the marker sweep, which is the right
	// call on a default plan (it reads them anyway) but robs -refresh=false
	// of the sweep-verification cacheHit needs to serve them from cache. On
	// the -refresh=false path, keep the full sweep - one estate-wide tagging
	// call, flat - so every recorded needs-discovery instance is verified
	// and served from cache, and the per-instance reads it would otherwise
	// pay are skipped. The trade is a flat cost for a per-instance saving,
	// which only grows as the estate does.
	if r.refreshFalse {
		recordShrinkStore = nil
	}
	// GitHub issue #361's crash-window recovery: read from r.recordStore -
	// the same unconditionally-open store just above, never
	// recordShrinkStore, which stays gated on r.nodeResolve for edge 3's
	// own unrelated reason - well before discovery.Discover runs. See
	// live_plan.go's own identical call for the fuller comment; this is
	// the "plain choudoufu plan/apply" path the comment two paragraphs up
	// already says carries the record store for real.
	deposedRecords := collectDeposedRecords(ctx, r.recordStore, config, resolutions.All(), nodeRefusedAddrs(r.resolver.StaticRefusals))
	// Issue #685's cache, loaded once: BuildWith consumes it below, and
	// issue #692's vouch-listing pass needs to know, before discovery
	// runs, which concrete-declared types it holds candidates for. Nil
	// when no cache loads, and everything downstream degrades to reading.
	stateCache := loadStateCache(identity.SecretsFor(&configs.Config{Module: &configs.Module{Live: r.settings}}))
	var cacheVouchTypes []string
	if r.envelopeVouch {
		// Gated on the envelope arm, not merely on cacheServesReads
		// (review finding on #734): the listing's unmarked sightings feed
		// ONLY that arm, so an apply-shaped -refresh=false run - which
		// rebuilds with the arm off by the maintainer ruling's bound -
		// would pay one list per type for evidence nothing consumes, and
		// would inherit the listing's failure modes with no benefit.
		cacheVouchTypes = cacheVouchTypesFor(stateCache, merged)
		// GitHub issue #1956, stage 3: a cone plan lists only the cone's
		// types for vouching.
		cacheVouchTypes = r.cone.narrowTypes(cacheVouchTypes)
	}
	disco, discoProvider, undeclaredProviders, discoDiags := liveDiscover(ctx, config, resolutions, nodeRefusedAddrs(r.resolver.StaticRefusals), estate, provs, r.policy, r.rawStore, r.view, recordShrinkStore, deposedRecords, cacheVouchTypes, r.adoptionOnly, scope)
	diags = diags.Append(discoDiags)
	r.labelListSweepers = provs.kubernetesSweepers()
	if discoDiags.HasErrors() {
		// A marker problem means the estate's ownership records disagree with
		// each other, and acting on them would act on the wrong resource.
		diags = diags.Append(provs.close(ctx))
		return nil, diags
	}
	// GitHub issue #1956's sweep guard. The sweep stays estate-wide on a
	// cone plan, and a marked object outside the cone that no block
	// declares is something the cone plan would not report: plan the whole
	// estate instead. The projection has not been built yet, so the rerun
	// below starts from nothing this attempt read.
	if r.cone != nil && r.cone.fallback == "" {
		if why := coneSweepGuard(disco, scope); why != "" {
			diags = diags.Append(provs.close(ctx))
			r.cone.fallback = why
			r.targets = nil
			fallback := tfdiags.Diagnostics{}.Append(coneFallbackDiag(cone.GuardSweep, why))
			state, moreDiags := r.PriorState(ctx, config, core)
			return state, fallback.Append(moreDiags)
		}
	}
	// #1885, ruled 2026-10-04: the field-granular blocks whose patched
	// object does not exist, refused after the plan exists unless the same
	// plan creates the object (AfterPlan, collectKubernetesFieldOwners).
	if disco != nil {
		r.fieldGranularMissing = disco.FieldGranularMissing
	}
	if disco != nil {
		merged = disco.Resolutions
	}

	// GitHub issue #388's plan-node seam: the resolver was constructed
	// empty in liveBegin (before tofu.NewContext existed to be handed
	// it) and is populated now, the first moment both of its data sources
	// exist - r.recordStore (open or nil a few lines above) and the
	// marker sweep's own resolutions, snapshotted into an address-keyed
	// index because the sweep itself has already finished by the time
	// anything calls the resolver. Since GitHub issue #644 the resolver is
	// built for every run, because it is the marker writer as well as the
	// identity resolver (see liveBegin), so this block is
	// unconditional too: an opted-out run needs Estate, Selection and
	// Slots to stamp with, and the three identity fields it does not need
	// are read only from a method it never installs.
	{
		r.resolver.RecordStore = r.recordStore
		r.resolver.MarkerIndex = projection.NewMarkerIndex(merged)
		// GitHub issue #1641: the sweep's account of objects without the
		// address annotation, which decides whether #1617's refusal
		// stands for an instance the static evaluator refused.
		r.resolver.UnaddressedObjects = disco.UnaddressedAccount()
		r.resolver.NoSourceCreate = strict.CreatesFromNoSource(identity.NoSourceCreateFor(config))
		// GitHub issue #388's stamp half (AdjustConfigValue,
		// internal/live/projection/nodestamp.go): Estate and Selection are
		// exactly what internal/live/stamp's own Request carries for the
		// HCL path (stamp.Request.Estate, identity.SelectionFor(config)),
		// and Slots is the same disco.SlotTable() stampRes is built from
		// below - disco.SlotTable handles a nil disco already, the same way
		// stamp's own call site does.
		r.resolver.Estate = estate
		r.resolver.Selection = identity.SelectionFor(config)
		r.resolver.Config = config
		r.resolver.Slots = disco.SlotTable()
		// GitHub issue #1084: the registry flag the create path keys on (the
		// AWS family's facts, #1708),
		// and the client the post-create marker write goes through.
		r.resolver.Facts = markerFacts()
		r.resolver.MarkerWriter = provs.markerTagger
	}

	// GitHub issue #67's undeclared_untagged = "delete" scoped account
	// reconciliation, when the policy asks for it. Its roster is merged in
	// exactly like a swept orphan: a resolution with no matching declared
	// address is proposed for destruction by the plan engine's ordinary
	// orphan handling, with no synthetic configuration needed. A threshold
	// refusal stops the run here, after the report below has a chance to
	// show the roster that tripped it.
	reconcile, reconcileExtra, reconcileVerified, reconcileDiags := livePolicyReconcile(ctx, estate, r.policy, provs, discoProvider, scope)
	diags = diags.Append(reconcileDiags)
	if len(reconcileExtra) > 0 {
		merged = append(merged, reconcileExtra...)
	}
	if reconcileDiags.HasErrors() {
		r.view.Policy(livePolicyReport(nil, disco, reconcile, nil))
		diags = diags.Append(provs.close(ctx))
		return nil, diags
	}

	// The provider the sweep listed through is the one a resource whose block
	// was deleted is read back through: it has no block to name one, and the
	// account and region it was found in are the account and region it is in.
	// An estate whose managed resources span more than one provider
	// configuration (issue #69) attributes each undeclared instance to its
	// own provider via undeclaredProviders; discoProvider is the fallback
	// and the single-provider case's only answer, unchanged.
	//
	// Ownership is the admission rule for the prior state itself: a live
	// object enters it only when it carries this estate's marker, or when
	// discovery already bound it by one. An apply is the path where that
	// matters most - the prior state here is what a destroy is planned
	// against - and it is why a resource this configuration names but this
	// estate has never owned is left alone rather than adopted, unless a
	// policy verb says otherwise.
	projResult, projDiags := projection.BuildWith(ctx, config, merged, provs, projection.Options{
		UndeclaredProvider:  discoProvider,
		UndeclaredProviders: undeclaredProviders,
		// GitHub issue #906. Empty unless this estate spans provider
		// configurations AND `strict { provider_change = "recreate" }` let a
		// repointed block through: it names the object left behind, so the
		// coverage line for the instance being created in its place says so
		// instead of promising that marker discovery will find it.
		StrandedByProviderChange: disco.StrandedByProviderChange(),
		Ownership:                liveOwnershipWith(estate, disco, r.policy, reconcileVerified),
		// GitHub issue #1176: the same [identity.Scope] resolution and
		// discovery were given. Nil for an untargeted run. An instance
		// the plan graph will not hold is omitted rather than read, so a
		// provider is never asked about a resource this run cannot act
		// on - a lookup that can fail the whole plan when it errors.
		Scope: scope,
		// Issue #685. Nil unless CHOUDOUFU_STATE_CACHE named a readable file:
		// a cache is an optimisation, so every failure to load one is a
		// missing optimisation and never a failed run.
		StateCache: stateCache,
		// Issue #712: only -refresh=false lets the cache stand in for
		// the per-instance reads; a default plan reads, so drift on a
		// verified instance is always visible. opReq.PlanRefresh is
		// captured at liveBegin.
		CacheServesReads: r.cacheServesReads,
		// Issue #692 increment 2: the listing pass's unmarked sightings
		// of the cache-vouch types, and the plan-shaped-operation gate
		// the maintainer ruling requires. See both fields' doc comments.
		CacheVouchSightings: cacheVouchSightings(disco),
		EnvelopeVouchServes: r.envelopeVouch,
		RecordStore:         r.recordStore,
		// dataResults (liveDataReads, above) is issue #179's own
		// data-read phase output - already read, already paid for. See
		// [projection.Options.DataResults]'s doc comment for why the
		// projection's own tags/attrs seeding wants it too.
		DataResults: dataResults,
		// GitHub issue #361's crash-window recovery: the deposed objects
		// discovery's collision branch matched against deposedRecords,
		// above. disco.DeposedBindingsList() is nil-safe for a disco this
		// pass never produced.
		DeposedBindings: disco.DeposedBindingsList(),
		// GitHub issue #626's knob, resolved from the environment at the top
		// of this function. This is the read pass issue #585 made concurrent,
		// on the path a live-block configuration takes under plain
		// "choudoufu plan" and "choudoufu apply".
		ReadParallelism: readPar,
		// GitHub issue #1211's safety rail: which metadata.labels and
		// metadata.annotations keys this estate's own field manager owns
		// on each live kubernetes_manifest object, read through the
		// marker sweep's cluster clients. What licenses a removal is the
		// estate's record of what the configuration last declared; this
		// stops one being proposed for a key another manager owns now.
		//
		// This one call site serves BOTH plan and apply: PriorState is
		// the shared projection, so an apply re-derives the same prior
		// and plans the same removal. That is the whole of what the
		// apply side needs - server-side apply then removes exactly the
		// keys our manager owns and spares everyone else's, which is
		// measured on #1211.
		ManifestOwnedKeys: liveManifestOwnedKeys(config, provs),
	})
	// GitHub issue #349's root-output data reads, taken here because this is
	// the last moment the provider instances that read the live system are
	// still open - [projection.ApplyRootOutputValues] runs after PriorState
	// returns, by which point they are closed. Scoped: whatever this cannot
	// read costs one root output its prior value and nothing else, so its
	// diagnostics are collected and the run continues regardless.
	outputData, outputDataDiags := liveRootOutputDataReads(ctx, config, provs, resourceSchemas, scope)
	diags = diags.Append(outputDataDiags)
	r.rootOutputData = outputData

	// The provider processes started to read the live system have done their
	// job by this point; the plan below starts its own from the same library.
	diags = diags.Append(provs.close(ctx))
	// Kept regardless of what happens next in this function: WriteBack
	// (called later, after a successful apply) needs this run's plan-time
	// versions even if a later step in PriorState fails and the run aborts
	// applying nothing - in which case WriteBack is simply never called,
	// and this is harmless to have set.
	r.recordVersions = projResult.RecordVersions
	r.envelopeVersions = projResult.EnvelopeVersions
	r.recordFallbackAddrs = projResult.RecordFallbackAddrs
	diags = diags.Append(projDiags)
	if projDiags.HasErrors() {
		return nil, diags
	}
	r.cacheHits = projResult.CacheHits()

	r.view.Omissions(liveOmissions(projResult))
	r.view.Unowned(liveUnownedReport(projResult, estate))

	// GitHub issue #388's plan-node seam: r.resolver's ownership guard
	// (NodeResolver.Unowned, noderesolver.go step (c)'s own doc comment)
	// can only be set now, not alongside RecordStore/MarkerIndex/Estate
	// above, because projResult - the pre-walk projection that actually
	// decided ownership - did not exist yet at that point in this
	// function. See that field's own doc comment for why leaving it unset
	// would let the node adopt a client-named resource this run does not
	// own.
	r.resolver.Unowned = nodeResolverUnownedSet(projResult.Unowned)

	// GitHub issue #949: internal/live/stamp.Request.PolicyUntag's node-path
	// port. Set here for the identical reason Unowned two lines up is - the
	// declared_tagged = "untag" outcomes live in projResult.Policy, which
	// this pass's own checkOwnership only just finished populating - see
	// [projection.NodeResolver.PolicyUntag]'s own doc comment for what a
	// governed instance's key gets and internal/command's
	// nodeResolverUntagMap for how the map is built.
	r.resolver.PolicyUntag = nodeResolverUntagMap(projResult.Policy, livePolicyTagKey(r.policy))

	var classified *foreign.Result
	if disco != nil {
		var foreignDiags tfdiags.Diagnostics
		lookalikeReq := foreign.Request{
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
			// the same cloud the plan just read.
			Region:      provs.region(discoProvider),
			EndpointURL: provs.endpointURL(discoProvider),
		}
		classified, foreignDiags = foreign.Classify(ctx, lookalikeReq)
		diags = diags.Append(foreignDiags)
		if foreignDiags.HasErrors() {
			return nil, diags
		}
		r.lookalikeClassified, r.lookalikeReq, r.lookalikeSchemas = classified, lookalikeReq, resourceSchemas
		r.view.Foreign(liveForeignReport(classified, disco))
		r.view.GuidedFallback(disco.GuidedFallback)
	} else {
		liveNoSweepAnswer(r.view, r.filter)
	}

	// GitHub issue #587's adoption ledger, built from the three values just
	// rendered above rather than from anything of its own. Called on every
	// run; only the adoption-only view renders it.
	r.view.Adoption(liveAdoptionReport(
		projResult,
		liveForeignReport(classified, disco),
		liveUnownedReport(projResult, estate),
		resourceSchemas,
		r.resolver.Config,
		estate,
		disco != nil,
	))

	// The marker writer's estate name, said out loud when there is not one.
	// Writing the markers themselves is [projection.NodeResolver.AdjustConfigValue]'s
	// job, per instance, during the plan walk; this is the one thing that
	// seam cannot say for itself. See [liveMarkerEstate], and GitHub
	// issue #644 for what used to be here.
	diags = diags.Append(liveMarkerEstate(ctx, config, estate))
	if diags.HasErrors() {
		return nil, diags
	}

	// GitHub issue #950: the node-path equivalent of the retired
	// liveStampGaps' plan-time "Unstamped marker-only resource"
	// error. See [liveUnmarkedApplyGaps]'s own doc comment
	// (live_plan.go). r.recordStore, unlike recordShrinkStore
	// (line ~1004 above), is read unconditionally - this check is not
	// gated on [nodeResolveEnabled] the way edge 3's sweep-demand shrink
	// is.
	gapDiags, unmarkedApplyAddrs := liveUnmarkedApplyGaps(ctx, config, resolutions, resourceSchemas, r.recordStore, estate, scope)
	diags = diags.Append(gapDiags)
	if diags.HasErrors() {
		return nil, diags
	}
	r.unmarkedApplyAddrs = unmarkedApplyAddrs

	r.view.Policy(livePolicyReport(projResult, disco, reconcile, nil))

	// GitHub issue #67's undeclared_tagged = "untag" verb: the resources
	// applyOrphanPolicy withheld from the sweep because a non-default verb
	// governs them, narrowed to the ones this run's policy actually named
	// "untag" rather than "keep" or "report". Captured here, for
	// AfterApply, rather than acted on now: this method also runs for a
	// plan, and a plan must never write to the live system.
	r.captureUntag(liveUntagTargets(disco), livePolicyTagKey(r.policy), livePolicyTagValue(r.policy), config)

	return projResult.State, diags
}

// captureUntag records the untag verb's apply-time work for AfterApply:
// each target under the provider configuration whose sweep found it
// ([liveUntagTargets]). Not the estate's primary provider
// configuration, which is what this used before GitHub issue #1657 and
// which cannot reach an orphan in another region, account or cluster.
func (r *liveRunner) captureUntag(groups []untagGroup, key, value string, config *configs.Config) {
	r.untagGroups = groups
	r.untagKey = key
	r.untagValue = value
	r.untagConfig = config
}

// WriteBack implements [backendLocal.LiveRun]: GitHub issue #73's
// write-back, delegated straight to [projection.WriteBack] with the store,
// namespace and plan-time versions PriorState settled. A run with no
// record_store block (r.recordStore nil) is a no-op, the same "nothing
// configured, nothing happens" contract every optional live-block feature
// in this file follows.
//
// replaced is GitHub issue #854's plan-derived replace set, computed by the
// caller from the plan this apply ran and passed through untouched. This
// runner never sees the plan and must not reconstruct the signal from
// anything it does see: the record-side evidence it holds ("the identity
// changed") is exactly the evidence that cannot tell a replace from an
// import or a live-mv, which is the defect #854 fixes.
func (r *liveRunner) WriteBack(ctx context.Context, finalState *states.State, schemas *tofu.Schemas, replaced []addrs.AbsResourceInstance, deposedDestroys []projection.DeposedDestroy, wholeDestroy bool) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics

	// Issue #275's residue classifier is the one write-back half that needs
	// a live provider, and PriorState's are long closed by now, so this
	// opens its own and closes them again - exactly what AfterApply already
	// does below and for the same reason. Only when there is a record
	// store to write to: a run with no record_store pays nothing.
	var provs *projectionProviders
	if r.recordStore != nil && r.liveConfig != nil {
		provs = r.afterApplyProviders(r.liveConfig, finalState, schemas)
	}

	var provAccess projection.Providers
	if provs != nil {
		provAccess = provs
	}

	diags = diags.Append(projection.WriteBack(ctx, projection.WriteBackRequest{
		Store:               r.recordStore,
		Retry:               r.retryCfg,
		Backend:             r.recordBackend,
		PriorVersions:       r.recordVersions,
		EnvelopeVersions:    r.envelopeVersions,
		RecordFallbackAddrs: r.recordFallbackAddrs,
		UnmarkedApplyAddrs:  r.unmarkedApplyAddrs,
		Providers:           provAccess,
		FinalState:          finalState,
		Schemas:             schemas,

		// Issue #854's replace signal, derived by the caller from the
		// plan this apply ran (backend/local's replacedInstances). It is
		// passed straight through: this runner has no plan of its own and
		// must not invent one.
		ReplacedAddrs: replaced,

		// Issue #938's companion signal, derived by the caller from the
		// same plan and passed straight through for the same reason: the
		// apply that closes a crashed create_before_destroy replace moves
		// no recorded identity and schedules no replace, so this is the
		// only evidence it destroyed anything.
		DestroyedDeposed: deposedDestroys,

		// Issues #270 and #353's halves both need Config: the located half
		// asks the `markers "record"` selection, and the provisioned half
		// asks whether this instance's resource block declares a
		// create-time provisioner - neither is answerable from the final
		// state alone.
		Config: r.liveConfig,

		// GitHub issue #2135: a record of an azurerm identity holds its
		// subscription_id, answered from Config's provider block or, for a
		// block that names none, from this - the environment identity
		// resolution was given (live_plan.go), read by the same function.
		Cloud: liveRecordCloud(),

		// Issue #349's half. The apply just settled these values, and this
		// is the moment stock writes them into its state file.
		RootOutputStore: r.rootOutputStore,

		// Issue #1371: a destroy of the whole estate deletes its recorded
		// outputs, so another estate cannot read a destroyed estate's
		// values. Derived by the caller from the plan, like the two above.
		WholeDestroy: wholeDestroy,
	}))

	if provs != nil {
		diags = diags.Append(provs.close(ctx))
	}

	// choudoufu#2213: only once the records are written, and only warnings.
	if !diags.HasErrors() {
		diags = diags.Append(publishOutputsState(ctx, r.liveConfig, r.rootOutputStore, r.publishWorkspace))
	}
	// GitHub issue #2393: what the SSM secrets store announced while the
	// apply wrote - an advanced-tier value, a waived contract assertion -
	// as warnings in the run's own output, -json included.
	return diags.Append(projection.SSMSecretsDiagnostics(r.rawStore))
}

// WriteInstance implements [backendLocal.LiveRun]: GitHub issue #1944's
// mid-apply write of one instance's record, [projection.WriteInstance] with
// the same store, versions and plan signals [liveRunner.WriteBack] passes.
// No providers: the one half that needs them, residue, is the final pass's.
func (r *liveRunner) WriteInstance(ctx context.Context, state *states.State, addr addrs.AbsResourceInstance, schemas *tofu.Schemas, replaced []addrs.AbsResourceInstance, deposedDestroys []projection.DeposedDestroy) tfdiags.Diagnostics {
	if r.recordStore == nil {
		return nil
	}
	return projection.WriteInstance(ctx, projection.WriteBackRequest{
		Store:               r.recordStore,
		Retry:               r.retryCfg,
		Backend:             r.recordBackend,
		PriorVersions:       r.recordVersions,
		EnvelopeVersions:    r.envelopeVersions,
		RecordFallbackAddrs: r.recordFallbackAddrs,
		UnmarkedApplyAddrs:  r.unmarkedApplyAddrs,
		FinalState:          state,
		Schemas:             schemas,
		ReplacedAddrs:       replaced,
		DestroyedDeposed:    deposedDestroys,
		Config:              r.liveConfig,
		Cloud:               liveRecordCloud(),
		Only:                &addr,
	})
}

// afterApplyProviders opens the providers a step after the apply reaches
// the live system through, configured from the same provider-configuration
// reads PriorState made. The plan's providers are closed by then, and a
// fresh [projectionProviders] with no reads behind it cannot configure a
// provider block that reads a data source: its static evaluation stops at
// "Dynamic value in static context" and the step fails for every instance
// the provider serves.
//
// The data-source values are PriorState's, the ones this run's plan was
// built from. The managed values start from PriorState's too and take each
// instance's applied value from finalState where it has one, so a provider
// block that reads a managed value (`host = aws_eks_cluster.this.endpoint`)
// is configured against the object the apply left, the way stock's apply
// graph configures it. A nil finalState or schemas keeps PriorState's
// values alone.
func (r *liveRunner) afterApplyProviders(config *configs.Config, finalState *states.State, schemas *tofu.Schemas) *projectionProviders {
	provs := newProjectionProviders(config, r.lib)
	provs.providerDataResults = r.providerDataResults
	managed := make(map[string]cty.Value, len(r.providerManagedResults))
	for addr, val := range r.providerManagedResults {
		managed[addr] = val
	}
	for addr, val := range appliedManagedValues(finalState, schemas) {
		managed[addr] = val
	}
	if len(managed) > 0 {
		provs.providerManagedResults = managed
	}
	return provs
}

// appliedManagedValues is every current managed object in state, decoded
// with its own provider's schema, keyed by absolute instance address: the
// shape [liveProviderDataReads] returns its managed values in. An instance
// whose schema is missing or whose object does not decode is left out, and
// a provider block that needed it keeps PriorState's value.
func appliedManagedValues(state *states.State, schemas *tofu.Schemas) map[string]cty.Value {
	if state == nil || schemas == nil {
		return nil
	}
	out := make(map[string]cty.Value)
	for _, mod := range state.Modules {
		for _, res := range mod.Resources {
			if res.Addr.Resource.Mode != addrs.ManagedResourceMode {
				continue
			}
			schema, _ := schemas.ResourceTypeConfig(res.ProviderConfig.Provider, addrs.ManagedResourceMode, res.Addr.Resource.Type)
			if schema == nil || schema.Block == nil {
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

// liveRecordCloud is the [identity.CloudContext] a record write answers a
// provider-configuration identity component from (GitHub issue #2135): the
// one identity resolution is given in live_plan.go, so a record and the
// identity route read ARM_SUBSCRIPTION_ID through the same function.
func liveRecordCloud() identity.CloudContext {
	return identity.CloudContext{SubscriptionID: azsweep.EnvSubscriptionID(os.Getenv), Environment: azsweep.EnvEnvironment(os.Getenv)}
}

// AfterApply implements [backendLocal.LiveRun]: the untag verb's
// apply-time release, run once a real apply - never a plan - has finished
// changing the live system. See this type's untagGroups field for why the
// work was captured during PriorState rather than computed here, and
// internal/live/untag for the release itself.
//
// The providers PriorState listed through are already closed by the time
// this runs (see this file's "The provider double-launch" doc comment), so
// this launches its own, exactly the way [livePolicyReconcile]'s
// caller already does for the same reason - and closes it again before
// returning, since nothing after this point needs it.
func (r *liveRunner) AfterApply(ctx context.Context) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics

	// GitHub issue #1184: which of this run's Kubernetes deletes the
	// cluster accepted and has not finished. One warning or nothing, never
	// an error, and no request at all when the plan deleted nothing there.
	// See live_apply_kubernetes_held.go.
	if r.resolver != nil {
		diags = diags.Append(liveHeldKubernetesDeletes(ctx, r.labelListSweepers, r.sweeperDeletes, r.resolver.Estate))
	}

	if len(r.untagGroups) == 0 {
		return diags
	}

	// One configured provider per provider configuration that found a
	// target, each releasing only what it found (GitHub issue #1657). A
	// configuration that cannot be used fails its own targets and no
	// others.
	provs := r.afterApplyProviders(r.untagConfig, nil, nil)
	result := &untag.Result{Key: r.untagKey}
	for _, g := range r.untagGroups {
		if g.Provider.Provider.Type == "" {
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"No provider configuration for the apply-time tag release",
				fmt.Sprintf(
					"GitHub issue #67's undeclared_tagged = \"untag\" verb has %d resource(s) to release %q from (%s), but the sweep did not record which provider configuration found them, and releasing through any other one could report a release that did not happen. Nothing was changed; the resources involved are still live and still carry the tag. This is a bug (GitHub issue #1657).",
					len(g.Targets), r.untagKey, untagTargetList(g.Targets),
				),
			))
			continue
		}
		provider, err := provs.ConfiguredProvider(ctx, g.Provider)
		if err != nil {
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"Provider unavailable for the apply-time tag release",
				fmt.Sprintf(
					"GitHub issue #67's undeclared_tagged = \"untag\" verb has %d resource(s) to release %q from, but provider %s could not be used to release it: %s. Nothing was changed; the resources involved are still live and still carry the tag.",
					len(g.Targets), r.untagKey, g.Provider, err,
				),
			))
			continue
		}
		// The cluster client, when this configuration is a Kubernetes one,
		// is the sweep's own for the same configuration (GitHub issue
		// #1656): a manifest-shape orphan's markers are released by an API
		// patch through it.
		groupResult, releaseDiags := untag.Release(ctx, provider, liveUntagCluster(r.labelListSweepers, g.Provider), r.untagKey, r.untagValue, g.Targets)
		diags = diags.Append(releaseDiags)
		if groupResult != nil {
			result.Outcomes = append(result.Outcomes, groupResult.Outcomes...)
		}
	}
	diags = diags.Append(provs.close(ctx))

	if len(result.Outcomes) > 0 {
		r.view.Policy(liveReleasedReport(result))
	}

	return diags
}

// estateName settles which estate this run is about, from the live
// block or from the tofu-estate tags the configuration stamps.
//
// Unlike "choudoufu live-plan", where no estate name is a warning and the run
// degrades into one that finds nothing and stamps nothing, here it is an
// error. The live block is an explicit statement that this configuration
// has no state, and the only thing standing in for state is the markers; a
// run that proceeded without an estate name would create live resources
// carrying no ownership record, which the next run would report as foreign.
// That is not a degraded live run, it is a broken estate.
func (r *liveRunner) estateName(ctx context.Context, config *configs.Config) (string, tfdiags.Diagnostics) {
	estate, declared, diags := liveEstateFor(ctx, r.settings.Estate, config)
	if diags.HasErrors() {
		return "", diags
	}
	if estate != "" {
		return estate, diags
	}

	subject := r.settingsRange()
	switch len(declared) {
	case 0:
		return "", diags.Append(&hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "No estate named by the live block",
			Detail: fmt.Sprintf(
				"A live-markers run recovers what it owns from the ownership markers on the live resources, so every run needs the estate name those markers carry. Nothing in this configuration stamps a %s tag with a value readable from configuration alone. Name it in the %s sidecar file beside the configuration:\n\n  estate = \"my-estate\"\n\nor in the live block:\n\n  terraform {\n    live {\n      estate = \"my-estate\"\n    }\n  }",
				discovery.TagEstate, configs.LiveSidecarFilename,
			),
			Subject: subject,
		})
	case 1:
		return "", diags.Append(&hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Invalid estate name in configuration",
			Detail: fmt.Sprintf(
				"The configuration stamps %s = %q, which does not match the marker grammar in live/MARKERS.md, so it cannot name this estate. Set a valid name with the live block's estate argument.",
				discovery.TagEstate, declared[0],
			),
			Subject: subject,
		})
	default:
		return "", diags.Append(&hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Several estates named by the configuration",
			Detail: fmt.Sprintf(
				"Resources in this configuration stamp %s with %s. An estate is the unit of ownership and a run covers exactly one. Set the live block's estate argument to say which.",
				discovery.TagEstate, joinAnd(quoteAll(declared)),
			),
			Subject: subject,
		})
	}
}

// settingsRange is what a diagnostic about the estate points at: the "estate"
// argument when the block wrote one, and the block header otherwise.
//
// In practice the three callers in estateName always land on the header,
// because an estate argument that named something usable would have settled
// the name before they ran. The argument case is here so that the rule is the
// one stated on [configs.Live.EstateRange] rather than one this file happens
// to get away with.
func (r *liveRunner) settingsRange() *hcl.Range {
	if r.settings == nil {
		return nil
	}
	if r.settings.EstateSet {
		return r.settings.EstateRange.Ptr()
	}
	return r.settings.DeclRange.Ptr()
}

func joinAnd(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	}
	out := ""
	for i, n := range names[:len(names)-1] {
		if i > 0 {
			out += ", "
		}
		out += n
	}
	return out + " and " + names[len(names)-1]
}

// cacheVouchTypesFor is issue #692's answer to "which types should the
// listing pass vouch for": the resource types the state cache holds
// instances of AND the run's resolutions make concrete - the client-named
// majority whose per-instance reads a cache hit wants to skip. Sorted so
// the discovery request is deterministic; nil when there is no cache,
// which is also the request field's "no extra listing" value.
func cacheVouchTypesFor(cache *states.State, resolutions []identity.Resolution) []string {
	if cache == nil {
		return nil
	}
	cached := map[string]bool{}
	for _, mod := range cache.Modules {
		for _, rsc := range mod.Resources {
			cached[rsc.Addr.Resource.Type] = true
		}
	}
	types := map[string]bool{}
	for _, res := range resolutions {
		if !liveClassTable[res.Class].cacheVouch {
			continue
		}
		if t := res.Addr.Resource.Resource.Type; cached[t] {
			types[t] = true
		}
	}
	out := make([]string, 0, len(types))
	for t := range types {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// cacheVouchSightings hands the sandboxed vouch pass's own product
// ([discovery.Result.CacheVouchSightings]) to the projection, nil-safely.
// The pass is hermetic - the sightings never ride through Unclaimed, which
// also holds a CollectUnclaimed account sweep's population and everything
// the foreign report renders (review findings on #734/#737) - and it is
// partitioned by the provider configuration each pass listed through
// (issue #745), which the projection matches against each instance's own
// provider address.
func cacheVouchSightings(disco *discovery.Result) projection.VouchSightings {
	if disco == nil {
		return nil
	}
	return disco.CacheVouchSightings
}

// EnvReads overrides the live block's "reads" argument for one run:
// "selective" or "full", any other value ignored with a warning. The
// same layering [EnvStateCache] already has - the block sets estate
// policy, the environment wins for the session running it.
const EnvReads = "CHOUDOUFU_READS"

// readsPolicyFor resolves issue #732's reads toggle: the environment
// override first, then the live block's argument, then the default,
// which is "selective" - the maintainer's ruling is that live-backend
// behaviors default on, with this argument as the off switch.
func readsPolicyFor(configured string) string {
	switch v := os.Getenv(EnvReads); v {
	case "selective", "full":
		return v
	case "":
	default:
		log.Printf("[WARN] live: %s=%q is not a reads policy (\"selective\" or \"full\"); using the configuration's setting", EnvReads, v)
	}
	if configured == "full" {
		return "full"
	}
	return "selective"
}
