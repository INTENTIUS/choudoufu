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
	"github.com/hashicorp/hcl/v2/ext/dynblock"
	"github.com/hashicorp/hcl/v2/hcldec"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/encryption"
	"github.com/intentius/choudoufu/internal/lang"
	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
)

// Providers is the one seam the read phase needs from its caller: a
// configured provider instance per provider configuration. The command
// layer's projectionProviders satisfies it - the same instances the
// projection builder calls ImportResourceState and ReadResource on, so the
// phase adds a verb, not a plumbing.
type Providers interface {
	ConfiguredProvider(ctx context.Context, addr addrs.AbsProviderConfig) (providers.Interface, error)
}

// Read performs the phase's reads: every eligible demanded source, in
// dependency order, one ReadDataSource call per data block. The result maps
// each data resource instance's absolute address to the value the provider
// returned, shaped for [identity.Context.DataResults].
//
// Any demanded source that is not eligible refuses fatally, every one of
// them at once, before a single network call: a partial value map would
// make resolution fail with the generic wording on exactly the sites this
// phase exists to explain. A failed read refuses fatally too, for the rule
// resolution already applies to identity holes.
//
// That fatality is right for identity and only for identity. The
// root-output demand class has the opposite contract and its own entry
// point, [ReadForOutputs]; handing a scoped analysis to this function is
// refused rather than honored.
//
// Values are never cached: a stale hint elsewhere costs a re-read, but a
// stale value here becomes a wrong marker. Every run reads live.
func Read(ctx context.Context, cfg *configs.Config, analysis *Analysis, provs Providers) (map[string]cty.Value, tfdiags.Diagnostics) {
	return read(ctx, cfg, analysis, provs, nil)
}

// ReadForOutputs performs the reads of a SCOPED analysis - one built by
// [AnalyzeRootOutputs] - and is the read half of GitHub issue #349's
// sub-problem 2.
//
// It differs from [Read] in what a problem costs, and in nothing else. The
// same eligibility rules classified these sources, the same provider
// instances answer them, the same dependency order reads them, and the
// values come back in the same shape. But a source that is not eligible is
// SKIPPED rather than refused, and a read that fails is skipped with a
// warning rather than aborting the run: the only thing either can cost is
// the prior value of the root output that wanted it, which then renders as
// newly created in the plan - exactly what it rendered as before this class
// existed.
//
// An ineligible source raises nothing at all. The plan's own "+ name = ..."
// line is already the honest report that this output has no prior value, and
// a per-source diagnostic on every run would say the same thing again, more
// loudly, about a configuration that is not wrong.
//
// Which of the two contracts applies is read off the analysis
// ([Analysis.Scoped]) and not off which of these two functions was called,
// so a mismatch is not expressible: an analysis is read under the contract it
// was classified under, whichever entry point a caller reaches for. The two
// names exist so a call site says which class it is in.
func ReadForOutputs(ctx context.Context, cfg *configs.Config, analysis *Analysis, provs Providers) (map[string]cty.Value, tfdiags.Diagnostics) {
	return read(ctx, cfg, analysis, provs, nil)
}

func read(ctx context.Context, cfg *configs.Config, analysis *Analysis, provs Providers, memo *ReadMemo) (map[string]cty.Value, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	if analysis.Empty() {
		return nil, nil
	}

	if !analysis.Scoped() {
		for _, src := range analysis.Demanded() {
			if src.Eligible || src.OutOfScope {
				// OutOfScope is the one ineligibility this contract does not
				// treat as a hole: the plan graph does not contain the block
				// either. See [Source.OutOfScope].
				continue
			}
			diags = diags.Append(&hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  src.ReasonSummary,
				Detail:   src.ReasonDetail,
				Subject:  src.Config.DeclRange.Ptr(),
			})
		}
		if diags.HasErrors() {
			return nil, diags
		}
	}

	r := newReader(ctx, cfg, analysis, provs, memo)
	for _, src := range analysis.Demanded() {
		if analysis.Scoped() {
			if !src.Eligible {
				// Skipped in silence: see [ReadForOutputs].
				continue
			}
			mark := len(r.diags)
			if !r.readSource(src) {
				// The failure belongs to this source alone. Its own
				// diagnostics are kept, downgraded to warnings, so an
				// operator can still see the provider's own words, and the
				// remaining sources are read: a later one does not depend on
				// this one unless the analysis said so, and if it does its
				// own arguments will refuse to evaluate and it will be
				// skipped by this same branch.
				failed := make(tfdiags.Diagnostics, len(r.diags[mark:]))
				copy(failed, r.diags[mark:])
				r.diags = append(r.diags[:mark], tfdiags.OverrideAll(failed, tfdiags.Warning, nil)...)
			}
			continue
		}
		if !src.Eligible {
			// Only [Source.OutOfScope] can reach here: every other
			// ineligibility already returned above. Not read, not raised.
			continue
		}
		if !r.readSource(src) {
			// Stop at the first failure rather than fanning a misconfigured
			// provider's error across every remaining block: the run is
			// already refused, and each further call costs a real request.
			return nil, r.diags
		}
	}
	return r.results, r.diags
}

func newReader(ctx context.Context, cfg *configs.Config, analysis *Analysis, provs Providers, memo *ReadMemo) *reader {
	r := &reader{
		ctx:      ctx,
		cfg:      cfg,
		analysis: analysis,
		provs:    provs,
		agg:      make(map[string]cty.Value),
		results:  make(map[string]cty.Value),
		insts:    &analyzer{ctx: ctx, cfg: cfg},
		memo:     memo,
	}
	if analysis.projectManaged {
		// #193's read side: the same projector [Analyze] classified with,
		// in its value-returning mode. Built only when the analysis itself
		// projected, so the two halves can never disagree about whether a
		// managed reference is answerable.
		r.proj = newManagedProjector(ctx, cfg, true, analysis.liveManaged)
	}
	return r
}

// Unread is one demanded data source [ReadEach] left unread, with the
// reason: the analysis's own when the source cannot be read before the
// plan, the provider's or backend's words when its read failed, or the
// dependency it waited on.
type Unread struct {
	// Address is the block's configuration address
	// (data.terraform_remote_state.network, module.app.data.x.y).
	Address string
	// Class is the refusal summary the same failure raises under [Read].
	Class  string
	Detail string
	// After is the address of the unread read this one reads, when that
	// is why it was left unread, and "" otherwise.
	After string
}

// ReadEach performs the same reads as [Read], each on its own. A source the
// analysis classified unreadable before the plan, a read that fails, and a
// source whose dependency was left unread each leave only that source's
// values unknown, and come back in unread with their reason; every other
// source is read and returned. Diagnostics carry the warnings of reads that
// succeeded.
//
// It is the contract for a caller that gathers what it can before the
// plan and reports what it could not (live-import's pairing and -ids). One
// unreachable terraform_remote_state backend leaves the outputs of that one
// state unknown, and the subscription a name suffix is built from is still
// read.
func ReadEach(ctx context.Context, cfg *configs.Config, analysis *Analysis, provs Providers) (map[string]cty.Value, []Unread, tfdiags.Diagnostics) {
	if analysis.Empty() {
		return nil, nil, nil
	}
	r := newReader(ctx, cfg, analysis, provs, nil)
	var unread []Unread
	left := map[string]string{}
	leave := func(src *Source, summary, detail, after string) {
		addr := addrs.ConfigResource{Module: src.Module, Resource: src.Resource}.String()
		left[sourceKey(src.Module, src.Resource)] = addr
		unread = append(unread, Unread{Address: addr, Class: summary, Detail: detail, After: after})
	}
	for _, src := range analysis.Demanded() {
		if src.OutOfScope {
			continue
		}
		if !src.Eligible {
			leave(src, src.ReasonSummary, src.ReasonDetail, "")
			continue
		}
		waited := ""
		for _, dep := range src.Deps {
			if addr, ok := left[dep.key()]; ok {
				waited = addr
				break
			}
		}
		if waited != "" {
			leave(src, SummaryNotReadable, fmt.Sprintf("%s reads %s, which was left unread.", src.Resource.String(), waited), waited)
			continue
		}
		mark := len(r.diags)
		if r.readSource(src) {
			continue
		}
		summary, detail := SummaryReadFailed, fmt.Sprintf("reading %s failed.", src.Resource.String())
		for _, d := range r.diags[mark:] {
			if d.Severity() == tfdiags.Error {
				summary, detail = d.Description().Summary, d.Description().Detail
				break
			}
		}
		r.diags = r.diags[:mark]
		leave(src, summary, detail, "")
	}
	return r.results, unread, r.diags
}

type reader struct {
	ctx      context.Context
	cfg      *configs.Config
	analysis *Analysis
	provs    Providers
	diags    tfdiags.Diagnostics

	// agg holds one aggregate value per (module path, resource), the shape a
	// whole-resource reference evaluates to, for later blocks in the same
	// module to evaluate against. Keyed by sourceKey.
	agg map[string]cty.Value

	// results is the instance-addressed map handed to resolution.
	results map[string]cty.Value

	// insts reuses the analyzer's module-instance walk.
	insts *analyzer

	// proj is #193's managed-argument projector in its value-returning
	// mode, or nil when the analysis did not project. See managedproj.go.
	proj *managedProjector

	// memo is GitHub issue #1537's cross-pass answer cache, or nil for
	// every caller that reads once. See [ReadMemo].
	memo *ReadMemo

	// encBuilt, enc and encDiags cache the configuration's own encryption
	// setup (its "terraform { encryption { ... } }" block, or none), built
	// at most once and only when a terraform_remote_state source is
	// actually read - the same cost-avoidance the whole phase promises for
	// a configuration that never needed it. This is the real encryption a
	// user's own configuration declares for remote-state targets, not a
	// hardcoded no-op: a foreign stack's genuinely encrypted state fails to
	// decode honestly (see [SummaryCrossStackStateUnavailable]) exactly
	// when this run has no matching encryption configuration for it.
	encBuilt bool
	enc      encryption.Encryption
	encDiags hcl.Diagnostics
}

// encryption lazily builds this run's [encryption.Encryption] from the
// loaded configuration's own encryption block, the same construction
// internal/command/meta_encryption.go does for every other command that
// reads state. Built once and reused across every terraform_remote_state
// source this phase reads.
func (r *reader) encryption() (encryption.Encryption, hcl.Diagnostics) {
	if !r.encBuilt {
		r.encBuilt = true
		r.enc, r.encDiags = encryption.New(r.ctx, encryption.DefaultRegistry, r.cfg.Module.Encryption, r.cfg.Module.StaticEvaluator)
	}
	return r.enc, r.encDiags
}

func (r *reader) refuse(src *Source, summary, format string, args ...any) bool {
	r.diags = r.diags.Append(&hcl.Diagnostic{
		Severity: hcl.DiagError,
		Summary:  summary,
		Detail:   fmt.Sprintf(format, args...),
		Subject:  src.Config.DeclRange.Ptr(),
	})
	return false
}

// readSource reads one data block: expansion first, then the block's
// arguments decoded against the provider's own schema, then the read
// itself. A block whose arguments are the same for every instance
// ([Source.PerInstance] false) gets one provider call, reused across every
// instance; a block that reads its own count.index or each.key/each.value
// ([Source.PerInstance] true) gets one provider call per instance, each
// with that instance's own repetition value bound - the same per-instance
// shape stock OpenTofu's own plan-time data-source read has.
func (r *reader) readSource(src *Source) bool {
	node := r.cfg.Descendent(src.Module)
	if node == nil || node.Module == nil {
		return r.refuse(src, SummaryReadFailed, "%s's module is no longer in the configuration tree; this is a defect in the calling code.", src.Resource.String())
	}
	rc := src.Config

	// tfe_outputs' auth-surface check, offline and before any read is
	// attempted - the maintainer's ruling on #181 moves it here from
	// eligibility (analyze.go no longer draws it), so that a token missing
	// from THIS run's environment surfaces as a read-time refusal rather
	// than as an eligibility verdict about the configuration itself.
	if src.TfeOutputs {
		_, providerCfg := r.insts.findProviderConfig(node, rc)
		if ok, detail := r.insts.tfeAuthAvailable(providerCfg); !ok {
			return r.refuse(src, SummaryCrossStackOutputsUnavailable,
				"%s's value is needed to resolve the identity of %s, but %s.",
				src.Resource.String(), src.NeededBy, detail)
		}
	}

	// liveModuleEvaluator, not node.Module.StaticEvaluator directly: a
	// module-call variable reaching this source's own for_each/count/
	// arguments may resolve back into an ancestor module's own expression,
	// which needs that ancestor's own data lookup attached to see its own
	// data sources as coverage (issue #212) - the frozen evaluator
	// [configs.ModuleCall.decodeStaticVariables] captured at load time
	// never has one. r.lookupFor is already correctly scoped per module
	// (see its own doc), so passing it straight through keeps every
	// module's coverage bounded to that module's own reads, at every level
	// of the chain.
	eval := liveModuleEvaluator(r.ctx, r.cfg, src.Module, r.lookupFor, true, nil, nil)
	if eval == nil {
		return r.refuse(src, SummaryReadFailed, "%s's module is no longer in the configuration tree; this is a defect in the calling code.", src.Resource.String())
	}

	keys, eachVals, ok := r.expansionKeys(src, eval)
	if !ok {
		return false
	}
	if len(keys) == 0 {
		// count = 0 or an empty for_each: nothing to read, and the
		// aggregate is honestly empty.
		if rc.ForEach != nil {
			r.agg[sourceKey(src.Module, src.Resource)] = cty.EmptyObjectVal
		} else {
			r.agg[sourceKey(src.Module, src.Resource)] = cty.EmptyTupleVal
		}
		return true
	}

	pcAddr := rc.ProviderConfigAddr()
	absAddr := addrs.AbsProviderConfig{
		Module:   addrs.RootModule,
		Provider: node.Module.ProviderForLocalConfig(pcAddr),
		Alias:    pcAddr.Alias,
	}
	provider, err := r.provs.ConfiguredProvider(r.ctx, absAddr)
	if err != nil {
		switch {
		case src.TfeOutputs:
			return r.refuse(src, SummaryCrossStackOutputsUnavailable,
				"%s's value is needed to resolve the identity of %s, and its TFC/TFE workspace could not be reached: %s.",
				src.Resource.String(), src.NeededBy, err)
		case src.RemoteState:
			return r.refuse(src, SummaryCrossStackStateUnavailable,
				"%s's value is needed to resolve the identity of %s, and its provider could not be configured: %s.",
				src.Resource.String(), src.NeededBy, err)
		}
		return r.refuse(src, SummaryProviderNotConfigurable,
			"%s's value is needed to resolve the identity of %s, and its provider could not be configured: %s.",
			src.Resource.String(), src.NeededBy, err)
	}

	schema := provider.GetProviderSchema(r.ctx)
	if schema.Diagnostics.HasErrors() {
		return r.refuse(src, SummaryProviderNotConfigurable,
			"%s's provider %s would not serve its schema: %s.",
			src.Resource.String(), absAddr.Provider.String(), schema.Diagnostics.Err())
	}
	dsSchema, ok := schema.DataSources[src.Resource.Type]
	if !ok || dsSchema.Block == nil {
		return r.refuse(src, SummaryReadFailed,
			"the configured provider %s serves no data source type %q; provider-version skew is the usual cause.",
			absAddr.Provider.String(), src.Resource.Type)
	}

	if !src.PerInstance {
		// The common case: every instance's arguments are identical, so one
		// provider call answers all of them - the "one honest answer,
		// shared" cost bound this phase's doc.go promises.
		configVal, ok := r.decodeConfig(src, eval, dsSchema)
		if !ok {
			return false
		}
		state, ok := r.callRead(src, provider, dsSchema, configVal, keys, memoKey(absAddr, src, keys))
		if !ok {
			return false
		}
		r.store(src, keys, func(addrs.InstanceKey) cty.Value { return state })
		return true
	}

	// src.PerInstance: at least one argument reads this block's own
	// count.index or each.key/each.value, so instances can genuinely
	// differ. Stock OpenTofu reads such a block once per instance, with
	// that instance's own repetition value bound
	// (internal/tofu/node_resource_abstract_instance.go's readDataSource,
	// fed by evaluationStateData.GetCountAttr/GetForEachAttr in
	// internal/tofu/evaluate.go) - this phase matches that shape instead of
	// sharing one answer across instances that were never promised to
	// agree.
	states := make(map[addrs.InstanceKey]cty.Value, len(keys))
	for _, key := range keys {
		configVal, ok := r.decodeConfigForInstance(src, eval, dsSchema, key, eachVals)
		if !ok {
			return false
		}
		state, ok := r.callRead(src, provider, dsSchema, configVal, []addrs.InstanceKey{key}, memoKey(absAddr, src, []addrs.InstanceKey{key}))
		if !ok {
			return false
		}
		states[key] = state
	}
	r.store(src, keys, func(key addrs.InstanceKey) cty.Value { return states[key] })
	return true
}

// callRead performs one provider read for one already-decoded config value
// and turns the response into a stored, mark-carrying state value or a
// refusal - the part of the read that stock OpenTofu's plan-time read and
// this phase's pre-resolution read do identically, whether the config value
// came from the block's one shared answer or from one instance's own
// binding.
func (r *reader) callRead(src *Source, provider providers.Interface, dsSchema providers.Schema, configVal cty.Value, keys []addrs.InstanceKey, memoKey string) (cty.Value, bool) {
	unmarked, _ := configVal.UnmarkDeep()
	if state, ok := r.memo.lookup(memoKey, unmarked); ok {
		return state, true
	}
	req := providers.ReadDataSourceRequest{
		TypeName: src.Resource.Type,
		Config:   unmarked,
	}
	var resp providers.ReadDataSourceResponse
	if src.RemoteState {
		// terraform_remote_state needs the resource instance address (the
		// encryption key name is derived from it) and this run's own
		// encryption setup. Since upstream 1.14 the builtin "terraform"
		// provider takes both through its ordinary ReadDataSource: the
		// address on the request's ResourceAddr, the encryption on the
		// context (encryption.ContextWithEncryption), which is how
		// internal/tofu's own data-source eval passes them.
		enc, encDiags := r.encryption()
		if encDiags.HasErrors() {
			return cty.NilVal, r.refuse(src, SummaryCrossStackStateUnavailable,
				"%s's value is needed to resolve the identity of %s, and this configuration's own encryption block could not be built: %s.",
				src.Resource.String(), src.NeededBy, encDiags.Error())
		}
		req.ResourceAddr = r.representativeInstance(src, keys)
		resp = provider.ReadDataSource(encryption.ContextWithEncryption(r.ctx, enc), req)
	} else if src.EstateOutputs {
		// GitHub issue #1575: terraform_estate_outputs is served by the same
		// builtin provider, which dispatches on the type name before touching
		// the address or the encryption. Neither is used by an estate-outputs
		// read, so this passes disabled encryption rather than building the
		// configuration's own - a broken encryption block must not refuse a
		// read that never decrypts anything.
		req.ResourceAddr = r.representativeInstance(src, keys)
		resp = provider.ReadDataSource(encryption.ContextWithEncryption(r.ctx, encryption.Disabled()), req)
	} else {
		resp = provider.ReadDataSource(r.ctx, req)
	}
	if resp.Diagnostics.HasErrors() && src.EstateOutputs {
		// GitHub issue #1575: the builtin provider answers this source from
		// the record store through internal/live/projection's
		// ReadEstateOutputs, whose refusals are already named and registered
		// there - a missing grant names the other estate and the grant to
		// add, an unrecorded output names the output - and the plan walk's
		// own read of the same block raises them in exactly these words.
		// Wrapping them in this phase's generic read failure would hide the
		// one actionable sentence behind "the provider said", so they pass
		// through as the store raised them. Warnings ride along only on
		// failure; on success the plan walk raises the as-of warning itself,
		// and raising it here too would say it twice.
		r.diags = r.diags.Append(resp.Diagnostics)
		return cty.NilVal, false
	}
	if resp.Diagnostics.HasErrors() {
		switch {
		case src.TfeOutputs:
			return cty.NilVal, r.refuse(src, SummaryCrossStackOutputsUnavailable,
				"reading %s's outputs from its TFC/TFE workspace failed; the provider said: %s.",
				src.Resource.String(), resp.Diagnostics.Err())
		case src.RemoteState:
			return cty.NilVal, r.refuse(src, SummaryCrossStackStateUnavailable,
				"reading %s from its backend failed; the backend said: %s.",
				src.Resource.String(), resp.Diagnostics.Err())
		}
		return cty.NilVal, r.refuse(src, SummaryReadFailed,
			"reading %s before resolution failed; the provider said: %s.",
			src.Resource.String(), resp.Diagnostics.Err())
	}
	state := resp.State
	if state == cty.NilVal || state.IsNull() {
		switch {
		case src.TfeOutputs:
			return cty.NilVal, r.refuse(src, SummaryCrossStackOutputsUnavailable,
				"reading %s returned no output values; the workspace may have no current state version.",
				src.Resource.String())
		case src.RemoteState:
			return cty.NilVal, r.refuse(src, SummaryCrossStackStateUnavailable,
				"reading %s returned no state; the backend may be unreachable or misconfigured.",
				src.Resource.String())
		}
		return cty.NilVal, r.refuse(src, SummaryReadFailed,
			"reading %s before resolution returned no value.", src.Resource.String())
	}
	// The provider's schema decides what is sensitive, and the marks ride
	// the value into resolution, where a sensitive part reaching an
	// identity refuses exactly as any sensitive value does.
	if marks := dsSchema.Block.ValueMarks(state, nil, nil); len(marks) > 0 {
		state = state.MarkWithPaths(marks)
	}
	r.memo.remember(memoKey, unmarked, state)
	return state, true
}

// representativeInstance picks one absolute instance address for a
// terraform_remote_state read's encryption-key lookup
// (encryption.Encryption.RemoteState keys by name, derived from this
// address the same way [tf.Provider.ReadDataSource] derives it).
// One call serves every instance of a count- or for_each-expanded block
// (the same "one honest answer, shared" rule [reader.readSource]'s doc
// comment states), so any one instance's address is representative; the
// first module instance and the first key are simplest and deterministic.
func (r *reader) representativeInstance(src *Source, keys []addrs.InstanceKey) addrs.AbsResourceInstance {
	key := addrs.InstanceKey(addrs.NoKey)
	if len(keys) > 0 {
		key = keys[0]
	}
	modInst := addrs.RootModuleInstance
	if insts := r.insts.moduleInstancesOf(src.Module); len(insts) > 0 {
		modInst = insts[0]
	}
	return src.Resource.Instance(key).Absolute(modInst)
}

// lookupFor answers whole-resource data references from what the phase has
// read so far in one module - well-founded because sources read in
// dependency order.
//
// A MANAGED reference goes to #193's projector instead, which answers it
// from the resource block's own arguments with real values, evaluated
// through this same lookup: a projected argument that itself reads a data
// source sees that source's already-read value, for the same reason and by
// the same ordering that makes the data-source case well-founded. The
// projector is nil unless the analysis projected, so with the projection
// disabled this is byte-for-byte the lookup it was before.
func (r *reader) lookupFor(module addrs.Module) configs.StaticDataLookup {
	return func(addr addrs.Resource) (cty.Value, bool) {
		if addr.Mode == addrs.ManagedResourceMode {
			return r.proj.project(module, addr, r.lookupFor)
		}
		val, ok := r.agg[sourceKey(module, addr)]
		return val, ok
	}
}

// expansionKeys evaluates count/for_each - eligibility rule 2, now with the
// dependencies' real values in scope - into the block's instance keys.
// eachVals carries each key's own each.value, keyed the same way, for
// [reader.decodeConfigForInstance] to bind on a [Source.PerInstance] block;
// it is nil for a count-expanded or unexpanded block, where the only
// per-instance repetition value is the key itself.
func (r *reader) expansionKeys(src *Source, eval *configs.StaticEvaluator) ([]addrs.InstanceKey, map[string]cty.Value, bool) {
	rc := src.Config
	keys, eachVals, detail, ok := staticExpansion(r.ctx, src.Module, src.Resource.String(), rc.Count, rc.ForEach, eval)
	if !ok {
		return nil, nil, r.refuse(src, SummaryNotReadable, "%s's %s", src.Resource.String(), detail)
	}
	return keys, eachVals, true
}

// staticExpansion turns one block's count or for_each into its instance
// keys, with eachVals carrying each key's own each.value for a for_each
// (nil otherwise, where the key is the only repetition value there is). It
// is shared by the data-source read above and #193's managed-argument
// projection (managedproj.go), which needs the identical answer: a block
// whose instance keys are not knowable before the plan has no aggregate
// shape either way.
//
// detail is a sentence fragment naming the failure, for a caller to prefix
// with whatever it calls the block - "data.aws_subnet.x's " here.
func staticExpansion(ctx context.Context, module addrs.Module, subject string, count, forEach hcl.Expression, eval *configs.StaticEvaluator) ([]addrs.InstanceKey, map[string]cty.Value, string, bool) {
	switch {
	case count != nil:
		val, detail, ok := staticEvalExpr(ctx, module, subject, "count", count, eval)
		if !ok {
			return nil, nil, detail, false
		}
		if val.IsMarked() {
			return nil, nil, "count reads a sensitive value, so its instance keys cannot be computed before the plan.", false
		}
		if val.IsNull() || !val.IsWhollyKnown() {
			return nil, nil, "count does not evaluate to a value knowable before the plan.", false
		}
		num, err := convert.Convert(val, cty.Number)
		if err != nil {
			return nil, nil, fmt.Sprintf("count is not a number: %s.", err), false
		}
		var n int
		if convErr := numToInt(num, &n); convErr != nil || n < 0 {
			return nil, nil, "count is not a whole non-negative number.", false
		}
		keys := make([]addrs.InstanceKey, n)
		for i := range keys {
			keys[i] = addrs.IntKey(i)
		}
		return keys, nil, "", true

	case forEach != nil:
		val, detail, ok := staticEvalExpr(ctx, module, subject, "for_each", forEach, eval)
		if !ok {
			return nil, nil, detail, false
		}
		if val.IsMarked() {
			return nil, nil, "for_each reads a sensitive value, so its instance keys cannot be computed before the plan.", false
		}
		if val.IsNull() || !val.IsWhollyKnown() {
			return nil, nil, "for_each does not evaluate to a value knowable before the plan.", false
		}
		ty := val.Type()
		if !ty.IsMapType() && !ty.IsObjectType() && !ty.IsSetType() {
			return nil, nil, "for_each is neither a map nor a set of strings.", false
		}
		var names []string
		eachVals := make(map[string]cty.Value)
		for it := val.ElementIterator(); it.Next(); {
			k, v := it.Element()
			if ty.IsSetType() {
				// A set's key IS its element, so k stops being the
				// cty-synthesized key that is never marked and becomes
				// whatever the configuration put in the set.
				k = v
			}
			if k.IsMarked() {
				return nil, nil, "for_each reads a sensitive value, so its instance keys cannot be computed before the plan.", false
			}
			if k.Type() != cty.String || k.IsNull() || !k.IsKnown() {
				return nil, nil, "for_each has a key that is not a string.", false
			}
			names = append(names, k.AsString())
			eachVals[k.AsString()] = v
		}
		sort.Strings(names)
		keys := make([]addrs.InstanceKey, len(names))
		for i, name := range names {
			keys[i] = addrs.StringKey(name)
		}
		return keys, eachVals, "", true

	default:
		return []addrs.InstanceKey{addrs.NoKey}, nil, "", true
	}
}

func numToInt(num cty.Value, out *int) error {
	// IsMarked before AsBigFloat, which panics on a marked value. The one
	// caller today refuses a marked count before converting, so this is the
	// same answer arrived at one function earlier; it is tested here as
	// well because the guard that makes it safe is not in this function.
	if num.IsMarked() {
		return fmt.Errorf("sensitive")
	}
	bf := num.AsBigFloat()
	i64, acc := bf.Int64()
	if !bf.IsInt() || acc != 0 {
		return fmt.Errorf("not a whole number")
	}
	*out = int(i64)
	return nil
}

// staticEvalExpr evaluates one expression through a static evaluator,
// guarded the way every static evaluation on the live path is guarded. The
// returned detail is a sentence fragment naming the failure, for a caller to
// prefix with whatever it calls the block; it is empty on success.
func staticEvalExpr(ctx context.Context, module addrs.Module, subject, label string, expr hcl.Expression, eval *configs.StaticEvaluator) (val cty.Value, detail string, ok bool) {
	val, detail, _, ok = staticEvalExprRefused(ctx, module, subject, label, expr, eval)
	return val, detail, ok
}

// staticEvalExprRefused is [staticEvalExpr] with the underlying
// [configs.RefusedReference]-tagged diagnostic preserved rather than
// flattened into detail's plain text, for a caller that needs to know WHAT
// blocked the expression and not only that something did - moduleoutput.go's
// [moduleOutputLookup] is the one caller today, closing the same gap
// [firstHCLError] closes for [analyzer.evalRecorded] one layer further in:
// a module output's own expression can refuse on an uncovered managed
// reference exactly as a data source's own argument can, and that refusal
// must reach [Analysis.ManagedRefusals] the same way.
func staticEvalExprRefused(ctx context.Context, module addrs.Module, subject, label string, expr hcl.Expression, eval *configs.StaticEvaluator) (val cty.Value, detail string, refused *hcl.Diagnostic, ok bool) {
	// Kept alongside [staticeval.Evaluate]'s own recover rather than
	// replaced by it: that one covers the evaluation, this one covers the
	// rest of this function (expr.Range() below, firstHCLError and
	// hclDiags.Error() further down), which is the envelope this function
	// has always promised its callers. Both render the same sentence, from
	// the same label.
	defer func() {
		if rec := recover(); rec != nil {
			val, detail, refused, ok = cty.NilVal, fmt.Sprintf("%s could not be evaluated: %v.", label, rec), nil, false
		}
	}()
	ident := configs.StaticIdentifier{
		Module:    module,
		Subject:   fmt.Sprintf("%s's %s", subject, label),
		DeclRange: expr.Range(),
	}
	v, hclDiags, recovered := staticeval.Evaluate(ctx, eval, expr, ident)
	if recovered != nil {
		return cty.NilVal, fmt.Sprintf("%s could not be evaluated: %v.", label, recovered), nil, false
	}
	if hclDiags.HasErrors() {
		_, _, raw := firstHCLError(hclDiags)
		return cty.NilVal, fmt.Sprintf("%s is not statically evaluable: %s.", label, hclDiags.Error()), raw, false
	}
	return v, "", nil, true
}

// decodeConfig evaluates the block's arguments against the provider's own
// schema for the type, producing the config value ReadDataSource wants. It
// is used only for a block whose arguments are the same for every instance
// ([Source.PerInstance] false); [reader.decodeConfigForInstance] is its
// per-instance counterpart.
func (r *reader) decodeConfig(src *Source, eval *configs.StaticEvaluator, dsSchema providers.Schema) (val cty.Value, ok bool) {
	defer func() {
		if rec := recover(); rec != nil {
			val, ok = cty.NilVal, r.refuse(src, SummaryNotReadable,
				"%s's arguments could not be evaluated: %v.", src.Resource.String(), rec)
		}
	}()
	ident := configs.StaticIdentifier{
		Module:    src.Module,
		Subject:   src.Resource.String(),
		DeclRange: src.Config.DeclRange,
	}
	v, hclDiags := eval.DecodeBlock(r.ctx, src.Config.Config, dsSchema.Block.DecoderSpec(), ident)
	if hclDiags.HasErrors() {
		return cty.NilVal, r.refuse(src, SummaryNotReadable,
			"%s's arguments are not statically evaluable: %s.", src.Resource.String(), hclDiags.Error())
	}
	if !v.IsWhollyKnown() {
		return cty.NilVal, r.refuse(src, SummaryNotReadable,
			"%s's arguments evaluate to a value not knowable before the plan - an impure function such as uuid() or timestamp() is the usual cause.", src.Resource.String())
	}
	return v, true
}

// decodeConfigForInstance is [reader.decodeConfig]'s counterpart for a
// [Source.PerInstance] block: it decodes the same body against the same
// schema, but with this instance's own count.index or each.key/each.value
// bound instead of refused, the same binding
// [analyzer.withRepetitionPlaceholders] validated was legitimate for this
// block at analysis time - only now with the real value, because a real
// value is exactly what a guess must never stand in for on this path.
//
// It rebuilds the evaluation context itself rather than reusing
// [configs.StaticEvaluator.DecodeBlock]: that method resolves every
// referenced traversal through the module's static scope, and the static
// scope panics on count.index/each.key/each.value unconditionally
// (internal/configs/static_scope.go's GetCountAttr/GetForEachAttr) because
// it has no per-instance repetition data to answer with. This function
// supplies that data itself, the same way [identity]'s own per-instance
// resolution does (internal/live/identity/resolve.go's evalPure): resolve
// every OTHER reference through the static evaluator as usual, then bind
// "each"/"count" as one more variable on the resulting context before
// decoding.
func (r *reader) decodeConfigForInstance(src *Source, eval *configs.StaticEvaluator, dsSchema providers.Schema, key addrs.InstanceKey, eachVals map[string]cty.Value) (val cty.Value, ok bool) {
	defer func() {
		if rec := recover(); rec != nil {
			val, ok = cty.NilVal, r.refuse(src, SummaryNotReadable,
				"%s's arguments could not be evaluated: %v.", src.Resource.String(), rec)
		}
	}()
	rc := src.Config
	body := rc.Config
	spec := dsSchema.Block.DecoderSpec()

	selfRoots := make(map[string]bool, 2)
	if rc.Count != nil {
		selfRoots["count"] = true
	}
	if rc.ForEach != nil {
		selfRoots["each"] = true
	}

	ident := configs.StaticIdentifier{
		Module:    src.Module,
		Subject:   src.Resource.String(),
		DeclRange: rc.DeclRange,
	}

	// Expand any "dynamic" block first, the same two-phase split
	// [configs.StaticEvaluator.DecodeBlock] now uses for the non-per-instance
	// path ([reader.decodeConfig]) - this function cannot reuse DecodeBlock
	// itself because it also needs this instance's own count.index/
	// each.key/each.value bound, which DecodeBlock's static scope refuses
	// unconditionally. A dynamic block's own for_each reading this source's
	// own each/count is not supported here (it would need those bound
	// during expansion too); it refuses cleanly through the same "not
	// statically evaluable" path below rather than doing anything with a
	// wrong or guessed value.
	var expandTravs []hcl.Traversal
	for _, trav := range dynblock.ExpandVariablesHCLDec(body, spec) {
		if selfRoots[trav.RootName()] {
			continue
		}
		expandTravs = append(expandTravs, trav)
	}
	expandRefs, expandRefDiags := lang.References(addrs.ParseRef, expandTravs)
	if expandRefDiags.HasErrors() {
		return cty.NilVal, r.refuse(src, SummaryNotReadable,
			"%s's arguments are not statically evaluable: %s.", src.Resource.String(), expandRefDiags.Err())
	}
	expandCtx, expandCtxDiags := eval.EvalContextWithParent(r.ctx, nil, ident, expandRefs)
	if expandCtxDiags.HasErrors() {
		return cty.NilVal, r.refuse(src, SummaryNotReadable,
			"%s's arguments are not statically evaluable: %s.", src.Resource.String(), expandCtxDiags.Error())
	}
	if expandCtx == nil {
		expandCtx = &hcl.EvalContext{}
	}
	body = dynblock.Expand(body, expandCtx)

	var travs []hcl.Traversal
	for _, trav := range hcldec.Variables(body, spec) {
		if selfRoots[trav.RootName()] {
			continue
		}
		travs = append(travs, trav)
	}
	refs, refDiags := lang.References(addrs.ParseRef, travs)
	if refDiags.HasErrors() {
		return cty.NilVal, r.refuse(src, SummaryNotReadable,
			"%s's arguments are not statically evaluable: %s.", src.Resource.String(), refDiags.Err())
	}

	hclCtx, ctxDiags := eval.EvalContextWithParent(r.ctx, nil, ident, refs)
	if ctxDiags.HasErrors() {
		return cty.NilVal, r.refuse(src, SummaryNotReadable,
			"%s's arguments are not statically evaluable: %s.", src.Resource.String(), ctxDiags.Error())
	}
	if hclCtx == nil {
		hclCtx = &hcl.EvalContext{}
	}
	if len(selfRoots) > 0 {
		child := hclCtx.NewChild()
		vars := make(map[string]cty.Value, len(selfRoots))
		if selfRoots["count"] {
			idx, _ := key.(addrs.IntKey)
			vars["count"] = cty.ObjectVal(map[string]cty.Value{
				"index": cty.NumberIntVal(int64(idx)),
			})
		}
		if selfRoots["each"] {
			var keyVal, valueVal cty.Value
			if sk, ok := key.(addrs.StringKey); ok {
				keyVal = cty.StringVal(string(sk))
				valueVal, ok = eachVals[string(sk)]
				if !ok {
					valueVal = cty.NullVal(cty.DynamicPseudoType)
				}
			} else {
				keyVal = cty.UnknownVal(cty.String)
				valueVal = cty.UnknownVal(cty.DynamicPseudoType)
			}
			vars["each"] = cty.ObjectVal(map[string]cty.Value{
				"key":   keyVal,
				"value": valueVal,
			})
		}
		child.Variables = vars
		hclCtx = child
	}

	v, valDiags := hcldec.Decode(body, spec, hclCtx)
	if valDiags.HasErrors() {
		return cty.NilVal, r.refuse(src, SummaryNotReadable,
			"%s's arguments are not statically evaluable: %s.", src.Resource.String(), valDiags.Error())
	}
	if !v.IsWhollyKnown() {
		return cty.NilVal, r.refuse(src, SummaryNotReadable,
			"%s's arguments evaluate to a value not knowable before the plan - an impure function such as uuid() or timestamp() is the usual cause.", src.Resource.String())
	}
	return v, true
}

// store records one read's value(s): the module-level aggregate for later
// evaluation, and one entry per instance address of every instance of the
// module for resolution. stateFor answers one instance key's value - a
// constant function for a block whose instances share one answer, or a map
// lookup for a [Source.PerInstance] block whose instances do not.
func (r *reader) store(src *Source, keys []addrs.InstanceKey, stateFor func(addrs.InstanceKey) cty.Value) {
	var agg cty.Value
	switch keys[0].(type) {
	case nil:
		agg = stateFor(keys[0])
	case addrs.IntKey:
		vals := make([]cty.Value, len(keys))
		for i, k := range keys {
			vals[i] = stateFor(k)
		}
		agg = cty.TupleVal(vals)
	case addrs.StringKey:
		vals := make(map[string]cty.Value, len(keys))
		for _, k := range keys {
			vals[string(k.(addrs.StringKey))] = stateFor(k)
		}
		agg = cty.ObjectVal(vals)
	}
	r.agg[sourceKey(src.Module, src.Resource)] = agg

	for _, modInst := range r.insts.moduleInstancesOf(src.Module) {
		for _, key := range keys {
			addr := src.Resource.Instance(key).Absolute(modInst)
			r.results[addr.String()] = stateFor(key)
		}
	}
}
