// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"bytes"
	"context"
	"encoding/json"
	"sort"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
)

// idsReplacePaths is the -ids dry run's unread_replace_paths: every
// replace in its own plan of an object the plan reads before (each paired
// object is held in the plan's prior state as its import read it), with
// the same proof -classify-plan gives ([replaceProof]). A type's schema
// comes from schemas, the providers' own, else from the held pair that
// read the object; the proof's second read goes through provs, as the
// classifier's does. The forcing paths are sorted by their steps, since a
// plan keeps them in a set.
func idsReplacePaths(ctx context.Context, config *configs.Config, p *plans.Plan, schemas map[string]providers.Schema, holds map[string]*held, provs Providers) []views.LiveImportIDsReplacePaths {
	if p == nil || p.Changes == nil {
		return nil
	}
	var planned []addrs.AbsResourceInstance
	for _, rcs := range p.Changes.Resources {
		if rcs == nil || rcs.Addr.Resource.Resource.Mode != addrs.ManagedResourceMode || rcs.DeposedKey != states.NotDeposed {
			continue
		}
		if rcs.Action == plans.Create || rcs.Action.IsReplace() {
			planned = append(planned, rcs.Addr)
		}
	}
	var out []views.LiveImportIDsReplacePaths
	for _, rcs := range p.Changes.Resources {
		if rcs == nil || rcs.Addr.Resource.Resource.Mode != addrs.ManagedResourceMode || rcs.DeposedKey != states.NotDeposed || !rcs.Action.IsReplace() {
			continue
		}
		raw := encodeForcedPaths(rcs.RequiredReplace)
		if len(raw) == 0 {
			continue
		}
		typ := rcs.Addr.Resource.Resource.Type
		r := forcedReplace{addr: rcs.Addr, typ: typ, raw: raw}
		schema, ok := schemas[typ]
		if !ok || schema.Block == nil {
			if h, held := holds[rcs.Addr.String()]; held && h.schema.Block != nil {
				schema, ok = h.schema, true
			}
		}
		if ok && schema.Block != nil {
			r.schema = &schema
			if rc, err := rcs.Decode(&schema); err == nil {
				if rc.Before.IsNull() {
					// A replace of an object the plan does not read
					// before is a create; the classifier names none.
					continue
				}
				r.before, r.after = sensitiveMarksOnly(rc.Before), sensitiveMarksOnly(rc.After)
			}
		}
		out = append(out, replaceProof(ctx, config, r, provs, planned))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

// encodeForcedPaths is a plan's forcing paths as show -json's
// replace_paths gives them, sorted by that form.
func encodeForcedPaths(set cty.PathSet) []json.RawMessage {
	if set.Empty() {
		return nil
	}
	var out []json.RawMessage
	for _, path := range set.List() {
		steps := make([]json.RawMessage, 0, len(path))
		ok := true
		for _, step := range path {
			switch s := step.(type) {
			case cty.GetAttrStep:
				b, _ := json.Marshal(s.Name)
				steps = append(steps, b)
			case cty.IndexStep:
				b, err := ctyjson.Marshal(s.Key, s.Key.Type())
				if err != nil {
					ok = false
				}
				steps = append(steps, b)
			default:
				ok = false
			}
		}
		if !ok {
			continue
		}
		if b, err := json.Marshal(steps); err == nil {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i], out[j]) < 0 })
	return out
}

// unknownAt is whether the planned value at path, or a value along it, is
// known only after the apply.
func unknownAt(v cty.Value, path cty.Path) bool {
	for i := 0; ; i++ {
		v, _ = v.Unmark()
		if !v.IsKnown() {
			return true
		}
		if i == len(path) {
			return !v.IsWhollyKnown()
		}
		if v.IsNull() {
			return false
		}
		next, err := path[i : i+1].Apply(v)
		if err != nil {
			return false
		}
		v = next
	}
}

// followsFrom is each planned create or replace that the configuration's
// expression for path, in addr's block, refers to, directly or through a
// local value of the same module: a replace whose forcing value is known
// only after the apply follows from those. Sorted; nil when the
// expression names none, or a reference reaches it some other way (a
// module output, a variable).
func followsFrom(config *configs.Config, addr addrs.AbsResourceInstance, path cty.Path, planned []addrs.AbsResourceInstance) []string {
	if config == nil {
		return nil
	}
	cfg := config.Descendent(addr.Module.Module())
	if cfg == nil || cfg.Module == nil {
		return nil
	}
	rc, ok := cfg.Module.ManagedResources[addr.Resource.Resource.String()]
	if !ok || rc.Config == nil {
		return nil
	}
	refs := pathRefs(rc.Config, path)
	seenLocal := map[string]bool{}
	seen := map[string]bool{}
	var out []string
	for i := 0; i < len(refs); i++ {
		var target addrs.Resource
		key := addrs.NoKey
		switch s := refs[i].Subject.(type) {
		case addrs.ResourceInstance:
			target, key = s.Resource, s.Key
		case addrs.Resource:
			target = s
		case addrs.LocalValue:
			if l, ok := cfg.Module.Locals[s.Name]; ok && !seenLocal[s.Name] {
				seenLocal[s.Name] = true
				refs = append(refs, exprRefs(l.Expr)...)
			}
			continue
		default:
			continue
		}
		if target.Mode != addrs.ManagedResourceMode {
			continue
		}
		for _, p := range planned {
			if p.Equal(addr) || !p.Module.Equal(addr.Module) || !p.Resource.Resource.Equal(target) {
				continue
			}
			if key != addrs.NoKey && p.Resource.Key != key {
				continue
			}
			if s := p.String(); !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	sort.Strings(out)
	return out
}

// pathRefs is every reference in the configuration's expression for path
// in body: the argument the path names, or, for a path into a nested
// block, the expressions of the block it reaches (a dynamic block's
// for_each and content whole).
func pathRefs(body hcl.Body, path cty.Path) []*addrs.Reference {
	if body == nil || len(path) == 0 {
		return nil
	}
	step, ok := path[0].(cty.GetAttrStep)
	if !ok {
		return nil
	}
	if content, _, diags := body.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: step.Name}}}); !diags.HasErrors() && content != nil {
		if a, ok := content.Attributes[step.Name]; ok {
			return exprRefs(a.Expr)
		}
	}
	content, _, diags := body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: step.Name}, {Type: "dynamic", LabelNames: []string{"type"}}}})
	if diags.HasErrors() || content == nil {
		return nil
	}
	var static []*hcl.Block
	var refs []*addrs.Reference
	for _, b := range content.Blocks {
		switch {
		case b.Type == step.Name:
			static = append(static, b)
		case len(b.Labels) == 1 && b.Labels[0] == step.Name:
			refs = append(refs, dynamicRefs(b)...)
		}
	}
	rest := path[1:]
	if len(rest) > 0 {
		if idx, ok := rest[0].(cty.IndexStep); ok {
			rest = rest[1:]
			// A list block's index picks one static block when no
			// dynamic block of the type stands beside them.
			key, _ := idx.Key.Unmark()
			if key.Type() == cty.Number && key.IsKnown() && !key.IsNull() && len(refs) == 0 {
				if n, acc := key.AsBigFloat().Int64(); acc == 0 && n >= 0 && int(n) < len(static) {
					static = static[n : n+1]
				}
			}
		}
	}
	for _, b := range static {
		refs = append(refs, pathRefs(b.Body, rest)...)
	}
	return refs
}

// dynamicRefs is every reference in a dynamic block: its for_each and its
// content.
func dynamicRefs(b *hcl.Block) []*addrs.Reference {
	return bodyRefs(b.Body)
}
