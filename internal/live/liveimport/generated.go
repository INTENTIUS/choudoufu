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
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/providers"
)

// GeneratedValue is a declared resource the bar's plan creates whose type
// has no remote object behind it: its provider generates or holds the value
// and keeps it nowhere but the state (hashicorp/random, /tls, /time, /null,
// /local and the builtin terraform_data, as live/logical-schemas.json
// measures them). Without the lost state there is nothing to pair it with,
// so the plan makes a new value, and that value flows into whatever reads
// it.
//
// The classification is [recordBackedType]: the same
// [identity.TypeIdentity.RecordBacked] row the record rung and the tags
// ending use for the types that cannot carry a tag, derived by
// tools/row-gen from the provider-level measurement, never a list of type
// names here.
type GeneratedValue struct {
	Address  string
	Type     string
	Provider string
	// Importable is set only when the provider's schema settles it: true
	// when the type declares an identity schema, which is an import the
	// provider accepts. nil means the schema does not say.
	Importable *bool
	Consumers  []GeneratedConsumer
}

// GeneratedConsumer is a declared resource instance whose configuration
// reads a [GeneratedValue], directly, through locals, or through a module
// call's argument, and what the bar's plan proposes for it.
type GeneratedConsumer struct {
	Address string
	// Action is "update", "replace", "create", "destroy" or "none".
	Action string
	// Attributes are the top-level attributes the plan changes: for a
	// replace, the ones that force it when the provider names them.
	Attributes []string
}

// generatedValues lists the plan's generated-value creates and their
// consumers, sorted by address. providers supplies the schemas that decode
// a consumer's change; without one the consumer's action is still listed
// and its attributes are not.
func generatedValues(ctx context.Context, provs Providers, p *plans.Plan, cfg *configs.Config) []GeneratedValue {
	if p == nil || p.Changes == nil || cfg == nil {
		return nil
	}
	var out []GeneratedValue
	schemas := map[string]*providers.GetProviderSchemaResponse{}
	schemaFor := func(rc *plans.ResourceInstanceChangeSrc) *providers.Schema {
		if provs == nil {
			return nil
		}
		key := rc.ProviderAddr.String()
		resp, ok := schemas[key]
		if !ok {
			if prov, err := provs.ConfiguredProvider(ctx, rc.ProviderAddr); err == nil && prov != nil {
				r := prov.GetProviderSchema(ctx)
				if !r.Diagnostics.HasErrors() {
					resp = &r
				}
			}
			schemas[key] = resp
		}
		if resp == nil {
			return nil
		}
		s, ok := resp.ResourceTypes[rc.Addr.Resource.Resource.Type]
		if !ok || s.Block == nil {
			return nil
		}
		return &s
	}

	for _, rc := range p.Changes.Resources {
		if rc == nil || rc.Action != plans.Create || rc.Addr.Resource.Resource.Mode != addrs.ManagedResourceMode {
			continue
		}
		typeName := rc.Addr.Resource.Resource.Type
		if !recordBackedType(typeName) {
			continue
		}
		g := GeneratedValue{
			Address:  rc.Addr.String(),
			Type:     typeName,
			Provider: rc.ProviderAddr.Provider.ForDisplay(),
		}
		if s := schemaFor(rc); s != nil && s.IdentitySchema != nil {
			yes := true
			g.Importable = &yes
		}
		readers := consumersOf(cfg, rc.Addr.ConfigResource())
		for _, c := range p.Changes.Resources {
			if c == nil || c.Addr.Resource.Resource.Mode != addrs.ManagedResourceMode || c.DeposedKey != "" {
				continue
			}
			if c.Addr.Equal(rc.Addr) || !readers[c.Addr.ConfigResource().String()] {
				continue
			}
			g.Consumers = append(g.Consumers, consumerOf(c, schemaFor(c)))
		}
		sort.Slice(g.Consumers, func(i, j int) bool { return g.Consumers[i].Address < g.Consumers[j].Address })
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

// consumerOf is what the plan proposes for one consumer instance.
func consumerOf(c *plans.ResourceInstanceChangeSrc, schema *providers.Schema) GeneratedConsumer {
	out := GeneratedConsumer{Address: c.Addr.String()}
	switch c.Action {
	case plans.Update:
		out.Action = "update"
	case plans.DeleteThenCreate, plans.CreateThenDelete, plans.ForgetThenCreate:
		out.Action = "replace"
	case plans.Create:
		out.Action = "create"
	case plans.Delete, plans.Forget:
		out.Action = "destroy"
	default:
		out.Action = "none"
	}
	if out.Action == "replace" {
		seen := map[string]bool{}
		for _, path := range c.RequiredReplace.List() {
			if len(path) == 0 {
				continue
			}
			if step, ok := path[0].(cty.GetAttrStep); ok && !seen[step.Name] {
				seen[step.Name] = true
				out.Attributes = append(out.Attributes, step.Name)
			}
		}
		if len(out.Attributes) > 0 {
			sort.Strings(out.Attributes)
			return out
		}
	}
	if (out.Action == "update" || out.Action == "replace") && schema != nil {
		if ch, err := c.Decode(schema); err == nil {
			out.Attributes = changedAttributes(ch.Before, ch.After)
		}
	}
	return out
}

// changedAttributes is the top-level attributes whose planned value is
// unknown or differs from the prior one.
func changedAttributes(before, after cty.Value) []string {
	before, _ = before.UnmarkDeep()
	after, _ = after.UnmarkDeep()
	if !after.Type().IsObjectType() || after.IsNull() || !after.IsKnown() {
		return nil
	}
	var out []string
	for name := range after.Type().AttributeTypes() {
		a := after.GetAttr(name)
		if !a.IsWhollyKnown() {
			out = append(out, name)
			continue
		}
		if before.IsNull() || !before.IsKnown() || !before.Type().IsObjectType() || !before.Type().HasAttribute(name) {
			continue
		}
		if !before.GetAttr(name).RawEquals(a) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// consumersOf is every managed resource in cfg whose configuration reads
// target: by name in target's own module, through that module's locals, or
// through a module call's argument into the child module's variable of the
// same name, and on down. Keyed by [addrs.ConfigResource.String].
//
// It reads the configuration's references, not the plan's graph, so a
// resource that only reads a child module's output built from target is not
// listed. That is the one way back up the tree it does not follow.
func consumersOf(cfg *configs.Config, target addrs.ConfigResource) map[string]bool {
	out := map[string]bool{}
	mod := cfg.Descendent(target.Module)
	if mod == nil {
		return out
	}
	walkConsumers(mod, func(ref *addrs.Reference) bool {
		switch s := ref.Subject.(type) {
		case addrs.Resource:
			return s.Equal(target.Resource)
		case addrs.ResourceInstance:
			return s.Resource.Equal(target.Resource)
		}
		return false
	}, out, 0)
	return out
}

// walkConsumers marks, in mod and below, every managed resource whose
// configuration reads a reference reads reports true for.
func walkConsumers(mod *configs.Config, reads func(*addrs.Reference) bool, out map[string]bool, depth int) {
	if mod == nil || mod.Module == nil || depth > 64 {
		return
	}
	m := mod.Module

	// Locals that read the value, to a fixed point.
	tainted := map[string]bool{}
	readsHere := func(ref *addrs.Reference) bool {
		if reads(ref) {
			return true
		}
		if l, ok := ref.Subject.(addrs.LocalValue); ok {
			return tainted[l.Name]
		}
		return false
	}
	for changed := true; changed; {
		changed = false
		for name, l := range m.Locals {
			if !tainted[name] && anyRef(exprRefs(l.Expr), readsHere) {
				tainted[name] = true
				changed = true
			}
		}
	}

	for _, rc := range m.ManagedResources {
		refs := bodyRefs(rc.Config)
		refs = append(refs, exprRefs(rc.Count)...)
		refs = append(refs, exprRefs(rc.ForEach)...)
		if anyRef(refs, readsHere) {
			out[rc.Addr().InModule(mod.Path).String()] = true
		}
	}

	for name, call := range m.ModuleCalls {
		child := mod.Children[name]
		if child == nil {
			continue
		}
		vars := map[string]bool{}
		if attrs, ok := syntaxAttributes(call.Config); ok {
			for argName, attr := range attrs {
				if anyRef(exprRefs(attr.Expr), readsHere) {
					vars[argName] = true
				}
			}
		}
		if len(vars) == 0 {
			continue
		}
		walkConsumers(child, func(ref *addrs.Reference) bool {
			v, ok := ref.Subject.(addrs.InputVariable)
			return ok && vars[v.Name]
		}, out, depth+1)
	}
}

func anyRef(refs []*addrs.Reference, pred func(*addrs.Reference) bool) bool {
	for _, r := range refs {
		if pred(r) {
			return true
		}
	}
	return false
}

func exprRefs(expr hcl.Expression) []*addrs.Reference {
	if expr == nil {
		return nil
	}
	var out []*addrs.Reference
	for _, tr := range expr.Variables() {
		if ref, diags := addrs.ParseRef(tr); !diags.HasErrors() && ref != nil {
			out = append(out, ref)
		}
	}
	return out
}

// bodyRefs is every reference in a native-syntax body, nested blocks
// included. A JSON body yields none.
func bodyRefs(body hcl.Body) []*addrs.Reference {
	sb, ok := body.(*hclsyntax.Body)
	if !ok {
		return nil
	}
	var out []*addrs.Reference
	for _, attr := range sb.Attributes {
		out = append(out, exprRefs(attr.Expr)...)
	}
	for _, block := range sb.Blocks {
		out = append(out, bodyRefs(block.Body)...)
	}
	return out
}

func syntaxAttributes(body hcl.Body) (hclsyntax.Attributes, bool) {
	sb, ok := body.(*hclsyntax.Body)
	if !ok {
		return nil, false
	}
	return sb.Attributes, true
}

// generatedReason is the bar reason's sentence for the generated values, or
// "" when there are none.
func generatedReason(gen []GeneratedValue) string {
	if len(gen) == 0 {
		return ""
	}
	items := make([]string, 0, len(gen))
	for _, g := range gen {
		items = append(items, g.Address+generatedConsumersPhrase(g.Consumers))
	}
	return fmt.Sprintf(" Of the creates, %d hold a generated value that existed only in the lost state, so no pair names them and the plan makes a new one: %s. For each, supply the old value by importing it where the provider allows, accept a new value and what it changes above, or leave the block out for now, as the runbook's comment-out course does.",
		len(gen), strings.Join(items, "; "))
}

func generatedConsumersPhrase(cs []GeneratedConsumer) string {
	if len(cs) == 0 {
		return " (nothing declared reads it)"
	}
	parts := make([]string, 0, len(cs))
	for _, c := range cs {
		p := c.Address + " " + c.Action
		if len(c.Attributes) > 0 {
			p += " (" + strings.Join(c.Attributes, ", ") + ")"
		}
		parts = append(parts, p)
	}
	return " (read by " + strings.Join(parts, ", ") + ")"
}

// generatedView is the generated values as the -ids document prints them.
func generatedView(gen []GeneratedValue) []views.LiveImportIDsGenerated {
	if len(gen) == 0 {
		return nil
	}
	out := make([]views.LiveImportIDsGenerated, 0, len(gen))
	for _, g := range gen {
		v := views.LiveImportIDsGenerated{
			Address:    g.Address,
			Type:       g.Type,
			Provider:   g.Provider,
			Importable: g.Importable,
			Consumers:  []views.LiveImportIDsGeneratedConsumer{},
		}
		for _, c := range g.Consumers {
			attrs := c.Attributes
			if attrs == nil {
				attrs = []string{}
			}
			v.Consumers = append(v.Consumers, views.LiveImportIDsGeneratedConsumer{Address: c.Address, Action: c.Action, Attributes: attrs})
		}
		out = append(out, v)
	}
	return out
}
