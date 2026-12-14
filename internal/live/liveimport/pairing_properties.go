// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"fmt"
	"strings"

	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/internal/live/substrate"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// propertyJoin is a type whose import id never renders from configuration
// (the cloud names its objects) and that the family's id join cannot map:
// the listed type its objects are rows of, and the arguments a block is
// matched with one row on.
type propertyJoin struct {
	listedType string
	args       []propertyArg
	// attrs are the block's attributes a paired row answers, by row
	// property, for a block that reads them (a role assignment's
	// role_definition_id reading a role definition's
	// role_definition_resource_id), and for the import id the family's id
	// table renders ([listingFamily.tableImportID]).
	attrs map[string]string
	// note is said after the arguments a pair was matched on, for a join
	// whose rows carry less than the block states: what the match leaves
	// to a later check.
	note string
	// confirm are the block's arguments the row does not carry, which
	// -ids compares with the object the provider reads for the pair
	// ([confirmArguments]).
	confirm []string
}

// confirmArguments is the arguments -ids compares with the object read for
// a type joined on its properties in any family's listing.
func confirmArguments(typeName string) []string {
	for _, s := range substrate.All {
		if j, ok := listingFamilies[s].propertyJoins[typeName]; ok {
			return j.confirm
		}
	}
	return nil
}

// propertyArg is one argument compared with a row's property: required
// arguments must be known and must match; an optional one breaks ties when
// the block sets it.
type propertyArg struct {
	arg, property string
	// compare is "id" (as the family's ids compare), "fold" (without case),
	// "tail" (the last path segment, without case: a role definition id
	// the configuration spells under its subscription and the row without)
	// or "has-id" (the property is a list of ids, one of which compares as
	// "id" does: a role definition's assignable scopes).
	compare  string
	optional bool
}

// azurePropertyJoins: an assignment is a row of Resource Graph's
// authorization table, and azurerm parses its id with a hand parser, so
// live/azurerm-ids.json maps it to no ARM type. Its name is a GUID azurerm
// generates, so the block is matched on what it states: the scope, the
// principal, and the role definition when it names one by id.
//
// A custom role definition is a row of the same table. Its name is a GUID
// azurerm generates unless the block sets role_definition_id. So the block
// is matched on its role name and on its scope being one of the row's
// assignable scopes, and its GUID when it sets one. Its import id is the
// id table's `{scope}/providers/Microsoft.Authorization/roleDefinitions/{roleDefinitionId}|{scope}`
// (parse.RoleDefinitionId splits it at the pinned azurerm), with the GUID
// the row answers: the id the provider keeps in state for a role it
// created, since the row's own id leaves out the scope.
var azurePropertyJoins = map[string]propertyJoin{
	"azurerm_role_assignment": {
		listedType: "microsoft.authorization/roleassignments",
		args: []propertyArg{
			{arg: "scope", property: "properties.scope", compare: "id"},
			{arg: "principal_id", property: "properties.principalId", compare: "fold"},
			{arg: "role_definition_id", property: "properties.roleDefinitionId", compare: "tail", optional: true},
		},
	},
	"azurerm_role_definition": {
		listedType: "microsoft.authorization/roledefinitions",
		args: []propertyArg{
			{arg: "name", property: "properties.roleName", compare: "fold"},
			{arg: "scope", property: "properties.assignableScopes", compare: "has-id"},
			{arg: "role_definition_id", property: "name", compare: "fold", optional: true},
		},
		attrs: map[string]string{
			"role_definition_id":          "name",
			"role_definition_resource_id": "id",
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
			if !pg.rowHas(n, a, want) {
				same = false
				break
			}
		}
		if same {
			matches = append(matches, n)
		}
	}
	if pg.fam.tableImportID != nil {
		if _, has, _ := pg.fam.tableImportID(st.typeName, vals); has {
			// The pair's import id is the table's, from the row's answers:
			// a candidate is read by that id too ([pairing.confirmCandidates]).
			st.candidateID = func(n *adoption.Node) (string, bool) {
				id, _, ok := pg.fam.tableImportID(st.typeName, rowValues(vals, j, n))
				return id, ok
			}
		}
	}
	var said []string
	for _, a := range used {
		said = append(said, a+restsNote(st.rests[a]))
	}
	on := "its " + strings.Join(said, " and ")
	if j.note != "" {
		on += " (" + j.note + ")"
	}
	if len(matches) > 1 && len(unset) > 0 {
		st.settled = "ambiguous"
		st.candidates = matches
		st.on = on
		st.reason = fmt.Sprintf("%d listed %s rows match %s, and its %s, which would tell them apart, is not set or not known, so none is picked. Keep the right one's line.", len(matches), j.listedType, on, strings.Join(unset, " and "))
		return
	}
	pg.settle(st, matches, on, fmt.Sprintf("No listed %s row matches %s.", j.listedType, on))
	if st.id == "" || (st.settled != "claim" && st.settled != "owned") {
		return
	}
	if pg.fam.tableImportID == nil {
		return
	}
	id, has, ok := pg.fam.tableImportID(st.typeName, rowValues(vals, j, st.node))
	switch {
	case !has:
	case !ok:
		st.settled, st.id, st.node = "unmatched", "", nil
		st.reason = fmt.Sprintf("One listed %s row matches %s, and its import id reads an argument that is not known. Pair it from a log or by hand.", j.listedType, on)
	default:
		st.id = id
	}
}

// rowValues is the values a table renders a pair's import id from: the
// block's arguments vals and the attributes row n answers for j.
func rowValues(vals map[string]string, j propertyJoin, n *adoption.Node) map[string]string {
	values := map[string]string{}
	for arg, v := range vals {
		values[arg] = v
	}
	for attr, path := range j.attrs {
		if v, ok := nodeProperty(n, path); ok {
			values[attr] = v
		}
	}
	return values
}

// rowHas reports whether row n's property for a compares equal to want.
func (pg *pairing) rowHas(n *adoption.Node, a propertyArg, want string) bool {
	if a.compare == "has-id" {
		for _, got := range nodeProperties(n, a.property) {
			if pg.sameID(got, want) {
				return true
			}
		}
		return false
	}
	got, ok := nodeProperty(n, a.property)
	return ok && pg.sameProperty(a.compare, got, want)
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
	s, ok := nodeValue(n, path).(string)
	return s, ok && s != ""
}

// nodeProperties reads a list of strings at a dotted path off a listed
// row's attributes; its other members are left out.
func nodeProperties(n *adoption.Node, path string) []string {
	list, _ := nodeValue(n, path).([]any)
	var out []string
	for _, v := range list {
		if s, ok := v.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// nodeValue is the value at a dotted path of a listed row's attributes, or
// nil.
func nodeValue(n *adoption.Node, path string) any {
	var cur any = map[string]any(n.Attrs)
	for _, step := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[step]
	}
	return cur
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
