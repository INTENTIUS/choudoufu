// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package staticeval

import (
	"context"
	"sort"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/gocty"

	"github.com/intentius/choudoufu/internal/configs"
)

// expansion.go derives what a block's count and for_each say about its
// instances, as far as configuration alone can say it. Anything neither can
// answer is reported as "not computable here" rather than guessed at: the
// callers are a lint pass and an address-length check, and a guessed
// instance key becomes a guessed marker.

// Count computes the value of a count expression, or reports that it is not
// computable here. It mirrors [ForEachKeys]: the same traversal pre-filter
// keeps the static scope's panic classes out of the evaluator, and anything
// it cannot evaluate is skipped rather than guessed at.
func Count(ctx context.Context, mod *configs.Module, expr hcl.Expression) (int, bool) {
	if mod == nil || mod.StaticEvaluator == nil {
		return 0, false
	}
	if !AllowedExpr(expr) {
		return 0, false
	}

	val, ok := EvaluateOK(ctx, mod.StaticEvaluator, expr, "count")
	if !ok || val == cty.NilVal || val.IsNull() || !val.IsWhollyKnown() || val.IsMarked() {
		return 0, false
	}

	var n int
	if err := gocty.FromCtyValue(val, &n); err != nil {
		// Not a whole number: not a legal count at all, and identity
		// resolution says so with its own message.
		return 0, false
	}
	return n, true
}

// CountByShape is the instance count a count expression gives when its
// value is statically known and what it reads may not be: [Count] first,
// then the expression evaluated with every resource, data source and module
// output it reads standing for an unknown value
// ([configs.StaticEvaluator.WithUnknownForRefusedReferences]). length() of a
// list the configuration writes out, whose elements read a data source,
// counts the elements written. A count that depends on any value read from
// outside comes back unknown and is not known here either.
func CountByShape(ctx context.Context, mod *configs.Module, expr hcl.Expression) (int, bool) {
	if n, ok := Count(ctx, mod, expr); ok {
		return n, true
	}
	if mod == nil || mod.StaticEvaluator == nil {
		return 0, false
	}
	eval := mod.StaticEvaluator.Pure().WithUnknownForRefusedReferences(nil)
	val, ok := EvaluateOK(ctx, eval, expr, "count")
	if !ok || val == cty.NilVal || val.IsNull() || !val.IsWhollyKnown() || val.IsMarked() || val.Type() != cty.Number {
		return 0, false
	}
	var n int
	if err := gocty.FromCtyValue(val, &n); err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// ForEachKeys computes the instance keys a for_each expression produces, or
// reports that they are not computable here.
//
// It is [ForEachElements] with the values dropped - kept as its own
// function because most callers (a lint pass, an address-length check) only
// ever wanted the key set, sorted, and never needed each.value at all.
func ForEachKeys(ctx context.Context, mod *configs.Module, expr hcl.Expression) ([]string, bool) {
	elems, ok := ForEachElements(ctx, mod, expr)
	if !ok {
		return nil, false
	}
	keys := make([]string, 0, len(elems))
	for k := range elems {
		keys = append(keys, k)
	}
	// Sorted so that two runs over one configuration report the same issues
	// in the same order; cty iterates a map in key order already, but an
	// object type's attribute order is not something to rely on here.
	sort.Strings(keys)
	return keys, true
}

// ForEachElements computes the (key, each.value) pairs a for_each
// expression produces, or reports that they are not computable here. It is
// the wider sibling [ForEachKeys] delegates to: a caller building one
// instance's own count.index/each.key/each.value scope (see
// internal/live/discovery's directread.go) needs the value half too, not
// only the key set.
//
// The traversal pre-filter is not an optimization: staticScopeData panics by
// contract on repetition, resource, module, output and check references
// ("Not Available in Static Context"), so an expression mentioning one must
// not be handed to the static evaluator at all.
func ForEachElements(ctx context.Context, mod *configs.Module, expr hcl.Expression) (map[string]cty.Value, bool) {
	if mod == nil || mod.StaticEvaluator == nil {
		return nil, false
	}
	if !AllowedExpr(expr) {
		return nil, false
	}

	val, ok := EvaluateOK(ctx, mod.StaticEvaluator, expr, "for_each")
	if !ok {
		return nil, false
	}
	return forEachElementsOf(val)
}

// ForEachElementsWithData is [ForEachElements] for a for_each whose
// collection reads a data source this run has already read (GitHub issue
// #1963): eval is a module evaluator that answers data.* references from
// those results ([configs.StaticEvaluator.WithDataResults]), the same one
// the configured seed already evaluates a resource's own arguments with.
//
// The shape is the one live/kubernetes/COMPATIBILITY.md recommends for a
// rendered Helm chart - for_each over data.helm_template's render split and
// yamldecoded inside the for_each expression, `manifest = each.value` -
// whose instance keys identity resolution already derives from the same
// data result (#1962). Without this, each.value for such a block was never
// bound and a manifest written as each.value was never seeded.
//
// It is stricter than [ForEachElements] in one respect: the whole
// collection must carry no mark ANYWHERE, not only at the top. A data
// source can mark one leaf of what it returns, and a sensitive value
// becomes neither an instance key nor a seeded value through this path;
// such a for_each reports "not computable here", which is exactly the
// answer it had before this function existed.
func ForEachElementsWithData(ctx context.Context, eval *configs.StaticEvaluator, expr hcl.Expression) (map[string]cty.Value, bool) {
	if eval == nil || expr == nil {
		return nil, false
	}
	// The pre-filter is [Allowed] plus data, which eval answers from its
	// lookup or refuses with a diagnostic; every other root still panics
	// in a static scope and must not reach it.
	for _, trav := range expr.Variables() {
		if root := trav.RootName(); !Allowed(root) && root != "data" {
			return nil, false
		}
	}
	val, ok := EvaluateOK(ctx, eval, expr, "for_each")
	if !ok || val == cty.NilVal || val.ContainsMarked() {
		return nil, false
	}
	return forEachElementsOf(val)
}

// forEachElementsOf is the element half [ForEachElements] and
// [ForEachElementsWithData] share: a wholly known, unmarked for_each value
// taken apart into its (key, each.value) pairs.
func forEachElementsOf(val cty.Value) (map[string]cty.Value, bool) {
	if val == cty.NilVal || val.IsMarked() || val.IsNull() || !val.IsWhollyKnown() {
		return nil, false
	}

	ty := val.Type()
	elems := make(map[string]cty.Value)
	switch {
	case ty.IsMapType(), ty.IsObjectType():
		for it := val.ElementIterator(); it.Next(); {
			k, v := it.Element()
			if k.Type() != cty.String || k.IsNull() {
				return nil, false
			}
			elems[k.AsString()] = v
		}
	case ty.IsSetType(), ty.IsListType(), ty.IsTupleType():
		for it := val.ElementIterator(); it.Next(); {
			_, v := it.Element()
			if v.Type() != cty.String || v.IsNull() {
				// A non-string collection is not a legal for_each at all;
				// identity resolution says so with its own message.
				return nil, false
			}
			// The whole-value IsMarked test above is not enough here: cty
			// hoists a marked element's mark to the containing SET, but a
			// LIST or TUPLE keeps it on the element, so `for_each =
			// [var.secret]` arrives as an unmarked tuple holding a marked
			// string and AsString below panicked. Reported "cannot check",
			// the same answer a marked whole value already gets - the
			// for_each is refused by identity resolution either way.
			if v.IsMarked() {
				return nil, false
			}
			// A set/list/tuple for_each has no separate key: each.key and
			// each.value are the same string, exactly as
			// [instances.RepetitionData]'s own doc for a set-backed for_each
			// describes.
			elems[v.AsString()] = v
		}
	default:
		return nil, false
	}
	return elems, true
}
