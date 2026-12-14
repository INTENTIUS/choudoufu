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
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/live/cochange"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/live/strict"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/pkg/kubesweep"
)

// A marker write's plan can change one more attribute than the markers: a
// single value the provider keeps only in state, which the import read
// left null and the plan fills with its default. The write is a provider
// update made for the markers anyway, and it carries the plan as the
// provider gave it; the proof shows the co-change is a value no read of
// the object shows, so the write changes the object's tags or labels and
// no value a read of it shows besides. The plan judges ([notATagsOnlyPlan], [notALabelsOnlyPlan],
// [notAGoogleLabelsOnlyPlan]) used to refuse every such co-change, so a
// write the root's plan already listed under quiet_updates failed at
// -approve.
//
// The judges now see the plan with every co-change the unread-argument
// proof ([cochange.Unread], the proof behind no_value_change_updates)
// accepts put back to its prior value; the apply still sends the plan as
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
// never applies (for a manifest, a cluster client that dry-runs the patch
// and never sends it), and a pair approveOne would refuse is refused there with
// approveOne's own words. -approve stands behind the same bar, so a run
// with such a pair writes no marker for any pair.

// quietCoChanges is resp as the marker-write judges see it: the planned
// state settled by [cochange.SettleProven] against e.applied, the one
// judgement live-release's undo of this write and live-mv's rewrite make
// too (internal/live/untag, internal/live/mv), so the stamp, its move and
// its release agree on every object. resp is returned unchanged when there
// is nothing to prove or the proof cannot run. proven names the co-changes
// the proof accepted, which [coChangesWritten] narrows to the values the
// write landed and [Ratification.entryWork] records as residue.
func (e *eligible) quietCoChanges(ctx context.Context, resp providers.PlanResourceChangeResponse) (judgedResp providers.PlanResourceChangeResponse, proven []string) {
	if resp.Diagnostics.HasErrors() || resp.PlannedState == cty.NilVal {
		return resp, nil
	}
	judged := resp
	judged.PlannedState, proven = cochange.SettleProven(ctx, cochange.Object{Provider: e.provider, TypeName: e.typeName, Schema: e.schema, Private: e.private, Identity: e.identity}, e.applied, resp.PlannedState, equivalent)
	return judged, proven
}

// coChangesWritten is the part of proven whose value newState, the state
// the provider returned for the write, holds exactly as planned held it.
// The proof was made for the planned value; a provider that answers the
// write with another value is not covered by it, and nothing is recorded
// for that attribute.
func coChangesWritten(proven []string, planned, newState cty.Value) []string {
	if len(proven) == 0 || planned == cty.NilVal || planned.IsNull() || newState == cty.NilVal || newState.IsNull() ||
		!planned.Type().IsObjectType() || !newState.Type().IsObjectType() {
		return nil
	}
	var out []string
	for _, name := range proven {
		if !planned.Type().HasAttribute(name) || !newState.Type().HasAttribute(name) {
			continue
		}
		if newState.GetAttr(name).RawEquals(planned.GetAttr(name)) {
			out = append(out, name)
		}
	}
	return out
}

// recordCoChanges is the residue half of a marker write that carried
// co-changes: each one [coChangesWritten] kept for out, recorded through
// [projection.RecordCoChangeResidue] from the state the provider returned,
// so the next plan under the estate fills it and plans no change for it.
// Only a STAMPED outcome records: a write that failed, or whose marker did
// not land, settled nothing. Manifest and field-manager writes go to the
// cluster directly, carry no co-change, and record nothing here.
func recordCoChanges(ctx context.Context, store *projection.RecordStore, secrets strict.Secrets, addr addrs.AbsResourceInstance, e *eligible, out StampOutcome) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics
	if store == nil || e == nil || out.Outcome != OutcomeStamped || len(out.coChanges) == 0 {
		return diags
	}
	if _, err := projection.RecordCoChangeResidue(ctx, store, addr, e.providerAddr, e.schema, out.written, out.coChanges, secrets, e.identity); err != nil {
		diags = diags.Append(tfdiags.Sourceless(tfdiags.Warning, projection.SummaryResidueNotClassified, fmt.Sprintf(
			"The marker write on %s also set %s, which the provider keeps only in its own state, and that value was not recorded: %s. The next live-plan proposes setting it again until a choudoufu apply records it. Nothing in the live system was changed by this.",
			addr, strings.Join(out.coChanges, ", "), err,
		)))
	}
	return diags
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

// dryRunPatcher is a cluster client whose real marker patch is never sent:
// the read and the server-side dry run go to the cluster, and a patch that
// would persist records that the write got that far and answers with an
// error. [approveManifest] run through it reaches the verdict -approve
// reaches and writes nothing.
type dryRunPatcher struct {
	kubesweep.LabelPatcher
	reached bool
}

func (p *dryRunPatcher) PatchMarkers(ctx context.Context, ref kubesweep.ObjectRef, labels, annotations map[string]string, fieldManager string, dryRun bool) (*unstructured.Unstructured, string, error) {
	if !dryRun {
		p.reached = true
		return nil, "", errPlanOnly
	}
	return p.LabelPatcher.PatchMarkers(ctx, ref, labels, annotations, fieldManager, dryRun)
}

// wouldRefuse is the refusal [approveOne] would report for addr, from the
// same function with the write withheld, or "" when the write would be
// sent or is not needed (the object already carries the markers). A
// carrier written through the provider's own plan runs with the apply
// withheld; a manifest runs its cluster read and the server's dry run of
// the patch, with the real patch withheld, so the dry run and -approve
// agree on a manifest's refusals too. A field-granular hand-over is a
// transfer of the fields the state records, judged at -approve.
func (r *Ratification) wouldRefuse(ctx context.Context, addr addrs.AbsResourceInstance, slot string) string {
	e := r.eligible[addr.String()]
	if e == nil || e.fieldGranular {
		return ""
	}
	dry := *e
	var reached func() bool
	switch {
	case e.manifested:
		dp := &dryRunPatcher{LabelPatcher: e.patcher}
		if e.patcher != nil {
			dry.patcher = dp
		}
		reached = func() bool { return dp.reached }
	case e.provider == nil:
		return ""
	default:
		po := &planOnlyProvider{Interface: e.provider}
		dry.provider = po
		reached = func() bool { return po.reached }
	}
	out := approveOne(ctx, r.Estate, addr, &dry, slot)
	if reached() || out.Outcome != OutcomeFailed {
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
