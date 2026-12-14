// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package staticeval

import (
	"context"
	"fmt"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/instances"
)

// instance.go answers, for one resource instance address, which declared
// block it is and which module scope that block's arguments are evaluated
// in. Both answers belong to the instance's OWN module: a child module may
// declare a block with the same type and name as one in the root, and
// reading the root's block for the child's instance compares the child with
// the wrong configuration (GitHub issue #2451). The module scope is the
// child's own module with its var.* re-pointed at the arguments its caller
// actually passes down for this instance, so a module call with count or
// for_each answers each.key/each.value/count.index for the instance being
// asked about, and a module variable whose value is not statically known
// fails to evaluate rather than being guessed.

// Instance is one resource instance's declared block and the scope its
// arguments are evaluated in.
type Instance struct {
	// Module is the instance's own module, with its StaticEvaluator's var.*
	// answered through the caller's per-instance arguments (see
	// [ModuleScope]). Pass it, Resource and Rep to [ArgumentScoped].
	Module *configs.Module

	// Resource is the managed resource block the instance belongs to,
	// looked up in the instance's own module.
	Resource *configs.Resource

	// Rep is the instance's own count.index/each.key/each.value, the zero
	// value for an instance with no key (see [RepetitionData]).
	Rep instances.RepetitionData
}

// ForInstance looks up addr's declared block in addr's own module and
// builds the scope its arguments are evaluated in.
//
// The result's Resource is nil when the configuration declares no such
// block (or the module itself is missing); why is empty then, and callers
// treat it as "nothing declared". When the block is found but no scope can
// be built for it (an ancestor module call's own count/for_each is not
// statically known, or addr's own collection is not), Resource is set and
// why says what was missing; the caller must not evaluate anything for the
// instance, and must never fall back to the root module's block.
func ForInstance(ctx context.Context, root *configs.Config, addr addrs.AbsResourceInstance) (Instance, string) {
	cfg, ok := configForModule(root, addr.Module)
	if !ok || cfg.Module == nil {
		return Instance{}, ""
	}
	rc, ok := cfg.Module.ManagedResources[addr.Resource.Resource.String()]
	if !ok {
		return Instance{}, ""
	}

	mod, why, ok := ModuleScope(ctx, root, addr.Module)
	if !ok {
		return Instance{Resource: rc}, why
	}
	rep, ok := RepetitionData(ctx, mod, rc.Count, rc.ForEach, addr.Resource.Key)
	if !ok {
		// Keys known by their shape, values not: each.value is unknown,
		// so an argument reading it does not render and every other one
		// does.
		if k, isStr := addr.Resource.Key.(addrs.StringKey); isStr && rc.ForEach != nil {
			if keys, known := ForEachKeysByShape(ctx, root, addr.Module, mod, rc.ForEach); known && containsKey(keys, string(k)) {
				return Instance{Module: mod, Resource: rc, Rep: instances.RepetitionData{EachKey: cty.StringVal(string(k)), EachValue: cty.DynamicVal}}, ""
			}
		}
		// A count known by its shape: count.index is the key itself.
		if k, isInt := addr.Resource.Key.(addrs.IntKey); isInt && rc.Count != nil {
			if n, known := CountByShape(ctx, mod, rc.Count); known && int(k) >= 0 && int(k) < n {
				return Instance{Module: mod, Resource: rc, Rep: instances.RepetitionData{CountIndex: cty.NumberIntVal(int64(k))}}, ""
			}
		}
	}
	if !ok {
		return Instance{Module: mod, Resource: rc}, fmt.Sprintf(
			"%s is one instance of a %s, and that block's own collection is not itself statically known from configuration alone, so there is no per-instance count.index/each.key/each.value scope to evaluate its arguments with",
			addr, CollectionKind(rc.Count, rc.ForEach))
	}
	return Instance{Module: mod, Resource: rc, Rep: rep}, ""
}

// ModuleScope returns the *configs.Module a resource declared inside
// modInst should be evaluated against, or reports why it could not build
// one. The root module is returned as configuration loaded it: its var.*
// answers -var/tfvars input with no caller to consult. For a child module
// the module's own StaticEvaluator is rebuilt so that var.* resolves
// against the ACTUAL argument values modInst's ancestor `module` calls pass
// down, rather than the closure frozen at load time, which every instance of
// a count'd or for_each'd call shares and which has no repetition data.
//
// The rebuild recurses outward one module-call boundary at a time, so a
// grandparent's own for_each binding is visible to a grandchild's variable
// expression. Every level refuses on its own, with its own reason, when its
// call's collection is not statically known; a guess never crosses the
// boundary that could not prove it. A variable whose caller's argument is
// not statically known is left to fail at evaluation, which every caller of
// [ArgumentScoped] reads as "no value".
func ModuleScope(ctx context.Context, root *configs.Config, modInst addrs.ModuleInstance) (*configs.Module, string, bool) {
	cfg, ok := configForModule(root, modInst)
	if !ok || cfg.Module == nil {
		return nil, fmt.Sprintf("%s's own module could not be found in the configuration", modInst), false
	}

	if len(modInst) == 0 {
		return cfg.Module, "", true
	}

	parentInst, callInst := modInst.CallInstance()
	parentMod, cause, ok := ModuleScope(ctx, root, parentInst)
	if !ok {
		return nil, cause, false
	}

	mc, ok := parentMod.ModuleCalls[callInst.Call.Name]
	if !ok || mc.Config == nil {
		return nil, fmt.Sprintf("%s's own module call could not be found in %s's configuration", modInst, parentInst), false
	}

	// Pure: an identity is a claim about which cloud object a block owns,
	// and a module argument that calls uuid() or timestamp() must not mint
	// a fresh one on every evaluation.
	parentEval := parentMod.StaticEvaluator
	if parentEval == nil {
		return nil, fmt.Sprintf("%s's parent module carries no static evaluator", modInst), false
	}
	parentEval = parentEval.Pure()

	if mc.Count != nil || mc.ForEach != nil {
		rep, ok := RepetitionData(ctx, parentMod, mc.Count, mc.ForEach, callInst.Key)
		if !ok {
			return nil, fmt.Sprintf(
				"%s is one instance of %s's own %s, and that block's own collection is not itself statically known from configuration alone, so there is no per-instance count.index/each.key/each.value scope to evaluate the arguments %s passes down to %s with",
				callInst, callInst, CollectionKind(mc.Count, mc.ForEach), callInst, modInst), false
		}
		parentEval = parentEval.WithRepetitionData(rep)
	}

	scoped := *cfg.Module
	scoped.StaticEvaluator = cfg.Module.StaticEvaluator.WithVariables(mc.VariablesUsing(ctx, parentEval))
	return &scoped, "", true
}

// RepetitionData builds the count.index/each.key/each.value scope for key,
// one instance of a block whose count or for_each is countExpr/forEachExpr,
// written in mod (the module that declares the block: a resource's own
// module, or a module call's PARENT). It succeeds only when the whole
// collection resolves through [Count] / [ForEachElements] and key is a
// member of it. key == [addrs.NoKey] always succeeds with the zero value.
func RepetitionData(ctx context.Context, mod *configs.Module, countExpr, forEachExpr hcl.Expression, key addrs.InstanceKey) (instances.RepetitionData, bool) {
	if key == addrs.NoKey {
		return instances.RepetitionData{}, true
	}
	switch k := key.(type) {
	case addrs.IntKey:
		if countExpr == nil {
			return instances.RepetitionData{}, false
		}
		n, ok := Count(ctx, mod, countExpr)
		if !ok || int(k) < 0 || int(k) >= n {
			return instances.RepetitionData{}, false
		}
		return instances.RepetitionData{CountIndex: cty.NumberIntVal(int64(k))}, true
	case addrs.StringKey:
		if forEachExpr == nil {
			return instances.RepetitionData{}, false
		}
		elems, ok := ForEachElements(ctx, mod, forEachExpr)
		if !ok {
			return instances.RepetitionData{}, false
		}
		val, present := elems[string(k)]
		if !present {
			return instances.RepetitionData{}, false
		}
		return instances.RepetitionData{EachKey: cty.StringVal(string(k)), EachValue: val}, true
	default:
		return instances.RepetitionData{}, false
	}
}

// CollectionKind names which of count or for_each a block declares, for a
// refusal about it.
func CollectionKind(countExpr, forEachExpr hcl.Expression) string {
	switch {
	case countExpr != nil:
		return "count block"
	case forEachExpr != nil:
		return "for_each block"
	default:
		return "count or for_each block"
	}
}

// configForModule is identity.ConfigForModule, which this package cannot
// import (identity imports it): descend root.Children by each step's name,
// ignoring instance keys, since the static tree has one entry per call.
func configForModule(root *configs.Config, modInst addrs.ModuleInstance) (*configs.Config, bool) {
	cur := root
	for _, step := range modInst {
		if cur == nil {
			return nil, false
		}
		child, ok := cur.Children[step.Name]
		if !ok {
			return nil, false
		}
		cur = child
	}
	if cur == nil {
		return nil, false
	}
	return cur, true
}

func containsKey(keys []string, k string) bool {
	for _, x := range keys {
		if x == k {
			return true
		}
	}
	return false
}
