// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"fmt"
	"strings"

	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// propertyJoin is a type whose import id never renders from configuration
// (the cloud names its objects) and that the family's id join cannot map:
// the listed type its objects are rows of, and the arguments a block is
// matched with one row on.
type propertyJoin struct {
	listedType string
	args       []propertyArg
}

// propertyArg is one argument compared with a row's property: required
// arguments must be known and must match; an optional one breaks ties when
// the block sets it.
type propertyArg struct {
	arg, property string
	// compare is "id" (as the family's ids compare), "fold" (without case)
	// or "tail" (the last path segment, without case: a role definition id
	// the configuration spells under its subscription and the row without).
	compare  string
	optional bool
}

// azurePropertyJoins: an assignment is a row of Resource Graph's
// authorization table, and azurerm parses its id with a hand parser, so
// live/azurerm-ids.json maps it to no ARM type. Its name is a GUID azurerm
// generates, so the block is matched on what it states: the scope, the
// principal, and the role definition when it names one by id.
var azurePropertyJoins = map[string]propertyJoin{
	"azurerm_role_assignment": {
		listedType: "microsoft.authorization/roleassignments",
		args: []propertyArg{
			{arg: "scope", property: "properties.scope", compare: "id"},
			{arg: "principal_id", property: "properties.principalId", compare: "fold"},
			{arg: "role_definition_id", property: "properties.roleDefinitionId", compare: "tail", optional: true},
		},
	},
}

// byProperties settles st with the rows of its listed type whose
// properties equal what its arguments state: one row pairs, none leaves it
// unmatched, and more than one is asked, never guessed.
func (pg *pairing) byProperties(st *pairState, nodes []*adoption.Node, j propertyJoin) {
	inst, why := staticeval.ForInstance(pg.ctx, pg.req.Config, st.d.Addr)
	if inst.Resource == nil || why != "" {
		st.settled = "unmatched"
		st.reason = fmt.Sprintf("Its arguments could not be read (%s). Pair it from a log or by hand.", why)
		return
	}
	var used, unset []string
	vals := map[string]string{}
	for _, a := range j.args {
		v, why, waits := pg.blockArg(st, inst, a.arg)
		switch {
		case waits != "" && a.optional && pg.settledUnpaired(waits):
			// An optional argument that reads a block this walk leaves
			// unpaired tells no rows apart; it is left unset.
			unset = append(unset, a.arg)
		case waits != "":
			st.settled = "pending"
			st.reason = fmt.Sprintf("Its %s reads %s, which is not paired, so no %s row can be matched with it.", a.arg, waits, j.listedType)
			return
		case why != "" && a.optional:
			unset = append(unset, a.arg)
		case why != "":
			st.settled = "unmatched"
			st.reason = fmt.Sprintf("A %s row is matched on its %s, and %s. Pair it from a log or by hand.", j.listedType, a.arg, why)
			return
		default:
			vals[a.arg] = v
			used = append(used, a.arg)
		}
	}
	var matches []*adoption.Node
	for _, n := range nodes {
		same := true
		for _, a := range j.args {
			want, ok := vals[a.arg]
			if !ok {
				continue
			}
			got, ok := nodeProperty(n, a.property)
			if !ok || !pg.sameProperty(a.compare, got, want) {
				same = false
				break
			}
		}
		if same {
			matches = append(matches, n)
		}
	}
	on := "its " + strings.Join(used, " and ")
	if len(matches) > 1 && len(unset) > 0 {
		st.settled = "ambiguous"
		st.candidates = matches
		st.reason = fmt.Sprintf("%d listed %s rows match %s, and its %s, which would tell them apart, is not set or not known, so none is picked. Keep the right one's line.", len(matches), j.listedType, on, strings.Join(unset, " and "))
		return
	}
	pg.settle(st, matches, on, fmt.Sprintf("No listed %s row matches %s.", j.listedType, on))
}

func (pg *pairing) sameProperty(compare, got, want string) bool {
	switch compare {
	case "id":
		return pg.sameID(got, want)
	case "tail":
		return strings.EqualFold(got[strings.LastIndex(got, "/")+1:], want[strings.LastIndex(want, "/")+1:])
	}
	return strings.EqualFold(got, want)
}

// nodeProperty reads a dotted path off a listed row's attributes.
func nodeProperty(n *adoption.Node, path string) (string, bool) {
	var cur any = map[string]any(n.Attrs)
	for _, step := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return "", false
		}
		cur = m[step]
	}
	s, ok := cur.(string)
	return s, ok && s != ""
}

// byChildAsset settles st, a type no row joins to a listed type and whose
// id the cloud completes, with the assets listed directly under a paired
// parent it refers to: an asset whose name is the parent's import id
// followed by one collection and one name (a secret's versions/1). One
// pairs; more are asked; none leaves st as it was. It reports whether it
// settled st.
func (pg *pairing) byChildAsset(st *pairState) bool {
	parents := pg.pairedParents(st)
	if len(parents) == 0 {
		return false
	}
	var matches []*adoption.Node
	var under []string
	for _, p := range parents {
		ps := pg.byAddr[p]
		id := ps.id
		if ps.settled != "paired" {
			id = pg.kept[p].pair.ID
		}
		if id == "" {
			continue
		}
		if pg.aliases == nil && pg.fam.scopeAliases != nil {
			pg.aliases = pg.fam.scopeAliases(pg.req.Index)
		}
		prefix := unaliasScope(id, pg.aliases) + "/"
		found := false
		for _, lt := range pg.listedTypes() {
			for _, n := range pg.byListed[lt] {
				rest, ok := strings.CutPrefix(n.NativeID, "//")
				if !ok {
					continue
				}
				_, path, ok := strings.Cut(rest, "/")
				if !ok {
					continue
				}
				tail, ok := strings.CutPrefix(unaliasScope(path, pg.aliases), prefix)
				if !ok || strings.Count(tail, "/") != 1 || strings.HasPrefix(tail, "/") || strings.HasSuffix(tail, "/") {
					continue
				}
				matches = append(matches, n)
				found = true
			}
		}
		if found {
			under = append(under, p)
		}
	}
	if len(matches) == 0 {
		return false
	}
	st.cfnType = matches[0].ListedType
	on := "the asset listed under paired " + strings.Join(under, " and ")
	pg.settle(st, matches, on, "")
	if st.settled == "ambiguous" {
		st.reason = fmt.Sprintf("%d assets are listed under paired %s, and the cloud named each, so nothing in configuration picks one. Keep the right one's line.", len(matches), strings.Join(under, " and "))
	}
	return true
}
