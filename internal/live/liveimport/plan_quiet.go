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
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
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
// An update is quiet only when every attribute it changes is one of
// these; it stays counted as an update, and the report names each path.

// quietTagsAttr is the resource argument default tags repeat, and the one
// the provider block's default_tags { tags } fills
// ([providerDefaultTags]).
const quietTagsAttr = "tags"

// quietUpdates classifies p's in-place updates of the objects held.
func quietUpdates(ctx context.Context, root *configs.Config, p *plans.Plan, held map[string]*held) []views.LiveImportIDsQuietUpdate {
	quiet, _, _ := classifyUpdates(ctx, root, p, held, nil)
	return quiet
}

// classifyUpdates is p's in-place updates, quiet ([quietUpdates]) or
// writing, each writing one with the attributes it changes. An update of
// an object not held is decoded with schemas, by type, when given.
func classifyUpdates(ctx context.Context, root *configs.Config, p *plans.Plan, held map[string]*held, schemas map[string]providers.Schema) ([]views.LiveImportIDsQuietUpdate, []views.LiveImportIDsWritingUpdate, []views.LiveImportIDsWritingUpdate) {
	if p == nil || p.Changes == nil {
		return nil, nil, nil
	}
	var out []views.LiveImportIDsQuietUpdate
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
		if computedUnknownOnly(h.schema, after, changed) {
			unknown = append(unknown, w)
			continue
		}
		if len(changed) == 0 {
			// Equal once unmarked: the update is in the sensitivity of
			// values the import read without it (a secret version's
			// secret_data), and it writes nothing. It is named, never left
			// an update with no attribute.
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
		var rest []string
		for _, name := range changed {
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
			unread := unreadAttrs(ctx, h, before, after, rest)
			if len(unread) != len(rest) {
				// An update the reads do not prove unread may still have
				// a named cause: a schema default filling an attribute the
				// read returned null for ([defaultFillsNull]).
				if df, ok := defaultFillsNull(root, rcs.Addr, h.schema, rc.Before, rc.After, before, after, changed, w); ok {
					if defaultFillWritesNothing(df) {
						out = append(out, defaultFillQuiet(df))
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
		out = append(out, withAttributeClasses(q))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	sort.Slice(writing, func(i, j int) bool { return writing[i].Address < writing[j].Address })
	sort.Slice(unknown, func(i, j int) bool { return unknown[i].Address < unknown[j].Address })
	return out, writing, unknown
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
func unreadAttrs(ctx context.Context, h *held, before, after cty.Value, names []string) []string {
	if h.provider == nil {
		return nil
	}
	return unreadProof(ctx, h.provider, h.addr.Resource.Resource.Type, h.schema, h.obj.private, h.obj.identity, before, after, names)
}

// unreadProof is the two reads behind [unreadAttrs], for any object a
// provider read: those of names whose planned value (after) the provider
// hands back when it is put in the prior state, where the read the object
// came from (before) did not have it. The marker write's co-change check
// ([eligible.quietCoChanges]) runs the same proof on its own plan.
func unreadProof(ctx context.Context, provider providers.Interface, typeName string, schema providers.Schema, private []byte, identity cty.Value, before, after cty.Value, names []string) []string {
	if provider == nil || schema.Block == nil {
		return nil
	}
	before, _ = before.UnmarkDeep()
	after, _ = after.UnmarkDeep()
	vals := before.AsValueMap()
	var cands []string
	for _, name := range names {
		v := after.GetAttr(name)
		if !v.IsWhollyKnown() {
			continue
		}
		// Only a single value can be told unread. A map, list or block
		// the apply sends whole replaces what the cloud holds there, and
		// a provider that filters members from its read (a Secret's
		// controller-set annotations) hands the planned ones back while
		// the write removes the rest: what it would remove is not
		// provable from the reads, so such an update is not quiet.
		if !v.Type().IsPrimitiveType() {
			continue
		}
		vals[name] = v
		cands = append(cands, name)
	}
	if len(cands) == 0 {
		return nil
	}
	prior, err := convertObject(vals, schema)
	if err != nil {
		return nil
	}
	read := provider.ReadResource(ctx, providers.ReadResourceRequest{
		TypeName:      typeName,
		PriorState:    prior,
		Private:       private,
		PriorIdentity: identity,
	})
	if read.Diagnostics.HasErrors() || read.NewState == cty.NilVal || read.NewState.IsNull() {
		return nil
	}
	b, _ := read.NewState.UnmarkDeep()
	var out []string
	for _, name := range cands {
		if !b.Type().HasAttribute(name) {
			continue
		}
		echoed, _ := b.GetAttr(name).Equals(after.GetAttr(name)).Unmark()
		had, _ := before.GetAttr(name).Equals(after.GetAttr(name)).Unmark()
		if echoed.IsKnown() && echoed.True() && !(had.IsKnown() && had.True()) {
			out = append(out, name)
		}
	}
	return out
}

// convertObject builds the schema's object from vals.
func convertObject(vals map[string]cty.Value, schema providers.Schema) (cty.Value, error) {
	ty := schema.Block.ImpliedType()
	obj := cty.ObjectVal(vals)
	if obj.Type().Equals(ty) {
		return obj, nil
	}
	return convert.Convert(obj, ty)
}
