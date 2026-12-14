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
// object the pair imports carries the value the last apply sent, whatever
// else in the configuration reads the variable. The -ids
// report says which of those reads came back with a value, and
// -read-variable prints one.

// VariableConsumer is a root-module resource argument whose whole
// expression is one variable.
type VariableConsumer struct {
	// Resource is the resource block, as "type.name".
	Resource addrs.Resource
	// Blocks is the nested blocks the argument sits in, outermost first,
	// when it is inside one (admin_key { public_key = var.k }). Empty for
	// an argument at the top of the resource.
	Blocks    []string
	Attribute string
	// Path is the map entry or list element of the argument that is the
	// variable, when the argument is a map or list built in place (data =
	// { token = var.t }): one index step. Empty when the whole argument is.
	Path cty.Path
	// Single is set when the argument is a list holding the variable and
	// nothing else ([var.x]): the live list or set holds exactly one
	// element, and that element is the value.
	Single bool
	// Type is the variable's declared type; the value read converts to it.
	// cty.NilType or cty.DynamicPseudoType when it declares none.
	Type cty.Type
}

// Where is the argument, with its blocks and its entry or element, as
// configuration spells it: data["token"], admin_key.public_key, or the
// argument's name alone.
func (c VariableConsumer) Where() string {
	out := c.Attribute
	if len(c.Blocks) > 0 {
		out = strings.Join(c.Blocks, ".") + "." + out
	}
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

// VariableConsumers is [VariableUses]'s readable uses alone.
func VariableConsumers(mod *configs.Module, unset map[string]bool) (map[string][]VariableConsumer, error) {
	uses, err := VariableUses(mod, unset)
	return uses.Readable, err
}

// VariableUsesResult is each variable's readable uses and its other readers.
type VariableUsesResult struct {
	// Readable maps a variable to the arguments a read of a live object
	// gives its value from: a managed resource's argument whose expression
	// is exactly var.<name>, a list holding var.<name> alone, or an entry
	// of a map or an element of a list such an argument builds in place
	// whose expression is exactly var.<name>.
	Readable map[string][]VariableConsumer
	// Others maps a variable to the places that read it in any other way,
	// sorted: output.o, local.l, module.m, provider.p, var.w (another
	// variable's default or validation), or a resource's address and
	// argument when the variable is part of a larger expression there or
	// sits in one of the language's own blocks.
	Others map[string][]string
}

// VariableUses finds, for each variable named in unset, the uses of it in
// the root module a read of a live object gives its value from, and every
// other place that reads it. A readable use is an argument at the top of a
// managed resource or in its nested blocks, each a plain block of the
// resource's own schema (no labels, and none of the language's own blocks:
// lifecycle, provisioner, connection, dynamic).
//
// The other readers have no bearing on a read back: an argument that is
// exactly the variable on a live object holds the value the last apply
// gave the variable, whatever else reads it. They are listed so a refusal
// can name them. Inventing or deriving a value is a different question,
// where every reader counts; the generated-value derivation answers it with
// its own walk ([consumersOf]).
//
// A root holding a .tf.json file gives nothing for any variable, since this
// reads no references from it. It reads the root's .tf files only, so it
// answers without provider schemas or values.
func VariableUses(mod *configs.Module, unset map[string]bool) (VariableUsesResult, error) {
	out := map[string][]VariableConsumer{}
	others := map[string][]string{}
	result := VariableUsesResult{Readable: out, Others: others}
	if mod == nil || len(unset) == 0 {
		return result, nil
	}
	dir := mod.SourceDir
	if dir == "" {
		dir = "."
	}
	if js, _ := filepath.Glob(filepath.Join(dir, "*.tf.json")); len(js) > 0 {
		return result, nil
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.tf"))
	if err != nil {
		return VariableUsesResult{}, err
	}
	sort.Strings(files)

	other := func(expr hcl.Expression, own, where string) {
		for _, trav := range expr.Variables() {
			if name, ok := varName(trav); ok && unset[name] && name != own {
				for _, had := range others[name] {
					if had == where {
						return
					}
				}
				others[name] = append(others[name], where)
			}
		}
	}
	var walk func(body *hclsyntax.Body, own, where string)
	walk = func(body *hclsyntax.Body, own, where string) {
		for _, attr := range body.Attributes {
			other(attr.Expr, own, where)
		}
		for _, b := range body.Blocks {
			walk(b.Body, own, where)
		}
	}

	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			return VariableUsesResult{}, err
		}
		f, diags := hclsyntax.ParseConfig(src, path, hcl.InitialPos)
		if diags.HasErrors() {
			return VariableUsesResult{}, fmt.Errorf("%s: %s", path, diags.Error())
		}
		body, ok := f.Body.(*hclsyntax.Body)
		if !ok {
			return result, nil
		}
		for name, attr := range body.Attributes {
			other(attr.Expr, "", name)
		}
		for _, b := range body.Blocks {
			switch {
			case b.Type == "resource" && len(b.Labels) == 2:
				res := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: b.Labels[0], Name: b.Labels[1]}
				add := func(v string, c VariableConsumer) {
					if decl, ok := mod.Variables[v]; ok && decl != nil {
						c.Type = decl.ConstraintType
					}
					for _, had := range out[v] {
						if had.Resource.Equal(c.Resource) && had.Where() == c.Where() && had.Single == c.Single {
							return
						}
					}
					out[v] = append(out[v], c)
				}
				var uses func(body *hclsyntax.Body, blocks []string)
				uses = func(body *hclsyntax.Body, blocks []string) {
					names := make([]string, 0, len(body.Attributes))
					for name := range body.Attributes {
						names = append(names, name)
					}
					sort.Strings(names)
					for _, name := range names {
						attr := body.Attributes[name]
						here := VariableConsumer{Resource: res, Blocks: blocks, Attribute: name}
						where := res.String() + "." + here.Where()
						if len(blocks) == 0 && metaArguments[name] {
							other(attr.Expr, "", where)
							continue
						}
						if v, ok := exactVariable(attr.Expr, unset); ok {
							add(v, here)
							continue
						}
						if v, ok := onlyVariable(attr.Expr, unset); ok {
							here.Single = true
							add(v, here)
							continue
						}
						for _, e := range builtInPlace(attr.Expr) {
							if v, ok := exactVariable(e.value, unset); ok && e.step != nil {
								add(v, VariableConsumer{Resource: res, Blocks: blocks, Attribute: name, Path: cty.Path{e.step}})
							} else {
								other(e.value, "", where)
							}
							if e.key != nil {
								other(e.key, "", where)
							}
						}
					}
					for _, nested := range body.Blocks {
						if len(nested.Labels) > 0 || languageBlocks[nested.Type] {
							walk(nested.Body, "", res.String()+"."+strings.Join(append(append([]string(nil), blocks...), nested.Type), "."))
							continue
						}
						uses(nested.Body, append(append([]string(nil), blocks...), nested.Type))
					}
				}
				uses(b.Body, nil)
			case b.Type == "variable" && len(b.Labels) == 1:
				// A variable's own validation reads its value; it is no
				// reader of it.
				walk(b.Body, b.Labels[0], "var."+b.Labels[0])
			case b.Type == "locals":
				for name, attr := range b.Body.Attributes {
					other(attr.Expr, "", "local."+name)
				}
				for _, nested := range b.Body.Blocks {
					walk(nested.Body, "", "locals")
				}
			default:
				walk(b.Body, "", strings.Join(append([]string{b.Type}, b.Labels...), "."))
			}
		}
	}
	for name := range others {
		sort.Strings(others[name])
	}
	return result, nil
}

// languageBlocks are the blocks inside a resource that belong to the
// language rather than to the resource's schema: an argument in one is
// never on the live object.
var languageBlocks = map[string]bool{"lifecycle": true, "provisioner": true, "connection": true, "dynamic": true}

// metaArguments are the arguments at the top of a resource that belong to
// the language: none is on the live object.
var metaArguments = map[string]bool{"count": true, "for_each": true, "depends_on": true, "provider": true}

// onlyVariable is the variable of unset expr is a list of and nothing
// else, as [var.<name>].
func onlyVariable(expr hcl.Expression, unset map[string]bool) (string, bool) {
	t, ok := expr.(*hclsyntax.TupleConsExpr)
	if !ok || len(t.Exprs) != 1 {
		return "", false
	}
	return exactVariable(t.Exprs[0], unset)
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
	// Reason, when set, is why the object that was read gives no one value
	// for the argument (several block instances that disagree, a list of
	// more than one, a type the variable does not take). Value is then
	// cty.NilVal.
	Reason string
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

// LiveValues is every paired instance of every variable's readable uses,
// with what its read gave for the argument. Each paired use holds the value
// the last apply gave the variable, so one is enough to read it, and a use
// whose resource the pairs file does not name has no bearing on the others.
// The order is by variable, then by the pairs file.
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
		for _, c := range consumers[name] {
			for _, r := range p.Results {
				if !r.Pair.Addr.Module.IsRoot() || !r.Pair.Addr.Resource.Resource.Equal(c.Resource) {
					continue
				}
				lv := LiveValue{Variable: name, Address: r.Pair.Addr, Attribute: c.Where()}
				if live, ok := p.reads[r.Pair.Addr.String()]; ok {
					lv.Read = true
					lv.Value, lv.Reason = readUse(live, c)
				}
				out = append(out, lv)
			}
		}
	}
	return out
}

// readUse is the value live, a read of c's resource, holds for c, keeping
// its sensitivity. It goes down c's nested blocks: a block the read holds
// as one object, or as a list or set of instances, each of which is read;
// instances that agree give their value, and instances that differ give a
// reason and no value. A list holding only the variable gives the one
// element of the live list or set. The value converts to the variable's
// declared type, else a reason. cty.NilVal and no reason when the read
// carries nothing for the argument.
func readUse(live cty.Value, c VariableConsumer) (cty.Value, string) {
	first := c.Attribute
	if len(c.Blocks) > 0 {
		first = c.Blocks[0]
	}
	if live == cty.NilVal || !live.Type().IsObjectType() || !live.Type().HasAttribute(first) {
		return cty.NilVal, ""
	}
	bare, pvm := live.UnmarkDeepWithPaths()
	if bare.IsNull() || !bare.IsKnown() {
		return cty.NilVal, ""
	}
	// The marks on the argument, or on the object as a whole, are kept here
	// and put back on the value returned: a secret read from a list or a
	// nested block stays marked on the way out.
	kept := cty.NewValueMarks()
	for _, pm := range pvm {
		if len(pm.Path) == 0 {
			kept = cty.NewValueMarks(kept, pm.Marks)
		} else if step, ok := pm.Path[0].(cty.GetAttrStep); ok && step.Name == first {
			kept = cty.NewValueMarks(kept, pm.Marks)
		}
	}
	where := c.Resource.String() + "." + c.Where()

	// The block instances the argument is read from, level by level.
	instances := []cty.Value{bare}
	for _, name := range c.Blocks {
		var next []cty.Value
		for _, in := range instances {
			if in.Type().IsObjectType() && in.Type().HasAttribute(name) {
				next = append(next, blockInstances(in.GetAttr(name))...)
			}
		}
		if len(next) == 0 {
			return cty.NilVal, ""
		}
		instances = next
	}
	var values []cty.Value
	for _, in := range instances {
		if in.Type().IsObjectType() && in.Type().HasAttribute(c.Attribute) {
			values = append(values, in.GetAttr(c.Attribute))
		}
	}

	var read []cty.Value
	for _, marked := range values {
		v, vm := marked.Unmark()
		kept = cty.NewValueMarks(kept, vm)
		if !v.IsWhollyKnown() {
			return cty.NilVal, ""
		}
		switch {
		case v.IsNull():
		case c.Single:
			ty := v.Type()
			if !ty.IsListType() && !ty.IsSetType() && !ty.IsTupleType() {
				return cty.NilVal, fmt.Sprintf("The code sets %s to a list holding the variable alone, and the live object holds a value that is no list there.", where)
			}
			if n := v.LengthInt(); n != 1 {
				return cty.NilVal, fmt.Sprintf("The code sets %s to a list holding the variable alone, and the live object holds %d values there, so no one of them is the variable's.", where, n)
			}
			v = v.AsValueSlice()[0]
		case len(c.Path) > 0:
			e, err := c.Path.Apply(v)
			if err != nil {
				e = cty.NilVal
			}
			v = e
		}
		read = append(read, v)
	}
	if len(read) == 0 {
		return cty.NilVal, ""
	}
	got := read[0]
	for _, v := range read[1:] {
		if (got == cty.NilVal) != (v == cty.NilVal) || (got != cty.NilVal && !got.RawEquals(v)) {
			return cty.NilVal, fmt.Sprintf("The live object holds %d %s blocks with different values for %s, so no one of them is the variable's.", len(read), strings.Join(c.Blocks, "."), c.Attribute)
		}
	}
	if got == cty.NilVal || got.IsNull() {
		return cty.NilVal, ""
	}
	if c.Type != cty.NilType && c.Type != cty.DynamicPseudoType {
		conv, err := convert.Convert(got, c.Type)
		if err != nil {
			return cty.NilVal, fmt.Sprintf("The live object holds a %s at %s, and the variable is declared %s: %s.", got.Type().FriendlyName(), where, c.Type.FriendlyName(), errText(err))
		}
		got = conv
	}
	if len(kept) > 0 {
		got = got.WithMarks(kept)
	}
	return got, ""
}

// blockInstances is a nested block as the read holds it: one object, or
// the objects of a list, set or map of them. A null block is none. The
// block's own marks go onto each instance, so they reach the argument read
// from it.
func blockInstances(marked cty.Value) []cty.Value {
	v, vm := marked.Unmark()
	if v.IsNull() || !v.IsKnown() {
		return nil
	}
	ty := v.Type()
	switch {
	case ty.IsObjectType():
		return []cty.Value{v.WithMarks(vm)}
	case ty.IsListType() || ty.IsSetType() || ty.IsTupleType() || ty.IsMapType():
		var out []cty.Value
		for it := v.ElementIterator(); it.Next(); {
			_, e := it.Element()
			if !e.IsNull() {
				out = append(out, e.WithMarks(vm))
			}
		}
		return out
	}
	return nil
}

// errText is err's text without a trailing full stop.
func errText(err error) string {
	return strings.TrimSuffix(err.Error(), ".")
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
