// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/lang/marks"
	"github.com/intentius/choudoufu/internal/live/providerscope"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/providers"
)

// ClassifyRequest is a saved plan to classify, in the root it was made in.
type ClassifyRequest struct {
	Config *configs.Config
	// PlanJSON is the plan's machine-readable form, as show -json prints
	// it for a saved plan file. Either tool's output reads the same.
	PlanJSON []byte
	// Schemas is every resource type's schema, by type.
	Schemas map[string]providers.Schema
	// Providers configures the provider an update's proof reads through.
	// nil reads nothing, so no update is proven unread.
	Providers Providers
}

// ClassifyPlan classifies a saved plan's changes as an -ids run classifies
// its own plan ([classifyUpdates]): every update is a quiet, a writing or
// a computed-unknown update, each with the names of the attributes it
// changes. Every replace of an imported or managed object whose change
// names its forcing arguments gets the same unread-argument proof per
// argument, at any depth ([replaceProof], which the -ids dry run runs on
// its own plan), under unread_replace_paths; a replace is never quiet. The proofs read from the plan's own before and after values,
// and the unread-argument proof reads each object once more through its
// provider, configured from this root. Nothing is written.
func ClassifyPlan(ctx context.Context, req ClassifyRequest) (views.LiveImportIDsPlan, error) {
	var doc struct {
		ResourceChanges []struct {
			Address string `json:"address"`
			Mode    string `json:"mode"`
			Type    string `json:"type"`
			Deposed string `json:"deposed"`
			Change  struct {
				Actions         []string          `json:"actions"`
				Before          json.RawMessage   `json:"before"`
				After           json.RawMessage   `json:"after"`
				AfterUnknown    json.RawMessage   `json:"after_unknown"`
				BeforeSensitive json.RawMessage   `json:"before_sensitive"`
				AfterSensitive  json.RawMessage   `json:"after_sensitive"`
				ReplacePaths    []json.RawMessage `json:"replace_paths"`
			} `json:"change"`
		} `json:"resource_changes"`
	}
	if err := json.Unmarshal(req.PlanJSON, &doc); err != nil {
		return views.LiveImportIDsPlan{}, fmt.Errorf("the plan is not show -json output: %w", err)
	}
	out := views.LiveImportIDsPlan{Ran: true, Creates: []string{}, Updates: []string{}, Deletes: []string{}, Replaces: []string{}}
	plan := &plans.Plan{Changes: plans.NewChanges()}
	holds := map[string]*held{}
	// The planned creates and replaces, which a replace's forcing value
	// may wait on ([followsFrom]).
	var planned []addrs.AbsResourceInstance
	for _, rc := range doc.ResourceChanges {
		if a := planAction(rc.Change.Actions); rc.Mode == "managed" && rc.Deposed == "" && (a == "create" || a == "replace") {
			if addr, diags := addrs.ParseAbsResourceInstanceStr(rc.Address); !diags.HasErrors() {
				planned = append(planned, addr)
			}
		}
	}
	for _, rc := range doc.ResourceChanges {
		if rc.Mode != "managed" || rc.Deposed != "" {
			continue
		}
		switch planAction(rc.Change.Actions) {
		case "create":
			out.Creates = append(out.Creates, rc.Address)
		case "delete":
			out.Deletes = append(out.Deletes, rc.Address)
		case "replace":
			out.Replaces = append(out.Replaces, rc.Address)
			// A replace of an object the plan reads before (imported or
			// managed) that names its forcing arguments: each is proven
			// unread or not. It is never a quiet update.
			if len(rc.Change.ReplacePaths) == 0 || isJSONNull(rc.Change.Before) {
				continue
			}
			r, err := unreadReplacePaths(ctx, req.Config, replaceChange{
				address: rc.Address, typ: rc.Type,
				before: rc.Change.Before, after: rc.Change.After, afterUnknown: rc.Change.AfterUnknown,
				beforeSensitive: rc.Change.BeforeSensitive, afterSensitive: rc.Change.AfterSensitive,
				replacePaths: rc.Change.ReplacePaths,
			}, req.Schemas, req.Providers, planned)
			if err != nil {
				return views.LiveImportIDsPlan{}, err
			}
			out.UnreadReplacePaths = append(out.UnreadReplacePaths, r)
		case "update":
			out.Updates = append(out.Updates, rc.Address)
			addr, diags := addrs.ParseAbsResourceInstanceStr(rc.Address)
			if diags.HasErrors() {
				return views.LiveImportIDsPlan{}, fmt.Errorf("the plan names %q, which is not a resource address", rc.Address)
			}
			schema, ok := req.Schemas[rc.Type]
			if !ok || schema.Block == nil {
				// Named under writing_updates with no attributes.
				addUnreadable(plan, addr)
				continue
			}
			ty := schema.Block.ImpliedType()
			before, err1 := ctyjson.Unmarshal(rc.Change.Before, ty)
			after, err2 := afterValue(ty, rc.Change.After, rc.Change.AfterUnknown)
			if err1 != nil || err2 != nil {
				addUnreadable(plan, addr)
				continue
			}
			// A plan whose values are equal and whose sensitivity differs
			// is an update in the marks alone.
			before = before.MarkWithPaths(sensitivePaths(ty, rc.Change.BeforeSensitive))
			after = after.MarkWithPaths(sensitivePaths(ty, rc.Change.AfterSensitive))
			provAddr := classifyProviderAddr(req.Config, addr)
			change := &plans.ResourceInstanceChange{Addr: addr, PrevRunAddr: addr, ProviderAddr: provAddr,
				Change: plans.Change{Action: plans.Update, Before: before, After: after}}
			src, err := change.Encode(&schema)
			if err != nil {
				addUnreadable(plan, addr)
				continue
			}
			plan.Changes.Resources = append(plan.Changes.Resources, src)
			h := &held{addr: addr, providerAddr: provAddr, schema: schema, obj: liveObject{live: before}}
			if req.Providers != nil {
				if p, err := req.Providers.ConfiguredProvider(ctx, provAddr); err == nil {
					h.provider = p
				}
			}
			holds[addr.String()] = h
		}
	}
	for _, l := range [][]string{out.Creates, out.Updates, out.Deletes, out.Replaces} {
		sort.Strings(l)
	}
	out.Create, out.Update, out.Delete, out.Replace = len(out.Creates), len(out.Updates), len(out.Deletes), len(out.Replaces)
	sort.Slice(out.UnreadReplacePaths, func(i, j int) bool { return out.UnreadReplacePaths[i].Address < out.UnreadReplacePaths[j].Address })
	uc := classifyUpdates(ctx, req.Config, plan, holds, nil)
	out.Quiet, out.NoValueChange, out.Writing, out.ComputedUnknown = uc.Quiet, uc.NoValueChange, uc.Writing, uc.ComputedUnknown
	return out, nil
}

// isJSONNull is whether raw is absent or JSON null.
func isJSONNull(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) == 0 || bytes.Equal(t, []byte("null"))
}

// addUnreadable adds an update whose values this run cannot decode, so it
// is classified as writing with no attribute named.
func addUnreadable(plan *plans.Plan, addr addrs.AbsResourceInstance) {
	plan.Changes.Resources = append(plan.Changes.Resources, &plans.ResourceInstanceChangeSrc{
		Addr: addr, PrevRunAddr: addr, ChangeSrc: plans.ChangeSrc{Action: plans.Update},
	})
}

// planAction names a show -json change's action list.
func planAction(actions []string) string {
	switch {
	case len(actions) == 2:
		return "replace"
	case len(actions) == 1:
		return actions[0]
	}
	return ""
}

// classifyProviderAddr is the provider configuration addr's block resolves
// to in config, or the type's implied default.
func classifyProviderAddr(config *configs.Config, addr addrs.AbsResourceInstance) addrs.AbsProviderConfig {
	if config != nil {
		if cfg := config.Descendent(addr.Module.Module()); cfg != nil && cfg.Module != nil {
			if rc, ok := cfg.Module.ManagedResources[addr.Resource.Resource.String()]; ok {
				return providerscope.ResolveResource(cfg, rc)
			}
		}
	}
	return configProviderAddr(config, addr.Resource.Resource.Type, "")
}

// afterValue is a show -json after value of type ty, with every position
// after_unknown marks true made unknown.
func afterValue(ty cty.Type, raw, unknown json.RawMessage) (cty.Value, error) {
	var v, u any
	if err := decodeNumbers(raw, &v); err != nil {
		return cty.NilVal, err
	}
	if err := decodeNumbers(unknown, &u); err != nil {
		return cty.NilVal, err
	}
	return buildValue(ty, v, u)
}

func decodeNumbers(raw json.RawMessage, into *any) error {
	if len(raw) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(into)
}

func buildValue(ty cty.Type, v, unknown any) (cty.Value, error) {
	if b, ok := unknown.(bool); ok && b {
		return cty.UnknownVal(ty), nil
	}
	if v == nil {
		return cty.NullVal(ty), nil
	}
	switch {
	case ty == cty.DynamicPseudoType:
		raw, err := json.Marshal(v)
		if err != nil {
			return cty.NilVal, err
		}
		implied, err := ctyjson.ImpliedType(raw)
		if err != nil {
			return cty.NilVal, err
		}
		return ctyjson.Unmarshal(raw, implied)
	case ty.IsPrimitiveType():
		raw, err := json.Marshal(v)
		if err != nil {
			return cty.NilVal, err
		}
		return ctyjson.Unmarshal(raw, ty)
	case ty.IsObjectType():
		m, ok := v.(map[string]any)
		if !ok {
			return cty.NilVal, fmt.Errorf("want an object")
		}
		um, _ := unknown.(map[string]any)
		vals := map[string]cty.Value{}
		for name, at := range ty.AttributeTypes() {
			ev, err := buildValue(at, m[name], um[name])
			if err != nil {
				return cty.NilVal, err
			}
			vals[name] = ev
		}
		return cty.ObjectVal(vals), nil
	case ty.IsMapType():
		m, ok := v.(map[string]any)
		if !ok {
			return cty.NilVal, fmt.Errorf("want a map")
		}
		if len(m) == 0 {
			return cty.MapValEmpty(ty.ElementType()), nil
		}
		um, _ := unknown.(map[string]any)
		vals := map[string]cty.Value{}
		for k, e := range m {
			ev, err := buildValue(ty.ElementType(), e, um[k])
			if err != nil {
				return cty.NilVal, err
			}
			vals[k] = ev
		}
		return cty.MapVal(vals), nil
	case ty.IsListType(), ty.IsSetType(), ty.IsTupleType():
		l, ok := v.([]any)
		if !ok {
			return cty.NilVal, fmt.Errorf("want a list")
		}
		ul, _ := unknown.([]any)
		vals := make([]cty.Value, 0, len(l))
		for i, e := range l {
			var ue any
			if i < len(ul) {
				ue = ul[i]
			}
			et := cty.DynamicPseudoType
			switch {
			case ty.IsTupleType():
				et = ty.TupleElementType(i)
			default:
				et = ty.ElementType()
			}
			ev, err := buildValue(et, e, ue)
			if err != nil {
				return cty.NilVal, err
			}
			vals = append(vals, ev)
		}
		switch {
		case ty.IsTupleType():
			return cty.TupleVal(vals), nil
		case len(vals) == 0 && ty.IsListType():
			return cty.ListValEmpty(ty.ElementType()), nil
		case len(vals) == 0:
			return cty.SetValEmpty(ty.ElementType()), nil
		case ty.IsListType():
			return cty.ListVal(vals), nil
		}
		return cty.SetVal(vals), nil
	}
	return cty.NilVal, fmt.Errorf("unsupported type %s", ty.FriendlyName())
}

// sensitivePaths is every path of a value of type ty that a show -json
// *_sensitive tree marks true. A set's members have no path, so a set
// holding a sensitive member is marked whole.
func sensitivePaths(ty cty.Type, raw json.RawMessage) []cty.PathValueMarks {
	var tree any
	if err := json.Unmarshal(raw, &tree); err != nil || tree == nil {
		return nil
	}
	var out []cty.PathValueMarks
	mark := func(path cty.Path) {
		out = append(out, cty.PathValueMarks{Path: path.Copy(), Marks: cty.NewValueMarks(marks.Sensitive)})
	}
	var anyTrue func(v any) bool
	anyTrue = func(v any) bool {
		switch t := v.(type) {
		case bool:
			return t
		case map[string]any:
			for _, e := range t {
				if anyTrue(e) {
					return true
				}
			}
		case []any:
			for _, e := range t {
				if anyTrue(e) {
					return true
				}
			}
		}
		return false
	}
	var walk func(path cty.Path, ty cty.Type, v any)
	walk = func(path cty.Path, ty cty.Type, v any) {
		if b, ok := v.(bool); ok {
			if b {
				mark(path)
			}
			return
		}
		switch {
		case ty.IsObjectType():
			m, _ := v.(map[string]any)
			for k, e := range m {
				if ty.HasAttribute(k) {
					walk(append(path.Copy(), cty.GetAttrStep{Name: k}), ty.AttributeType(k), e)
				}
			}
		case ty.IsMapType():
			m, _ := v.(map[string]any)
			for k, e := range m {
				walk(append(path.Copy(), cty.IndexStep{Key: cty.StringVal(k)}), ty.ElementType(), e)
			}
		case ty.IsListType():
			l, _ := v.([]any)
			for i, e := range l {
				walk(append(path.Copy(), cty.IndexStep{Key: cty.NumberIntVal(int64(i))}), ty.ElementType(), e)
			}
		case ty.IsTupleType():
			l, _ := v.([]any)
			for i, e := range l {
				if i < len(ty.TupleElementTypes()) {
					walk(append(path.Copy(), cty.IndexStep{Key: cty.NumberIntVal(int64(i))}), ty.TupleElementType(i), e)
				}
			}
		default:
			if anyTrue(v) {
				mark(path)
			}
		}
	}
	walk(nil, ty, tree)
	return out
}
