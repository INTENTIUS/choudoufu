// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package untag

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/cochange"
	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/live/substrate"
	"github.com/intentius/choudoufu/internal/plans/objchange"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/pkg/kubesweep"
)

// Target is one live resource GitHub issue #67's undeclared_tagged =
// "untag" verb governs: enough identity to import and read it fresh (an
// undeclared orphan has no prior state to seed a read from - it was never
// declared) and enough to report on regardless of outcome.
type Target struct {
	// TypeName is the resource type, e.g. "aws_vpc".
	TypeName string

	// ImportID is the import identifier discovery already worked out for
	// this resource.
	ImportID string

	// Identity is the full identity object the provider served during
	// discovery, when it has one. Preferred over ImportID for the import
	// call when the provider's own identity schema accepts it; see
	// [importTarget].
	Identity cty.Value

	// Marker is the tofu-address tag value this resource carries, for
	// reporting - the address it would have been declared at, had it been.
	Marker string

	// DisplayName is the provider's own label, for reporting.
	DisplayName string

	// ProviderType is the type name of the provider that found it ("aws",
	// "kubernetes"), which picks the family whose marker map is released
	// ([substrate.SurfaceOf], GitHub issue #1742). Empty is a provider no
	// family claims.
	ProviderType string
}

// String renders a target on one line, for logs and test failures.
func (t Target) String() string {
	return t.TypeName + " " + t.ImportID
}

// Outcome is what [Release] did, or did not do, about one [Target].
type Outcome struct {
	Target

	// OK is true when the tag key was confirmed released - the provider's
	// own apply reported no error, and the object read back afterward no
	// longer carries it. False means the resource was left exactly as it
	// was found: nothing here ever falls back to destroying it.
	OK bool

	// Detail is one sentence aimed at an operator: what happened, or
	// exactly why it did not.
	Detail string

	// Carried is true when the read found the guard key carrying the value
	// this release is for: the resource held this estate's marker when it
	// was read. False for a resource that carried none, carried another
	// estate's, could not be read, or is gone.
	Carried bool

	// Keys are the marker keys the release removed, or under a dry run
	// would remove, sorted. Empty when nothing was or would be removed.
	Keys []string
}

// String renders an outcome on one line.
func (o Outcome) String() string {
	status := "RELEASED"
	if !o.OK {
		status = "FAILED"
	}
	return o.Target.String() + " " + status + ": " + o.Detail
}

// Result is what one [Release] call did.
type Result struct {
	// Key is the tag key every outcome tried to release.
	Key string

	Outcomes []Outcome
}

// Failed reports whether any outcome in the result did not confirm the
// release - the caller's cue to surface a per-resource error rather than
// treat the batch as clean.
func (r *Result) Failed() bool {
	if r == nil {
		return false
	}
	for _, o := range r.Outcomes {
		if !o.OK {
			return true
		}
	}
	return false
}

// Release removes key from every target's tags, one provider round trip at
// a time, and reads each one back to confirm before reporting it done.
// Nothing here ever destroys, replaces, or changes anything but key: a
// plan that would do more than that is refused before ApplyResourceChange
// is ever called, and the resource is reported failed rather than
// partially touched.
//
// A per-resource failure never stops the rest of the batch - every target
// gets its own attempt and its own outcome, the same rule
// internal/live/liveimport's Approve follows for the declared side of this
// same policy verb (declared_tagged = "untag", released through the
// ordinary plan graph rather than here).
//
// cluster is the Kubernetes API client for the same provider configuration
// as provider, or nil when that configuration is not a Kubernetes one or
// no client could be built for it. Only a manifest-shape target
// (kubernetes_manifest) uses it: its release is a merge patch to the API
// server rather than a provider plan (GitHub issue #1656; see manifest.go).
// With a nil cluster such a target is refused by name and left untouched.
//
// value is this estate's value for key (the policy's tag_value, the estate
// name by default). A target is released only while key still carries
// value: discovery saw it that way, but live-mv can move the object to
// another estate before this runs, rewriting key to that estate's name, and
// that label is not this estate's to delete (GitHub issue #1743).
func Release(ctx context.Context, provider providers.Interface, cluster kubesweep.LabelReleaser, key, value string, targets []Target) (*Result, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	res := &Result{Key: key}
	if len(targets) == 0 {
		return res, diags
	}
	if value == "" {
		return res, diags.Append(tfdiags.Sourceless(tfdiags.Error,
			"No estate value for the apply-time tag release",
			fmt.Sprintf("undeclared_tagged = \"untag\" has %d resource(s) to release %q from, but no value this estate's %q must carry, so it cannot tell this estate's label from another's. Nothing was changed. This is a bug.", len(targets), key, key)))
	}
	if provider == nil {
		return res, diags.Append(tfdiags.Sourceless(tfdiags.Error,
			"No provider access for the apply-time tag release",
			fmt.Sprintf("GitHub issue #67's undeclared_tagged = \"untag\" verb has %d resource(s) to release %q from, but no configured provider to release it through. Nothing was changed.", len(targets), key)))
	}

	schemaResp := provider.GetProviderSchema(ctx)
	if schemaResp.Diagnostics.HasErrors() {
		return res, diags.Append(tfdiags.Sourceless(tfdiags.Error,
			"Provider schema unavailable for the apply-time tag release",
			fmt.Sprintf("The provider failed to serve its schema, so undeclared_tagged = \"untag\" could not release %q from any of the %d resource(s) it governs: %s. Nothing was changed.", key, len(targets), schemaResp.Diagnostics.Err())))
	}

	sp := spec{guardKey: key, guardValue: value, keys: []string{key}}
	for _, t := range targets {
		res.Outcomes = append(res.Outcomes, releaseOne(ctx, provider, cluster, schemaResp.ResourceTypes, sp, t))
	}

	if res.Failed() {
		var failed []string
		for _, o := range res.Outcomes {
			if !o.OK {
				failed = append(failed, o.String())
			}
		}
		diags = diags.Append(tfdiags.Sourceless(tfdiags.Error,
			"Some resources were not released",
			fmt.Sprintf("undeclared_tagged = \"untag\" could not release %q from %d of %d resource(s):\n  - %s", key, len(failed), len(targets), strings.Join(failed, "\n  - ")),
		))
	}

	return res, diags
}

// releaseOne is the whole provider conversation for one target: import to
// turn its identity into a schema-shaped object (an undeclared orphan has
// no prior state to seed a read from), read to refresh it, and - only if
// the named key is actually present - a Plan+Apply pair confined to the
// object's marker map that removes it and nothing else, verified by
// reading the object back once more.
//
// Which map that is comes from the schema, through internal/live/substrate
// (GitHub issue #1644): the tags map on an AWS type, metadata[0].labels on
// a Kubernetes object-metadata type. Before, this asked only for a tags
// map, so a labelled Kubernetes orphan was reported as having nothing to
// release and kept its tofu-estate label for every later sweep to find.
// spec is what one call of [releaseOne] removes and what it must find
// first. [Release] removes one key and guards on that same key; [ReleaseEstate]
// guards on tofu-estate and removes every marker key the object carries, in
// one write.
type spec struct {
	// guardKey must carry guardValue on the object as read, or nothing is
	// written.
	guardKey, guardValue string

	// keys are the keys to remove. Those the object carries are removed
	// together; the rest are ignored.
	keys []string

	// dryRun stops after the plan: the object is read and the marker-only
	// write is planned and judged, and nothing is applied.
	dryRun bool

	// requireGuard makes a manifest-shape object that carries no guard label
	// one with nothing to release, even when it carries the address
	// annotation. [Release] leaves it false and releases a lone annotation,
	// as it always has.
	requireGuard bool
}

func releaseOne(ctx context.Context, provider providers.Interface, cluster kubesweep.LabelReleaser, schemas map[string]providers.Schema, sp spec, t Target) Outcome {
	out := Outcome{Target: t}
	key, value := sp.guardKey, sp.guardValue

	schema, ok := schemas[t.TypeName]
	if !ok || schema.Block == nil {
		out.Detail = fmt.Sprintf("The provider serves no schema for %s, so the tag release could not run. Nothing was changed.", t.TypeName)
		return out
	}

	surface, _ := substrate.SurfaceOf(t.ProviderType, schema.Block)
	var w writer
	switch surface {
	case markers.SurfaceTags:
		w = writer{
			noun:    "tag",
			rewrite: withTags,
			judge:   notATagsOnlyPlan,
		}
	case markers.SurfaceARMTags:
		// GitHub issue #1120: the AWS tag release, with the key matched
		// case-insensitively, because ARM tag keys are.
		w = writer{
			noun:    "tag",
			rewrite: withTags,
			judge:   notATagsOnlyPlan,
			fold:    true,
		}
	case markers.SurfaceLabels:
		w = writer{
			noun:    "label",
			rewrite: markers.WithLabels,
			judge:   notALabelsOnlyPlan,
		}
	case markers.SurfaceGoogleLabels:
		w = writer{
			noun:    "label",
			rewrite: withGoogleLabelsKept,
			judge:   notAGoogleLabelsOnlyPlan,
			mirror:  markers.WithGoogleMarkersMirrored,
			place:   "cloud",
		}
	case markers.SurfaceManifest:
		// The manifest shape's write is an API merge patch, not a provider
		// plan (substrate.WriteAPIPatch, ruled on #1109 and #1104; the
		// release ruled on #1656). See manifest.go.
		return releaseManifest(ctx, cluster, sp, t)
	default:
		out.Detail = fmt.Sprintf("%s has no settable tags argument in the provider's schema, so there is nothing to release. Nothing was changed.", t.TypeName)
		return out
	}
	if t.ImportID == "" && (t.Identity == cty.NilVal || t.Identity.IsNull()) {
		out.Detail = "This resource carries no import identifier and no identity object, so it could not be read. Nothing was changed."
		return out
	}

	target := importTarget(schema, t.ImportID, t.Identity)
	importResp := provider.ImportResourceState(ctx, providers.ImportResourceStateRequest{
		TypeName: t.TypeName,
		Target:   target,
	})
	if importResp.Diagnostics.HasErrors() {
		out.Detail = fmt.Sprintf("The provider failed to look this %s up by %s: %s. Nothing was changed.", t.TypeName, target.String(), importResp.Diagnostics.Err())
		return out
	}
	imported := pickImported(importResp.ImportedResources, t.TypeName)
	if imported == nil || imported.State == cty.NilVal || imported.State.IsNull() {
		out.OK = true
		out.Detail = fmt.Sprintf("The live system reports that this %s no longer exists; there is nothing to release a %s from.", t.TypeName, w.noun)
		return out
	}

	readResp := provider.ReadResource(ctx, providers.ReadResourceRequest{
		TypeName:      t.TypeName,
		PriorState:    imported.State,
		Private:       imported.Private,
		PriorIdentity: imported.Identity,
	})
	if readResp.Diagnostics.HasErrors() {
		out.Detail = fmt.Sprintf("The provider failed while reading this %s from the live system: %s. Nothing was changed.", t.TypeName, readResp.Diagnostics.Err())
		return out
	}
	if readResp.NewState == cty.NilVal || readResp.NewState.IsNull() {
		out.OK = true
		out.Detail = fmt.Sprintf("The live system reports that this %s no longer exists; there is nothing to release a %s from.", t.TypeName, w.noun)
		return out
	}
	live := readResp.NewState
	if w.mirror != nil {
		// GitHub issue #1119: a GCP read on an imported prior names none
		// of the object's labels, so the release would plan nothing. See
		// markers.WithGoogleMarkersMirrored.
		live = w.mirror(live)
	}

	current, hasMarkers := substrate.MarkersOf(surface, live)
	if !hasMarkers {
		out.Detail = fmt.Sprintf("%s carries no readable %ss, so there is nothing to release. Nothing was changed.", t.TypeName, w.noun)
		return out
	}
	got, present := w.lookup(current, key)
	if !present {
		out.OK = true
		out.Detail = fmt.Sprintf("Already carries no %q %s; nothing to release.", key, w.noun)
		return out
	}
	if got != value {
		// GitHub issue #1743. The provider's apply takes no precondition,
		// so this read is as close to the write as this path can check.
		out.OK = true
		out.Detail = anotherEstates(key, got, value, w.noun)
		return out
	}
	out.Carried = true

	// Every key of sp.keys the object carries goes in this one write, so
	// no object is ever left with an address and no estate.
	var remove []string
	for _, k := range sp.keys {
		if _, ok := w.lookup(current, k); ok {
			remove = append(remove, k)
		}
	}
	sort.Strings(remove)
	drop := make(map[string]bool, len(remove))
	for _, k := range remove {
		drop[k] = true
	}

	desired := make(map[string]string, len(current))
	if w.fold {
		// The object's own spellings, every one of key's removed: the
		// marker reader canonicalised the marker keys, and writing them
		// back lowercase would rename tags this release does not touch.
		raw, _ := markers.TagsOf(live)
		for k, v := range raw {
			desired[k] = v
		}
		for _, k := range remove {
			markers.DeleteARMMarkerTag(desired, k)
		}
	} else {
		for k, v := range current {
			if drop[k] {
				continue
			}
			desired[k] = v
		}
	}
	// The judges and the messages below name what is removed: the one key
	// [Release] removes, or every marker key [ReleaseEstate] does.
	key = strings.Join(remove, ", ")

	desiredObj, err := w.rewrite(schema.Block, live, desired)
	if err != nil {
		out.Detail = fmt.Sprintf("The %ss of this %s could not be rewritten: %s. Nothing was changed.", w.noun, t.TypeName, err)
		return out
	}

	// The object being released has no configuration here, so one is
	// synthesized - and there is more than one honest answer to "what would
	// the HCL have said about the arguments the provider fills in for
	// itself". [syntheticConfigs] offers them least claim first; each is
	// planned in turn and the first plan that is a clean marker-only change
	// wins. The refusals the surface's judge makes are what "clean" means,
	// and they are the same ones that already stood between a plan and an
	// apply, so trying a second configuration widens what can be released
	// without widening what may be. See tags.go's configClaim, and
	// internal/live/liveimport for the two real cases that pull in opposite
	// directions.
	var (
		configVal cty.Value
		planResp  providers.PlanResourceChangeResponse
		refusal   string
	)
	for _, candidate := range syntheticConfigs(schema.Block, desiredObj) {
		resp := provider.PlanResourceChange(ctx, providers.PlanResourceChangeRequest{
			TypeName:         t.TypeName,
			PriorState:       live,
			ProposedNewState: objchange.ProposedNew(schema.Block, live, candidate),
			Config:           candidate,
			PriorPrivate:     imported.Private,
			PriorIdentity:    imported.Identity,
		})
		if why := w.judge(schema.Block, live, t.TypeName, key, settled(ctx, provider, t.TypeName, schema, imported, live, resp)); why != "" {
			refusal = why
			continue
		}
		configVal, planResp, refusal = candidate, resp, ""
		break
	}
	if refusal != "" {
		// The LAST refusal, so the message an operator reads is the one for
		// the configuration that asserts most - the only one this path used
		// to send at all.
		out.Detail = refusal
		return out
	}
	if sp.dryRun {
		out.OK = true
		out.Keys = remove
		out.Detail = fmt.Sprintf("Would remove %q. Nothing was changed.", key)
		return out
	}

	applyResp := provider.ApplyResourceChange(ctx, providers.ApplyResourceChangeRequest{
		TypeName:        t.TypeName,
		PriorState:      live,
		PlannedState:    planResp.PlannedState,
		Config:          configVal,
		PlannedPrivate:  planResp.PlannedPrivate,
		PlannedIdentity: planResp.PlannedIdentity,
	})
	if applyResp.Diagnostics.HasErrors() {
		out.Detail = fmt.Sprintf("The provider failed while releasing the %s: %s. The write may have partly landed; read this resource's %ss with the %s's own API before deciding what to do next.", w.noun, applyResp.Diagnostics.Err(), w.noun, w.system())
		return out
	}

	after, _ := substrate.MarkersOf(surface, applyResp.NewState)
	for _, k := range remove {
		if _, stillPresent := w.lookup(after, k); stillPresent {
			out.Detail = fmt.Sprintf("The provider reported no error, but %q is still present on the object read back afterward. Some providers do not serve %ss back on a post-apply read; verify with the %s's own API before relying on this.", k, w.noun, w.system())
			return out
		}
	}

	out.OK = true
	out.Keys = remove
	out.Detail = fmt.Sprintf("Released %q. This resource is no longer managed by this estate.", key)
	return out
}

// settled is resp as the release's judge sees it: every co-change the
// unread-argument proof shows the provider keeps only in state put back to
// its value in live, by [cochange.Settle], the same judgement
// live-import -approve makes of the write that stamped these markers. So a
// release refuses exactly the co-changes the stamp refused, and accepts
// the ones it accepted; the apply still sends the plan as the provider
// gave it.
func settled(ctx context.Context, provider providers.Interface, typeName string, schema providers.Schema, imported *providers.ImportedResource, live cty.Value, resp providers.PlanResourceChangeResponse) providers.PlanResourceChangeResponse {
	if resp.Diagnostics.HasErrors() || resp.PlannedState == cty.NilVal {
		return resp
	}
	judged := resp
	judged.PlannedState = cochange.Settle(ctx, cochange.Object{Provider: provider, TypeName: typeName, Schema: schema, Private: imported.Private, Identity: imported.Identity}, live, resp.PlannedState, equivalent)
	return judged
}

// writer is what differs between releasing a tag and releasing a label:
// the word an operator reads, the rewrite of the object's marker map, and
// the guard that refuses a plan changing anything outside it.
type writer struct {
	noun    string
	rewrite func(block *configschema.Block, obj cty.Value, m map[string]string) (cty.Value, error)
	judge   func(block *configschema.Block, prior cty.Value, typeName, key string, resp providers.PlanResourceChangeResponse) string
	// mirror, when set, completes the read-back object before anything
	// reads its markers: the GCP labels maps are non-authoritative.
	mirror func(obj cty.Value) cty.Value
	// place overrides what system names, where the noun alone would name
	// the wrong one: a GCP label lives in the cloud, not a cluster.
	place string
	// fold is true for a marker map whose keys are case-insensitive, the
	// ARM tags map (GitHub issue #1120).
	fold bool
}

// lookup is m[key], compared case-insensitively when the map's keys are.
func (w writer) lookup(m map[string]string, key string) (string, bool) {
	if v, ok := m[key]; ok || !w.fold {
		return v, ok
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	if spellings := markers.ARMTagKeySpellings(keys, key); len(spellings) > 0 {
		return m[spellings[0]], true
	}
	return "", false
}

// system names what an operator verifies a write against.
func (w writer) system() string {
	if w.place != "" {
		return w.place
	}
	if w.noun == "label" {
		return "cluster"
	}
	return "cloud"
}

// pickImported selects the imported object belonging to typeName, the same
// rule internal/live/projection/build.go's pickImported follows: an empty
// TypeName is the ordinary single-object answer, matched on typeName
// otherwise. An extra related object the import call also produced is
// ignored - there is no configuration address here to file it under
// either.
func pickImported(imported []providers.ImportedResource, typeName string) *providers.ImportedResource {
	for i := range imported {
		if imported[i].TypeName == "" || imported[i].TypeName == typeName {
			return &imported[i]
		}
	}
	return nil
}

// importTarget mirrors internal/live/projection/build.go's own
// importTarget at a smaller scope: an undeclared orphan has no
// configuration to fall back to building an identity out of, so this
// either converts the identity discovery already read, or falls back to
// the import ID outright - never both, and never a hard failure, since ID
// is always a working answer when identity conversion is not.
func importTarget(schema providers.Schema, importID string, identity cty.Value) providers.ImportTarget {
	if schema.IdentitySchema != nil && identity != cty.NilVal && !identity.IsNull() {
		if val, err := convert.Convert(identity, schema.IdentitySchema.ImpliedType()); err == nil && val.IsWhollyKnown() {
			return providers.ImportTarget{Identity: val}
		}
	}
	return providers.ImportTarget{ID: importID}
}

// anotherEstates is the outcome detail for a target whose key no longer
// carries this estate's value: live-mv moved it, or something else
// relabelled it, after discovery.
func anotherEstates(key, got, value, noun string) string {
	return fmt.Sprintf("Its %q %s is now %q, not this estate's %q: it was moved to another estate after discovery found it. That %s is not this estate's to release. Nothing was changed.", key, noun, got, value, noun)
}
