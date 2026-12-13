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

// consumerFit is one paired argument that holds a generated value.
type consumerFit struct {
	at   addrs.AbsResourceInstance
	attr string
	id   string
	why  string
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
		names := make([]string, 0, len(body.Attributes))
		for name := range body.Attributes {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			p, ok := argumentPattern(ctx, inst, h.addr, body.Attributes[name].Expr)
			if !ok {
				continue
			}
			key := p.gen.String()
			gens[key] = p.gen
			fit := consumerFit{at: h.addr, attr: name}
			live, returned := liveText(h.obj.live, name)
			switch {
			case !returned:
				fit.why = fmt.Sprintf("The read of %s gave %s no value.", h.addr, name)
			case p.form == nil || p.form.importID == nil:
				fit.why = fmt.Sprintf("%s has no import id this can compute from %s.", p.gen.Resource.Resource.Type, p.attr)
			default:
				if _, fits := p.fit(live); !fits {
					fit.why = fmt.Sprintf("%s's %s does not fit %s.", h.addr, name, p.text)
				} else if id, ok := p.importID(live); ok {
					fit.id = id
				} else {
					fit.why = fmt.Sprintf("The part of %s's %s that is %s gives no import id.", h.addr, name, p.text)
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
	var logSet string
	for _, env := range liveLogVariables {
		if os.Getenv(env) != "" {
			logSet = env
			break
		}
	}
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
		case g.Secret && logSet != "":
			g.FoundIn, g.Attribute = got.at, got.attr
			g.Error = fmt.Sprintf("%s is set, and a provider's log can carry an import id, so the value is not read; unset it and run again.", logSet)
		default:
			g.FoundIn, g.Attribute, g.ID = got.at, got.attr, got.id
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
			if g.Secret {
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

// liveText is obj's attr as one string, marks dropped.
func liveText(obj cty.Value, attr string) (string, bool) {
	if obj == cty.NilVal || obj.IsNull() || !obj.Type().IsObjectType() || !obj.Type().HasAttribute(attr) {
		return "", false
	}
	v, _ := obj.GetAttr(attr).UnmarkDeep()
	if v.IsNull() || !v.IsKnown() || !v.Type().IsPrimitiveType() {
		return "", false
	}
	s, err := convert.Convert(v, cty.String)
	if err != nil || s.AsString() == "" {
		return "", false
	}
	return s.AsString(), true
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
