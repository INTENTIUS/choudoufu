// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"strings"

	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// googlePropertyJoins: an alert policy's name is a number the Monitoring
// API gives it, so its import id never renders from configuration. Cloud
// Asset lists each policy with its display name, which the block states
// (display_name is required), so the block is matched on it: one listed
// policy with that display name pairs, two or more are asked. The display
// name compares as the family's ids do, exactly.
//
// A notification channel is matched the same way, on display_name alone:
// its listed row carries its display name and no type. The pair says so,
// and -ids compares the block's type with the object the provider reads
// ([propertyJoin.confirm]), so a channel of another type is refused there.
//
// The import id is the listed row's whole name, with the project spelled
// as the project's id ([pairing.nodeID]): the importer takes the whole id
// as the name and the project from its second segment.
var googlePropertyJoins = map[string]propertyJoin{
	"google_monitoring_alert_policy": {
		listedType: "monitoring.googleapis.com/AlertPolicy",
		args: []propertyArg{
			{arg: "display_name", property: "displayName", compare: "id"},
		},
	},
	"google_monitoring_notification_channel": {
		listedType: "monitoring.googleapis.com/NotificationChannel",
		args: []propertyArg{
			{arg: "display_name", property: "displayName", compare: "id"},
		},
		note:    "the listing holds no type for it, and -ids compares its type with the object read",
		confirm: []string{"type"},
	},
}

// propertyRows is the listed objects of nodes a block joined on its
// properties is matched with: the rows of the join's listed type, and,
// when the block sets the family's scope argument (a Google block's
// project), only the rows whose import id names that scope. A block that
// leaves it unset is in the scope its provider configuration reaches,
// which is the listing's.
func (pg *pairing) propertyRows(st *pairState, nodes []*adoption.Node, j propertyJoin) []*adoption.Node {
	var rows []*adoption.Node
	for _, n := range nodes {
		if strings.EqualFold(n.ListedType, j.listedType) {
			rows = append(rows, n)
		}
	}
	if pg.fam.scopeArg == "" || pg.fam.importValues == nil {
		return rows
	}
	inst, why := staticeval.ForInstance(pg.ctx, pg.req.Config, st.d.Addr)
	if why != "" || inst.Resource == nil || inst.Module == nil || inst.Module.StaticEvaluator == nil {
		return rows
	}
	expr, set := argumentExpr(inst.Resource, []string{pg.fam.scopeArg})
	if !set {
		return rows
	}
	want, ok := namePartString(pg.ctx, inst, expr)
	if !ok {
		// A scope the configuration sets and that does not evaluate
		// places the block nowhere this listing can say.
		return nil
	}
	var in []*adoption.Node
	for _, n := range rows {
		native := n.NativeID
		if pg.fam.scopeAliases != nil {
			if pg.aliases == nil {
				pg.aliases = pg.fam.scopeAliases(pg.req.Index)
			}
			native = unaliasScope(native, pg.aliases)
		}
		if parts, ok := pg.fam.importValues(st.typeName, native); ok && parts[pg.fam.scopeArg] == want {
			in = append(in, n)
		}
	}
	return in
}
