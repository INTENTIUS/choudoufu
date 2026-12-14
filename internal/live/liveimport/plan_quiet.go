// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"fmt"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"sort"
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/cochange"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/providers"
)

// First-plan updates that write nothing to the cloud. The plan over the
// imported objects can show an in-place update the cloud cannot settle:
//
//   - an argument of a single value (a string, number or bool) the
//     provider never reads back from the cloud. It is
//     told by the provider's own behaviour, not by a list: the object as
//     imported is read A, and a second read with the planned value put
//     in the prior state is read B. A provider that takes the argument
//     from the cloud answers B with the cloud's value; one that never
//     reads it hands the planned value back, and A, which had nothing to
//     hand back, differs. The same two reads tell residue in
//     internal/live/projection.
//   - a resource tag that repeats a provider default tag with the same
//     value: the provider's read leaves such a key out of the resource's
//     own tags, and the plan puts it back. Every other attribute,
//     the merged tags included, is unchanged.
//
// An update whose every changed attribute is one of these changes no
// value a read of the live object shows, and it stays counted as an
// update; the report names each path. It is not quiet: the apply still
// calls the provider's update, and a provider whose update sends the
// whole object (a PUT of every field) writes the object's own values back,
// which the cloud may record with a new modification time and etag. The
// engine cannot tell from the plan whether a provider's update sends a
// request, so such an update is reported under no_value_change_updates.
//
// An update is quiet (quiet_updates) only when the apply makes no
// provider call for it at all: prior and planned values equal once
// unmarked, differing in sensitivity alone. The apply then records the new
// sensitivity in state and never calls ApplyResourceChange (the
// sensitivity-only branch of the apply in internal/tofu, which stock's
// apply has too).
//
// An update that changes a sensitive attribute is always a writing update:
// a plan that would change a live secret is never reported as quiet or as
// changing no value.

// quietTagsAttr is the resource argument default tags repeat, and the one
// the provider block's default_tags { tags } fills
// ([providerDefaultTags]).
const quietTagsAttr = "tags"

// updateClasses is p's in-place updates, each in exactly one list.
type updateClasses struct {
	// Quiet is every update the apply makes with no provider call.
	Quiet []views.LiveImportIDsQuietUpdate
	// NoValueChange is every update that calls the provider and changes
	// no value a read of the object shows.
	NoValueChange []views.LiveImportIDsQuietUpdate
	// Writing is every other update, with the attributes it changes.
	Writing []views.LiveImportIDsWritingUpdate
	// ComputedUnknown is every update that only marks computed values
	// unknown ([computedUnknownOnly]).
	ComputedUnknown []views.LiveImportIDsWritingUpdate
}

// classifyUpdates is p's in-place updates, quiet, changing no value,
// writing or computed-unknown, each writing one with the attributes it
// changes. An update of an object not held is decoded with schemas, by
// type, when given.
func classifyUpdates(ctx context.Context, root *configs.Config, p *plans.Plan, held map[string]*held, schemas map[string]providers.Schema) updateClasses {
	if p == nil || p.Changes == nil {
		return updateClasses{}
	}
	var out, noValue []views.LiveImportIDsQuietUpdate
	var writing, unknown []views.LiveImportIDsWritingUpdate
	for _, rcs := range p.Changes.Resources {
		if rcs == nil || rcs.Action != plans.Update {
			continue
		}
		w := views.LiveImportIDsWritingUpdate{Address: rcs.Addr.String(), Attributes: []string{}}
		h, ok := held[rcs.Addr.String()]
		if !ok || h.schema.Block == nil {
			if s, ok := schemas[rcs.Addr.Resource.Resource.Type]; ok && s.Block != nil {
				if rc, err := rcs.Decode(&s); err == nil {
					b, _ := rc.Before.UnmarkDeep()
					a, _ := rc.After.UnmarkDeep()
					w.Attributes = changedNames(s, rc.Before, rc.After, b, a)
					w.Sensitive = sensitiveAttrs(s, rc.Before, rc.After, w.Attributes)
				}
			}
			writing = append(writing, withUnasked(root, rcs.Addr, w))
			continue
		}
		rc, err := rcs.Decode(&h.schema)
		if err != nil {
			writing = append(writing, withUnasked(root, rcs.Addr, w))
			continue
		}
		before, _ := rc.Before.UnmarkDeep()
		after, _ := rc.After.UnmarkDeep()
		changed := updatedAttrs(h.schema, before, after)
		w.Attributes = changedNames(h.schema, rc.Before, rc.After, before, after)
		// A writing update names the sensitive attributes it changes, so a
		// reader can tell an update that rewrites a live secret.
		w.Sensitive = sensitiveAttrs(h.schema, rc.Before, rc.After, w.Attributes)
		if computedUnknownOnly(h.schema, after, changed) {
			unknown = append(unknown, w)
			continue
		}
		if len(changed) == 0 {
			// Equal once unmarked: the update is in the sensitivity of
			// values the import read without it (a secret version's
			// secret_data), and it writes nothing. It is named, never left
			// an update with no attribute.
			// The apply records the new marks in state and calls no
			// provider for it.
			if marked := markedOnly(h.schema, rc.Before, rc.After); len(marked) > 0 {
				out = append(out, withAttributeClasses(views.LiveImportIDsQuietUpdate{
					Address: rcs.Addr.String(), Classes: []string{views.LiveImportUpdateUnreadOnly}, UnreadOnly: marked,
				}))
			} else {
				writing = append(writing, withUnasked(root, rcs.Addr, w))
			}
			continue
		}
		q := views.LiveImportIDsQuietUpdate{Address: rcs.Addr.String()}
		// A changed value of a sensitive attribute may be sent to the
		// cloud whatever the reads say about it, so an update naming one
		// is proven by no class here; it is writing, or default_fills_null
		// on the writing side.
		sensitive := len(w.Sensitive) > 0
		var rest []string
		for _, name := range changed {
			if sensitive {
				rest = append(rest, name)
				continue
			}
			if entries, ok := mergedViewUnchanged(h.schema, before, after, name); ok {
				q.MergedViewUnchanged = append(q.MergedViewUnchanged, entries...)
				continue
			}
			if name != quietTagsAttr {
				rest = append(rest, name)
				continue
			}
			keys, ok := defaultTagsOverlap(providerDefaultTags(ctx, root, h.providerAddr), before.GetAttr(name), after.GetAttr(name))
			if !ok {
				rest = append(rest, name)
				continue
			}
			for _, k := range keys {
				q.DefaultTagsOverlap = append(q.DefaultTagsOverlap, name+"."+k)
			}
		}
		if len(rest) > 0 {
			var unread []string
			if !sensitive {
				unread = unreadAttrs(ctx, h, before, after, rest)
			}
			if len(unread) != len(rest) {
				// An update the reads do not prove unread may still have
				// a named cause: a schema default filling an attribute the
				// read returned null for ([defaultFillsNull]).
				if df, ok := defaultFillsNull(root, rcs.Addr, h.schema, rc.Before, rc.After, before, after, changed, w); ok {
					if defaultFillWritesNothing(df) {
						noValue = append(noValue, defaultFillQuiet(df))
					} else {
						writing = append(writing, withUnasked(root, rcs.Addr, df))
					}
					continue
				}
				writing = append(writing, withUnasked(root, rcs.Addr, w))
				continue
			}
			q.UnreadOnly = unread
		}
		if len(q.UnreadOnly) > 0 {
			q.Classes = append(q.Classes, views.LiveImportUpdateUnreadOnly)
		}
		if len(q.DefaultTagsOverlap) > 0 {
			q.Classes = append(q.Classes, views.LiveImportUpdateDefaultTagsOverlap)
		}
		if len(q.MergedViewUnchanged) > 0 {
			q.Classes = append(q.Classes, views.LiveImportUpdateMergedViewUnchanged)
		}
		q.Reason = views.LiveImportIDsNoValueChangeReason
		noValue = append(noValue, withAttributeClasses(q))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	sort.Slice(noValue, func(i, j int) bool { return noValue[i].Address < noValue[j].Address })
	sort.Slice(writing, func(i, j int) bool { return writing[i].Address < writing[j].Address })
	sort.Slice(unknown, func(i, j int) bool { return unknown[i].Address < unknown[j].Address })
	return updateClasses{Quiet: out, NoValueChange: noValue, Writing: writing, ComputedUnknown: unknown}
}

// computedUnknownOnly is whether every one of changed is an attribute
// configuration cannot set (computed, neither optional nor required) whose
// planned value is wholly unknown: a provider marking its computed values
// unknown on every plan, with nothing in configuration to differ.
func computedUnknownOnly(schema providers.Schema, after cty.Value, changed []string) bool {
	if len(changed) == 0 {
		return false
	}
	for _, name := range changed {
		attr, ok := schema.Block.Attributes[name]
		if !ok || !attr.Computed || attr.Optional || attr.Required {
			return false
		}
		if v := after.GetAttr(name); v.IsKnown() {
			return false
		}
	}
	return true
}

// withAttributeClasses fills q's attribute_classes from its class lists.
func withAttributeClasses(q views.LiveImportIDsQuietUpdate) views.LiveImportIDsQuietUpdate {
	q.AttributeClasses = map[string]string{}
	for _, a := range q.UnreadOnly {
		q.AttributeClasses[a] = views.LiveImportUpdateUnreadOnly
	}
	for _, a := range q.DefaultTagsOverlap {
		q.AttributeClasses[a] = views.LiveImportUpdateDefaultTagsOverlap
	}
	for _, a := range q.MergedViewUnchanged {
		entry, _, _ := strings.Cut(a, ":")
		q.AttributeClasses[entry] = views.LiveImportUpdateMergedViewUnchanged
	}
	return q
}

// changedNames is the top-level attributes or blocks an update changes,
// in value or in sensitivity, sorted: before and after unmarked, and
// marked as the plan gave them.
func changedNames(schema providers.Schema, markedBefore, markedAfter, before, after cty.Value) []string {
	names := updatedAttrs(schema, before, after)
	if len(names) == 0 {
		names = markedOnlyAll(schema, markedBefore, markedAfter)
	}
	if names == nil {
		names = []string{}
	}
	return names
}

// markedOnlyAll is every top-level attribute whose prior and planned
// values are equal but marked otherwise, sorted, of any type.
func markedOnlyAll(schema providers.Schema, before, after cty.Value) []string {
	if before.IsNull() || after.IsNull() || !before.Type().IsObjectType() || !after.Type().IsObjectType() {
		return nil
	}
	var out []string
	for _, name := range sortedSchemaNames(schema) {
		if before.Type().HasAttribute(name) && after.Type().HasAttribute(name) && !before.GetAttr(name).RawEquals(after.GetAttr(name)) {
			out = append(out, name)
		}
	}
	return out
}

func sortedSchemaNames(schema providers.Schema) []string {
	var names []string
	for name := range schema.Block.Attributes {
		names = append(names, name)
	}
	for name := range schema.Block.BlockTypes {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// updatedAttrs is every top-level attribute or block of schema whose
// planned value is not known to equal its prior one, sorted.
func updatedAttrs(schema providers.Schema, before, after cty.Value) []string {
	if before.IsNull() || after.IsNull() || !before.Type().IsObjectType() || !after.Type().IsObjectType() {
		return nil
	}
	var names []string
	for name := range schema.Block.Attributes {
		names = append(names, name)
	}
	for name := range schema.Block.BlockTypes {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []string
	for _, name := range names {
		if !before.Type().HasAttribute(name) || !after.Type().HasAttribute(name) {
			continue
		}
		eq, _ := before.GetAttr(name).Equals(after.GetAttr(name)).Unmark()
		if !eq.IsKnown() || eq.False() {
			out = append(out, name)
		}
	}
	return out
}

// markedOnly is every path, at any depth and in any attribute or block,
// whose prior and planned values are marked otherwise (one sensitive, the
// other not), sorted, for prior and planned values that are equal once
// unmarked. schema is unused; the marks say where.
func markedOnly(schema providers.Schema, before, after cty.Value) []string {
	if before.IsNull() || after.IsNull() || !before.Type().IsObjectType() || !after.Type().IsObjectType() {
		return nil
	}
	// The values are equal once unmarked (the caller's condition), so
	// nothing is sent whatever the shape: every path whose sensitivity
	// differs is named, at any depth.
	_, bm := before.UnmarkDeepWithPaths()
	_, am := after.UnmarkDeepWithPaths()
	marks := func(pvm []cty.PathValueMarks) map[string]string {
		out := map[string]string{}
		for _, m := range pvm {
			keys := make([]string, 0, len(m.Marks))
			for k := range m.Marks {
				keys = append(keys, fmt.Sprint(k))
			}
			sort.Strings(keys)
			out[strings.TrimPrefix(tfdiags.FormatCtyPath(m.Path), ".")] = strings.Join(keys, ",")
		}
		return out
	}
	b, a := marks(bm), marks(am)
	set := map[string]bool{}
	for p, m := range b {
		if a[p] != m {
			set[p] = true
		}
	}
	for p, m := range a {
		if b[p] != m {
			set[p] = true
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		if p != "" {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// mergedViewUnchanged reports whether the update's change to the map
// attribute name writes nothing, from the plan alone: name removes no
// entry, and another computed map attribute of the schema, its merged
// view, is unchanged by the plan, known, and already holds every entry
// name has after the plan with the same value. Which attribute is the
// view is read from the schema and the values, never from a name: a
// computed map that is unchanged and a superset of the changing one.
// The entries are name.key:view, one per entry name adds or changes.
func mergedViewUnchanged(schema providers.Schema, before, after cty.Value, name string) ([]string, bool) {
	ab, aa := before.GetAttr(name), after.GetAttr(name)
	changedMap, ok := stringMap(aa)
	if !ok || aa.IsNull() {
		return nil, false
	}
	prior := map[string]string{}
	if !ab.IsNull() {
		if prior, ok = stringMap(ab); !ok {
			return nil, false
		}
	}
	for k := range prior {
		if _, kept := changedMap[k]; !kept {
			return nil, false
		}
	}
	for _, view := range sortedSchemaNames(schema) {
		attr, ok := schema.Block.Attributes[view]
		if view == name || !ok || !attr.Computed || !before.Type().HasAttribute(view) {
			continue
		}
		vb, va := before.GetAttr(view), after.GetAttr(view)
		if !vb.IsWhollyKnown() || !va.IsWhollyKnown() || vb.IsNull() {
			continue
		}
		if eq, _ := vb.Equals(va).Unmark(); !eq.IsKnown() || eq.False() {
			continue
		}
		merged, ok := stringMap(vb)
		if !ok {
			continue
		}
		holds := true
		for k, v := range changedMap {
			if mv, in := merged[k]; !in || mv != v {
				holds = false
				break
			}
		}
		if !holds {
			continue
		}
		var entries []string
		for k, v := range changedMap {
			if pv, had := prior[k]; !had || pv != v {
				entries = append(entries, name+"."+k+":"+view)
			}
		}
		sort.Strings(entries)
		return entries, len(entries) > 0
	}
	return nil, false
}

// stringMap is v as a map of strings, when it is a known map or object of
// known strings; a null v is the empty map.
func stringMap(v cty.Value) (map[string]string, bool) {
	v, _ = v.UnmarkDeep()
	if !v.IsWhollyKnown() {
		return nil, false
	}
	if v.IsNull() {
		return map[string]string{}, true
	}
	ty := v.Type()
	if !ty.IsMapType() && !ty.IsObjectType() {
		return nil, false
	}
	out := map[string]string{}
	for it := v.ElementIterator(); it.Next(); {
		k, e := it.Element()
		e, _ = e.Unmark()
		if e.IsNull() || e.Type() != cty.String {
			return nil, false
		}
		out[k.AsString()] = e.AsString()
	}
	return out, true
}

// defaultTagsOverlap reports the keys a tags change adds or sets, when
// every one of them repeats a default tag with the same value and none is
// removed.
func defaultTagsOverlap(defaults map[string]string, before, after cty.Value) ([]string, bool) {
	before, _ = before.UnmarkDeep()
	after, _ = after.UnmarkDeep()
	if len(defaults) == 0 || !after.IsWhollyKnown() || after.IsNull() || !before.IsWhollyKnown() {
		return nil, false
	}
	if !after.CanIterateElements() || (!before.IsNull() && !before.CanIterateElements()) {
		return nil, false
	}
	prior := map[string]cty.Value{}
	if !before.IsNull() {
		for it := before.ElementIterator(); it.Next(); {
			k, v := it.Element()
			prior[k.AsString()] = v
		}
	}
	var keys []string
	seen := map[string]bool{}
	for it := after.ElementIterator(); it.Next(); {
		k, v := it.Element()
		v, _ = v.UnmarkDeep()
		key := k.AsString()
		seen[key] = true
		if p, ok := prior[key]; ok {
			if eq, _ := p.Equals(v).Unmark(); eq.IsKnown() && eq.True() {
				continue
			}
		}
		d, ok := defaults[key]
		if !ok || v.IsNull() || v.Type() != cty.String || v.AsString() != d {
			return nil, false
		}
		keys = append(keys, key)
	}
	for key := range prior {
		if !seen[key] {
			return nil, false
		}
	}
	sort.Strings(keys)
	return keys, len(keys) > 0
}

// unreadAttrs is those of names the provider never reads back from the
// cloud: read B, with each planned value in the prior state, hands the
// planned value back, where the import's read (before) did not have it.
// The proof is [cochange.Unread], the one the marker write's co-change
// check ([eligible.quietCoChanges]) and live-release's run as well.
func unreadAttrs(ctx context.Context, h *held, before, after cty.Value, names []string) []string {
	if h.provider == nil {
		return nil
	}
	return cochange.Unread(ctx, cochange.Object{Provider: h.provider, TypeName: h.addr.Resource.Resource.Type, Schema: h.schema, Private: h.obj.private, Identity: h.obj.identity}, before, after, names)
}
