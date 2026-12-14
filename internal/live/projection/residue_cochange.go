// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package projection

import (
	"context"
	"fmt"
	"sort"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/strict"
	"github.com/intentius/choudoufu/internal/providers"
)

// A marker write (live-import -approve) may carry a co-change: a single
// value the provider keeps only in its own state, which the import read
// left null and the write's plan filled from a default. The write is
// allowed because internal/live/cochange proves, with a read of its own,
// that the provider hands the planned value back from the prior and never
// from the cloud. After the write the provider's new state holds that
// value, and under an estate with a record store nothing else does: the
// next plan imports the object again, reads the argument as null, and
// proposes the same in-place update until an apply's write-back records
// it.
//
// [RecordCoChangeResidue] records it at the write instead. The proof the
// write already made is the residue classification's own two reads in
// another order: the object as imported (read A, with only the identity
// to go on) lacked the value, and a read with the planned value in the
// prior (read B) echoed it. So nothing is read again here, and the set
// recorded is exactly the proven set, filtered by the same candidate rule
// [classifyResidue] applies ([residueCandidates]) and the same ambient
// guard ([isAmbientEcho]). A sensitive attribute never reaches here: the
// proof refuses it, and this file refuses it again.

// RecordCoChangeResidue adds to addr's residue record each attribute in
// names, valued as written holds it, where written is the state the
// provider returned for a successful marker write and names the
// co-changes [cochange.SettleProven] accepted for it whose written value
// is the planned one. Attributes already recorded are kept; one already
// recorded at the same value is not written again. recorded names what
// was added, sorted; nil with a nil error means there was nothing new.
//
// The caller turns a non-nil error into a warning, as for
// [RecordResidueForInstance]: the marker is written either way, and the
// cost of a missing record is one visible update on the next plan.
func RecordCoChangeResidue(ctx context.Context, store *RecordStore, addr addrs.AbsResourceInstance, provider addrs.AbsProviderConfig, schema providers.Schema, written cty.Value, names []string, secrets strict.Secrets, identityObj cty.Value) (recorded []string, err error) {
	attrs := coChangeResidue(schema, written, names, secrets, identityObj)
	if store == nil || len(attrs) == 0 {
		return nil, nil
	}
	existing, version, _, _, err := store.GetResidueFresh(ctx, addr)
	if err != nil {
		return nil, fmt.Errorf("reading the existing residue record for %s before writing: %w", addr, err)
	}
	for name, v := range attrs {
		if old, ok := existing[name]; ok && old.RawEquals(v) {
			delete(attrs, name)
		}
	}
	if len(attrs) == 0 {
		return nil, nil
	}
	rf, err := encodeResidueFields(attrs)
	if err != nil {
		return nil, fmt.Errorf("encoding residue for %s: %w", addr, err)
	}
	if _, err := store.mergeEnvelope(ctx, addr, version, func(env *recordEnvelope) {
		if env.Residue == nil {
			env.Residue = &residueFields{}
		}
		merged := make(map[string]residueAttrValue, len(env.Residue.Attributes)+len(rf.Attributes))
		for k, v := range env.Residue.Attributes {
			merged[k] = v
		}
		for k, v := range rf.Attributes {
			merged[k] = v
		}
		env.Residue.Attributes = merged
		if env.Provider == "" {
			env.Provider = providerString(provider)
		}
	}); err != nil {
		return nil, fmt.Errorf("recording residue for %s: %w", addr, err)
	}
	for name := range attrs {
		recorded = append(recorded, name)
	}
	sort.Strings(recorded)
	return recorded, nil
}

// coChangeResidue is the part of names [RecordCoChangeResidue] may record,
// with its values from written: a top-level attribute the residue
// classification would consider ([residueCandidates]), that the schema
// does not mark sensitive or write-only, whose written value is a single
// known, unmarked, non-null value and is not the run's ambient account or
// region.
func coChangeResidue(schema providers.Schema, written cty.Value, names []string, secrets strict.Secrets, identityObj cty.Value) map[string]cty.Value {
	if schema.Block == nil || len(names) == 0 || written == cty.NilVal || written.IsNull() || !written.Type().IsObjectType() {
		return nil
	}
	candidate := map[string]bool{}
	for _, name := range residueCandidates(schema, written, secrets) {
		candidate[name] = true
	}
	ambient := ambientIdentityValues(schema, identityObj)
	out := map[string]cty.Value{}
	for _, name := range names {
		if !candidate[name] || !coChangeAttr(schema.Block.Attributes[name]) {
			continue
		}
		v := written.GetAttr(name)
		if v.IsNull() || !v.IsWhollyKnown() || v.ContainsMarked() || !v.Type().IsPrimitiveType() || isAmbientEcho(v, ambient) {
			continue
		}
		out[name] = v
	}
	return out
}

// coChangeAttr is whether attr is a kind [RecordCoChangeResidue] records:
// a flat, non-sensitive, non-write-only attribute of a primitive type.
func coChangeAttr(attr *configschema.Attribute) bool {
	return attr != nil && !attr.Sensitive && !attr.WriteOnly && attr.NestedType == nil && attr.Type.IsPrimitiveType()
}

// keepCoChangeResidue is what [RecordResidueForInstance] carries over from
// the residue record it replaces: each attribute [RecordCoChangeResidue]
// could have written (a flat, non-sensitive primitive) that the new
// classification does not cover and that applied holds as null. A null
// there is the import read knowing nothing of the argument, which is the
// shape a co-change fills; dropping the recorded value would bring back
// the update the marker write settled, on an estate run through
// live-import again after it was stamped.
func keepCoChangeResidue(old, next *residueFields, block *configschema.Block, applied cty.Value) {
	if old == nil || next == nil || block == nil || len(old.Attributes) == 0 || !applied.Type().IsObjectType() {
		return
	}
	for name, raw := range old.Attributes {
		if _, ok := next.Attributes[name]; ok || isResiduePathKey(name) || !coChangeAttr(block.Attributes[name]) {
			continue
		}
		if !applied.Type().HasAttribute(name) || !applied.GetAttr(name).IsNull() {
			continue
		}
		if next.Attributes == nil {
			next.Attributes = map[string]residueAttrValue{}
		}
		next.Attributes[name] = raw
	}
}
