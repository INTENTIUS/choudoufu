// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package cochange

import (
	"context"

	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/intentius/choudoufu/internal/providers"
)

// PathProof is [UnreadPaths]' answer for one path: Proven, or the reason
// the proof did not hold or could not run.
type PathProof struct {
	Path   cty.Path
	Proven bool
	Reason string
}

// Reasons a path is not proven unread.
const (
	ReasonReadBack       = "the provider's read takes this argument from the cloud"
	ReasonUnknown        = "the planned value is known only after the apply"
	ReasonNotSingle      = "the planned value is a collection or block, and the proof covers single values"
	ReasonNoPlanned      = "the plan holds no value at this path"
	ReasonNoPrior        = "the import's read holds no block at this path to put the planned value in"
	ReasonSameBefore     = "the import's read already holds the planned value"
	ReasonNoProvider     = "the provider is unconfigured for this run, so the second read did not run"
	ReasonReadNoObject   = "the provider's second read returned no object"
	ReasonPriorMismatch  = "the prior state with the planned value does not fit the type's schema"
	reasonReadFailedHead = "the provider's second read failed: "
)

// UnreadPaths is [Unread] at any depth: for each path, through nested
// blocks and attributes, list and tuple indexes, map keys and set
// elements, whether the provider hands the planned value (after) back when
// it is put in the prior state at that path, where the read the object
// came from (before) holds a different or null value there. One read
// carries every path the proof can try.
//
// A proven path is an argument the provider keeps in state alone: its read
// never observes the cloud's value there, so the value before holds at that
// path is the provider's own (often its default) and is no evidence of the
// live value. The proof says nothing more: the live value may equal the
// planned one or differ from it, and no read here can tell which.
//
// Only a single known value is tried, as [Unread] does. A set step is
// resolved to the element equal to its key, or to the set's one element
// when the key matches none (the element the path names differs between
// the reads by the very value under proof). The caller decides sensitivity;
// a sensitive path must never be passed here.
func UnreadPaths(ctx context.Context, o Object, before, after cty.Value, paths []cty.Path) []PathProof {
	before, _ = before.UnmarkDeep()
	after, _ = after.UnmarkDeep()
	out := make([]PathProof, len(paths))
	prior := before
	var cands []int
	for i, p := range paths {
		out[i].Path = p
		lv, ok := ValueAt(after, p)
		switch {
		case !ok:
			out[i].Reason = ReasonNoPlanned
			continue
		case !lv.IsWhollyKnown():
			out[i].Reason = ReasonUnknown
			continue
		case !lv.Type().IsPrimitiveType():
			out[i].Reason = ReasonNotSingle
			continue
		}
		bv, ok := ValueAt(before, p)
		if !ok {
			out[i].Reason = ReasonNoPrior
			continue
		}
		if eq, _ := bv.Equals(lv).Unmark(); eq.IsKnown() && eq.True() {
			out[i].Reason = ReasonSameBefore
			continue
		}
		next, ok := setAt(prior, p, lv)
		if !ok {
			out[i].Reason = ReasonNoPrior
			continue
		}
		prior = next
		cands = append(cands, i)
	}
	if len(cands) == 0 {
		return out
	}
	fail := func(reason string) []PathProof {
		for _, i := range cands {
			out[i].Reason = reason
		}
		return out
	}
	if o.Provider == nil || o.Schema.Block == nil {
		return fail(ReasonNoProvider)
	}
	// prior is before with planned values put in, both unmarked above;
	// unmarking again is the proof the read below can see.
	prior, _ = prior.UnmarkDeep()
	conv, err := convertObject(prior.AsValueMap(), o.Schema)
	if err != nil {
		return fail(ReasonPriorMismatch)
	}
	read := o.Provider.ReadResource(ctx, providers.ReadResourceRequest{
		TypeName:      o.TypeName,
		PriorState:    conv,
		Private:       o.Private,
		PriorIdentity: o.Identity,
	})
	if read.Diagnostics.HasErrors() {
		return fail(reasonReadFailedHead + read.Diagnostics.Err().Error())
	}
	if read.NewState == cty.NilVal || read.NewState.IsNull() {
		return fail(ReasonReadNoObject)
	}
	got, _ := read.NewState.UnmarkDeep()
	for _, i := range cands {
		lv, _ := ValueAt(after, paths[i])
		rv, ok := ValueAt(got, paths[i])
		if !ok {
			out[i].Reason = ReasonReadBack
			continue
		}
		if eq, _ := rv.Equals(lv).Unmark(); eq.IsKnown() && eq.True() {
			out[i].Proven = true
			continue
		}
		out[i].Reason = ReasonReadBack
	}
	return out
}

// ValueAt is v at path, false when a step finds nothing there: a null or
// unknown container, a missing attribute, key or index, or a set step that
// matches no element of a set holding more than one. A set step's key
// matches an equal element, or else the set's one element.
func ValueAt(v cty.Value, path cty.Path) (cty.Value, bool) {
	for _, step := range path {
		v, _ = v.Unmark()
		if v.IsNull() || !v.IsKnown() {
			return cty.NilVal, false
		}
		ty := v.Type()
		switch s := step.(type) {
		case cty.GetAttrStep:
			if !ty.IsObjectType() || !ty.HasAttribute(s.Name) {
				return cty.NilVal, false
			}
			v = v.GetAttr(s.Name)
		case cty.IndexStep:
			if ty.IsSetType() {
				e, ok := setElement(v, s.Key)
				if !ok {
					return cty.NilVal, false
				}
				v = e
				continue
			}
			if !ty.IsListType() && !ty.IsMapType() && !ty.IsTupleType() {
				return cty.NilVal, false
			}
			has, _ := v.HasIndex(s.Key).Unmark()
			if !has.IsKnown() || has.False() {
				return cty.NilVal, false
			}
			v = v.Index(s.Key)
		default:
			return cty.NilVal, false
		}
	}
	return v, true
}

// setElement is the element of set v equal to key, or v's one element.
func setElement(v cty.Value, key cty.Value) (cty.Value, bool) {
	if v.IsMarked() || !v.IsWhollyKnown() {
		return cty.NilVal, false
	}
	var only cty.Value
	n := 0
	for it := v.ElementIterator(); it.Next(); {
		_, e := it.Element()
		if eq, _ := e.Equals(key).Unmark(); eq.IsKnown() && eq.True() {
			return e, true
		}
		only = e
		n++
	}
	if n == 1 {
		return only, true
	}
	return cty.NilVal, false
}

// setAt is v with the value at path replaced by nv, false when a step finds
// nothing there ([ValueAt]'s rules).
func setAt(v cty.Value, path cty.Path, nv cty.Value) (cty.Value, bool) {
	if len(path) == 0 {
		if ty := v.Type(); ty != cty.DynamicPseudoType && !nv.Type().Equals(ty) {
			c, err := convert.Convert(nv, ty)
			if err != nil {
				return cty.NilVal, false
			}
			return c, true
		}
		return nv, true
	}
	// UnreadPaths builds v from an unmarked read, so a mark here is a
	// sensitive value, which the proof never covers: refused.
	if v.IsMarked() || v.IsNull() || !v.IsKnown() {
		return cty.NilVal, false
	}
	ty := v.Type()
	switch s := path[0].(type) {
	case cty.GetAttrStep:
		if !ty.IsObjectType() || !ty.HasAttribute(s.Name) {
			return cty.NilVal, false
		}
		vals := v.AsValueMap()
		e, ok := setAt(vals[s.Name], path[1:], nv)
		if !ok {
			return cty.NilVal, false
		}
		vals[s.Name] = e
		return cty.ObjectVal(vals), true
	case cty.IndexStep:
		if s.Key.IsMarked() {
			return cty.NilVal, false
		}
		switch {
		case ty.IsSetType():
			old, ok := setElement(v, s.Key)
			if !ok {
				return cty.NilVal, false
			}
			e, ok := setAt(old, path[1:], nv)
			if !ok {
				return cty.NilVal, false
			}
			var elems []cty.Value
			for it := v.ElementIterator(); it.Next(); {
				_, x := it.Element()
				if x.RawEquals(old) {
					x = e
				}
				elems = append(elems, x)
			}
			return cty.SetVal(elems), true
		case ty.IsMapType():
			if s.Key.Type() != cty.String || s.Key.IsNull() {
				return cty.NilVal, false
			}
			vals := v.AsValueMap()
			k := s.Key.AsString()
			old, ok := vals[k]
			if !ok {
				return cty.NilVal, false
			}
			e, ok := setAt(old, path[1:], nv)
			if !ok {
				return cty.NilVal, false
			}
			vals[k] = e
			return cty.MapVal(vals), true
		case ty.IsListType() || ty.IsTupleType():
			if s.Key.Type() != cty.Number || s.Key.IsNull() {
				return cty.NilVal, false
			}
			bf := s.Key.AsBigFloat()
			idx, acc := bf.Int64()
			if acc != 0 {
				return cty.NilVal, false
			}
			elems := v.AsValueSlice()
			if idx < 0 || int(idx) >= len(elems) {
				return cty.NilVal, false
			}
			e, ok := setAt(elems[idx], path[1:], nv)
			if !ok {
				return cty.NilVal, false
			}
			elems[idx] = e
			if ty.IsTupleType() {
				return cty.TupleVal(elems), true
			}
			return cty.ListVal(elems), true
		}
	}
	return cty.NilVal, false
}
