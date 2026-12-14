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

	"github.com/zclconf/go-cty/cty"

	"github.com/hashicorp/hcl/v2"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// maxPairingRounds bounds the walk. Each round that changes anything pairs
// or reads at least one more instance, so a root needs at most as many
// rounds as the longest chain of ids built from ids; this is a backstop.
const maxPairingRounds = 64

// walk pairs the root's instances in rounds until a round changes nothing.
//
// A round resolves identity with the data sources read before pairing and
// with every confirmed pair's object as its provider read it, so an id
// built from a parent's attribute, a name built from the caller's account
// and a for_each over another block's instances all render once what they
// read is known. It then matches every instance not yet paired, turns the
// claims into pairs one to one, and reads the new pairs.
//
// It returns the instances' states, every instance it knows, and the
// blocks whose instances are still not known.
func (pg *pairing) walk(ctx context.Context) ([]*pairState, []declaredInstance, []undeterminedBlock) {
	pg.restart = false
	pg.paired = map[string]*pairState{}
	pg.byAddr = map[string]*pairState{}
	pg.managed = map[string]cty.Value{}
	pg.keptReads = map[string]keptRead{}
	if pg.namedReads == nil {
		pg.namedReads = map[string]namedRead{}
	}
	if pg.candidateReads == nil {
		pg.candidateReads = map[string]candidateRead{}
		pg.goneNodes = map[string]bool{}
	}
	pg.uncovered = map[string]views.LiveImportPairingProvider{}

	base, undetermined := expandDeclared(ctx, pg.req.Config)
	var states []*pairState
	all := base
	und := undetermined
	for round := 0; round < maxPairingRounds; round++ {
		pg.resolve(ctx)
		all, und = pg.res.expand(base, undetermined)

		grew := false
		for _, d := range all {
			if _, ok := pg.byAddr[d.Addr.String()]; ok {
				continue
			}
			st := &pairState{d: d, typeName: d.Addr.Resource.Resource.Type}
			states = append(states, st)
			pg.byAddr[d.Addr.String()] = st
			pg.place(st)
			grew = true
		}
		sort.Slice(states, func(i, j int) bool { return states[i].d.Addr.String() < states[j].d.Addr.String() })

		before := len(pg.paired)
		for _, st := range states {
			if st.final || st.settled == "paired" || st.settled == "owned" {
				continue
			}
			st.reset()
			pg.matchOne(st)
			pg.confirmCandidates(st)
		}
		pg.settleClaims(states)
		if pg.restart {
			return states, all, und
		}
		read := pg.readPaired(states)
		if pg.readKeptLines(states) {
			read = true
		}
		if pg.releaseValues(states) {
			read = true
		}
		if !grew && !read && len(pg.paired) == before {
			break
		}
	}
	settleCannotTell(states)
	for _, st := range states {
		if st.settled == "pending" || st.settled == "" {
			st.settled = "unmatched"
		}
	}
	return states, all, und
}

// readKeptLines reads, once a walk, the object each kept line (a hand, log
// or show -json line) names, and hands every one its provider found to the
// next round's identity resolution, as a confirmed listing pair's read is:
// a child whose id is built from a hand-paired parent's attributes renders
// from it. It reports whether it read anything new.
func (pg *pairing) readKeptLines(states []*pairState) bool {
	if pg.req.Live == nil {
		return false
	}
	changed := false
	for _, st := range states {
		key := st.d.Addr.String()
		if _, ok := pg.kept[key]; !ok {
			continue
		}
		if _, done := pg.managed[key]; done {
			continue
		}
		if pg.keptConfirmed(st.d.Addr) {
			pg.managed[key] = pg.keptReads[key].live
			changed = true
		}
	}
	return changed
}

// reset clears what a round decided about st, before it is matched again.
func (st *pairState) reset() {
	st.settled, st.reason, st.on, st.id = "", "", "", ""
	st.node, st.candidates, st.formula = nil, nil, nil
	st.needsRead = false
	st.tagsOnly = nil
	st.rests = nil
	st.stateFrom = ""
	st.tellKinds, st.tellWhy = nil, ""
	st.candidateID = nil
}

// resolve resolves the root's identities with what this walk has read
// ([rootResolver.resolve]).
func (pg *pairing) resolve(ctx context.Context) {
	pg.res.resolve(ctx, pg.managed)
}

// resolution is addr's resolution ([rootResolver.resolution]).
func (pg *pairing) resolution(addr addrs.AbsResourceInstance) (identity.Resolution, bool) {
	return pg.res.resolution(addr)
}

// readPaired reads every pair not read yet through its provider: an import
// by its id and a read, as -ids does. A read that finds no object, or an
// object another owner's markers name, undoes the pair; a pair no listed
// object is behind stands only when its read succeeds. It reports whether
// anything changed.
func (pg *pairing) readPaired(states []*pairState) bool {
	if pg.req.Live == nil {
		return false
	}
	changed := false
	for _, st := range states {
		if st.settled != "paired" || st.read {
			continue
		}
		st.read = true
		schema, ok := pg.req.Schemas[st.typeName]
		if !ok || schema.Block == nil {
			if st.needsRead {
				pg.unpair(st, fmt.Sprintf("%s's id %q is rendered from configuration, and no provider schema for %s was loaded to read it with. Pair it from a log or by hand.", st.d.Addr, st.id, st.typeName))
				changed = true
			}
			continue
		}
		provider, err := pg.req.Live.ConfiguredProvider(pg.ctx, st.provider.Addr)
		if err != nil {
			if st.needsRead {
				pg.unpair(st, fmt.Sprintf("%s's id %q could not be read to confirm it: its provider configuration %s could not be configured: %s", st.d.Addr, st.id, st.provider.Name, err))
				changed = true
			}
			continue
		}
		got, read := pg.candidateReadOf(st)
		var why string
		var gone, noImport bool
		if !read {
			// A candidate's read found this object already when the
			// block's other candidates were dropped; any other pair is
			// read here.
			pg.objectReads++
			got, why, gone, noImport = importRead(pg.ctx, provider, schema, st.typeName, st.id)
		}
		switch {
		case noImport:
			// Whatever made the pair, a type its provider takes no
			// import of cannot be adopted by one.
			pg.unpair(st, why)
			changed = true
			continue
		case gone:
			pg.unpair(st, fmt.Sprintf("The provider's read of %s by id %q (%s) found no object. Pair it from a log or by hand.", st.typeName, st.id, st.on))
			changed = true
			continue
		case why != "":
			if st.needsRead {
				pg.unpair(st, fmt.Sprintf("%s's id %q (%s) could not be confirmed: %s Pair it from a log or by hand.", st.d.Addr, st.id, st.on, why))
				changed = true
			}
			continue
		}
		if w := liveForeignOwner(st.provider.Addr, schema, got.live, pg.req.Estate, st.d.Addr); w != "" {
			pg.unpair(st, fmt.Sprintf("The object %s's id %q names is in the way: %s It is never paired.", st.d.Addr, st.id, w))
			changed = true
			continue
		}
		st.confirmed = true
		pg.managed[st.d.Addr.String()] = got.live
		changed = true
	}
	return changed
}

// unpair undoes st's pair for good, with reason.
func (pg *pairing) unpair(st *pairState, reason string) {
	delete(pg.paired, st.objectKey())
	delete(pg.managed, st.d.Addr.String())
	st.settled, st.final, st.reason = "unmatched", true, reason
	if st.node != nil {
		st.candidates = []*adoption.Node{st.node}
	}
}

// overBlockInstances expands the undetermined blocks whose for_each is
// another block's instances, written out (for_each = aws_sns_topic.this):
// such a block has exactly the keys that block has, which is configuration
// and needs no read. It returns the instances and the blocks still
// undetermined.
func overBlockInstances(root *configs.Config, known []declaredInstance, undetermined []undeterminedBlock) ([]declaredInstance, []undeterminedBlock) {
	keysOf := map[string][]addrs.InstanceKey{}
	have := map[string]bool{}
	for _, d := range known {
		block := d.Addr.ContainingResource().String()
		keysOf[block] = append(keysOf[block], d.Addr.Resource.Key)
		have[d.Addr.String()] = true
	}
	var out []declaredInstance
	var still []undeterminedBlock
	for _, u := range undetermined {
		var got []declaredInstance
		for _, mod := range staticModuleInstances(root) {
			cfg := root.Descendent(mod.Module())
			if cfg == nil || cfg.Module == nil {
				continue
			}
			for _, rc := range cfg.Module.ManagedResources {
				if rc.ForEach == nil || rc.Addr().Absolute(mod).String() != u.Address {
					continue
				}
				trav, diags := hcl.AbsTraversalForExpr(rc.ForEach)
				if diags.HasErrors() {
					continue
				}
				ref, rd := addrs.ParseRef(trav)
				if rd.HasErrors() || len(ref.Remaining) != 0 {
					continue
				}
				over, ok := ref.Subject.(addrs.Resource)
				if !ok || over.Mode != addrs.ManagedResourceMode {
					continue
				}
				for _, k := range keysOf[over.Absolute(mod).String()] {
					if _, ok := k.(addrs.StringKey); !ok {
						continue
					}
					addr := rc.Addr().Instance(k).Absolute(mod)
					if have[addr.String()] {
						continue
					}
					have[addr.String()] = true
					got = append(got, declaredInstance{Addr: addr, Module: cfg, Resource: rc})
				}
			}
		}
		if len(got) == 0 {
			still = append(still, u)
			continue
		}
		out = append(out, got...)
	}
	return out, still
}

// staticModuleInstances is the root and every module instance reached
// through calls with no count or for_each.
func staticModuleInstances(root *configs.Config) []addrs.ModuleInstance {
	out := []addrs.ModuleInstance{addrs.RootModuleInstance}
	var walk func(cfg *configs.Config, at addrs.ModuleInstance)
	walk = func(cfg *configs.Config, at addrs.ModuleInstance) {
		names := make([]string, 0, len(cfg.Children))
		for name := range cfg.Children {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			child := cfg.Children[name]
			mc := cfg.Module.ModuleCalls[name]
			if child == nil || child.Module == nil || mc == nil || mc.Count != nil || mc.ForEach != nil {
				continue
			}
			inst := at.Child(name, addrs.NoKey)
			out = append(out, inst)
			walk(child, inst)
		}
	}
	if root != nil && root.Module != nil {
		walk(root, addrs.RootModuleInstance)
	}
	return out
}

// releaseValues gives identity resolution, for every paired release no read
// has answered, the object its pair stands for: the release's name and
// namespace, which are its import id's own two parts, and nothing else known.
// A block whose id reads the release's namespace or name then renders from
// configuration and the paired release, and one that reads anything else
// still does not. It reports whether it added any.
func (pg *pairing) releaseValues(states []*pairState) bool {
	if pg.fam.release == nil {
		return false
	}
	rule := pg.fam.release
	added := false
	for _, st := range states {
		if !st.release || st.settled != "paired" {
			continue
		}
		key := st.d.Addr.String()
		if _, ok := pg.managed[key]; ok {
			continue
		}
		ns, name, ok := strings.Cut(st.id, "/")
		if !ok {
			continue
		}
		known := map[string]cty.Value{rule.nameArg: cty.StringVal(name), rule.namespaceArg: cty.StringVal(ns)}
		vals := map[string]cty.Value{}
		if schema, ok := pg.req.Schemas[st.typeName]; ok && schema.Block != nil {
			for an, a := range schema.Block.Attributes {
				vals[an] = cty.UnknownVal(a.ImpliedType())
			}
			for bn, b := range schema.Block.BlockTypes {
				vals[bn] = cty.UnknownVal(b.ImpliedType())
			}
		}
		for an, v := range known {
			vals[an] = v
		}
		pg.managed[key] = cty.ObjectVal(vals)
		added = true
	}
	return added
}
