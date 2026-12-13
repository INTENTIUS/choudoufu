// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/live/strict"
	"github.com/intentius/choudoufu/internal/plans/objchange"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tracing"
	"github.com/intentius/choudoufu/internal/tracing/traceattrs"
)

// Outcome is what Approve did, or did not do, about one resource instance.
type Outcome string

const (
	// OutcomeStamped means the write landed: the provider's
	// ApplyResourceChange returned no error for a tags-only change adding
	// tofu-estate and tofu-address.
	OutcomeStamped Outcome = "STAMPED"

	// OutcomeAlreadyStamped means the live object already carried this
	// estate's markers naming this exact address. A no-op, on purpose: a
	// second live-import run over the same state is idempotent rather than
	// re-writing tags that already say the right thing.
	OutcomeAlreadyStamped Outcome = "ALREADY_STAMPED"

	// OutcomeRecorded means this instance is record-backed - its value is
	// its identity, and no live object exists to carry a tag - and Approve
	// seeded the estate's record store with the object the state recorded.
	// This is the whole migration for such a resource, and it is what GitHub
	// issue #340 found missing: without it a migrated random_pet,
	// null_resource, terraform_data or local_file has its generated value
	// nowhere, and the first live-plan after the migration proposes creating
	// it from scratch.
	OutcomeRecorded Outcome = "RECORDED"

	// OutcomeSensitivityRecorded means the record store already held this
	// exact object, written before this fork persisted which of an object's
	// attributes are sensitive, and Approve rewrote it to carry them. The
	// value, the private bytes and the status are unchanged; only the
	// recorded sensitivity moved. [projection.SeedMarksAdded] is the case.
	//
	// It is its own outcome rather than a [OutcomeRecorded] with different
	// Detail text, which is GitHub issue #344's own stated reason for
	// SeedRecordForInstance returning a [projection.SeedResult] instead of a
	// bool: the report counts by outcome, so folding the upgrade into
	// RECORDED makes a re-migration of fifty long-standing records print
	// "50 resource(s) newly recorded" - the exact miscount the enumeration
	// was introduced to end, left in place because only the per-row Detail
	// was changed. Pinned by
	// TestSensitivityUpgradeIsNotCountedAsNewlyRecorded.
	OutcomeSensitivityRecorded Outcome = "SENSITIVITY_RECORDED"

	// OutcomeAlreadyRecorded means the record store already held exactly
	// this object for this address. A no-op, on purpose, and the same
	// idempotence [OutcomeAlreadyStamped] gives the tag write: a second
	// live-import run over the same state file writes nothing twice.
	OutcomeAlreadyRecorded Outcome = "ALREADY_RECORDED"

	// OutcomeSkipped means Ratify never made this resource eligible - its
	// Status was MISSING, UNADMITTED_TYPE or UNTAGGABLE - so Approve never
	// attempted a write. Detail repeats the ratification reason.
	OutcomeSkipped Outcome = "SKIPPED"

	// OutcomeFailed means a write was attempted and refused or failed: a
	// marker conflict with another estate or another address, a plan that
	// would replace the resource or move something besides tags, or a
	// provider error. Detail says which. A failure here is per-resource; the
	// run continues to the rest.
	OutcomeFailed Outcome = "FAILED"
)

// StampOutcome is what happened, or did not happen, to one resource
// instance during Approve.
type StampOutcome struct {
	Addr     addrs.AbsResourceInstance
	TypeName string
	Outcome  Outcome
	Detail   string

	// coChanges names the co-changes the marker write carried that the
	// unread proof accepted and the provider's returned state holds as
	// planned, and written is that returned state. [recordCoChanges]
	// records them as residue. Both are empty for every write without one.
	coChanges []string
	written   cty.Value
}

// StampReport is what one Approve call did, one outcome per Entry the
// Ratification carried - so a caller never has to cross-reference this
// report against the ratification report to see why a resource was not
// touched.
type StampReport struct {
	Estate   string
	Outcomes []StampOutcome

	// IdentitiesRecorded is GitHub issue #364 unit A2's own count: how many
	// instances Approve gave a kind=identity record this run, across every
	// carrier that can hold one - stamped (in addition to its marker),
	// untaggable, and markers=record selected. It deliberately excludes
	// record-backed instances (kind=object; see [recordOne]) and any
	// instance already counted through OutcomeRecorded/
	// OutcomeAlreadyRecorded for a DIFFERENT reason (a record-backed
	// object's own value). It is not one of the per-Outcome counts on
	// purpose: a stamped instance's identity write rides alongside its
	// STAMPED outcome rather than displacing it, so this axis needs its own
	// counter or it would have nowhere to be seen at all.
	IdentitiesRecorded int
}

// Failed is how many entries' writes ended FAILED. A nil report has none.
func (r *StampReport) Failed() int {
	if r == nil {
		return 0
	}
	n := 0
	for _, o := range r.Outcomes {
		if o.Outcome == OutcomeFailed {
			n++
		}
	}
	return n
}

// notATagsOnlyPlan is the whole of what stands between a planned tag write
// and an apply: the sentence to report if this plan must not be applied, or
// "" if it may be.
//
// The three refusals are the ones approveOne has always made inline, lifted
// into one function because a stamp now plans more than once - see
// [syntheticConfigs] - and a second candidate configuration must be judged by
// exactly the same rules as the first, not by a copy of them that drifts.
// Nothing here is new but the named attribute paths on the replacement
// refusal, which internal/live/mv's checkPlan has always printed.
//
// armInBody is [eligible.armInBody]: the write sets an azapi body's tags, so
// the body may change there and nowhere else ([changedOutsideARMTags]).
func notATagsOnlyPlan(block *configschema.Block, prior cty.Value, typeName string, resp providers.PlanResourceChangeResponse, armInBody bool) string {
	if resp.Diagnostics.HasErrors() {
		return fmt.Sprintf("The provider failed while planning the tag write: %s. Nothing was written.", resp.Diagnostics.Err())
	}
	if len(resp.RequiresReplace) > 0 {
		return replacementRefusal(typeName, resp)
	}
	if resp.PlannedState == cty.NilVal || resp.PlannedState.IsNull() {
		return "Planning the tag write produced no object at all. This is a provider bug; nothing was written."
	}
	if extra := changedOutsideARMTags(block, prior, resp.PlannedState, armInBody); len(extra) > 0 {
		return fmt.Sprintf("Stamping this %s would also change %s. Approve is a tags-only write; nothing was written. Run live-plan to see what else has drifted and resolve that first.", typeName, strings.Join(extra, ", "))
	}
	return ""
}

// replacementRefusal is the sentence both marker writes report when the
// provider says the write would replace the object, naming the paths.
func replacementRefusal(typeName string, resp providers.PlanResourceChangeResponse) string {
	paths := make([]string, 0, len(resp.RequiresReplace))
	for _, p := range resp.RequiresReplace {
		paths = append(paths, tfdiags.FormatCtyPath(p))
	}
	sort.Strings(paths)
	return fmt.Sprintf("Stamping this %s would require replacing it, according to the provider (%s). A migration never destroys anything; nothing was written.", typeName, strings.Join(paths, ", "))
}

// Approve stamps this estate's markers - tofu-estate and tofu-address, and
// only those two - onto every resource Ratify found eligible (VERIFIED or
// DRIFTED), and reports one outcome for every resource Ratify reported at
// all.
//
// This is the only method in this package that writes to the live system.
// Each write is its own PlanResourceChange / ApplyResourceChange pair on one
// instance, the same tags-only pattern
// [github.com/intentius/choudoufu/internal/live/mv] uses for a rename: a plan
// that would replace the resource, or that would move anything besides its
// tags, is refused before ApplyResourceChange is ever called - for that
// resource. A refusal, or any other per-resource failure, does not stop the
// rest of the run: every remaining resource still gets its own attempt and
// its own outcome.
//
// Approve makes no call back into the tfstate this Ratification was built
// from: everything it needs (the live object, its private data, its
// identity, the provider connection) was already carried forward by
// [Ratify]. See the package doc, "What Ratify never does".
//
// GitHub issue #327: for every VERIFIED or DRIFTED entry, Approve also tries
// to record [projection.RecordResidueForInstance]'s residue classification,
// independent of whether the tag write itself succeeds - it is its own
// provider conversation, using the object Ratify already read rather than
// the (possibly still-unmarked) object the tag write produces. This is what
// closes the gap a migrate would otherwise leave open forever: without it, a
// residue-shaped attribute (one an SDKv2 resource's Read only ever preserves
// from its prior, never reads from the remote) has no residue record until
// a choudoufu apply first classifies it, so the FIRST live-plan after a
// clean migrate sees it null - a phantom update for an ordinary argument, a
// phantom REPLACE for a ForceNew one.
//
// GitHub issue #340: and for every RECORD-BACKED entry, which by definition
// has no live object and therefore never reaches a tag write at all, Approve
// seeds the estate's record store from the state's own object instead - see
// [recordOne]. That is the whole of what migrating such a resource means,
// and while it did not happen a migrated estate lost every generated value
// it had: the run reported success, and the next live-plan proposed creating
// random_pet, null_resource, terraform_data and local_file from nothing.
//
// GitHub issue #341: and the residue write above is NOT limited to the
// entries that reach a tag write. An admitted resource whose provider schema
// has no tags argument is still a real cloud object with real arguments, and
// while its residue was unreachable, a clean migrate of one left an estate
// proposing the same phantom update forever - measured on
// aws_route53_record.allow_overwrite, over an untaggable population of 342 of
// [identity.DefaultTable]'s 1040 rows. Such an entry keeps
// [OutcomeSkipped], because what was skipped is the marker write and that is
// what this axis reports; no count this command prints moves as a result.
// GitHub issue #583: Approve runs [Ratification.entryWork] over at most this
// many entries at once when nothing else settles it.
//
// Ten, because that is the number stock uses. An OpenTofu apply of the very
// same estate walks its graph at -parallelism 10 by default
// (internal/tofu/context.go), and each of those slots is the same kind of
// work a stamp is: one PlanResourceChange plus one ApplyResourceChange on one
// instance, through the same provider process, against the same account. An
// operator who can apply this configuration has already been running ten of
// these concurrently at every apply, so a migration that does the same asks
// the account for nothing it has not already been asked for - which is the
// whole argument, and it is why the default is not tuned higher on the
// strength of an emulator run. floci does not throttle (issue #567 says so in
// its opening paragraph), so no measurement taken against it can justify a
// number above the one real AWS has already been shown to tolerate.
//
// Set it per run with live-import's own -parallelism, exactly as stock's
// apply takes it.
const DefaultParallelism = 10

// entryResult is one entry's whole contribution to a [StampReport], kept
// together so [Ratification.Approve] can collect it BY INDEX rather than
// appending it as it arrives. That is the ordering guarantee StampReport's
// doc comment makes ("one outcome per Entry the Ratification carried"), and
// under concurrency it is the only thing keeping it: goroutines finish in
// whatever order the provider answers them.
type entryResult struct {
	outcome StampOutcome
	diags   tfdiags.Diagnostics

	// identities is what this entry added to [StampReport.IdentitiesRecorded]
	// - 0 or 1 - summed in index order for the same reason the outcomes are
	// collected in index order, though a sum is order-insensitive: the
	// counter has no business being written from several goroutines at once.
	identities int
}

// Approve is the write half of adoption, traced as "live-adopt.approve" with
// the children "live-adopt.approve.entries" (the concurrent per-entry writes)
// and "live-adopt.approve.root-outputs".
func (r *Ratification) Approve(ctx context.Context) (*StampReport, tfdiags.Diagnostics) {
	ctx, span := tracing.Tracer().Start(ctx, "live-adopt.approve",
		tracing.SpanAttributes(
			traceattrs.String("live.estate", r.Estate),
			traceattrs.Int64("live.entries", int64(len(r.Entries))),
		),
	)
	defer span.End()

	var diags tfdiags.Diagnostics

	// GitHub issue #372: the third marker key, for the count sets where this
	// migration can settle it without a discovery pass. Computed once for the
	// whole ratification because a slot is a fact about a SET and Approve's
	// loop is per instance - see [Ratification.migrationSlots], which is also
	// where the three cases it declines to compute are written down.
	slotFor := r.migrationSlots()

	// GitHub issue #583. Each entry's work is independent of every other's -
	// its own carrier, its own provider round trip, its own record key - so
	// the loop runs up to r.parallelism of them at once. Three properties are
	// deliberately unchanged by that:
	//
	//  1. [notATagsOnlyPlan] still gates every resource individually, inside
	//     [approveOne], from that resource's own plan response. Nothing about
	//     it is hoisted, shared or evaluated per batch; concurrency changes
	//     which goroutine calls it and nothing else.
	//  2. Every entry still gets its own attempt and its own outcome, and a
	//     failure never stops the rest. There is no errgroup and no
	//     cancellation here on purpose: an errgroup's first error would
	//     abandon the entries still queued, which is precisely the
	//     partial-failure behaviour this loop has always refused to have.
	//  3. Results are collected by index and only assembled once every
	//     goroutine has finished, so the report reads in ratification order
	//     no matter what order the writes landed in.
	results := make([]entryResult, len(r.Entries))
	par := r.parallelism
	if par < 1 {
		par = DefaultParallelism
	}
	if par > len(r.Entries) {
		par = len(r.Entries)
	}
	if par < 1 {
		// No entries at all: nothing to size a semaphore for.
		par = 1
	}
	entriesCtx, entriesSpan := tracing.Tracer().Start(ctx, "live-adopt.approve.entries")
	sem := make(chan struct{}, par)
	var wg sync.WaitGroup
	for i, entry := range r.Entries {
		sem <- struct{}{}
		wg.Add(1)
		go func(i int, entry Entry) {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = r.entryWork(entriesCtx, entry, slotFor[entry.Addr.String()])
		}(i, entry)
	}
	wg.Wait()
	entriesSpan.End()

	rep := &StampReport{Estate: r.Estate, Outcomes: make([]StampOutcome, 0, len(results))}
	for _, res := range results {
		rep.Outcomes = append(rep.Outcomes, res.outcome)
		rep.IdentitiesRecorded += res.identities
		diags = diags.Append(res.diags)
	}

	// GitHub issue #349: carry the state file's root output values across
	// too. They are the one thing in a stock state file that had no carrier
	// on this side, so every migrated estate's next live plan called
	// every output new. Nothing about it is per-entry, which is why it sits
	// after the loop rather than in it, and nothing about it can fail a
	// migration - see [projection.WriteRootOutputValues], which reports
	// nothing and logs what it could not write.
	outputsCtx, outputsSpan := tracing.Tracer().Start(ctx, "live-adopt.approve.root-outputs")
	projection.WriteRootOutputValues(outputsCtx, r.rootOutputStore, r.rootOutputs)
	outputsSpan.End()

	var stamped, failed int
	for _, o := range rep.Outcomes {
		switch o.Outcome {
		case OutcomeStamped, OutcomeRecorded:
			stamped++
		case OutcomeFailed:
			failed++
		}
	}
	span.SetAttributes(
		traceattrs.Int64("live.written", int64(stamped)),
		// A FAILED outcome is a write the run refused or could not make.
		traceattrs.Int64("live.refusals", int64(failed)),
		traceattrs.Int64("live.identities_recorded", int64(rep.IdentitiesRecorded)),
	)
	if diags.HasErrors() {
		tracing.SetSpanError(span, diags)
	}

	return rep, diags
}

// entryWork is what [Ratification.Approve] does about one entry: the whole of
// its former loop body, lifted out unchanged so it can run on its own
// goroutine. It reads only this ratification's immutable lookup maps and the
// carrier they hold for this one address, and every write it makes is to a
// record key derived from that same address - so two entryWork calls share
// nothing but the provider connection, which the provider protocol already
// serves concurrently (stock's own graph walk calls it from ten goroutines at
// a time).
//
// It returns its contribution instead of appending it, which is issue #583's
// ordering guarantee in one signature.
func (r *Ratification) entryWork(ctx context.Context, entry Entry, slot string) entryResult {
	var res entryResult

	if rec, ok := r.recordable[entry.Addr.String()]; ok {
		// Issue #340. A record-backed instance is never also eligible
		// (see [recordable]), so this branch and the ones below are
		// alternatives, not a sequence. Its whole record is kind=object -
		// the record IS the instance - so it never adds to
		// rep.IdentitiesRecorded, which counts kind=identity records
		// only.
		res.outcome = recordOne(ctx, r.recordStore, entry.Addr, rec)
		r.reportProgress(entry, res.outcome)
		res.diags = res.diags.Append(unwrittenCarrierDiag(r.recordStore, entry.Addr, rec.typeName))
		return res
	}
	if loc, ok := r.located[entry.Addr.String()]; ok {
		// Issue #365 slice 2's migrate-time half: this instance is
		// [Config]'s selection's, so its identity goes into the
		// estate's record store's located namespace and no tag is
		// written. Residue is still recorded exactly as it is for an
		// ordinary eligible instance - see [located]'s doc comment.
		res.outcome = locateOne(ctx, r.recordStore, entry.Addr, loc, r.providerValues(loc.typeName, loc.providerAddr))
		r.reportProgress(entry, res.outcome)
		res.diags = res.diags.Append(unwrittenCarrierDiag(r.recordStore, entry.Addr, loc.typeName))
		if res.outcome.Outcome == OutcomeRecorded || res.outcome.Outcome == OutcomeAlreadyRecorded {
			res.identities++
		}
		res.diags = res.diags.Append(recordResidueFor(ctx, r.recordStore, r.secrets, entry.Addr, &loc.residuable))
		return res
	}
	elig, ok := r.eligible[entry.Addr.String()]
	if !ok {
		res.outcome = StampOutcome{
			Addr:     entry.Addr,
			TypeName: entry.TypeName,
			Outcome:  OutcomeSkipped,
			Detail:   "Not stamped: " + entry.Detail,
		}
		r.reportProgress(entry, res.outcome)
		// GitHub issue #341. Not stamped is not the same as nothing to
		// do. An admitted, untaggable resource is a real cloud object
		// with real arguments, and a migration is the only moment
		// anything can classify the ones its provider never reads back.
		// The outcome stays SKIPPED on purpose - the marker write is what
		// was skipped, and that is what this axis reports - so no count
		// this run prints moves.
		untaggable := r.residuable[entry.Addr.String()]
		res.diags = res.diags.Append(recordResidueFor(ctx, r.recordStore, r.secrets, entry.Addr, untaggable))
		// GitHub issue #364 unit A2: an untaggable instance's identity -
		// composite where the provider's own identity schema says so,
		// else the import ID [identity.LocatedIdentityPlanFor] names -
		// goes into the record store the same way a markers=record
		// selected instance's does, from the same object issue #341's
		// residue classifier above already reads (res.applied, decoded
		// against the provider's current schema). It is nil for an
		// instance ratifyOne never built a carrier for at all -
		// UNADMITTED_TYPE, MISSING, or a record-backed secret this
		// configuration's strict { secrets } refused to seed - and
		// there is nothing to derive an identity from for any of those.
		if untaggable != nil {
			if recorded, err := seedIdentityFor(ctx, r.recordStore, entry.Addr, untaggable.providerAddr, untaggable.typeName, untaggable.schema, untaggable.applied, r.providerValues(untaggable.typeName, untaggable.providerAddr)); err != nil {
				res.diags = res.diags.Append(tfdiags.Sourceless(tfdiags.Warning, projection.SummaryLocatedIdentityNotRecorded, fmt.Sprintf(
					"The identity read for %s was not recorded: %s. If this type has no list route either, a later live-plan will not be able to find this instance again until its identity is recorded some other way.",
					entry.Addr, err,
				)))
			} else if recorded {
				res.identities++
			}
		}
		return res
	}
	if elig.fieldGranular {
		// GitHub issue #1863: the migration evidence, written before the
		// hand-over so that a hand-over this run cannot finish is one the
		// next plan may finish. See recordFieldGranularMigration.
		res.diags = res.diags.Append(recordFieldGranularMigration(ctx, r.recordStore, r.Estate, entry.Addr, elig))
	}
	res.outcome = approveOne(ctx, r.Estate, entry.Addr, elig, slot)
	r.reportProgress(entry, res.outcome)
	res.diags = res.diags.Append(recordResidueFor(ctx, r.recordStore, r.secrets, entry.Addr, &elig.residuable))
	// After the classification above, which replaces the residue record:
	// the co-changes this write carried, from the state it returned.
	res.diags = res.diags.Append(recordCoChanges(ctx, r.recordStore, r.secrets, entry.Addr, elig, res.outcome))
	// GitHub issue #364 unit A2: a stamped instance's marker answers
	// "may I delete this"; it is not an identity a later plan can read
	// the record store for, which is why every taggable instance was
	// off the record entirely before this. Only once ownership of the
	// live object is actually confirmed for THIS estate - the write
	// landed (STAMPED) or the object already carried this estate's own
	// markers (ALREADY_STAMPED) - is it safe to also write its identity
	// here: any other outcome (owned by another estate, a corrupt or
	// mismatched tofu-address, a plan that would replace it) means this
	// run never established that the object is this instance's, and
	// recording an identity for it would be exactly the wrong-marker
	// failure HANDOFF.md's safety rule forbids.
	if res.outcome.Outcome == OutcomeStamped || res.outcome.Outcome == OutcomeAlreadyStamped {
		if recorded, err := seedIdentityFor(ctx, r.recordStore, entry.Addr, elig.providerAddr, elig.typeName, elig.schema, elig.applied, r.providerValues(elig.typeName, elig.providerAddr)); err != nil {
			res.diags = res.diags.Append(tfdiags.Sourceless(tfdiags.Warning, projection.SummaryLocatedIdentityNotRecorded, fmt.Sprintf(
				"The identity read for %s was not recorded alongside its marker: %s.",
				entry.Addr, err,
			)))
		} else if recorded {
			res.identities++
		}
	}
	return res
}

// reportProgress hands one entry's outcome to [Request.Progress], if one was
// given. entryWork calls it the moment the write returns, before residue or
// an identity record follows, so a reader sees each write as it lands.
func (r *Ratification) reportProgress(entry Entry, out StampOutcome) {
	if r.progress != nil {
		r.progress(entry, out)
	}
}

// unwrittenCarrierDiag is GitHub issue #1287's loud half: an error, and not
// a report row, when the record store could not be written for an instance
// whose ONLY carrier is that record.
//
// [recordOne] and [locateOne] both report OutcomeFailed for two situations
// that could not be further apart, which is why this asks the store what
// happened rather than reading the outcome:
//
//   - The store refused to overwrite a record it already holds. Nothing was
//     written, but the instance HAS a carrier, and the next plan binds to it.
//     A row in the report is the right weight for that.
//   - The store could not be written at all - an outage, a denied action, a
//     throttle, a full disk, a key the backend will not take. Nothing was
//     written and there is no carrier, so the next plan proposes CREATING a
//     live resource that already exists. The migration did not migrate this
//     instance, and a run that exits 0 tells the operator otherwise.
//
// Only the second is an error. [projection.RecordStore.WriteFailedFor] is
// the ledger that separates them; it is populated by the store's own write
// path, so no caller has to classify an error string.
//
// Deliberately NOT extended to [seedIdentityFor]'s failures on a STAMPED
// instance: that instance's marker was written and carries its ownership, so
// the identity record is an accelerator whose absence degrades gracefully -
// which is exactly what HANDOFF.md's safety rule means by dropping a rung
// rather than refusing the estate. Its warning stays a warning.
func unwrittenCarrierDiag(store *projection.RecordStore, addr addrs.AbsResourceInstance, typeName string) tfdiags.Diagnostics {
	err := store.WriteFailedFor(addr)
	if err == nil {
		return nil
	}
	return tfdiags.Diagnostics{}.Append(tfdiags.Sourceless(tfdiags.Error, projection.SummaryRecordStoreWriteFailed, fmt.Sprintf(
		"The record store could not be written for %s: %s.\n\nA %s has no ownership marker - the record IS how this "+
			"estate says it owns the live object - so nothing now claims it, and the next plan will propose CREATING "+
			"it alongside the one that already exists. This migration is incomplete; fix what stopped the write and "+
			"run it again. Re-running is safe: an instance whose record did land reports ALREADY_RECORDED and is not "+
			"written twice.",
		addr, err, typeName)))
}

// seedIdentityFor derives and writes one instance's kind=identity record
// from its applied object and schema - GitHub issue #364 unit A2's shared
// tail, the exact rule [projection.LocatedRecordFrom] already gave
// [locateOne] for a markers=record selected instance, now given to every
// stamped and untaggable instance too so a migration leaves a record for
// every entry the state file held, not only the ones a marker cannot carry.
//
// recorded is false, with a nil error, when store is nil (no record_store,
// an immediate no-op) or the type's identity cannot be recorded in full -
// [projection.LocatedRecordFrom]'s own refusal, which folds in the
// sensitivity check a record must never leak a secret past. Callers treat
// that as "nothing to write", never as a problem: the instance stays exactly
// where it was before this existed, findable through its marker or the
// discovery sweep. A non-nil error is a real store conflict - an existing
// DIFFERENT identity, or a write that lost a race - and is always worth a
// warning, because it means a later plan may not find this instance from
// the record alone.
func seedIdentityFor(ctx context.Context, store *projection.RecordStore, addr addrs.AbsResourceInstance, providerAddr addrs.AbsProviderConfig, typeName string, schema providers.Schema, applied cty.Value, values identity.ProviderValue) (recorded bool, err error) {
	if store == nil {
		return false, nil
	}
	rec, ok := projection.LocatedRecordFromIn(typeName, schema, applied, values)
	if !ok {
		return false, nil
	}
	_, err = projection.SeedLocatedForInstance(ctx, store, addr, providerAddr, rec)
	if err != nil {
		return false, err
	}
	return true, nil
}

// providerValues is the [identity.ProviderValue] an identity record written
// for an instance read through provider answers its provider components
// from (GitHub issue #2135): [Request.Config]'s provider block and
// [Request.Cloud], as a live plan's identity resolution reads them. Nil
// with no configuration, which records no such identity.
//
// recorded is the provider address the state file recorded, which a stock
// terraform state writes under registry.terraform.io. The provider block is
// looked up under the address this run reached the provider through
// ([configProviderAddr], GitHub issue #1120), keeping recorded's alias:
// looked up under recorded itself, no block matched, the block's own
// subscription_id was never read, and the environment's answered instead.
func (r *Ratification) providerValues(typeName string, recorded addrs.AbsProviderConfig) identity.ProviderValue {
	if r.config == nil {
		return nil
	}
	provider := configProviderAddr(r.config, typeName, recorded.Alias)
	return func(which identity.CloudValue) (string, bool) {
		return identity.ProviderCloudValue(r.config, provider, which, r.cloud)
	}
}

// recordOne is Approve's GitHub issue #340 half: the migration of one
// record-backed instance, which is a single write to the estate's record
// store and no cloud call at all.
//
// It is the exact counterpart of [approveOne] - one carrier per resource,
// one write per resource, one outcome per resource - and the reason a
// migration needs both is that "which live object is this" and "what value
// is this" are answered by different carriers. A tag answers the first. For
// the fifteen types [recordBackedType] covers today there is no first
// question to answer, and the record is the only answer to the second.
//
// A nil store cannot be reached from Approve (Ratify never builds a
// *recordable without one), but it is handled anyway rather than trusted:
// [projection.SeedRecordForInstance] treats it as a no-op, which would
// report ALREADY_RECORDED, so the guard here says the true thing instead.
func recordOne(ctx context.Context, store *projection.RecordStore, addr addrs.AbsResourceInstance, rec *recordable) StampOutcome {
	out := StampOutcome{Addr: addr, TypeName: rec.typeName}
	if store == nil {
		out.Outcome = OutcomeSkipped
		out.Detail = fmt.Sprintf("Not recorded: %s is record-backed and this configuration declares no record_store, so there is nowhere to keep its value.", rec.typeName)
		return out
	}

	seeded, err := projection.SeedRecordForInstance(ctx, store, addr, rec.providerAddr, rec.value, rec.private, rec.status)
	switch {
	case err != nil:
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("The record store could not be seeded for this %s: %s. Nothing was written, and the first live-plan after this migration will propose creating it.", rec.typeName, err)
	case seeded == projection.SeedMarksAdded:
		// GitHub issue #344's case, and its own outcome rather than a
		// RECORDED with different Detail: the report the operator reads
		// counts by Outcome and prints those counts in one summary line, so
		// an upgrade filed under RECORDED is counted as a newly recorded
		// resource no matter what the row beside it says. A store write, and
		// not a new record.
		out.Outcome = OutcomeSensitivityRecorded
		out.Detail = "The record store already held this exact object, recorded before choudoufu persisted which of its attributes are sensitive; rewrote it to carry them. The value itself is unchanged."
	case seeded.Wrote():
		out.Outcome = OutcomeRecorded
		out.Detail = "Wrote the state's own object into this estate's record store; there is no live object to tag."
	default:
		out.Outcome = OutcomeAlreadyRecorded
		out.Detail = "The record store already holds exactly this object; nothing written."
	}
	return out
}

// locateOne is Approve's GitHub issue #365 slice 2 migrate-time half: the
// migration of one instance an operator's `markers "record"` selection
// covers, whose identity goes into the estate's record store's located
// namespace (identity.SelectedLocatedType) instead of onto a tag.
//
// It is [locateOne]'s reuse of [OutcomeRecorded] and [OutcomeAlreadyRecorded]
// deliberately, not a new pair of outcomes: those two already mean "this
// instance's identity was seeded into the estate's record store rather than
// tagged", and every consumer of the -approve summary line (this run's own
// script assertions among them) counts by outcome. A selected instance and a
// record-backed one reach the store through different derivations
// ([projection.LocatedRecordFrom] here, [projection.SeedRecordForInstance]
// there) but report the same thing to an operator reading the summary: a
// record was written and no tag was.
//
// The derivation itself is [projection.LocatedRecordFrom] - the same
// three-way switch on [identity.LocatedIdentityPlanFor] that
// [projection.WriteBack] already uses after an apply - so a type
// admitted for the selection by [identity.SelectedLocatedType] is read for
// its identity exactly the way the apply path would read it. Neither
// function names a resource type.
func locateOne(ctx context.Context, store *projection.RecordStore, addr addrs.AbsResourceInstance, loc *located, values identity.ProviderValue) StampOutcome {
	out := StampOutcome{Addr: addr, TypeName: loc.typeName}
	if store == nil {
		out.Outcome = OutcomeSkipped
		out.Detail = fmt.Sprintf(
			"Not recorded: %s is covered by strict { markers \"record\" }, so its identity belongs in the estate's record store, and this configuration declares no record_store. Nothing was written; the object's live tags are untouched.",
			loc.typeName)
		return out
	}

	rec, ok := projection.LocatedRecordFromIn(loc.typeName, loc.schema, loc.applied, values)
	if !ok {
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf(
			"The live object read for this %s carries no usable identity to record. Nothing was written, and the first live-plan after this migration will propose creating it.",
			loc.typeName)
		return out
	}

	seeded, err := projection.SeedLocatedForInstance(ctx, store, addr, loc.providerAddr, rec)
	switch {
	case err != nil:
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("The record store could not be seeded with this %s's located identity: %s. Nothing was written.", loc.typeName, err)
	case seeded.Wrote():
		out.Outcome = OutcomeRecorded
		// Worded for every caller: a markers = record selection, and an
		// untaggable instance live-import -ids seeds from a pair (GitHub
		// issue #2454, [PairsRatification.keepRecordSeeds]).
		out.Detail = "Wrote this resource's identity to the estate's record store; no ownership marker was written."
	default:
		out.Outcome = OutcomeAlreadyRecorded
		out.Detail = "The record store already holds this resource's located identity; nothing written."
	}
	return out
}

// recordResidueFor is Approve's GitHub issue #327 half: it wraps the
// carrier's already-configured provider connection into the read
// [projection.RecordResidueForInstance] needs, called twice per its own doc
// comment, and turns a non-nil error into the same warning
// [writeBackResidue] already raises for the apply-time write path - reusing
// its Summary rather than minting a new one, since it is the identical
// situation ("an apply could not classify or store residue") reached from a
// second call site.
//
// It takes a [residuable] and not an [eligible], which is GitHub issue #341's
// whole fix in one signature: recording what an estate sent has nothing to do
// with whether the thing it sent it to has a tags argument. Both call sites
// in [Ratification.Approve] reach here now - the stamped one through the
// [residuable] its *eligible embeds, and the untaggable one through its own.
//
// A nil residueStore (no record_store block, or a nil Ratification built
// without one) makes this an immediate no-op, and so does e itself being nil
// - an instance with no carrier at all, such as one whose type is unadmitted
// or whose state holds no current object, has nothing to classify from.
func recordResidueFor(ctx context.Context, store *projection.RecordStore, secrets strict.Secrets, addr addrs.AbsResourceInstance, e *residuable) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics
	if store == nil || e == nil {
		return diags
	}
	read := func(prior cty.Value) (cty.Value, error) {
		resp := e.provider.ReadResource(ctx, providers.ReadResourceRequest{
			TypeName:      e.typeName,
			PriorState:    prior,
			Private:       e.private,
			PriorIdentity: e.identity,
		})
		if resp.Diagnostics.HasErrors() {
			return cty.NilVal, resp.Diagnostics.Err()
		}
		return resp.NewState, nil
	}
	if _, err := projection.RecordResidueForInstance(ctx, store, addr, e.providerAddr, e.schema, e.applied, secrets, read, e.identity, e.manifestKeys, e.private); err != nil {
		diags = diags.Append(tfdiags.Sourceless(tfdiags.Warning, projection.SummaryResidueNotClassified, fmt.Sprintf(
			"No argument values were recorded for %s's residue: %s. Any argument the provider's own read does not return on its own will be proposed for update - or, for a ForceNew argument, replacement - on the first live-plan after this migration, until a choudoufu apply classifies it. Nothing in the live system was changed.",
			addr, err,
		)))
	}
	return diags
}

// markerTags is [tagsFromObject] read for e's surface: on the ARM tags map
// (GitHub issue #1120) the marker keys come back in their canonical
// lowercase spelling whatever case the object carries them in
// ([markers.CanonicalARMMarkers]), so Tofu-Estate reads as tofu-estate the
// way ARM reads it.
func (e *eligible) markerTags(obj cty.Value) (map[string]string, bool) {
	tags, ok := tagsFromObject(e.schema, obj)
	if ok && e.armTagged {
		tags = markers.CanonicalARMMarkers(tags)
	}
	return tags, ok
}

// approveOne is the tags-only write for one resource, from the object
// Ratify already read. See tags.go's package comment for why this mirrors
// mv's rewrite.go rather than calling it.
//
// slot is the tofu-slot value [Ratification.migrationSlots] settled for this
// instance, or "" for the instances it declined to settle - which is every
// instance that is not a member of a slotless count set, and was every
// instance at all before GitHub issue #372. It rides in the same tags write as
// the other two markers rather than in one of its own: it is the same claim
// about the same object made by the same run, and a second write would be a
// second chance to half-mark the resource.
func approveOne(ctx context.Context, estate string, addr addrs.AbsResourceInstance, e *eligible, slot string) StampOutcome {
	if e.labelled {
		// GitHub issue #1073: one label, no address, no slot - labels.go.
		return approveLabel(ctx, estate, addr, e)
	}
	if e.fieldGranular {
		// GitHub issue #1863: the marker is the field manager, so the
		// write is a hand-over of ownership - fieldgranular.go.
		return approveFieldGranular(ctx, estate, addr, e)
	}
	if e.googleLabelled {
		// GitHub issue #1119: the tags write, on the GCP labels map -
		// googlelabels.go.
		return approveGoogleLabels(ctx, estate, addr, e, slot)
	}
	if e.manifested {
		// GitHub issue #1109: the same one label, on an object with no
		// typed metadata block to write it into, so it goes as an API
		// merge patch rather than through the provider - manifest.go.
		return approveManifest(ctx, estate, addr, e)
	}
	out := StampOutcome{Addr: addr, TypeName: e.typeName}

	wantAddress := discovery.EscapeAddress(addr.String())
	if len([]rune(wantAddress)) > discovery.MaxAddressLen || !discovery.ValidMarkerAddress(wantAddress) {
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("The address %s does not escape to a well-formed tofu-address marker, so it can never be carried as a tag value (or set of continuation tag values). Nothing was written.", addr)
		return out
	}
	chunks := discovery.SplitAddress(wantAddress)

	tags, ok := e.markerTags(e.applied)
	if !ok {
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("%s has no settable tags argument in the provider's schema. Nothing was written.", e.typeName)
		return out
	}

	gotEstate := tags[discovery.TagEstate]
	gotRaw, corrupt := discovery.GatherAddress(tags)
	gotAddress := discovery.EscapeAddress(gotRaw)
	// discovery.AddressMatches rather than a bare equality: a resource
	// already adopted under a marker a prior run wrote before issue #178
	// widened the for_each key grammar (only possible for a key containing
	// "@") still carries an address that names this same instance, and a
	// re-run of live-import over it has to see "already stamped" rather
	// than "carries a different address" - see that function's doc comment.
	addressMatches := gotAddress != "" && discovery.AddressMatches(gotAddress, addr.String())
	// Issue #372. "Already carries this estate's markers" has to mean all
	// three of them, or a re-run over an estate migrated before slots were
	// written here would report ALREADY_STAMPED and leave the slot for the
	// plan to propose forever. It costs nothing in the ordinary case: an
	// estate whose set already carries slots classifies ModeAll, so slot is ""
	// and this clause is exactly what it was.
	slotMatches := slot == "" || tags[discovery.TagSlot] == slot

	switch {
	case gotEstate == estate && addressMatches && slotMatches && !corrupt:
		out.Outcome = OutcomeAlreadyStamped
		out.Detail = "Already carries this estate's markers; nothing written."
		return out
	case gotEstate != "" && gotEstate != estate:
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("Carries tofu-estate = %q, owned by another estate. A migration never adopts another estate's resource; nothing was written.", gotEstate)
		return out
	case corrupt:
		out.Outcome = OutcomeFailed
		out.Detail = "Already carries a tofu-address marker whose continuation tags (tofu-address-2, tofu-address-3, ...) have a gap in them, so this run cannot tell what address it names. See live/MARKERS.md, \"tofu-address continuation tags\"; a human has to resolve this before it can be adopted."
		return out
	case gotAddress != "" && !addressMatches:
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("Already carries tofu-address = %q. Rewriting it here would be a rename, which is choudoufu live-mv's job, not a side effect of an import; nothing was written.", gotRaw)
		return out
	}

	// GitHub issue #1120: on the ARM tags map the object's own tags are
	// copied as spelled, not as [eligible.markerTags] canonicalised them,
	// and each marker is written under the spelling the object already
	// uses ([markers.SetARMMarkerTag]): ARM refuses two keys that differ
	// only by case.
	rawTags := tags
	if e.armTagged {
		rawTags, _ = tagsFromObject(e.schema, e.applied)
	}
	desiredTags := make(map[string]string, len(rawTags)+1+len(chunks))
	for k, v := range rawTags {
		desiredTags[k] = v
	}
	set := func(key, value string) { desiredTags[key] = value }
	if e.armTagged {
		set = func(key, value string) { markers.SetARMMarkerTag(desiredTags, key, value) }
	}
	set(discovery.TagEstate, estate)
	for i, chunk := range chunks {
		set(discovery.AddressTagKey(i), chunk)
	}
	if slot != "" {
		set(discovery.TagSlot, slot)
	}

	desired, err := withTags(e.schema.Block, e.applied, desiredTags)
	if err != nil {
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("The tags of this %s could not be replaced: %s.", e.typeName, err)
		return out
	}
	if e.armInBody {
		// GitHub issue #1120 unit 19: this object's configuration keeps its
		// tags in the body, and azapi sends body.tags and ignores the
		// top-level argument whenever the body has them (expandBody,
		// internal/services/azapi_resource.go at 2.13.0), so a marker
		// written only to the top level would be planned, applied and never
		// stored. The top-level value set above is what azapi itself plans
		// for it (tagsWithDefaultTags copies body.tags when the argument is
		// null), so the planned object reads the markers back where every
		// reader looks (markers.ARMTagsOf).
		desired, err = withARMBodyTags(desired, desiredTags)
		if err != nil {
			out.Outcome = OutcomeFailed
			out.Detail = fmt.Sprintf("The body tags of this %s could not be replaced: %s. Nothing was written.", e.typeName, err)
			return out
		}
	}

	// The resource being stamped has no configuration - that is what a
	// migration is - so one is synthesized, and there is more than one honest
	// answer to "what would the HCL have said about the arguments the
	// provider fills in for itself". [syntheticConfigs] offers them least
	// claim first; each is planned in turn and the first plan that is a
	// clean tags-only change wins. [notATagsOnlyPlan] is what "clean" means,
	// and it is the same three guards that already stood between a plan and
	// an apply - so trying a second configuration widens what can be written
	// without widening what may be written. See tags.go's configClaim.
	var (
		configVal cty.Value
		planResp  providers.PlanResourceChangeResponse
		refusal   string
		proven    []string
	)
	for _, candidate := range syntheticConfigs(e.schema.Block, desired) {
		if e.armInBody {
			candidate = armBodyConfig(candidate, desired)
		}
		resp := e.provider.PlanResourceChange(ctx, providers.PlanResourceChangeRequest{
			TypeName:         e.typeName,
			PriorState:       e.applied,
			ProposedNewState: objchange.ProposedNew(e.schema.Block, e.applied, candidate),
			Config:           candidate,
			PriorPrivate:     e.private,
			PriorIdentity:    e.identity,
		})
		judged, accepted := e.quietCoChanges(ctx, resp)
		if why := notATagsOnlyPlan(e.schema.Block, e.applied, e.typeName, judged, e.armInBody); why != "" {
			// Kept, not returned: if no candidate produces a clean plan, the
			// LAST refusal is the one reported, so the message an operator
			// reads is the one for the configuration that asserts most - the
			// only one this path used to send at all.
			refusal = why
			continue
		}
		configVal, planResp, refusal, proven = candidate, resp, "", accepted
		break
	}
	if refusal != "" {
		out.Outcome = OutcomeFailed
		out.Detail = refusal
		return out
	}

	applyResp := e.provider.ApplyResourceChange(ctx, providers.ApplyResourceChangeRequest{
		TypeName:        e.typeName,
		PriorState:      e.applied,
		PlannedState:    planResp.PlannedState,
		Config:          configVal,
		PlannedPrivate:  planResp.PlannedPrivate,
		PlannedIdentity: planResp.PlannedIdentity,
	})
	if applyResp.Diagnostics.HasErrors() {
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("The provider failed while writing the tags: %s. The write may have partly landed; read the resource's tofu-address tag before deciding what to do next.", applyResp.Diagnostics.Err())
		return out
	}

	out.Outcome = OutcomeStamped
	out.coChanges, out.written = coChangesWritten(proven, planResp.PlannedState, applyResp.NewState), applyResp.NewState
	out.Detail = "Wrote tofu-estate and tofu-address."
	if slot != "" {
		out.Detail = fmt.Sprintf("Wrote tofu-estate, tofu-address and tofu-slot = %q.", slot)
	}
	newTags, newOK := e.markerTags(applyResp.NewState)
	newRaw, newCorrupt := discovery.GatherAddress(newTags)
	if !newOK || newCorrupt || discovery.EscapeAddress(newRaw) != wantAddress || newTags[discovery.TagEstate] != estate ||
		(slot != "" && newTags[discovery.TagSlot] != slot) {
		// A mismatch here is a warning, not a failure: the write itself
		// reported no error, and some providers do not serve tags back on
		// the read that follows an apply (mv's e2e notes call this #5).
		out.Detail = "The write reported no error, but the object read back afterwards does not carry the new markers. Some providers do not serve tags back on a post-apply read; verify with the cloud's own API before relying on this."
	}
	return out
}
