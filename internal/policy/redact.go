// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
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
// number, and in each escaped form a quoted string can give it (see
// [escapedForms]). A value a rule derives from one (a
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
	r.sort()
	return r
}

// Add makes r replace the values inside each of values too, as
// [DecodePlan] gives them (strings, json.Number, maps and slices): the
// sensitive values a policy read from somewhere other than the plan, such
// as a data source read by core::getdatasource (GitHub issue #2497). As
// with the plan's own, every string and number inside is replaced.
func (r *Redactor) Add(values ...any) {
	set := map[string]bool{}
	for _, v := range values {
		collectLeaves(v, set)
	}
	have := map[string]bool{}
	for _, v := range r.values {
		have[v] = true
	}
	for v := range set {
		if !have[v] {
			r.values = append(r.values, v)
		}
	}
	r.sort()
}

// sort orders the values longest first, so a value that contains another
// is replaced whole.
func (r *Redactor) sort() {
	sort.Slice(r.values, func(i, j int) bool {
		if len(r.values[i]) != len(r.values[j]) {
			return len(r.values[i]) > len(r.values[j])
		}
		return r.values[i] < r.values[j]
	})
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
// Each value is looked for as it is and in every escaped form [escapedForms]
// lists, longest form first, so a form that contains another is replaced
// whole.
//
// While the passes run each match becomes a placeholder rune that appears in
// neither s nor any form, so a later pass cannot match inside what an earlier
// one wrote. The placeholders become [Redacted] at the end.
func (r *Redactor) Redact(s string) string {
	if r == nil || s == "" || len(r.values) == 0 {
		return s
	}
	forms := r.forms()
	mark, ok := freeRune(s, forms)
	if !ok {
		// Every private-use rune is taken: hide the whole message.
		return Redacted
	}
	ph := string(mark)
	replaced := false
	for _, f := range forms {
		if strings.Contains(s, f) {
			s = strings.ReplaceAll(s, f, ph)
			replaced = true
		}
	}
	if !replaced {
		return s
	}
	return strings.ReplaceAll(s, ph, Redacted)
}

// forms returns every value and each of its escaped forms, without
// duplicates, longest first. Among forms of the same length the order of
// r.values is kept, so ties stay as they were.
func (r *Redactor) forms() []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range r.values {
		for _, f := range append([]string{v}, escapedForms(v)...) {
			if f != "" && !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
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

// escapedForms returns the forms v takes inside a quoted string, without the
// quotes, as an evaluator, a policy command or a Go error can print it. Each
// is a form that a real path produces:
//
//   - Go's encoding/json, which writes <, > and & as \u003c, \u003e and
//     \u0026: OPA's json.marshal, and choudoufu's own JSON.
//   - Go's encoding/json without that (SetEscapeHTML(false)).
//   - JSON that escapes only what it must (", \ and control characters), as
//     JavaScript's JSON.stringify does: a command written in TypeScript.
//   - JSON that also escapes every non-ASCII character as \uXXXX, as
//     Python's json.dumps does by default.
//   - strconv.Quote: Go's %q, which OPA's sprintf uses for %q and for a
//     string inside an object or array printed with %v, and which Go's
//     strconv errors use (to_number's "parsing \"...\": invalid syntax").
//     Control characters are \x01, not \u0001.
//   - strconv.QuoteToASCII: Go's %+q, which OPA's sprintf also accepts.
//
// A value quoted twice (a quoted form quoted again) is not covered: that is
// a value derived from the sensitive one, like a substring.
func escapedForms(v string) []string {
	var out []string
	add := func(f string) {
		if f != v {
			out = append(out, f)
		}
	}
	add(goJSON(v, true))
	add(goJSON(v, false))
	add(minimalJSON(v, false))
	add(minimalJSON(v, true))
	add(unquote(strconv.Quote(v)))
	add(unquote(strconv.QuoteToASCII(v)))
	return out
}

// goJSON is v as Go's encoding/json writes it inside a string, with or
// without its HTML escaping.
func goJSON(v string, escapeHTML bool) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(escapeHTML)
	if err := enc.Encode(v); err != nil {
		return v
	}
	return unquote(strings.TrimSuffix(b.String(), "\n"))
}

// minimalJSON is v as JSON writes it when it escapes only ", \ and control
// characters, using \b, \f, \n, \r and \t where they exist; with
// asciiOnly every character past U+007F is written as \uXXXX too, a
// surrogate pair beyond the Basic Multilingual Plane.
func minimalJSON(v string, asciiOnly bool) string {
	var b strings.Builder
	for _, c := range v {
		switch {
		case c == '"':
			b.WriteString(`\"`)
		case c == '\\':
			b.WriteString(`\\`)
		case c == '\b':
			b.WriteString(`\b`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c < 0x20:
			fmt.Fprintf(&b, `\u%04x`, c)
		case asciiOnly && c > 0x7f:
			if c > 0xffff {
				hi, lo := utf16.EncodeRune(c)
				fmt.Fprintf(&b, `\u%04x\u%04x`, hi, lo)
			} else {
				fmt.Fprintf(&b, `\u%04x`, c)
			}
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

// unquote drops the first and last byte of a quoted string.
func unquote(q string) string {
	if len(q) < 2 {
		return q
	}
	return q[1 : len(q)-1]
}
