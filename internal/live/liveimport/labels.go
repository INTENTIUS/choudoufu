// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"fmt"
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/plans/objchange"
	"github.com/intentius/choudoufu/internal/providers"
)

// This file is the Kubernetes half of the stamp (GitHub issue #1073, under
// #1016's ruling): the same read-and-rewrite tags.go performs on an AWS
// resource's tags map, performed on a Kubernetes resource's
// metadata[0].labels. Before it existed, ratify.go classed every
// hashicorp/kubernetes type as UNTAGGABLE - "has no tags argument in the
// provider's schema" - because [taggable] was the only carrier it knew,
// and a migration of a Kubernetes estate wrote no marker at all; the next
// plan then proposed every label write itself (marker repair), and the
// kubernetes lane's first estate (reference-k8s, #1067) failed its migrate
// stage on exactly that line.
//
// What differs from the tag path, and why, is [markers.LabelSurface]'s
// whole doc comment: the ownership marker is ONE label, tofu-estate; there
// is no continuation label and no tofu-slot, and the slot pass (slot.go)
// never settles a label-surface member. The block address goes beside it
// in an annotation, [markers.AddressAnnotation] (GitHub issue #1639,
// #1605's ruling), with the escaped value the AWS tofu-address tag
// carries and no splitting, because an annotation has no value cap. The
// adoption cases follow the tag path's: a label and annotation that
// already say this estate and this address are ALREADY_STAMPED, a label
// alone gets its annotation, and an annotation naming another address is
// a rename, which is live-mv's and never an import's. An estate name that
// is not a legal label value is refused rather than written, the same
// refusal projection's stampedMetadata makes at apply time.

// labelSurface reports whether a resource type carries its marker as a
// Kubernetes label. It is [markers.LabelSurface] and nothing else, for
// the reason [taggable] is [markers.Taggable] and nothing else.
func labelSurface(block *configschema.Block) bool {
	_, ok := markers.LabelSurface(block)
	return ok
}

// labelValueProblem names the clause of [markers.ValidLabelValue] that s
// breaks, for the one refusal Ratify makes when an estate name cannot be
// written as a label (GitHub issue #1396). [markers.NotALabelValue]
// recites the whole grammar, which is what a per-object FAILED line wants;
// this says which part of it was broken, which is what a single refusal
// about the whole run wants.
//
// Length is tested before the grammar because it is the clause an estate
// name actually hits: [markers.ValidEstateName] already confines a name to
// lowercase letters, digits and hyphens starting with a letter, so the
// only grammar clause left to break is a trailing hyphen.
func labelValueProblem(s string) string {
	switch {
	case s == "":
		return "it is empty, and an empty label value is never a marker"
	case len(s) > markers.LabelMaxValue:
		return fmt.Sprintf("it is %d characters long and a Kubernetes label value is capped at %d", len(s), markers.LabelMaxValue)
	case !markers.ValidLabelValue(s):
		return "it is outside the API server's label grammar, which allows letters, digits, '-', '_' and '.', and requires the first and last character to be a letter or digit"
	}
	return ""
}

// labelsFromObject reads metadata[0].labels off a live object of a
// label-surface type. The second return distinguishes "no labels map this
// pass can read" from "labelled with nothing".
func labelsFromObject(schema providers.Schema, obj cty.Value) (map[string]string, bool) {
	if schema.Block == nil || !labelSurface(schema.Block) {
		return nil, false
	}
	return markers.LabelsOf(obj)
}

// changedOutsideLabels is [changedOutsideTags] for the label shape: every
// top-level argument but the metadata block is compared whole, and inside
// the metadata block every attribute but labels is compared, so a plan
// that would also rename the object, move it between namespaces or rewrite
// its annotations is caught while the one map this write exists to change
// is not.
func changedOutsideLabels(block *configschema.Block, prior, planned cty.Value) []string {
	out := changedAttrs(block, prior, planned, map[string]bool{markers.LabelSurfaceBlock: true})
	nested, ok := block.BlockTypes[markers.LabelSurfaceBlock]
	if !ok || nested == nil || prior == cty.NilVal || prior.IsNull() || planned == cty.NilVal || planned.IsNull() {
		return out
	}
	one := func(v cty.Value) (cty.Value, bool) {
		if v.IsMarked() {
			return cty.NilVal, false
		}
		if v.IsNull() || !v.IsKnown() || !v.CanIterateElements() || v.LengthInt() != 1 {
			return cty.NilVal, false
		}
		it := v.ElementIterator()
		it.Next()
		_, elem := it.Element()
		return elem, true
	}
	priorElem, pok := one(prior.GetAttr(markers.LabelSurfaceBlock))
	plannedElem, nok := one(planned.GetAttr(markers.LabelSurfaceBlock))
	if !pok || !nok {
		return out
	}
	for _, c := range changedAttrs(&nested.Block, priorElem, plannedElem, map[string]bool{markers.LabelSurfaceAttr: true, markers.AnnotationSurfaceAttr: true}) {
		out = append(out, markers.LabelSurfaceBlock+"."+c)
	}
	// GitHub issue #1639: the address annotation is the one annotation
	// this write may move; every other one is still compared.
	if _, has := nested.Block.Attributes[markers.AnnotationSurfaceAttr]; has && markers.AnnotationsChangedBesides(prior, planned, markers.AddressAnnotation) {
		out = append(out, markers.LabelSurfaceBlock+"."+markers.AnnotationSurfaceAttr)
	}
	return out
}

// notALabelsOnlyPlan is [notATagsOnlyPlan] for the label shape: the same
// three refusals, the third judged by [changedOutsideLabels].
func notALabelsOnlyPlan(block *configschema.Block, prior cty.Value, typeName string, resp providers.PlanResourceChangeResponse) string {
	if resp.Diagnostics.HasErrors() {
		return fmt.Sprintf("The provider failed while planning the label write: %s. Nothing was written.", resp.Diagnostics.Err())
	}
	if len(resp.RequiresReplace) > 0 {
		return replacementRefusal(typeName, resp)
	}
	if resp.PlannedState == cty.NilVal || resp.PlannedState.IsNull() {
		return "Planning the label write produced no object at all. This is a provider bug; nothing was written."
	}
	if extra := changedOutsideLabels(block, prior, resp.PlannedState); len(extra) > 0 {
		return fmt.Sprintf("Stamping this %s would also change %s. Approve is a labels-only write on a Kubernetes resource; nothing was written. Run live-plan to see what else has drifted and resolve that first.", typeName, strings.Join(extra, ", "))
	}
	return ""
}

// approveLabel is [approveOne] for a label-surface resource: read the
// labels the object already carries, refuse what must be refused, and
// write tofu-estate into metadata[0].labels through the same plan-then-
// apply the tag write uses, judged by [notALabelsOnlyPlan].
func approveLabel(ctx context.Context, estate string, addr addrs.AbsResourceInstance, e *eligible) StampOutcome {
	out := StampOutcome{Addr: addr, TypeName: e.typeName}

	if !markers.ValidLabelValue(estate) {
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("%s cannot carry this estate's ownership marker: %s. Nothing was written.", e.typeName, markers.NotALabelValue(estate))
		return out
	}

	labels, ok := labelsFromObject(e.schema, e.applied)
	if !ok {
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("%s has no settable %s.%s map this run can read. Nothing was written.", e.typeName, markers.LabelSurfaceBlock, markers.LabelSurfaceAttr)
		return out
	}

	// GitHub issue #1639: the address annotation beside the label. A
	// schema whose metadata block has no annotations attribute gets the
	// label alone, as before.
	wantAddress := markers.EscapeAddress(addr.String())
	annotations, carriesAnnotations := markers.AnnotationsOf(e.applied)
	gotAddress := annotations[markers.AddressAnnotation]
	addressOK := !carriesAnnotations || (gotAddress != "" && markers.AddressMatches(markers.EscapeAddress(gotAddress), addr.String()))

	switch got := labels[markers.TagEstate]; {
	case got == estate && addressOK:
		out.Outcome = OutcomeAlreadyStamped
		out.Detail = "Already carries this estate's label and this block's address annotation; nothing written."
		return out
	case got != "" && got != estate:
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("Carries the label tofu-estate = %q, owned by another estate. A migration never adopts another estate's object; nothing was written.", got)
		return out
	case gotAddress != "" && !addressOK:
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("Already carries the annotation %s = %q. Rewriting it here would be a rename, which is choudoufu live-mv's job, not a side effect of an import; nothing was written.", markers.AddressAnnotation, gotAddress)
		return out
	}

	desiredLabels := make(map[string]string, len(labels)+1)
	for k, v := range labels {
		desiredLabels[k] = v
	}
	desiredLabels[markers.TagEstate] = estate
	var desiredAnnotations map[string]string
	if carriesAnnotations {
		desiredAnnotations = make(map[string]string, len(annotations)+1)
		for k, v := range annotations {
			desiredAnnotations[k] = v
		}
		desiredAnnotations[markers.AddressAnnotation] = wantAddress
	}
	desired, err := markers.WithMetadataMaps(e.schema.Block, e.applied, desiredLabels, desiredAnnotations)
	if err != nil {
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("The labels of this %s could not be replaced: %s.", e.typeName, err)
		return out
	}

	// The closure is called once per candidate and the first clean one is
	// applied, so proven and planned hold the applied candidate's when the
	// write succeeds.
	var (
		proven  []string
		planned cty.Value
	)
	newState, refusal := planAndApplyMarker(ctx, e, desired, func(resp providers.PlanResourceChangeResponse) string {
		judged, accepted := e.quietCoChanges(ctx, resp)
		proven, planned = accepted, resp.PlannedState
		return notALabelsOnlyPlan(e.schema.Block, e.applied, e.typeName, judged)
	}, "labels")
	if refusal != "" {
		out.Outcome = OutcomeFailed
		out.Detail = refusal
		return out
	}

	out.Outcome = OutcomeStamped
	out.coChanges, out.written = coChangesWritten(proven, planned, newState), newState
	out.Detail = "Wrote the tofu-estate label."
	if carriesAnnotations {
		out.Detail = fmt.Sprintf("Wrote the tofu-estate label and the %s annotation.", markers.AddressAnnotation)
	}
	// The Kubernetes provider reads the object back after every write, so
	// the object it returns is the cluster's answer, not a guess, and a
	// marker missing from it is a write that did not land. That is a
	// failure: a STAMPED line for an unlabelled object is what let
	// reference-k8s-workloads' Job reach test_plan as an unlabelled live
	// object holding its declared name (epic #1885). The tag path keeps its
	// warning because some AWS reads do not serve tags back.
	if got, readOK := labelsFromObject(e.schema, newState); !readOK || got[markers.TagEstate] != estate {
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("The write reported no error, but the object the provider read back afterwards carries tofu-estate = %q, not %q: the label did not land. Read the object's labels with kubectl, then rerun live-import -approve.", got[markers.TagEstate], estate)
	} else if ann, _ := markers.AnnotationsOf(newState); carriesAnnotations && ann[markers.AddressAnnotation] != wantAddress {
		out.Outcome = OutcomeFailed
		out.Detail = fmt.Sprintf("The write reported no error, but the object the provider read back afterwards carries %s = %q, not %q: the annotation did not land. Read the object's annotations with kubectl, then rerun live-import -approve.", markers.AddressAnnotation, ann[markers.AddressAnnotation], wantAddress)
	}
	return out
}

// planAndApplyMarker is the plan-then-apply both marker writes share: each
// synthetic configuration is planned in turn, the first whose plan
// notClean accepts is applied, and the object the provider returns is the
// result. The refusal returned is notClean's for the LAST candidate when
// none is clean, or the provider's own apply error, or "".
func planAndApplyMarker(ctx context.Context, e *eligible, desired cty.Value, notClean func(providers.PlanResourceChangeResponse) string, what string) (cty.Value, string) {
	var (
		configVal cty.Value
		planResp  providers.PlanResourceChangeResponse
		refusal   string
	)
	for _, candidate := range syntheticConfigs(e.schema.Block, desired) {
		resp := e.provider.PlanResourceChange(ctx, providers.PlanResourceChangeRequest{
			TypeName:         e.typeName,
			PriorState:       e.applied,
			ProposedNewState: objchange.ProposedNew(e.schema.Block, e.applied, candidate),
			Config:           candidate,
			PriorPrivate:     e.private,
			PriorIdentity:    e.identity,
		})
		if why := notClean(resp); why != "" {
			refusal = why
			continue
		}
		configVal, planResp, refusal = candidate, resp, ""
		break
	}
	if refusal != "" {
		return cty.NilVal, refusal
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
		return cty.NilVal, fmt.Sprintf("The provider failed while writing the %s: %s. The write may have partly landed; read the object's markers before deciding what to do next.", what, applyResp.Diagnostics.Err())
	}
	return applyResp.NewState, ""
}
