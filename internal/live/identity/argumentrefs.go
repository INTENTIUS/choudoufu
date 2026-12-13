// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package identity

import (
	"context"
	"fmt"

	"github.com/hashicorp/hcl/v2"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/tfdiags"
)

// argumentrefs.go answers, for every declared instance of one resource
// block, which other resource instance each of a few named arguments reads
// (GitHub issue #2444). A route table is related to a subnet by a declared
// association, and an association is usually written with count or for_each:
// `for_each = aws_subnet.this` with `subnet_id = each.value.id`, or
// `aws_route_table.private[each.key].id`, or `aws_subnet.private[count.index].id`.
// Each of those names exactly one instance once the association's own
// instance key is known, and identity resolution already expands blocks and
// follows those references for an identity argument: the expansion
// ([resolver.expansionFor]), each.value over another resource
// ([expansion.eachParent]), an indexed traversal
// ([resolver.resolveIndexedTraversal]) and a module output
// ([resolver.resolveModuleOutput]). This reuses them for arguments that are
// not part of any identity, rather than keeping a second resolver.

// ArgumentRef is what one argument of one declared instance reads.
type ArgumentRef struct {
	// Ref is set when the argument, evaluated in the instance's own
	// count.index/each.key/each.value scope, comes down to exactly one
	// attribute of one declared resource instance, read as it is (no
	// function applied to it).
	Ref *ParentRef

	// Why says, when Ref is nil, why the argument names no one instance.
	Why string
}

// InstanceArgumentRefs is one declared instance of a block and what each
// asked-for argument of it reads.
type InstanceArgumentRefs struct {
	Addr addrs.AbsResourceInstance
	Args map[string]ArgumentRef
}

// ArgumentRefs expands the managed resource block res declared in module
// instance modInst the way identity resolution expands it (a count or
// for_each that is statically known, or a for_each over another resource
// whose own keys are), and reads for each instance which resource instance
// each of args names. why is set, and nothing returned, when the block's
// instances cannot be enumerated from configuration.
//
// Nothing here is guessed: an argument whose expression does not resolve,
// resolves to a value configuration states, or combines more than one value
// gets a Why and no Ref.
func ArgumentRefs(ctx context.Context, root *configs.Config, modInst addrs.ModuleInstance, res addrs.Resource, args []string) ([]InstanceArgumentRefs, string) {
	if root == nil || root.Module == nil || root.Module.StaticEvaluator == nil {
		return nil, "the configuration carries no static evaluator"
	}
	r := newResolver(ctx, root, Context{})
	if !r.enterModuleFor(modInst) {
		return nil, fmt.Sprintf("%s is not part of this configuration's static module tree", modInst)
	}
	rc := r.mod.ResourceByAddr(res)
	if rc == nil {
		return nil, fmt.Sprintf("%s is not declared in this configuration", res.Absolute(modInst))
	}

	mark := len(r.diags)
	exp, ok := r.expansionFor(rc)
	if !ok {
		return nil, firstErrorDetail(r.diags[mark:], fmt.Sprintf("the instances of %s cannot be enumerated from configuration", res.Absolute(modInst)))
	}

	schema := &hcl.BodySchema{}
	for _, name := range args {
		schema.Attributes = append(schema.Attributes, hcl.AttributeSchema{Name: name})
	}
	content, _, hclDiags := rc.Config.PartialContent(schema)

	out := make([]InstanceArgumentRefs, 0, len(exp.keys))
	for _, key := range exp.keys {
		addr := res.Instance(key).Absolute(modInst)
		inst := InstanceArgumentRefs{Addr: addr, Args: make(map[string]ArgumentRef, len(args))}
		for _, name := range args {
			if hclDiags.HasErrors() {
				inst.Args[name] = ArgumentRef{Why: fmt.Sprintf("its %s argument could not be read from configuration", name)}
				continue
			}
			attr, ok := content.Attributes[name]
			if !ok {
				inst.Args[name] = ArgumentRef{Why: fmt.Sprintf("it sets no %s argument", name)}
				continue
			}
			inst.Args[name] = r.argumentRef(modInst, addr, attr, exp.scope(key))
		}
		out = append(out, inst)
	}
	return out, ""
}

// argumentRef resolves one argument of addr in scope. The module is entered
// again first: resolving a reference into another module leaves the
// resolver pointed there.
func (r *resolver) argumentRef(modInst addrs.ModuleInstance, addr addrs.AbsResourceInstance, attr *hcl.Attribute, scope instScope) ArgumentRef {
	if !r.enterModuleFor(modInst) {
		return ArgumentRef{Why: fmt.Sprintf("%s is not part of this configuration's static module tree", modInst)}
	}
	prev := r.curInstanceAddr
	r.curInstanceAddr = addr.String()
	defer func() { r.curInstanceAddr = prev }()

	mark := len(r.diags)
	parts, ok := r.resolveExpr(attr.Expr, scope, r.identifier(addr, attr.Name, attr.Range))
	if !ok {
		return ArgumentRef{Why: firstErrorDetail(r.diags[mark:], fmt.Sprintf("its %s argument could not be resolved from configuration", attr.Name))}
	}
	var ref *ParentRef
	for _, p := range parts {
		if p.Parent == nil && p.Literal == "" {
			continue
		}
		if p.Parent == nil || ref != nil {
			return ArgumentRef{Why: fmt.Sprintf("its %s argument is not one other resource instance's attribute", attr.Name)}
		}
		got := *p.Parent
		ref = &got
	}
	if ref == nil {
		return ArgumentRef{Why: fmt.Sprintf("its %s argument is not one other resource instance's attribute", attr.Name)}
	}
	if len(ref.Transform) != 0 {
		return ArgumentRef{Why: fmt.Sprintf("its %s argument applies a function to %s.%s rather than reading it as it is", attr.Name, ref.Instance, ref.Attr)}
	}
	return ArgumentRef{Ref: ref}
}

// firstErrorDetail is the detail of the first error in diags, or fallback.
func firstErrorDetail(diags tfdiags.Diagnostics, fallback string) string {
	for _, d := range diags {
		if d.Severity() != tfdiags.Error {
			continue
		}
		if detail := d.Description().Detail; detail != "" {
			return detail
		}
		if summary := d.Description().Summary; summary != "" {
			return summary
		}
	}
	return fallback
}
