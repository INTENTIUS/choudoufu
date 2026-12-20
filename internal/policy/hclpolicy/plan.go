// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hclpolicy

import (
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/lang/marks"
)

// The four operations a resource_policy can name.
const (
	opCreate = "create"
	opUpdate = "update"
	opDelete = "delete"
	opNoOp   = "no-op"
)

// change is one evaluation subject: one managed resource instance under one
// operation (a replace yields two changes, a delete and a create), one
// provider configuration, or one module call.
type change struct {
	kind         blockKind
	address      string
	typ          string // a resource's type, a provider's local name, a module's source
	modulePath   string
	providerType string
	op           string

	// matchNames are the names a policy's first label is matched against:
	// a resource's type; a provider's local name and its type; a module's
	// source.
	matchNames []string

	// meta is the value of meta.
	meta cty.Value

	// openAttrs is true when attrs holds only the arguments the
	// configuration sets, as for providers and modules read from a plan:
	// an argument a policy reads that is not there is not known.
	openAttrs bool

	// attrs is the value after the run (all null for a delete), with
	// values not known until apply as unknown values.
	attrs cty.Value
	// prior is the value before the run, or null for create and no-op.
	prior cty.Value
}

// planData is what the evaluator reads from one show -json document.
type planData struct {
	changes []change

	// providers and modules are the provider configurations and module
	// calls the plan's configuration declares.
	providers []change
	modules   []change

	// hasConfig is true when the plan document has a configuration, which
	// is where providers and modules are read from.
	hasConfig bool

	// forgotten lists managed instances the plan forgets, by type, so a
	// policy that matches one can refuse rather than skip it.
	forgotten []change

	// byType holds, for core::getresources, the attributes each managed
	// resource instance has after the run, keyed by resource type, in plan
	// order. Instances the plan deletes or forgets are absent.
	byType map[string][]cty.Value
}

// readPlan pulls the managed resource changes out of a decoded show -json
// document.
func readPlan(doc map[string]any) (*planData, error) {
	pd := &planData{byType: map[string][]cty.Value{}}
	if err := readConfiguration(doc, pd); err != nil {
		return nil, err
	}
	raw, ok := doc["resource_changes"]
	if !ok || raw == nil {
		return pd, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("plan: resource_changes is not a list")
	}
	for i, item := range list {
		rc, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("plan: resource_changes[%d] is not an object", i)
		}
		if mode, _ := rc["mode"].(string); mode != "managed" {
			continue
		}
		address, _ := rc["address"].(string)
		typ, _ := rc["type"].(string)
		if address == "" || typ == "" {
			return nil, fmt.Errorf("plan: resource_changes[%d] has no address or type", i)
		}
		ch, ok := rc["change"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("plan: %s has no change object", address)
		}
		providerName, _ := rc["provider_name"].(string)
		moduleAddr, _ := rc["module_address"].(string)
		base := change{
			kind:         kindResource,
			address:      address,
			typ:          typ,
			modulePath:   modulePath(moduleAddr),
			providerType: providerType(providerName),
			matchNames:   []string{typ},
		}

		// Values the plan marks sensitive carry the sensitive mark, so
		// core::issensitive sees them.
		before := jsonToCty(ch["before"], nil, ch["before_sensitive"])
		after := jsonToCty(ch["after"], ch["after_unknown"], ch["after_sensitive"])

		actions, err := actionList(ch["actions"])
		if err != nil {
			return nil, fmt.Errorf("plan: %s: %w", address, err)
		}
		null := cty.NullVal(cty.DynamicPseudoType)
		mk := func(op string, attrs, prior cty.Value) change {
			c := base
			c.op = op
			c.attrs = attrs
			c.prior = prior
			c.meta = resourceMeta(c.modulePath, op, c.providerType, typ)
			return c
		}
		switch strings.Join(actions, ",") {
		case "no-op":
			pd.changes = append(pd.changes, mk(opNoOp, after, null))
			pd.byType[typ] = append(pd.byType[typ], after)
		case "create":
			pd.changes = append(pd.changes, mk(opCreate, after, null))
			pd.byType[typ] = append(pd.byType[typ], after)
		case "update":
			pd.changes = append(pd.changes, mk(opUpdate, after, before))
			pd.byType[typ] = append(pd.byType[typ], after)
		case "delete":
			pd.changes = append(pd.changes, mk(opDelete, allNull(before), before))
		case "delete,create", "create,delete":
			// A replace is evaluated as a delete and a create.
			pd.changes = append(pd.changes, mk(opDelete, allNull(before), before))
			pd.changes = append(pd.changes, mk(opCreate, after, null))
			pd.byType[typ] = append(pd.byType[typ], after)
		case "forget":
			pd.forgotten = append(pd.forgotten, mk("forget", null, before))
		default:
			return nil, fmt.Errorf("plan: %s has actions %q, which the .policy.hcl evaluator does not know how to evaluate", address, actions)
		}
	}
	return pd, nil
}

// stackAndWorkspace are meta.tfe_stack and meta.tfe_workspace, which
// describe HCP Terraform stacks and workspaces: null names and no tags.
func stackAndWorkspace() map[string]cty.Value {
	return map[string]cty.Value{
		"tfe_stack": cty.ObjectVal(map[string]cty.Value{
			"deployment_group": cty.NullVal(cty.String),
			"deployment_name":  cty.NullVal(cty.String),
			"stack_name":       cty.NullVal(cty.String),
		}),
		"tfe_workspace": cty.ObjectVal(map[string]cty.Value{
			"tags": cty.MapValEmpty(cty.String),
		}),
	}
}

func resourceMeta(modulePath, op, providerType, typ string) cty.Value {
	m := stackAndWorkspace()
	m["module_path"] = cty.StringVal(modulePath)
	m["operation"] = cty.StringVal(op)
	m["provider_type"] = cty.StringVal(providerType)
	m["type"] = cty.StringVal(typ)
	return cty.ObjectVal(m)
}

// readConfiguration reads the provider configurations and module calls
// from the plan's configuration.
func readConfiguration(doc map[string]any, pd *planData) error {
	raw, ok := doc["configuration"]
	if !ok || raw == nil {
		return nil
	}
	cfg, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("plan: configuration is not an object")
	}
	pd.hasConfig = true

	if raw, ok := cfg["provider_config"]; ok && raw != nil {
		pcs, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("plan: configuration.provider_config is not an object")
		}
		for _, key := range sortedKeys(pcs) {
			pc, ok := pcs[key].(map[string]any)
			if !ok {
				return fmt.Errorf("plan: configuration.provider_config[%q] is not an object", key)
			}
			c, err := providerChange(key, pc)
			if err != nil {
				return err
			}
			pd.providers = append(pd.providers, c)
		}
	}

	if raw, ok := cfg["root_module"]; ok && raw != nil {
		root, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("plan: configuration.root_module is not an object")
		}
		if err := readModuleCalls(root, "", pd); err != nil {
			return err
		}
	}
	return nil
}

func providerChange(key string, pc map[string]any) (change, error) {
	name, _ := pc["name"].(string)
	fullName, _ := pc["full_name"].(string)
	alias, _ := pc["alias"].(string)
	moduleAddr, _ := pc["module_address"].(string)
	constraint, _ := pc["version_constraint"].(string)
	if name == "" || fullName == "" {
		return change{}, fmt.Errorf("plan: configuration.provider_config[%q] has no name or full_name", key)
	}
	parts := strings.Split(fullName, "/")
	typ := parts[len(parts)-1]
	namespace := cty.NullVal(cty.String)
	if len(parts) >= 2 {
		namespace = cty.StringVal(parts[len(parts)-2])
	}
	aliasVal := cty.NullVal(cty.String)
	address := fmt.Sprintf("provider[%q]", fullName)
	if alias != "" {
		aliasVal = cty.StringVal(alias)
		address += "." + alias
	}
	if moduleAddr != "" {
		address = moduleAddr + "." + address
	}
	attrs, err := expressionsToCty(pc["expressions"])
	if err != nil {
		return change{}, fmt.Errorf("plan: provider %s: %w", address, err)
	}
	m := stackAndWorkspace()
	m["alias"] = aliasVal
	m["name"] = cty.StringVal(name)
	m["namespace"] = namespace
	m["source"] = cty.StringVal(fullName)
	m["type"] = cty.StringVal(typ)
	m["version"] = versionFromConstraint(constraint)
	return change{
		kind:       kindProvider,
		address:    address,
		typ:        name,
		matchNames: []string{name, typ},
		meta:       cty.ObjectVal(m),
		attrs:      attrs,
		prior:      cty.NullVal(cty.DynamicPseudoType),
		openAttrs:  true,
	}, nil
}

// readModuleCalls adds the module calls of one module of the configuration,
// and of the modules they call, in name order. parent is the calling
// module's address, "" for the root module.
func readModuleCalls(mod map[string]any, parent string, pd *planData) error {
	raw, ok := mod["module_calls"]
	if !ok || raw == nil {
		return nil
	}
	calls, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("plan: module_calls of %q is not an object", parent)
	}
	for _, name := range sortedKeys(calls) {
		mc, ok := calls[name].(map[string]any)
		if !ok {
			return fmt.Errorf("plan: module call %q is not an object", name)
		}
		address := "module." + name
		if parent != "" {
			address = parent + "." + address
		}
		source, _ := mc["source"].(string)
		if source == "" {
			return fmt.Errorf("plan: module call %s has no source", address)
		}
		constraint, _ := mc["version_constraint"].(string)
		attrs, err := expressionsToCty(mc["expressions"])
		if err != nil {
			return fmt.Errorf("plan: %s: %w", address, err)
		}
		m := stackAndWorkspace()
		m["address"] = cty.StringVal(address)
		m["source"] = cty.StringVal(source)
		m["version"] = versionFromConstraint(constraint)
		pd.modules = append(pd.modules, change{
			kind:       kindModule,
			address:    address,
			typ:        source,
			matchNames: []string{source},
			meta:       cty.ObjectVal(m),
			attrs:      attrs,
			prior:      cty.NullVal(cty.DynamicPseudoType),
			openAttrs:  true,
		})
		if child, ok := mc["module"].(map[string]any); ok {
			if err := readModuleCalls(child, address, pd); err != nil {
				return err
			}
		}
	}
	return nil
}

// versionFromConstraint gives meta.version for a provider or module from
// the version constraint the plan records. The plan holds the constraint,
// not the version installed: with no constraint the version is null; with
// a constraint that admits exactly one version ("1.2.3" or "= 1.2.3") it
// is that version; otherwise it is not known.
func versionFromConstraint(constraint string) cty.Value {
	c := strings.TrimSpace(constraint)
	if c == "" {
		return cty.NullVal(cty.String)
	}
	if strings.HasPrefix(c, "=") {
		c = strings.TrimSpace(c[1:])
	}
	if semverPattern.MatchString(c) {
		return cty.StringVal(c)
	}
	return cty.UnknownVal(cty.String)
}

// expressionsToCty turns the "expressions" of a provider configuration or
// module call in the plan's configuration into an object. An argument set
// to a constant has that value; an argument whose expression refers to
// anything else is not known, since the plan records the expression and
// not its value. A nested block is an object, or a list of objects.
func expressionsToCty(raw any) (cty.Value, error) {
	if raw == nil {
		return cty.EmptyObjectVal, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return cty.NilVal, fmt.Errorf("expressions is not an object")
	}
	attrs := map[string]cty.Value{}
	for name, ev := range m {
		v, err := expressionToCty(ev)
		if err != nil {
			return cty.NilVal, fmt.Errorf("%s: %w", name, err)
		}
		attrs[name] = v
	}
	return cty.ObjectVal(attrs), nil
}

func expressionToCty(raw any) (cty.Value, error) {
	switch e := raw.(type) {
	case map[string]any:
		if cv, ok := e["constant_value"]; ok {
			return jsonToCty(cv, nil, nil), nil
		}
		if _, ok := e["references"]; ok || len(e) == 0 {
			return cty.DynamicVal, nil
		}
		// A nested block written once.
		return expressionsToCty(e)
	case []any:
		// A nested block written any number of times.
		elems := make([]cty.Value, 0, len(e))
		for _, item := range e {
			v, err := expressionsToCty(item)
			if err != nil {
				return cty.NilVal, err
			}
			elems = append(elems, v)
		}
		if len(elems) == 0 {
			return cty.EmptyTupleVal, nil
		}
		return cty.TupleVal(elems), nil
	default:
		return cty.NilVal, fmt.Errorf("an expression is neither an object nor a list")
	}
}

func actionList(raw any) ([]string, error) {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil, fmt.Errorf("change has no actions")
	}
	out := make([]string, len(list))
	for i, a := range list {
		s, ok := a.(string)
		if !ok {
			return nil, fmt.Errorf("change has a non-string action")
		}
		out[i] = s
	}
	return out, nil
}

// modulePath renders a module address the way meta.module_path shows it:
// "." for the root module, otherwise the module names without their
// "module." prefixes ("module.network" gives "network").
func modulePath(addr string) string {
	if addr == "" {
		return "."
	}
	addr = strings.TrimPrefix(addr, "module.")
	return strings.ReplaceAll(addr, ".module.", ".")
}

// providerType gives the provider's type, the last part of its source
// address: "registry.opentofu.org/hashicorp/aws" gives "aws".
func providerType(name string) string {
	if i := strings.LastIndex(name, "/"); i >= 0 {
		return name[i+1:]
	}
	return name
}

// allNull returns v with every attribute set to null, which is what attrs
// holds for a delete.
func allNull(v cty.Value) cty.Value {
	if v.IsNull() || !v.IsKnown() || !v.Type().IsObjectType() {
		return cty.NullVal(cty.DynamicPseudoType)
	}
	attrs := map[string]cty.Value{}
	for name, ty := range v.Type().AttributeTypes() {
		attrs[name] = cty.NullVal(ty)
	}
	return cty.ObjectVal(attrs)
}

// jsonToCty converts a generic JSON value into a cty value. unknown is the
// matching part of after_unknown: true marks a value not known until apply,
// and objects and arrays mirror v's structure. sensitive is the matching
// part of after_sensitive or before_sensitive, with the same shape: true
// marks the value sensitive.
func jsonToCty(v any, unknown any, sensitive any) cty.Value {
	if b, ok := sensitive.(bool); ok && b {
		return jsonToCty(v, unknown, nil).Mark(marks.Sensitive)
	}
	if b, ok := unknown.(bool); ok && b {
		return cty.DynamicVal
	}
	switch tv := v.(type) {
	case nil:
		switch u := unknown.(type) {
		case map[string]any:
			// An object whose known part was empty but some of whose
			// attributes are unknown.
			if len(u) > 0 {
				return jsonToCty(map[string]any{}, u, sensitive)
			}
		case []any:
			if len(u) > 0 {
				return jsonToCty(make([]any, len(u)), u, sensitive)
			}
		}
		return cty.NullVal(cty.DynamicPseudoType)
	case map[string]any:
		um, _ := unknown.(map[string]any)
		sm, _ := sensitive.(map[string]any)
		attrs := make(map[string]cty.Value, len(tv))
		for k, ev := range tv {
			attrs[k] = jsonToCty(ev, um[k], sm[k])
		}
		for k, uv := range um {
			if _, ok := attrs[k]; !ok {
				attrs[k] = jsonToCty(nil, uv, sm[k])
			}
		}
		return cty.ObjectVal(attrs)
	case []any:
		ul, _ := unknown.([]any)
		sl, _ := sensitive.([]any)
		n := len(tv)
		if len(ul) > n {
			n = len(ul)
		}
		if n == 0 {
			return cty.EmptyTupleVal
		}
		elems := make([]cty.Value, n)
		for i := 0; i < n; i++ {
			var ev, uv, sv any
			if i < len(tv) {
				ev = tv[i]
			}
			if i < len(ul) {
				uv = ul[i]
			}
			if i < len(sl) {
				sv = sl[i]
			}
			elems[i] = jsonToCty(ev, uv, sv)
		}
		return cty.TupleVal(elems)
	case string:
		return cty.StringVal(tv)
	case bool:
		return cty.BoolVal(tv)
	case json.Number:
		if n, err := cty.ParseNumberVal(tv.String()); err == nil {
			return n
		}
		f, _, err := big.ParseFloat(tv.String(), 10, 512, big.ToNearestEven)
		if err != nil {
			return cty.DynamicVal
		}
		return cty.NumberVal(f)
	case float64:
		return cty.NumberFloatVal(tv)
	case int:
		return cty.NumberIntVal(int64(tv))
	case int64:
		return cty.NumberIntVal(tv)
	default:
		return cty.DynamicVal
	}
}

// sortedKeys returns m's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
