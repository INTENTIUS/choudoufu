// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/staticeval"
)

// DeclaredVerdict is [CheckDeclared]'s answer.
type DeclaredVerdict string

const (
	// Declared: the expanded configuration declares the address, every
	// module instance and key on its path included.
	Declared DeclaredVerdict = "declared"

	// Undeclared: no block declares it, or a block does and its expansion
	// has no such key.
	Undeclared DeclaredVerdict = "undeclared"

	// DeclaredUndetermined: a count or for_each on the path cannot be
	// expanded from configuration alone, so whether the key exists is not
	// known here. A write gate treats this as no write.
	DeclaredUndetermined DeclaredVerdict = "undetermined"
)

// DeclaredCheck is whether one resource instance address is declared by the
// expanded configuration, and the evaluation scope of its block when it is.
type DeclaredCheck struct {
	Verdict DeclaredVerdict

	// Reason says why, for Undeclared and DeclaredUndetermined.
	Reason string

	// Module is the configuration node whose module declares the block, and
	// Instance the block and its per-instance evaluation scope
	// ([staticeval.ForInstance]). Set only for Declared.
	Module   *configs.Config
	Instance staticeval.Instance
}

// CheckDeclared says whether the expanded configuration declares addr: the
// module path's calls exist and each call's count or for_each has the key
// the path names, and the resource block exists in that module and its own
// count or for_each has addr's key. A marker at an address no block
// declares falls under the undeclared-tagged policy, whose default is to
// destroy what it marks, so a write gate must never stamp one.
//
// Expansion is static: count and for_each are evaluated in the scope
// [staticeval.ModuleScope] builds for each module instance, with var.*
// answered by what the caller passes down. In the root module that is the
// root module call root was loaded with: the command's loader answers it
// from terraform.tfvars, *.auto.tfvars, TF_VAR_ variables, -var and
// -var-file, then each variable's default, the values a plan in that
// directory uses. An expansion that cannot be determined that way (a count
// or for_each reading a resource attribute or a data source) is
// [DeclaredUndetermined], never a pass.
//
// It is the declared-address check of live-import -ids (GitHub issue #2446)
// and takes only an address and the configuration, so any other write path
// can ask the same question.
func CheckDeclared(ctx context.Context, root *configs.Config, addr addrs.AbsResourceInstance) DeclaredCheck {
	undeclared := func(format string, args ...any) DeclaredCheck {
		return DeclaredCheck{Verdict: Undeclared, Reason: fmt.Sprintf(format, args...)}
	}
	undetermined := func(format string, args ...any) DeclaredCheck {
		return DeclaredCheck{Verdict: DeclaredUndetermined, Reason: fmt.Sprintf(format, args...)}
	}

	if root == nil || root.Module == nil {
		return undetermined("There is no configuration to check %s against.", addr)
	}
	if addr.Resource.Resource.Mode != addrs.ManagedResourceMode {
		return undeclared("%s is not a managed resource address.", addr)
	}

	cur := root
	for i, step := range addr.Module {
		parentInst := addr.Module[:i]
		call, ok := cur.Module.ModuleCalls[step.Name]
		child, childOK := cur.Children[step.Name]
		if !ok || !childOK || child == nil || child.Module == nil {
			return undeclared("No module block %q is declared in %s, so nothing declares %s.", step.Name, moduleLabel(parentInst), addr)
		}
		scope, why, ok := staticeval.ModuleScope(ctx, root, parentInst)
		if !ok {
			return undetermined("Whether %s exists cannot be decided from configuration alone: %s.", addr.Module[:i+1], why)
		}
		switch v, why := keyDeclared(ctx, root, parentInst, scope, call.Count, call.ForEach, step.InstanceKey); v {
		case Undeclared:
			return undeclared("%s is not an instance of module.%s in %s: %s, so nothing declares %s.", addr.Module[:i+1], step.Name, moduleLabel(parentInst), why, addr)
		case DeclaredUndetermined:
			return undetermined("Whether %s exists cannot be decided from configuration alone: module.%s's %s, so this run gives it no write.", addr.Module[:i+1], step.Name, why)
		}
		cur = child
	}

	rc, ok := cur.Module.ManagedResources[addr.Resource.Resource.String()]
	if !ok {
		return undeclared("No resource block %s is declared in %s. A marker at an address no block declares is one the next plan would act on as undeclared, so it is never written.", addr.Resource.Resource, moduleLabel(addr.Module))
	}
	scope, why, ok := staticeval.ModuleScope(ctx, root, addr.Module)
	if !ok {
		return undetermined("Whether %s exists cannot be decided from configuration alone: %s.", addr, why)
	}
	switch v, why := keyDeclared(ctx, root, addr.Module, scope, rc.Count, rc.ForEach, addr.Resource.Key); v {
	case Undeclared:
		return undeclared("%s is not an instance of %s: %s.", addr, addr.ContainingResource(), why)
	case DeclaredUndetermined:
		return undetermined("Whether %s exists cannot be decided from configuration alone: %s's %s, so this run gives it no write.", addr, addr.ContainingResource(), why)
	}

	inst, why := staticeval.ForInstance(ctx, root, addr)
	if inst.Resource == nil || why != "" {
		// keyDeclared and ForInstance evaluate the same expressions in the
		// same scope, so this is not expected; it is still no pass.
		if why == "" {
			why = "its block could not be found again"
		}
		return undetermined("%s is declared, and its evaluation scope could not be built: %s.", addr, why)
	}
	return DeclaredCheck{Verdict: Declared, Module: cur, Instance: inst}
}

// keyDeclared is whether key is one of the instances a block with
// countExpr/forEachExpr expands to, evaluated in mod's scope.
func keyDeclared(ctx context.Context, root *configs.Config, modInst addrs.ModuleInstance, mod *configs.Module, countExpr, forEachExpr hcl.Expression, key addrs.InstanceKey) (DeclaredVerdict, string) {
	switch {
	case countExpr == nil && forEachExpr == nil:
		if key != addrs.NoKey {
			return Undeclared, fmt.Sprintf("the block sets neither count nor for_each, so it has no instance key %s", key)
		}
		return Declared, ""
	case countExpr != nil:
		k, ok := key.(addrs.IntKey)
		if !ok {
			return Undeclared, fmt.Sprintf("the block uses count, whose instances take a number index, and the address names %s", keyLabel(key))
		}
		n, ok := staticeval.CountByShape(ctx, mod, countExpr)
		if !ok {
			return DeclaredUndetermined, "count is not statically known"
		}
		if int(k) < 0 || int(k) >= n {
			return Undeclared, fmt.Sprintf("count is %d, so there is no index %d", n, int(k))
		}
		return Declared, ""
	default:
		k, ok := key.(addrs.StringKey)
		if !ok {
			return Undeclared, fmt.Sprintf("the block uses for_each, whose instances take a string key, and the address names %s", keyLabel(key))
		}
		keys, ok := staticeval.ForEachKeysByShape(ctx, root, modInst, mod, forEachExpr)
		if !ok {
			return DeclaredUndetermined, "for_each is not statically known"
		}
		i := sort.SearchStrings(keys, string(k))
		if i >= len(keys) || keys[i] != string(k) {
			return Undeclared, fmt.Sprintf("for_each has no key %q (its keys: %s)", string(k), quotedKeys(keys))
		}
		return Declared, ""
	}
}

func keyLabel(key addrs.InstanceKey) string {
	if key == addrs.NoKey {
		return "no key"
	}
	return "key " + key.String()
}

func quotedKeys(keys []string) string {
	if len(keys) == 0 {
		return "none"
	}
	const most = 10
	q := make([]string, 0, most+1)
	for i, k := range keys {
		if i == most {
			q = append(q, fmt.Sprintf("and %d more", len(keys)-most))
			break
		}
		q = append(q, fmt.Sprintf("%q", k))
	}
	return strings.Join(q, ", ")
}

func moduleLabel(m addrs.ModuleInstance) string {
	if len(m) == 0 {
		return "the root module"
	}
	return m.String()
}
