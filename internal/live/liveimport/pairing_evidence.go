// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/instances"
	"github.com/intentius/choudoufu/internal/live/foreign"
	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// Evidence for an instance whose import id the cloud assigns (a VPC's
// vpc-..., a subnet's subnet-...): what tells its listed objects apart.
//
//   - Its content-match row's arguments ([foreign.MatchArguments]), as
//     before: the security group's name, the VPC's cidr_block.
//   - Its tags, evaluated from configuration with the provider block's
//     default_tags merged under the block's own: every declared tag must be
//     on the listed object with the same value. Tags count only when the
//     block sets at least one of its own, since default_tags alone are
//     shared by every resource the provider configuration makes.
//
// Every piece that evaluates must agree, and one to one or nothing still
// decides. A listing that does not carry a property or the tags (Cloud
// Control lists most types by identifier alone) is completed by reading
// the type's listed objects one by one, at most [evidenceReadBound] of them
// per type and location; a bucket over the bound is left to a hand pair,
// and the reason says so.

// evidenceReadBound is how many listed objects of one type in one location
// pairing reads one by one for the properties and tags their listing did
// not carry.
const evidenceReadBound = 200

// evidence is what one instance's configuration says about its object.
type evidence struct {
	args []string          // content-match argument names that evaluated
	want map[string]string // their values
	// rests is, by argument, the paired instances whose read an argument's
	// value was taken from ([siblingEval]).
	rests map[string][]string
	tags  map[string]string // declared tags, default_tags merged in
	own   int               // how many of tags the block sets itself
	notes []string          // why an argument or the tags could not be used

	// Relation evidence, used when neither of the above is: arguments
	// whose value is a paired parent's attribute (rel), and every other
	// argument that evaluates to a plain value (vals). The listed object
	// must carry each of them among its property values.
	rel, vals []evidenceValue
}

// evidenceValue is one argument's value for relation evidence.
type evidenceValue struct{ arg, value string }

func (e evidence) usable() bool { return len(e.args) > 0 || e.own > 0 || len(e.rel) > 0 }

// describe is what the pair was made on, for the report.
func (e evidence) describe() string {
	var parts []string
	for _, a := range e.args {
		parts = append(parts, fmt.Sprintf("%s = %s%s", a, e.want[a], restsNote(e.rests[a])))
	}
	if e.own > 0 {
		keys := make([]string, 0, len(e.tags))
		for k := range e.tags {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var kv []string
		for _, k := range keys {
			kv = append(kv, fmt.Sprintf("%s = %s", k, e.tags[k]))
		}
		parts = append(parts, "tags "+strings.Join(kv, ", "))
	}
	for _, v := range e.rel {
		parts = append(parts, fmt.Sprintf("%s = %s (a paired parent's)", v.arg, v.value))
	}
	for _, v := range e.vals {
		parts = append(parts, fmt.Sprintf("%s = %s", v.arg, v.value))
	}
	return strings.Join(parts, "; ")
}

// byEvidence settles st with the listed objects its arguments and tags
// match. why is identity resolution's reason the id did not render.
func (pg *pairing) byEvidence(st *pairState, nodes []*adoption.Node, why string) {
	ev := pg.evidenceFor(st)
	if !ev.usable() {
		st.settled = "unmatched"
		more := ""
		if len(ev.notes) > 0 {
			more = " " + strings.Join(ev.notes, " ")
		}
		st.reason = fmt.Sprintf("%s's import id is not in configuration, and nothing in its configuration tells one listed %s from another: it has no content-match argument that evaluates and sets no tags of its own.%s%s Pair it from a log or by hand.", st.d.Addr, st.cfnType, why, more)
		st.candidates = nodes
		return
	}
	on := ev.describe()

	view, readWhy := pg.evidenceView(st, nodes, ev)
	if readWhy != "" {
		st.settled = "unmatched"
		st.candidates = nodes
		st.reason = fmt.Sprintf("%s pairs on %s, and %s Pair it from a log or by hand.", st.d.Addr, on, readWhy)
		return
	}
	var matches []*adoption.Node
	for _, n := range nodes {
		attrs, tags := view(n)
		if evidenceMatches(n.ListedType, attrs, tags, ev) {
			matches = append(matches, n)
		}
	}
	pg.settle(st, matches, on, fmt.Sprintf("No listed %s has %s.", st.cfnType, on))
	if st.settled == "claim" && len(ev.args) == 0 && len(ev.rel) == 0 {
		// Its tags were the only evidence: [pairing.settleClaims] asks.
		st.tagsOnly = ev.tags
	}
}

// evidenceMatches reports whether one listed object's properties and tags
// agree with every piece of ev.
func evidenceMatches(listedType string, attrs map[string]any, tags map[string]string, ev evidence) bool {
	for _, a := range ev.args {
		got, ok := attrValue(listedType, attrs, a)
		if !ok || got != ev.want[a] {
			return false
		}
	}
	if ev.own > 0 {
		for k, v := range ev.tags {
			if got, ok := tags[k]; !ok || got != v {
				return false
			}
		}
	}
	if len(ev.rel) > 0 {
		carried := propertyValues(attrs)
		for _, v := range append(append([]evidenceValue(nil), ev.rel...), ev.vals...) {
			if !carried[v.value] {
				return false
			}
		}
	}
	return true
}

// propertyValues is every plain value a listed object's properties carry,
// at the top level or as an element of a top-level list, as strings.
func propertyValues(attrs map[string]any) map[string]bool {
	out := map[string]bool{}
	add := func(v any) {
		if s, ok := plainString(v); ok {
			out[s] = true
		}
	}
	for _, v := range attrs {
		if list, ok := v.([]any); ok {
			for _, e := range list {
				add(e)
			}
			continue
		}
		add(v)
	}
	return out
}

func plainString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case bool:
		return fmt.Sprint(x), true
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprint(int64(x)), true
		}
		return fmt.Sprint(x), true
	case json.Number:
		return x.String(), true
	}
	return "", false
}

// evidenceView answers each listed object's properties and tags, reading
// the objects one by one when the listing lacks what ev compares. It
// returns why it could not, when the objects that need a read are more
// than the bound or none could be read.
func (pg *pairing) evidenceView(st *pairState, nodes []*adoption.Node, ev evidence) (func(*adoption.Node) (map[string]any, map[string]string), string) {
	lacks := func(n *adoption.Node) bool {
		for _, a := range ev.args {
			if _, ok := attrValue(n.ListedType, n.Attrs, a); !ok {
				return true
			}
		}
		if ev.own > 0 && len(n.Tags) == 0 {
			return true
		}
		// Relation evidence is compared by value, so a listing that leaves
		// out one of the values (a rule listed without its group) cannot
		// say the object does not match: it is read.
		if len(ev.rel) > 0 {
			carried := propertyValues(n.Attrs)
			for _, v := range append(append([]evidenceValue(nil), ev.rel...), ev.vals...) {
				if !carried[v.value] {
					return true
				}
			}
		}
		return false
	}
	var need []*adoption.Node
	for _, n := range nodes {
		if lacks(n) {
			need = append(need, n)
		}
	}
	if len(need) > 0 && pg.req.Models != nil {
		if len(need) > evidenceReadBound {
			return nil, fmt.Sprintf("%d listed %s objects in %s do not carry it, more than the %d this run reads one by one.", len(need), st.cfnType, st.provider.Region, evidenceReadBound)
		}
		for _, n := range need {
			if _, ok := pg.modelReads[n.ID]; ok {
				continue
			}
			if _, ok := pg.modelErrs[n.ID]; ok {
				continue
			}
			model, err := pg.req.Models(pg.ctx, n.Location, n.ListedType, n.NativeID)
			if err != nil {
				pg.modelErrs[n.ID] = err.Error()
				continue
			}
			pg.modelReads[n.ID] = model
		}
	}
	return func(n *adoption.Node) (map[string]any, map[string]string) {
		model, ok := pg.modelReads[n.ID]
		if !ok {
			return n.Attrs, n.Tags
		}
		attrs := make(map[string]any, len(model)+len(n.Attrs))
		for k, v := range n.Attrs {
			attrs[k] = v
		}
		for k, v := range model {
			attrs[k] = v
		}
		tags := map[string]string{}
		for k, v := range modelTags(model) {
			tags[k] = v
		}
		for k, v := range n.Tags {
			tags[k] = v
		}
		return attrs, tags
	}, ""
}

// modelTags reads a Cloud Control model's Tags property: a list of
// {Key, Value} or a map.
func modelTags(model map[string]any) map[string]string {
	out := map[string]string{}
	switch raw := model["Tags"].(type) {
	case []any:
		for _, t := range raw {
			o, ok := t.(map[string]any)
			if !ok {
				continue
			}
			k, ok := o["Key"].(string)
			if !ok {
				continue
			}
			out[k] = fmt.Sprint(o["Value"])
		}
	case map[string]any:
		for k, v := range raw {
			out[k] = fmt.Sprint(v)
		}
	}
	return out
}

// evidenceFor evaluates st's content-match arguments and tags.
func (pg *pairing) evidenceFor(st *pairState) evidence {
	ev := evidence{want: map[string]string{}}
	inst, why := staticeval.ForInstance(pg.ctx, pg.req.Config, st.d.Addr)
	if inst.Resource == nil {
		ev.notes = append(ev.notes, "Its block could not be found.")
		return ev
	}
	if why != "" {
		// Its own collection is not static (a for_each over another
		// block's instances): only arguments that read a paired parent,
		// and constants, can be compared.
		ev.rel, ev.vals = pg.relationValues(st, inst)
		if len(ev.rel) == 0 {
			ev.notes = append(ev.notes, fmt.Sprintf("Its arguments cannot be evaluated: %s.", why))
		}
		return ev
	}
	if args, ok := foreign.MatchArguments(st.typeName); ok {
		for _, name := range args {
			v, why := staticeval.ArgumentScoped(pg.ctx, inst.Module, inst.Resource, name, inst.Rep)
			if why != "" {
				sv, rests, ok := pg.siblings().argument(st.d.Addr, inst.Resource, inst.Rep, name)
				if !ok {
					ev.notes = append(ev.notes, fmt.Sprintf("Its identifying argument %s cannot be evaluated from configuration: %s.", name, why))
					continue
				}
				v = sv
				if len(rests) > 0 {
					if ev.rests == nil {
						ev.rests = map[string][]string{}
					}
					ev.rests[name] = rests
				}
			}
			ev.args = append(ev.args, name)
			ev.want[name] = v
		}
	}
	own, ok := stringMapArgument(pg, inst.Module, inst.Resource, "tags", inst.Rep)
	if !ok || len(own) == 0 {
		if len(ev.args) == 0 {
			ev.rel, ev.vals = pg.relationValues(st, inst)
		}
		return ev
	}
	ev.tags = map[string]string{}
	for k, v := range pg.defaultTags(st.provider.Addr) {
		ev.tags[k] = v
	}
	for k, v := range own {
		ev.tags[k] = v
	}
	ev.own = len(own)
	return ev
}

// siblings is the evaluator for an argument that reads another resource of
// the folder ([siblingEval]): a resource's configuration, else the read of
// its pair when this walk paired it and its provider's read confirmed it.
// A claim asked of the person, never paired, is never read here.
func (pg *pairing) siblings() *siblingEval {
	var data map[string]cty.Value
	if pg.res != nil {
		data = pg.res.data
	}
	return newSiblingEval(pg.ctx, pg.req.Config, data, func(a addrs.AbsResourceInstance) (cty.Value, bool) {
		v, ok := pg.managed[a.String()]
		return v, ok
	})
}

// defaultTags is the default_tags { tags = ... } of the provider block at
// addr, evaluated in its module; nil when it sets none or they do not
// evaluate.
func (pg *pairing) defaultTags(addr addrs.AbsProviderConfig) map[string]string {
	return providerDefaultTags(pg.ctx, pg.req.Config, addr)
}

// providerDefaultTags is [pairing.defaultTags] for any caller with the
// configuration.
func providerDefaultTags(ctx context.Context, root *configs.Config, addr addrs.AbsProviderConfig) map[string]string {
	if root == nil {
		return nil
	}
	cfg := root.Descendent(addr.Module)
	if cfg == nil || cfg.Module == nil {
		return nil
	}
	key := addr.Provider.Type
	if addr.Alias != "" {
		key += "." + addr.Alias
	}
	pc, ok := cfg.Module.ProviderConfigs[key]
	if !ok || pc.Config == nil {
		return nil
	}
	content, _, _ := pc.Config.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "default_tags"}}})
	if content == nil {
		return nil
	}
	for _, blk := range content.Blocks {
		inner, _, _ := blk.Body.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "tags"}}})
		if inner == nil {
			continue
		}
		attr, ok := inner.Attributes["tags"]
		if !ok {
			continue
		}
		out, ok := evalStringMapIn(ctx, cfg.Module, attr, instances.RepetitionData{}, "provider."+key+".default_tags.tags")
		if ok {
			return out
		}
	}
	return nil
}

// stringMapArgument evaluates rc's argument name, in mod with rep, to a
// map of strings.
func stringMapArgument(pg *pairing, mod *configs.Module, rc *configs.Resource, name string, rep instances.RepetitionData) (map[string]string, bool) {
	content, _, diags := rc.Config.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: name}}})
	if diags.HasErrors() || content == nil {
		return nil, false
	}
	attr, ok := content.Attributes[name]
	if !ok {
		return nil, false
	}
	return evalStringMap(pg, mod, attr, rep, fmt.Sprintf("%s.%s", rc.Addr(), name))
}

func evalStringMap(pg *pairing, mod *configs.Module, attr *hcl.Attribute, rep instances.RepetitionData, subject string) (map[string]string, bool) {
	return evalStringMapIn(pg.ctx, mod, attr, rep, subject)
}

func evalStringMapIn(ctx context.Context, mod *configs.Module, attr *hcl.Attribute, rep instances.RepetitionData, subject string) (map[string]string, bool) {
	if mod == nil || mod.StaticEvaluator == nil {
		return nil, false
	}
	if _, bad := staticeval.FirstDisallowedScoped(attr.Expr); bad {
		return nil, false
	}
	val, diags, recovered := staticeval.Scoped(ctx, mod.StaticEvaluator, attr.Expr, configs.StaticIdentifier{
		Module:    addrs.RootModule,
		Subject:   subject,
		DeclRange: attr.Range,
	}, rep, nil)
	if recovered != nil || diags.HasErrors() || val == cty.NilVal || val.IsNull() || !val.IsWhollyKnown() || val.IsMarked() {
		return nil, false
	}
	if !val.Type().IsObjectType() && !val.Type().IsMapType() {
		return nil, false
	}
	conv, err := convert.Convert(val, cty.Map(cty.String))
	if err != nil {
		return nil, false
	}
	out := map[string]string{}
	for k, v := range conv.AsValueMap() {
		if v.IsMarked() || !v.IsKnown() {
			return nil, false
		}
		if v.IsNull() {
			continue
		}
		out[k] = v.AsString()
	}
	return out, true
}

// attrValue reads one Terraform argument off a listed object's properties
// the way [nodeAttr] does.
func attrValue(listedType string, attrs map[string]any, tfAttr string) (string, bool) {
	return nodeAttr(&adoption.Node{ListedType: listedType, Attrs: attrs}, tfAttr)
}

// relationValues evaluates st's arguments for relation evidence: each one
// that is a single reference to a paired parent's attribute, answered from
// the parent's object as its provider read it (or its pair), and each
// other one that evaluates from configuration to a plain value. Nested
// blocks and arguments that do neither are left out. No relation, no
// evidence: vals alone are not enough to tell objects apart.
func (pg *pairing) relationValues(st *pairState, inst staticeval.Instance) (rel, vals []evidenceValue) {
	schema, ok := pg.req.Schemas[st.typeName]
	if !ok || schema.Block == nil {
		return nil, nil
	}
	var attrs []hcl.AttributeSchema
	for name, a := range schema.Block.Attributes {
		if (a.Required || a.Optional) && name != "tags" && name != "tags_all" && name != "id" {
			attrs = append(attrs, hcl.AttributeSchema{Name: name})
		}
	}
	content, _, _ := inst.Resource.Config.PartialContent(&hcl.BodySchema{Attributes: attrs})
	if content == nil {
		return nil, nil
	}
	names := make([]string, 0, len(content.Attributes))
	for name := range content.Attributes {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		expr := content.Attributes[name].Expr
		if v, ok := pg.parentValue(st, inst, expr); ok {
			rel = append(rel, evidenceValue{name, v})
			continue
		}
		if inst.Module == nil || len(expr.Variables()) > 0 && !onlyStatic(expr) {
			continue
		}
		v, why := staticeval.ArgumentScoped(pg.ctx, inst.Module, inst.Resource, name, inst.Rep)
		if why == "" {
			vals = append(vals, evidenceValue{name, v})
		}
	}
	if len(rel) == 0 {
		return nil, nil
	}
	return rel, vals
}

// onlyStatic reports whether expr reads only what configuration answers.
func onlyStatic(expr hcl.Expression) bool {
	for _, trav := range expr.Variables() {
		switch trav.RootName() {
		case "var", "local", "each", "count", "path", "terraform":
		default:
			return false
		}
	}
	return true
}

// parentValue answers expr when it is one reference to an attribute of a
// paired managed resource instance in st's own module: written out
// (aws_security_group.app.id, aws_s3_bucket.this["raw"].arn), with an
// index its own configuration evaluates ([pairing.refTraversal]), or as
// each.value.<attr> in a block whose for_each is another block's
// instances (for_each = aws_sns_topic.this).
func (pg *pairing) parentValue(st *pairState, inst staticeval.Instance, expr hcl.Expression) (string, bool) {
	trav, ok := pg.refTraversal(st, inst, expr)
	if !ok || len(trav) < 2 {
		return "", false
	}
	modInst := st.d.Addr.Module
	if trav.RootName() == "each" {
		if len(trav) != 3 || inst.Resource.ForEach == nil {
			return "", false
		}
		if step, ok := trav[1].(hcl.TraverseAttr); !ok || step.Name != "value" {
			return "", false
		}
		attr, ok := trav[2].(hcl.TraverseAttr)
		if !ok {
			return "", false
		}
		over, d := hcl.AbsTraversalForExpr(inst.Resource.ForEach)
		if d.HasErrors() {
			return "", false
		}
		ref, rd := addrs.ParseRef(over)
		if rd.HasErrors() || len(ref.Remaining) != 0 {
			return "", false
		}
		res, ok := ref.Subject.(addrs.Resource)
		if !ok || res.Mode != addrs.ManagedResourceMode {
			return "", false
		}
		return pg.liveOf(res.Instance(st.d.Addr.Resource.Key).Absolute(modInst), attr.Name)
	}
	ref, rd := addrs.ParseRef(trav)
	if rd.HasErrors() || len(ref.Remaining) != 1 {
		return "", false
	}
	attr, ok := ref.Remaining[0].(hcl.TraverseAttr)
	if !ok {
		return "", false
	}
	var ri addrs.ResourceInstance
	switch sub := ref.Subject.(type) {
	case addrs.ResourceInstance:
		ri = sub
	case addrs.Resource:
		ri = sub.Instance(addrs.NoKey)
	default:
		return "", false
	}
	if ri.Resource.Mode != addrs.ManagedResourceMode {
		return "", false
	}
	return pg.liveOf(ri.Absolute(modInst), attr.Name)
}
