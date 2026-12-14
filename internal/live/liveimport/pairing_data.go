// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
)

// PairingDataSource is one data block [PairingDataDemands] asks to have
// read. Its fields are dataread.Demand's, so a caller converts it with
// dataread.Demand(s). liveimport does not import dataread: dataread imports
// internal/live/lint, whose admission-route test imports liveimport, and Go
// refuses that cycle in the test build.
type PairingDataSource struct {
	Module   addrs.Module
	Resource addrs.Resource
	NeededBy string
}

// PairingDataDemands is every data source pairing with a listing of
// inventory asks to have read before it renders ids: each data block, in
// any module, of one of the listing family's own providers, declared with
// no count or for_each. An id is often built from one (a name suffix from
// data.azurerm_client_config's subscription_id) that identity resolution's
// own probe does not demand. Whether each can be read before the plan (its
// arguments known, its provider in the run) is dataread.Analyze's
// classification, as for every other demand.
//
// A data block of any other provider is asked for when an argument a listed
// row is matched on reads it ([matchArgumentReads]): a role assignment's
// principal_id read from another root's state through
// terraform_remote_state is no part of any id, so identity's probe never
// asks for it, and the row cannot be matched without it.
func PairingDataDemands(cfg *configs.Config, inventory string) []PairingDataSource {
	fam, ok := listingFamilyOf(inventory)
	if !ok || cfg == nil {
		return nil
	}
	var out []PairingDataSource
	cfg.DeepEach(func(c *configs.Config) {
		if c.Module == nil {
			return
		}
		matched := matchArgumentReads(c.Module, fam)
		for _, rc := range c.Module.DataResources {
			if rc.Count != nil || rc.ForEach != nil {
				continue
			}
			p := c.Module.ProviderForLocalConfig(rc.ProviderConfigAddr())
			neededBy := fmt.Sprintf("the ids live-import pairs with a listing of %s", fam.listingOf)
			switch {
			case slices.Contains(fam.family.ProviderTypes(), p.Type):
			case matched[rc.Addr().String()] != "":
				neededBy = matched[rc.Addr().String()]
			default:
				continue
			}
			out = append(out, PairingDataSource{
				Module:   c.Path,
				Resource: rc.Addr(),
				NeededBy: neededBy,
			})
		}
	})
	sort.Slice(out, func(i, j int) bool {
		return out[i].Module.String()+out[i].Resource.String() < out[j].Module.String()+out[j].Resource.String()
	})
	return out
}

// matchArgumentReads is every data block of mod that an argument a listed
// row is matched on reads ([listingFamily.propertyJoins]), by its address in
// mod, with what asks for it: directly, through local values, or through
// the block's for_each or count (each.value over a map whose values read
// it). A data block such an argument reads is read before pairing, whatever
// its provider; a reference into another module is that module's own.
func matchArgumentReads(mod *configs.Module, fam listingFamily) map[string]string {
	out := map[string]string{}
	if mod == nil || len(fam.propertyJoins) == 0 {
		return out
	}
	names := make([]string, 0, len(mod.ManagedResources))
	for key := range mod.ManagedResources {
		names = append(names, key)
	}
	sort.Strings(names)
	for _, key := range names {
		rc := mod.ManagedResources[key]
		j, ok := fam.propertyJoins[rc.Type]
		if !ok {
			continue
		}
		schema := &hcl.BodySchema{}
		for _, a := range j.args {
			schema.Attributes = append(schema.Attributes, hcl.AttributeSchema{Name: a.arg})
		}
		content, _, _ := rc.Config.PartialContent(schema)
		if content == nil {
			continue
		}
		for _, a := range j.args {
			attr, ok := content.Attributes[a.arg]
			if !ok {
				continue
			}
			neededBy := fmt.Sprintf("%s's %s, which a listed %s row is matched on", rc.Addr(), a.arg, j.listedType)
			exprs := []hcl.Expression{attr.Expr}
			if rc.ForEach != nil {
				exprs = append(exprs, rc.ForEach)
			}
			if rc.Count != nil {
				exprs = append(exprs, rc.Count)
			}
			seen := map[string]bool{}
			for _, expr := range exprs {
				for _, d := range dataReadsOf(mod, expr, seen) {
					if out[d] == "" {
						out[d] = neededBy
					}
				}
			}
		}
	}
	return out
}

// dataReadsOf is every data block of mod expr refers to, directly or
// through the local values it reads, by address.
func dataReadsOf(mod *configs.Module, expr hcl.Expression, seen map[string]bool) []string {
	if expr == nil {
		return nil
	}
	var out []string
	for _, trav := range expr.Variables() {
		ref, diags := addrs.ParseRef(trav)
		if diags.HasErrors() {
			continue
		}
		switch sub := ref.Subject.(type) {
		case addrs.LocalValue:
			key := "local." + sub.Name
			if seen[key] {
				continue
			}
			seen[key] = true
			if l, ok := mod.Locals[sub.Name]; ok {
				out = append(out, dataReadsOf(mod, l.Expr, seen)...)
			}
		case addrs.Resource:
			if sub.Mode == addrs.DataResourceMode {
				out = append(out, sub.String())
			}
		case addrs.ResourceInstance:
			if sub.Resource.Mode == addrs.DataResourceMode {
				out = append(out, sub.Resource.String())
			}
		}
	}
	return out
}

// unreadNotes is the report's notes on the data reads left unread: one
// opening line with their count, then one line per read left unread on its
// own, with its reason and the reads that follow from it (a read of a
// value an unread read holds), each named once. after maps a read that
// follows from another to that one.
func unreadNotes(unread, after map[string]string) []string {
	if len(unread) == 0 {
		return nil
	}
	// root is the read a dependent follows from, through any chain of
	// dependents, or the read itself.
	root := func(addr string) string {
		seen := map[string]bool{}
		for {
			next, ok := after[addr]
			if !ok || next == "" || seen[addr] {
				return addr
			}
			if _, held := unread[next]; !held {
				return addr
			}
			seen[addr] = true
			addr = next
		}
	}
	followers := map[string][]string{}
	var roots []string
	for addr := range unread {
		if r := root(addr); r != addr {
			followers[r] = append(followers[r], addr)
			continue
		}
		roots = append(roots, addr)
	}
	sort.Strings(roots)
	opening := "Read every data source but one, and the ids built from its values render once it reads."
	if n := len(unread); n > 1 {
		opening = fmt.Sprintf("Read every data source but %s, and the ids built from their values render once they read.", countWord(n))
	}
	notes := []string{opening}
	for _, addr := range roots {
		reason := unread[addr]
		if !strings.Contains(reason, addr) {
			reason = addr + ": " + reason
		}
		reason = strings.ToUpper(reason[:1]) + reason[1:]
		if f := followers[addr]; len(f) > 0 {
			sort.Strings(f)
			follows := "%s follows from it: it reads a value this read holds, and reads once this one does."
			if len(f) > 1 {
				follows = "%s follow from it: they read values this read holds, and read once this one does."
			}
			reason = strings.TrimRight(reason, " \n") + " " + fmt.Sprintf(follows, joinWords(f))
		}
		notes = append(notes, reason)
	}
	return notes
}

// countWord is n in words up to ten, and in digits past it.
func countWord(n int) string {
	words := []string{"none", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"}
	if n >= 0 && n < len(words) {
		return words[n]
	}
	return strconv.Itoa(n)
}
