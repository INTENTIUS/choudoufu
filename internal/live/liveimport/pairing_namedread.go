// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/internal/providers"
)

// namedRead is one read of a same-named data source: the id it answered,
// or why it answered none. Nothing else of the object read is kept: the
// data source of a secret returns its value, and a value is never part of
// a pair, a report or a log line.
type namedRead struct {
	id, why string
}

// byNamedRead pairs st, a type no listing holds and whose id the server
// mints ([listingFamily.readByName]), on the id its provider's data source
// of the same name answers when read with the block's own values for that
// data source's required arguments (a Key Vault secret's name and its
// vault's id, the vault paired). The id is then confirmed as every unlisted
// pair is, by the provider's import and read of it. It reports whether it
// settled st: false leaves st to the reasons the walk gives otherwise.
func (pg *pairing) byNamedRead(st *pairState) bool {
	if pg.req.Live == nil {
		return false
	}
	inst, why := staticeval.ForInstance(pg.ctx, pg.req.Config, st.d.Addr)
	if inst.Resource == nil || why != "" {
		return false
	}
	provider, err := pg.req.Live.ConfiguredProvider(pg.ctx, st.provider.Addr)
	if err != nil {
		return false
	}
	resp := provider.GetProviderSchema(pg.ctx)
	ds, ok := resp.DataSources[st.typeName]
	if !ok || ds.Block == nil || len(ds.Block.BlockTypes) > 0 && requiredBlocks(ds) {
		return false
	}
	var names []string
	for name, a := range ds.Block.Attributes {
		if a.Required {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return false
	}
	sort.Strings(names)

	vals := map[string]string{}
	for _, name := range names {
		v, why, waits := pg.blockArg(st, inst, name)
		switch {
		case waits != "":
			st.settled = "pending"
			st.reason = fmt.Sprintf("Its id is the one its provider's %s data source answers for its %s, and its %s reads %s, which is not paired.", st.typeName, joinWords(names), name, waits)
			return true
		case why != "":
			st.settled = "unmatched"
			st.reason = fmt.Sprintf("Its id is the one its provider's %s data source answers for its %s, and %s. Pair it from a log or by hand.", st.typeName, joinWords(names), why)
			return true
		}
		vals[name] = v
	}

	key := st.typeName
	for _, name := range names {
		key += "\x00" + name + "=" + vals[name]
	}
	r, done := pg.namedReads[key]
	if !done {
		r = readByName(pg, provider, ds, st.typeName, vals)
		pg.namedReads[key] = r
	}
	if r.id == "" {
		st.settled = "unmatched"
		st.reason = fmt.Sprintf("Its id is the one its provider's %s data source answers for its %s, and that read answered none: %s Pair it from a log or by hand.", st.typeName, joinWords(names), r.why)
		return true
	}
	if other := pg.alsoRenders(st, r.id); other != "" {
		st.settled = "ambiguous"
		st.reason = fmt.Sprintf("%s renders the id %q too, and no listed row tells the two apart, so neither pairs on it. Keep the right one's line.", other, r.id)
		return true
	}
	said := make([]string, 0, len(names))
	for _, name := range names {
		note := restsNote(st.rests[name])
		if parent, ok := pg.argParent(st, inst, name); ok && note == "" {
			note = restsNote([]string{parent})
		}
		said = append(said, name+note)
	}
	pg.claimUnlisted(st, r.id, fmt.Sprintf("id its provider's %s data source answered for its %s; the listing returns no row of its type, so the provider's read of that id confirms it", st.typeName, strings.Join(said, " and ")))
	return true
}

// argParent is the paired block st's argument name refers to, when it is
// one reference to one.
func (pg *pairing) argParent(st *pairState, inst staticeval.Instance, name string) (string, bool) {
	content, _, diags := inst.Resource.Config.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: name}}})
	if diags.HasErrors() {
		return "", false
	}
	attr, ok := content.Attributes[name]
	if !ok {
		return "", false
	}
	parent, ok := pg.managedReferenceIn(st, inst, attr.Expr)
	if !ok {
		return "", false
	}
	ps, held := pg.byAddr[parent]
	return parent, held && ps.settled == "paired"
}

// requiredBlocks is whether ds has a nested block a read must set.
func requiredBlocks(ds providers.Schema) bool {
	for _, b := range ds.Block.BlockTypes {
		if b.MinItems > 0 {
			return true
		}
	}
	return false
}

// readByName reads data source typeName with vals for its required
// arguments and every other argument unset, and keeps the id it answers.
// The rest of the object read is dropped here.
func readByName(pg *pairing, provider providers.Interface, ds providers.Schema, typeName string, vals map[string]string) namedRead {
	empty, _ := ds.Block.EmptyValue().UnmarkDeep()
	attrs := empty.AsValueMap()
	if attrs == nil {
		attrs = map[string]cty.Value{}
	}
	for name, v := range vals {
		a := ds.Block.Attributes[name]
		cv, err := convert.Convert(cty.StringVal(v), a.Type)
		if err != nil {
			return namedRead{why: fmt.Sprintf("its %s is not a %s.", name, a.Type.FriendlyName())}
		}
		attrs[name] = cv
	}
	cfg := cty.ObjectVal(attrs)
	got := provider.ReadDataSource(pg.ctx, providers.ReadDataSourceRequest{
		TypeName: typeName,
		Config:   cfg,
	})
	if got.Diagnostics.HasErrors() {
		return namedRead{why: fmt.Sprintf("the provider said: %s.", strings.TrimRight(got.Diagnostics.Err().Error(), "."))}
	}
	state, _ := got.State.UnmarkDeep()
	if state == cty.NilVal || state.IsNull() || !state.Type().IsObjectType() || !state.Type().HasAttribute("id") {
		return namedRead{why: "the read returned no object."}
	}
	id, _ := state.GetAttr("id").UnmarkDeep()
	if id.IsNull() || !id.IsKnown() || id.Type() != cty.String || id.AsString() == "" {
		return namedRead{why: "the object read carries no id."}
	}
	return namedRead{id: id.AsString()}
}
