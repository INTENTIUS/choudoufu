// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"strings"

	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/live/providerscope"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tracing"
	"github.com/intentius/choudoufu/internal/tracing/traceattrs"
)

// The plan bar on `live-import -state`.
//
// A state can be older than its code, or miss instances the code declares.
// Each tag write on this path is checked to change tags only, and that says
// nothing about what the root's next plan does. So the -state path plans the
// root before anything is written, with the machinery -ids uses ([planBar]):
// the prior state is every instance -approve would leave in place, each as
// this run read it, and the bar is the same one, no create, destroy or
// replace. In-place updates are listed and allowed. -approve runs the whole
// thing again in the same process and writes nothing unless the bar holds.
//
// What the bar means for the cases a state meets:
//
//   - A declared instance the state does not hold, or holds as MISSING, is
//     not in the planned state and plans as a create: the bar fails.
//   - A state instance the configuration does not declare is withheld
//     ([Request.RequireDeclared]) and is not in the planned state either, so
//     it cannot plan as a destroy.
//   - A DRIFTED instance is in the planned state as the live read returned
//     it. Its drift against the configuration plans as an in-place update,
//     which is allowed, or as a replace, which fails the bar.

// StateRequest is [Request] for live-import -state, with the plan the bar
// is judged on. Request.RequireDeclared is set by [RatifyState] whatever
// the caller gives.
type StateRequest struct {
	Request

	// Plan plans the root for the bar. nil makes no plan, and the bar then
	// does not hold.
	Plan PlanFunc
}

// StateRatification is one -state gate pass. Approve is its own, and writes
// nothing unless BarHolds.
type StateRatification struct {
	*Ratification

	Plan PlanSummary

	BarHolds  bool
	BarReason string

	// InPlan holds the address of every entry the bar's plan had in its
	// prior state: what -approve would leave stamped, recorded or found by
	// configuration.
	InPlan map[string]bool
}

// RatifyState is [Ratify] with the declared check on, followed by the plan
// bar. Like Ratify it writes nothing.
func RatifyState(ctx context.Context, req StateRequest) (*StateRatification, tfdiags.Diagnostics) {
	ctx, span := tracing.Tracer().Start(ctx, "live-adopt.ratify-state",
		tracing.SpanAttributes(traceattrs.String("live.estate", req.Estate)),
	)
	defer span.End()

	inner := req.Request
	inner.RequireDeclared = true
	rat, diags := Ratify(ctx, inner)
	if rat == nil {
		return nil, diags
	}
	out := &StateRatification{Ratification: rat}
	sim := states.NewState()
	out.InPlan = rat.placeForBar(ctx, sim)
	out.Plan = planBar(ctx, req.Plan, sim, req.Config, listedProviders{})
	out.BarHolds, out.BarReason = out.Plan.stateBar()

	span.SetAttributes(traceattrs.Bool("live.bar_holds", out.BarHolds))
	return out, diags
}

// placeForBar puts into sim every entry -approve would leave in place, as
// this run read it, and returns their addresses. Which entries those are is
// [Ratification.carrierOf], the decision -ids makes for a pair:
//
//   - tags: the marker is written, so the object is held at its address;
//   - configuration: an untaggable object a plan finds from its block alone;
//   - record: held only when -approve writes its record, which needs a
//     record_store and, for an identity record, an identity the object read
//     can give in full.
//
// An undeclared entry has no carrier left ([Ratification.withholdUndeclared])
// and is never placed. Neither is a MISSING or UNADMITTED_TYPE entry.
func (r *Ratification) placeForBar(ctx context.Context, sim *states.State) map[string]bool {
	placed := map[string]bool{}
	for _, e := range r.Entries {
		if e.Undeclared != "" {
			continue
		}
		key := e.Addr.String()
		var obj liveObject
		var sub *residuable
		switch {
		case r.eligible[key] != nil:
			sub = &r.eligible[key].residuable
		case r.located[key] != nil:
			sub = &r.located[key].residuable
		case r.residuable[key] != nil:
			sub = r.residuable[key]
		}
		switch carrier := r.carrierOf(r.resolved, e); {
		case carrier == CarrierTags || carrier == CarrierConfiguration:
			if sub == nil {
				continue
			}
		case carrier == CarrierRecord:
			if rec := r.recordable[key]; rec != nil {
				if r.recordStore == nil {
					continue
				}
				obj = liveObject{live: rec.value, private: rec.private}
				break
			}
			if sub == nil || r.recordStore == nil {
				continue
			}
			if _, ok := projection.LocatedRecordFromIn(sub.typeName, sub.schema, sub.applied, r.providerValues(sub.typeName, sub.providerAddr)); !ok {
				continue
			}
		default:
			continue
		}

		decl := CheckDeclared(ctx, r.config, e.Addr)
		if decl.Verdict != Declared || decl.Module == nil || decl.Instance.Resource == nil {
			continue
		}
		schema, ok := r.schemaFor(key)
		if !ok {
			continue
		}
		if sub != nil {
			obj = liveObject{live: sub.applied, private: sub.private, identity: sub.identity}
		}
		providerAddr := providerscope.ResolveResource(decl.Module, decl.Instance.Resource)
		if why := holdInState(sim, e.Addr, providerAddr, schema, obj); why != "" {
			continue
		}
		placed[key] = true
	}
	return placed
}

// schemaFor is the provider schema the entry at key was read with, from its
// carrier.
func (r *Ratification) schemaFor(key string) (providers.Schema, bool) {
	switch {
	case r.eligible[key] != nil:
		return r.eligible[key].schema, true
	case r.located[key] != nil:
		return r.located[key].schema, true
	case r.residuable[key] != nil:
		return r.residuable[key].schema, true
	case r.recordable[key] != nil && r.recordable[key].schema.Block != nil:
		return r.recordable[key].schema, true
	}
	return providers.Schema{}, false
}

// stateBar is whether the plan clears the bar on the -state path, and why
// not, worded for a state rather than a pairs file.
func (s PlanSummary) stateBar() (bool, string) {
	if !s.Ran {
		return false, "the root's plan is the bar, and " + s.Error
	}
	parts := s.barParts()
	if len(parts) == 0 {
		return true, ""
	}
	reason := "with every instance that would be stamped or recorded in place, the root's plan has " + strings.Join(parts, ", ") +
		". The bar is no create, destroy or replace."
	if len(s.Creates) > 0 {
		reason += " A create is a declared instance this state does not hold, or holds as MISSING: either the state is incomplete, or the resource is not built yet. For one that is not built, comment its block out, run -approve, then restore the block and let the next plan create it."
	}
	if len(s.Replaces) > 0 {
		reason += " A replace is an object that differs from the configuration in an argument that forces a new one; change the configuration to match the object."
	}
	if len(s.Deletes) > 0 {
		reason += " A destroy is an object the plan would remove; nothing in this state is written until the plan keeps it."
	}
	return false, reason
}

// Approve writes the tags and records the dry run listed, after the gate
// RatifyState ran in this same process. When the bar does not hold it
// writes nothing and returns a nil report.
func (s *StateRatification) Approve(ctx context.Context) (*StampReport, tfdiags.Diagnostics) {
	if s == nil || s.Ratification == nil || !s.BarHolds {
		return nil, nil
	}
	return s.Ratification.Approve(ctx)
}

// PlanView is the bar's plan as the reports print it.
func (s *StateRatification) PlanView() views.LiveImportIDsPlan {
	return s.Plan.view()
}

// Document is the -state -json report: the dry run's, or with stamp the
// -approve run's. approve is whether the run was given -approve.
func (s *StateRatification) Document(statePath string, approve bool, stamp *StampReport) views.LiveImportStateDocument {
	doc := views.LiveImportStateDocument{
		Format:    views.LiveImportStateFormat,
		Estate:    s.Estate,
		StatePath: statePath,
		Approve:   approve,
		BarHolds:  s.BarHolds,
		BarReason: s.BarReason,
		Wrote:     stamp != nil,
		Entries:   []views.LiveImportStateEntry{},
		Plan:      s.Plan.view(),
	}
	var outcomes map[string]StampOutcome
	doc.Stamped, outcomes = stampedCounts(stamp)
	if stamp != nil {
		n := stamp.IdentitiesRecorded
		doc.IdentitiesRecorded = &n
	}
	c := &doc.Counts
	for _, e := range s.Entries {
		key := e.Addr.String()
		v := views.LiveImportStateEntry{
			Address:    key,
			Type:       e.TypeName,
			Status:     string(e.Status),
			LiveID:     e.LiveID,
			Detail:     e.Detail,
			Drifted:    nonNil(e.Drifted),
			Undeclared: string(e.Undeclared),
			InPlan:     s.InPlan[key],
		}
		if o, ok := outcomes[key]; ok {
			v.Outcome = string(o.Outcome)
			v.OutcomeDetail = o.Detail
		}
		doc.Entries = append(doc.Entries, v)

		c.Instances++
		if e.Undeclared != "" {
			c.Undeclared++
			continue
		}
		switch e.Status {
		case StatusVerified:
			c.Verified++
			c.Eligible++
		case StatusDrifted:
			c.Drifted++
			c.Eligible++
		case StatusMissing:
			c.Missing++
		case StatusUntaggable:
			c.Untaggable++
		case StatusUnadmittedType:
			c.UnadmittedType++
		}
	}
	return doc
}
