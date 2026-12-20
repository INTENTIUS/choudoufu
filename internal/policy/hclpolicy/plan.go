// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hclpolicy

import (
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/lang/marks"
)

// The four operations a resource_policy can name.
const (
	opCreate = "create"
	opUpdate = "update"
	opDelete = "delete"
	opNoOp   = "no-op"
)

// change is one evaluation subject: one managed resource instance under one
// operation. A replace yields two changes, a delete and a create.
type change struct {
	address      string
	typ          string
	modulePath   string
	providerType string
	op           string

	// attrs is the value after the run (all null for a delete), with
	// values not known until apply as unknown values.
	attrs cty.Value
	// prior is the value before the run, or null for create and no-op.
	prior cty.Value
}

// planData is what the evaluator reads from one show -json document.
type planData struct {
	changes []change

	// forgotten lists managed instances the plan forgets, by type, so a
	// policy that matches one can refuse rather than skip it.
	forgotten []change

	// byType holds, for core::getresources, the attributes each managed
	// resource instance has after the run, keyed by resource type, in plan
	// order. Instances the plan deletes or forgets are absent.
	byType map[string][]cty.Value
}

// readPlan pulls the managed resource changes out of a decoded show -json
// document.
func readPlan(doc map[string]any) (*planData, error) {
	pd := &planData{byType: map[string][]cty.Value{}}
	raw, ok := doc["resource_changes"]
	if !ok || raw == nil {
		return pd, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("plan: resource_changes is not a list")
	}
	for i, item := range list {
		rc, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("plan: resource_changes[%d] is not an object", i)
		}
		if mode, _ := rc["mode"].(string); mode != "managed" {
			continue
		}
		address, _ := rc["address"].(string)
		typ, _ := rc["type"].(string)
		if address == "" || typ == "" {
			return nil, fmt.Errorf("plan: resource_changes[%d] has no address or type", i)
		}
		ch, ok := rc["change"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("plan: %s has no change object", address)
		}
		providerName, _ := rc["provider_name"].(string)
		moduleAddr, _ := rc["module_address"].(string)
		base := change{
			address:      address,
			typ:          typ,
			modulePath:   modulePath(moduleAddr),
			providerType: providerType(providerName),
		}

		// Values the plan marks sensitive carry the sensitive mark, so
		// core::issensitive sees them.
		before := jsonToCty(ch["before"], nil, ch["before_sensitive"])
		after := jsonToCty(ch["after"], ch["after_unknown"], ch["after_sensitive"])

		actions, err := actionList(ch["actions"])
		if err != nil {
			return nil, fmt.Errorf("plan: %s: %w", address, err)
		}
		null := cty.NullVal(cty.DynamicPseudoType)
		mk := func(op string, attrs, prior cty.Value) change {
			c := base
			c.op = op
			c.attrs = attrs
			c.prior = prior
			return c
		}
		switch strings.Join(actions, ",") {
		case "no-op":
			pd.changes = append(pd.changes, mk(opNoOp, after, null))
			pd.byType[typ] = append(pd.byType[typ], after)
		case "create":
			pd.changes = append(pd.changes, mk(opCreate, after, null))
			pd.byType[typ] = append(pd.byType[typ], after)
		case "update":
			pd.changes = append(pd.changes, mk(opUpdate, after, before))
			pd.byType[typ] = append(pd.byType[typ], after)
		case "delete":
			pd.changes = append(pd.changes, mk(opDelete, allNull(before), before))
		case "delete,create", "create,delete":
			// A replace is evaluated as a delete and a create.
			pd.changes = append(pd.changes, mk(opDelete, allNull(before), before))
			pd.changes = append(pd.changes, mk(opCreate, after, null))
			pd.byType[typ] = append(pd.byType[typ], after)
		case "forget":
			pd.forgotten = append(pd.forgotten, mk("forget", null, before))
		default:
			return nil, fmt.Errorf("plan: %s has actions %q, which the .policy.hcl evaluator does not know how to evaluate", address, actions)
		}
	}
	return pd, nil
}

func actionList(raw any) ([]string, error) {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil, fmt.Errorf("change has no actions")
	}
	out := make([]string, len(list))
	for i, a := range list {
		s, ok := a.(string)
		if !ok {
			return nil, fmt.Errorf("change has a non-string action")
		}
		out[i] = s
	}
	return out, nil
}

// modulePath renders a module address the way meta.module_path shows it:
// "." for the root module, otherwise the module names without their
// "module." prefixes ("module.network" gives "network").
func modulePath(addr string) string {
	if addr == "" {
		return "."
	}
	addr = strings.TrimPrefix(addr, "module.")
	return strings.ReplaceAll(addr, ".module.", ".")
}

// providerType gives the provider's type, the last part of its source
// address: "registry.opentofu.org/hashicorp/aws" gives "aws".
func providerType(name string) string {
	if i := strings.LastIndex(name, "/"); i >= 0 {
		return name[i+1:]
	}
	return name
}

// allNull returns v with every attribute set to null, which is what attrs
// holds for a delete.
func allNull(v cty.Value) cty.Value {
	if v.IsNull() || !v.IsKnown() || !v.Type().IsObjectType() {
		return cty.NullVal(cty.DynamicPseudoType)
	}
	attrs := map[string]cty.Value{}
	for name, ty := range v.Type().AttributeTypes() {
		attrs[name] = cty.NullVal(ty)
	}
	return cty.ObjectVal(attrs)
}

// jsonToCty converts a generic JSON value into a cty value. unknown is the
// matching part of after_unknown: true marks a value not known until apply,
// and objects and arrays mirror v's structure. sensitive is the matching
// part of after_sensitive or before_sensitive, with the same shape: true
// marks the value sensitive.
func jsonToCty(v any, unknown any, sensitive any) cty.Value {
	if b, ok := sensitive.(bool); ok && b {
		return jsonToCty(v, unknown, nil).Mark(marks.Sensitive)
	}
	if b, ok := unknown.(bool); ok && b {
		return cty.DynamicVal
	}
	switch tv := v.(type) {
	case nil:
		switch u := unknown.(type) {
		case map[string]any:
			// An object whose known part was empty but some of whose
			// attributes are unknown.
			if len(u) > 0 {
				return jsonToCty(map[string]any{}, u, sensitive)
			}
		case []any:
			if len(u) > 0 {
				return jsonToCty(make([]any, len(u)), u, sensitive)
			}
		}
		return cty.NullVal(cty.DynamicPseudoType)
	case map[string]any:
		um, _ := unknown.(map[string]any)
		sm, _ := sensitive.(map[string]any)
		attrs := make(map[string]cty.Value, len(tv))
		for k, ev := range tv {
			attrs[k] = jsonToCty(ev, um[k], sm[k])
		}
		for k, uv := range um {
			if _, ok := attrs[k]; !ok {
				attrs[k] = jsonToCty(nil, uv, sm[k])
			}
		}
		return cty.ObjectVal(attrs)
	case []any:
		ul, _ := unknown.([]any)
		sl, _ := sensitive.([]any)
		n := len(tv)
		if len(ul) > n {
			n = len(ul)
		}
		if n == 0 {
			return cty.EmptyTupleVal
		}
		elems := make([]cty.Value, n)
		for i := 0; i < n; i++ {
			var ev, uv, sv any
			if i < len(tv) {
				ev = tv[i]
			}
			if i < len(ul) {
				uv = ul[i]
			}
			if i < len(sl) {
				sv = sl[i]
			}
			elems[i] = jsonToCty(ev, uv, sv)
		}
		return cty.TupleVal(elems)
	case string:
		return cty.StringVal(tv)
	case bool:
		return cty.BoolVal(tv)
	case json.Number:
		if n, err := cty.ParseNumberVal(tv.String()); err == nil {
			return n
		}
		f, _, err := big.ParseFloat(tv.String(), 10, 512, big.ToNearestEven)
		if err != nil {
			return cty.DynamicVal
		}
		return cty.NumberVal(f)
	case float64:
		return cty.NumberFloatVal(tv)
	case int:
		return cty.NumberIntVal(int64(tv))
	case int64:
		return cty.NumberIntVal(tv)
	default:
		return cty.DynamicVal
	}
}

// sortedKeys returns m's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
