// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hclpolicy

import (
	"fmt"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/typeexpr"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/intentius/choudoufu/internal/lang/marks"
)

// policyFile is one parsed and checked .policy.hcl file.
type policyFile struct {
	path    string
	display string // the path shown in rule names and errors

	inputs   map[string]*inputDecl
	locals   map[string]*localDecl // file-level
	policies []*resourcePolicy

	// requiredProviders maps each local name in the policy block's
	// required_providers to its source as written.
	requiredProviders map[string]string
}

// parseOptions are what a caller allows beyond the default set.
type parseOptions struct {
	// dataSources allows core::getdatasource. Without it a call anywhere
	// in the file is refused by name (GitHub issue #2497).
	dataSources bool
}

type localDecl struct {
	name string
	expr hclsyntax.Expression
	rng  hcl.Range
}

// blockKind is which of the three policy block types a policy is.
type blockKind int

const (
	kindResource blockKind = iota
	kindProvider
	kindModule
)

func (k blockKind) blockType() string {
	switch k {
	case kindProvider:
		return "provider_policy"
	case kindModule:
		return "module_policy"
	default:
		return "resource_policy"
	}
}

// resourcePolicy is one resource_policy, provider_policy or module_policy
// block; kind says which.
type resourcePolicy struct {
	kind        blockKind
	typePattern string // the first label: a resource type, provider name or module source
	label       string
	defRange    hcl.Range

	filter     hclsyntax.Expression // nil when absent
	operations []string             // effective operations
	mandatory  bool                 // false means advisory
	locals     map[string]*localDecl
	enforces   []*enforceBlock

	usesPrior         bool
	callsGetResources bool
	opsExplicit       []string // operations as written, nil when omitted

	// attrNames are the attribute names the policy reads from attrs
	// (attrs.region, attrs["region"]).
	attrNames []string
}

// describe names the policy as its block is written.
func (rp *resourcePolicy) describe() string {
	return fmt.Sprintf("%s %q %q", rp.kind.blockType(), rp.typePattern, rp.label)
}

type enforceBlock struct {
	condition    hclsyntax.Expression
	errorMessage hclsyntax.Expression // nil when absent
	infoMessage  hclsyntax.Expression // nil when absent
	rng          hcl.Range
}

// errorf returns an error that names a place in a policy file.
func errorf(rng hcl.Range, format string, args ...any) error {
	return fmt.Errorf("%s:%d: %s", rng.Filename, rng.Start.Line, fmt.Sprintf(format, args...))
}

// diagsErr turns HCL error diagnostics into an error, or nil.
func diagsErr(diags hcl.Diagnostics) error {
	if !diags.HasErrors() {
		return nil
	}
	var lines []string
	for _, d := range diags {
		if d.Severity != hcl.DiagError {
			continue
		}
		var b strings.Builder
		if d.Subject != nil {
			fmt.Fprintf(&b, "%s:%d: ", d.Subject.Filename, d.Subject.Start.Line)
		}
		b.WriteString(d.Summary)
		if d.Detail != "" {
			b.WriteString(": ")
			b.WriteString(d.Detail)
		}
		lines = append(lines, b.String())
	}
	return fmt.Errorf("%s", strings.Join(lines, "\n"))
}

// parseFile reads a .policy.hcl file and checks it against the supported
// set. Anything outside that set is an error that names it.
func parseFile(display string, src []byte, opts parseOptions) (*policyFile, error) {
	f, diags := hclsyntax.ParseConfig(src, display, hcl.InitialPos)
	if err := diagsErr(diags); err != nil {
		return nil, err
	}
	body := f.Body.(*hclsyntax.Body)
	pf := &policyFile{
		path:              display,
		display:           display,
		inputs:            map[string]*inputDecl{},
		locals:            map[string]*localDecl{},
		requiredProviders: map[string]string{},
	}
	if !opts.dataSources {
		if call := findCall(body, fnGetDataSource); call != nil {
			return nil, errorf(call.NameRange, "function %q is refused by choudoufu's .policy.hcl evaluator: %s", fnGetDataSource, getDataSourceRefused)
		}
	}

	for _, name := range sortedKeys(body.Attributes) {
		attr := body.Attributes[name]
		return nil, errorf(attr.SrcRange, "argument %q is not supported at the top level of a .policy.hcl file", name)
	}

	sawPolicy := false
	labels := map[string]hcl.Range{}
	var policyBlocks []*hclsyntax.Block
	for _, blk := range body.Blocks {
		switch blk.Type {
		case "policy":
			if sawPolicy {
				return nil, errorf(blk.DefRange(), "a .policy.hcl file may hold only one policy block")
			}
			sawPolicy = true
			if err := checkPolicyBlock(blk, pf.requiredProviders); err != nil {
				return nil, err
			}
		case "input":
			if len(blk.Labels) != 1 {
				return nil, errorf(blk.DefRange(), "an input block takes exactly one label, its name")
			}
			name := blk.Labels[0]
			if _, dup := pf.inputs[name]; dup {
				return nil, errorf(blk.DefRange(), "input %q is declared more than once", name)
			}
			d, err := decodeInput(blk)
			if err != nil {
				return nil, err
			}
			pf.inputs[name] = d
		case "locals":
			if len(blk.Labels) != 0 {
				return nil, errorf(blk.DefRange(), "a locals block takes no labels")
			}
			if err := collectLocals(blk, pf.locals, "file-level"); err != nil {
				return nil, err
			}
		case "resource_policy", "provider_policy", "module_policy":
			if len(blk.Labels) != 2 {
				first := map[string]string{"resource_policy": "a resource type", "provider_policy": "a provider name", "module_policy": "a module source"}[blk.Type]
				return nil, errorf(blk.DefRange(), "a %s block takes two labels, %s and a policy name", blk.Type, first)
			}
			if prev, dup := labels[blk.Labels[1]]; dup {
				return nil, errorf(blk.DefRange(), "policy name %q is already used at line %d; each policy needs a unique name within its file", blk.Labels[1], prev.Start.Line)
			}
			labels[blk.Labels[1]] = blk.DefRange()
			policyBlocks = append(policyBlocks, blk)
		default:
			return nil, errorf(blk.DefRange(), "block type %q is not supported in a .policy.hcl file", blk.Type)
		}
	}

	if len(policyBlocks) == 0 {
		return nil, fmt.Errorf("%s: the file holds no resource_policy, provider_policy or module_policy block, so there is nothing to evaluate", display)
	}
	if !sawPolicy {
		for _, blk := range policyBlocks {
			if blk.Type != "module_policy" {
				return nil, fmt.Errorf("%s: a file with resource_policy or provider_policy blocks needs a policy block with required_providers", display)
			}
		}
	}

	// File-level locals see only inputs and other file-level locals.
	for _, name := range sortedKeys(pf.locals) {
		l := pf.locals[name]
		if _, err := checkExpr(l.expr, fileScope, pf.inputs, pf.locals, nil); err != nil {
			return nil, err
		}
	}
	if err := checkCycles(pf.locals, nil); err != nil {
		return nil, err
	}

	for _, blk := range policyBlocks {
		rp, err := decodeResourcePolicy(blk, pf)
		if err != nil {
			return nil, err
		}
		pf.policies = append(pf.policies, rp)
	}
	return pf, nil
}

// checkPolicyBlock accepts a policy block holding required_providers and
// nothing the evaluator would have to act on.
func checkPolicyBlock(blk *hclsyntax.Block, providers map[string]string) error {
	if len(blk.Labels) != 0 {
		return errorf(blk.DefRange(), "a policy block takes no labels")
	}
	for _, name := range sortedKeys(blk.Body.Attributes) {
		return errorf(blk.Body.Attributes[name].SrcRange, "argument %q is not supported in a policy block", name)
	}
	sawProviders := false
	for _, inner := range blk.Body.Blocks {
		switch inner.Type {
		case "required_providers":
			if sawProviders {
				return errorf(inner.DefRange(), "a policy block may hold only one required_providers block")
			}
			sawProviders = true
			if err := checkRequiredProviders(inner, providers); err != nil {
				return err
			}
		case "plugins", "terraform_config":
			return errorf(inner.DefRange(), "the %s block is not supported by choudoufu's .policy.hcl evaluator", inner.Type)
		default:
			return errorf(inner.DefRange(), "block type %q is not supported in a policy block", inner.Type)
		}
	}
	if !sawProviders {
		return errorf(blk.DefRange(), "the policy block needs a required_providers block")
	}
	return nil
}

// checkRequiredProviders checks a required_providers block and records each
// local name's source in providers.
func checkRequiredProviders(blk *hclsyntax.Block, providers map[string]string) error {
	if len(blk.Labels) != 0 {
		return errorf(blk.DefRange(), "a required_providers block takes no labels")
	}
	for _, inner := range blk.Body.Blocks {
		return errorf(inner.DefRange(), "block type %q is not supported in required_providers", inner.Type)
	}
	for _, name := range sortedKeys(blk.Body.Attributes) {
		attr := blk.Body.Attributes[name]
		v, diags := attr.Expr.Value(nil)
		if err := diagsErr(diags); err != nil {
			return err
		}
		if v.IsNull() || !(v.Type().IsObjectType() || v.Type().IsMapType()) {
			return errorf(attr.SrcRange, "required provider %q must be an object with a source", name)
		}
		hasSource := false
		for it := v.ElementIterator(); it.Next(); {
			k, ev := it.Element()
			key := k.AsString()
			switch key {
			case "source":
				if ev.IsNull() || ev.Type() != cty.String {
					return errorf(attr.SrcRange, "required provider %q: source must be a string", name)
				}
				hasSource = true
				providers[name] = ev.AsString()
			case "version":
				if ev.IsNull() || ev.Type() != cty.String {
					return errorf(attr.SrcRange, "required provider %q: version must be a string", name)
				}
			default:
				return errorf(attr.SrcRange, "required provider %q: argument %q is not supported", name, key)
			}
		}
		if !hasSource {
			return errorf(attr.SrcRange, "required provider %q needs a source", name)
		}
	}
	return nil
}

// inputDecl is one input block.
type inputDecl struct {
	name      string
	ty        cty.Type
	defaults  *typeexpr.Defaults
	def       cty.Value // cty.NilVal when there is no default
	nullable  bool
	sensitive bool
	rng       hcl.Range
}

// decodeInput reads an input block. Its value is set by resolveInputs.
func decodeInput(blk *hclsyntax.Block) (*inputDecl, error) {
	name := blk.Labels[0]
	for _, inner := range blk.Body.Blocks {
		return nil, errorf(inner.DefRange(), "block type %q is not supported in an input block", inner.Type)
	}
	d := &inputDecl{name: name, def: cty.NilVal, rng: blk.DefRange()}
	haveType := false
	for _, key := range sortedKeys(blk.Body.Attributes) {
		attr := blk.Body.Attributes[key]
		switch key {
		case "type":
			t, defs, diags := typeexpr.TypeConstraintWithDefaults(attr.Expr)
			if err := diagsErr(diags); err != nil {
				return nil, err
			}
			d.ty, d.defaults, haveType = t, defs, true
		case "default":
			v, diags := attr.Expr.Value(nil)
			if err := diagsErr(diags); err != nil {
				return nil, err
			}
			if !v.IsNull() {
				d.def = v
			}
		case "nullable", "sensitive":
			v, diags := attr.Expr.Value(nil)
			if err := diagsErr(diags); err != nil {
				return nil, err
			}
			if v.IsNull() || v.Type() != cty.Bool {
				return nil, errorf(attr.SrcRange, "input %q: %s must be true or false", name, key)
			}
			if key == "nullable" {
				d.nullable = v.True()
			} else {
				d.sensitive = v.True()
			}
		case "description":
			v, diags := attr.Expr.Value(nil)
			if err := diagsErr(diags); err != nil {
				return nil, err
			}
			if v.IsNull() || v.Type() != cty.String {
				return nil, errorf(attr.SrcRange, "input %q: description must be a string", name)
			}
		default:
			return nil, errorf(attr.SrcRange, "argument %q is not supported in an input block", key)
		}
	}
	if !haveType {
		return nil, errorf(blk.DefRange(), "input %q needs a type", name)
	}
	if d.def != cty.NilVal {
		if _, err := d.convert(d.def); err != nil {
			return nil, errorf(blk.DefRange(), "input %q: the default does not match the type: %s", name, err)
		}
	}
	return d, nil
}

// convert gives v the input's type, with the type's optional attribute
// defaults applied.
func (d *inputDecl) convert(v cty.Value) (cty.Value, error) {
	if d.defaults != nil {
		v = d.defaults.Apply(v)
	}
	return convert.Convert(v, d.ty)
}

// resolveInputs gives each input of the file its value: the value in set,
// if set has one, else the default, else null for a nullable input. An
// input with none of these is an error. A sensitive input's value carries
// the sensitive mark. A plan check sets nothing, so inputs take their
// defaults; a .policytest.hcl file sets them with inputs blocks.
func (pf *policyFile) resolveInputs(set map[string]cty.Value) (cty.Value, error) {
	if len(pf.inputs) == 0 {
		return cty.EmptyObjectVal, nil
	}
	out := map[string]cty.Value{}
	for _, name := range sortedKeys(pf.inputs) {
		d := pf.inputs[name]
		v, ok := set[name]
		switch {
		case ok:
			cv, err := d.convert(v)
			if err != nil {
				return cty.NilVal, errorf(d.rng, "input %q: the value set does not match the type: %s", name, err)
			}
			v = cv
		case d.def != cty.NilVal:
			v, _ = d.convert(d.def)
		case d.nullable:
			v = cty.NullVal(d.ty)
		default:
			if set == nil {
				return cty.NilVal, errorf(d.rng, "input %q has no default and is not nullable; a plan check sets inputs only from their defaults", name)
			}
			return cty.NilVal, errorf(d.rng, "input %q has no default and is not nullable, and no inputs block sets it", name)
		}
		out[name] = markIf(v, d.sensitive)
	}
	return cty.ObjectVal(out), nil
}

// markIf marks v sensitive when sensitive is true.
func markIf(v cty.Value, sensitive bool) cty.Value {
	if sensitive {
		return v.Mark(marks.Sensitive)
	}
	return v
}

func collectLocals(blk *hclsyntax.Block, into map[string]*localDecl, where string) error {
	for _, inner := range blk.Body.Blocks {
		return errorf(inner.DefRange(), "block type %q is not supported in a locals block", inner.Type)
	}
	for _, name := range sortedKeys(blk.Body.Attributes) {
		attr := blk.Body.Attributes[name]
		if prev, dup := into[name]; dup {
			return errorf(attr.SrcRange, "%s local %q is already defined at line %d", where, name, prev.rng.Start.Line)
		}
		into[name] = &localDecl{name: name, expr: attr.Expr, rng: attr.SrcRange}
	}
	return nil
}

func decodeResourcePolicy(blk *hclsyntax.Block, pf *policyFile) (*resourcePolicy, error) {
	kind := map[string]blockKind{"resource_policy": kindResource, "provider_policy": kindProvider, "module_policy": kindModule}[blk.Type]
	rp := &resourcePolicy{
		kind:        kind,
		typePattern: blk.Labels[0],
		label:       blk.Labels[1],
		defRange:    blk.DefRange(),
		mandatory:   true,
		locals:      map[string]*localDecl{},
	}
	if rp.typePattern == "" {
		return nil, errorf(rp.defRange, "the first label of a %s block is empty", blk.Type)
	}

	sawLocals := false
	for _, inner := range blk.Body.Blocks {
		switch inner.Type {
		case "enforce":
			if len(inner.Labels) != 0 {
				return nil, errorf(inner.DefRange(), "an enforce block takes no labels")
			}
			e, err := decodeEnforce(inner)
			if err != nil {
				return nil, err
			}
			rp.enforces = append(rp.enforces, e)
		case "locals":
			if sawLocals {
				return nil, errorf(inner.DefRange(), "a resource_policy may hold only one locals block")
			}
			sawLocals = true
			if len(inner.Labels) != 0 {
				return nil, errorf(inner.DefRange(), "a locals block takes no labels")
			}
			if err := collectLocals(inner, rp.locals, "policy"); err != nil {
				return nil, err
			}
		default:
			return nil, errorf(inner.DefRange(), "block type %q is not supported in a %s block", inner.Type, blk.Type)
		}
	}
	for _, name := range sortedKeys(rp.locals) {
		if top, clash := pf.locals[name]; clash {
			return nil, errorf(rp.locals[name].rng, "policy local %q has the same name as the file-level local at line %d; rename one of them", name, top.rng.Start.Line)
		}
	}
	if len(rp.enforces) == 0 {
		return nil, errorf(rp.defRange, "%s has no enforce block", rp.describe())
	}

	var opsAttr *hclsyntax.Attribute
	for _, key := range sortedKeys(blk.Body.Attributes) {
		attr := blk.Body.Attributes[key]
		switch key {
		case "filter":
			rp.filter = attr.Expr
		case "operations":
			if kind != kindResource {
				// Only resource policies select lifecycle operations.
				return nil, errorf(attr.SrcRange, "argument %q is not supported in a %s block; only a resource_policy selects operations", key, blk.Type)
			}
			opsAttr = attr
		case "enforcement_level":
			v, diags := attr.Expr.Value(nil)
			if err := diagsErr(diags); err != nil {
				return nil, err
			}
			if v.IsNull() || v.Type() != cty.String {
				return nil, errorf(attr.SrcRange, "enforcement_level must be a string")
			}
			switch v.AsString() {
			case "mandatory", "mandatory_overridable":
				// choudoufu has no override, so mandatory_overridable
				// denies like mandatory.
				rp.mandatory = true
			case "advisory":
				rp.mandatory = false
			default:
				return nil, errorf(attr.SrcRange, "enforcement_level %q is not one of advisory, mandatory or mandatory_overridable", v.AsString())
			}
		default:
			return nil, errorf(attr.SrcRange, "argument %q is not supported in a %s block", key, blk.Type)
		}
	}

	// Check every expression and learn what the policy refers to.
	var exprs []hclsyntax.Expression
	if rp.filter != nil {
		exprs = append(exprs, rp.filter)
	}
	for _, name := range sortedKeys(rp.locals) {
		exprs = append(exprs, rp.locals[name].expr)
	}
	for _, e := range rp.enforces {
		exprs = append(exprs, e.condition)
		if e.errorMessage != nil {
			exprs = append(exprs, e.errorMessage)
		}
		if e.infoMessage != nil {
			exprs = append(exprs, e.infoMessage)
		}
	}
	scope := map[blockKind]scopeKind{kindResource: resourceScope, kindProvider: providerScope, kindModule: moduleScope}[kind]
	seenAttr := map[string]bool{}
	for _, expr := range exprs {
		info, err := checkExpr(expr, scope, pf.inputs, pf.locals, rp.locals)
		if err != nil {
			return nil, err
		}
		rp.usesPrior = rp.usesPrior || info.usesPrior
		rp.callsGetResources = rp.callsGetResources || info.callsGetResources
		for _, name := range info.attrNames {
			if !seenAttr[name] {
				seenAttr[name] = true
				rp.attrNames = append(rp.attrNames, name)
			}
		}
	}
	if err := checkCycles(pf.locals, rp.locals); err != nil {
		return nil, err
	}

	if kind != kindResource {
		return rp, nil
	}
	if err := rp.decodeOperations(opsAttr); err != nil {
		return nil, err
	}
	return rp, nil
}

func (rp *resourcePolicy) decodeOperations(attr *hclsyntax.Attribute) error {
	var written []string
	rng := rp.defRange
	if attr != nil {
		rng = attr.SrcRange
		v, diags := attr.Expr.Value(nil)
		if err := diagsErr(diags); err != nil {
			return err
		}
		if v.IsNull() || !(v.Type().IsTupleType() || v.Type().IsListType() || v.Type().IsSetType()) {
			return errorf(rng, "operations must be a list of strings")
		}
		written = []string{}
		for it := v.ElementIterator(); it.Next(); {
			_, ev := it.Element()
			if ev.IsNull() || ev.Type() != cty.String {
				return errorf(rng, "operations must be a list of strings")
			}
			op := ev.AsString()
			switch op {
			case opCreate, opUpdate, opDelete, opNoOp:
			default:
				return errorf(rng, "operation %q is not one of create, update, delete or no-op", op)
			}
			written = append(written, op)
		}
		rp.opsExplicit = written
	}
	has := func(op string) bool {
		for _, o := range written {
			if o == op {
				return true
			}
		}
		return false
	}

	if rp.usesPrior {
		if len(written) == 0 {
			return errorf(rng, "%s refers to prior_attrs, so it must set operations to update, delete or both", rp.describe())
		}
		if has(opCreate) || has(opNoOp) {
			return errorf(rng, "resource_policy %q %q refers to prior_attrs, which create and no-op do not have; set operations to update, delete or both", rp.typePattern, rp.label)
		}
	}
	if has(opDelete) && (has(opCreate) || has(opNoOp)) {
		return errorf(rng, "resource_policy %q %q combines delete with create or no-op; split it into two resource_policy blocks", rp.typePattern, rp.label)
	}
	if len(written) == 0 {
		rp.operations = []string{opCreate, opUpdate, opNoOp}
	} else {
		rp.operations = written
	}
	return nil
}

// needsCoverageWarning reports whether the policy calls core::getresources
// while leaving no-op out of its operations.
func (rp *resourcePolicy) needsCoverageWarning() bool {
	if !rp.callsGetResources || rp.usesPrior {
		return false
	}
	for _, op := range rp.operations {
		if op == opNoOp || op == opDelete {
			return false
		}
	}
	return true
}

func decodeEnforce(blk *hclsyntax.Block) (*enforceBlock, error) {
	e := &enforceBlock{rng: blk.DefRange()}
	for _, inner := range blk.Body.Blocks {
		return nil, errorf(inner.DefRange(), "block type %q is not supported in an enforce block", inner.Type)
	}
	for _, key := range sortedKeys(blk.Body.Attributes) {
		attr := blk.Body.Attributes[key]
		switch key {
		case "condition":
			e.condition = attr.Expr
		case "error_message":
			e.errorMessage = attr.Expr
		case "info_message":
			e.infoMessage = attr.Expr
		default:
			return nil, errorf(attr.SrcRange, "argument %q is not supported in an enforce block", key)
		}
	}
	if e.condition == nil {
		return nil, errorf(e.rng, "an enforce block needs a condition")
	}
	return e, nil
}

type scopeKind int

const (
	fileScope scopeKind = iota
	resourceScope
	providerScope
	moduleScope
)

type exprInfo struct {
	usesPrior         bool
	callsGetResources bool
	attrNames         []string
}

// checkExpr rejects functions and references outside the supported set.
func checkExpr(expr hclsyntax.Expression, scope scopeKind, inputs map[string]*inputDecl, fileLocals, policyLocals map[string]*localDecl) (exprInfo, error) {
	var info exprInfo
	var firstErr error
	hclsyntax.VisitAll(expr, func(n hclsyntax.Node) hcl.Diagnostics {
		if firstErr != nil {
			return nil
		}
		if call, ok := n.(*hclsyntax.FunctionCallExpr); ok {
			firstErr = checkFunction(call)
			if call.Name == fnGetResources {
				info.callsGetResources = true
			}
		}
		return nil
	})
	if firstErr != nil {
		return info, firstErr
	}
	for _, t := range expr.Variables() {
		root := t.RootName()
		rng := t.SourceRange()
		switch root {
		case "attrs", "meta":
			if scope == fileScope {
				return info, errorf(rng, "%s is available only inside a resource_policy, provider_policy or module_policy block", root)
			}
			if root == "attrs" && len(t) > 1 {
				switch step := t[1].(type) {
				case hcl.TraverseAttr:
					info.attrNames = append(info.attrNames, step.Name)
				case hcl.TraverseIndex:
					if step.Key.Type() == cty.String && step.Key.IsKnown() && !step.Key.IsNull() {
						info.attrNames = append(info.attrNames, step.Key.AsString())
					}
				}
			}
		case "prior_attrs":
			if scope != resourceScope {
				// The prior state belongs to resources only.
				return info, errorf(rng, "%s is available only inside a resource_policy block", root)
			}
			info.usesPrior = true
		case "local", "input":
			if len(t) < 2 {
				return info, errorf(rng, "%s must be followed by a name, as in %s.<name>", root, root)
			}
			step, ok := t[1].(hcl.TraverseAttr)
			if !ok {
				return info, errorf(rng, "%s must be followed by a name, as in %s.<name>", root, root)
			}
			if root == "input" {
				if _, ok := inputs[step.Name]; !ok {
					return info, errorf(rng, "input %q is not declared", step.Name)
				}
				continue
			}
			if _, ok := fileLocals[step.Name]; ok {
				continue
			}
			if _, ok := policyLocals[step.Name]; ok && scope != fileScope {
				continue
			}
			return info, errorf(rng, "local %q is not defined", step.Name)
		default:
			return info, errorf(rng, "%q is not something a .policy.hcl expression can refer to here", root)
		}
	}
	return info, nil
}

// checkFunction refuses a call to a function outside the supported set,
// naming it, and saying why for the documented functions choudoufu does
// not run.
func checkFunction(call *hclsyntax.FunctionCallExpr) error {
	name := call.Name
	if supportedFunctions[name] {
		return nil
	}
	if why, ok := refusedFunctions[name]; ok {
		return errorf(call.NameRange, "function %q is refused by choudoufu's .policy.hcl evaluator: %s", name, why)
	}
	if strings.HasPrefix(name, "plugin::") {
		return errorf(call.NameRange, "function %q is a plugin function, and choudoufu's .policy.hcl evaluator runs no plugins", name)
	}
	if !strings.Contains(name, "::") && supportedFunctions["core::"+name] {
		return errorf(call.NameRange, "function %q is not supported by choudoufu's .policy.hcl evaluator; library functions are called in the core:: namespace, as core::%s", name, name)
	}
	return errorf(call.NameRange, "function %q is not supported by choudoufu's .policy.hcl evaluator", name)
}

// findCall returns the first call to the named function anywhere under n,
// or nil.
func findCall(n hclsyntax.Node, name string) *hclsyntax.FunctionCallExpr {
	var found *hclsyntax.FunctionCallExpr
	hclsyntax.VisitAll(n, func(n hclsyntax.Node) hcl.Diagnostics {
		if call, ok := n.(*hclsyntax.FunctionCallExpr); ok && found == nil && call.Name == name {
			found = call
		}
		return nil
	})
	return found
}

// localRefs lists the names of the locals expr refers to.
func localRefs(expr hcl.Expression) []string {
	var out []string
	for _, t := range expr.Variables() {
		if t.RootName() != "local" || len(t) < 2 {
			continue
		}
		if step, ok := t[1].(hcl.TraverseAttr); ok {
			out = append(out, step.Name)
		}
	}
	return out
}

// checkCycles rejects locals that refer to themselves through each other.
func checkCycles(fileLocals, policyLocals map[string]*localDecl) error {
	lookup := func(name string) *localDecl {
		if l, ok := policyLocals[name]; ok {
			return l
		}
		return fileLocals[name]
	}
	const (
		visiting = 1
		done     = 2
	)
	state := map[string]int{}
	var visit func(l *localDecl) error
	visit = func(l *localDecl) error {
		switch state[l.name] {
		case visiting:
			return errorf(l.rng, "local %q refers to itself through other locals", l.name)
		case done:
			return nil
		}
		state[l.name] = visiting
		for _, dep := range localRefs(l.expr) {
			if d := lookup(dep); d != nil {
				if err := visit(d); err != nil {
					return err
				}
			}
		}
		state[l.name] = done
		return nil
	}
	for _, m := range []map[string]*localDecl{fileLocals, policyLocals} {
		for _, name := range sortedKeys(m) {
			if err := visit(m[name]); err != nil {
				return err
			}
		}
	}
	return nil
}
