// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"sort"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/staticeval"
)

// declaredInstance is one managed resource instance the configuration
// declares once count, for_each and enabled are expanded, module instances
// included, with the configuration node of its own module and its block.
type declaredInstance struct {
	Addr     addrs.AbsResourceInstance
	Module   *configs.Config
	Resource *configs.Resource
}

// undeterminedBlock is a resource block or module call whose expansion is
// not statically known, so none of its instances are listed.
type undeterminedBlock struct {
	Address string
	Reason  string
}

// expandDeclared lists every managed resource instance root declares, in
// address order, and every block whose instances cannot be listed. It is
// [CheckDeclared]'s expansion run forward: the same module scopes
// ([staticeval.ModuleScope], with the root variable values root was loaded
// with) and the same count and for_each evaluation.
func expandDeclared(ctx context.Context, root *configs.Config) ([]declaredInstance, []undeterminedBlock) {
	var out []declaredInstance
	var und []undeterminedBlock
	if root == nil || root.Module == nil {
		return nil, nil
	}
	expandModule(ctx, root, root, addrs.RootModuleInstance, &out, &und)
	sort.Slice(out, func(i, j int) bool { return out[i].Addr.String() < out[j].Addr.String() })
	return out, und
}

func expandModule(ctx context.Context, root, cfg *configs.Config, modInst addrs.ModuleInstance, out *[]declaredInstance, und *[]undeterminedBlock) {
	scope, why, ok := staticeval.ModuleScope(ctx, root, modInst)
	if !ok {
		*und = append(*und, undeterminedBlock{Address: modInst.String(), Reason: why})
		return
	}

	names := make([]string, 0, len(cfg.Module.ManagedResources))
	for name := range cfg.Module.ManagedResources {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		rc := cfg.Module.ManagedResources[name]
		keys, why := instanceKeys(ctx, root, modInst, scope, rc.Count, rc.ForEach, rc.Enabled)
		if why != "" {
			*und = append(*und, undeterminedBlock{Address: rc.Addr().Absolute(modInst).String(), Reason: why})
			continue
		}
		for _, k := range keys {
			*out = append(*out, declaredInstance{
				Addr:     rc.Addr().Instance(k).Absolute(modInst),
				Module:   cfg,
				Resource: rc,
			})
		}
	}

	calls := make([]string, 0, len(cfg.Module.ModuleCalls))
	for name := range cfg.Module.ModuleCalls {
		calls = append(calls, name)
	}
	sort.Strings(calls)
	for _, name := range calls {
		mc := cfg.Module.ModuleCalls[name]
		label := modInst.Child(name, addrs.NoKey).String()
		child, ok := cfg.Children[name]
		if !ok || child == nil || child.Module == nil {
			*und = append(*und, undeterminedBlock{Address: label, Reason: "the module is not installed; run choudoufu init"})
			continue
		}
		keys, why := instanceKeys(ctx, root, modInst, scope, mc.Count, mc.ForEach, mc.Enabled)
		if why != "" {
			*und = append(*und, undeterminedBlock{Address: label, Reason: why})
			continue
		}
		for _, k := range keys {
			expandModule(ctx, root, child, modInst.Child(name, k), out, und)
		}
	}
}

// instanceKeys is the instance keys a block with these meta-arguments
// expands to in mod's scope, or why they are not statically known.
func instanceKeys(ctx context.Context, root *configs.Config, modInst addrs.ModuleInstance, mod *configs.Module, countExpr, forEachExpr, enabledExpr hcl.Expression) ([]addrs.InstanceKey, string) {
	if enabledExpr != nil {
		on, ok := staticBool(ctx, mod, enabledExpr)
		if !ok {
			return nil, "enabled is not statically known"
		}
		if !on {
			return nil, ""
		}
	}
	switch {
	case countExpr != nil:
		n, ok := staticeval.CountByShape(ctx, mod, countExpr)
		if !ok {
			return nil, "count is not statically known: it reads a value no variable or local gives, such as a resource attribute or a data source"
		}
		keys := make([]addrs.InstanceKey, 0, n)
		for i := 0; i < n; i++ {
			keys = append(keys, addrs.IntKey(i))
		}
		return keys, ""
	case forEachExpr != nil:
		ks, ok := staticeval.ForEachKeysByShape(ctx, root, modInst, mod, forEachExpr)
		if !ok {
			return nil, "for_each is not statically known: it reads a value no variable or local gives, such as a resource attribute or a data source"
		}
		keys := make([]addrs.InstanceKey, 0, len(ks))
		for _, k := range ks {
			keys = append(keys, addrs.StringKey(k))
		}
		return keys, ""
	default:
		return []addrs.InstanceKey{addrs.NoKey}, ""
	}
}

func staticBool(ctx context.Context, mod *configs.Module, expr hcl.Expression) (bool, bool) {
	if mod == nil || mod.StaticEvaluator == nil || !staticeval.AllowedExpr(expr) {
		return false, false
	}
	val, ok := staticeval.EvaluateOK(ctx, mod.StaticEvaluator, expr, "enabled")
	if !ok || val == cty.NilVal || val.IsNull() || !val.IsWhollyKnown() || val.IsMarked() || val.Type() != cty.Bool {
		return false, false
	}
	return val.True(), true
}
