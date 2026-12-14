// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/instances"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/pkg/adoption"
	pkgidentity "github.com/intentius/choudoufu/pkg/identity"
)

// A name built from known text and a generated value (walk 3: the uploads
// bucket "${local.name}-orders-uploads-${random_id.uploads_suffix.hex}").
//
// The generated value lived only in the lost state, so the name does not
// render and no content match can be made on it. What does render is the
// rest of it: the text around the generated part, and the shape the
// generated part takes. A listed object whose import id fits that pattern
// is a candidate; exactly one fit pairs as a content match does
// ([pairing.settle]: one to one or nothing, an object in the way never
// pairs), and several fits are candidates for the person.
//
// The generated part is found without naming a type: it is a reference to
// a managed resource whose type has no cloud object ([recordBackedType],
// the row tools/row-gen derives), which a plan cannot know without the
// lost state. How its attribute appears in a name, and how the provider's
// import id is computed from what appears, is data: [generatedForms]. An
// attribute with no row there still fits any non-empty text, and derives
// no import.
//
// Once the object pairs, the generated value's own import id is read back
// out of the name ([pairing.deriveGenerated]) and written as its pair, so
// -imports-out imports it and the plan keeps the name.

// generatedArg answers one argument of the generated value's block: its
// static value, or ok false when the block does not set it or it does not
// evaluate.
type generatedArg func(name string) (string, bool)

// generatedForm is how one attribute of a generated value appears inside a
// name, and how its provider's import id is computed from it.
type generatedForm struct {
	// pattern is a regular expression, without anchors or groups, that
	// the attribute's value matches given the block's arguments.
	pattern func(arg generatedArg) string
	// importID is the import id the provider accepts for the value that
	// appears, or ok false when it has none.
	importID func(value string, arg generatedArg) (string, bool)
}

// generatedForms is the hashicorp/random provider's own statement of its
// outputs and imports (registry docs and schema, provider 3.9.0, the
// version live/logical-schemas.json measures). Keyed by type, then
// attribute. A type here with no import (random_pet) still gives its shape.
var generatedForms = map[string]map[string]generatedForm{
	// random_id: byte_length random bytes, with prefix (if set) in front
	// of hex, dec, b64_url and b64_std. Import: "b64_url", or
	// "prefix,b64_url" when a prefix is set.
	"random_id": {
		"hex":     {pattern: randomIDPattern("[0-9a-f]", 2, 1), importID: randomIDImport(hex.DecodeString)},
		"b64_url": {pattern: randomIDPattern("[A-Za-z0-9_-]", 4, 3), importID: randomIDImport(base64.RawURLEncoding.DecodeString)},
		"b64_std": {pattern: func(arg generatedArg) string { return prefixPattern(arg) + `[A-Za-z0-9+/]+={0,2}` }, importID: randomIDImport(base64.StdEncoding.DecodeString)},
		"dec":     {pattern: func(arg generatedArg) string { return prefixPattern(arg) + `[0-9]+` }, importID: randomIDImport(decBytes)},
	},
	// random_password: length characters. Import: the password itself,
	// which is the secret; [GeneratedDerivation] keeps it out of every file.
	"random_password": {
		"result": {pattern: lengthPattern("length", "."), importID: sameValue},
	},
	// random_string: length characters. Import: the string itself.
	"random_string": {
		"result": {pattern: lengthPattern("length", "."), importID: sameValue},
		"id":     {pattern: lengthPattern("length", "."), importID: sameValue},
	},
	// random_pet: length words (default 2) joined by separator (default
	// "-"), prefix first. The provider has no import.
	"random_pet": {
		"id": {pattern: petPattern},
	},
	// random_uuid: a version 4 UUID. Import: the UUID.
	"random_uuid": {
		"result": {pattern: uuidPattern, importID: sameValue},
		"id":     {pattern: uuidPattern, importID: sameValue},
	},
	// random_integer: an integer between min and max. Import:
	// "result,min,max", with ",seed" when a seed is set.
	"random_integer": {
		"result": {pattern: func(generatedArg) string { return `-?[0-9]+` }, importID: integerImport},
		"id":     {pattern: func(generatedArg) string { return `-?[0-9]+` }, importID: integerImport},
	},
}

func prefixPattern(arg generatedArg) string {
	if p, ok := arg("prefix"); ok {
		return regexp.QuoteMeta(p)
	}
	return ""
}

// randomIDPattern is prefix then byte_length*num/den characters of class
// (rounded up), or one or more when byte_length does not evaluate.
func randomIDPattern(class string, num, den int) func(generatedArg) string {
	return func(arg generatedArg) string {
		if s, ok := arg("byte_length"); ok {
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				return prefixPattern(arg) + fmt.Sprintf("%s{%d}", class, (n*num+den-1)/den)
			}
		}
		return prefixPattern(arg) + class + "+"
	}
}

func randomIDImport(decode func(string) ([]byte, error)) func(string, generatedArg) (string, bool) {
	return func(value string, arg generatedArg) (string, bool) {
		prefix, hasPrefix := arg("prefix")
		if hasPrefix {
			if !strings.HasPrefix(value, prefix) {
				return "", false
			}
			value = strings.TrimPrefix(value, prefix)
		}
		b, err := decode(value)
		if err != nil || len(b) == 0 {
			return "", false
		}
		if s, ok := arg("byte_length"); ok {
			if n, err := strconv.Atoi(s); err == nil && n > len(b) {
				b = append(make([]byte, n-len(b)), b...)
			}
		}
		id := base64.RawURLEncoding.EncodeToString(b)
		if hasPrefix {
			id = prefix + "," + id
		}
		return id, true
	}
}

func decBytes(s string) ([]byte, error) {
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return nil, fmt.Errorf("not a decimal number")
	}
	return n.Bytes(), nil
}

func lengthPattern(argName, class string) func(generatedArg) string {
	return func(arg generatedArg) string {
		if s, ok := arg(argName); ok {
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				return fmt.Sprintf("%s{%d}", class, n)
			}
		}
		return class + "+"
	}
}

func petPattern(arg generatedArg) string {
	sep := "-"
	if s, ok := arg("separator"); ok {
		sep = s
	}
	words := 2
	if s, ok := arg("length"); ok {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			words = n
		}
	}
	p := ""
	if pre, ok := arg("prefix"); ok {
		p = regexp.QuoteMeta(pre + sep)
	}
	p += "[a-z]+"
	if words > 1 {
		p += fmt.Sprintf("(?:%s[a-z]+){%d}", regexp.QuoteMeta(sep), words-1)
	}
	return p
}

func uuidPattern(generatedArg) string {
	return `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`
}

func sameValue(value string, _ generatedArg) (string, bool) { return value, value != "" }

func integerImport(value string, arg generatedArg) (string, bool) {
	lo, ok1 := arg("min")
	hi, ok2 := arg("max")
	if !ok1 || !ok2 {
		return "", false
	}
	id := value + "," + lo + "," + hi
	if seed, ok := arg("seed"); ok {
		id += "," + seed
	}
	return id, true
}

// namePattern is an instance's import id as known text around one
// generated value, or around the suffix its provider appends to a name
// prefix.
type namePattern struct {
	re *regexp.Regexp // anchored; group 1 is the generated part
	// text is the pattern as a person reads it: the known text with the
	// generated part as <address.attribute>.
	text string
	// gen is the generated value's instance, attr the attribute the name
	// reads, and form how it appears (nil when [generatedForms] has no
	// row: any non-empty text fits, and no import is derived).
	gen  addrs.AbsResourceInstance
	attr string
	form *generatedForm
	arg  generatedArg
	// prefixArg is set in place of gen for a name the block gives through
	// "<name>_prefix": the argument it is, and the generated part is the
	// suffix the provider appends ([uniqueSuffixPattern]).
	prefixArg string
}

// uniqueSuffixPattern is the suffix a provider appends to a name prefix:
// the plugin SDK's unique id (helper/id.PrefixedUniqueId), a UTC timestamp
// to the ten-thousandth of a second and an eight-digit hexadecimal counter,
// 26 characters. A provider that keeps a long name under its length limit
// keeps the id's leading characters, so a shorter run of them fits too.
const uniqueSuffixPattern = `[0-9][0-9a-f]{0,25}`

// patternContext is what a name pattern reads beyond the block: the
// provider schemas an identity entry with no hand row is read from, and the
// value of a cloud component the block leaves to its provider
// configuration. Either may be nil.
type patternContext struct {
	schemas map[string]providers.Schema
	cloud   func(pkgidentity.CloudValue) (string, bool)
	// argument answers a part that reads an argument another block sets
	// (azurerm_resource_group.main.name), with that argument's value.
	argument func(part hclsyntax.Expression) (string, bool)
}

// argumentValue answers a part through pc.argument, when the context can.
func (pc *patternContext) argumentValue(part hclsyntax.Expression) (string, bool) {
	if pc == nil || pc.argument == nil {
		return "", false
	}
	return pc.argument(part)
}

// identityEntry is typeName's identity entry: its hand row, else the one
// the provider's identity schema gives.
func (pc *patternContext) identityEntry(typeName string) (pkgidentity.TypeIdentity, bool) {
	if row, ok := pkgidentity.LookupType(typeName); ok {
		return row, true
	}
	if pc == nil || len(pc.schemas) == 0 {
		return pkgidentity.TypeIdentity{}, false
	}
	return identity.SynthesizeTypeIdentity(typeName, pc.schemas, nil)
}

// cloudValue answers a cloud component, when the context can.
func (pc *patternContext) cloudValue(which pkgidentity.CloudValue) (string, bool) {
	if pc == nil || pc.cloud == nil || which == "" {
		return "", false
	}
	return pc.cloud(which)
}

// fit is the generated part of id, when id fits.
func (p *namePattern) fit(id string) (string, bool) {
	m := p.re.FindStringSubmatch(id)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// importID is the generated value's import id read out of id, when id
// fits and the provider imports the value by a form computable from it.
func (p *namePattern) importID(id string) (string, bool) {
	if p.form == nil || p.form.importID == nil {
		return "", false
	}
	v, ok := p.fit(id)
	if !ok {
		return "", false
	}
	return p.form.importID(v, p.arg)
}

// generatedNamePattern is inst's import id as a pattern, when the identity
// entry builds it from arguments and exactly one part is unknown in them: a
// generated value, or the suffix a provider appends to a "<name>_prefix"
// the block sets in place of the name. A cloud component the block leaves
// unset is the value pc answers for it. ok is false otherwise, and nothing
// about the instance changes.
func generatedNamePattern(ctx context.Context, inst staticeval.Instance, addr addrs.AbsResourceInstance, pc *patternContext) (*namePattern, bool) {
	if inst.Module == nil || inst.Resource == nil || inst.Module.StaticEvaluator == nil {
		return nil, false
	}
	row, ok := pc.identityEntry(addr.Resource.Resource.Type)
	if !ok || row.ServerAssigned || row.RecordBacked || len(row.Components) == 0 {
		return nil, false
	}
	var re, text strings.Builder
	var out *namePattern
	for _, c := range row.Components {
		if c.Block != "" || len(c.Path) > 0 {
			return nil, false
		}
		if c.Literal != "" && len(c.Attrs) == 0 && c.Cloud == "" {
			re.WriteString(regexp.QuoteMeta(c.Literal))
			text.WriteString(c.Literal)
			continue
		}
		expr, set := argumentExpr(inst.Resource, c.Attrs)
		if !set && c.OmitIfAbsent {
			continue
		}
		if c.Literal != "" {
			// A component's own separator, written before its value.
			re.WriteString(regexp.QuoteMeta(c.Literal))
			text.WriteString(c.Literal)
		}
		if !set {
			if v, ok := pc.cloudValue(c.Cloud); ok && v != "" {
				re.WriteString(regexp.QuoteMeta(v))
				text.WriteString(v)
				continue
			}
			if c.Default != "" {
				re.WriteString(regexp.QuoteMeta(c.Default))
				text.WriteString(c.Default)
				continue
			}
			prefixArg, prefix, ok := namePrefix(ctx, inst, c.Attrs)
			if !ok || out != nil {
				return nil, false
			}
			out = &namePattern{prefixArg: prefixArg}
			re.WriteString(regexp.QuoteMeta(prefix) + "(" + uniqueSuffixPattern + ")")
			text.WriteString(prefix + "<the suffix its provider appends to " + prefixArg + ">")
			continue
		}
		parts := []hclsyntax.Expression{expr}
		switch e := expr.(type) {
		case *hclsyntax.TemplateExpr:
			parts = e.Parts
		case *hclsyntax.TemplateWrapExpr:
			parts = []hclsyntax.Expression{e.Wrapped}
		}
		for _, part := range parts {
			if gen, attr, isGen := generatedReference(inst.Module, addr.Module, part); isGen {
				if out != nil {
					return nil, false // two generated parts: no single fit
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
				s, ok = pc.argumentValue(part)
			}
			if !ok {
				return nil, false
			}
			re.WriteString(regexp.QuoteMeta(s))
			text.WriteString(s)
		}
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

// namePrefix is the "<name>_prefix" argument the block sets for one of
// names, and its value, when it evaluates to a known string: the name/
// name_prefix convention identity resolution reads the same way
// ([identity.DiscoveryNamePrefix]).
func namePrefix(ctx context.Context, inst staticeval.Instance, names []string) (arg, prefix string, ok bool) {
	for _, name := range names {
		expr, set := argumentExpr(inst.Resource, []string{name + "_prefix"})
		if !set {
			continue
		}
		v, ok := namePartString(ctx, inst, expr)
		if !ok || v == "" {
			return "", "", false
		}
		return name + "_prefix", v, true
	}
	return "", "", false
}

// argumentExpr is the first of names the block sets, as a native
// expression.
func argumentExpr(rc *configs.Resource, names []string) (hclsyntax.Expression, bool) {
	for _, name := range names {
		content, _, diags := rc.Config.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: name}}})
		if diags.HasErrors() || content == nil {
			continue
		}
		if attr, ok := content.Attributes[name]; ok {
			if e, ok := attr.Expr.(hclsyntax.Expression); ok {
				return e, true
			}
			return nil, false
		}
	}
	return nil, false
}

// generatedReference reports whether expr is exactly a reference to one
// attribute of a managed resource with no cloud object, declared in mod.
func generatedReference(mod *configs.Module, at addrs.ModuleInstance, expr hclsyntax.Expression) (addrs.AbsResourceInstance, string, bool) {
	trav, ok := expr.(*hclsyntax.ScopeTraversalExpr)
	if !ok {
		return addrs.AbsResourceInstance{}, "", false
	}
	ref, diags := addrs.ParseRef(trav.Traversal)
	if diags.HasErrors() || len(ref.Remaining) != 1 {
		return addrs.AbsResourceInstance{}, "", false
	}
	step, ok := ref.Remaining[0].(hcl.TraverseAttr)
	if !ok {
		return addrs.AbsResourceInstance{}, "", false
	}
	var inst addrs.ResourceInstance
	switch s := ref.Subject.(type) {
	case addrs.Resource:
		inst = s.Instance(addrs.NoKey)
	case addrs.ResourceInstance:
		inst = s
	default:
		return addrs.AbsResourceInstance{}, "", false
	}
	if inst.Resource.Mode != addrs.ManagedResourceMode || !recordBackedType(inst.Resource.Type) {
		return addrs.AbsResourceInstance{}, "", false
	}
	if _, declared := mod.ManagedResources[inst.Resource.String()]; !declared {
		return addrs.AbsResourceInstance{}, "", false
	}
	return inst.Absolute(at), step.Name, true
}

// generatedArgs answers gen's block's arguments, statically. A block with
// count or for_each answers none.
func generatedArgs(ctx context.Context, mod *configs.Module, gen addrs.AbsResourceInstance) generatedArg {
	rc := mod.ManagedResources[gen.Resource.Resource.String()]
	return func(name string) (string, bool) {
		if rc == nil || rc.Count != nil || rc.ForEach != nil {
			return "", false
		}
		v, why := staticeval.ArgumentScoped(ctx, mod, rc, name, instances.RepetitionData{})
		return v, why == ""
	}
}

// namePartString is part's value in inst's scope, when it is a known
// string.
func namePartString(ctx context.Context, inst staticeval.Instance, part hclsyntax.Expression) (string, bool) {
	if _, bad := staticeval.FirstDisallowedScoped(part); bad {
		return "", false
	}
	ident := configs.StaticIdentifier{
		Module:    addrs.RootModule,
		Subject:   inst.Resource.Addr().String(),
		DeclRange: part.Range(),
	}
	val, diags, recovered := staticeval.Scoped(ctx, inst.Module.StaticEvaluator, part, ident, inst.Rep, nil)
	if recovered != nil || diags.HasErrors() || val.IsMarked() || val.IsNull() || !val.IsWhollyKnown() {
		return "", false
	}
	str, err := convert.Convert(val, cty.String)
	if err != nil {
		return "", false
	}
	return str.AsString(), true
}

// namePatternFor is st's [generatedNamePattern], computed once. A cloud
// component its block leaves unset is answered from its provider
// configuration ([pairing.cloudValue]), and a type with no hand row is read
// from the provider's identity schema.
func (pg *pairing) namePatternFor(st *pairState) *namePattern {
	key := st.d.Addr.String()
	if p, ok := pg.patterns[key]; ok {
		return p
	}
	if pg.patterns == nil {
		pg.patterns = map[string]*namePattern{}
	}
	var p *namePattern
	if inst, why := staticeval.ForInstance(pg.ctx, pg.req.Config, st.d.Addr); why == "" {
		pc := &patternContext{
			schemas:  pg.res.schemas,
			cloud:    func(which pkgidentity.CloudValue) (string, bool) { return pg.cloudValue(st, which) },
			argument: func(part hclsyntax.Expression) (string, bool) { return pg.referencedArgument(st, part) },
		}
		p, _ = generatedNamePattern(pg.ctx, inst, st.d.Addr, pc)
	}
	pg.patterns[key] = p
	return p
}

// referencedArgument is the value of the argument part reads off another
// managed block in st's module instance (azurerm_resource_group.main.name,
// or x["a"].name), when that block sets the argument in its configuration
// to a known string. The reference names one instance, written out: an
// argument the configuration sets is the value the object holds under it.
func (pg *pairing) referencedArgument(st *pairState, part hclsyntax.Expression) (string, bool) {
	trav, diags := hcl.AbsTraversalForExpr(part)
	if diags.HasErrors() {
		return "", false
	}
	ref, refDiags := addrs.ParseRef(trav)
	if refDiags.HasErrors() || len(ref.Remaining) != 1 {
		return "", false
	}
	attr, ok := ref.Remaining[0].(hcl.TraverseAttr)
	if !ok {
		return "", false
	}
	var target addrs.ResourceInstance
	switch subj := ref.Subject.(type) {
	case addrs.Resource:
		target = subj.Instance(addrs.NoKey)
	case addrs.ResourceInstance:
		target = subj
	default:
		return "", false
	}
	if target.Resource.Mode != addrs.ManagedResourceMode {
		return "", false
	}
	abs := target.Absolute(st.d.Addr.Module)
	if _, declared := pg.byAddr[abs.String()]; !declared {
		return "", false
	}
	inst, why := staticeval.ForInstance(pg.ctx, pg.req.Config, abs)
	if why != "" || inst.Module == nil || inst.Resource == nil || inst.Module.StaticEvaluator == nil {
		return "", false
	}
	expr, set := argumentExpr(inst.Resource, []string{attr.Name})
	if !set {
		return "", false
	}
	return namePartString(pg.ctx, inst, expr)
}

// cloudValue is the value a cloud component takes for st when its block
// leaves it unset: the listing's own scope, for the component the family
// names its scope by, when st's provider configuration reaches that scope;
// and the region its provider configuration states.
func (pg *pairing) cloudValue(st *pairState, which pkgidentity.CloudValue) (string, bool) {
	switch {
	case which == "":
		return "", false
	case which == pg.fam.scopeValue && pg.account != "" && st.provider.Account == pg.account:
		return pg.account, true
	case which == pkgidentity.CloudRegion && st.provider.Region != "":
		return st.provider.Region, true
	}
	return "", false
}

// patternFits is the listed objects among nodes whose import id fits p.
func (pg *pairing) patternFits(st *pairState, p *namePattern, nodes []*adoption.Node) []*adoption.Node {
	var fits []*adoption.Node
	for _, n := range nodes {
		if id, _ := pg.nodeID(n, st.typeName, st.cfnType); id != "" {
			if _, ok := p.fit(id); ok {
				fits = append(fits, n)
			}
		}
	}
	return fits
}

// patternPool is the listed objects st's pattern is fitted against: its
// candidate bucket, or, for a type joined by its rendered id, the listed
// types the family's join names for an id that fits ([listingFamily.joinFit]).
func (pg *pairing) patternPool(st *pairState, p *namePattern) []*adoption.Node {
	if st.bucket != "" {
		return pg.buckets[st.bucket]
	}
	if !pg.manifest[st.typeName] || pg.fam.joinFit == nil {
		return nil
	}
	listed := pg.fam.joinFit(pg, st, func(id string) bool { _, ok := p.fit(id); return ok })
	if len(listed) == 0 {
		return nil
	}
	return pg.buckets[pg.pool(listed)]
}

// generatedKey is the generated value one fitting id holds, in a form two
// names reading the same value compare equal in: the value's import id,
// else the attribute and the text that appears.
func (p *namePattern) generatedKey(id string) (string, bool) {
	if got, ok := p.importID(id); ok {
		return got, true
	}
	part, ok := p.fit(id)
	if !ok {
		return "", false
	}
	return p.attr + "\x00" + part, true
}

// disagreement is why the one value st's single fit gives its generated
// value is not the value every other block whose name holds that value
// fits, or "". A block whose listed objects all give another value names
// another value for it, and then no name built on it pairs.
func (pg *pairing) disagreement(st *pairState, p *namePattern, fit *adoption.Node) string {
	if p.prefixArg != "" {
		return ""
	}
	id, _ := pg.nodeID(fit, st.typeName, st.cfnType)
	want, ok := p.generatedKey(id)
	if !ok {
		return ""
	}
	keys := make([]string, 0, len(pg.byAddr))
	for k := range pg.byAddr {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		o := pg.byAddr[k]
		if o == st {
			continue
		}
		op := pg.namePatternFor(o)
		if op == nil || op.prefixArg != "" || !op.gen.Equal(p.gen) {
			continue
		}
		var values []string
		agrees := false
		for _, n := range pg.patternFits(o, op, pg.patternPool(o, op)) {
			oid, _ := pg.nodeID(n, o.typeName, o.cfnType)
			v, ok := op.generatedKey(oid)
			if !ok {
				continue
			}
			if v == want {
				agrees = true
				break
			}
			values = append(values, oid)
		}
		if !agrees && len(values) > 0 {
			return fmt.Sprintf("%s and %s share %s.%s, and %s fits %q while every listed object %s fits gives it another value (%s), so neither name settles it. Keep the right one's line.", st.d.Addr, o.d.Addr, p.gen, p.attr, st.d.Addr, id, o.d.Addr, strings.Join(values, ", "))
		}
	}
	return ""
}

// byGeneratedName settles st on the listed objects whose import id fits
// its name pattern, as a content match settles. One fit pairs only when
// every other block whose name holds the same generated value fits a listed
// object with that value too, or fits none ([pairing.disagreement]). It
// reports false, and leaves st alone, when st has no such pattern or no
// listed object fits.
func (pg *pairing) byGeneratedName(st *pairState, nodes []*adoption.Node) bool {
	p := pg.namePatternFor(st)
	if p == nil {
		return false
	}
	fits := pg.patternFits(st, p, nodes)
	if len(fits) == 0 {
		return false
	}
	if len(fits) == 1 {
		if why := pg.disagreement(st, p, fits[0]); why != "" {
			st.settled, st.candidates, st.reason = "ambiguous", fits, why
			return true
		}
	}
	pg.settle(st, fits, "import id fits "+p.text, "")
	return true
}

// deriveGenerated is generated value st's import id, read out of the id of
// a paired or kept instance whose name holds it. Every such name must give
// the same id.
func (pg *pairing) deriveGenerated(st *pairState) (id, on string, ok bool) {
	keys := make([]string, 0, len(pg.byAddr))
	for k := range pg.byAddr {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		o := pg.byAddr[k]
		have := ""
		switch {
		case o.settled == "paired":
			have = o.id
		case pg.kept[k].pair.ID != "":
			have = pg.kept[k].pair.ID
		default:
			continue
		}
		p := pg.namePatternFor(o)
		if p == nil || p.prefixArg != "" || !p.gen.Equal(st.d.Addr) {
			continue
		}
		got, fits := p.importID(have)
		if !fits {
			continue
		}
		if id != "" && got != id {
			return "", "", false
		}
		if id == "" {
			id, on = got, fmt.Sprintf("import id read from %s's id %q", o.d.Addr, have)
		}
	}
	return id, on, id != ""
}
