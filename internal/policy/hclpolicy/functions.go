// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hclpolicy

import (
	"fmt"

	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"
)

// functions returns the functions a policy expression may call.
func functions(pd *planData) map[string]function.Function {
	return map[string]function.Function{
		fnGetResources: getResourcesFunc(pd),
		fnLength:       lengthFunc,
	}
}

// getResourcesFunc returns the managed resource instances of one type that
// exist after the run and match every entry of an optional filter map. A
// filter entry that is itself a map matches when the resource's attribute
// holds at least those keys with those values.
func getResourcesFunc(pd *planData) function.Function {
	return function.New(&function.Spec{
		Params: []function.Parameter{
			{Name: "resource_type", Type: cty.String},
		},
		VarParam: &function.Parameter{
			Name:             "filter",
			Type:             cty.DynamicPseudoType,
			AllowDynamicType: true,
			AllowNull:        true,
		},
		Type: function.StaticReturnType(cty.DynamicPseudoType),
		Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
			if len(args) > 2 {
				return cty.NilVal, function.NewArgErrorf(2, "core::getresources takes a resource type and at most one filter")
			}
			typ := args[0].AsString()
			filter := cty.NullVal(cty.DynamicPseudoType)
			if len(args) == 2 {
				filter = args[1]
			}
			if !filter.IsNull() && !(filter.Type().IsObjectType() || filter.Type().IsMapType()) {
				return cty.NilVal, function.NewArgErrorf(1, "the filter must be a map of attribute names to values")
			}
			var out []cty.Value
			for _, res := range pd.byType[typ] {
				if filter.IsNull() {
					out = append(out, res)
					continue
				}
				known, ok := subsetMatch(res, filter)
				if !known {
					// Whether this resource belongs in the result is not
					// known until apply, so the result is not either.
					return cty.DynamicVal, nil
				}
				if ok {
					out = append(out, res)
				}
			}
			if len(out) == 0 {
				return cty.EmptyTupleVal, nil
			}
			return cty.TupleVal(out), nil
		},
	})
}

// subsetMatch reports whether have holds every key of want with an equal
// value, descending into nested maps and objects. known is false when the
// answer depends on a value not known until apply.
func subsetMatch(have, want cty.Value) (known, ok bool) {
	if !want.IsKnown() || !have.IsKnown() {
		return false, false
	}
	if want.IsNull() {
		return true, have.IsNull()
	}
	if have.IsNull() {
		return true, false
	}
	wt, ht := want.Type(), have.Type()
	if (wt.IsObjectType() || wt.IsMapType()) && (ht.IsObjectType() || ht.IsMapType()) {
		for it := want.ElementIterator(); it.Next(); {
			k, wv := it.Element()
			key := k.AsString()
			var hv cty.Value
			switch {
			case ht.IsObjectType():
				if !ht.HasAttribute(key) {
					return true, false
				}
				hv = have.GetAttr(key)
			default:
				if !have.HasIndex(k).True() {
					return true, false
				}
				hv = have.Index(k)
			}
			known, ok := subsetMatch(hv, wv)
			if !known || !ok {
				return known, ok
			}
		}
		return true, true
	}
	eq := have.Equals(want)
	if !eq.IsKnown() {
		return false, false
	}
	return true, eq.True()
}

// lengthFunc counts the elements of a list, set, tuple, map or object, or
// the characters of a string.
var lengthFunc = function.New(&function.Spec{
	Params: []function.Parameter{
		{
			Name:             "value",
			Type:             cty.DynamicPseudoType,
			AllowDynamicType: true,
			AllowUnknown:     true,
		},
	},
	Type: function.StaticReturnType(cty.Number),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		v := args[0]
		ty := v.Type()
		switch {
		case ty == cty.DynamicPseudoType:
			return cty.UnknownVal(cty.Number), nil
		case ty == cty.String:
			if !v.IsKnown() {
				return cty.UnknownVal(cty.Number), nil
			}
			return stdlib.Strlen(v)
		case ty.IsTupleType():
			return cty.NumberIntVal(int64(ty.Length())), nil
		case ty.IsObjectType():
			return cty.NumberIntVal(int64(len(ty.AttributeTypes()))), nil
		case ty.IsListType() || ty.IsSetType() || ty.IsMapType():
			return v.Length(), nil
		default:
			return cty.NilVal, fmt.Errorf("core::length needs a list, map, set, tuple, object or string, not %s", ty.FriendlyName())
		}
	},
})
