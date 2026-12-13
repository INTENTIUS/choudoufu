// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/lang/marks"
)

// A variable whose value the hosted platform held may still live in the
// cloud: when a resource argument is the variable and nothing else, the
// object the pair imports carries the value the last apply sent. The -ids
// report says which of those reads came back with a value, and
// -read-variable prints one.

// VariableConsumer is a root-module resource argument whose whole
// expression is one variable.
type VariableConsumer struct {
	// Resource is the resource block, as "type.name".
	Resource  addrs.Resource
	Attribute string
	// Path is the map entry or list element of the argument that is the
	// variable, when the argument is a map or list built in place (data =
	// { token = var.t }): one index step. Empty when the whole argument is.
	Path cty.Path
}

// Where is the argument, with its entry or element, as configuration
// spells it: data["token"], or the argument's name alone.
func (c VariableConsumer) Where() string {
	out := c.Attribute
	for _, step := range c.Path {
		if ix, ok := step.(cty.IndexStep); ok {
			key, _ := ix.Key.Unmark()
			switch key.Type() {
			case cty.String:
				out += fmt.Sprintf("[%q]", key.AsString())
			case cty.Number:
				out += "[" + key.AsBigFloat().Text('f', -1) + "]"
			}
		}
	}
	return out
}

// VariableConsumers maps each variable named in unset to the arguments that
// read it, when every reference to it in the root module is a managed
// resource's top-level argument whose expression is exactly var.<name>, or
// an entry of a map or an element of a list such an argument builds in
// place whose expression is exactly var.<name>. A
// variable read anywhere else (a local, an output, a nested block, part of
// a larger expression) is left out, and so is every variable when the root
// holds a .tf.json file, which this reads no references from. It reads the
// root's .tf files only, so it answers without provider schemas or values.
func VariableConsumers(mod *configs.Module, unset map[string]bool) (map[string][]VariableConsumer, error) {
	out := map[string][]VariableConsumer{}
	if mod == nil || len(unset) == 0 {
		return out, nil
	}
	dir := mod.SourceDir
	if dir == "" {
		dir = "."
	}
	if js, _ := filepath.Glob(filepath.Join(dir, "*.tf.json")); len(js) > 0 {
		return out, nil
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.tf"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)

	disqualified := map[string]bool{}
	other := func(expr hcl.Expression, own string) {
		for _, trav := range expr.Variables() {
			if name, ok := varName(trav); ok && unset[name] && name != own {
				disqualified[name] = true
			}
		}
	}
	var walk func(body *hclsyntax.Body, own string)
	walk = func(body *hclsyntax.Body, own string) {
		for _, attr := range body.Attributes {
			other(attr.Expr, own)
		}
		for _, b := range body.Blocks {
			walk(b.Body, own)
		}
	}

	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		f, diags := hclsyntax.ParseConfig(src, path, hcl.InitialPos)
		if diags.HasErrors() {
			return nil, fmt.Errorf("%s: %s", path, diags.Error())
		}
		body, ok := f.Body.(*hclsyntax.Body)
		if !ok {
			return out, nil
		}
		for _, attr := range body.Attributes {
			other(attr.Expr, "")
		}
		for _, b := range body.Blocks {
			switch {
			case b.Type == "resource" && len(b.Labels) == 2:
				res := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: b.Labels[0], Name: b.Labels[1]}
				names := make([]string, 0, len(b.Body.Attributes))
				for name := range b.Body.Attributes {
					names = append(names, name)
				}
				sort.Strings(names)
				for _, name := range names {
					attr := b.Body.Attributes[name]
					if v, ok := exactVariable(attr.Expr, unset); ok {
						out[v] = append(out[v], VariableConsumer{Resource: res, Attribute: name})
						continue
					}
					for _, e := range builtInPlace(attr.Expr) {
						if v, ok := exactVariable(e.value, unset); ok && e.step != nil {
							out[v] = append(out[v], VariableConsumer{Resource: res, Attribute: name, Path: cty.Path{e.step}})
						} else {
							other(e.value, "")
						}
						if e.key != nil {
							other(e.key, "")
						}
					}
				}
				for _, nested := range b.Body.Blocks {
					walk(nested.Body, "")
				}
			case b.Type == "variable" && len(b.Labels) == 1:
				// A variable's own validation reads its value; it is no
				// consumer of it.
				walk(b.Body, b.Labels[0])
			default:
				walk(b.Body, "")
			}
		}
	}
	for name := range disqualified {
		delete(out, name)
	}
	return out, nil
}

// exactVariable is the variable of unset expr is exactly, as var.<name>.
func exactVariable(expr hcl.Expression, unset map[string]bool) (string, bool) {
	st, ok := expr.(*hclsyntax.ScopeTraversalExpr)
	if !ok || len(st.Traversal) != 2 {
		return "", false
	}
	v, ok := varName(st.Traversal)
	return v, ok && unset[v]
}

// placed is one entry of a map or element of a list built in place: its
// index step (nil when its key is not a constant), its key's expression
// for a map entry, and its value's.
type placed struct {
	step  cty.PathStep
	key   hcl.Expression
	value hcl.Expression
}

// builtInPlace is expr's entries when it is a map or list built in place,
// else expr itself, with no step.
func builtInPlace(expr hcl.Expression) []placed {
	switch e := expr.(type) {
	case *hclsyntax.ObjectConsExpr:
		out := make([]placed, 0, len(e.Items))
		for _, item := range e.Items {
			p := placed{key: item.KeyExpr, value: item.ValueExpr}
			if k, diags := item.KeyExpr.Value(nil); !diags.HasErrors() && k.IsKnown() && !k.IsNull() && k.Type() == cty.String {
				p.step = cty.IndexStep{Key: k}
			}
			out = append(out, p)
		}
		return out
	case *hclsyntax.TupleConsExpr:
		out := make([]placed, 0, len(e.Exprs))
		for i, x := range e.Exprs {
			out = append(out, placed{step: cty.IndexStep{Key: cty.NumberIntVal(int64(i))}, value: x})
		}
		return out
	}
	return []placed{{value: expr}}
}

func varName(trav hcl.Traversal) (string, bool) {
	if len(trav) < 2 || trav.RootName() != "var" {
		return "", false
	}
	step, ok := trav[1].(hcl.TraverseAttr)
	if !ok {
		return "", false
	}
	return step.Name, true
}

// LiveValue is one read of a variable's consumer: the argument as the
// provider read it back from the object the pair named. Value is the read
// itself; it never goes into a report.
type LiveValue struct {
	Variable  string
	Address   addrs.AbsResourceInstance
	Attribute string
	Value     cty.Value
	// Read is whether the pair's object was read at all.
	Read bool
}

// Returned is whether the read gave a value: known, not null and not empty.
func (v LiveValue) Returned() bool {
	if !v.Read || v.Value == cty.NilVal {
		return false
	}
	val, _ := v.Value.UnmarkDeep()
	if val.IsNull() || !val.IsWhollyKnown() {
		return false
	}
	ty := val.Type()
	switch {
	case ty == cty.String:
		return val.AsString() != ""
	case ty.IsCollectionType() || ty.IsTupleType():
		return val.LengthInt() > 0
	}
	return true
}

// Text is the value as one string: a string as it is, any other value as
// JSON. "" when nothing was returned.
func (v LiveValue) Text() string {
	if !v.Returned() {
		return ""
	}
	val, _ := v.Value.UnmarkDeep()
	if val.Type().IsPrimitiveType() {
		if s, err := convert.Convert(val, cty.String); err == nil {
			return s.AsString()
		}
	}
	b, err := ctyjson.Marshal(val, val.Type())
	if err != nil {
		return ""
	}
	return string(b)
}

// LiveValues is every paired instance of every variable's consumers, with
// what its read gave for the argument. A variable with a consumer that has
// no instance in the pairs file is left out: the cloud can answer for it
// only when every place its value went is paired. The order is by variable,
// then by the pairs file.
func (p *PairsRatification) LiveValues(consumers map[string][]VariableConsumer) []LiveValue {
	if p == nil {
		return nil
	}
	names := make([]string, 0, len(consumers))
	for name := range consumers {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []LiveValue
	for _, name := range names {
		var these []LiveValue
		complete := true
		for _, c := range consumers[name] {
			found := false
			for _, r := range p.Results {
				if !r.Pair.Addr.Module.IsRoot() || !r.Pair.Addr.Resource.Resource.Equal(c.Resource) {
					continue
				}
				found = true
				lv := LiveValue{Variable: name, Address: r.Pair.Addr, Attribute: c.Where()}
				if live, ok := p.reads[r.Pair.Addr.String()]; ok {
					lv.Read = true
					if live.Type().IsObjectType() && live.Type().HasAttribute(c.Attribute) && !live.IsNull() {
						lv.Value = entryOf(live.GetAttr(c.Attribute), c.Path)
					}
				}
				these = append(these, lv)
			}
			if !found {
				complete = false
			}
		}
		if complete {
			out = append(out, these...)
		}
	}
	return out
}

// entryOf is the entry or element of v that path names, keeping v's
// sensitivity; cty.NilVal when v has no such entry.
func entryOf(v cty.Value, path cty.Path) cty.Value {
	if len(path) == 0 {
		return v
	}
	bare, pvm := v.UnmarkDeepWithPaths()
	if bare.IsNull() || !bare.IsWhollyKnown() {
		return cty.NilVal
	}
	got, err := path.Apply(bare)
	if err != nil {
		return cty.NilVal
	}
	if len(pvm) > 0 {
		got = got.Mark(marks.Sensitive)
	}
	return got
}

// LiveValuesView is [PairsRatification.LiveValues] for the -ids report:
// which reads gave a value, never the value. An instance whose object was
// not read is left out. nil when there is none.
func LiveValuesView(values []LiveValue) []views.LiveImportIDsLiveValue {
	var out []views.LiveImportIDsLiveValue
	for _, v := range values {
		if !v.Read {
			continue
		}
		read := "empty"
		if v.Returned() {
			read = "returned"
		}
		out = append(out, views.LiveImportIDsLiveValue{
			Variable:  v.Variable,
			Address:   v.Address.String(),
			Attribute: v.Attribute,
			Read:      read,
		})
	}
	return out
}

// ConsumerAddresses is the configuration addresses of consumers, for a
// message.
func ConsumerAddresses(consumers []VariableConsumer) string {
	parts := make([]string, 0, len(consumers))
	for _, c := range consumers {
		parts = append(parts, c.Resource.String()+"."+c.Where())
	}
	return strings.Join(parts, ", ")
}
