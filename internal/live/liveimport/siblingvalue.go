// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"fmt"
	"math/big"
	"sort"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/instances"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/staticeval"
)

// An identity argument that reads another resource in the same folder
// (cidr_block = cidrsubnet(aws_vpc.main.cidr_block, 8, count.index), a
// role assignment's scope = each.value over a map of module outputs) is
// one static evaluation leaves unknown. Pairing and the -ids check both
// evaluate such an argument here, with one rule for a reference to a
// managed resource's attribute:
//
//  1. the resource's own configuration, when its block sets the attribute
//     and the expression evaluates (the VPC's literal cidr_block);
//  2. else the paired object's read, when the resource instance is paired
//     in this run and that pairing is certain: the object the provider's
//     import and read returned, so every attribute it carries is the value
//     the provider reports (id is the id the import writes to state);
//  3. else unknown, and the caller keeps the reason it has.
//
// Locals, module outputs and module variables are followed through, and
// each.value is answered from the block's own for_each evaluated the same
// way. A listed row is never a source here: its property names are a
// translation of the provider's, and every pair a caller holds is read
// through its provider before it is used.
//
// A value taken from a paired read carries a [siblingMark] naming the
// instance, so the caller can say which pairing an argument rests on.

// maxSiblingDepth bounds how many resources and module calls one
// evaluation follows through each other. A chain longer than this, or a
// cycle, ends unknown.
const maxSiblingDepth = 32

// siblingMark marks a value read off a paired object, with the instance's
// address.
type siblingMark string

// siblingEval evaluates identity arguments with the rule above. One
// serves one round of a caller's pairs: what is paired does not change
// while it is in use.
type siblingEval struct {
	ctx  context.Context
	root *configs.Config
	// data is the data sources read, by address, as identity resolution
	// takes them.
	data map[string]cty.Value
	// paired answers a paired instance's object as its provider read it,
	// for a pairing that is certain, and false for every other instance.
	paired func(addrs.AbsResourceInstance) (cty.Value, bool)

	evals    map[string]*configs.StaticEvaluator
	projs    map[string]siblingProj
	outputs  map[string]siblingProj
	visiting map[string]bool
}

type siblingProj struct {
	val cty.Value
	ok  bool
}

func newSiblingEval(ctx context.Context, root *configs.Config, data map[string]cty.Value, paired func(addrs.AbsResourceInstance) (cty.Value, bool)) *siblingEval {
	return &siblingEval{
		ctx: ctx, root: root, data: data, paired: paired,
		evals:    map[string]*configs.StaticEvaluator{},
		projs:    map[string]siblingProj{},
		outputs:  map[string]siblingProj{},
		visiting: map[string]bool{},
	}
}

// argument evaluates the argument name of addr's block rc, with rep the
// instance's repetition data as far as the caller knows it. It returns the
// value as a string and the paired instances it rests on, or false when it
// does not evaluate to a known, non-sensitive value.
func (se *siblingEval) argument(addr addrs.AbsResourceInstance, rc *configs.Resource, rep instances.RepetitionData, name string) (string, []string, bool) {
	if se == nil || rc == nil || rc.Config == nil {
		return "", nil, false
	}
	content, _, diags := rc.Config.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: name}}})
	if diags.HasErrors() || content == nil {
		return "", nil, false
	}
	attr, ok := content.Attributes[name]
	if !ok {
		return "", nil, false
	}
	return se.expression(addr, rc, rep, attr.Expr, attr.Range, name)
}

// expression is [siblingEval.argument] for an expression already in hand.
func (se *siblingEval) expression(addr addrs.AbsResourceInstance, rc *configs.Resource, rep instances.RepetitionData, expr hcl.Expression, rng hcl.Range, name string) (string, []string, bool) {
	if se == nil || rc == nil || expr == nil {
		return "", nil, false
	}
	eval, ok := se.evaluator(addr.Module, 0)
	if !ok {
		return "", nil, false
	}
	rep, ok = se.repetition(addr, rc, rep)
	if !ok {
		return "", nil, false
	}
	ident := configs.StaticIdentifier{Module: addr.Module.Module(), Subject: fmt.Sprintf("%s.%s", rc.Addr(), name), DeclRange: rng}
	val, evalDiags, recovered := staticeval.Scoped(se.ctx, eval, expr, ident, rep, nil)
	if recovered != nil || evalDiags.HasErrors() || val == cty.NilVal {
		return "", nil, false
	}
	raw, pvm := val.UnmarkDeepWithPaths()
	rests := map[string]bool{}
	for _, pm := range pvm {
		for m := range pm.Marks {
			s, isSibling := m.(siblingMark)
			if !isSibling {
				// A sensitive value is never an identity component.
				return "", nil, false
			}
			rests[string(s)] = true
		}
	}
	if raw.IsNull() || !raw.IsWhollyKnown() {
		return "", nil, false
	}
	str, err := convert.Convert(raw, cty.String)
	if err != nil || str.IsNull() || !str.IsKnown() {
		return "", nil, false
	}
	out := str.AsString()
	if out == "" {
		return "", nil, false
	}
	list := make([]string, 0, len(rests))
	for a := range rests {
		list = append(list, a)
	}
	sort.Strings(list)
	return out, list, true
}

// repetition completes rep for addr: count.index from its key, and
// each.value from its block's for_each evaluated with this rule when the
// caller's is unknown (a for_each over a map whose values read other
// resources).
func (se *siblingEval) repetition(addr addrs.AbsResourceInstance, rc *configs.Resource, rep instances.RepetitionData) (instances.RepetitionData, bool) {
	switch k := addr.Resource.Key.(type) {
	case addrs.IntKey:
		if rep.CountIndex == cty.NilVal {
			rep.CountIndex = cty.NumberIntVal(int64(k))
		}
	case addrs.StringKey:
		if rep.EachKey == cty.NilVal {
			rep.EachKey = cty.StringVal(string(k))
		}
		if rc.ForEach == nil || (rep.EachValue != cty.NilVal && rep.EachValue.IsWhollyKnown()) {
			break
		}
		elems, ok := se.forEach(addr.Module, rc, 0)
		if !ok {
			return rep, false
		}
		v, present := elems[string(k)]
		if !present {
			return rep, false
		}
		rep.EachValue = v
	}
	return rep, true
}

// evaluator is the static evaluator of module instance modInst with this
// rule's lookups: data sources read, managed resources projected, module
// calls answered by their outputs, and a child's var.* evaluated in its
// caller with the same lookups.
func (se *siblingEval) evaluator(modInst addrs.ModuleInstance, depth int) (*configs.StaticEvaluator, bool) {
	key := modInst.String()
	if e, ok := se.evals[key]; ok {
		return e, e != nil
	}
	if depth > maxSiblingDepth {
		return nil, false
	}
	cfg := se.root.Descendent(modInst.Module())
	if cfg == nil || cfg.Module == nil || cfg.Module.StaticEvaluator == nil {
		se.evals[key] = nil
		return nil, false
	}
	base := cfg.Module.StaticEvaluator
	if len(modInst) > 0 {
		parentInst, call := modInst.CallInstance()
		parentCfg := se.root.Descendent(parentInst.Module())
		if parentCfg == nil || parentCfg.Module == nil {
			se.evals[key] = nil
			return nil, false
		}
		mc, ok := parentCfg.Module.ModuleCalls[call.Call.Name]
		if !ok || mc.Config == nil {
			se.evals[key] = nil
			return nil, false
		}
		parentEval, ok := se.evaluator(parentInst, depth+1)
		if !ok {
			se.evals[key] = nil
			return nil, false
		}
		if mc.Count != nil || mc.ForEach != nil {
			scope, _, ok := staticeval.ModuleScope(se.ctx, se.root, parentInst)
			if !ok {
				se.evals[key] = nil
				return nil, false
			}
			rep, ok := staticeval.RepetitionData(se.ctx, scope, mc.Count, mc.ForEach, call.Key)
			if !ok {
				se.evals[key] = nil
				return nil, false
			}
			parentEval = parentEval.WithRepetitionData(rep)
		}
		base = base.WithVariables(mc.VariablesUsing(se.ctx, parentEval))
	}
	eval := base.Pure().
		WithDataResults(se.lookup(modInst, depth)).
		WithModuleOutputResults(se.moduleOutputs(modInst, depth))
	se.evals[key] = eval
	return eval, true
}

// lookup answers a resource reference in modInst: a data source from the
// reads, a managed resource by [siblingEval.project].
func (se *siblingEval) lookup(modInst addrs.ModuleInstance, depth int) configs.StaticDataLookup {
	data, _ := identity.DataLookupFor(se.data, modInst.Module())
	return func(addr addrs.Resource) (cty.Value, bool) {
		if addr.Mode == addrs.DataResourceMode {
			if data == nil {
				return cty.NilVal, false
			}
			return data(addr)
		}
		return se.project(modInst, addr, depth+1)
	}
}

// project is a managed resource block's value as a reference to the whole
// block sees it: one object per instance, a tuple for count and an object
// by key for for_each, each carrying the attributes rule 1 or rule 2
// answers. An attribute neither answers is absent, so a reference to it is
// refused where it is made.
func (se *siblingEval) project(modInst addrs.ModuleInstance, res addrs.Resource, depth int) (cty.Value, bool) {
	key := modInst.String() + "|" + res.String()
	if p, ok := se.projs[key]; ok {
		return p.val, p.ok
	}
	if se.visiting[key] || depth > maxSiblingDepth {
		// A cycle, or a chain past the bound: unknown.
		return cty.NilVal, false
	}
	cfg := se.root.Descendent(modInst.Module())
	if cfg == nil || cfg.Module == nil {
		return cty.NilVal, false
	}
	rc := cfg.Module.ManagedResources[res.String()]
	if rc == nil {
		return cty.NilVal, false
	}
	se.visiting[key] = true
	val, ok := se.build(modInst, res, rc, depth)
	delete(se.visiting, key)
	se.projs[key] = siblingProj{val: val, ok: ok}
	return val, ok
}

func (se *siblingEval) build(modInst addrs.ModuleInstance, res addrs.Resource, rc *configs.Resource, depth int) (cty.Value, bool) {
	eval, ok := se.evaluator(modInst, depth)
	if !ok {
		return cty.NilVal, false
	}
	type inst struct {
		key addrs.InstanceKey
		rep instances.RepetitionData
	}
	var insts []inst
	switch {
	case rc.Count != nil:
		n, ok := se.count(modInst, rc, depth)
		if !ok {
			return cty.NilVal, false
		}
		for i := 0; i < n; i++ {
			insts = append(insts, inst{addrs.IntKey(i), instances.RepetitionData{CountIndex: cty.NumberIntVal(int64(i))}})
		}
	case rc.ForEach != nil:
		elems, ok := se.forEach(modInst, rc, depth)
		if !ok {
			return cty.NilVal, false
		}
		keys := make([]string, 0, len(elems))
		for k := range elems {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			insts = append(insts, inst{addrs.StringKey(k), instances.RepetitionData{EachKey: cty.StringVal(k), EachValue: elems[k]}})
		}
	default:
		insts = []inst{{addrs.NoKey, instances.RepetitionData{}}}
	}

	var body map[string]*hclsyntax.Attribute
	if b, native := rc.Config.(*hclsyntax.Body); native {
		body = b.Attributes
	}
	names := make([]string, 0, len(body))
	for name := range body {
		switch name {
		case "count", "for_each", "provider", "depends_on":
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)

	objs := make([]cty.Value, len(insts))
	for i, in := range insts {
		attrs := map[string]cty.Value{}
		// Rule 1: what the block's own configuration sets.
		for _, name := range names {
			a := body[name]
			ident := configs.StaticIdentifier{Module: modInst.Module(), Subject: fmt.Sprintf("%s.%s", rc.Addr(), name), DeclRange: a.SrcRange}
			v, d, rec := staticeval.Scoped(se.ctx, eval, a.Expr, ident, in.rep, nil)
			if rec != nil || d.HasErrors() || v == cty.NilVal || v.IsNull() || !v.IsWhollyKnown() {
				continue
			}
			attrs[name] = v
		}
		// Rule 2: the paired object's read, for what configuration leaves.
		for name, v := range se.readAttrs(res.Instance(in.key).Absolute(modInst)) {
			if _, set := attrs[name]; !set {
				attrs[name] = v
			}
		}
		objs[i] = cty.ObjectVal(attrs)
	}

	switch {
	case rc.Count != nil:
		return cty.TupleVal(objs), true
	case rc.ForEach != nil:
		byKey := make(map[string]cty.Value, len(insts))
		for i, in := range insts {
			byKey[string(in.key.(addrs.StringKey))] = objs[i]
		}
		return cty.ObjectVal(byKey), true
	}
	return objs[0], true
}

// readAttrs is every attribute of addr's paired read that is known, set and
// unmarked, each marked with addr. Nothing when addr is not paired, or its
// pairing is not certain.
func (se *siblingEval) readAttrs(addr addrs.AbsResourceInstance) map[string]cty.Value {
	if se.paired == nil {
		return nil
	}
	obj, ok := se.paired(addr)
	if !ok || obj == cty.NilVal || obj.IsMarked() || obj.IsNull() || !obj.IsKnown() || !obj.Type().IsObjectType() {
		return nil
	}
	out := map[string]cty.Value{}
	for name := range obj.Type().AttributeTypes() {
		v := obj.GetAttr(name)
		if v.IsNull() || !v.IsWhollyKnown() || v.ContainsMarked() {
			continue
		}
		out[name] = v.Mark(siblingMark(addr.String()))
	}
	return out
}

// count is a block's count evaluated with this rule.
func (se *siblingEval) count(modInst addrs.ModuleInstance, rc *configs.Resource, depth int) (int, bool) {
	eval, ok := se.evaluator(modInst, depth)
	if !ok {
		return 0, false
	}
	ident := configs.StaticIdentifier{Module: modInst.Module(), Subject: rc.Addr().String() + ".count", DeclRange: rc.Count.Range()}
	val, diags, rec := staticeval.Scoped(se.ctx, eval, rc.Count, ident, instances.RepetitionData{}, nil)
	if rec != nil || diags.HasErrors() || val == cty.NilVal {
		return 0, false
	}
	raw, _ := val.Unmark()
	if raw.IsNull() || !raw.IsKnown() {
		return 0, false
	}
	num, err := convert.Convert(raw, cty.Number)
	if err != nil || num.IsNull() || !num.IsKnown() {
		return 0, false
	}
	n, acc := num.AsBigFloat().Int64()
	if acc != big.Exact || n < 0 {
		return 0, false
	}
	return int(n), true
}

// forEach is a block's for_each evaluated with this rule, by key. A value
// the whole collection was marked with stays on every element.
func (se *siblingEval) forEach(modInst addrs.ModuleInstance, rc *configs.Resource, depth int) (map[string]cty.Value, bool) {
	eval, ok := se.evaluator(modInst, depth)
	if !ok {
		return nil, false
	}
	ident := configs.StaticIdentifier{Module: modInst.Module(), Subject: rc.Addr().String() + ".for_each", DeclRange: rc.ForEach.Range()}
	val, diags, rec := staticeval.Scoped(se.ctx, eval, rc.ForEach, ident, instances.RepetitionData{}, nil)
	if rec != nil || diags.HasErrors() || val == cty.NilVal {
		return nil, false
	}
	raw, marks := val.Unmark()
	if raw.IsNull() || !raw.IsKnown() {
		return nil, false
	}
	ty := raw.Type()
	set := ty.IsSetType()
	if !set && !ty.IsMapType() && !ty.IsObjectType() {
		return nil, false
	}
	out := map[string]cty.Value{}
	for it := raw.ElementIterator(); it.Next(); {
		k, v := it.Element()
		kr, kmarks := k.Unmark()
		if kr.IsNull() || !kr.IsKnown() {
			return nil, false
		}
		ks, err := convert.Convert(kr, cty.String)
		if err != nil || ks.IsNull() || !ks.IsKnown() {
			return nil, false
		}
		if set {
			v = kr.WithMarks(kmarks)
		}
		out[ks.AsString()] = v.WithMarks(marks)
	}
	return out, true
}

// moduleOutputs answers a module call in modInst with its outputs, each
// evaluated in the child with this rule, unknown where one does not
// evaluate. A call with count or for_each is left to refuse.
func (se *siblingEval) moduleOutputs(modInst addrs.ModuleInstance, depth int) configs.StaticModuleOutputLookup {
	return func(call addrs.ModuleCall) (cty.Value, bool) {
		cfg := se.root.Descendent(modInst.Module())
		if cfg == nil || cfg.Module == nil {
			return cty.NilVal, false
		}
		mc, ok := cfg.Module.ModuleCalls[call.Name]
		if !ok || mc.Count != nil || mc.ForEach != nil {
			return cty.NilVal, false
		}
		child := modInst.Child(call.Name, addrs.NoKey)
		key := child.String()
		if p, ok := se.outputs[key]; ok {
			return p.val, p.ok
		}
		if se.visiting["module|"+key] || depth > maxSiblingDepth {
			return cty.NilVal, false
		}
		childCfg := cfg.Children[call.Name]
		if childCfg == nil || childCfg.Module == nil {
			return cty.NilVal, false
		}
		se.visiting["module|"+key] = true
		defer delete(se.visiting, "module|"+key)
		eval, ok := se.evaluator(child, depth+1)
		if !ok {
			se.outputs[key] = siblingProj{}
			return cty.NilVal, false
		}
		vals := make(map[string]cty.Value, len(childCfg.Module.Outputs))
		for name, out := range childCfg.Module.Outputs {
			ident := configs.StaticIdentifier{Module: child.Module(), Subject: "output." + name, DeclRange: out.DeclRange}
			v, d, rec := staticeval.Scoped(se.ctx, eval, out.Expr, ident, instances.RepetitionData{}, nil)
			if rec != nil || d.HasErrors() || v == cty.NilVal {
				vals[name] = cty.DynamicVal
				continue
			}
			vals[name] = v
		}
		obj := cty.ObjectVal(vals)
		se.outputs[key] = siblingProj{val: obj, ok: true}
		return obj, true
	}
}

// restsNote is the words a reason adds for a value that rests on paired
// instances: "" when it rests on none.
func restsNote(rests []string) string {
	if len(rests) == 0 {
		return ""
	}
	return fmt.Sprintf(" (read from paired %s)", joinWords(rests))
}

func joinWords(list []string) string {
	switch len(list) {
	case 0:
		return ""
	case 1:
		return list[0]
	}
	out := ""
	for i, s := range list {
		switch {
		case i == 0:
			out = s
		case i == len(list)-1:
			out += " and " + s
		default:
			out += ", " + s
		}
	}
	return out
}
