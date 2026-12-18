// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package policy

import (
	"encoding/json"
	"sort"
	"strings"
)

// Redacted is what a sensitive value is replaced with in a message.
const Redacted = "(sensitive value)"

// Redactor replaces the plan's sensitive values in text that a policy or an
// evaluator wrote.
//
// It knows a value is sensitive from the plan's own marks, the ones show
// -json prints: before_sensitive and after_sensitive on resource changes and
// drift, sensitive_values in the prior state, the sensitive flag on outputs,
// and sensitive = true on the root module's variables in the configuration.
// It replaces each such value where it appears whole, as a string or a
// number, and in its JSON-escaped form. A value a rule derives from one (a
// substring, a hash, an upper-cased copy) is not recognised.
type Redactor struct {
	values []string
}

// NewRedactor collects the sensitive values of a plan in the form
// [DecodePlan] returns.
func NewRedactor(doc map[string]any) *Redactor {
	set := map[string]bool{}
	add := func(v any) { collectLeaves(v, set) }

	for _, key := range []string{"resource_changes", "resource_drift"} {
		list, _ := doc[key].([]any)
		for _, item := range list {
			rc, _ := item.(map[string]any)
			change, _ := rc["change"].(map[string]any)
			if change == nil {
				continue
			}
			collectMarked(change["before"], change["before_sensitive"], add)
			collectMarked(change["after"], change["after_sensitive"], add)
		}
	}

	if outs, ok := doc["output_changes"].(map[string]any); ok {
		for _, o := range outs {
			change, _ := o.(map[string]any)
			collectMarked(change["before"], change["before_sensitive"], add)
			collectMarked(change["after"], change["after_sensitive"], add)
		}
	}

	for _, key := range []string{"planned_values", "prior_state"} {
		section, _ := doc[key].(map[string]any)
		if key == "prior_state" {
			section, _ = section["values"].(map[string]any)
		}
		if section == nil {
			continue
		}
		if outs, ok := section["outputs"].(map[string]any); ok {
			for _, o := range outs {
				out, _ := o.(map[string]any)
				if b, _ := out["sensitive"].(bool); b {
					add(out["value"])
				}
			}
		}
		collectModule(section["root_module"], add)
	}

	// Root module variables declared sensitive. Their values are in
	// "variables", and the declaration is in "configuration".
	vars, _ := doc["variables"].(map[string]any)
	cfg, _ := doc["configuration"].(map[string]any)
	root, _ := cfg["root_module"].(map[string]any)
	decls, _ := root["variables"].(map[string]any)
	for name, d := range decls {
		decl, _ := d.(map[string]any)
		if b, _ := decl["sensitive"].(bool); !b {
			continue
		}
		if v, ok := vars[name].(map[string]any); ok {
			add(v["value"])
		}
	}

	r := &Redactor{}
	for v := range set {
		r.values = append(r.values, v)
	}
	// Longest first, so a value that contains another is replaced whole.
	sort.Slice(r.values, func(i, j int) bool {
		if len(r.values[i]) != len(r.values[j]) {
			return len(r.values[i]) > len(r.values[j])
		}
		return r.values[i] < r.values[j]
	})
	return r
}

// collectModule adds the sensitive attribute values of every resource in a
// state or planned-values module, and of its child modules.
func collectModule(m any, add func(any)) {
	mod, _ := m.(map[string]any)
	if mod == nil {
		return
	}
	resources, _ := mod["resources"].([]any)
	for _, item := range resources {
		res, _ := item.(map[string]any)
		collectMarked(res["values"], res["sensitive_values"], add)
	}
	children, _ := mod["child_modules"].([]any)
	for _, c := range children {
		collectModule(c, add)
	}
}

// collectMarked walks value beside its sensitivity mask, in show -json's
// form: true marks the whole value sensitive, an object or array marks its
// members, and anything else marks nothing.
func collectMarked(value, mask any, add func(any)) {
	switch m := mask.(type) {
	case bool:
		if m {
			add(value)
		}
	case map[string]any:
		obj, _ := value.(map[string]any)
		for k, sub := range m {
			collectMarked(obj[k], sub, add)
		}
	case []any:
		arr, _ := value.([]any)
		for i, sub := range m {
			if i < len(arr) {
				collectMarked(arr[i], sub, add)
			}
		}
	}
}

// collectLeaves adds every string and number inside v. Booleans and nulls
// are left out: replacing every "true" in a message hides nothing.
func collectLeaves(v any, set map[string]bool) {
	switch t := v.(type) {
	case string:
		if t != "" {
			set[t] = true
		}
	case json.Number:
		set[t.String()] = true
	case float64:
		b, _ := json.Marshal(t)
		set[string(b)] = true
	case map[string]any:
		for _, sub := range t {
			collectLeaves(sub, set)
		}
	case []any:
		for _, sub := range t {
			collectLeaves(sub, set)
		}
	}
}

// Redact returns s with every sensitive value replaced by [Redacted].
//
// While the passes run each match becomes a placeholder rune that appears in
// neither s nor any value, so a later pass cannot match inside what an earlier
// one wrote. The placeholders become [Redacted] at the end.
func (r *Redactor) Redact(s string) string {
	if r == nil || s == "" || len(r.values) == 0 {
		return s
	}
	forms := make([]string, 0, 2*len(r.values))
	for _, v := range r.values {
		forms = append(forms, v)
		if esc := jsonEscaped(v); esc != v {
			forms = append(forms, esc)
		}
	}
	mark, ok := freeRune(s, forms)
	if !ok {
		// Every private-use rune is taken: hide the whole message.
		return Redacted
	}
	ph := string(mark)
	replaced := false
	for _, v := range r.values {
		if strings.Contains(s, v) {
			s = strings.ReplaceAll(s, v, ph)
			replaced = true
		}
		// The same value as it appears inside a JSON or Go quoted string,
		// which is how an evaluator's error messages often quote input.
		if esc := jsonEscaped(v); esc != v && strings.Contains(s, esc) {
			s = strings.ReplaceAll(s, esc, ph)
			replaced = true
		}
	}
	if !replaced {
		return s
	}
	return strings.ReplaceAll(s, ph, Redacted)
}

// freeRune returns a private-use rune found in none of the texts.
func freeRune(s string, forms []string) (rune, bool) {
	for c := rune(0xE000); c <= 0xF8FF; c++ {
		if strings.ContainsRune(s, c) {
			continue
		}
		used := false
		for _, f := range forms {
			if strings.ContainsRune(f, c) {
				used = true
				break
			}
		}
		if !used {
			return c, true
		}
	}
	return 0, false
}

// RedactResult returns a copy of res with every field of every finding
// redacted.
func (r *Redactor) RedactResult(res *Result) *Result {
	if res == nil {
		return &Result{}
	}
	out := &Result{}
	for _, f := range res.Denials {
		out.Denials = append(out.Denials, r.redactFinding(f))
	}
	for _, f := range res.Warnings {
		out.Warnings = append(out.Warnings, r.redactFinding(f))
	}
	return out
}

func (r *Redactor) redactFinding(f Finding) Finding {
	return Finding{Rule: r.Redact(f.Rule), Resource: r.Redact(f.Resource), Message: r.Redact(f.Message)}
}

func jsonEscaped(v string) string {
	b, err := json.Marshal(v)
	if err != nil || len(b) < 2 {
		return v
	}
	return string(b[1 : len(b)-1])
}
