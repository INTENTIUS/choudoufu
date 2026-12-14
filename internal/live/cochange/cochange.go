// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package cochange is the unread-argument proof, and the one judgement of
// a marker write's co-changes built on it, shared by every write that
// changes markers alone: live-import -approve stamping them
// (internal/live/liveimport) and live-release taking them off
// (internal/live/untag), and live-mv rewriting them (internal/live/mv).
// Tag, move and release judge the same object the same way, so a
// co-change the stamp accepted never stops its own undo.
//
// The proof tells, by the provider's own behaviour and never by a list,
// whether an argument is one the provider keeps only in state and never
// reads back from the cloud: the object as read (before) lacks the
// planned value, and a second read with the planned value put in the
// prior state hands it back. A provider that reads the argument from the
// cloud answers that second read with the cloud's value instead.
package cochange

import (
	"context"
	"sort"

	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/intentius/choudoufu/internal/providers"
)

// Object is one object a provider read, with what its next read needs.
type Object struct {
	Provider providers.Interface
	TypeName string
	Schema   providers.Schema
	Private  []byte
	Identity cty.Value
}

// Unread is those of names whose planned value (after) the provider hands
// back when it is put in the prior state, where the read the object came
// from (before) did not have it. Only a single known value is tried: a
// map, list or block the apply sends whole replaces what the cloud holds
// there, and a provider that filters members from its read hands the
// planned ones back while the write removes the rest, so what it would
// remove is not provable from the reads.
func Unread(ctx context.Context, o Object, before, after cty.Value, names []string) []string {
	if o.Provider == nil || o.Schema.Block == nil {
		return nil
	}
	before, _ = before.UnmarkDeep()
	after, _ = after.UnmarkDeep()
	vals := before.AsValueMap()
	var cands []string
	for _, name := range names {
		v := after.GetAttr(name)
		if !v.IsWhollyKnown() || !v.Type().IsPrimitiveType() {
			continue
		}
		vals[name] = v
		cands = append(cands, name)
	}
	if len(cands) == 0 {
		return nil
	}
	prior, err := convertObject(vals, o.Schema)
	if err != nil {
		return nil
	}
	read := o.Provider.ReadResource(ctx, providers.ReadResourceRequest{
		TypeName:      o.TypeName,
		PriorState:    prior,
		Private:       o.Private,
		PriorIdentity: o.Identity,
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

// Settle is a marker write's plan as its judge sees it: every top-level
// attribute of o's schema that the plan changes from prior, is a single
// known value, is not sensitive (by the schema or by a mark), and that
// [Unread] shows the provider keeps only in state, put back to its value
// in prior. same says which values are equal for the judge; an attribute
// it calls equal is left as planned. planned is returned unchanged when
// there is nothing to prove or the proof cannot run.
//
// The judge refuses every co-change this leaves: a sensitive attribute
// whatever the reads say, since a plan that would change a live secret is
// never quiet; a default filling a null the reads do not prove; anything
// the provider reads back otherwise than planned; and anything that is not
// a single known value. The write itself still sends the plan as the
// provider gave it.
func Settle(ctx context.Context, o Object, prior, planned cty.Value, same func(a, b cty.Value) bool) cty.Value {
	settled, _ := SettleProven(ctx, o, prior, planned, same)
	return settled
}

// SettleProven is [Settle] that also names the attributes it put back, in
// name order: the co-changes the proof accepted, whose planned values the
// write sends and the provider keeps only in its own state. A caller that
// records those values (live-import's tag write, for the record store's
// residue) records this set and nothing wider. It is nil whenever Settle
// returns planned unchanged.
func SettleProven(ctx context.Context, o Object, prior, planned cty.Value, same func(a, b cty.Value) bool) (cty.Value, []string) {
	if o.Provider == nil || o.Schema.Block == nil {
		return planned, nil
	}
	// A marked object is sensitive as a whole, so none of its co-changes
	// is settled and the judge refuses them all.
	if prior == cty.NilVal || prior.IsNull() || planned == cty.NilVal || planned.IsNull() ||
		prior.IsMarked() || planned.IsMarked() ||
		!prior.Type().IsObjectType() || !planned.Type().IsObjectType() || !prior.IsWhollyKnown() {
		return planned, nil
	}
	var names []string
	for name, attr := range o.Schema.Block.Attributes {
		if attr.Sensitive || !prior.Type().HasAttribute(name) || !planned.Type().HasAttribute(name) {
			continue
		}
		p, n := prior.GetAttr(name), planned.GetAttr(name)
		if p.ContainsMarked() || n.ContainsMarked() || !n.IsWhollyKnown() || !n.Type().IsPrimitiveType() {
			continue
		}
		if same != nil && same(p, n) {
			continue
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return planned, nil
	}
	sort.Strings(names)
	proven := Unread(ctx, o, prior, planned, names)
	if len(proven) == 0 {
		return planned, nil
	}
	vals := planned.AsValueMap()
	for _, name := range proven {
		vals[name] = prior.GetAttr(name)
	}
	return cty.ObjectVal(vals), proven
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
