// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"sort"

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
	if p == nil || p.Changes == nil {
		return nil
	}
	var out []views.LiveImportIDsQuietUpdate
	for _, rcs := range p.Changes.Resources {
		if rcs == nil || rcs.Action != plans.Update {
			continue
		}
		h, ok := held[rcs.Addr.String()]
		if !ok || h.schema.Block == nil {
			continue
		}
		rc, err := rcs.Decode(&h.schema)
		if err != nil {
			continue
		}
		before, _ := rc.Before.UnmarkDeep()
		after, _ := rc.After.UnmarkDeep()
		changed := updatedAttrs(h.schema, before, after)
		if len(changed) == 0 {
			// Equal once unmarked: the update is in the sensitivity of
			// values the import read without it (a secret version's
			// secret_data), and it writes nothing. It is named, never left
			// an update with no attribute.
			if marked := markedOnly(h.schema, rc.Before, rc.After); len(marked) > 0 {
				out = append(out, views.LiveImportIDsQuietUpdate{
					Address: rcs.Addr.String(), Classes: []string{views.LiveImportUpdateUnreadOnly}, UnreadOnly: marked,
				})
			}
			continue
		}
		q := views.LiveImportIDsQuietUpdate{Address: rcs.Addr.String()}
		var rest []string
		for _, name := range changed {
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
		out = append(out, q)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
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

// markedOnly is every top-level attribute or block of schema whose prior
// and planned values are equal but marked otherwise (one sensitive, the
// other not), sorted; nil when any of them is not a single value.
func markedOnly(schema providers.Schema, before, after cty.Value) []string {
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
		b, a := before.GetAttr(name), after.GetAttr(name)
		if b.RawEquals(a) {
			continue
		}
		// As in [unreadAttrs], only a single value is provably unchanged.
		if !a.Type().IsPrimitiveType() {
			return nil
		}
		out = append(out, name)
	}
	return out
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
	prior, err := convertObject(vals, h.schema)
	if err != nil {
		return nil
	}
	read := h.provider.ReadResource(ctx, providers.ReadResourceRequest{
		TypeName:      h.addr.Resource.Resource.Type,
		PriorState:    prior,
		Private:       h.obj.private,
		PriorIdentity: h.obj.identity,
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
