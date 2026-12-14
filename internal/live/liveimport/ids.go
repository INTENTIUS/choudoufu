// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/live/foreign"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/importfill"
	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/live/providerscope"
	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/internal/live/substrate"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tracing"
	"github.com/intentius/choudoufu/internal/tracing/traceattrs"
	pkgidentity "github.com/intentius/choudoufu/pkg/identity"
	"github.com/intentius/choudoufu/pkg/registry"
)

// Adoption from a pairs file (GitHub issue #2446): `live-import -ids FILE`.
//
// A root whose state cannot be read is adopted from a list of (address, id)
// pairs. A pair is only a claim, so every one goes through a write gate
// before anything is written:
//
//  1. The address must be declared by the expanded configuration
//     ([CheckDeclared]). A marker at an address no block declares is one the
//     next plan acts on as undeclared, whose default policy is to destroy.
//  2. The pair's id is imported and read through the provider the block
//     uses, and the live object's markers are checked as -adopt checks them
//     (another estate's, a plunge stack's or chant's marker, this estate's
//     marker at another address, tags that can be set only at create, a type
//     that cannot be imported). A gone id is MISSING.
//  3. The instance's identity, evaluated per instance in its own module, is
//     compared with the live read: the rendered import id where the
//     configuration gives one, and the content-match arguments
//     (foreign.MatchArguments) where the type has them. A mismatch is refused
//     with both values; an argument that cannot be evaluated gives no write.
//  4. The root is planned with every pair that would be written marked: the
//     state is exactly those objects as just read, so a declared instance no
//     pair covers plans as a create. The bar is no create, destroy or
//     replace; in-place updates are listed and allowed.
//
// The dry run writes nothing: its provider calls are GetProviderSchema,
// ImportResourceState and ReadResource, and the plan's own. -approve runs
// the whole gate again in the same process and writes nothing unless the bar
// holds.
//
// A type whose ownership lives in the estate's record store (record-backed,
// record-located, or untaggable with no identity the configuration gives) is
// reported with carrier "record". A pair for one that passes the whole gate
// seeds its record under -approve (GitHub issue #2454), through the writers
// -state uses: the object for a record-backed type, the identity for the
// other two. The dry run reads the store, lists each record it would write,
// and plans the root with those instances in place, so the bar can hold. A
// stored record that differs from the one the pair would write refuses the
// pair with both values. [PairsRatification.keepRecordSeeds] is the one
// place that decides which record carriers Approve keeps.

// StatusRefused is a pair the write gate refused. It is not a ratification
// status: a refused pair never reaches ratification.
const StatusRefused Status = "REFUSED"

// Carrier is what carries a checked pair's ownership after -approve.
type Carrier string

const (
	// CarrierTags: the estate's markers, written by -approve.
	CarrierTags Carrier = "tags"
	// CarrierConfiguration: nothing to write; a plan finds the object from
	// the configuration alone (a concrete or parent-derived identity).
	CarrierConfiguration Carrier = "configuration"
	// CarrierRecord: the estate's record store. -approve writes the record
	// when [PairResult.Record] is set, and nothing otherwise.
	CarrierRecord Carrier = "record"
)

// RecordKind is what a seeded record holds.
type RecordKind string

const (
	// RecordKindObject: the whole object, for a record-backed type whose
	// value is its identity ([projection.SeedRecordForInstance]).
	RecordKindObject RecordKind = "object"
	// RecordKindIdentity: the object's identity, for a record-located or
	// untaggable type ([projection.SeedLocatedForInstance]).
	RecordKindIdentity RecordKind = "identity"
)

// RecordExisting is what the store held at a seed's key in the dry run.
type RecordExisting string

const (
	// RecordExistingNone: no record of this kind; -approve writes one.
	RecordExistingNone RecordExisting = "none"
	// RecordExistingSame: the same record; -approve reports
	// ALREADY_RECORDED and writes nothing.
	RecordExistingSame RecordExisting = "same"
)

// RecordSeed is the record -approve writes for a record-carried pair.
type RecordSeed struct {
	Kind RecordKind
	// Key is the record's key in the store; Store names the store, as the
	// configuration's record_store block does.
	Key   string
	Store string
	// Value is what the record holds, as an id: the object's id for
	// RecordKindObject, the import id or identity components for
	// RecordKindIdentity.
	Value    string
	Existing RecordExisting
}

// PlanFunc plans the root with state as its prior state, refreshing
// nothing, and returns the plan. It must write nothing.
type PlanFunc func(ctx context.Context, state *states.State) (*plans.Plan, tfdiags.Diagnostics)

// PairsRequest is [Request] with a pairs file in place of a state.
// Request.State is ignored: it is built here from the live reads.
// Request.Config is required: the gate is a comparison with it.
type PairsRequest struct {
	Request

	Pairs *PairsFile

	// Roster is the aws registry roster the create-only table comes from.
	// nil means [registry.Embedded].
	Roster *registry.Roster

	// Plan plans the root for the bar. nil makes no plan, and the bar then
	// does not hold.
	Plan PlanFunc

	// DataResults, Account and Region are what identity resolution reads
	// beyond configuration: the identity data reads (the caller's account,
	// a partition, a policy document) and the account and region the
	// root's default provider configuration runs in. Pairing resolves with
	// the same, through the same [rootResolver], so a pair it wrote is not
	// refused here for a reason it had resolved. A data source not in
	// DataResults is unknown, so what depends on it does not render.
	DataResults map[string]cty.Value
	Account     string
	Region      string
	// Schemas are the providers' resource schemas. Identity resolution
	// reads those of the families whose ids their schemas' shapes render
	// (Kubernetes), as pairing does; nil leaves every type to the hand
	// table.
	Schemas map[string]providers.Schema

	// Imports is -imports-out: the run's product is stock import blocks,
	// not markers. Every pair that passes the gate is planned as imported,
	// whatever would carry its ownership, no record store is read, and no
	// tag or record is listed. Such a run is never approved.
	Imports bool
}

// PairResult is one pair and what the gate made of it.
type PairResult struct {
	Pair     Pair
	TypeName string
	Status   Status
	Reason   string
	// Identity says what the identity check compared, or why it compared
	// nothing.
	Identity string
	Carrier  Carrier
	// Tags is every tag -approve writes for the pair; nil unless Carrier is
	// CarrierTags.
	Tags map[string]string
	// SlotNote is set for a count member that gets no tofu-slot from this
	// run.
	SlotNote string
	LiveID   string
	// Record is the record -approve writes for the pair; nil unless
	// Carrier is CarrierRecord and the record can be written.
	Record *RecordSeed
	// ImportID is the id -imports-out writes when it is not Pair.ID: the
	// form of the same object's id a create would leave in state
	// ([preferredImportID]).
	ImportID string
	// Variable is set for a pair the run derived whose id is a secret
	// ([GeneratedDerivation]): Pair.ID stays in memory, and the import
	// block reads the id from this root variable.
	Variable string
	// rung is the ownership rung the pair's carrier gives
	// ([Ratification.ownershipRung]), kept when -imports-out clears the
	// carrier.
	rung string
}

// PlanSummary is the bar's plan, by action.
type PlanSummary struct {
	Ran   bool
	Error string

	Creates  []string
	Updates  []string
	Deletes  []string
	Replaces []string
	// OutsideCreates is the creates whose provider no listing the pairs
	// came from holds ([listedProvidersOf]), less the generated values.
	OutsideCreates []string
	// outsideProviders is their provider types, and listing names the
	// families the pairs were listed from, for the bar's reason.
	outsideProviders []string
	listing          string

	// Unreachable is set when the plan could not run because these
	// terraform_remote_state reads failed; Other is every other error it
	// reported then. Error is the condition's one line.
	Unreachable []UnreachableRead
	Other       []string

	// Generated is the creates whose value existed only in the lost state
	// ([GeneratedValue]); plan is the plan they were read from.
	Generated []GeneratedValue
	plan      *plans.Plan

	// Quiet is every update the apply makes with no provider call, and
	// NoValueChange every update that calls the provider and changes no
	// value a read of the object shows ([classifyUpdates]).
	Quiet         []views.LiveImportIDsQuietUpdate
	NoValueChange []views.LiveImportIDsQuietUpdate
	// Writing is every other update, with the attributes it changes
	// ([classifyUpdates]).
	Writing []views.LiveImportIDsWritingUpdate
	// ComputedUnknown is every update that only marks computed values
	// unknown ([computedUnknownOnly]).
	ComputedUnknown []views.LiveImportIDsWritingUpdate
	// UnreadReplacePaths is every replace of an object the plan reads
	// before, with its forcing arguments and their proof
	// ([idsReplacePaths]). It adds to Replaces, which the bar counts.
	UnreadReplacePaths []views.LiveImportIDsReplacePaths
}

// PairsRatification is one -ids gate pass. Approve is its own, and writes
// nothing unless BarHolds.
type PairsRatification struct {
	*Ratification

	Path    string
	Results []PairResult
	Plan    PlanSummary

	BarHolds  bool
	BarReason string

	// Imports is whether the run was made for -imports-out
	// ([PairsRequest.Imports]).
	Imports bool

	// reads is every object a pair's import and read gave, by address:
	// what [PairsRatification.LiveValues] answers from.
	reads map[string]cty.Value

	// Derived is every declared generated value read back out of the
	// paired objects that hold it ([deriveGenerated]).
	Derived []GeneratedDerivation
}

// held is a pair that passed the declared, marker and read checks.
type held struct {
	result       int
	addr         addrs.AbsResourceInstance
	providerAddr addrs.AbsProviderConfig
	schema       providers.Schema
	obj          liveObject
	decl         DeclaredCheck
	// provider read the object, and reads another spelling of its id
	// ([sameObjectByID]).
	provider providers.Interface
}

// RatifyPairs runs the write gate over req.Pairs. Like [Ratify] it writes
// nothing.
func RatifyPairs(ctx context.Context, req PairsRequest) (*PairsRatification, tfdiags.Diagnostics) {
	ctx, span := tracing.Tracer().Start(ctx, "live-adopt.ratify-pairs",
		tracing.SpanAttributes(traceattrs.String("live.estate", req.Estate)),
	)
	defer span.End()

	var diags tfdiags.Diagnostics
	switch {
	case req.Pairs == nil:
		return nil, diags.Append(tfdiags.Sourceless(tfdiags.Error, "No pairs file",
			"live-import -ids needs a parsed pairs file, and none was given."))
	case req.Config == nil || req.Config.Module == nil:
		return nil, diags.Append(tfdiags.Sourceless(tfdiags.Error, "No configuration",
			"live-import -ids checks every pair against the root's configuration; run it in the root, after choudoufu init."))
	case req.Providers == nil:
		return nil, diags.Append(tfdiags.Sourceless(tfdiags.Error, "No provider access",
			"Reading a paired object from the live system needs a configured provider, and none was given."))
	case !discovery.ValidEstateName(req.Estate):
		return nil, diags.Append(tfdiags.Sourceless(tfdiags.Error, "Invalid estate name",
			fmt.Sprintf("Adopting from pairs needs the estate's name, matching the tofu-estate marker grammar in live/MARKERS.md. Got %q.", req.Estate)))
	}
	roster := req.Roster
	if roster == nil {
		r, err := registry.Embedded()
		if err != nil {
			return nil, diags.Append(tfdiags.Sourceless(tfdiags.Error, "No registry roster", err.Error()))
		}
		roster = r
	}

	// Identity is resolved the way pairing resolves it ([rootResolver]),
	// in rounds: a pair whose block's count or for_each is not statically
	// known is checked once the instances resolution lists, or another
	// block's instances, show it declared; each round's reads give the
	// next round's resolution the paired objects. Diagnostics are traced
	// and dropped as ratify drops its own: an instance that did not
	// resolve has no entry, and the check reads "no entry" as nothing it
	// can vouch for.
	cloud := req.Cloud
	if cloud.AccountID == "" {
		cloud.AccountID = req.Account
	}
	if cloud.Region == "" {
		cloud.Region = req.Region
	}
	rr := newRootResolver(req.Config, cloud, req.DataResults)
	rr.schemas = declaredSchemaIdentity(req.Config, req.Schemas)
	base, undetermined := expandDeclared(ctx, req.Config)

	out := &PairsRatification{Path: req.Pairs.Path, Imports: req.Imports}
	out.Results = make([]PairResult, len(req.Pairs.Pairs))
	pending := make([]int, 0, len(req.Pairs.Pairs))
	// A line that names its id by value_from: an environment variable's
	// id is read here, and a holder's after the paired objects are read.
	// Either id stays in memory, carried by a root variable as a derived
	// secret's is ([PairResult.Variable]).
	holderLines := map[string]int{}
	logSet := liveLogSet()
	for i, p := range req.Pairs.Pairs {
		out.Results[i] = PairResult{Pair: p, TypeName: p.Addr.Resource.Resource.Type}
		switch {
		case p.ValueFrom == PairValueFromHolder:
			holderLines[p.Addr.String()] = i
			continue
		case p.ValueFrom != "":
			name, _ := p.ValueFromEnv()
			value, set := os.LookupEnv(name)
			if !set || value == "" {
				return nil, diags.Append(tfdiags.Sourceless(tfdiags.Error, "Value not set",
					fmt.Sprintf("%s:%d: the pair for %s reads its id from the environment variable %s, and %s is not set in this run's environment. Set it and run again.", req.Pairs.Path, p.Line, p.Address, name, name)))
			}
			res := &out.Results[i]
			res.Variable = generatedValueVariable(p.Addr)
			if logSet != "" {
				res.Status = StatusRefused
				res.Reason = fmt.Sprintf("%s is set, and a provider's log can carry an import id, so the id %s holds is not read; unset it and run again.", logSet, name)
				continue
			}
			res.Pair.ID = value
		}
		pending = append(pending, i)
	}
	var holds []*held
	managed := map[string]cty.Value{}
	for len(pending) > 0 {
		rr.resolve(ctx, managed)
		all, _ := rr.expand(base, undetermined)
		var still []int
		for _, i := range pending {
			res := &out.Results[i]
			*res = PairResult{Pair: res.Pair, TypeName: res.TypeName, Variable: res.Variable}
			decl := rr.declared(ctx, res.Pair.Addr, all)
			if decl.Verdict == DeclaredUndetermined {
				res.Status = StatusRefused
				res.Reason = decl.Reason
				still = append(still, i)
				continue
			}
			if h := pairOne(ctx, req, roster, res, decl); h != nil {
				h.result = i
				holds = append(holds, h)
				managed[h.addr.String()] = h.obj.live
			}
		}
		if len(still) == len(pending) {
			break
		}
		pending = still
	}
	// A generated value read back out of the paired objects that hold it
	// joins the gate as a pair of its own (generated_value.go).
	paired := make(map[string]Pair, len(req.Pairs.Pairs))
	for i, p := range req.Pairs.Pairs {
		if generatedLogged(p, p.Addr.Resource.Resource.Type) != "" {
			// Refused above; the value is read back as with no log.
			continue
		}
		if p.ValueFrom == PairValueFromHolder {
			// Read back below, as with no line.
			continue
		}
		if p.ValueFrom != "" {
			if out.Results[i].Pair.ID == "" {
				continue
			}
			p.ID = out.Results[i].Pair.ID
		}
		paired[p.Addr.String()] = p
	}
	out.Derived = deriveGenerated(ctx, req.Config, holds, paired)
	derived := map[string]bool{}
	if len(out.Derived) > 0 {
		rr.resolve(ctx, managed)
		all, _ := rr.expand(base, undetermined)
		for _, g := range out.Derived {
			key := g.Addr.String()
			derived[key] = true
			line, isHolder := holderLines[key]
			if isHolder && g.Error != "" {
				res := &out.Results[line]
				res.Status = StatusRefused
				res.Reason = fmt.Sprintf("The line reads its id from the object that holds it (value_from holder), and none gave it: %s", g.Error)
				continue
			}
			if _, ok := paired[key]; ok || g.Error != "" {
				continue
			}
			p := Pair{Address: key, ID: g.ID, From: PairFromRead + ":" + g.FoundInText(), Addr: g.Addr}
			i := len(out.Results)
			if isHolder {
				p.ValueFrom, p.Line = PairValueFromHolder, out.Results[line].Pair.Line
				i = line
				out.Results[i] = PairResult{Pair: p, TypeName: g.Addr.Resource.Resource.Type, Variable: g.Variable}
			} else {
				out.Results = append(out.Results, PairResult{Pair: p, TypeName: g.Addr.Resource.Resource.Type, Variable: g.Variable})
			}
			res := &out.Results[i]
			if h := pairOne(ctx, req, roster, res, rr.declared(ctx, g.Addr, all)); h != nil {
				h.result = i
				holds = append(holds, h)
				managed[h.addr.String()] = h.obj.live
			}
		}
	}
	for key, line := range holderLines {
		if !derived[key] {
			res := &out.Results[line]
			res.Status = StatusRefused
			res.Reason = fmt.Sprintf("The line reads its id from the object that holds it (value_from holder), and %s is no generated value this run reads back: a holder is a paired object's argument set to exactly its value.", key)
		}
	}
	sort.Slice(holds, func(i, j int) bool { return holds[i].result < holds[j].result })
	rr.resolve(ctx, managed)
	out.reads = make(map[string]cty.Value, len(holds))
	for _, h := range holds {
		out.reads[h.addr.String()] = h.obj.live
	}

	// The identity check, after every read: a parent-derived identity is
	// rendered from its parents' live reads, and a parent may be paired on
	// a later line.
	byAddr := make(map[string]*held, len(holds))
	for _, h := range holds {
		byAddr[h.addr.String()] = h
	}
	liveOf := func(parent addrs.AbsResourceInstance, attr string) (string, bool) {
		h, ok := byAddr[parent.String()]
		if !ok {
			return "", false
		}
		return foreign.LiveArgument(h.obj.live, attr)
	}
	checks := checkPairsInOrder(ctx, rr, req.Config, holds, out.Results, liveOf)
	state := states.NewState()
	var passed []*held
	for i, h := range holds {
		res := &out.Results[h.result]
		note, refusal, unevaluable := checks[i].note, checks[i].refusal, checks[i].unevaluable
		if unevaluable && req.Imports {
			// An import block writes no tag, and the person's own plan
			// compares the block's arguments with the object it imports. A
			// configuration that gives nothing to compare leaves that plan as
			// the check; it is no reason to drop a pair the person named.
			note, refusal = "Not compared: "+refusal+" The root's plan with this import block is the check.", ""
		}
		res.Identity = note
		if refusal != "" {
			res.Status = StatusRefused
			res.Reason = refusal + " Nothing is written for it."
			continue
		}
		if why := holdInState(state, h.addr, h.providerAddr, h.schema, h.obj); why != "" {
			res.Status = StatusRefused
			res.Reason = why
			continue
		}
		passed = append(passed, h)
	}

	inner := req.Request
	inner.State = state
	rat, ratDiags := ratify(ctx, inner)
	diags = diags.Append(ratDiags)
	if rat == nil {
		return nil, diags
	}
	// The in-memory state carries no root outputs: there is no prior
	// estate whose outputs a migration would carry over.
	rat.rootOutputs = nil
	out.Ratification = rat

	entries := make(map[string]Entry, len(rat.Entries))
	for _, e := range rat.Entries {
		entries[e.Addr.String()] = e
	}
	sim := states.NewState()
	seeds := map[string]bool{}
	for _, h := range passed {
		res := &out.Results[h.result]
		key := h.addr.String()
		e, ok := entries[key]
		if !ok {
			res.Status = StatusMissing
			res.Reason = "The ratification pass did not reach this instance."
			continue
		}
		res.Status = e.Status
		res.Reason = e.Detail
		res.LiveID = e.LiveID
		res.Carrier = out.carrierOf(rr.resolved, e)
		res.rung = out.ownershipRung(res.Carrier, key)
		if req.Imports {
			// An import block brings the object into state whatever would
			// carry its ownership, so the plan holds every pair that gets
			// one. No ownership is written, so no entry has a carrier.
			res.Carrier = ""
			if res.Status != StatusMissing {
				_ = holdInState(sim, h.addr, h.providerAddr, h.schema, h.obj)
				if h.provider != nil && res.Variable == "" {
					if id := preferredImportID(ctx, h, res.Pair.ID); id != "" {
						res.ImportID = id
						res.Identity = strings.TrimSpace(res.Identity + fmt.Sprintf(" The import block uses id %q, which reads the same object.", id))
					}
				}
			}
			continue
		}
		switch res.Carrier {
		case CarrierTags, CarrierConfiguration:
			_ = holdInState(sim, h.addr, h.providerAddr, h.schema, h.obj)
		case CarrierRecord:
			// The plan bar sees the instance as recorded only when its
			// record can be written; otherwise its block plans as a
			// create and the bar does not hold.
			if out.planRecordSeed(ctx, req.Config, h.addr, res) {
				seeds[key] = true
				_ = holdInState(sim, h.addr, h.providerAddr, h.schema, h.obj)
			}
		}
	}
	out.keepRecordSeeds(seeds)

	out.Plan = planBar(ctx, req.Plan, sim, req.Config, listedProvidersOf(req.Pairs))
	out.Plan.Generated = generatedValues(ctx, req.Providers, out.Plan.plan, req.Config)
	uc := classifyUpdates(ctx, req.Config, out.Plan.plan, byAddr, req.Schemas)
	out.Plan.Quiet, out.Plan.NoValueChange, out.Plan.Writing, out.Plan.ComputedUnknown = uc.Quiet, uc.NoValueChange, uc.Writing, uc.ComputedUnknown
	classManifestReadAsImport(out.Plan.Writing, byAddr)
	out.Plan.UnreadReplacePaths = idsReplacePaths(ctx, req.Config, out.Plan.plan, req.Schemas, byAddr, req.Providers)
	if req.Imports {
		out.BarHolds, out.BarReason = out.Plan.barFor("with every import block in place")
	} else {
		out.BarHolds, out.BarReason = out.Plan.bar()
	}

	slots := rat.migrationSlots()
	if !req.Imports {
		// The marker write's own verdict, from the function -approve runs
		// (approve_cochange.go), so the dry run and -approve agree.
		out.refuseAtApprove(ctx, slots)
	}
	for i := range out.Results {
		if req.Imports {
			break
		}
		res := &out.Results[i]
		if res.Carrier != CarrierTags {
			continue
		}
		res.Tags = out.markerTags(res.Pair.Addr, slots)
		res.SlotNote = out.slotNote(res.Pair.Addr, res.TypeName, slots)
	}

	span.SetAttributes(
		traceattrs.Int64("live.pairs", int64(len(out.Results))),
		traceattrs.Bool("live.bar_holds", out.BarHolds),
	)
	return out, diags
}

// unprovenLoggedID is why p's id, taken from a log or show -json, is not
// known to be the id the provider imports a typeName by, or "". It is the
// one check of a pair that depends on where the pair came from.
func unprovenLoggedID(p Pair, typeName string) string {
	if loggedIDProof(p, typeName) == pkgidentity.IDProofRefused {
		return fmt.Sprintf("A logged or shown id is the state's id attribute, and nothing proves that for %s it is the whole id the provider imports by.", typeName)
	}
	return ""
}

// loggedIDProof is what the not-proven-id table of typeName's provider says
// of p's id when p was read from a log, show -json or a state file
// ([pkgidentity.IDProofOf]), or "" for a pair from a listing or by hand.
// [pkgidentity.IDProofRefused] is the one [unprovenLoggedID] refuses;
// [pkgidentity.IDProofNone], a provider with no table, is taken as the
// import id and reported as such.
func loggedIDProof(p Pair, typeName string) pkgidentity.IDProof {
	if !readFromSource(p) {
		return ""
	}
	return pkgidentity.IDProofOf(typeName)
}

// generatedLogged is why p, from a log or show -json, is never a pair for
// typeName, a value terraform generated with no cloud object: the logged id
// is not the value (a random_password logs id "none"). "" for any other
// pair; a hand line stays the person's decision. The value is read back out
// of the objects that hold it instead, as with no log.
func generatedLogged(p Pair, typeName string) string {
	if !readFromSource(p) {
		return ""
	}
	if !recordBackedType(typeName) {
		return ""
	}
	return fmt.Sprintf("%s is a value terraform generated, and no cloud object holds it: a logged or shown id is not its value, so a log never pairs it. Its value is read back out of the resources that hold it, as with no log.", typeName)
}

// pairOne is the declared, type, read and marker checks for one pair. It
// fills res's status on a refusal or a gone id and returns nil then;
// otherwise it returns what the identity check and the state need.
func pairOne(ctx context.Context, req PairsRequest, roster *registry.Roster, res *PairResult, decl DeclaredCheck) *held {
	p := res.Pair
	addr := p.Addr
	typeName := res.TypeName
	refuse := func(format string, args ...any) *held {
		res.Status = StatusRefused
		res.Reason = fmt.Sprintf(format, args...)
		return nil
	}

	switch decl.Verdict {
	case Undeclared:
		return refuse("%s Nothing is written for it.", decl.Reason)
	case DeclaredUndetermined:
		return refuse("%s", decl.Reason)
	}

	if pkgidentity.NotImportable(typeName) {
		return refuse("%s cannot be imported by its provider, so it cannot be adopted from a pair.", typeName)
	}
	if why := generatedLogged(p, typeName); why != "" {
		return refuse("%s", why)
	}
	if why := unprovenLoggedID(p, typeName); why != "" {
		return refuse("%s Pair it by hand with its import id (\"from\":\"hand\").", why)
	}
	if cfnType, ok := roster.CloudControlType(typeName); ok {
		if createOnly, _ := roster.TagsCreateOnly(cfnType); createOnly {
			return refuse("%s (%s) takes tags only when it is created, so writing this estate's markers onto the existing object would replace it. Adoption never replaces an object to mark it; nothing was read or written.", cfnType, typeName)
		}
	}

	providerAddr := providerscope.ResolveResource(decl.Module, decl.Instance.Resource)
	provider, err := req.Providers.ConfiguredProvider(ctx, providerAddr)
	if err != nil {
		return refuse("Provider %s could not be used, so the object could not be read: %s.", providerAddr, err)
	}
	schema, err := resourceSchema(ctx, provider, typeName)
	if err != nil {
		return refuse("%s.", err)
	}

	obj, why, gone := importAndRead(ctx, provider, schema, typeName, p.ID)
	switch {
	case gone:
		res.Status = StatusMissing
		res.Reason = fmt.Sprintf("The live system reports that %s %q does not exist. Nothing is written for it.", typeName, p.ID)
		return nil
	case why != "":
		return refuse("%s", why)
	}
	if importfill.Has(typeName) && schema.Block != nil {
		types := make(map[string]cty.Type, len(schema.Block.Attributes))
		for name, a := range schema.Block.Attributes {
			types[name] = a.Type
		}
		obj.live = fillImported(ctx, decl, typeName, types, obj.live)
	}
	res.LiveID = liveIDFrom(typeName, obj.live)

	if why := liveForeignOwner(providerAddr, schema, obj.live, req.Estate, addr); why != "" {
		return refuse("%s Nothing was written.", why)
	}
	return &held{addr: addr, providerAddr: providerAddr, schema: schema, obj: obj, decl: decl, provider: provider}
}

// checkPairIdentity compares the configuration's identity for h with the
// object its pair read. note says what was compared (or why nothing was);
// refusal is set when the two disagree or an identity argument cannot be
// evaluated, and unevaluable says it is the second: nothing disagreed, the
// configuration just gave nothing to compare.
//
// se answers an identity argument that reads another resource of the
// folder ([siblingEval]); nil leaves such an argument unevaluable.
func checkPairIdentity(ctx context.Context, rr *rootResolver, h *held, pairID string, liveOf func(addrs.AbsResourceInstance, string) (string, bool), se *siblingEval) (note, refusal string, unevaluable bool) {
	note, refusal, unevaluable = checkPairIdentityOnce(ctx, rr, h, pairID, liveOf, se)
	return note, refusal, refusal != "" && unevaluable
}

// pairCheck is one held pair's identity check.
type pairCheck struct {
	note, refusal string
	unevaluable   bool
}

// checkPairsInOrder runs the identity check of every held pair, in rounds:
// a pair whose identity argument reads another paired resource of the
// folder is checked again once that resource's own pair has passed, since
// only a pair that passed is read for another's argument. It ends when a
// round passes nothing new, so a cycle, or a pair that rests on a refused
// one, keeps its first refusal. checks[i] is holds[i]'s.
func checkPairsInOrder(ctx context.Context, rr *rootResolver, root *configs.Config, holds []*held, results []PairResult, liveOf func(addrs.AbsResourceInstance, string) (string, bool)) []pairCheck {
	checks := make([]pairCheck, len(holds))
	byAddr := make(map[string]*held, len(holds))
	for _, h := range holds {
		byAddr[h.addr.String()] = h
	}
	passed := map[string]bool{}
	var data map[string]cty.Value
	if rr != nil {
		data = rr.data
	}
	pending := make([]int, len(holds))
	for i := range holds {
		pending[i] = i
	}
	for round := 0; len(pending) > 0 && round <= len(holds); round++ {
		se := newSiblingEval(ctx, root, data, func(a addrs.AbsResourceInstance) (cty.Value, bool) {
			h, ok := byAddr[a.String()]
			if !ok || !passed[a.String()] {
				return cty.NilVal, false
			}
			return h.obj.live, true
		})
		var still []int
		grew := false
		for _, i := range pending {
			h := holds[i]
			note, refusal, unevaluable := checkPairIdentity(ctx, rr, h, results[h.result].Pair.ID, liveOf, se)
			checks[i] = pairCheck{note: note, refusal: refusal, unevaluable: unevaluable}
			switch {
			case refusal == "":
				passed[h.addr.String()] = true
				grew = true
			case unevaluable:
				still = append(still, i)
			}
		}
		if !grew {
			break
		}
		pending = still
	}
	return checks
}

func checkPairIdentityOnce(ctx context.Context, rr *rootResolver, h *held, pairID string, liveOf func(addrs.AbsResourceInstance, string) (string, bool), se *siblingEval) (string, string, bool) {
	typeName := h.addr.Resource.Resource.Type
	liveID := liveIDFrom(typeName, h.obj.live)
	var checked []string

	sameID := func(rendered, how string) string {
		if rendered == pairID || (liveID != "" && rendered == liveID) {
			checked = append(checked, fmt.Sprintf("%s %q matches", how, rendered))
			return ""
		}
		// Another spelling of the same id (an event rule's "default/name"
		// and "name"): the provider imports both, and the two reads name
		// one object.
		if sameObjectByID(ctx, h, rendered) {
			checked = append(checked, fmt.Sprintf("%s %q reads the same object as id %q", how, rendered, pairID))
			return ""
		}
		// Two spellings of one id that the provider does not both import
		// (a diagnostic setting's "<target>|<name>" and the ARM form of
		// the same two parts): the parts the rendered id is built from are
		// the object's own attributes, read back with these values.
		values, split := renderedAttrValues(typeName, h.schema, rendered)
		if attrs, ok := identityValuesOnLive(values, h.obj.live, pairID, liveID); split && ok {
			checked = append(checked, fmt.Sprintf("%s %q and id %q name one object: its %s read back as the configuration gives them", how, rendered, pairID, strings.Join(attrs, " and ")))
			return ""
		}
		return fmt.Sprintf("The configuration gives %s the %s %q, and the pair names id %q (the live object reads %q). The pair does not name the object this address declares.", h.addr, how, rendered, pairID, liveID)
	}

	res, found := identity.Resolution{}, false
	if rr != nil {
		res, found = rr.resolution(h.addr)
	}
	switch {
	case found && res.Class == identity.ClassConcrete && res.ImportID != "":
		rendered, how := res.ImportID, "import id"
		if form, ok := assetImportForm(ctx, h, res); ok && form != rendered {
			// The provider's import form for the type, which names the
			// project the identity leaves to its scope.
			rendered, how = form, "import id in its provider's import form"
		}
		if why := sameID(rendered, how); why != "" {
			return "", why, false
		}
	case found && res.Class == identity.ClassNeedsDiscovery:
		if arn, ok := rr.composedID(ctx, typeName, h.decl.Instance); ok {
			if why := sameID(arn, "ARN composed from its configuration and the account,"); why != "" {
				return "", why, false
			}
		}
	case found && res.Class == identity.ClassParentDerived && res.Formula != nil:
		rendered, ok := res.Formula.Render(liveOf)
		if !ok {
			return "", fmt.Sprintf("%s's import id is built from %s, and at least one of them is not paired in this file or its live read does not carry the value, so the identity cannot be evaluated.", h.addr, joinAddrs(res.Formula.Parents)), true
		}
		if why := sameID(rendered, "import id built from its parents,"); why != "" {
			return "", why, false
		}
	}

	if args, ok := foreign.MatchArguments(typeName); ok {
		inst := h.decl.Instance
		for _, name := range args {
			want, why := staticeval.ArgumentScoped(ctx, inst.Module, inst.Resource, name, inst.Rep)
			var rests []string
			if why != "" {
				// It reads another resource of the folder: that resource's
				// configuration, or its certain pair's read, answers it.
				v, on, ok := se.argument(h.addr, inst.Resource, inst.Rep, name)
				if !ok {
					return "", fmt.Sprintf("%s's identity argument %s cannot be evaluated from configuration: %s.", h.addr, name, why), true
				}
				want, rests = v, on
			}
			got, ok := foreign.LiveArgument(h.obj.live, name)
			if !ok || got != want {
				return "", fmt.Sprintf("The configuration sets %s's %s = %q%s, and the object the pair names reads %s = %q.", h.addr, name, want, restsNote(rests), name, got), false
			}
			checked = append(checked, fmt.Sprintf("%s %q matches%s", name, want, restsNote(rests)))
		}
	}
	// A type paired on its listed row's properties, where the row carries
	// less than the block states: the arguments the join leaves to this
	// check are compared with the object read ([propertyJoin.confirm]).
	for _, name := range confirmArguments(typeName) {
		inst := h.decl.Instance
		want, why := staticeval.ArgumentScoped(ctx, inst.Module, inst.Resource, name, inst.Rep)
		if why != "" {
			return "", fmt.Sprintf("%s's argument %s, which its pair was not matched on, cannot be evaluated from configuration: %s.", h.addr, name, why), true
		}
		got, ok := foreign.LiveArgument(h.obj.live, name)
		if !ok || got != want {
			return "", fmt.Sprintf("The configuration sets %s's %s = %q, and the object the pair names reads %s = %q. The pair does not name the object this address declares.", h.addr, name, want, name, got), false
		}
		checked = append(checked, fmt.Sprintf("%s %q matches", name, want))
	}
	if len(checked) > 0 {
		return strings.Join(checked, "; ") + ".", "", false
	}
	// A name built around a generated value: the pair's id must fit the
	// text around it ([generatedNamePattern]).
	var pc *patternContext
	if rr != nil {
		pc = &patternContext{schemas: rr.schemas}
	}
	if p, ok := generatedNamePattern(ctx, h.decl.Instance, h.addr, pc); ok {
		_, fits := p.fit(pairID)
		if !fits && liveID != "" {
			_, fits = p.fit(liveID)
		}
		if !fits {
			return "", fmt.Sprintf("The configuration names %s %s, and the pair names id %q. The pair does not name the object this address declares.", h.addr, p.text, pairID), false
		}
	}

	// Nothing was compared. Whether that is a gap in this instance's
	// configuration or a fact about its type decides between no write and
	// a pass the plan bar still stands behind.
	switch {
	case recordBackedType(typeName) || (found && (res.Class == identity.ClassRecordBacked || res.Class == identity.ClassRecordLocated)):
		return "Not compared: its identity is held in the estate's record store, not in configuration, so no argument of the block names the object. What was checked: the address is declared, the pair's id was imported and read, and the root's plan, with this record in place, compares the block's arguments with the object read.", "", false
	case !found:
		if _, admitted := identity.LookupType(typeName); admitted {
			return "", fmt.Sprintf("Identity resolution produced nothing for %s, so its identity cannot be evaluated from configuration.", h.addr), true
		}
		return "Not compared: the identity table has no row for this type, so the configuration gives no identity to compare.", "", false
	case res.Class == identity.ClassNeedsDiscovery:
		switch res.Cause {
		case identity.DiscoveryServerAssigned, identity.DiscoveryUniqueName, identity.DiscoveryCloudUnknown,
			identity.DiscoveryNameOmitted, identity.DiscoveryNamePrefix:
			return fmt.Sprintf("Not compared: %s The root's plan is the check.", strings.TrimSpace(res.Reason)), "", false
		default:
			return "", fmt.Sprintf("%s's identity cannot be evaluated from configuration: %s", h.addr, strings.TrimSpace(res.Reason)), true
		}
	default:
		return "", fmt.Sprintf("%s's identity cannot be evaluated from configuration (class %s).", h.addr, res.Class), true
	}
}

func joinAddrs(list []addrs.AbsResourceInstance) string {
	parts := make([]string, 0, len(list))
	for _, a := range list {
		parts = append(parts, a.String())
	}
	return strings.Join(parts, ", ")
}

// carrierOf is what carries one ratified entry's ownership after -approve.
// -ids and -state both read it, so the two plan their bar over the same
// idea of which instances -approve leaves in place.
// ownershipRung names the rung carrier holds key's ownership on: "tag",
// "label" when the marker surface the type's schema carries is a labels
// map, a Kubernetes label or a manifest, "record", "configuration", or ""
// for no carrier.
func (r *Ratification) ownershipRung(carrier Carrier, key string) string {
	switch carrier {
	case CarrierTags:
		if el := r.eligible[key]; el != nil {
			if el.labelled || el.manifested {
				return "label"
			}
			if el.schema.Block != nil {
				if surface, ok := substrate.SurfaceOf(el.providerAddr.Provider.Type, el.schema.Block); ok {
					switch surface {
					case markers.SurfaceLabels, markers.SurfaceGoogleLabels, markers.SurfaceManifest:
						return "label"
					case markers.SurfaceTags, markers.SurfaceARMTags:
						return "tag"
					}
				}
			}
		}
		return "tag"
	case CarrierRecord:
		return "record"
	case CarrierConfiguration:
		return "configuration"
	}
	return ""
}

// ownership is the report's ownership rung for r and, for "none", why.
func (r PairResult) ownership(imports bool) (string, string) {
	switch {
	case r.Status == StatusRefused || r.Status == StatusMissing || r.Status == StatusUnadmittedType || r.rung == "":
		why := r.Reason
		if why == "" {
			why = "No check placed its ownership on any rung."
		}
		return "none", why
	case r.rung == "record" && !imports && r.Record == nil:
		// -ids writes a record only where it planned one.
		return "none", "No record can be written for it: " + r.Reason
	}
	return r.rung, ""
}

func (r *Ratification) carrierOf(resolved *identity.Result, e Entry) Carrier {
	key := e.Addr.String()
	switch {
	case r.eligible[key] != nil:
		return CarrierTags
	case r.recordable[key] != nil, r.located[key] != nil:
		return CarrierRecord
	case e.Status == StatusUntaggable:
		if recordBackedType(e.TypeName) {
			return CarrierRecord
		}
		if resolved != nil {
			if res, ok := resolved.Get(e.Addr); ok && (res.Class == identity.ClassConcrete || res.Class == identity.ClassParentDerived) {
				return CarrierConfiguration
			}
		}
		return CarrierRecord
	}
	return ""
}

// keepRecordSeeds is where -ids decides which records it writes: the
// record carriers of the pairs in seeds, each of which passed the declared,
// read, marker and identity checks and has a record [planRecordSeed] could
// plan, and no other. Every other record carrier ratify built (a pair whose
// record conflicts, an untaggable instance the configuration finds on its
// own) is dropped, so Approve writes nothing for it. Approve itself runs only
// when the bar holds, so a seed passes exactly the gate a tag write passes.
//
// An untaggable instance's identity is moved to the located carrier, whose
// write is the same [projection.SeedLocatedForInstance] call and whose
// outcome is RECORDED or ALREADY_RECORDED rather than SKIPPED.
func (p *PairsRatification) keepRecordSeeds(seeds map[string]bool) {
	r := p.Ratification
	for key := range r.recordable {
		if !seeds[key] {
			delete(r.recordable, key)
		}
	}
	for key := range r.located {
		if !seeds[key] {
			delete(r.located, key)
		}
	}
	for key, sub := range r.residuable {
		if seeds[key] {
			r.located[key] = &located{*sub}
		}
		delete(r.residuable, key)
	}
}

// planRecordSeed plans the record -approve writes for a record-carried pair
// that passed the gate, reading the store for what it already holds there.
// It returns true and sets res.Record when the record can be written or is
// already there. It returns false, with the reason added to res, when there
// is no store or no record can be built from what was read, and refuses the
// pair when the store holds a different record or cannot be read.
func (p *PairsRatification) planRecordSeed(ctx context.Context, cfg *configs.Config, addr addrs.AbsResourceInstance, res *PairResult) bool {
	r := p.Ratification
	key := addr.String()
	store := r.recordStore
	refuse := func(format string, args ...any) bool {
		res.Status = StatusRefused
		res.Carrier = ""
		res.Reason = fmt.Sprintf(format, args...) + " Nothing is written for it."
		return false
	}

	rec, sub := r.recordable[key], r.located[key]
	if sub == nil {
		if u := r.residuable[key]; u != nil {
			sub = &located{*u}
		}
	}
	if rec == nil && sub == nil {
		// No carrier: a secret this configuration's strict { secrets }
		// refuses to keep, or an object whose recorded form could not be
		// decoded. The reason already says which.
		return false
	}
	if store == nil {
		res.Reason += " No record_store is configured, so there is nowhere to write its record; nothing is written for it, and its block plans as a create."
		return false
	}
	seed := &RecordSeed{Key: projection.RecordKey(store.Prefix(), addr), Store: recordStoreLabel(cfg), Existing: RecordExistingNone}

	if rec != nil {
		seed.Kind = RecordKindObject
		val, _ := rec.value.UnmarkDeep()
		seed.Value = liveIDFrom(rec.typeName, val)
		stored, keyExists, found, err := store.GetObjectFresh(ctx, addr)
		switch {
		case err != nil:
			return refuse("The record store could not be read for %s, so whether it already holds a different record is not known: %s.", addr, err)
		case found:
			storedVal, _ := stored.UnmarkDeep()
			if storedVal.RawEquals(val) {
				seed.Existing = RecordExistingSame
				break
			}
			storedID := liveIDFrom(rec.typeName, storedVal)
			if storedID != seed.Value {
				return refuse("The record store already holds %s with id %q, and the pair reads id %q. A stored record is never overwritten.", addr, storedID, seed.Value)
			}
			return refuse("The record store already holds %s with id %q and different attributes from the object the pair reads (%s). A stored record is never overwritten.", addr, storedID, joinList(differingAttrs(storedVal, val)))
		case keyExists:
			return refuse("The record store already holds a record of another kind at %s, and an object record is never written over it.", addr)
		}
	} else {
		seed.Kind = RecordKindIdentity
		want, ok := projection.LocatedRecordFromIn(sub.typeName, sub.schema, sub.applied, r.providerValues(sub.typeName, sub.providerAddr))
		if !ok {
			res.Reason += " Its identity cannot be recorded in full from the object read, so nothing is written for it, and its block plans as a create."
			return false
		}
		seed.Value = locatedLabel(want)
		have, _, _, found, err := store.GetIdentityFresh(ctx, addr)
		switch {
		case err != nil:
			return refuse("The record store could not be read for %s, so whether it already holds a different identity is not known: %s.", addr, err)
		case found && sameLocated(have, want):
			seed.Existing = RecordExistingSame
		case found:
			return refuse("The record store already holds %s's identity as %s, and the pair reads %s. A stored record is never overwritten.", addr, locatedLabel(have), seed.Value)
		}
	}
	res.Record = seed
	return true
}

// recordStoreLabel names the configuration's record store the way its
// block does, with the bucket or directory when one is set.
func recordStoreLabel(cfg *configs.Config) string {
	if cfg == nil || cfg.Module == nil || cfg.Module.Live == nil || cfg.Module.Live.RecordStore == nil {
		return "record_store"
	}
	rs := cfg.Module.Live.RecordStore
	label := fmt.Sprintf("record_store %q", rs.Type)
	switch {
	case rs.Bucket != "":
		label += " (bucket " + rs.Bucket + ")"
	case rs.Path != "":
		label += " (" + rs.Path + ")"
	}
	return label
}

// locatedLabel renders an identity record as its import id, or its
// components as sorted name=value pairs.
func locatedLabel(rec projection.LocatedRecord) string {
	if rec.ImportID != "" {
		return rec.ImportID
	}
	parts := make([]string, 0, len(rec.Components))
	for k, v := range rec.Components {
		parts = append(parts, k+"="+v)
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

func sameLocated(a, b projection.LocatedRecord) bool {
	if a.ImportID != b.ImportID || len(a.Components) != len(b.Components) {
		return false
	}
	for k, v := range a.Components {
		if bv, ok := b.Components[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

// differingAttrs names the top-level attributes on which two objects
// differ, without their values: a record-backed object can hold secret
// material.
func differingAttrs(a, b cty.Value) []string {
	if !a.Type().IsObjectType() || !b.Type().IsObjectType() {
		return []string{"its type"}
	}
	names := map[string]bool{}
	for n := range a.Type().AttributeTypes() {
		names[n] = true
	}
	for n := range b.Type().AttributeTypes() {
		names[n] = true
	}
	var out []string
	for n := range names {
		if !a.Type().HasAttribute(n) || !b.Type().HasAttribute(n) || !a.GetAttr(n).RawEquals(b.GetAttr(n)) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	if len(out) == 0 {
		return []string{"its type"}
	}
	return out
}

// markerTags is every tag -approve writes on addr: the estate, the address
// (with continuation tags when it does not fit one), and the slot when
// [Ratification.migrationSlots] settles one. A label or field-manager
// carrier writes the estate only.
func (p *PairsRatification) markerTags(addr addrs.AbsResourceInstance, slots map[string]string) map[string]string {
	e := p.eligible[addr.String()]
	if e == nil {
		return nil
	}
	tags := map[string]string{discovery.TagEstate: p.Estate}
	if e.labelled || e.manifested || e.fieldGranular {
		return tags
	}
	for i, chunk := range discovery.SplitAddress(discovery.EscapeAddress(addr.String())) {
		tags[discovery.AddressTagKey(i)] = chunk
	}
	if slot, ok := slots[addr.String()]; ok {
		tags[discovery.TagSlot] = slot
	}
	return tags
}

// slotNote is set for a count member whose type wants a tofu-slot that this
// run does not settle: the next plan's discovery pass adds it.
func (p *PairsRatification) slotNote(addr addrs.AbsResourceInstance, typeName string, slots map[string]string) string {
	if _, isCount := countIndex(addr); !isCount {
		return ""
	}
	if _, ok := slots[addr.String()]; ok {
		return ""
	}
	e := p.eligible[addr.String()]
	if e == nil || e.labelled || e.manifested || e.fieldGranular {
		return ""
	}
	if !serverAssignedType(typeName) && !p.instanceNeedsDiscovery(addr) {
		return ""
	}
	return fmt.Sprintf("No tofu-slot: the paired indices of %s do not run from zero without a gap, or the set already carries slots, so this run writes none and the next plan adds it.", addr.ContainingResource())
}

// planBar plans the root over sim, the objects -approve would leave marked.
func planBar(ctx context.Context, plan PlanFunc, sim *states.State, config *configs.Config, listed listedProviders) PlanSummary {
	if plan == nil {
		return PlanSummary{Error: "this run had no way to plan the root."}
	}
	ctx, span := tracing.Tracer().Start(ctx, "live-adopt.ratify-pairs.plan")
	defer span.End()
	p, diags := plan(ctx, sim)
	if diags.HasErrors() || p == nil {
		return planFailure(ctx, config, diags)
	}
	return summarizePlan(p, listed)
}

// listedProviders is the provider types whose objects a listing the pairs
// came from can hold, and those listings' families. The registry roster's
// provider is always one: a run with no listing pair checks against it.
type listedProviders struct {
	types    map[string]bool
	families []string
}

func (l listedProviders) holds(p addrs.Provider) bool {
	return p.Type == registryProviderType || l.types[p.Type]
}

// listingPhrase names the listings, for a reason.
func (l listedProviders) listingPhrase() string {
	if len(l.families) == 0 {
		return "the listing"
	}
	return "the " + strings.Join(l.families, " and ") + " listing"
}

// listedProvidersOf is the providers of the families pairs's listing
// lines name: a node id's first segment is its listing's inventory.
func listedProvidersOf(pairs *PairsFile) listedProviders {
	out := listedProviders{types: map[string]bool{}}
	if pairs == nil {
		return out
	}
	seen := map[string]bool{}
	for _, p := range pairs.Pairs {
		if p.FromKind() != PairFromIndex {
			continue
		}
		node := strings.TrimPrefix(p.From, PairFromIndex+":")
		inv, _, _ := strings.Cut(node, "/")
		sub, ok := substrate.ForInventory(inv)
		if !ok || seen[inv] {
			continue
		}
		seen[inv] = true
		out.families = append(out.families, inv)
		for _, t := range sub.ProviderTypes() {
			out.types[t] = true
		}
	}
	sort.Strings(out.families)
	return out
}

// summarizePlan sorts a plan's managed resource changes by action. Data
// reads and no-ops are left out.
func summarizePlan(p *plans.Plan, listed listedProviders) PlanSummary {
	out := PlanSummary{Ran: true, plan: p, listing: listed.listingPhrase()}
	outside := map[string]bool{}
	if p.Changes == nil {
		return out
	}
	for _, rc := range p.Changes.Resources {
		if rc == nil || rc.Addr.Resource.Resource.Mode != addrs.ManagedResourceMode {
			continue
		}
		addr := rc.Addr.String()
		if rc.DeposedKey != states.NotDeposed {
			addr += " (deposed " + string(rc.DeposedKey) + ")"
		}
		switch rc.Action {
		case plans.Create:
			out.Creates = append(out.Creates, addr)
			if !listed.holds(rc.ProviderAddr.Provider) && !recordBackedType(rc.Addr.Resource.Resource.Type) {
				out.OutsideCreates = append(out.OutsideCreates, addr)
				if t := rc.ProviderAddr.Provider.Type; !outside[t] {
					outside[t] = true
					out.outsideProviders = append(out.outsideProviders, t)
				}
			}
		case plans.Update:
			out.Updates = append(out.Updates, addr)
		case plans.Delete, plans.Forget:
			out.Deletes = append(out.Deletes, addr)
		case plans.DeleteThenCreate, plans.CreateThenDelete, plans.ForgetThenCreate:
			out.Replaces = append(out.Replaces, addr)
		}
	}
	for _, l := range []*[]string{&out.Creates, &out.Updates, &out.Deletes, &out.Replaces, &out.OutsideCreates, &out.outsideProviders} {
		sort.Strings(*l)
	}
	return out
}

// bar is whether the plan clears the -ids bar, and why not.
func (s PlanSummary) bar() (bool, string) {
	return s.barFor("with every pair that would be written marked")
}

// barFor is [PlanSummary.bar] with the plan's premise worded by the caller.
func (s PlanSummary) barFor(premise string) (bool, string) {
	if !s.Ran {
		return false, "the root's plan is the bar, and " + s.Error
	}
	parts := s.barParts()
	if len(parts) == 0 {
		return true, ""
	}
	if s.OutsideOnly() {
		listing := s.listing
		if listing == "" {
			listing = "the listing"
		}
		return false, fmt.Sprintf("%s, the root's plan has %d to create (%s). Each is a resource of %s, which %s does not hold, so no pair names it. Match each one by hand, or set it aside until after the import. Then run again.", premise, len(s.OutsideCreates), strings.Join(s.OutsideCreates, ", "), providerList(s.outsideProviders), listing)
	}
	return false, premise + ", the root's plan has " + strings.Join(parts, ", ") +
		". The bar is no create, destroy or replace: a create there is either an object no pair names yet, or one that does not exist. Pair what exists, then run again." +
		generatedReason(s.Generated)
}

// providerList names provider types for a reason.
func providerList(types []string) string {
	if len(types) == 0 {
		return "a provider"
	}
	if len(types) == 1 {
		return "provider " + types[0]
	}
	return "providers " + strings.Join(types, " and ")
}

// OutsideOnly is whether the bar fails on creates alone, every one of a
// provider outside the listing.
func (s PlanSummary) OutsideOnly() bool {
	return s.Ran && len(s.Creates) > 0 && len(s.OutsideCreates) == len(s.Creates) && len(s.Deletes) == 0 && len(s.Replaces) == 0
}

// barParts lists what breaks the bar, by action: creates, destroys and
// replaces, each with its addresses. Empty when the bar holds.
func (s PlanSummary) barParts() []string {
	var parts []string
	if n := len(s.Creates); n > 0 {
		parts = append(parts, fmt.Sprintf("%d to create (%s)", n, strings.Join(s.Creates, ", ")))
	}
	if n := len(s.Deletes); n > 0 {
		parts = append(parts, fmt.Sprintf("%d to destroy (%s)", n, strings.Join(s.Deletes, ", ")))
	}
	if n := len(s.Replaces); n > 0 {
		parts = append(parts, fmt.Sprintf("%d to replace (%s)", n, strings.Join(s.Replaces, ", ")))
	}
	return parts
}

// view is the plan as the -ids and -state reports print it.
func (s PlanSummary) view() views.LiveImportIDsPlan {
	v := views.LiveImportIDsPlan{
		Ran:      s.Ran,
		Error:    s.Error,
		Create:   len(s.Creates),
		Update:   len(s.Updates),
		Delete:   len(s.Deletes),
		Replace:  len(s.Replaces),
		Creates:  nonNil(s.Creates),
		Updates:  nonNil(s.Updates),
		Deletes:  nonNil(s.Deletes),
		Replaces: nonNil(s.Replaces),
		Blocked:  s.blockedView(),
	}
	v.Generated = generatedView(s.Generated)
	v.Quiet = s.Quiet
	v.NoValueChange = s.NoValueChange
	v.Writing = s.Writing
	v.ComputedUnknown = s.ComputedUnknown
	v.UnreadReplacePaths = s.UnreadReplacePaths
	if !s.Ran {
		v.NotRun = planNotRun(s)
	}
	return v
}

// planNotRun is the one sentence the report gives when the root's plan
// did not run.
func planNotRun(s PlanSummary) string {
	why := strings.TrimSuffix(strings.TrimSpace(s.Error), ".")
	if why == "" {
		why = "no plan was asked for"
	}
	line := "The plan was not run (" + why + "), so no update is classified; the pairs and ids above were still checked."
	if len(s.Unreachable) > 0 {
		line += " Once the remote state read resolves, classify the plan you will apply with live-import -classify-plan=<its show -json file>."
	}
	return line
}

// stampedCounts counts an -approve run's outcomes for the -ids and -state
// reports, and indexes them by address. Both are empty for a nil stamp.
func stampedCounts(stamp *StampReport) (*views.LiveImportIDsStamped, map[string]StampOutcome) {
	outcomes := map[string]StampOutcome{}
	if stamp == nil {
		return nil, outcomes
	}
	counts := &views.LiveImportIDsStamped{}
	for _, o := range stamp.Outcomes {
		outcomes[o.Addr.String()] = o
		switch o.Outcome {
		case OutcomeStamped:
			counts.Stamped++
		case OutcomeAlreadyStamped:
			counts.AlreadyStamped++
		case OutcomeRecorded:
			counts.Recorded++
		case OutcomeSensitivityRecorded:
			counts.SensitivityRecorded++
		case OutcomeAlreadyRecorded:
			counts.AlreadyRecorded++
		case OutcomeFailed:
			counts.Failed++
		default:
			counts.Skipped++
		}
	}
	return counts, outcomes
}

// Approve writes the tags and records the dry run listed, after the gate
// RatifyPairs ran in this same process. When the bar does not hold it writes nothing and
// returns a nil report.
func (p *PairsRatification) Approve(ctx context.Context) (*StampReport, tfdiags.Diagnostics) {
	if p == nil || p.Ratification == nil || !p.BarHolds || p.Imports {
		return nil, nil
	}
	return p.Ratification.Approve(ctx)
}

// Document is the -ids report: the dry run's, or with stamp the -approve
// run's. approve is whether the run was given -approve.
func (p *PairsRatification) Document(approve bool, stamp *StampReport) views.LiveImportIDsDocument {
	doc := views.LiveImportIDsDocument{
		Format:    views.LiveImportIDsFormat,
		PairsFile: p.Path,
		Approve:   approve,
		BarHolds:  p.BarHolds,
		BarReason: p.BarReason,
		// Only the creates of providers outside the listing break the bar.
		BarOutsideOnly: !p.BarHolds && p.Plan.OutsideOnly(),
		Wrote:          stamp != nil,
		Entries:        []views.LiveImportIDsEntry{},
	}
	if p.Ratification != nil {
		doc.Estate = p.Estate
	}
	var outcomes map[string]StampOutcome
	doc.Stamped, outcomes = stampedCounts(stamp)
	for _, r := range p.Results {
		id := r.Pair.ID
		hide := func(s string) string { return s }
		if r.Variable != "" {
			// A secret's id: the entry names the variable that carries it.
			secret := r.Pair.ID
			hide = func(s string) string { return hideSecret(s, secret) }
			id = "var." + r.Variable
		}
		e := views.LiveImportIDsEntry{
			Address:  r.Pair.Addr.String(),
			Type:     r.TypeName,
			ID:       id,
			From:     r.Pair.From,
			Status:   string(r.Status),
			Reason:   hide(r.Reason),
			Identity: hide(r.Identity),
			Carrier:  string(r.Carrier),
			IDProof:  string(loggedIDProof(r.Pair, r.TypeName)),
			Tags:     map[string]string{},
			SlotNote: r.SlotNote,
		}
		for k, v := range r.Tags {
			e.Tags[k] = v
		}
		e.Ownership, e.OwnershipReason = r.ownership(p.Imports)
		e.OwnershipReason = hide(e.OwnershipReason)
		if r.Record != nil {
			e.Record = &views.LiveImportIDsRecord{
				Kind:     string(r.Record.Kind),
				Store:    r.Record.Store,
				Key:      r.Record.Key,
				Value:    hide(r.Record.Value),
				Existing: string(r.Record.Existing),
			}
		}
		if stamp != nil {
			if o, ok := outcomes[e.Address]; ok {
				e.Outcome = string(o.Outcome)
				e.OutcomeDetail = o.Detail
				if o.Outcome == OutcomeStamped {
					e.TagsWritten = map[string]string{}
					for k, v := range r.Tags {
						e.TagsWritten[k] = v
					}
				}
			}
		}
		doc.Entries = append(doc.Entries, e)

		c := &doc.Counts
		c.Pairs++
		switch {
		case r.Status == StatusRefused:
			c.Refused++
		case r.Status == StatusMissing:
			c.Missing++
		case r.Carrier == CarrierTags:
			c.WouldWrite++
		case r.Carrier == CarrierConfiguration:
			c.FoundByConfiguration++
		case r.Carrier == CarrierRecord:
			c.RecordCarried++
			if r.Record != nil {
				c.WouldRecord++
			}
		default:
			c.NotWritten++
		}
	}
	doc.Plan = p.Plan.view()
	doc.Recovered = RecoveredView(p.Derived)
	return doc
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
