// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/internal/providers"
	pkgidentity "github.com/intentius/choudoufu/pkg/identity"
)

// Two spellings of one import id. A provider may import an object by more
// than one form of its id (an event rule on the default bus by
// "default/name" and by "name") and keep in state the form it was given.
// The identity table composes one form; a pairs file may hold the other.
//
// -ids accepts a pair whose id differs from the composed one when both
// forms import and read back the same object ([sameObjectByID]): one more
// provider read, and the identity rows are untouched.
//
// -imports-out then writes the form a create would have left in state. No
// schema says which form that is, so the rule is read from the object
// itself ([preferredImportID]): when the pair's id is not the value of any
// of the object's own attributes, a shorter form that is (the rule's
// name), imports, reads the same object and stays the read's id is the
// one written. A provider that rewrites the id on read (the read's id
// differs from the import id) keeps no form in state, and nothing is
// tried.

// sameObjectByID reports whether importing id through h's provider reads
// the object h already holds.
func sameObjectByID(ctx context.Context, h *held, id string) bool {
	if h == nil || h.provider == nil || id == "" {
		return false
	}
	obj, why, gone := importAndRead(ctx, h.provider, h.schema, h.addr.Resource.Resource.Type, id)
	if why != "" || gone {
		return false
	}
	return sameLiveObject(h.obj.live, obj.live)
}

// sameLiveObject reports whether two reads name one object: the same arn
// when both carry one, else every attribute but id equal.
func sameLiveObject(a, b cty.Value) bool {
	if a == cty.NilVal || b == cty.NilVal || a.IsNull() || b.IsNull() || !a.Type().IsObjectType() || !b.Type().IsObjectType() {
		return false
	}
	if x, ok := knownStringAttr(a, "arn"); ok {
		if y, ok := knownStringAttr(b, "arn"); ok {
			return x == y
		}
	}
	if !a.Type().Equals(b.Type()) {
		return false
	}
	for name := range a.Type().AttributeTypes() {
		if name == "id" {
			continue
		}
		if !a.GetAttr(name).RawEquals(b.GetAttr(name)) {
			return false
		}
	}
	return true
}

// knownStringAttr is obj's attribute name when it is a known, non-empty string.
func knownStringAttr(obj cty.Value, name string) (string, bool) {
	if !obj.Type().HasAttribute(name) {
		return "", false
	}
	v, _ := obj.GetAttr(name).Unmark()
	if v.IsNull() || !v.IsKnown() || v.Type() != cty.String || v.AsString() == "" {
		return "", false
	}
	return v.AsString(), true
}

// ownValues is every top-level string attribute value of obj but its id.
func ownValues(obj cty.Value) map[string]bool {
	out := map[string]bool{}
	if obj == cty.NilVal || obj.IsNull() || !obj.Type().IsObjectType() {
		return out
	}
	for name := range obj.Type().AttributeTypes() {
		if name == "id" {
			continue
		}
		if s, ok := knownStringAttr(obj, name); ok {
			out[s] = true
		}
	}
	return out
}

// preferredImportID is the form of h's id that -imports-out writes in
// place of pairID, or "" to keep pairID. Each shorter form is pairID with
// its leading "/" segments dropped; the first one that is one of the
// object's own attribute values is read, and kept when it reads the same
// object and stays the read's id.
func preferredImportID(ctx context.Context, h *held, pairID string) string {
	typeName := h.addr.Resource.Resource.Type
	if liveIDFrom(typeName, h.obj.live) != pairID || strings.HasPrefix(pairID, "arn:") {
		return ""
	}
	own := ownValues(h.obj.live)
	if own[pairID] {
		return ""
	}
	for cur := pairID; ; {
		i := strings.Index(cur, "/")
		if i < 0 || i == len(cur)-1 {
			return ""
		}
		cur = cur[i+1:]
		if !own[cur] {
			continue
		}
		obj, why, gone := importAndRead(ctx, h.provider, h.schema, typeName, cur)
		if why != "" || gone || !sameLiveObject(h.obj.live, obj.live) || liveIDFrom(typeName, obj.live) != cur {
			return ""
		}
		return cur
	}
}

// renderedAttrValues splits rendered, an import id configuration rendered
// for typeName, back into the attribute each component of the type's own
// import grammar read: the literal text between components says where
// each value ends. It answers only when every split is unambiguous (each
// literal found once in what is left) and every value is a whole
// argument; a cloud value or a segment of one is consumed and not named.
func renderedAttrValues(typeName string, schema providers.Schema, rendered string) (map[string]string, bool) {
	ti, ok := identity.LookupType(typeName)
	if !ok {
		ti, ok = identity.SynthesizeTypeIdentity(typeName, map[string]providers.Schema{typeName: schema}, nil)
	}
	if !ok || len(ti.Components) == 0 {
		return nil, false
	}
	comps := ti.Components
	rest := rendered
	values := map[string]string{}
	for i, c := range comps {
		if len(c.Attrs) == 0 && c.Cloud == "" {
			if !strings.HasPrefix(rest, c.Literal) {
				return nil, false
			}
			rest = rest[len(c.Literal):]
			continue
		}
		if c.OmitIfAbsent || c.Block != "" || len(c.Path) > 0 {
			return nil, false
		}
		if c.Literal != "" {
			if !strings.HasPrefix(rest, c.Literal) {
				return nil, false
			}
			rest = rest[len(c.Literal):]
		}
		// The value runs to the next component's literal, or to the end.
		end := len(rest)
		if i+1 < len(comps) {
			next := comps[i+1].Literal
			if next == "" || strings.Count(rest, next) != 1 {
				return nil, false
			}
			end = strings.Index(rest, next)
		}
		v := rest[:end]
		rest = rest[end:]
		if v == "" {
			return nil, false
		}
		if c.Cloud != "" || c.URLEscape != "" || c.ARMSegmentIndex != 0 || c.ARMTypeSegment || len(c.Attrs) != 1 {
			continue
		}
		values[c.Attrs[0]] = v
	}
	if rest != "" || len(values) == 0 {
		return nil, false
	}
	return values, true
}

// identityValuesOnLive reports whether the object a pair read is the one
// the configuration's identity values name: every value is an attribute of
// the object read with that value, and every value is spelled in the
// pair's id or the id the object reads. It names the attributes compared.
func identityValuesOnLive(values map[string]string, live cty.Value, pairID, liveID string) ([]string, bool) {
	if len(values) == 0 || live == cty.NilVal || live.IsNull() || !live.Type().IsObjectType() {
		return nil, false
	}
	names := make([]string, 0, len(values))
	for name, want := range values {
		got, ok := knownStringAttr(live, name)
		if !ok || got != want {
			return nil, false
		}
		if !strings.Contains(pairID, want) && !strings.Contains(liveID, want) {
			return nil, false
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, true
}

// assetImportForm is the import id h's type takes in its provider's import
// form, where the type has a Cloud Asset row whose form names more than the
// identity does ([pkgidentity.GoogleAssetImportForm]): a project service's
// "<project>/<service>", whose identity is the service with the project as
// its scope. Each part is the identity's value of that name, else the
// block's own argument, else the argument of that name its provider
// configuration block sets, the project a block leaves to its provider.
// False when a part has no value that evaluates, so such a block is
// compared by its identity alone.
func assetImportForm(ctx context.Context, h *held, res identity.Resolution) (string, bool) {
	typeName := h.addr.Resource.Resource.Type
	names, ok := pkgidentity.GoogleAssetImportNames(typeName)
	inst := h.decl.Instance
	if !ok || h.decl.Module == nil || inst.Resource == nil || inst.Module == nil || inst.Resource.Config == nil {
		return "", false
	}
	values := map[string]string{}
	for _, name := range names {
		if v := res.IdentityValues[name]; v != "" {
			values[name] = v
			continue
		}
		content, _, diags := inst.Resource.Config.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: name}}})
		if diags.HasErrors() {
			return "", false
		}
		if _, set := content.Attributes[name]; set {
			v, why := staticeval.ArgumentScoped(ctx, inst.Module, inst.Resource, name, inst.Rep)
			if why != "" {
				return "", false
			}
			values[name] = v
			continue
		}
		v, ok := providerStringArgument(ctx, h.decl.Module.Root, h.providerAddr, name)
		if !ok {
			return "", false
		}
		values[name] = v
	}
	return pkgidentity.GoogleAssetImportForm(typeName, values)
}

// providerStringArgument is the argument name of the provider block at
// addr, evaluated in its module to one known string; false when the block
// or the argument is not there or does not evaluate.
func providerStringArgument(ctx context.Context, root *configs.Config, addr addrs.AbsProviderConfig, name string) (string, bool) {
	if root == nil {
		return "", false
	}
	cfg := root.Descendent(addr.Module)
	if cfg == nil || cfg.Module == nil || cfg.Module.StaticEvaluator == nil {
		return "", false
	}
	key := addr.Provider.Type
	if addr.Alias != "" {
		key += "." + addr.Alias
	}
	pc, ok := cfg.Module.ProviderConfigs[key]
	if !ok || pc.Config == nil || pc.ForEach != nil {
		return "", false
	}
	content, _, diags := pc.Config.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: name}}})
	if diags.HasErrors() {
		return "", false
	}
	attr, ok := content.Attributes[name]
	if !ok {
		return "", false
	}
	val, ok := staticeval.EvaluateOK(ctx, cfg.Module.StaticEvaluator.Pure(), attr.Expr, "provider."+key+"."+name)
	if !ok || val.IsMarked() || val.IsNull() || !val.IsWhollyKnown() || val.Type() != cty.String || val.AsString() == "" {
		return "", false
	}
	return val.AsString(), true
}
