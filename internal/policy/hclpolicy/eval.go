// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hclpolicy

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
	"github.com/zclconf/go-cty/cty/function"

	"github.com/intentius/choudoufu/internal/policy"
)

// fileEval evaluates one policy file against one plan.
type fileEval struct {
	pf    *policyFile
	pd    *planData
	funcs map[string]function.Function

	inputs      cty.Value
	localValues map[string]cty.Value // file-level, all evaluated up front
	out         *fileOutcome

	// readErr is the first core::getdatasource call that failed. It fails
	// the file whatever the expression around the call does with the
	// error, core::try included (GitHub issue #2497).
	readErr error
	// reads holds each core::getdatasource result by its call, so a call
	// repeated for every resource a policy matches reads once.
	reads map[string]cty.Value
}

// evalOptions narrow an evaluation, for .policytest.hcl files.
type evalOptions struct {
	// inputs are input values set from outside, by name; nil in a plan
	// check, which takes each input's default.
	inputs map[string]cty.Value
	// only, when set, is the one subject evaluated; every other subject is
	// still visible to core::getresources.
	only *change
	// reader answers core::getdatasource. nil when parseFile refused the
	// function.
	reader DataSourceReader
}

// fileOutcome is what one file concluded: the result, and the findings of
// the enforce blocks and filters that failed, whatever their level.
type fileOutcome struct {
	res      *policy.Result
	failures []policy.Finding
}

func evaluateFileWith(ctx context.Context, pf *policyFile, pd *planData, opts evalOptions) (*fileOutcome, error) {
	fe := &fileEval{
		pf:          pf,
		pd:          pd,
		funcs:       functions(pd),
		localValues: map[string]cty.Value{},
		out:         &fileOutcome{},
		reads:       map[string]cty.Value{},
	}
	if opts.reader != nil {
		fe.funcs[fnGetDataSource] = fe.getDataSourceFunc(ctx, opts.reader)
	}
	inputs, err := pf.resolveInputs(opts.inputs)
	if err != nil {
		return nil, err
	}
	fe.inputs = inputs

	// File-level locals are evaluated once, whether or not a policy uses
	// them, so a broken one is always reported.
	for _, name := range sortedKeys(pf.locals) {
		if _, err := fe.fileLocal(name); err != nil {
			return nil, err
		}
	}

	res := &policy.Result{}
	for _, rp := range pf.policies {
		rule := fmt.Sprintf("%s: %s", pf.display, rp.describe())
		if rp.kind != kindResource {
			if !pd.hasConfig {
				// Providers and modules come from the plan's
				// configuration; without it the policy would match
				// nothing and pass unseen.
				return nil, errorf(rp.defRange, "%s needs the plan's configuration, and this plan document has none", rp.describe())
			}
			subjects := pd.providers
			if rp.kind == kindModule {
				subjects = pd.modules
			}
			for i := range subjects {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				c := &subjects[i]
				if !rp.matches(c) || (opts.only != nil && c != opts.only) {
					continue
				}
				if err := fe.judge(rp, c, rule, res); err != nil {
					return nil, err
				}
			}
			continue
		}
		if rp.needsCoverageWarning() && opts.only == nil {
			res.Warnings = append(res.Warnings, policy.Finding{
				Rule: rule,
				Message: "this policy calls core::getresources but its operations leave out no-op, " +
					"so it runs only for resources this plan changes and can miss resources that already exist",
			})
		}
		for _, c := range pd.forgotten {
			if opts.only != nil {
				break
			}
			if matchType(rp.typePattern, c.typ) {
				return nil, errorf(rp.defRange, "%s matches %s, which the plan forgets; the .policy.hcl evaluator does not evaluate the forget action", rp.describe(), c.address)
			}
		}
		for i := range pd.changes {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			c := &pd.changes[i]
			if !rp.matches(c) || !rp.appliesTo(c.op) || (opts.only != nil && c != opts.only) {
				continue
			}
			if err := fe.judge(rp, c, rule, res); err != nil {
				return nil, err
			}
		}
	}
	if fe.readErr != nil {
		return nil, fe.readErr
	}
	fe.out.res = res
	return fe.out, nil
}

// judge evaluates one policy against one subject and adds its findings to
// res: failures as denials or warnings by the policy's level, and passing
// info_messages as warnings.
func (fe *fileEval) judge(rp *resourcePolicy, c *change, rule string, res *policy.Result) error {
	findings, infos, err := fe.evalInstance(rp, c, rule)
	if fe.readErr != nil {
		return fe.readErr
	}
	if err != nil {
		return err
	}
	fe.out.failures = append(fe.out.failures, findings...)
	if rp.mandatory {
		res.Denials = append(res.Denials, findings...)
	} else {
		res.Warnings = append(res.Warnings, findings...)
	}
	res.Warnings = append(res.Warnings, infos...)
	return nil
}

// matches reports whether the policy's first label matches the subject.
func (rp *resourcePolicy) matches(c *change) bool {
	if c.kind != rp.kind {
		return false
	}
	for _, name := range c.matchNames {
		if matchType(rp.typePattern, name) {
			return true
		}
	}
	return false
}

func (rp *resourcePolicy) appliesTo(op string) bool {
	for _, o := range rp.operations {
		if o == op {
			return true
		}
	}
	return false
}

// matchType matches a resource type against a policy's type label, in which
// "*" stands for any run of characters.
func matchType(pattern, typ string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == typ
	}
	if !strings.HasPrefix(typ, parts[0]) {
		return false
	}
	rest := typ[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, mid := range parts[1 : len(parts)-1] {
		i := strings.Index(rest, mid)
		if i < 0 {
			return false
		}
		rest = rest[i+len(mid):]
	}
	return len(rest) >= len(last) && strings.HasSuffix(rest, last)
}

func (fe *fileEval) fileCtx() *hcl.EvalContext {
	return &hcl.EvalContext{
		Variables: map[string]cty.Value{
			"input": fe.inputs,
			"local": cty.ObjectVal(fe.localValues),
		},
		Functions: fe.funcs,
	}
}

// fileLocal evaluates a file-level local and the file-level locals it
// depends on. checkCycles has already ruled out cycles.
func (fe *fileEval) fileLocal(name string) (cty.Value, error) {
	if v, ok := fe.localValues[name]; ok {
		return v, nil
	}
	l := fe.pf.locals[name]
	for _, dep := range localRefs(l.expr) {
		if _, err := fe.fileLocal(dep); err != nil {
			return cty.NilVal, err
		}
	}
	v, diags := l.expr.Value(fe.fileCtx())
	if fe.readErr != nil {
		return cty.NilVal, fe.readErr
	}
	if err := diagsErr(diags); err != nil {
		return cty.NilVal, err
	}
	fe.localValues[name] = v
	return v, nil
}

// instance is the evaluation of one policy against one change.
type instance struct {
	fe     *fileEval
	rp     *resourcePolicy
	c      *change
	locals map[string]cty.Value // file-level and the policy locals evaluated so far
}

// evalInstance returns the findings of the enforce blocks that failed, and,
// for each enforce block that passed with an info_message, that message.
func (fe *fileEval) evalInstance(rp *resourcePolicy, c *change, rule string) (findings, infos []policy.Finding, err error) {
	in := &instance{fe: fe, rp: rp, c: c, locals: map[string]cty.Value{}}
	for k, v := range fe.localValues {
		in.locals[k] = v
	}

	if rp.filter != nil {
		v, err := in.eval(rp.filter)
		if err != nil {
			return nil, nil, err
		}
		if !v.IsKnown() {
			// Whether the policy applies is not known until apply. It
			// counts as failed at the policy's own level.
			return []policy.Finding{{
				Rule:     rule,
				Resource: c.address,
				Message:  fmt.Sprintf("the filter cannot be decided %s because it depends on %s; counted as failed", c.undecided(), in.unknownNames(rp.filter)),
			}}, nil, nil
		}
		ok, err := asBool(v, rp.filter, "filter")
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			return nil, nil, nil
		}
	}

	for _, e := range rp.enforces {
		v, err := in.eval(e.condition)
		if err != nil {
			return nil, nil, err
		}
		if !v.IsKnown() {
			findings = append(findings, policy.Finding{
				Rule:     rule,
				Resource: c.address,
				Message: fmt.Sprintf("%s: the condition cannot be decided %s because it depends on %s; counted as failed",
					in.message(e), c.undecided(), in.unknownNames(e.condition)),
			})
			continue
		}
		ok, err := asBool(v, e.condition, "condition")
		if err != nil {
			return nil, nil, err
		}
		if ok {
			// An info_message is shown whether the policy passes or
			// fails. A result has denials and warnings only, so on a pass
			// it is a warning, which is printed and refuses nothing.
			if e.infoMessage != nil {
				if s, ok := in.str(e.infoMessage); ok {
					infos = append(infos, policy.Finding{Rule: rule, Resource: c.address, Message: infoPrefix + s})
				}
			}
			continue
		}
		findings = append(findings, policy.Finding{
			Rule:     rule,
			Resource: c.address,
			Message:  in.message(e),
		})
	}
	return findings, infos, nil
}

// infoPrefix starts the warning that carries a passing enforce block's
// info_message.
const infoPrefix = "info: "

// message renders an enforce block's error_message, followed by its
// info_message when it has one. A message that cannot be rendered yet
// falls back to naming the enforce block.
func (in *instance) message(e *enforceBlock) string {
	msg := fmt.Sprintf("the condition of the enforce block at line %d failed", e.rng.Start.Line)
	if e.errorMessage != nil {
		if s, ok := in.str(e.errorMessage); ok {
			msg = s
		}
	}
	if e.infoMessage != nil {
		if s, ok := in.str(e.infoMessage); ok {
			msg += " (" + s + ")"
		}
	}
	return msg
}

func (in *instance) str(expr hclsyntax.Expression) (string, bool) {
	v, err := in.eval(expr)
	if err != nil || !v.IsWhollyKnown() || v.IsNull() {
		return "", false
	}
	v, _ = v.UnmarkDeep()
	v, cerr := convert.Convert(v, cty.String)
	if cerr != nil || v.IsNull() || !v.IsKnown() {
		return "", false
	}
	return v.AsString(), true
}

func asBool(v cty.Value, expr hclsyntax.Expression, what string) (bool, error) {
	v, _ = v.UnmarkDeep()
	rng := expr.Range()
	if v.IsNull() {
		return false, errorf(rng, "the %s is null; it must be true or false", what)
	}
	b, err := convert.Convert(v, cty.Bool)
	if err != nil {
		return false, errorf(rng, "the %s must be true or false: %s", what, err)
	}
	return b.True(), nil
}

// undecided says when a value the plan does not know would be known.
func (c *change) undecided() string {
	if c.kind == kindResource {
		return "until apply"
	}
	return "from the plan"
}

// attrs is the subject's attrs. For a provider or module read from a plan,
// which records only the arguments the configuration sets, an argument the
// policy reads and the configuration leaves out is not known: the provider
// may take it from the environment, and the module from its default.
func (in *instance) attrs() cty.Value {
	a := in.c.attrs
	if !in.c.openAttrs || len(in.rp.attrNames) == 0 || a.IsNull() || !a.Type().IsObjectType() {
		return a
	}
	missing := false
	for _, name := range in.rp.attrNames {
		if !a.Type().HasAttribute(name) {
			missing = true
			break
		}
	}
	if !missing {
		return a
	}
	out := a.AsValueMap()
	if out == nil {
		out = map[string]cty.Value{}
	}
	for _, name := range in.rp.attrNames {
		if _, ok := out[name]; !ok {
			out[name] = cty.DynamicVal
		}
	}
	return cty.ObjectVal(out)
}

func (in *instance) ctx() *hcl.EvalContext {
	return &hcl.EvalContext{
		Variables: map[string]cty.Value{
			"attrs":       in.attrs(),
			"prior_attrs": in.c.prior,
			"meta":        in.c.meta,
			"input":       in.fe.inputs,
			"local":       cty.ObjectVal(in.locals),
		},
		Functions: in.fe.funcs,
	}
}

// eval evaluates expr after evaluating the policy locals it needs.
func (in *instance) eval(expr hclsyntax.Expression) (cty.Value, error) {
	for _, dep := range localRefs(expr) {
		if _, err := in.local(dep); err != nil {
			return cty.NilVal, err
		}
	}
	v, diags := expr.Value(in.ctx())
	if in.fe.readErr != nil {
		return cty.NilVal, in.fe.readErr
	}
	if err := diagsErr(diags); err != nil {
		return cty.NilVal, err
	}
	return v, nil
}

func (in *instance) local(name string) (cty.Value, error) {
	if v, ok := in.locals[name]; ok {
		return v, nil
	}
	l, ok := in.rp.locals[name]
	if !ok {
		// checkExpr has already rejected undefined locals.
		return cty.NilVal, fmt.Errorf("local %q is not defined", name)
	}
	v, err := in.eval(l.expr)
	if err != nil {
		return cty.NilVal, err
	}
	in.locals[name] = v
	return v, nil
}

// unknownNames names the attributes, reached directly or through locals,
// that leave expr unknown until apply.
func (in *instance) unknownNames(expr hclsyntax.Expression) string {
	var names []string
	seen := map[string]bool{}
	visited := map[string]bool{}
	ctx := in.ctx()
	var walk func(e hcl.Expression)
	walk = func(e hcl.Expression) {
		for _, t := range e.Variables() {
			switch t.RootName() {
			case "local":
				step, ok := t[1].(hcl.TraverseAttr)
				if !ok || visited[step.Name] {
					continue
				}
				visited[step.Name] = true
				v, ok := in.locals[step.Name]
				if !ok || v.IsWhollyKnown() {
					continue
				}
				before := len(names)
				if l, ok := in.rp.locals[step.Name]; ok {
					walk(l.expr)
				} else if l, ok := in.fe.pf.locals[step.Name]; ok {
					walk(l.expr)
				}
				if len(names) == before {
					add(&names, seen, "local."+step.Name)
				}
			case "attrs", "prior_attrs", "meta":
				v, diags := t.TraverseAbs(ctx)
				if diags.HasErrors() || v.IsWhollyKnown() {
					continue
				}
				add(&names, seen, traversalString(t))
			}
		}
	}
	walk(expr)
	if len(names) == 0 {
		return "a value not known until apply"
	}
	return strings.Join(names, ", ")
}

func add(names *[]string, seen map[string]bool, s string) {
	if !seen[s] {
		seen[s] = true
		*names = append(*names, s)
	}
}

// traversalString renders a reference such as attrs.tags["env"].
func traversalString(t hcl.Traversal) string {
	var b strings.Builder
	for _, step := range t {
		switch s := step.(type) {
		case hcl.TraverseRoot:
			b.WriteString(s.Name)
		case hcl.TraverseAttr:
			b.WriteString(".")
			b.WriteString(s.Name)
		case hcl.TraverseIndex:
			switch {
			case s.Key.Type() == cty.String && s.Key.IsKnown() && !s.Key.IsNull():
				fmt.Fprintf(&b, "[%q]", s.Key.AsString())
			case s.Key.Type() == cty.Number && s.Key.IsKnown() && !s.Key.IsNull():
				fmt.Fprintf(&b, "[%s]", s.Key.AsBigFloat().Text('f', -1))
			default:
				b.WriteString("[...]")
			}
		case hcl.TraverseSplat:
			b.WriteString("[*]")
		}
	}
	return b.String()
}
