// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package dataread

import (
	"context"
	"fmt"
	"sort"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/lang"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
)

// Options is what a caller may tell the analysis about the world outside
// the configuration. Everything is optional; the zero value analyzes with
// the configuration alone.
type Options struct {
	// ServingProviders widens a scoped analysis's provider boundary from
	// the providers this configuration manages a live object through to
	// every provider whose own schema serves live objects (tier 1). A
	// provider block's data source whose provider only configures another
	// provider (an EKS cluster read to configure kubernetes) is then read,
	// while a provider that serves none (one that runs a local program)
	// stays out. live-import sets it: configuring a provider is a
	// precondition of every read it makes, and stock plans read the same
	// source on every run.
	ServingProviders bool

	// Schemas are the provider's managed resource type schemas, the same
	// map every resolution caller already has ([identity.Context.Schemas]).
	// The analysis probes identity resolution to learn which data sources
	// it demands, and the probe should admit the same types the real
	// resolution will, or a type the schemas admit would hide the demand
	// behind its own refusal.
	Schemas map[string]providers.Schema

	// SkipManagedProjection turns issue #193's managed-argument projection
	// OFF. The projection is ON by default, because it is now complete on
	// both halves: [Analyze] classifies a projectable managed reference and
	// [Read] materializes its value, so a configuration this classifies as
	// readable is one the read phase then reads. While only the
	// classification existed the polarity was the other way round, since a
	// live-check saying "no configuration edit is needed" for a plan that
	// then refuses is worse than the refusal it replaced.
	//
	// This is not a product switch. It exists so a measurement can compute
	// the class's own contribution with and without it, and so this
	// package's tests can assert both sides of the rule from one fixture.
	// See managedproj.go for what is and is not projected.
	SkipManagedProjection bool

	// Scope is which resource blocks a -target / -exclude run leaves in the
	// plan graph (GitHub issue #352), handed straight to the resolution
	// probe below. Demand is read off that probe's own refusals, so a data
	// source demanded only by a resource the run is not acting on is never
	// classified here and never read - which is what stock OpenTofu does
	// with it too, since targeting removes the demander and the data source
	// it pulled in together.
	//
	// Nil is the default and means every block is in scope, which is every
	// untargeted run and every offline caller. See [identity.Scope].
	Scope identity.Scope

	// ProviderManagedTypes is which managed resource types each provider's
	// own schema declares, keyed by provider - the cross-check half of
	// [LiveProviders]' derivation, and the reason a `required_providers`
	// entry cannot vote a provider into the live set on the strength of a
	// type that provider does not serve.
	//
	// Nil, or a provider absent from it, means "this run has no schema for
	// that provider" and skips the cross-check for it rather than refusing
	// on it. See [LiveProviders].
	ProviderManagedTypes map[addrs.Provider]map[string]bool

	// LiveManagedResults is a real, narrow live read of specific managed
	// resource instances - [projection.ReadInstances]'s own output shape,
	// keyed by absolute instance address - that a caller performed AHEAD of
	// this call, after a first, plain analysis named which instances it
	// needed. It answers a managed-resource reference [managedProj] cannot
	// project from the block's own literal arguments (an attribute the body
	// does not set, such as an "id" that only the provider assigns), for
	// the one instance a caller actually read and no other. See
	// [managedProjector.liveManaged].
	//
	// Nil is the default, and every existing caller gets it: a managed
	// reference this cannot answer keeps refusing exactly as it always has,
	// carrying the same [configs.RefusedReference] a caller can read to
	// learn what a live read would need to name (see
	// [identity.DemandedManagedReads], which reads any [tfdiags.Diagnostics]
	// this package's own evaluation raises, not only identity's own).
	LiveManagedResults map[string]cty.Value

	// Demand names data sources a caller asks to have read whether or not
	// identity resolution's probe refuses on them: live-import's pairing,
	// whose ids are built from a data source (a name suffix from the
	// caller's subscription) the probe does not always reach. Each goes
	// through the same classification as a probed one, so a source whose
	// arguments are not known before the plan, or whose provider is outside
	// the run's boundary, is refused here and never read.
	Demand []Demand
}

// Demand is one data source a caller asks for ([Options.Demand]).
type Demand struct {
	Module   addrs.Module
	Resource addrs.Resource
	NeededBy string
}

// Source is one data resource block the analysis classified: demanded by an
// identity-bearing position (directly, or transitively through another data
// source), and either readable before the plan or refused with a reason.
type Source struct {
	// Module is the module path declaring the block, unkeyed.
	Module addrs.Module

	// Resource is the module-relative data resource address.
	Resource addrs.Resource

	// Config is the declaring block.
	Config *configs.Resource

	// NeededBy names what demanded this source: the identity-bearing
	// identifier whose evaluation referenced it, or the demanding data
	// source for a transitive dependency.
	NeededBy string

	// TfeOutputs marks a tfe_outputs source. It goes through the same
	// eligibility pipeline as a same-stack source. Credential presence
	// itself is not an eligibility question - the maintainer's ruling on
	// #181 (eligibility models the owner, consistent with stage 1's
	// treatment of the aws provider block): a token argument, TFE_TOKEN, or
	// a CLI credentials entry is assumed to exist for the owner running
	// this, and its actual absence surfaces as a read-time refusal under
	// [SummaryCrossStackOutputsUnavailable] instead (see [reader.readSource]
	// in read.go).
	TfeOutputs bool

	// RemoteState marks a terraform_remote_state source. #179 stage 3 gives
	// it the same eligibility pipeline a same-stack source gets: its own
	// arguments (the backend type, its config object, the workspace) must
	// be statically evaluable, the same rules 1/2/4 any data source draws.
	// Backend credentials are assumed present for eligibility, the same
	// ruling [Source.TfeOutputs] documents; an absent, unreachable, or
	// undecodable backend refuses honestly at read time under
	// [SummaryCrossStackStateUnavailable].
	RemoteState bool

	// EstateOutputs marks a terraform_estate_outputs source (GitHub issues
	// #1371 and #1575): another estate's recorded root outputs, read through
	// the builtin terraform provider from this run's own record store. It
	// goes through the same eligibility pipeline a same-stack source does -
	// its estate and names arguments must be statically evaluable - and is
	// exempt from the provider boundary for the reason the other two
	// cross-stack flavors are (see [Source.crossStack]). A missing grant, an
	// unrecorded output, or a store this run could not open refuses at read
	// time in the record store's own words: [reader.callRead] passes the
	// provider's diagnostics through rather than rewording them.
	EstateOutputs bool

	// Eligible reports that the phase can read this source before the plan:
	// static arguments and count/for_each, a statically configurable
	// provider, and no managed-resource dependency.
	Eligible bool

	// OutOfScope marks a source this run's -target / -exclude leaves out of
	// the plan graph (GitHub issue #352). It is ineligible, and it is the one
	// kind of ineligible source that never stops a run even under [Read]'s
	// otherwise-fatal contract: a block the plan will not act on is not a
	// hole in the identity map, it is a block outside this run entirely, and
	// refusing over one would turn every -target run into a refusal of the
	// configuration's untargeted half. Reading it anyway is the thing that
	// would be wrong - it puts a prior value in front of a diff whose other
	// side the plan never computes.
	OutOfScope bool

	// PerInstance reports that at least one of this block's own arguments -
	// directly, or inside a nested block - reads this same block's own
	// count.index or each.key/each.value. That is ordinary per-block
	// repetition scoping, the same scoping every resource and data block
	// gets in stock OpenTofu (internal/tofu/evaluate.go's
	// evaluationStateData.GetCountAttr/GetForEachAttr, bound per instance
	// from the block's own expansion), not a dynamic value: each instance's
	// key or value is known the moment the block's own count/for_each is
	// known, the same round this analysis already evaluates it in.
	//
	// It means instances of this block can have genuinely different
	// arguments, so [Read] cannot share one provider answer across every
	// instance the way it does for a block whose arguments are
	// instance-invariant; it reads each instance separately instead, with
	// that instance's own count.index or each.key/each.value bound - one
	// provider call per instance, the same cost stock OpenTofu's own
	// per-instance data-source read already pays
	// (internal/tofu/node_resource_abstract_instance.go, readDataSource).
	PerInstance bool

	// ReasonSummary and ReasonDetail are the refusal for an ineligible
	// source: ReasonSummary is one of this package's Summary constants and
	// ReasonDetail the class-specific sentence.
	ReasonSummary string
	ReasonDetail  string

	// Deps are the data sources this one references, directly, through
	// locals, in depends_on, or - since #212 - through a module-call
	// variable that reaches back into an ancestor module's own data source:
	// Dep.Module names the DECLARING module, which is this Source's own
	// Module for an ordinary same-module reference and an ancestor's for a
	// cross-module one. These are the edges the topological read order
	// follows. Sorted.
	Deps []SourceDep
}

// SourceDep is one dependency edge: the module and resource of a data
// source [Source.Deps]'s owner references. Module can differ from the
// referencing Source's own Module - see [Source.Deps]'s doc.
type SourceDep struct {
	Module   addrs.Module
	Resource addrs.Resource
}

func (d SourceDep) key() string { return sourceKey(d.Module, d.Resource) }

// crossStack reports that this source is one of the separately-ruled
// cross-stack read classes: #179's stages 2 and 3 (tfe_outputs,
// terraform_remote_state) and #1575's terraform_estate_outputs. Each is read
// through a provider no estate manages objects through, and each is
// nonetheless a deliberate remote, read-only class of this phase - see
// [ReadableProviders] for why [LiveProviders]' boundary does not apply to
// them.
func (s *Source) crossStack() bool {
	return s != nil && (s.TfeOutputs || s.RemoteState || s.EstateOutputs)
}

// boundaryExempt reports whether the provider boundary exempts this source
// for a demand class: rootOutputs selects the root-output class, false the
// identity and provider-configuration classes.
//
// tfe_outputs and terraform_remote_state are exempt in every class.
// terraform_estate_outputs is exempt for identity (GitHub issue #1575) and
// for provider configuration (GitHub issue #2462): both want the other
// estate's current recorded value, which is the value the plan's own read of
// the same block takes from the same store. A provider block that sets its
// host from another estate's cluster endpoint is configured before the plan
// from the value the plan itself would configure it with.
//
// The root-output class stays confined. A root output's prior value is this
// estate's OWN recorded output (internal/live/projection's
// ReadRootOutputValues), and re-deriving it from another estate's current
// record would show "no changes" for an output this estate has never
// applied - the prior must be what this estate recorded, not what the other
// estate holds now.
func (s *Source) boundaryExempt(rootOutputs bool) bool {
	if s == nil {
		return false
	}
	if s.EstateOutputs && rootOutputs {
		return false
	}
	return s.crossStack()
}

// EstateOutputsTypeName is the builtin terraform provider's cross-estate
// output reader, internal/builtin/providers/tf's EstateOutputsTypeName. It is
// repeated rather than imported because that package pulls in every state
// backend; TestEstateOutputsTypeNameMatchesTheProvider holds the two
// equal.
const EstateOutputsTypeName = "terraform_estate_outputs"

// isEstateOutputsType reports whether typeName is the
// terraform_estate_outputs data source's. The type name alone is not enough: a module could bind the name to
// a provider of its own, and only the builtin terraform provider's source
// reads the record store. That check is the caller's (see
// [analyzer.classify]), because it needs the declaring module.
func isEstateOutputsType(typeName string) bool { return typeName == EstateOutputsTypeName }

// Analysis is [Analyze]'s result: every demanded data source, classified,
// with the readable ones in an order that reads dependencies first.
type Analysis struct {
	sources map[string]*Source

	// order holds every demanded source, dependencies before dependents -
	// the property [Read] relies on. Deterministic across runs.
	order []*Source

	// projectManaged records whether this analysis classified with #193's
	// managed-argument projection. [Read] reads it rather than taking its
	// own option, so the read phase can never project where the analysis
	// did not, nor refuse where the analysis promised.
	projectManaged bool

	// scoped records that this analysis's demand is SCOPED rather than
	// fatal: a source it cannot read costs the one value that wanted it and
	// nothing else. [AnalyzeRootOutputs] sets it and [Analyze] does not, and
	// the read phase reads it off the analysis rather than taking its own
	// flag, for [Analysis.projectManaged]'s exact reason - the contract a
	// source was classified under and the contract it is read under must be
	// the same one. See outputs.go's header for why the two demand classes
	// have opposite contracts.
	scoped bool

	// serving mirrors [Options.ServingProviders].
	serving bool

	// rootOutputs records that [AnalyzeRootOutputs] built this analysis. Of
	// the two scoped classes it is the one that keeps
	// terraform_estate_outputs behind the provider boundary; see
	// [Source.boundaryExempt].
	rootOutputs bool

	// liveManaged carries [Options.LiveManagedResults] from classification
	// through to [read], the same way [projectManaged] does: the read phase
	// reads it off the analysis rather than taking its own option, so the
	// two can never disagree about which live values a managed reference
	// may answer from.
	liveManaged map[string]cty.Value

	// managedRefusals is every diagnostic [analyzer.classify] raised over a
	// managed-resource reference this analysis could not project, in the
	// same [configs.RefusedReference]-carrying shape identity's own
	// resolution raises one in. See [Analysis.ManagedRefusals].
	managedRefusals tfdiags.Diagnostics

	// providerManagedRefusals is the subset of managedRefusals raised by a
	// PROVIDER BLOCK's own argument rather than by a data source's (GitHub
	// issue #1113). See [Analysis.ProviderManagedRefusals].
	providerManagedRefusals tfdiags.Diagnostics
}

// ManagedRefusals returns every diagnostic this analysis raised over a
// managed-resource reference [managedProjector] could not answer from a
// block's own literal arguments - the [configs.RefusedReference]-carrying
// diagnostics [identity.DemandedManagedReads] already knows how to read,
// regardless of which resolution pass raised them.
//
// This is the seam a caller uses to close issue #187's fixpoint one layer
// higher than identity's own second pass: analyze once, hand any managed
// refusals here to [identity.DemandedManagedReads] alongside a resolution
// that has already settled the demanded instances' own identities,
// [projection.ReadInstances] the few instances actually named, supply the
// result as [Options.LiveManagedResults], and analyze again. Nil when
// nothing here was blocked on a managed resource, which is every
// configuration this package classified before this method existed.
func (a *Analysis) ManagedRefusals() tfdiags.Diagnostics {
	if a == nil {
		return nil
	}
	return a.managedRefusals
}

// ProviderManagedRefusals returns the managed-resource refusals a provider
// block's own arguments raised, directly (`host =
// aws_eks_cluster.this.endpoint`) or through a module output (`host =
// module.eks.cluster_endpoint`). Every one is also in
// [Analysis.ManagedRefusals], so a caller reading only that list reads
// these instances too; this one exists because the maintainer's ruling on
// GitHub issue #1113 gives a failed read of one of THESE instances a
// different cost. A cluster the provider block reads that does not exist
// yet configures nothing, which is stock's order; a cluster that exists and
// could not be read is an error, because unreachable must never be
// reported as empty. Only [AnalyzeProviderConfigs] records any.
func (a *Analysis) ProviderManagedRefusals() tfdiags.Diagnostics {
	if a == nil {
		return nil
	}
	return a.providerManagedRefusals
}

// Demands reports that this analysis asks for any read at all: a data
// source ([Analysis.Empty] is false) or a managed instance
// ([Analysis.ManagedRefusals] is not empty). It is the gate a caller uses
// to decide whether the phase costs anything, where Empty answers only for
// data sources - and a provider block that reads a managed value with no
// data source between them (GitHub issue #1113) demands a read Empty
// cannot see.
func (a *Analysis) Demands() bool {
	return !a.Empty() || len(a.ManagedRefusals()) > 0
}

// Scoped reports that this analysis's demand is scoped rather than fatal -
// see [Analysis.scoped]. Exported so a test can assert which contract an
// analysis carries without reaching into the struct.
func (a *Analysis) Scoped() bool { return a != nil && a.scoped }

// Empty reports that identity resolution demands no data sources at all,
// which is every configuration that worked before this phase existed: the
// phase then costs nothing.
func (a *Analysis) Empty() bool { return a == nil || len(a.order) == 0 }

// Demanded returns every demanded source, dependencies before dependents.
func (a *Analysis) Demanded() []*Source {
	if a == nil {
		return nil
	}
	return a.order
}

// SourceFor returns the classification for one data resource, when it was
// demanded.
func (a *Analysis) SourceFor(module addrs.Module, res addrs.Resource) (*Source, bool) {
	if a == nil {
		return nil, false
	}
	src, ok := a.sources[sourceKey(module, res)]
	return src, ok
}

func sourceKey(module addrs.Module, res addrs.Resource) string {
	return module.String() + "\x00" + res.String()
}

// moduleLabel names a module for a refusal sentence: "the root module" or
// "module.a.b", matching how a user would name it in configuration.
func moduleLabel(module addrs.Module) string {
	if len(module) == 0 {
		return "the root module"
	}
	return module.String()
}

// maxForEachAliasDepth bounds how many locals or merge() arguments
// [analyzer.forEachDataRefs] will chase through before giving up, the same
// backstop [maxStaticDecomposeDepth] gives resolve.go's own version of this
// walk (internal/live/identity/localvalue.go) - a defensive bound against a
// pathological or self-referential chain, not a limit ordinary
// configurations approach.
const maxForEachAliasDepth = 16

// scanForEachDataRefs finds every data-source reference reachable from ANY
// resource block's own for_each meta-argument, across every module in the
// tree, and classifies each one demanded - independent of whatever the
// diagnostic-probing loop in [Analyze] would or would not have found on its
// own.
//
// It exists because [resolver.forEachExpansion] (resolve.go) recovers from
// a for_each whose KEYS are statically known but whose VALUES are not by
// discarding the whole-value evaluation's diagnostics and building a
// "keyOnly" expansion instead (#178's key-set fix, in localvalue.go's
// staticForEachKeys/objectConsKeys) - deliberately: a resource reference
// buried in one value must not refuse the whole block when only the key
// set is needed to enumerate instances. The diagnostic that discarding
// throws away is exactly the one [demandRoots] otherwise relies on to
// discover a data source reference. A configuration that reads
// each.key alone never needed it. One whose own identity-bearing
// argument reads each.value - govuk-infrastructure's
// aws_security_group_rule.postgres_from_eks_workers is the corpus's one
// confirmed instance, #209 - needs the discarded value's data source read
// before the plan exactly as much as a direct reference would, and had no
// way to ask for it: by the time each.value is evaluated, the object
// constructor that named the data source is gone, replaced by an opaque
// per-instance value with no attribute named "value" at all (see
// resolve.go's expansion.keyOnly and #213, which turned that shape's
// raw HCL "Unsupported attribute" into the cleaner but still
// data-source-silent "Dynamic value in static context").
//
// This does not need resolve.go to change at all: once the source found
// here is read, [Read] populates [identity.Context.DataResults] with its
// real value, the for_each's whole-value evaluation succeeds on
// resolve.go's ordinary first attempt (the value is now wholly known,
// never a placeholder), eachValues is populated the regular way, and
// each.value resolves like any other for_each over a static map - no
// keyOnly fallback, no special-casing, because the expression that used to
// fail now simply does not.
//
// Only the shapes [resolver.staticForEachKeys] itself recognizes are
// walked - an object constructor, one level of local aliasing, or merge()
// of such - because those are exactly the shapes that can reach the
// keyOnly fallback in the first place; a for_each in any other shape either
// evaluates as a whole (a direct data reference stays visible to
// [demandRoots] the ordinary way, see aws_security_group_rule's own
// asset-master-efs/elasticsearch/shared_docdb/licensify_docdb siblings in
// the same corpus file) or fails outright with no fallback to swallow its
// diagnostic. Module-call variable aliasing (for_each = var.name reaching a
// literal in a calling module) is not chased: unlike [staticForEachKeys],
// which the resolver runs per instance and can therefore navigate to the
// exact calling module instance, this scan runs once over the static
// module tree with no instance in hand, and no such shape appeared in the
// corpus scan that measured #209 (only a same-module local and a same-file
// object literal did). A for_each aliased that way keeps today's behavior:
// undetected, exactly as every other unrecognized shape here is left
// alone.
func (an *analyzer) scanForEachDataRefs() {
	an.walkModulesForForEach(an.cfg)
}

func (an *analyzer) walkModulesForForEach(cfg *configs.Config) {
	if cfg == nil || cfg.Module == nil {
		return
	}
	mod := cfg.Module
	resources := make([]*configs.Resource, 0, len(mod.ManagedResources)+len(mod.DataResources))
	for _, rc := range mod.ManagedResources {
		resources = append(resources, rc)
	}
	for _, rc := range mod.DataResources {
		resources = append(resources, rc)
	}
	sort.Slice(resources, func(i, j int) bool { return resources[i].Addr().String() < resources[j].Addr().String() })

	for _, rc := range resources {
		if rc.ForEach == nil {
			continue
		}
		// GitHub issue #352. This scan is the one demand path that does not
		// run through the resolution probe, so the probe's own scope filter
		// cannot reach it: a for_each map-value reference never surfaces as
		// a diagnostic at all (see this function's caller). Filtered here
		// instead, on the same rule and against the same set, so a block the
		// plan graph dropped does not pull a data source into the read phase
		// on its own.
		if an.scope != nil && !an.scope(addrs.ConfigResource{Module: cfg.Path, Resource: rc.Addr()}) {
			continue
		}
		for _, res := range an.forEachDataRefs(mod, rc.ForEach, 0) {
			// The block's own for_each over its own data source's
			// nonexistent-instance shape (for_each = data.x.y ranging over
			// itself) cannot occur - a data block cannot reference its own
			// for_each in its own for_each - so no self-dependency guard is
			// needed the way [classify]'s own "record" callback needs one.
			an.classify(cfg.Path, res, fmt.Sprintf("%s's for_each", rc.Addr().String()))
		}
	}

	names := make([]string, 0, len(cfg.Children))
	for name := range cfg.Children {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		an.walkModulesForForEach(cfg.Children[name])
	}
}

// forEachDataRefs finds every data-source reference in expr's object-value
// positions, following the same shapes [resolver.staticForEachKeys] chases
// in resolve.go before deciding a for_each's keys are knowable regardless
// of its values: parentheses, one level of local aliasing within mod, and
// merge() of any of those. Anything else - a for-expression, a function
// other than merge, a bare data reference with no surrounding object
// constructor - is left alone, matching that function's own "not
// applicable" behavior for a shape it does not recognize; those shapes
// either already surface their data reference through the ordinary
// diagnostic-probing path or genuinely have none to find.
func (an *analyzer) forEachDataRefs(mod *configs.Module, expr hcl.Expression, depth int) []addrs.Resource {
	if depth > maxForEachAliasDepth {
		return nil
	}
	if paren, ok := expr.(*hclsyntax.ParenthesesExpr); ok {
		return an.forEachDataRefs(mod, paren.Expression, depth+1)
	}
	if trav, diags := hcl.AbsTraversalForExpr(expr); !diags.HasErrors() && len(trav) == 2 && trav.RootName() == "local" {
		if nameStep, ok := trav[1].(hcl.TraverseAttr); ok {
			if local, ok := mod.Locals[nameStep.Name]; ok {
				return an.forEachDataRefs(mod, local.Expr, depth+1)
			}
		}
	}
	if call, ok := expr.(*hclsyntax.FunctionCallExpr); ok && call.Name == "merge" {
		var out []addrs.Resource
		for _, arg := range call.Args {
			out = append(out, an.forEachDataRefs(mod, arg, depth+1)...)
		}
		return out
	}
	obj, ok := expr.(*hclsyntax.ObjectConsExpr)
	if !ok {
		return nil
	}
	seen := map[string]bool{}
	var out []addrs.Resource
	for _, item := range obj.Items {
		for _, trav := range item.ValueExpr.Variables() {
			if trav.RootName() != "data" {
				continue
			}
			ref, diags := addrs.ParseRef(trav)
			if diags.HasErrors() {
				continue
			}
			res, ok := DataSubject(ref.Subject)
			if !ok {
				continue
			}
			key := res.String()
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, res)
		}
	}
	return out
}

// Analyze derives which data sources identity resolution demands and
// classifies each as readable-before-the-plan or not. It is offline: no
// provider process, no cloud call, nothing but the configuration - which is
// what lets live-check run it under its no-cloud-calls contract.
//
// Demand is discovered by probing resolution itself rather than by
// reimplementing its notion of an identity-bearing position: resolution is
// run with placeholder coverage for the data sources found so far, every
// data-source refusal it still raises names a newly demanded source (the
// structured [configs.RefusedReference] carries which), and the loop
// repeats until resolution demands nothing new. The probe's diagnostics are
// discarded - the real resolution runs later, with real values.
func Analyze(ctx context.Context, cfg *configs.Config, opts Options) *Analysis {
	a := &Analysis{sources: make(map[string]*Source), projectManaged: !opts.SkipManagedProjection, liveManaged: opts.LiveManagedResults}
	if cfg == nil || cfg.Module == nil || cfg.Module.StaticEvaluator == nil {
		return a
	}
	an := &analyzer{ctx: ctx, cfg: cfg, analysis: a, schemas: opts.Schemas, scope: opts.Scope, visiting: make(map[string]bool)}
	if a.projectManaged {
		an.proj = newManagedProjector(ctx, cfg, false, opts.LiveManagedResults)
	}

	// #209: a data source reference nested inside a for_each meta-argument's
	// own map-value literal never surfaces in a probe round's diagnostics at
	// all - see [analyzer.scanForEachDataRefs] for why - so it has to be
	// found by reading the for_each expressions directly, once, before the
	// diagnostic-driven loop below ever runs. Every source this finds is
	// classified exactly like a directly-referenced one; the loop's own
	// placeholder coverage and transitive-dependency handling apply to it
	// unchanged from here on.
	an.scanForEachDataRefs()
	for _, d := range opts.Demand {
		an.classify(d.Module, d.Resource, d.NeededBy)
	}

	placeholders := make(map[string]cty.Value)
	// Each productive round classifies at least one new source or extends
	// placeholder coverage by at least one instance; both are bounded by the
	// configuration, and the loop stops the first round that does neither.
	// The cap is a defensive backstop, not the termination rule.
	for round := 0; round < 1000; round++ {
		_, diags := identity.ResolveWith(ctx, cfg, identity.Context{
			Schemas:     an.schemas,
			DataResults: placeholders,
			Scope:       an.scope,
		})
		fresh := false
		for _, root := range an.demandRoots(diags) {
			if _, seen := a.sources[sourceKey(root.module, root.resource)]; seen {
				continue
			}
			if an.classify(root.module, root.resource, root.neededBy) != nil {
				fresh = true
			}
		}
		if !an.extendPlaceholders(placeholders) && !fresh {
			break
		}
	}
	// The identity class draws [LiveProviders]' boundary too, and it drew
	// nothing until an adversarial audit found this - the older and by far
	// the wider-reaching of the two read paths - completely unconfined. What
	// differs between the classes is the cost, not the line: a source
	// excluded here is ineligible, and [Read]'s existing fatal contract turns
	// that into a named refusal naming the data source and the provider.
	// Refusing to resolve an identity built on a local-execution data source
	// is strictly better than running that program during a plan.
	an.confineToBoundary(cfg, opts)
	return a
}

type analyzer struct {
	ctx      context.Context
	cfg      *configs.Config
	analysis *Analysis
	schemas  map[string]providers.Schema
	scope    identity.Scope
	visiting map[string]bool

	// proj is #193's managed-argument projector in its coverage-only mode,
	// or nil when [Options.SkipManagedProjection] turned it off. See
	// managedproj.go.
	proj *managedProjector
}

// recordManagedRefusal appends a managed-resource-category refusal to this
// analyzer's own [Analysis.managedRefusals], and does nothing for any other
// diagnostic. It is [liveModuleEvaluator]'s recordManagedRefusal callback
// for the one construction site (evalRecorded, below) that has an
// [*Analysis] to write into; [managedProjector] and [reader] build their
// own evaluators with a nil callback, because a refusal at their layer
// either surfaces at [evalRecorded]'s own layer already (a managed
// reference named directly by a data source's own argument) or costs
// nothing this package tracks (the read phase never classifies).
func (an *analyzer) recordManagedRefusal(d *hcl.Diagnostic) {
	if an == nil || an.analysis == nil || d == nil {
		return
	}
	if ref, isRef := d.Extra.(configs.RefusedReference); !isRef || ref.Category != configs.CategoryManagedResource {
		return
	}
	an.analysis.managedRefusals = an.analysis.managedRefusals.Append(d)
}

type demandRoot struct {
	module   addrs.Module
	resource addrs.Resource
	neededBy string
}

// demandRoots reads the newly demanded data sources out of a probe run's
// refusals: every dynamic-value refusal whose structured extra names a
// same-stack data source. Cross-stack refusals are collected too - the
// demand is real and live-check reports on it - but their classification
// never marks them readable.
func (an *analyzer) demandRoots(diags tfdiags.Diagnostics) []demandRoot {
	var roots []demandRoot
	for _, diag := range diags {
		if diag.Severity() != tfdiags.Error {
			continue
		}
		ref := tfdiags.ExtraInfo[configs.RefusedReference](diag)
		switch ref.Category {
		case configs.CategoryDataSource, configs.CategoryTfeOutputs, configs.CategoryRemoteState:
		default:
			continue
		}
		res, ok := DataSubject(ref.Subject)
		if !ok {
			continue
		}
		roots = append(roots, demandRoot{module: ref.Module, resource: res, neededBy: ref.NeededBy})
	}
	sort.Slice(roots, func(i, j int) bool {
		return sourceKey(roots[i].module, roots[i].resource) < sourceKey(roots[j].module, roots[j].resource)
	})
	return roots
}

// DataSubject extracts the containing data resource from a reference's
// subject, when it names one. Exported for the check layer, which uses it
// to map a refusal site back to the data source this analysis classified.
func DataSubject(subject addrs.Referenceable) (addrs.Resource, bool) {
	switch s := subject.(type) {
	case addrs.Resource:
		if s.Mode == addrs.DataResourceMode {
			return s, true
		}
	case addrs.ResourceInstance:
		if s.Resource.Mode == addrs.DataResourceMode {
			return s.ContainingResource(), true
		}
	}
	return addrs.Resource{}, false
}

// extendPlaceholders covers every classified source - same-stack or either
// cross-stack flavor, both now carried through the same pipeline - with an
// unknown placeholder value in every instance of its module, so the next
// probe round evaluates past it and reveals what its coverage unblocks. It
// reports whether coverage grew.
func (an *analyzer) extendPlaceholders(placeholders map[string]cty.Value) bool {
	grew := false
	for _, src := range an.analysis.order {
		for _, modInst := range an.moduleInstancesOf(src.Module) {
			key := src.Resource.Instance(addrs.NoKey).Absolute(modInst).String()
			if _, ok := placeholders[key]; !ok {
				placeholders[key] = cty.DynamicVal
				grew = true
			}
		}
	}
	return grew
}

// moduleInstancesOf enumerates the instances of one module path, expanding
// repeated module calls through [identity.ChildCallKeys] - the same key
// computation, and the same count / for_each / static dispatch order,
// resolution itself makes, so the module instances this phase reasons about
// are the module instances that exist. A call whose keys cannot be computed
// contributes nothing; lint's child-module rule is what refuses that
// configuration, not this phase.
//
// Reading call.ForEach alone was the defect here (issue #285): a count'd
// call has keyed instances, [0]..[n-1], and one unkeyed instance was
// enumerated in their place, so every dependent's module instance was named
// as no instance is - and a count = 0 call contributed one instance where
// none exists at all.
func (an *analyzer) moduleInstancesOf(module addrs.Module) []addrs.ModuleInstance {
	insts := []addrs.ModuleInstance{addrs.RootModuleInstance}
	node := an.cfg
	for _, name := range module {
		child, ok := node.Children[name]
		if !ok || child == nil || child.Module == nil {
			return nil
		}
		keys, diag := identity.ChildCallKeys(an.ctx, node, name)
		if diag != nil {
			return nil
		}
		next := make([]addrs.ModuleInstance, 0, len(insts)*len(keys))
		for _, inst := range insts {
			for _, key := range keys {
				next = append(next, inst.Child(name, key))
			}
		}
		insts = next
		node = child
	}
	return insts
}

// classify decides one demanded data source's eligibility, classifying its
// data dependencies first, and returns the stored record. Nil means the
// reference names no declared data source in that module, and the phase
// leaves it exactly as refused as it is today.
func (an *analyzer) classify(module addrs.Module, res addrs.Resource, neededBy string) *Source {
	key := sourceKey(module, res)
	if src, ok := an.analysis.sources[key]; ok {
		return src
	}
	if an.visiting[key] {
		// A cycle: the caller sees this transient record, refuses, and the
		// cycle's members each end up ineligible through propagation. The
		// record is not stored - the frame that opened this key finishes
		// its own classification and stores the real one.
		return &Source{
			Module: module, Resource: res, NeededBy: neededBy,
			ReasonSummary: SummaryNotReadable,
			ReasonDetail: fmt.Sprintf(
				"%s's value is needed to resolve the identity of %s, but it depends on itself through other data sources, and a cycle cannot be read in any order, so it cannot be read before the plan.",
				res.String(), neededBy),
		}
	}
	node := an.cfg.Descendent(module)
	if node == nil || node.Module == nil {
		return nil
	}
	rc := node.Module.DataResources[res.String()]
	if rc == nil {
		return nil
	}

	src := &Source{Module: module, Resource: res, Config: rc, NeededBy: neededBy}

	// GitHub issue #352's -target scope, checked HERE rather than over each
	// entry point's demand roots, for [analyzer.confineToBoundary]'
	// exact reason: this function recurses, and a source demanded only as
	// another source's dependency never passes through a check over the
	// roots. A -target run therefore still read an out-of-scope data source
	// that an in-scope one depended on.
	//
	// A block the plan graph does not contain is one the plan will not read,
	// so reading it here would put a value in front of a diff whose other
	// side cannot match it - the wrong-prior-value shape, one carrier over
	// from "a wrong marker outranks a missing one". The dependent's own
	// classification then refuses through ordinary dependency propagation,
	// below, which is right: a read that cannot happen cannot be depended on.
	//
	// [tofu.Context.TargetedResources], which is where the scope comes from,
	// keeps a targeted resource's dependencies transitively and over the same
	// reference edges demand follows here, so an in-scope identity's own data
	// source is in scope by construction.
	if an.scope != nil && !an.scope(addrs.ConfigResource{Module: module, Resource: res}) {
		src.OutOfScope = true
		src.ReasonSummary = SummaryOutOfScope
		src.ReasonDetail = fmt.Sprintf(
			"%s's value is needed by %s, but this run's -target or -exclude leaves %s out of the plan graph, so the plan will not read it either and a pre-plan read of it would put a value in front of a diff whose other side cannot match it.",
			res.String(), neededBy, res.String())
		an.analysis.sources[key] = src
		an.analysis.order = append(an.analysis.order, src)
		return src
	}
	if configs.IsRemoteState(res.Type) {
		// Stage 3: terraform_remote_state goes through the same eligibility
		// pipeline a same-stack source does, below - credentials assumed
		// present per the ruling [Source.RemoteState] documents.
		src.RemoteState = true
	}
	if configs.IsTfeOutputs(res.Type) {
		// Stage 2: tfe_outputs goes through the same eligibility pipeline a
		// same-stack source does, below - credentials assumed present per
		// the ruling [Source.TfeOutputs] documents.
		src.TfeOutputs = true
	}
	if isEstateOutputsType(res.Type) && node.Module.ProviderForLocalConfig(rc.ProviderConfigAddr()) == addrs.NewBuiltInProvider("terraform") {
		// GitHub issue #1575: terraform_estate_outputs goes through the same
		// eligibility pipeline, below, and is read from this run's record
		// store by the builtin provider. Only the builtin provider's source
		// is marked: the exemption [Source.crossStack] grants is about what
		// this source reads, which a same-named type under some other
		// provider would not share.
		src.EstateOutputs = true
	}

	an.visiting[key] = true
	defer delete(an.visiting, key)

	deps := make(map[string]SourceDep)
	refuse := func(clause string) {
		if src.ReasonSummary != "" {
			return // first reason wins; one sentence, not a pile
		}
		src.ReasonSummary = SummaryNotReadable
		src.ReasonDetail = fmt.Sprintf(
			"%s's value is needed to resolve the identity of %s, but %s, so it cannot be read before the plan.",
			res.String(), neededBy, clause)
	}

	// Rule 4, the depends_on half: naming a managed resource defers the
	// read until the dependency is planned, and there is nothing honest to
	// read before that. Naming another data source is an ordering edge.
	// depends_on's traversal is always resolved in this block's own module -
	// there is no module-crossing syntax for it - so every edge it
	// contributes is same-module.
	for _, trav := range rc.DependsOn {
		ref, refDiags := addrs.ParseRef(trav)
		if refDiags.HasErrors() {
			refuse(fmt.Sprintf("it carries a depends_on this phase cannot parse (%s)", refDiags.Err()))
			continue
		}
		switch {
		case ref == nil:
			continue
		default:
			if dep, ok := DataSubject(ref.Subject); ok {
				d := SourceDep{Module: module, Resource: dep}
				deps[d.key()] = d
				continue
			}
			refuse(fmt.Sprintf("it names %s in depends_on; in stock OpenTofu such a read is deferred until the dependency is planned or applied", ref.Subject.String()))
		}
	}

	// Rules 1 and 2: every expression - the block's own arguments plus its
	// count/for_each - must evaluate statically, with every same-stack data
	// source this evaluation can reach - this block's own module's, AND (by
	// #212) an ancestor's own, when a module-call variable carries the
	// reference there - standing in as coverage so that a reference to one
	// is an ordering edge rather than a failure. depModule is the
	// DECLARING module of the dependency, never assumed to be this block's
	// own - see [liveModuleEvaluator]'s doc for why a lookup scoped to one
	// module can never answer for another.
	record := func(depModule addrs.Module, dep addrs.Resource) {
		d := SourceDep{Module: depModule, Resource: dep}
		if d.key() == sourceKey(module, res) {
			return // this block's own reference to itself, not a dependency
		}
		deps[d.key()] = d
	}
	for _, ne := range an.sourceExpressions(rc) {
		errDetail, category, refused, usedSelf, ok := an.evalRecorded(module, res, rc, ne, record)
		if ok {
			if usedSelf {
				src.PerInstance = true
			}
			continue
		}
		switch category {
		case configs.CategoryManagedResource:
			refuse(fmt.Sprintf("its %s depends on a managed resource: %s", ne.label, errDetail))
			// Recorded in the analysis's own diagnostics, in the same
			// Extra shape identity's own resolution raises it in, so a
			// caller that already knows how to turn a resolution's
			// refusals into a live-read demand
			// ([identity.DemandedManagedReads]) can be handed this
			// package's refusals too, with no new demand-extraction code
			// of its own. See [Analysis.ManagedRefusals].
			if refused != nil {
				an.analysis.managedRefusals = an.analysis.managedRefusals.Append(refused)
			}
		case configs.CategoryRemoteState:
			refuse(fmt.Sprintf("its %s reads a cross-stack data source, which this stage does not read: %s", ne.label, errDetail))
		default:
			refuse(fmt.Sprintf("its %s is not statically evaluable: %s", ne.label, errDetail))
		}
	}

	// Rule 3: the provider must be configurable the way the projection
	// builder configures one - by statically evaluating its root provider
	// block. The exact line ConfiguredProvider already draws.
	//
	// Credential presence itself is not drawn here: the maintainer's ruling
	// on #181 moves that check to read time for both cross-stack flavors
	// (tfeAuthAvailable, consulted from [reader.readSource] in read.go, and
	// the builtin terraform provider's own backend-configure call for
	// terraform_remote_state), so that eligibility models what an owner
	// running this configuration actually has, the same treatment stage 1
	// gives the aws provider block.
	if src.ReasonSummary == "" {
		ok, detail, _ := an.providerConfigurable(node, rc)
		if !ok {
			src.ReasonSummary = SummaryProviderNotConfigurable
			src.ReasonDetail = fmt.Sprintf(
				"%s's value is needed to resolve the identity of %s, but %s.",
				res.String(), neededBy, detail)
		}
	}

	// Dependencies classify before this source finishes, which both orders
	// the read plan (a dependency lands in order first) and propagates a
	// dependency's own refusal.
	depKeys := make([]string, 0, len(deps))
	for k := range deps {
		depKeys = append(depKeys, k)
	}
	sort.Strings(depKeys)
	for _, dk := range depKeys {
		dep := deps[dk]
		src.Deps = append(src.Deps, dep)
		depSrc := an.classify(dep.Module, dep.Resource, res.String())
		switch {
		case depSrc == nil:
			refuse(fmt.Sprintf("it references %s, which %s does not declare", dep.Resource.String(), moduleLabel(dep.Module)))
		case depSrc.ReasonSummary != "":
			refuse(fmt.Sprintf("it depends on %s, which cannot be read before the plan (%s)", dep.Resource.String(), depSrc.ReasonDetail))
		}
	}

	src.Eligible = src.ReasonSummary == ""
	an.analysis.sources[key] = src
	an.analysis.order = append(an.analysis.order, src)
	return src
}

// namedExpr is one expression of a data block, with the label its refusal
// sentence names it by.
type namedExpr struct {
	label string
	expr  hcl.Expression

	// dynamicIterators names every "dynamic" block's own iterator that
	// legitimately encloses this expression - "statement" for
	// `dynamic "statement" { content { ... } }`, or whatever
	// `iterator = foo` names instead - innermost and outermost alike, the
	// same stacking a nested `dynamic "condition"` inside a
	// `dynamic "statement"` gets from HCL's own dynblock extension
	// (github.com/hashicorp/hcl/v2/ext/dynblock) and stock OpenTofu's
	// plan-time evaluator (internal/lang/eval.go's Scope.ExpandBlock).
	// [analyzer.evalRecorded] binds each one to an unknown key/value
	// placeholder, the same shape [selfRepetitionRoots] gives each/count,
	// rather than refusing it as an undeclared reference (issue #212).
	dynamicIterators map[string]bool
}

// sourceExpressions collects a data block's evaluable expressions: its
// count/for_each and every argument in its body. A body this phase cannot
// enumerate (anything but native syntax) yields a sentinel expression-less
// entry the caller refuses on, because "cannot analyze" must never read as
// "eligible".
func (an *analyzer) sourceExpressions(rc *configs.Resource) []namedExpr {
	var out []namedExpr
	if rc.Count != nil {
		out = append(out, namedExpr{label: "count", expr: rc.Count})
	}
	if rc.ForEach != nil {
		out = append(out, namedExpr{label: "for_each", expr: rc.ForEach})
	}
	body, ok := rc.Config.(*hclsyntax.Body)
	if !ok {
		out = append(out, namedExpr{label: "arguments"})
		return out
	}
	collectBodyExpressions(body, "argument", &out)
	return out
}

// metaArguments are the block-level names configs decodes into fields of
// its own; they stay visible on the remain body's attribute map and must
// not be evaluated as data-source arguments (provider = aws.x is not an
// expression at all).
var metaArguments = map[string]bool{
	"count":      true,
	"for_each":   true,
	"provider":   true,
	"depends_on": true,
}

func collectBodyExpressions(body *hclsyntax.Body, label string, out *[]namedExpr) {
	collectBodyExpressionsBound(body, label, nil, out)
}

// collectBodyExpressionsBound is [collectBodyExpressions] with bound
// carried down: the set of "dynamic" block iterator names legitimately in
// scope for every expression collected at or under body, from every
// "dynamic" block already enclosing it. nil (the top-level call's value)
// means none - the overwhelmingly common case, and the only one before
// issue #212.
func collectBodyExpressionsBound(body *hclsyntax.Body, label string, bound map[string]bool, out *[]namedExpr) {
	names := make([]string, 0, len(body.Attributes))
	for name := range body.Attributes {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if metaArguments[name] {
			continue
		}
		*out = append(*out, namedExpr{
			label:            fmt.Sprintf("%s %q", label, name),
			expr:             body.Attributes[name].Expr,
			dynamicIterators: bound,
		})
	}
	for _, block := range body.Blocks {
		switch block.Type {
		case "lifecycle":
			continue
		case "dynamic":
			collectDynamicBlockExpressions(block, label, bound, out)
		default:
			collectBodyExpressionsBound(block.Body, fmt.Sprintf("%s block's %s", block.Type, label), bound, out)
		}
	}
}

// collectDynamicBlockExpressions models a `dynamic "NAME" { ... }` block the
// way HCL's own dynblock extension (github.com/hashicorp/hcl/v2/ext/dynblock)
// and stock OpenTofu's plan-time evaluator both do (internal/lang/eval.go's
// Scope.ExpandBlock): for_each and labels evaluate in the ENCLOSING scope,
// with whatever iterators already enclose this dynamic block bound exactly
// like any other argument there; the block's own iterator - NAME, or
// whatever `iterator = foo` names instead - is a NEW binding that applies
// only inside "content", stacked on top of (never replacing) the iterators
// already bound there, so a nested dynamic block's content can still reach
// an outer one's iterator. Before this, the block's own for_each was
// silently skipped (its name, "for_each", collides with [metaArguments],
// meant for the enclosing block's OWN repetition meta-argument, never
// checked for a nested "dynamic" block at all) and "content" was walked as
// an ordinary nested block, so a reference like statement.value evaluated
// as an undefined variable rather than the iterator it names (issue #212;
// concretely, terraform-aws-modules/iam's aws_iam_policy_document data
// sources, which nest a `dynamic "condition"` inside a
// `dynamic "statement"` and read the outer iterator from the inner
// block's own content).
func collectDynamicBlockExpressions(block *hclsyntax.Block, label string, bound map[string]bool, out *[]namedExpr) {
	if len(block.Labels) == 0 {
		// A "dynamic" block with no label is invalid - OpenTofu's own schema
		// decode refuses it long before this phase ever sees the body - but
		// "cannot analyze" must never silently read as "eligible" (the same
		// rule [sourceExpressions]'s own sentinel enforces at the top
		// level), so an expression-less sentinel refuses rather than this
		// block's content simply vanishing from the walk.
		*out = append(*out, namedExpr{label: fmt.Sprintf("%s dynamic block with no label", label)})
		return
	}
	dynLabel := fmt.Sprintf("%s dynamic %q's", label, block.Labels[0])
	body := block.Body

	iterName := block.Labels[0]
	if attr, ok := body.Attributes["iterator"]; ok {
		if trav, travDiags := hcl.AbsTraversalForExpr(attr.Expr); !travDiags.HasErrors() && len(trav) > 0 {
			iterName = trav.RootName()
		}
	}

	names := make([]string, 0, len(body.Attributes))
	for name := range body.Attributes {
		if name == "iterator" {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		*out = append(*out, namedExpr{
			label:            fmt.Sprintf("%s %s", dynLabel, name),
			expr:             body.Attributes[name].Expr,
			dynamicIterators: bound,
		})
	}

	var contentBody *hclsyntax.Body
	for _, inner := range body.Blocks {
		if inner.Type == "content" {
			contentBody = inner.Body
		}
	}
	if contentBody == nil {
		// A "dynamic" block with no "content" sub-block is invalid for the
		// identical reason a missing label is - refuse rather than let this
		// block's (nonexistent) content read as trivially eligible.
		*out = append(*out, namedExpr{label: fmt.Sprintf("%s block with no content block", dynLabel)})
		return
	}
	childBound := make(map[string]bool, len(bound)+1)
	for k := range bound {
		childBound[k] = true
	}
	childBound[iterName] = true
	collectBodyExpressionsBound(contentBody, fmt.Sprintf("%s content", dynLabel), childBound, out)
}

// selfRepetitionRoots names the traversal roots this data block's own
// count/for_each meta-argument makes legitimately self-referential in one
// of the block's OTHER expressions: "count" when the block sets count,
// "each" when it sets for_each - the same per-block scoping stock OpenTofu
// gives every resource and data block (a nested block never inherits an
// ancestor's each/count; only its own). It is never applied to the
// count/for_each expression itself: that expression defines the repetition
// and cannot reference it, in this fork or in stock OpenTofu.
func selfRepetitionRoots(rc *configs.Resource, label string) map[string]bool {
	if label == "count" || label == "for_each" {
		return nil
	}
	roots := make(map[string]bool, 2)
	if rc.Count != nil {
		roots["count"] = true
	}
	if rc.ForEach != nil {
		roots["each"] = true
	}
	return roots
}

// evalRecorded evaluates one expression through the module's own static
// evaluator, with every declared same-stack data source of the module
// covered by an unknown placeholder whose consultation is recorded as an
// ordering edge, and this block's own count.index / each.key / each.value -
// when the expression is not the count/for_each expression itself - treated
// as a legitimate per-instance reference rather than a dynamic-value
// refusal: [Read] binds the real value once instance expansion is known,
// the same way stock OpenTofu's plan-time evaluator does
// (internal/tofu/evaluate.go, evaluationStateData.GetCountAttr /
// GetForEachAttr, populated per instance from InstanceKeyData).
//
// ok reports success; otherwise errDetail carries the evaluator's first
// error and category the refused reference's category when the error
// carries one. usedSelf reports whether the expression actually needed a
// self-repetition binding, so the caller can mark the source
// [Source.PerInstance] only when at least one argument genuinely varies per
// instance - the common case, where every instance shares one answer,
// keeps its existing one-call cost.
//
// module is the module DECLARING res - the block being classified, never
// assumed to be the same module as any dependency this evaluation reaches:
// [liveModuleEvaluator] builds this block's own module's evaluator, with
// its own data lookup, its own ancestor chain, and nothing borrowed from
// any other module's coverage (issue #212 - see that function's doc for
// the adversarial case this guards against).
func (an *analyzer) evalRecorded(module addrs.Module, res addrs.Resource, rc *configs.Resource, ne namedExpr, record func(addrs.Module, addrs.Resource)) (errDetail string, category configs.ReferenceCategory, refused *hcl.Diagnostic, usedSelf bool, ok bool) {
	if ne.expr == nil {
		// A namedExpr with no expression is always a sentinel: either the
		// whole block is not written in native syntax ([sourceExpressions]),
		// or a "dynamic" block this phase found was malformed in a way
		// OpenTofu's own schema decode would refuse anyway
		// ([collectDynamicBlockExpressions]). ne.label already names which.
		return fmt.Sprintf("%s cannot be analyzed", ne.label), configs.CategoryOther, nil, false, false
	}
	defer func() {
		// The same guard identity's evalPure carries: static evaluation can
		// panic several layers down (a reference resolving back to a keyed
		// module call's own each.key), and one unevaluable expression is a
		// classification, not a crash.
		if rec := recover(); rec != nil {
			errDetail = fmt.Sprintf("evaluation failed: %v", rec)
			category = configs.CategoryOther
			refused = nil
			usedSelf = false
			ok = false
		}
	}()

	ident := configs.StaticIdentifier{
		Module:    module,
		Subject:   fmt.Sprintf("%s's %s", res.String(), ne.label),
		DeclRange: ne.expr.Range(),
	}

	selfRoots := selfRepetitionRoots(rc, ne.label)
	var travs []hcl.Traversal
	for _, trav := range ne.expr.Variables() {
		root := trav.RootName()
		if selfRoots[root] {
			usedSelf = true
			continue
		}
		if ne.dynamicIterators[root] {
			continue
		}
		travs = append(travs, trav)
	}

	// Computed from THIS expression's own traversals, before building the
	// evaluator: which module call(s) ne.expr reaches, and whether every
	// reference to one names a SPECIFIC output rather than the call as a
	// whole. See [moduleOutputWantsFor]'s own doc for why - the short
	// version is that GitHub issue #391's own fourth finding was
	// [moduleOutputLookup] sharing ONE `record` closure across every
	// output of a module call while answering ONE reference to it, so a
	// completely unrelated sibling output's own dependency (one this
	// expression never names) got attributed to whatever THIS expression
	// actually asked for.
	wanted := moduleOutputWantsFor(travs)

	eval := liveModuleEvaluator(an.ctx, an.cfg, module, an.lookupFactory(record), false, an.recordManagedRefusal, wanted)
	if eval == nil {
		return "its own module is no longer in the configuration tree; this is a defect in the calling code", configs.CategoryOther, nil, false, false
	}

	refs, refDiags := lang.References(addrs.ParseRef, travs)
	if refDiags.HasErrors() {
		detail, cat, raw := firstHCLError(refDiags.ToHCL())
		return detail, cat, raw, false, false
	}

	hclCtx, ctxDiags := eval.EvalContextWithParent(an.ctx, nil, ident, refs)
	if ctxDiags.HasErrors() {
		detail, cat, raw := firstHCLError(ctxDiags)
		return detail, cat, raw, false, false
	}
	if hclCtx == nil {
		hclCtx = &hcl.EvalContext{}
	}
	if len(selfRoots) > 0 || len(ne.dynamicIterators) > 0 {
		hclCtx = withPlaceholders(hclCtx, selfRoots, ne.dynamicIterators)
	}

	_, valDiags := ne.expr.Value(hclCtx)
	if valDiags.HasErrors() {
		detail, cat, raw := firstHCLError(valDiags)
		return detail, cat, raw, false, false
	}
	return "", "", nil, usedSelf, true
}

// withPlaceholders returns a child of hclCtx with "each"/"count" bound to
// unknown placeholders exactly where selfRoots says the block's own
// count/for_each makes them legitimate, and every name in iterators (a
// "dynamic" block's own iterator - see [namedExpr.dynamicIterators]) bound
// the same key/value shape each gets, since HCL's dynblock extension gives
// a dynamic block's iterator the identical object shape as each. Analysis
// only needs to know whether the rest of the expression validates - the
// concrete per-instance value is bound later, in [reader], once an actual
// instance key (and, for a dynamic block, an actual iteration) is in hand.
func withPlaceholders(hclCtx *hcl.EvalContext, selfRoots, iterators map[string]bool) *hcl.EvalContext {
	child := hclCtx.NewChild()
	vars := make(map[string]cty.Value, len(selfRoots)+len(iterators))
	if selfRoots["count"] {
		vars["count"] = cty.ObjectVal(map[string]cty.Value{
			"index": cty.UnknownVal(cty.Number),
		})
	}
	if selfRoots["each"] {
		vars["each"] = cty.ObjectVal(map[string]cty.Value{
			"key":   cty.UnknownVal(cty.String),
			"value": cty.UnknownVal(cty.DynamicPseudoType),
		})
	}
	for name := range iterators {
		vars[name] = cty.ObjectVal(map[string]cty.Value{
			"key":   cty.UnknownVal(cty.String),
			"value": cty.UnknownVal(cty.DynamicPseudoType),
		})
	}
	child.Variables = vars
	return child
}

// firstHCLError extracts one error diagnostic's detail and reference
// category the same way every raise site on this path already does: the
// first diagnostic carrying a [configs.RefusedReference] wins outright (its
// category names what was actually refused), and only when none does does
// the first error's plain detail stand in, categoryless.
func firstHCLError(diags hcl.Diagnostics) (detail string, category configs.ReferenceCategory, refused *hcl.Diagnostic) {
	var fallback string
	for _, d := range diags {
		if d.Severity != hcl.DiagError {
			continue
		}
		dDetail := d.Detail
		if dDetail == "" {
			dDetail = d.Summary
		}
		if ref, isRef := d.Extra.(configs.RefusedReference); isRef {
			return dDetail, ref.Category, d
		}
		if fallback == "" {
			fallback = dDetail
		}
	}
	if fallback == "" {
		fallback = diags.Error()
	}
	return fallback, configs.CategoryOther, nil
}

// findProviderConfig locates the root-module provider block a data source
// resolves to, the same lookup [providerConfigurable] and the tfe
// auth-surface rule both need. A nil result with no alias means the default
// configuration, which configures itself from the process environment.
func (an *analyzer) findProviderConfig(node *configs.Config, rc *configs.Resource) (pcAddr addrs.LocalProviderConfig, found *configs.Provider) {
	pcAddr = rc.ProviderConfigAddr()
	fqn := node.Module.ProviderForLocalConfig(pcAddr)

	root := an.cfg.Module
	keys := make([]string, 0, len(root.ProviderConfigs))
	for k := range root.ProviderConfigs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		pc := root.ProviderConfigs[k]
		if pc.Alias != pcAddr.Alias {
			continue
		}
		if root.ProviderForLocalConfig(addrs.LocalProviderConfig{LocalName: pc.Name}) != fqn {
			continue
		}
		found = pc
		break
	}
	return pcAddr, found
}

// providerConfigurable draws eligibility rule 3: the provider configuration
// the data source resolves to must be statically evaluable from the root
// module's provider block, which is exactly what ConfiguredProvider will do
// at read time. An absent block for the default configuration is fine - the
// provider configures itself from the process environment - while an absent
// block for an aliased configuration is not. The found provider block (nil
// for the default configuration) is returned too, for [reader.readSource] in
// read.go to reuse when it draws tfe_outputs' read-time auth check.
func (an *analyzer) providerConfigurable(node *configs.Config, rc *configs.Resource) (bool, string, *configs.Provider) {
	pcAddr, found := an.findProviderConfig(node, rc)
	if found == nil {
		if pcAddr.Alias == "" {
			return true, "", nil
		}
		return false, fmt.Sprintf("the provider configuration %q it needs is not declared in the root module", pcAddr.StringCompact()), nil
	}

	body, ok := found.Config.(*hclsyntax.Body)
	if !ok {
		// A non-native provider block cannot be pre-checked; the configure
		// call at read time is the judge, and its refusal quotes the real
		// error. Analysis stays permissive rather than refusing working
		// configurations it merely cannot enumerate.
		return true, "", found
	}
	var exprs []namedExpr
	collectProviderExpressions(body, &exprs)
	for _, ne := range exprs {
		if errDetail, _, ok := an.evalProviderExpr(found, ne); !ok {
			return false, fmt.Sprintf(
				"its provider configuration provider.%s needs a value that cannot be evaluated before the plan: %s",
				providerDisplayName(found), errDetail), nil
		}
	}
	return true, "", found
}

func providerDisplayName(pc *configs.Provider) string {
	if pc.Alias != "" {
		return pc.Name + "." + pc.Alias
	}
	return pc.Name
}

// collectProviderExpressions walks a provider block's arguments and nested
// blocks. alias and version are the block's own meta-arguments and are
// skipped.
func collectProviderExpressions(body *hclsyntax.Body, out *[]namedExpr) {
	names := make([]string, 0, len(body.Attributes))
	for name := range body.Attributes {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if name == "alias" || name == "version" {
			continue
		}
		*out = append(*out, namedExpr{label: fmt.Sprintf("argument %q", name), expr: body.Attributes[name].Expr})
	}
	for _, block := range body.Blocks {
		collectProviderExpressions(block.Body, out)
	}
}

// evalProviderExpr evaluates one provider-block expression through the root
// module's static evaluator, with no data coverage: the line
// ConfiguredProvider draws is static evaluation alone, and a provider block
// reading a data source is exactly what rule 3 refuses.
func (an *analyzer) evalProviderExpr(pc *configs.Provider, ne namedExpr) (errDetail string, category configs.ReferenceCategory, ok bool) {
	defer func() {
		if rec := recover(); rec != nil {
			errDetail = fmt.Sprintf("evaluation failed: %v", rec)
			category = configs.CategoryOther
			ok = false
		}
	}()
	ident := configs.StaticIdentifier{
		Module:    addrs.RootModule,
		Subject:   fmt.Sprintf("provider.%s %s", providerDisplayName(pc), ne.label),
		DeclRange: ne.expr.Range(),
	}
	_, hclDiags := an.cfg.Module.StaticEvaluator.Pure().Evaluate(an.ctx, ne.expr, ident)
	if !hclDiags.HasErrors() {
		return "", "", true
	}
	for _, d := range hclDiags {
		if d.Severity != hcl.DiagError {
			continue
		}
		detail := d.Detail
		if detail == "" {
			detail = d.Summary
		}
		return detail, configs.CategoryOther, false
	}
	return hclDiags.Error(), configs.CategoryOther, false
}
