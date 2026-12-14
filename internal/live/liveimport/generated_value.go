// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/importfill"
	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/internal/providers"
)

// A generated value (no cloud object; its result lives only in the lost
// state) is often still in the cloud: a paired object's argument holds it,
// alone (an SSM parameter's value set to random_password.x.result) or
// inside known text (a bucket name ending in random_id.x.hex). -ids reads
// every paired object, so the value can be read back out of that argument:
// the known text around it removed, and the part left turned into the
// import id the provider accepts ([generatedForms]). The derived id then
// joins the gate as a pair of its own, so the bar's plan holds the value
// and the import block imports it.
//
// A value whose record holds secret material
// ([pkgidentity.TypeIdentity.SecretMaterial]) imports by the secret
// itself. Its id stays in memory: no report, pairs file or import block
// holds it. The import block reads it from a root variable
// ([GeneratedDerivation.Variable]) that -read-variable prints, the way it
// prints a variable whose consumer holds its value.

// PairFromRead is a pair the -ids run derived itself, from a paired
// object's argument; never written to a pairs file. From is
// "read:<address>.<argument>".
const PairFromRead = "read"

// GeneratedDerivation is one generated value and what reading it back
// gave.
type GeneratedDerivation struct {
	Addr addrs.AbsResourceInstance
	// FoundIn and Attribute are the paired object and its argument the
	// value was read from. Unset when no paired object holds it.
	FoundIn   addrs.AbsResourceInstance
	Attribute string
	// ID is the import id. Never in a report or file when Secret.
	ID     string
	Secret bool
	// Variable is the root variable a secret's import block reads its id
	// from.
	Variable string
	// Error says why no id was derived; "" when one was.
	Error string
}

// FoundInText is "<address>.<argument>", or "".
func (g GeneratedDerivation) FoundInText() string {
	if g.Attribute == "" {
		return ""
	}
	return g.FoundIn.String() + "." + g.Attribute
}

// generatedValueVariable is the root variable a secret generated value's
// import block reads: import_ and the address with every character an
// identifier cannot hold as "_".
func generatedValueVariable(addr addrs.AbsResourceInstance) string {
	return "import_" + nonIdent.ReplaceAllString(addr.String(), "_")
}

var nonIdent = regexp.MustCompile(`[^A-Za-z0-9_]+`)

// liveLogVariables are the settings that send provider or core logs
// somewhere. A secret's import goes through its provider, and a provider's
// debug log can carry the id, so no secret is derived with any of them set.
var liveLogVariables = []string{"TF_LOG", "TF_LOG_CORE", "TF_LOG_PROVIDER", "TF_LOG_PATH"}

// liveLogSet is the first of [liveLogVariables] set, or "".
func liveLogSet() string {
	for _, env := range liveLogVariables {
		if os.Getenv(env) != "" {
			return env
		}
	}
	return ""
}

// consumerFit is one paired argument that holds a generated value. attr is
// where in the object, as configuration spells it ([VariableConsumer.Where]).
type consumerFit struct {
	at   addrs.AbsResourceInstance
	attr string
	id   string
	why  string
	// sensitive is whether the provider's schema marks the value where it
	// is held.
	sensitive bool
}

// holderLeaf is one place in a resource block an argument's value sits: an
// argument at the top or in nested blocks, or an entry of a map or element
// of a list such an argument builds in place, at any depth, each with a
// key or index the configuration spells as a constant.
type holderLeaf struct {
	blocks []string
	attr   string
	path   cty.Path
	expr   hclsyntax.Expression
}

// holderLeaves is every [holderLeaf] of body, in a stable order: the
// arguments by name, each before its entries, then the nested blocks of the
// resource's own schema (no labels, none of the language's own blocks).
func holderLeaves(body *hclsyntax.Body, blocks []string) []holderLeaf {
	names := make([]string, 0, len(body.Attributes))
	for name := range body.Attributes {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []holderLeaf
	for _, name := range names {
		if len(blocks) == 0 && metaArguments[name] {
			continue
		}
		var walk func(expr hclsyntax.Expression, path cty.Path)
		walk = func(expr hclsyntax.Expression, path cty.Path) {
			out = append(out, holderLeaf{blocks: blocks, attr: name, path: path, expr: expr})
			switch expr.(type) {
			case *hclsyntax.ObjectConsExpr, *hclsyntax.TupleConsExpr:
			default:
				return
			}
			for _, e := range builtInPlace(expr) {
				value, ok := e.value.(hclsyntax.Expression)
				if e.step == nil || !ok {
					continue
				}
				walk(value, append(path.Copy(), e.step))
			}
		}
		walk(body.Attributes[name].Expr, nil)
	}
	for _, nested := range body.Blocks {
		if len(nested.Labels) > 0 || languageBlocks[nested.Type] {
			continue
		}
		out = append(out, holderLeaves(nested.Body, append(append([]string(nil), blocks...), nested.Type))...)
	}
	return out
}

// heldValue is the value h's read holds at use, with the sensitivity its
// provider's schema gives it there, or why the read gives no one value.
// When the read carries no entry at a map key the configuration names, the
// object is read once more with that key named in the prior state, for a
// provider that returns a map's entries only when the prior names them (the
// class the metadata seed answers for labels); a value read that way is
// taken only when it is not the empty placeholder the prior named.
func heldValue(ctx context.Context, h *held, use VariableConsumer) (cty.Value, string) {
	val, why := readUse(markedBySchema(h.schema, h.obj.live), use)
	if why != "" {
		return cty.NilVal, fmt.Sprintf("The read of %s gives no one value at %s.", h.addr, use.Where())
	}
	if val != cty.NilVal || h.provider == nil {
		return val, ""
	}
	prior, ok := seedEntry(h.obj.live, use)
	if !ok {
		return cty.NilVal, ""
	}
	read := h.provider.ReadResource(ctx, providers.ReadResourceRequest{
		TypeName:      h.addr.Resource.Resource.Type,
		PriorState:    prior,
		Private:       h.obj.private,
		PriorIdentity: h.obj.identity,
	})
	if read.Diagnostics.HasErrors() || read.NewState == cty.NilVal || read.NewState.IsNull() {
		return cty.NilVal, ""
	}
	again, _ := read.NewState.UnmarkDeep()
	val, why = readUse(markedBySchema(h.schema, again), use)
	if why != "" {
		return cty.NilVal, fmt.Sprintf("The read of %s gives no one value at %s.", h.addr, use.Where())
	}
	return val, ""
}

// markedBySchema is live with the sensitivity schema gives each value.
func markedBySchema(schema providers.Schema, live cty.Value) cty.Value {
	if live == cty.NilVal || schema.Block == nil {
		return live
	}
	if pvm := schema.Block.ValueMarks(live, nil, nil); len(pvm) > 0 {
		return live.MarkWithPaths(pvm)
	}
	return live
}

// seedEntry is live with use's map entry named, holding "", when use is one
// entry of a map of strings the read left out; ok false otherwise.
func seedEntry(live cty.Value, use VariableConsumer) (cty.Value, bool) {
	if len(use.Path) != 1 {
		return cty.NilVal, false
	}
	ix, ok := use.Path[0].(cty.IndexStep)
	if !ok || ix.Key.IsMarked() || ix.Key.Type() != cty.String {
		return cty.NilVal, false
	}
	return seedAt(live, append(append([]string(nil), use.Blocks...), use.Attribute), ix.Key.AsString())
}

// seedAt is v with key named in the map names leads to, down nested block
// instances: every instance of a block held as a list or set.
func seedAt(v cty.Value, names []string, key string) (cty.Value, bool) {
	if v == cty.NilVal || v.IsMarked() || !v.IsKnown() {
		return cty.NilVal, false
	}
	ty := v.Type()
	if len(names) == 0 {
		if !ty.IsMapType() || !ty.ElementType().Equals(cty.String) {
			return cty.NilVal, false
		}
		entries := map[string]cty.Value{}
		if !v.IsNull() {
			if !v.IsWhollyKnown() {
				return cty.NilVal, false
			}
			entries = v.AsValueMap()
			if entries == nil {
				entries = map[string]cty.Value{}
			}
		}
		if _, there := entries[key]; there {
			return cty.NilVal, false
		}
		entries[key] = cty.StringVal("")
		return cty.MapVal(entries), true
	}
	if v.IsNull() {
		return cty.NilVal, false
	}
	switch {
	case ty.IsObjectType():
		if !ty.HasAttribute(names[0]) {
			return cty.NilVal, false
		}
		attrs := v.AsValueMap()
		next, ok := seedAt(attrs[names[0]], names[1:], key)
		if !ok {
			return cty.NilVal, false
		}
		attrs[names[0]] = next
		return cty.ObjectVal(attrs), true
	case ty.IsListType() || ty.IsSetType():
		elems := v.AsValueSlice()
		seeded := false
		for i, e := range elems {
			if next, ok := seedAt(e, names, key); ok {
				elems[i], seeded = next, true
			}
		}
		if !seeded {
			return cty.NilVal, false
		}
		if ty.IsListType() {
			return cty.ListVal(elems), true
		}
		return cty.SetVal(elems), true
	}
	return cty.NilVal, false
}

// valueText is v as one string, marks dropped: a primitive's text, and
// false for anything else or an empty string.
func valueText(v cty.Value) (string, bool) {
	if v == cty.NilVal {
		return "", false
	}
	v, _ = v.UnmarkDeep()
	if v.IsNull() || !v.IsKnown() || !v.Type().IsPrimitiveType() {
		return "", false
	}
	s, err := convert.Convert(v, cty.String)
	if err != nil || s.AsString() == "" {
		return "", false
	}
	return s.AsString(), true
}

// deriveGenerated reads every declared generated value back out of the
// paired objects in holds whose arguments hold it, sorted by address.
// paired is the pairs file's own pairs by address: a value already paired
// is checked against what the read gives.
func deriveGenerated(ctx context.Context, cfg *configs.Config, holds []*held, paired map[string]Pair) []GeneratedDerivation {
	if cfg == nil {
		return nil
	}
	fits := map[string][]consumerFit{}
	gens := map[string]addrs.AbsResourceInstance{}
	for _, h := range holds {
		if recordBackedType(h.addr.Resource.Resource.Type) {
			continue
		}
		inst, why := staticeval.ForInstance(ctx, cfg, h.addr)
		if why != "" || inst.Resource == nil || inst.Module == nil || inst.Module.StaticEvaluator == nil {
			continue
		}
		body, ok := inst.Resource.Config.(*hclsyntax.Body)
		if !ok {
			continue
		}
		for _, leaf := range holderLeaves(body, nil) {
			p, ok := argumentPattern(ctx, inst, h.addr, leaf.expr)
			if !ok {
				continue
			}
			key := p.gen.String()
			gens[key] = p.gen
			use := VariableConsumer{Resource: h.addr.Resource.Resource, Blocks: leaf.blocks, Attribute: leaf.attr, Path: leaf.path}
			fit := consumerFit{at: h.addr, attr: use.Where()}
			val, why := heldValue(ctx, h, use)
			live, returned := valueText(val)
			switch {
			case why != "":
				fit.why = why
			case !returned:
				fit.why = fmt.Sprintf("The read of %s gave %s no value.", h.addr, fit.attr)
			case p.form == nil || p.form.importID == nil:
				fit.why = fmt.Sprintf("%s has no import id this can compute from %s.", p.gen.Resource.Resource.Type, p.attr)
			default:
				if _, fits := p.fit(live); !fits {
					fit.why = fmt.Sprintf("%s's %s does not fit %s.", h.addr, fit.attr, p.text)
				} else if id, ok := p.importID(live); ok {
					fit.id, fit.sensitive = id, val.IsMarked()
				} else {
					fit.why = fmt.Sprintf("The part of %s's %s that is %s gives no import id.", h.addr, fit.attr, p.text)
				}
			}
			fits[key] = append(fits[key], fit)
		}
	}
	// Every declared generated value with no paired object holding it is
	// listed too, with why.
	for _, addr := range declaredGenerated(ctx, cfg) {
		if _, ok := gens[addr.String()]; !ok {
			gens[addr.String()] = addr
		}
	}

	keys := make([]string, 0, len(gens))
	for k := range gens {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	logSet := liveLogSet()
	var out []GeneratedDerivation
	for _, k := range keys {
		addr := gens[k]
		g := GeneratedDerivation{Addr: addr, Secret: secretMaterialType(addr.Resource.Resource.Type)}
		var got *consumerFit
		var firstWhy string
		for i := range fits[k] {
			f := &fits[k][i]
			if f.id == "" {
				if firstWhy == "" {
					firstWhy = f.why
				}
				continue
			}
			if got == nil {
				got = f
				continue
			}
			if f.id != got.id {
				g.FoundIn, g.Attribute = got.at, got.attr
				g.Error = fmt.Sprintf("%s.%s and %s.%s hold different values.", got.at, got.attr, f.at, f.attr)
				got = nil
				break
			}
		}
		switch {
		case g.Error != "":
		case got == nil && firstWhy != "":
			g.Error = firstWhy
		case got == nil:
			g.Error = "No matched resource has an argument that holds it."
		case (g.Secret || got.sensitive) && logSet != "":
			g.FoundIn, g.Attribute = got.at, got.attr
			g.Error = fmt.Sprintf("%s is set, and a provider's log can carry an import id, so the value is not read; unset it and run again.", logSet)
		default:
			g.FoundIn, g.Attribute, g.ID = got.at, got.attr, got.id
			// A value the provider marks sensitive where it is held is kept
			// as a secret's is, whatever its type.
			g.Secret = g.Secret || got.sensitive
			if g.Secret {
				if !addr.Module.IsRoot() {
					g.ID, g.Error = "", "It is in a module, and only a root variable can carry its import id."
					break
				}
				g.Variable = generatedValueVariable(addr)
				if why := variableTaken(cfg, g.Variable); why != "" {
					g.ID, g.Variable, g.Error = "", "", why
				}
			}
		}
		p, isPaired := paired[k]
		if isPaired && g.Error != "" {
			// The pairs file names it, and no paired object gives another
			// value: the pair stands, with nothing to report.
			continue
		}
		if isPaired && p.ID != g.ID {
			if g.Secret || p.ValueFrom != "" {
				g.Error = fmt.Sprintf("The pairs file names another id than the value %s holds.", g.FoundInText())
			} else {
				g.Error = fmt.Sprintf("The pairs file names id %q, and %s gives %q.", p.ID, g.FoundInText(), g.ID)
			}
			g.ID, g.Variable = "", ""
		}
		out = append(out, g)
	}
	return out
}

// argumentPattern is expr as a pattern around one generated value, when
// expr is a reference to it or a template whose other parts are known
// text.
func argumentPattern(ctx context.Context, inst staticeval.Instance, addr addrs.AbsResourceInstance, expr hclsyntax.Expression) (*namePattern, bool) {
	parts := []hclsyntax.Expression{expr}
	switch e := expr.(type) {
	case *hclsyntax.TemplateExpr:
		parts = e.Parts
	case *hclsyntax.TemplateWrapExpr:
		parts = []hclsyntax.Expression{e.Wrapped}
	}
	var re, text strings.Builder
	var out *namePattern
	for _, part := range parts {
		if gen, attr, isGen := generatedReference(inst.Module, addr.Module, part); isGen {
			if out != nil {
				return nil, false
			}
			out = &namePattern{gen: gen, attr: attr, arg: generatedArgs(ctx, inst.Module, gen)}
			pat := ".+"
			if f, ok := generatedForms[gen.Resource.Resource.Type][attr]; ok {
				out.form = &f
				pat = f.pattern(out.arg)
			}
			re.WriteString("(" + pat + ")")
			text.WriteString("<" + gen.String() + "." + attr + ">")
			continue
		}
		s, ok := namePartString(ctx, inst, part)
		if !ok {
			return nil, false
		}
		re.WriteString(regexp.QuoteMeta(s))
		text.WriteString(s)
	}
	if out == nil {
		return nil, false
	}
	compiled, err := regexp.Compile("^" + re.String() + "$")
	if err != nil {
		return nil, false
	}
	out.re, out.text = compiled, text.String()
	return out, true
}

// declaredGenerated is every instance of a root-module generated-value
// block with no count or for_each.
func declaredGenerated(ctx context.Context, cfg *configs.Config) []addrs.AbsResourceInstance {
	if cfg == nil || cfg.Module == nil {
		return nil
	}
	var out []addrs.AbsResourceInstance
	for _, rc := range cfg.Module.ManagedResources {
		if rc.Count != nil || rc.ForEach != nil || !recordBackedType(rc.Type) {
			continue
		}
		if _, ok := generatedForms[rc.Type]; !ok {
			continue
		}
		out = append(out, rc.Addr().Instance(addrs.NoKey).Absolute(addrs.RootModuleInstance))
	}
	return out
}

// variableTaken says why name cannot carry an import id: a variable of that
// name is declared in a file -imports-out did not write.
func variableTaken(cfg *configs.Config, name string) string {
	if cfg == nil || cfg.Module == nil {
		return ""
	}
	v, ok := cfg.Module.Variables[name]
	if !ok {
		return ""
	}
	if src, err := os.ReadFile(v.DeclRange.Filename); err == nil && strings.HasPrefix(string(src), ImportsHeader) {
		return ""
	}
	return fmt.Sprintf("Variable %q is already declared in %s, so the import block cannot read the value through it.", name, v.DeclRange.Filename)
}

// fillImported is obj with the arguments its import cannot carry taken
// from the block's static arguments, where obj's value fits them
// ([importfill]).
func fillImported(ctx context.Context, decl DeclaredCheck, typeName string, attrTypes map[string]cty.Type, obj cty.Value) cty.Value {
	if !importfill.Has(typeName) || decl.Instance.Resource == nil || decl.Instance.Module == nil {
		return obj
	}
	inst := decl.Instance
	return importfill.Fill(typeName, obj, func(name string) (cty.Value, bool) {
		ty, ok := attrTypes[name]
		if !ok || !ty.IsPrimitiveType() {
			return cty.NilVal, false
		}
		s, why := staticeval.ArgumentScoped(ctx, inst.Module, inst.Resource, name, inst.Rep)
		if why != "" {
			return cty.NilVal, false
		}
		v, err := convert.Convert(cty.StringVal(s), ty)
		if err != nil {
			return cty.NilVal, false
		}
		return v, true
	})
}

// RecoveredView is the derivations for the -ids report: never a secret's
// id.
func RecoveredView(gens []GeneratedDerivation) []views.LiveImportIDsRecovered {
	var out []views.LiveImportIDsRecovered
	for _, g := range gens {
		v := views.LiveImportIDsRecovered{Address: g.Addr.String(), Secret: g.Secret, Error: g.Error}
		if g.Attribute != "" {
			v.FoundIn = &views.LiveImportIDsFoundIn{Address: g.FoundIn.String(), Attribute: g.Attribute}
		}
		if g.Error == "" {
			if g.Secret {
				v.ImportIDVariable = g.Variable
			} else {
				v.ImportID = g.ID
			}
		}
		out = append(out, v)
	}
	return out
}

// hideSecret is s with every occurrence of secret replaced.
func hideSecret(s, secret string) string {
	if secret == "" {
		return s
	}
	return strings.ReplaceAll(s, secret, "(sensitive value)")
}

// DerivedValues is a [LiveValue] for each secret generated value the run
// read back: its variable, the object and argument that hold it, and the
// import id as the value. [LiveValuesView] lists them beside the
// variables whose consumers hold their values; the value never leaves
// memory but through -read-variable.
func (p *PairsRatification) DerivedValues() []LiveValue {
	if p == nil {
		return nil
	}
	var out []LiveValue
	for _, g := range p.Derived {
		if g.Variable == "" || g.Error != "" {
			continue
		}
		out = append(out, LiveValue{Variable: g.Variable, Address: g.FoundIn, Attribute: g.Attribute, Value: cty.StringVal(g.ID), Read: true})
	}
	return out
}

// DerivedVariable is the secret generated value whose import block reads
// variable name.
func (p *PairsRatification) DerivedVariable(name string) (GeneratedDerivation, bool) {
	if p == nil || name == "" {
		return GeneratedDerivation{}, false
	}
	for _, g := range p.Derived {
		if g.Variable == name && g.Error == "" {
			return g, true
		}
	}
	return GeneratedDerivation{}, false
}
