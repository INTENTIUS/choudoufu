// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"strings"

	"github.com/zclconf/go-cty/cty"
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
