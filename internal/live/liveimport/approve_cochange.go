// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/live/cochange"
	"github.com/intentius/choudoufu/internal/providers"
)

// A marker write's plan can change one more attribute than the markers: a
// single value the provider keeps only in state, which the import read
// left null and the plan fills with its default. No request to the cloud
// carries it. The plan judges ([notATagsOnlyPlan], [notALabelsOnlyPlan],
// [notAGoogleLabelsOnlyPlan]) used to refuse every such co-change, so a
// write the root's plan already listed under quiet_updates failed at
// -approve.
//
// The judges now see the plan with every co-change the unread-argument
// proof ([cochange.Unread], the proof behind quiet_updates) shows writes
// nothing put back to its prior value; the apply still sends the plan as
// the provider gave it. Only that proof narrows the check. A co-change it
// does not cover is refused as before, and so is:
//
//   - any sensitive attribute, by the schema or by a mark, whatever the
//     reads say: a plan that would change a live secret is never quiet;
//   - a default filling a null (class default_fills_null) that the reads
//     do not prove, since [defaultFillWritesNothing] keeps that class on
//     the writing side;
//   - any attribute the provider reads back differently from the plan;
//   - anything that is not a single known value: a map, list or block is
//     sent whole.
//
// The dry run reaches the same verdict from the same function: before the
// bar is decided, [Ratification.refusedAtApprove] runs [approveOne] itself
// for every pair -approve would write, through a provider that plans and
// never applies, and a pair approveOne would refuse is refused there with
// approveOne's own words. -approve stands behind the same bar, so a run
// with such a pair writes no marker for any pair.

// quietCoChanges is resp as the marker-write judges see it: the planned
// state settled by [cochange.Settle] against e.applied, the one judgement
// live-release's undo of this write makes too (internal/live/untag), so
// the stamp and its release agree on every object. resp is returned
// unchanged when there is nothing to prove or the proof cannot run.
func (e *eligible) quietCoChanges(ctx context.Context, resp providers.PlanResourceChangeResponse) providers.PlanResourceChangeResponse {
	if resp.Diagnostics.HasErrors() || resp.PlannedState == cty.NilVal {
		return resp
	}
	judged := resp
	judged.PlannedState = cochange.Settle(ctx, cochange.Object{Provider: e.provider, TypeName: e.typeName, Schema: e.schema, Private: e.private, Identity: e.identity}, e.applied, resp.PlannedState, equivalent)
	return judged
}

// errPlanOnly is what [planOnlyProvider] answers an apply with.
var errPlanOnly = errors.New("this run plans the marker write and applies nothing")

// planOnlyProvider is a provider whose ApplyResourceChange is never sent:
// it records that the write got that far and answers with an error. Every
// other call, the plan and the proof's read included, goes to the real
// provider, so [approveOne] run through it reaches the verdict -approve
// reaches and writes nothing.
type planOnlyProvider struct {
	providers.Interface
	reached bool
}

func (p *planOnlyProvider) ApplyResourceChange(context.Context, providers.ApplyResourceChangeRequest) providers.ApplyResourceChangeResponse {
	p.reached = true
	var resp providers.ApplyResourceChangeResponse
	resp.Diagnostics = resp.Diagnostics.Append(errPlanOnly)
	return resp
}

// wouldRefuse is the refusal [approveOne] would report for addr, from the
// same function with the apply withheld, or "" when the write would be
// sent or is not needed (the object already carries the markers). Only the
// carriers written through the provider's own plan are judged here; a
// manifest or field-manager write goes to the cluster directly and keeps
// its own checks at -approve.
func (r *Ratification) wouldRefuse(ctx context.Context, addr addrs.AbsResourceInstance, slot string) string {
	e := r.eligible[addr.String()]
	if e == nil || e.provider == nil || e.manifested || e.fieldGranular {
		return ""
	}
	dry := *e
	po := &planOnlyProvider{Interface: e.provider}
	dry.provider = po
	out := approveOne(ctx, r.Estate, addr, &dry, slot)
	if po.reached || out.Outcome != OutcomeFailed {
		return ""
	}
	return out.Detail
}

// refusedAtApprove runs [Ratification.wouldRefuse] for every address in
// addrs, at most r.parallelism at once, and returns the refusals by
// address.
func (r *Ratification) refusedAtApprove(ctx context.Context, list []addrs.AbsResourceInstance, slots map[string]string) map[string]string {
	out := map[string]string{}
	if len(list) == 0 {
		return out
	}
	par := r.parallelism
	if par < 1 {
		par = DefaultParallelism
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, par)
	for _, addr := range list {
		sem <- struct{}{}
		wg.Add(1)
		go func(addr addrs.AbsResourceInstance) {
			defer wg.Done()
			defer func() { <-sem }()
			if why := r.wouldRefuse(ctx, addr, slots[addr.String()]); why != "" {
				mu.Lock()
				out[addr.String()] = why
				mu.Unlock()
			}
		}(addr)
	}
	wg.Wait()
	return out
}

// refuseAtApprove marks every pair -approve would refuse as refused, with
// approveOne's reason, and takes the bar down with it: -approve writes the
// markers of every pair or of none.
func (p *PairsRatification) refuseAtApprove(ctx context.Context, slots map[string]string) {
	if p.Ratification == nil {
		return
	}
	var list []addrs.AbsResourceInstance
	for _, res := range p.Results {
		if res.Carrier == CarrierTags && res.Status != StatusRefused && res.Status != StatusMissing {
			list = append(list, res.Pair.Addr)
		}
	}
	refused := p.Ratification.refusedAtApprove(ctx, list, slots)
	if len(refused) == 0 {
		return
	}
	var named []string
	for i := range p.Results {
		res := &p.Results[i]
		why, ok := refused[res.Pair.Addr.String()]
		if !ok {
			continue
		}
		res.Status = StatusRefused
		res.Reason = why
		res.Carrier = ""
		res.Tags = nil
		res.SlotNote = ""
		named = append(named, res.Pair.Addr.String())
	}
	sort.Strings(named)
	reason := fmt.Sprintf("the marker write itself refuses %d pair(s) (%s), and each entry above gives its reason. -approve writes the markers of every pair or of none, so resolve those first, then run again.", len(named), strings.Join(named, ", "))
	if p.BarHolds {
		p.BarHolds, p.BarReason = false, reason
		return
	}
	p.BarReason = strings.TrimSpace(p.BarReason + " Also, " + reason)
}
