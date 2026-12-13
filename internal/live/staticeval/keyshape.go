// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package staticeval

import (
	"context"
	"sort"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
)

// ForEachKeysByShape is the instance keys a for_each expands to when its
// keys are statically known and its values may not be: [ForEachKeys] first,
// then the expression's shape. An object constructor's keys are its key
// expressions, whatever its values read. A local, or in a child module a
// variable, is followed to the expression that sets it (for a variable,
// the module call's argument, in the parent's scope). A whole resource of
// the same module is followed to that resource's own for_each, whose keys
// are its instances'. mod is modInst's scope ([ModuleScope]).
func ForEachKeysByShape(ctx context.Context, root *configs.Config, modInst addrs.ModuleInstance, mod *configs.Module, expr hcl.Expression) ([]string, bool) {
	return keysByShape(ctx, root, modInst, mod, expr, 0)
}

func keysByShape(ctx context.Context, root *configs.Config, modInst addrs.ModuleInstance, mod *configs.Module, expr hcl.Expression, depth int) ([]string, bool) {
	if expr == nil || mod == nil || depth > 16 {
		return nil, false
	}
	if keys, ok := ForEachKeys(ctx, mod, expr); ok {
		return keys, true
	}
	switch e := expr.(type) {
	case *hclsyntax.ObjectConsExpr:
		seen := map[string]bool{}
		keys := make([]string, 0, len(e.Items))
		for _, item := range e.Items {
			k, ok := staticObjectKey(ctx, mod, item.KeyExpr)
			if !ok || seen[k] {
				return nil, false
			}
			seen[k] = true
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return keys, true
	case *hclsyntax.ScopeTraversalExpr:
		if len(e.Traversal) != 2 {
			return nil, false
		}
		attr, ok := e.Traversal[1].(hcl.TraverseAttr)
		if !ok {
			return nil, false
		}
		switch name := e.Traversal.RootName(); name {
		case "local":
			l, ok := mod.Locals[attr.Name]
			if !ok || l.Expr == nil {
				return nil, false
			}
			return keysByShape(ctx, root, modInst, mod, l.Expr, depth+1)
		case "var":
			if len(modInst) == 0 || root == nil {
				return nil, false
			}
			parentInst, callInst := modInst.CallInstance()
			parentMod, _, ok := ModuleScope(ctx, root, parentInst)
			if !ok {
				return nil, false
			}
			mc, ok := parentMod.ModuleCalls[callInst.Call.Name]
			if !ok || mc.Config == nil {
				return nil, false
			}
			attrs, diags := mc.Config.JustAttributes()
			if diags.HasErrors() {
				return nil, false
			}
			a, ok := attrs[attr.Name]
			if !ok {
				return nil, false
			}
			return keysByShape(ctx, root, parentInst, parentMod, a.Expr, depth+1)
		default:
			rc, ok := mod.ManagedResources[name+"."+attr.Name]
			if !ok || rc.ForEach == nil {
				return nil, false
			}
			return keysByShape(ctx, root, modInst, mod, rc.ForEach, depth+1)
		}
	}
	return nil, false
}

// staticObjectKey is an object constructor item's key: a bare name, or an
// expression the static evaluator gives a known string for.
func staticObjectKey(ctx context.Context, mod *configs.Module, keyExpr hcl.Expression) (string, bool) {
	if kx, ok := keyExpr.(*hclsyntax.ObjectConsKeyExpr); ok {
		if !kx.ForceNonLiteral {
			if name := hcl.ExprAsKeyword(kx.Wrapped); name != "" {
				return name, true
			}
		}
		keyExpr = kx.Wrapped
	}
	if mod.StaticEvaluator == nil || !AllowedExpr(keyExpr) {
		return "", false
	}
	v, ok := EvaluateOK(ctx, mod.StaticEvaluator, keyExpr, "for_each")
	if !ok || v == cty.NilVal || v.IsNull() || !v.IsWhollyKnown() || v.IsMarked() {
		return "", false
	}
	if v.Type() != cty.String {
		return "", false
	}
	return v.AsString(), true
}
