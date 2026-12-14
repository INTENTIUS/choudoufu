// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/lang/marks"
	"github.com/intentius/choudoufu/internal/providers"
)

// An update from a schema default after import. The import's read leaves
// an attribute the API never returns null in state; the schema default then
// plans it from null to a value, and the provider's plan modifiers mark
// other computed attributes unknown because of it. ignore_changes clears
// none of it, since configuration sets none of those attributes.
//
// The class is told from the plan and the configuration alone, by no type
// or provider name:
//
//   - at least one changed attribute was null before and is planned to a
//     known value, is optional and computed, and configuration leaves it
//     unset, so the value is the provider's default (default_filled);
//   - every other changed attribute is computed, left unset by
//     configuration, and planned wholly unknown (unknown_after).
//
// It is tried only for an update the unread-argument proof leaves writing,
// so every update that proof places keeps its place.
//
// Whether applying such an update changes anything in the cloud (a secret
// the provider marks unknown, rotated or kept) is decided by
// [defaultFillWritesNothing], the one place that verdict lives.

// defaultFillWritesNothing is the verdict on an update of class
// default_fills_null: true would report it under no_value_change_updates
// (the apply calls the provider's update, so it is never under
// quiet_updates), false keeps it under writing_updates, where it needs a
// typed yes.
//
// It is false. The plan shows the provider will send an update, and whether
// that update rotates a secret the provider marks unknown is settled only by
// a run against a real account that applies one and reads the secret back.
// Change it here, and only here, once such a run proves the write changes
// nothing; the tests in default_fill_test.go pin the present verdict and
// must change with it. A plan that would change a live secret is never
// reported as quiet, so an update naming a sensitive attribute stays
// writing unless that run covered the secret.
func defaultFillWritesNothing(views.LiveImportIDsWritingUpdate) bool {
	return false
}

// defaultFillQuiet is w as an update changing no value, for the verdict
// [defaultFillWritesNothing] gives once a run has settled it: every
// attribute of w under the class default_fills_null.
func defaultFillQuiet(w views.LiveImportIDsWritingUpdate) views.LiveImportIDsQuietUpdate {
	q := views.LiveImportIDsQuietUpdate{Address: w.Address, Classes: []string{views.LiveImportUpdateDefaultFillsNull}, Reason: views.LiveImportIDsNoValueChangeReason, AttributeClasses: map[string]string{}}
	for _, a := range w.Attributes {
		q.AttributeClasses[a] = views.LiveImportUpdateDefaultFillsNull
	}
	return q
}

// defaultFillsNull classifies the update of addr from before to after
// (unmarked) with the attributes changed. ok is whether it is of class
// default_fills_null; w then carries the class and its attribute lists.
// markedBefore and markedAfter are the values as the plan marked them, for
// sensitivity.
func defaultFillsNull(root *configs.Config, addr addrs.AbsResourceInstance, schema providers.Schema, markedBefore, markedAfter, before, after cty.Value, changed []string, w views.LiveImportIDsWritingUpdate) (views.LiveImportIDsWritingUpdate, bool) {
	if len(changed) == 0 || schema.Block == nil {
		return w, false
	}
	body := resourceConfigBody(root, addr)
	if body == nil {
		return w, false
	}
	var filled, unknown []string
	for _, name := range changed {
		attr, ok := schema.Block.Attributes[name]
		if !ok || !attr.Computed || attr.Required || configSets(body, name) {
			return w, false
		}
		b, a := before.GetAttr(name), after.GetAttr(name)
		switch {
		case !a.IsKnown():
			unknown = append(unknown, name)
		case attr.Optional && b.IsNull() && !a.IsNull() && a.IsWhollyKnown():
			filled = append(filled, name)
		default:
			return w, false
		}
	}
	if len(filled) == 0 {
		return w, false
	}
	w.Class = views.LiveImportUpdateDefaultFillsNull
	w.DefaultFilled = filled
	w.UnknownAfter = unknown
	w.Sensitive = sensitiveAttrs(schema, markedBefore, markedAfter, changed)
	return w, true
}

// sensitiveAttrs is each of names the schema declares sensitive or the
// plan marks sensitive, before or after, at any depth.
func sensitiveAttrs(schema providers.Schema, before, after cty.Value, names []string) []string {
	var out []string
	for _, name := range names {
		if attr, ok := schema.Block.Attributes[name]; ok && attr.Sensitive {
			out = append(out, name)
			continue
		}
		if markedAt(before, name) || markedAt(after, name) {
			out = append(out, name)
		}
	}
	return out
}

func markedAt(v cty.Value, name string) bool {
	if v == cty.NilVal || v.IsNull() || !v.Type().IsObjectType() || !v.Type().HasAttribute(name) {
		return false
	}
	return marks.Contains(v.GetAttr(name), marks.Sensitive)
}

// resourceConfigBody is the configuration body of addr's resource block,
// or nil when the root declares none.
func resourceConfigBody(root *configs.Config, addr addrs.AbsResourceInstance) hcl.Body {
	if root == nil {
		return nil
	}
	cfg := root.Descendent(addr.Module.Module())
	if cfg == nil || cfg.Module == nil {
		return nil
	}
	rc, ok := cfg.Module.ManagedResources[addr.Resource.Resource.String()]
	if !ok || rc.Config == nil {
		return nil
	}
	return rc.Config
}

// withUnasked is w with Unasked: each of its attributes the configuration
// body of addr sets neither as an argument nor as a block, so the provider
// plans the change and the code asks for none. A body that is not found
// leaves w as it is.
func withUnasked(root *configs.Config, addr addrs.AbsResourceInstance, w views.LiveImportIDsWritingUpdate) views.LiveImportIDsWritingUpdate {
	if len(w.Attributes) == 0 {
		return w
	}
	body := resourceConfigBody(root, addr)
	if body == nil {
		return w
	}
	for _, name := range w.Attributes {
		if !configSets(body, name) && !configSetsBlock(body, name) {
			w.Unasked = append(w.Unasked, name)
		}
	}
	return w
}

// configSetsBlock is whether body writes name as a nested block, literal
// or dynamic. A body that cannot be read answers true.
func configSetsBlock(body hcl.Body, name string) bool {
	content, _, diags := body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
		{Type: name},
		{Type: "dynamic", LabelNames: []string{"type"}},
	}})
	if diags.HasErrors() || content == nil {
		return true
	}
	for _, b := range content.Blocks {
		if b.Type == name || (b.Type == "dynamic" && len(b.Labels) == 1 && b.Labels[0] == name) {
			return true
		}
	}
	return false
}

// configSets is whether body sets the argument name. A body that cannot be
// read answers true, so the update stays an ordinary writing one.
func configSets(body hcl.Body, name string) bool {
	content, _, diags := body.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: name}}})
	if diags.HasErrors() || content == nil {
		return true
	}
	_, set := content.Attributes[name]
	return set
}
