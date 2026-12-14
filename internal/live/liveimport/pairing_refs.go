// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"fmt"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/staticeval"
)

// maxModuleHops bounds how many calling modules [managedRefs] follows a
// variable up through.
const maxModuleHops = 16

// managedRef is a managed block a configuration refers to, with the module
// instance it is declared in, and the instance the reference picks when it
// picks one.
type managedRef struct {
	module addrs.ModuleInstance
	res    addrs.Resource
	key    addrs.InstanceKey
	keyed  bool
}

// managedRefs is every managed block st's configuration refers to: in its
// own module instance, through the local values it reads, and, where an
// argument reads a variable of its module, in the calling module instance
// whose argument for that variable refers to it, up every call. A subnet in
// a vendored module that reads var.virtual_network_name refers, through the
// call, to the virtual network the caller passes. A dynamic block's
// iterator is no block. An index the reference gives (a literal, or one read
// from the instance's own each.key or count.index) picks its instance.
func managedRefs(st *pairState) []managedRef {
	if st.d.Resource == nil || st.d.Resource.Config == nil {
		return nil
	}
	seen := map[string]bool{}
	followed := map[string]bool{}
	var out []managedRef
	add := func(r managedRef) {
		key := r.module.String() + "\x00" + r.res.String()
		if r.keyed && r.key != addrs.NoKey {
			key += "\x00" + r.key.String()
		} else if r.keyed {
			key += "\x00"
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, r)
	}
	var visit func(e refExpr, cfg *configs.Config, mod addrs.ModuleInstance, ectx *hcl.EvalContext, hops int)
	visit = func(e refExpr, cfg *configs.Config, mod addrs.ModuleInstance, ectx *hcl.EvalContext, hops int) {
		indexed := map[string]bool{}
		for _, r := range indexedRefs(e.expr, ectx) {
			indexed[r.res.String()] = true
			r.module = mod
			add(r)
		}
		picked := map[string]bool{}
		if cfg != nil && cfg.Module != nil {
			for _, lp := range indexedLocals(e.expr, ectx) {
				l, ok := cfg.Module.Locals[lp.name]
				if !ok || l.Expr == nil {
					continue
				}
				r, fe, ok := localPick(l.Expr, lp.key)
				if !ok {
					continue
				}
				// The key picks one element of a local built over a
				// block's instances by key: that instance, and whatever
				// else the element's value reads.
				picked[lp.name] = true
				r.module = mod
				add(r)
				skip := append(append([]string(nil), e.skip...), fe.KeyVar, fe.ValVar)
				visit(refExpr{expr: fe.ValExpr, skip: skip}, cfg, mod, &hcl.EvalContext{}, hops)
				if fe.CondExpr != nil {
					visit(refExpr{expr: fe.CondExpr, skip: skip}, cfg, mod, &hcl.EvalContext{}, hops)
				}
			}
		}
		for _, trav := range withoutRoot(e.expr.Variables(), e.skip...) {
			ref, diags := addrs.ParseRef(trav)
			if diags.HasErrors() {
				continue
			}
			if lv, ok := ref.Subject.(addrs.LocalValue); ok && picked[lv.Name] {
				continue
			}
			switch subj := ref.Subject.(type) {
			case addrs.Resource:
				if subj.Mode == addrs.ManagedResourceMode && !indexed[subj.String()] {
					add(managedRef{module: mod, res: subj})
				}
			case addrs.ResourceInstance:
				if subj.Resource.Mode == addrs.ManagedResourceMode {
					add(managedRef{module: mod, res: subj.Resource, key: subj.Key, keyed: true})
				}
			case addrs.LocalValue:
				if cfg == nil || cfg.Module == nil {
					continue
				}
				l, ok := cfg.Module.Locals[subj.Name]
				name := mod.String() + "\x00" + subj.Name
				if !ok || l.Expr == nil || followed[name] {
					continue
				}
				followed[name] = true
				// A local value is the module's, read with no instance's
				// repetition: only a literal index picks an instance.
				visit(refExpr{expr: l.Expr}, cfg, mod, &hcl.EvalContext{}, hops)
			case addrs.InputVariable:
				if expr := callArgument(cfg, mod, subj.Name); expr != nil && hops < maxModuleHops {
					visit(refExpr{expr: expr}, cfg.Parent, mod.Parent(), repetitionContext(mod[len(mod)-1].InstanceKey), hops+1)
				}
			}
		}
	}
	ectx := repetitionContext(st.d.Addr.Resource.Key)
	for _, e := range bodyRefExprs(st.d.Resource.Config, nil) {
		visit(e, st.d.Module, st.d.Addr.Module, ectx, 0)
	}
	return out
}

// indexedRefs is each managed block expr indexes with a key that evaluates
// in ectx to one known value (x["a"], x[each.key]), with that instance.
func indexedRefs(expr hcl.Expression, ectx *hcl.EvalContext) []managedRef {
	sx, ok := expr.(hclsyntax.Expression)
	if !ok || ectx == nil {
		return nil
	}
	var out []managedRef
	hclsyntax.VisitAll(sx, func(n hclsyntax.Node) hcl.Diagnostics {
		ie, ok := n.(*hclsyntax.IndexExpr)
		if !ok {
			return nil
		}
		col, ok := ie.Collection.(*hclsyntax.ScopeTraversalExpr)
		if !ok {
			return nil
		}
		ref, diags := addrs.ParseRef(col.Traversal)
		if diags.HasErrors() || len(ref.Remaining) != 0 {
			return nil
		}
		res, ok := ref.Subject.(addrs.Resource)
		if !ok || res.Mode != addrs.ManagedResourceMode {
			return nil
		}
		k, kd := ie.Key.Value(ectx)
		if kd.HasErrors() || !k.IsWhollyKnown() || k.IsNull() {
			return nil
		}
		key, err := addrs.ParseInstanceKey(k)
		if err != nil {
			return nil
		}
		out = append(out, managedRef{res: res, key: key, keyed: true})
		return nil
	})
	return out
}

// localIndex is a local value an expression indexes, and the key it
// indexes it with.
type localIndex struct {
	name string
	key  addrs.InstanceKey
}

// indexedLocals is each local value expr indexes with a key that evaluates
// in ectx to one known value: local.member["a"] written out, or
// local.member[each.key].
func indexedLocals(expr hcl.Expression, ectx *hcl.EvalContext) []localIndex {
	var out []localIndex
	for _, trav := range expr.Variables() {
		ref, diags := addrs.ParseRef(trav)
		if diags.HasErrors() || len(ref.Remaining) == 0 {
			continue
		}
		lv, ok := ref.Subject.(addrs.LocalValue)
		if !ok {
			continue
		}
		ix, ok := ref.Remaining[0].(hcl.TraverseIndex)
		if !ok {
			continue
		}
		if key, err := addrs.ParseInstanceKey(ix.Key); err == nil && ix.Key.IsWhollyKnown() {
			out = append(out, localIndex{name: lv.Name, key: key})
		}
	}
	sx, ok := expr.(hclsyntax.Expression)
	if !ok || ectx == nil {
		return out
	}
	hclsyntax.VisitAll(sx, func(n hclsyntax.Node) hcl.Diagnostics {
		ie, ok := n.(*hclsyntax.IndexExpr)
		if !ok {
			return nil
		}
		col, ok := ie.Collection.(*hclsyntax.ScopeTraversalExpr)
		if !ok {
			return nil
		}
		ref, diags := addrs.ParseRef(col.Traversal)
		if diags.HasErrors() || len(ref.Remaining) != 0 {
			return nil
		}
		lv, ok := ref.Subject.(addrs.LocalValue)
		if !ok {
			return nil
		}
		k, kd := ie.Key.Value(ectx)
		if kd.HasErrors() || !k.IsWhollyKnown() || k.IsNull() {
			return nil
		}
		if key, err := addrs.ParseInstanceKey(k); err == nil {
			out = append(out, localIndex{name: lv.Name, key: key})
		}
		return nil
	})
	return out
}

// localPick is the instance key picks out of a local whose value is a for
// expression over a managed block's instances keyed by the instance key
// ({ for k, v in x : k => ... }), with that for expression. False for any
// other local: one whose keys are not the block's own.
func localPick(expr hcl.Expression, key addrs.InstanceKey) (managedRef, *hclsyntax.ForExpr, bool) {
	fe, ok := expr.(*hclsyntax.ForExpr)
	if !ok || fe.KeyExpr == nil || fe.KeyVar == "" || fe.Group {
		return managedRef{}, nil, false
	}
	kx, ok := fe.KeyExpr.(*hclsyntax.ScopeTraversalExpr)
	if !ok || len(kx.Traversal) != 1 || kx.Traversal.RootName() != fe.KeyVar {
		return managedRef{}, nil, false
	}
	col, ok := fe.CollExpr.(*hclsyntax.ScopeTraversalExpr)
	if !ok {
		return managedRef{}, nil, false
	}
	ref, diags := addrs.ParseRef(col.Traversal)
	if diags.HasErrors() || len(ref.Remaining) != 0 {
		return managedRef{}, nil, false
	}
	res, ok := ref.Subject.(addrs.Resource)
	if !ok || res.Mode != addrs.ManagedResourceMode {
		return managedRef{}, nil, false
	}
	return managedRef{res: res, key: key, keyed: true}, fe, true
}

// repetitionContext is an evaluation context holding an instance's each.key
// or count.index, for an index expression that reads only those.
func repetitionContext(key addrs.InstanceKey) *hcl.EvalContext {
	switch k := key.(type) {
	case addrs.StringKey:
		return &hcl.EvalContext{Variables: map[string]cty.Value{"each": cty.ObjectVal(map[string]cty.Value{"key": cty.StringVal(string(k))})}}
	case addrs.IntKey:
		return &hcl.EvalContext{Variables: map[string]cty.Value{"count": cty.ObjectVal(map[string]cty.Value{"index": cty.NumberIntVal(int64(k))})}}
	}
	return &hcl.EvalContext{}
}

// refExpr is an argument expression and the dynamic-block iterators in
// scope where it is written, whose references are no block.
type refExpr struct {
	expr hcl.Expression
	skip []string
}

// bodyRefExprs is every argument expression in body, nested blocks
// included, each with the dynamic iterators in scope around it.
func bodyRefExprs(body hcl.Body, skip []string) []refExpr {
	sb, ok := body.(*hclsyntax.Body)
	if !ok {
		attrs, _ := body.JustAttributes()
		var out []refExpr
		for _, a := range attrs {
			out = append(out, refExpr{expr: a.Expr, skip: skip})
		}
		return out
	}
	var out []refExpr
	for _, a := range sb.Attributes {
		out = append(out, refExpr{expr: a.Expr, skip: skip})
	}
	for _, b := range sb.Blocks {
		inner := skip
		if b.Type == "dynamic" {
			if it := dynamicIterator(b); it != "" {
				inner = append(append([]string(nil), skip...), it)
			}
		}
		out = append(out, bodyRefExprs(b.Body, inner)...)
	}
	return out
}

// callArgument is the expression the call of module instance mod sets its
// variable name to, in the calling module, or nil: for the root, for a
// call that does not set it, or when the configuration tree is not there.
func callArgument(cfg *configs.Config, mod addrs.ModuleInstance, name string) hcl.Expression {
	if cfg == nil || cfg.Parent == nil || cfg.Parent.Module == nil || len(mod) == 0 {
		return nil
	}
	call := cfg.Parent.Module.ModuleCalls[mod[len(mod)-1].Name]
	if call == nil || call.Config == nil {
		return nil
	}
	if sb, ok := call.Config.(*hclsyntax.Body); ok {
		if a, ok := sb.Attributes[name]; ok {
			return a.Expr
		}
		return nil
	}
	attrs, _ := call.Config.JustAttributes()
	if a, ok := attrs[name]; ok {
		return a.Expr
	}
	return nil
}

// dynamicIterator is the name a dynamic block's content reads its element
// by: the iterator argument when set, else the block's label.
func dynamicIterator(b *hclsyntax.Block) string {
	if a, ok := b.Body.Attributes["iterator"]; ok {
		if kw := hcl.ExprAsKeyword(a.Expr); kw != "" {
			return kw
		}
	}
	if len(b.Labels) > 0 {
		return b.Labels[0]
	}
	return ""
}

// withoutRoot is travs without those rooted at any of names.
func withoutRoot(travs []hcl.Traversal, names ...string) []hcl.Traversal {
	if len(names) == 0 {
		return travs
	}
	out := travs[:0:0]
	for _, t := range travs {
		drop := false
		for _, n := range names {
			drop = drop || (n != "" && t.RootName() == n)
		}
		if !drop {
			out = append(out, t)
		}
	}
	return out
}

// refTraversal is expr as one absolute traversal: written out
// (azurerm_user_assigned_identity.this["worker"].principal_id), or with
// its one index an expression of the instance's own configuration
// (azurerm_user_assigned_identity.this[each.value.identity].principal_id),
// that key evaluated in st's instance. False for anything else, or a key
// that does not evaluate to one known string or number.
func (pg *pairing) refTraversal(st *pairState, inst staticeval.Instance, expr hcl.Expression) (hcl.Traversal, bool) {
	if trav, diags := hcl.AbsTraversalForExpr(expr); !diags.HasErrors() {
		return trav, true
	}
	rel, ok := expr.(*hclsyntax.RelativeTraversalExpr)
	if !ok {
		return nil, false
	}
	idx, ok := rel.Source.(*hclsyntax.IndexExpr)
	if !ok {
		return nil, false
	}
	coll, ok := idx.Collection.(*hclsyntax.ScopeTraversalExpr)
	if !ok || inst.Module == nil || inst.Module.StaticEvaluator == nil || inst.Resource == nil {
		return nil, false
	}
	eval := inst.Module.StaticEvaluator
	if lookup, _ := identity.DataLookupFor(pg.res.data, st.d.Addr.Module.Module()); lookup != nil {
		eval = eval.WithDataResults(lookup)
	}
	ident := configs.StaticIdentifier{Module: st.d.Addr.Module.Module(), Subject: fmt.Sprintf("%s index", inst.Resource.Addr()), DeclRange: idx.Key.Range()}
	key, diags, recovered := staticeval.Scoped(pg.ctx, eval, idx.Key, ident, inst.Rep, nil)
	if recovered != nil || diags.HasErrors() || key.IsNull() || !key.IsWhollyKnown() || key.IsMarked() {
		return nil, false
	}
	if t := key.Type(); t != cty.String && t != cty.Number {
		return nil, false
	}
	trav := make(hcl.Traversal, 0, len(coll.Traversal)+1+len(rel.Traversal))
	trav = append(trav, coll.Traversal...)
	trav = append(trav, hcl.TraverseIndex{Key: key})
	trav = append(trav, rel.Traversal...)
	return trav, true
}

// managedReferenceIn names the managed resource instance expr refers to, by
// its address in st's module instance, as [managedReference] reads it, with
// an index evaluated as [pairing.refTraversal] evaluates it.
func (pg *pairing) managedReferenceIn(st *pairState, inst staticeval.Instance, expr hcl.Expression) (string, bool) {
	trav, ok := pg.refTraversal(st, inst, expr)
	if !ok {
		return "", false
	}
	ref, diags := addrs.ParseRef(trav)
	if diags.HasErrors() {
		return "", false
	}
	switch sub := ref.Subject.(type) {
	case addrs.ResourceInstance:
		return sub.Absolute(st.d.Addr.Module).String(), sub.Resource.Mode == addrs.ManagedResourceMode
	case addrs.Resource:
		return sub.Instance(addrs.NoKey).Absolute(st.d.Addr.Module).String(), sub.Mode == addrs.ManagedResourceMode
	}
	return "", false
}

// settledUnpaired reports whether the instance at addr, which an argument
// of another block reads, is settled this walk without a pair: no round
// will give the attribute it holds.
func (pg *pairing) settledUnpaired(addr string) bool {
	ps, ok := pg.byAddr[addr]
	if !ok {
		return false
	}
	switch ps.settled {
	case "not_listed", "outside":
		return true
	}
	return ps.final && ps.settled != "paired"
}
