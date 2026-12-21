// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hclpolicy

// .policytest.hcl files: mock providers, resources, data sources and
// modules, run against .policy.hcl files, written from HashiCorp's public
// documentation of the format
// (https://developer.hashicorp.com/terraform/policy/reference/test) and
// GitHub issue #2496.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"

	"github.com/intentius/choudoufu/internal/policy"
)

// TestSuffix is the suffix of a policy test file.
const TestSuffix = ".policytest.hcl"

// PolicySuffix is the suffix of a policy file.
const PolicySuffix = ".policy.hcl"

// TestCase is the outcome of one mock provider, resource or module.
type TestCase struct {
	// Name is the mock as "resource.TYPE.LABEL", "provider.NAME.LABEL" or
	// "module.SOURCE.LABEL".
	Name string
	// ExpectFailure is the mock's expect_failure.
	ExpectFailure bool
	// Failures are the failing enforce blocks and filters of the policies
	// that matched the mock, at every enforcement level.
	Failures []policy.Finding
	// Matched is the number of policies that matched the mock.
	Matched int
}

// Passed reports whether the mock did what it expected: failed the
// matching policies when ExpectFailure is set, and passed them otherwise.
func (c TestCase) Passed() bool {
	return (len(c.Failures) > 0) == c.ExpectFailure
}

// TestFileResult is the outcome of one test file.
type TestFileResult struct {
	// Path is the test file as given.
	Path string
	// Cases are its mocks' outcomes, in file order. Skipped mocks, data
	// sources, and mocks that no policy matches and that expect no failure
	// are not listed.
	Cases []TestCase
	// Err is set when the file, or a policy it targets, could not be read
	// or evaluated. Cases is then empty.
	Err error
}

// Passed reports whether the file ran and every case passed.
func (r TestFileResult) Passed() bool {
	if r.Err != nil {
		return false
	}
	for _, c := range r.Cases {
		if !c.Passed() {
			return false
		}
	}
	return true
}

// RunTestFile runs one .policytest.hcl file. policyFiles are the policy
// files to test when the file names no targets; display turns a path into
// the form shown in rule names and errors.
func RunTestFile(ctx context.Context, testPath string, policyFiles []string, display func(string) string) TestFileResult {
	res := TestFileResult{Path: testPath}
	cases, err := runTestFile(ctx, testPath, policyFiles, display)
	if err != nil {
		res.Err = err
		return res
	}
	res.Cases = cases
	return res
}

// testFile is one parsed .policytest.hcl file.
type testFile struct {
	path       string
	targets    []string // as written, nil when there is no policytest block or it names none
	targetsRng hcl.Range

	locals map[string]*localDecl
	inputs map[string]hclsyntax.Expression // the top-level inputs block

	mocks []*mock
}

type mockKind int

const (
	mockResource mockKind = iota
	mockProvider
	mockModule
	mockData
)

func (k mockKind) blockType() string {
	return [...]string{"resource", "provider", "module", "data"}[k]
}

// mock is one resource, provider, module or data block of a test file.
type mock struct {
	kind  mockKind
	first string // the first label: type, provider name or module source
	label string
	rng   hcl.Range

	attrs         hclsyntax.Expression
	priorAttrs    hclsyntax.Expression
	meta          hclsyntax.Expression
	expectFailure hclsyntax.Expression
	skip          hclsyntax.Expression
	inputs        map[string]hclsyntax.Expression
}

func (m *mock) name() string {
	return m.kind.blockType() + "." + m.first + "." + m.label
}

// mockArgs are the arguments each kind of mock takes, from the test
// configuration reference's table of test block attributes.
var mockArgs = map[mockKind]map[string]bool{
	mockProvider: {"attrs": true, "expect_failure": true, "meta": true},
	mockResource: {"attrs": true, "expect_failure": true, "meta": true, "prior_attrs": true, "skip": true},
	mockModule:   {"attrs": true, "expect_failure": true, "meta": true},
	mockData:     {"attrs": true},
}

func parseTestFile(display string, src []byte) (*testFile, error) {
	f, diags := hclsyntax.ParseConfig(src, display, hcl.InitialPos)
	if err := diagsErr(diags); err != nil {
		return nil, err
	}
	body := f.Body.(*hclsyntax.Body)
	tf := &testFile{path: display, locals: map[string]*localDecl{}}
	for _, name := range sortedKeys(body.Attributes) {
		return nil, errorf(body.Attributes[name].SrcRange, "argument %q is not supported at the top level of a .policytest.hcl file", name)
	}
	sawPolicytest := false
	seen := map[string]hcl.Range{}
	for _, blk := range body.Blocks {
		switch blk.Type {
		case "policytest":
			if sawPolicytest {
				return nil, errorf(blk.DefRange(), "a .policytest.hcl file may hold only one policytest block")
			}
			sawPolicytest = true
			if err := tf.decodePolicytest(blk); err != nil {
				return nil, err
			}
		case "locals":
			if len(blk.Labels) != 0 {
				return nil, errorf(blk.DefRange(), "a locals block takes no labels")
			}
			if err := collectLocals(blk, tf.locals, "test"); err != nil {
				return nil, err
			}
		case "inputs":
			if tf.inputs != nil {
				return nil, errorf(blk.DefRange(), "a .policytest.hcl file may hold only one top-level inputs block")
			}
			in, err := decodeInputsBlock(blk)
			if err != nil {
				return nil, err
			}
			tf.inputs = in
		case "resource", "provider", "module", "data":
			kind := map[string]mockKind{"resource": mockResource, "provider": mockProvider, "module": mockModule, "data": mockData}[blk.Type]
			if len(blk.Labels) != 2 {
				return nil, errorf(blk.DefRange(), "a %s block takes two labels", blk.Type)
			}
			m := &mock{kind: kind, first: blk.Labels[0], label: blk.Labels[1], rng: blk.DefRange()}
			if prev, dup := seen[m.name()]; dup {
				return nil, errorf(blk.DefRange(), "%s is already defined at line %d; each test label must be unique within its file", m.name(), prev.Start.Line)
			}
			seen[m.name()] = blk.DefRange()
			if err := m.decode(blk); err != nil {
				return nil, err
			}
			tf.mocks = append(tf.mocks, m)
		default:
			return nil, errorf(blk.DefRange(), "block type %q is not supported in a .policytest.hcl file", blk.Type)
		}
	}
	if err := checkCycles(tf.locals, nil); err != nil {
		return nil, err
	}
	return tf, nil
}

func (tf *testFile) decodePolicytest(blk *hclsyntax.Block) error {
	if len(blk.Labels) != 0 {
		return errorf(blk.DefRange(), "a policytest block takes no labels")
	}
	for _, inner := range blk.Body.Blocks {
		switch inner.Type {
		case "plugins", "terraform_config":
			return errorf(inner.DefRange(), "the %s block is not supported by choudoufu's .policytest.hcl runner", inner.Type)
		default:
			return errorf(inner.DefRange(), "block type %q is not supported in a policytest block", inner.Type)
		}
	}
	for _, key := range sortedKeys(blk.Body.Attributes) {
		attr := blk.Body.Attributes[key]
		if key != "targets" {
			return errorf(attr.SrcRange, "argument %q is not supported in a policytest block", key)
		}
		v, diags := attr.Expr.Value(nil)
		if err := diagsErr(diags); err != nil {
			return err
		}
		if v.IsNull() || !(v.Type().IsTupleType() || v.Type().IsListType()) {
			return errorf(attr.SrcRange, "targets must be a list of paths")
		}
		tf.targets = []string{}
		tf.targetsRng = attr.SrcRange
		for it := v.ElementIterator(); it.Next(); {
			_, ev := it.Element()
			if ev.IsNull() || ev.Type() != cty.String || ev.AsString() == "" {
				return errorf(attr.SrcRange, "targets must be a list of paths")
			}
			tf.targets = append(tf.targets, ev.AsString())
		}
	}
	return nil
}

func decodeInputsBlock(blk *hclsyntax.Block) (map[string]hclsyntax.Expression, error) {
	if len(blk.Labels) != 0 {
		return nil, errorf(blk.DefRange(), "an inputs block takes no labels")
	}
	for _, inner := range blk.Body.Blocks {
		return nil, errorf(inner.DefRange(), "block type %q is not supported in an inputs block", inner.Type)
	}
	out := map[string]hclsyntax.Expression{}
	for name, attr := range blk.Body.Attributes {
		// An input's value is a constant, or calls functions on constants;
		// it refers to nothing, so inputs never depend on what they set.
		if vars := attr.Expr.Variables(); len(vars) > 0 {
			return nil, errorf(vars[0].SourceRange(), "the value of input %q refers to %q; choudoufu's .policytest.hcl runner reads input values that refer to nothing", name, vars[0].RootName())
		}
		out[name] = attr.Expr
	}
	return out, nil
}

func (m *mock) decode(blk *hclsyntax.Block) error {
	allowed := mockArgs[m.kind]
	for _, inner := range blk.Body.Blocks {
		if inner.Type == "inputs" && m.kind != mockData {
			if m.inputs != nil {
				return errorf(inner.DefRange(), "%s may hold only one inputs block", m.name())
			}
			in, err := decodeInputsBlock(inner)
			if err != nil {
				return err
			}
			m.inputs = in
			continue
		}
		return errorf(inner.DefRange(), "block type %q is not supported in a %s block", inner.Type, blk.Type)
	}
	for _, key := range sortedKeys(blk.Body.Attributes) {
		attr := blk.Body.Attributes[key]
		if !allowed[key] {
			return errorf(attr.SrcRange, "argument %q is not supported in a %s block", key, blk.Type)
		}
		switch key {
		case "attrs":
			m.attrs = attr.Expr
		case "prior_attrs":
			m.priorAttrs = attr.Expr
		case "meta":
			m.meta = attr.Expr
		case "expect_failure":
			m.expectFailure = attr.Expr
		case "skip":
			m.skip = attr.Expr
		}
	}
	if m.kind == mockData && m.attrs == nil {
		return errorf(m.rng, "%s needs attrs", m.name())
	}
	return nil
}

// testEnv evaluates the expressions of one test file. Mocks may refer to
// each other's attributes (aws_vpc.main.id, data.aws_ami.x.id), to the
// file's locals and to inputs.
type testEnv struct {
	tf *testFile

	// baseInputs are the inputs every mock sees: each target's defaults,
	// then the top-level inputs block.
	baseInputs map[string]cty.Value

	locals     map[string]cty.Value
	data       map[string]map[string]cty.Value
	resources  map[string]map[string]cty.Value
	byName     map[string]*mock // "resource.T.L" and "data.T.L" to mock
	visiting   map[string]bool
	funcs      map[string]function.Function
	topInputs  map[string]cty.Value
	mockInputs map[*mock]map[string]cty.Value
}

func newTestEnv(tf *testFile, files []*policyFile) (*testEnv, error) {
	env := &testEnv{
		tf:         tf,
		baseInputs: map[string]cty.Value{},
		locals:     map[string]cty.Value{},
		data:       map[string]map[string]cty.Value{},
		resources:  map[string]map[string]cty.Value{},
		byName:     map[string]*mock{},
		visiting:   map[string]bool{},
		funcs:      testFunctions(),
		mockInputs: map[*mock]map[string]cty.Value{},
	}
	for _, m := range tf.mocks {
		env.byName[m.name()] = m
	}

	declared := map[string]bool{}
	for _, pf := range files {
		for _, name := range sortedKeys(pf.inputs) {
			declared[name] = true
			d := pf.inputs[name]
			if d.def == cty.NilVal {
				continue
			}
			v, _ := d.convert(d.def)
			if prev, ok := env.baseInputs[name]; ok && !prev.RawEquals(v) {
				return nil, errorf(d.rng, "input %q has a different default in another targeted policy file; set it in an inputs block", name)
			}
			env.baseInputs[name] = v
		}
	}
	top, err := evalInputs(tf.inputs, declared, env.funcs)
	if err != nil {
		return nil, err
	}
	env.topInputs = top
	for k, v := range top {
		env.baseInputs[k] = v
	}
	for _, m := range tf.mocks {
		in, err := evalInputs(m.inputs, declared, env.funcs)
		if err != nil {
			return nil, err
		}
		env.mockInputs[m] = in
	}
	return env, nil
}

// evalInputs evaluates an inputs block. Every name must be an input some
// targeted policy file declares.
func evalInputs(exprs map[string]hclsyntax.Expression, declared map[string]bool, funcs map[string]function.Function) (map[string]cty.Value, error) {
	out := map[string]cty.Value{}
	for _, name := range sortedKeys(exprs) {
		expr := exprs[name]
		if !declared[name] {
			return nil, errorf(expr.Range(), "input %q is not declared by any policy file this test targets", name)
		}
		if err := checkTestFunctions(expr); err != nil {
			return nil, err
		}
		v, diags := expr.Value(&hcl.EvalContext{Functions: funcs})
		if err := diagsErr(diags); err != nil {
			return nil, err
		}
		out[name] = v
	}
	return out, nil
}

// inputsFor are the input values a mock sets: the top-level inputs block's,
// overridden by the mock's own.
func (env *testEnv) inputsFor(m *mock) map[string]cty.Value {
	out := map[string]cty.Value{}
	for k, v := range env.baseInputs {
		out[k] = v
	}
	if m != nil {
		for k, v := range env.mockInputs[m] {
			out[k] = v
		}
	}
	return out
}

// setInputsFor are the values the mock sets explicitly, for the policies:
// a policy file's own defaults apply to anything not set here.
func (env *testEnv) setInputsFor(m *mock) map[string]cty.Value {
	out := map[string]cty.Value{}
	for k, v := range env.topInputs {
		out[k] = v
	}
	for k, v := range env.mockInputs[m] {
		out[k] = v
	}
	return out
}

// eval evaluates expr for mock m (nil for a local), first evaluating what
// it refers to.
func (env *testEnv) eval(expr hclsyntax.Expression, m *mock) (cty.Value, error) {
	if err := checkTestFunctions(expr); err != nil {
		return cty.NilVal, err
	}
	for _, t := range expr.Variables() {
		root := t.RootName()
		switch root {
		case "local":
			step, ok := stepName(t)
			if !ok {
				return cty.NilVal, errorf(t.SourceRange(), "local must be followed by a name, as in local.<name>")
			}
			if _, err := env.local(step, t.SourceRange()); err != nil {
				return cty.NilVal, err
			}
		case "input":
			step, ok := stepName(t)
			if !ok {
				return cty.NilVal, errorf(t.SourceRange(), "input must be followed by a name, as in input.<name>")
			}
			if _, ok := env.inputsFor(m)[step]; !ok {
				return cty.NilVal, errorf(t.SourceRange(), "input %q has no value here: no targeted policy file gives it a default and no inputs block sets it", step)
			}
		case "data":
			typ, ok := stepName(t)
			if !ok || len(t) < 3 {
				return cty.NilVal, errorf(t.SourceRange(), "data must be followed by a type and a name, as in data.<type>.<name>")
			}
			name, ok := t[2].(hcl.TraverseAttr)
			if !ok {
				return cty.NilVal, errorf(t.SourceRange(), "data must be followed by a type and a name, as in data.<type>.<name>")
			}
			if _, err := env.mockValue("data."+typ+"."+name.Name, t.SourceRange()); err != nil {
				return cty.NilVal, err
			}
		case "attrs", "prior_attrs", "meta":
			return cty.NilVal, errorf(t.SourceRange(), "%s is not available in a .policytest.hcl file; refer to a mock as <type>.<label>", root)
		default:
			name, ok := stepName(t)
			if !ok {
				return cty.NilVal, errorf(t.SourceRange(), "%q is not something a .policytest.hcl expression can refer to; refer to a mock resource as <type>.<label>", root)
			}
			if _, err := env.mockValue("resource."+root+"."+name, t.SourceRange()); err != nil {
				return cty.NilVal, err
			}
		}
	}
	v, diags := expr.Value(env.ctx(m))
	if err := diagsErr(diags); err != nil {
		return cty.NilVal, err
	}
	return v, nil
}

func stepName(t hcl.Traversal) (string, bool) {
	if len(t) < 2 {
		return "", false
	}
	step, ok := t[1].(hcl.TraverseAttr)
	if !ok {
		return "", false
	}
	return step.Name, true
}

func (env *testEnv) ctx(m *mock) *hcl.EvalContext {
	vars := map[string]cty.Value{
		"local": cty.ObjectVal(env.locals),
		"input": cty.ObjectVal(env.inputsFor(m)),
	}
	data := map[string]cty.Value{}
	for typ, byName := range env.data {
		data[typ] = cty.ObjectVal(byName)
	}
	vars["data"] = cty.ObjectVal(data)
	for typ, byName := range env.resources {
		vars[typ] = cty.ObjectVal(byName)
	}
	return &hcl.EvalContext{Variables: vars, Functions: env.funcs}
}

func (env *testEnv) local(name string, rng hcl.Range) (cty.Value, error) {
	if v, ok := env.locals[name]; ok {
		return v, nil
	}
	l, ok := env.tf.locals[name]
	if !ok {
		return cty.NilVal, errorf(rng, "local %q is not defined", name)
	}
	key := "local." + name
	if env.visiting[key] {
		return cty.NilVal, errorf(l.rng, "local %q refers to itself", name)
	}
	env.visiting[key] = true
	defer delete(env.visiting, key)
	v, err := env.eval(l.expr, nil)
	if err != nil {
		return cty.NilVal, err
	}
	env.locals[name] = v
	return v, nil
}

// mockValue is what a reference to a resource or data mock reads: its
// attrs, or for a resource with none, its prior_attrs.
func (env *testEnv) mockValue(key string, rng hcl.Range) (cty.Value, error) {
	m, ok := env.byName[key]
	if !ok {
		return cty.NilVal, errorf(rng, "%s is not defined in this test file", strings.TrimPrefix(key, "resource."))
	}
	store := env.resources
	if m.kind == mockData {
		store = env.data
	}
	if v, ok := store[m.first][m.label]; ok {
		return v, nil
	}
	if env.visiting[key] {
		return cty.NilVal, errorf(m.rng, "%s refers to itself through other mocks", m.name())
	}
	env.visiting[key] = true
	defer delete(env.visiting, key)
	expr := m.attrs
	if expr == nil {
		expr = m.priorAttrs
	}
	v := cty.EmptyObjectVal
	if expr != nil {
		var err error
		v, err = env.eval(expr, m)
		if err != nil {
			return cty.NilVal, err
		}
	}
	if store[m.first] == nil {
		store[m.first] = map[string]cty.Value{}
	}
	store[m.first][m.label] = v
	return v, nil
}

// testFunctions are the functions a test file may call: the policy
// functions without core::getresources, which reads a plan.
func testFunctions() map[string]function.Function {
	fs := functions(nil)
	delete(fs, fnGetResources)
	return fs
}

func checkTestFunctions(expr hclsyntax.Expression) error {
	var firstErr error
	hclsyntax.VisitAll(expr, func(n hclsyntax.Node) hcl.Diagnostics {
		if firstErr != nil {
			return nil
		}
		if call, ok := n.(*hclsyntax.FunctionCallExpr); ok {
			if call.Name == fnGetResources {
				firstErr = errorf(call.NameRange, "function %q reads a plan, and is not available in a .policytest.hcl file", call.Name)
				return nil
			}
			if call.Name == fnGetDataSource {
				firstErr = errorf(call.NameRange, "function %q is not available in a .policytest.hcl file; a data block mocks the data source a policy reads", call.Name)
				return nil
			}
			firstErr = checkFunction(call)
		}
		return nil
	})
	return firstErr
}

// boolArg evaluates expect_failure or skip, false when absent.
func (env *testEnv) boolArg(m *mock, expr hclsyntax.Expression, what string) (bool, error) {
	if expr == nil {
		return false, nil
	}
	v, err := env.eval(expr, m)
	if err != nil {
		return false, err
	}
	v, _ = v.UnmarkDeep()
	if v.IsNull() || !v.IsKnown() || v.Type() != cty.Bool {
		return false, errorf(expr.Range(), "%s: %s must be true or false", m.name(), what)
	}
	return v.True(), nil
}

// objectArg evaluates attrs, prior_attrs or meta: an object or map, or
// absent. present is false when absent, null or empty.
func (env *testEnv) objectArg(m *mock, expr hclsyntax.Expression, what string) (v cty.Value, present bool, err error) {
	if expr == nil {
		return cty.NullVal(cty.DynamicPseudoType), false, nil
	}
	v, err = env.eval(expr, m)
	if err != nil {
		return cty.NilVal, false, err
	}
	if v.IsNull() {
		return v, false, nil
	}
	if !(v.Type().IsObjectType() || v.Type().IsMapType()) {
		return cty.NilVal, false, errorf(expr.Range(), "%s: %s must be an object", m.name(), what)
	}
	return v, v.LengthInt() > 0, nil
}

// metaFields reads a mock's meta, allowing only the documented keys, and
// returns its string values and its tfe_stack and tfe_workspace values.
func (env *testEnv) metaFields(m *mock, allowed ...string) (map[string]cty.Value, error) {
	out := map[string]cty.Value{}
	v, present, err := env.objectArg(m, m.meta, "meta")
	if err != nil || !present {
		return out, err
	}
	ok := map[string]bool{"tfe_stack": true, "tfe_workspace": true}
	for _, a := range allowed {
		ok[a] = true
	}
	for it := v.ElementIterator(); it.Next(); {
		k, ev := it.Element()
		key := k.AsString()
		if !ok[key] {
			return nil, errorf(m.meta.Range(), "%s: meta argument %q is not one a %s mock sets", m.name(), key, m.kind.blockType())
		}
		if key != "tfe_stack" && key != "tfe_workspace" && !ev.IsNull() && ev.Type() != cty.String {
			return nil, errorf(m.meta.Range(), "%s: meta.%s must be a string", m.name(), key)
		}
		out[key] = ev
	}
	return out, nil
}

// withStack fills meta.tfe_stack and meta.tfe_workspace from the mock's
// meta, or with the plan's values (null names, no tags) when it sets none.
func withStack(m map[string]cty.Value, fields map[string]cty.Value) {
	for k, v := range stackAndWorkspace() {
		m[k] = v
	}
	if v, ok := fields["tfe_stack"]; ok && !v.IsNull() {
		m["tfe_stack"] = v
	}
	if v, ok := fields["tfe_workspace"]; ok && !v.IsNull() {
		m["tfe_workspace"] = v
	}
}

func strOr(fields map[string]cty.Value, key string, def cty.Value) cty.Value {
	if v, ok := fields[key]; ok {
		if v.IsNull() {
			return cty.NullVal(cty.String)
		}
		return v
	}
	return def
}

// buildSubjects turns the mocks into the subjects a policy evaluates:
// resource changes, providers and modules, and the resources
// core::getresources returns. Skipped resource mocks are visible to
// core::getresources and are not evaluated. Data mocks only supply values.
func (env *testEnv) buildSubjects() (*planData, map[*change]*mock, error) {
	pd := &planData{byType: map[string][]cty.Value{}, hasConfig: true}
	owner := map[*change]*mock{}
	type pending struct {
		list *[]change
		idx  int
		m    *mock
	}
	var placed []pending
	for _, m := range env.tf.mocks {
		switch m.kind {
		case mockData:
			if _, err := env.mockValue(m.name(), m.rng); err != nil {
				return nil, nil, err
			}
		case mockResource:
			c, skip, err := env.resourceChange(m)
			if err != nil {
				return nil, nil, err
			}
			if c.op != opDelete {
				pd.byType[c.typ] = append(pd.byType[c.typ], c.attrs)
			}
			if !skip {
				pd.changes = append(pd.changes, c)
				placed = append(placed, pending{&pd.changes, len(pd.changes) - 1, m})
			}
		case mockProvider:
			c, err := env.providerChange(m)
			if err != nil {
				return nil, nil, err
			}
			pd.providers = append(pd.providers, c)
			placed = append(placed, pending{&pd.providers, len(pd.providers) - 1, m})
		case mockModule:
			c, err := env.moduleChange(m)
			if err != nil {
				return nil, nil, err
			}
			pd.modules = append(pd.modules, c)
			placed = append(placed, pending{&pd.modules, len(pd.modules) - 1, m})
		}
	}
	// The slices are complete, so their elements' addresses are stable.
	for _, p := range placed {
		owner[&(*p.list)[p.idx]] = p.m
	}
	return pd, owner, nil
}

func (env *testEnv) resourceChange(m *mock) (change, bool, error) {
	skip, err := env.boolArg(m, m.skip, "skip")
	if err != nil {
		return change{}, false, err
	}
	attrs, hasAttrs, err := env.objectArg(m, m.attrs, "attrs")
	if err != nil {
		return change{}, false, err
	}
	prior, hasPrior, err := env.objectArg(m, m.priorAttrs, "prior_attrs")
	if err != nil {
		return change{}, false, err
	}
	fields, err := env.metaFields(m, "module_path", "operation", "provider_type", "type")
	if err != nil {
		return change{}, false, err
	}

	op := ""
	if v, ok := fields["operation"]; ok && !v.IsNull() {
		op = v.AsString()
		switch op {
		case opCreate, opNoOp:
			if hasPrior {
				return change{}, false, errorf(m.rng, "%s: meta.operation is %q, which has no prior_attrs", m.name(), op)
			}
			if !hasAttrs {
				return change{}, false, errorf(m.rng, "%s: meta.operation is %q, which needs attrs", m.name(), op)
			}
		case opUpdate:
			if !hasAttrs || !hasPrior {
				return change{}, false, errorf(m.rng, "%s: meta.operation is \"update\", which needs both attrs and prior_attrs", m.name())
			}
		case opDelete:
			if !hasPrior {
				return change{}, false, errorf(m.rng, "%s: meta.operation is \"delete\", which needs prior_attrs", m.name())
			}
			if hasAttrs && !allAttrsNull(attrs) {
				return change{}, false, errorf(m.rng, "%s: meta.operation is \"delete\", whose attrs are all null", m.name())
			}
		default:
			return change{}, false, errorf(m.rng, "%s: meta.operation %q is not one of create, update, delete or no-op", m.name(), op)
		}
	} else {
		// The operation follows from attrs and prior_attrs; no-op is never
		// inferred.
		switch {
		case hasAttrs && !hasPrior:
			op = opCreate
		case hasAttrs && hasPrior:
			op = opUpdate
		case hasPrior:
			op = opDelete
		default:
			return change{}, false, errorf(m.rng, "%s needs attrs or prior_attrs, and has neither", m.name())
		}
	}

	typ := m.first
	if v, ok := fields["type"]; ok && !v.IsNull() && v.AsString() != typ {
		return change{}, false, errorf(m.rng, "%s: meta.type is %q, and the block's type label is %q", m.name(), v.AsString(), typ)
	}
	providerType := strings.SplitN(typ, "_", 2)[0]
	if v, ok := fields["provider_type"]; ok && !v.IsNull() {
		providerType = v.AsString()
	}
	modulePath := "."
	if v, ok := fields["module_path"]; ok && !v.IsNull() {
		modulePath = v.AsString()
	}

	c := change{
		kind:         kindResource,
		address:      typ + "." + m.label,
		typ:          typ,
		modulePath:   modulePath,
		providerType: providerType,
		op:           op,
		matchNames:   []string{typ},
		prior:        cty.NullVal(cty.DynamicPseudoType),
	}
	switch op {
	case opDelete:
		c.attrs = allNull(prior)
		c.prior = prior
	case opUpdate:
		c.attrs = attrs
		c.prior = prior
	default:
		c.attrs = attrs
	}
	meta := map[string]cty.Value{
		"module_path":   cty.StringVal(modulePath),
		"operation":     cty.StringVal(op),
		"provider_type": cty.StringVal(providerType),
		"type":          cty.StringVal(typ),
	}
	withStack(meta, fields)
	c.meta = cty.ObjectVal(meta)
	return c, skip, nil
}

func allAttrsNull(v cty.Value) bool {
	for it := v.ElementIterator(); it.Next(); {
		_, ev := it.Element()
		if !ev.IsNull() {
			return false
		}
	}
	return true
}

// defaultRegistry is the host a two-part provider source ("hashicorp/aws")
// in a mock is read with: the documentation's provider example treats
// meta.source = "hashicorp/aws" as "registry.terraform.io/hashicorp/aws".
const defaultRegistry = "registry.terraform.io"

func (env *testEnv) providerChange(m *mock) (change, error) {
	fields, err := env.metaFields(m, "alias", "name", "namespace", "source", "type", "version")
	if err != nil {
		return change{}, err
	}
	attrs, _, err := env.objectArg(m, m.attrs, "attrs")
	if err != nil {
		return change{}, err
	}
	if attrs.IsNull() {
		attrs = cty.EmptyObjectVal
	}
	source := strOr(fields, "source", cty.NullVal(cty.String))
	namespace, typ := cty.NullVal(cty.String), cty.StringVal(m.first)
	if !source.IsNull() {
		parts := strings.Split(source.AsString(), "/")
		if len(parts) == 2 {
			source = cty.StringVal(defaultRegistry + "/" + source.AsString())
			parts = strings.Split(source.AsString(), "/")
		}
		typ = cty.StringVal(parts[len(parts)-1])
		if len(parts) >= 2 {
			namespace = cty.StringVal(parts[len(parts)-2])
		}
	}
	meta := map[string]cty.Value{
		"alias":     strOr(fields, "alias", cty.NullVal(cty.String)),
		"name":      strOr(fields, "name", cty.StringVal(m.first)),
		"namespace": strOr(fields, "namespace", namespace),
		"source":    source,
		"type":      strOr(fields, "type", typ),
		"version":   strOr(fields, "version", cty.NullVal(cty.String)),
	}
	withStack(meta, fields)
	names := []string{m.first}
	for _, k := range []string{"name", "type"} {
		if v := meta[k]; !v.IsNull() {
			names = append(names, v.AsString())
		}
	}
	return change{
		kind:       kindProvider,
		address:    m.name(),
		typ:        m.first,
		matchNames: names,
		meta:       cty.ObjectVal(meta),
		attrs:      attrs,
		prior:      cty.NullVal(cty.DynamicPseudoType),
	}, nil
}

func (env *testEnv) moduleChange(m *mock) (change, error) {
	fields, err := env.metaFields(m, "address", "source", "version")
	if err != nil {
		return change{}, err
	}
	attrs, _, err := env.objectArg(m, m.attrs, "attrs")
	if err != nil {
		return change{}, err
	}
	if attrs.IsNull() {
		attrs = cty.EmptyObjectVal
	}
	meta := map[string]cty.Value{
		"address": strOr(fields, "address", cty.NullVal(cty.String)),
		"source":  strOr(fields, "source", cty.StringVal(m.first)),
		"version": strOr(fields, "version", cty.NullVal(cty.String)),
	}
	withStack(meta, fields)
	names := []string{m.first}
	if v := meta["source"]; !v.IsNull() && v.AsString() != m.first {
		names = append(names, v.AsString())
	}
	return change{
		kind:       kindModule,
		address:    m.name(),
		typ:        m.first,
		matchNames: names,
		meta:       cty.ObjectVal(meta),
		attrs:      attrs,
		prior:      cty.NullVal(cty.DynamicPseudoType),
	}, nil
}

// resolveTargets turns a test file's targets into policy files. A target is
// a policy file or a directory of them, relative to the test file's
// directory; one that matches no policy file is an error.
func resolveTargets(testPath string, tf *testFile) ([]string, error) {
	base := filepath.Dir(testPath)
	var out []string
	seen := map[string]bool{}
	for _, t := range tf.targets {
		p := t
		if !filepath.IsAbs(p) {
			p = filepath.Join(base, p)
		}
		info, err := os.Stat(p)
		if err != nil {
			return nil, errorf(tf.targetsRng, "target %q: %s", t, err)
		}
		var found []string
		if info.IsDir() {
			err := filepath.WalkDir(p, func(path string, d os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.Type()&os.ModeSymlink != 0 {
					return fmt.Errorf("%s is a symlink, which the runner does not follow", path)
				}
				if !d.IsDir() && strings.HasSuffix(d.Name(), PolicySuffix) {
					found = append(found, path)
				}
				return nil
			})
			if err != nil {
				return nil, errorf(tf.targetsRng, "target %q: %s", t, err)
			}
		} else if strings.HasSuffix(p, PolicySuffix) {
			found = []string{p}
		}
		if len(found) == 0 {
			return nil, errorf(tf.targetsRng, "target %q matches no %s file", t, PolicySuffix)
		}
		for _, f := range found {
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

func runTestFile(ctx context.Context, testPath string, policyFiles []string, display func(string) string) ([]TestCase, error) {
	src, err := os.ReadFile(testPath)
	if err != nil {
		return nil, err
	}
	tf, err := parseTestFile(display(testPath), src)
	if err != nil {
		return nil, err
	}
	targets := policyFiles
	if tf.targets != nil {
		targets, err = resolveTargets(testPath, tf)
		if err != nil {
			return nil, err
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("%s: there are no %s files to test", display(testPath), PolicySuffix)
	}
	var files []*policyFile
	for _, p := range targets {
		psrc, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		// core::getdatasource runs against the file's data blocks, with
		// no flag (GitHub issue #2497).
		pf, err := parseFile(display(p), psrc, parseOptions{dataSources: true})
		if err != nil {
			return nil, err
		}
		files = append(files, pf)
	}

	env, err := newTestEnv(tf, files)
	if err != nil {
		return nil, err
	}
	pd, owner, err := env.buildSubjects()
	if err != nil {
		return nil, err
	}

	var subjects []*change
	for i := range pd.changes {
		subjects = append(subjects, &pd.changes[i])
	}
	for i := range pd.providers {
		subjects = append(subjects, &pd.providers[i])
	}
	for i := range pd.modules {
		subjects = append(subjects, &pd.modules[i])
	}
	// Report in file order.
	order := map[*mock]int{}
	for i, m := range tf.mocks {
		order[m] = i
	}
	sort.SliceStable(subjects, func(i, j int) bool { return order[owner[subjects[i]]] < order[owner[subjects[j]]] })

	var cases []TestCase
	for _, c := range subjects {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m := owner[c]
		expect, err := env.boolArg(m, m.expectFailure, "expect_failure")
		if err != nil {
			return nil, err
		}
		tc := TestCase{Name: m.name(), ExpectFailure: expect}
		set := env.setInputsFor(m)
		for _, pf := range files {
			for _, rp := range pf.policies {
				if rp.matches(c) && (rp.kind != kindResource || rp.appliesTo(c.op)) {
					tc.Matched++
				}
			}
			out, err := evaluateFileWith(ctx, pf, pd, evalOptions{inputs: set, only: c, reader: mockDataReader{env: env}})
			if err != nil {
				return nil, fmt.Errorf("%s: %w", m.name(), err)
			}
			tc.Failures = append(tc.Failures, out.failures...)
		}
		// A mock no policy matches only supplies values to others, and is
		// not a test case, unless it expects a failure: then it fails.
		if tc.Matched == 0 && !tc.ExpectFailure {
			continue
		}
		cases = append(cases, tc)
	}
	return cases, nil
}
