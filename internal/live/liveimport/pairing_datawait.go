// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
)

// dataWait is the reason for an instance whose import id did not render
// and whose arguments reach a data source the data reads did not answer
// ([PairingRequest.DataWaits]): what that value waits for, in place of
// "pair it by hand". Empty when the instance paired, or reaches no such
// source.
func (pg *pairing) dataWait(st *pairState) string {
	if len(pg.req.DataWaits) == 0 || st.id != "" {
		return ""
	}
	switch st.settled {
	case "unmatched", "pending", "not_listed":
	default:
		return ""
	}
	return dataWaitReason(st.d.Module, st.d.Resource, pg.req.DataWaits)
}

// dataWaitReason joins the waits of the data sources rc reaches, directly
// or through its module's locals, in address order.
func dataWaitReason(mod *configs.Config, rc *configs.Resource, waits map[string]string) string {
	if mod == nil || mod.Module == nil || rc == nil {
		return ""
	}
	var reasons []string
	for _, ds := range dataSourcesReached(mod.Module, rc) {
		key := addrs.ConfigResource{Module: mod.Path, Resource: ds}.String()
		if w, ok := waits[key]; ok {
			reasons = append(reasons, w)
		}
	}
	return strings.Join(reasons, " ")
}

// dataSourcesReached is every data resource rc's arguments, count and
// for_each read, directly or through the module's locals. Sorted.
func dataSourcesReached(mod *configs.Module, rc *configs.Resource) []addrs.Resource {
	seenLocal := map[string]bool{}
	found := map[string]addrs.Resource{}
	var visit func(travs []hcl.Traversal)
	visit = func(travs []hcl.Traversal) {
		for _, tr := range travs {
			ref, diags := addrs.ParseRef(tr)
			if diags.HasErrors() || ref == nil {
				continue
			}
			switch s := ref.Subject.(type) {
			case addrs.Resource:
				if s.Mode == addrs.DataResourceMode {
					found[s.String()] = s
				}
			case addrs.ResourceInstance:
				if s.Resource.Mode == addrs.DataResourceMode {
					found[s.Resource.String()] = s.Resource
				}
			case addrs.LocalValue:
				if seenLocal[s.Name] {
					continue
				}
				seenLocal[s.Name] = true
				if l, ok := mod.Locals[s.Name]; ok && l.Expr != nil {
					visit(l.Expr.Variables())
				}
			}
		}
	}
	if rc.Count != nil {
		visit(rc.Count.Variables())
	}
	if rc.ForEach != nil {
		visit(rc.ForEach.Variables())
	}
	visit(bodyVariables(rc.Config))

	out := make([]addrs.Resource, 0, len(found))
	for _, r := range found {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// bodyVariables is every traversal in a native-syntax body, nested blocks
// included. A body of another syntax gives none.
func bodyVariables(body hcl.Body) []hcl.Traversal {
	sb, ok := body.(*hclsyntax.Body)
	if !ok {
		return nil
	}
	var out []hcl.Traversal
	for _, a := range sb.Attributes {
		out = append(out, a.Expr.Variables()...)
	}
	for _, b := range sb.Blocks {
		out = append(out, bodyVariables(b.Body)...)
	}
	return out
}
