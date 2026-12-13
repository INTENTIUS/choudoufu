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
// instance it is declared in.
type managedRef struct {
	module addrs.ModuleInstance
	res    addrs.Resource
}

// managedRefs is every managed block st's configuration refers to: in its
// own module instance, and, where an argument reads a variable of its
// module, in the calling module instance whose argument for that variable
// refers to it, up every call. A subnet in a vendored module that reads
// var.virtual_network_name refers, through the call, to the virtual network
// the caller passes. A dynamic block's iterator is no block.
func managedRefs(st *pairState) []managedRef {
	if st.d.Resource == nil || st.d.Resource.Config == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []managedRef
	var visit func(travs []hcl.Traversal, cfg *configs.Config, mod addrs.ModuleInstance, hops int)
	visit = func(travs []hcl.Traversal, cfg *configs.Config, mod addrs.ModuleInstance, hops int) {
		for _, trav := range travs {
			ref, diags := addrs.ParseRef(trav)
			if diags.HasErrors() {
				continue
			}
			var res addrs.Resource
			switch subj := ref.Subject.(type) {
			case addrs.Resource:
				res = subj
			case addrs.ResourceInstance:
				res = subj.Resource
			case addrs.InputVariable:
				if expr := callArgument(cfg, mod, subj.Name); expr != nil && hops < maxModuleHops {
					visit(expr.Variables(), cfg.Parent, mod.Parent(), hops+1)
				}
				continue
			default:
				continue
			}
			if res.Mode != addrs.ManagedResourceMode {
				continue
			}
			key := mod.String() + "\x00" + res.String()
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, managedRef{module: mod, res: res})
		}
	}
	visit(bodyTraversals(st.d.Resource.Config), st.d.Module, st.d.Addr.Module, 0)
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

// withoutRoot is travs without those rooted at name.
func withoutRoot(travs []hcl.Traversal, name string) []hcl.Traversal {
	if name == "" {
		return travs
	}
	out := travs[:0:0]
	for _, t := range travs {
		if t.RootName() != name {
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
