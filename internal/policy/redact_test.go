// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// A show -json document with a sensitive value in each place the plan marks
// one.
const sensitivePlan = `{
  "variables": {"db_password": {"value": "var-secret"}, "region": {"value": "eu-west-1"}},
  "configuration": {"root_module": {"variables": {"db_password": {"sensitive": true}, "region": {}}}},
  "resource_changes": [{
    "address": "aws_db_instance.a",
    "change": {
      "before": {"password": "old-secret", "name": "db"},
      "before_sensitive": {"password": true},
      "after": {"password": "new-secret", "name": "db", "tags": {"k": "tag-secret", "j": "plain"}, "port": 5432},
      "after_sensitive": {"password": true, "tags": {"k": true}, "port": true}
    }
  }],
  "output_changes": {"conn": {"after": {"url": "out-secret"}, "after_sensitive": true}},
  "prior_state": {"values": {
    "outputs": {"o": {"sensitive": true, "value": "state-out-secret"}},
    "root_module": {"resources": [], "child_modules": [{"resources": [{"values": {"token": "child-secret", "id": "i-1"}, "sensitive_values": {"token": true}}]}]}
  }}
}`

func TestRedactorHidesEverySensitiveValue(t *testing.T) {
	doc, err := DecodePlan([]byte(sensitivePlan))
	if err != nil {
		t.Fatal(err)
	}
	r := NewRedactor(doc)
	msg := "var-secret old-secret new-secret tag-secret port 5432 out-secret state-out-secret child-secret"
	got := r.Redact(msg)
	for _, secret := range []string{"var-secret", "old-secret", "new-secret", "tag-secret", "5432", "out-secret", "child-secret"} {
		if strings.Contains(got, secret) {
			t.Errorf("%q survived: %s", secret, got)
		}
	}
	for _, plain := range []string{"eu-west-1", "plain", "db", "i-1"} {
		if r.Redact(plain) != plain {
			t.Errorf("non-sensitive %q was redacted", plain)
		}
	}
	// A value quoted inside a JSON string, as an engine's error would.
	if got := r.Redact(`parsing "a\"b"`); got != `parsing "a\"b"` {
		t.Errorf("redacted what was not sensitive: %s", got)
	}

	res := r.RedactResult(&Result{Denials: []Finding{{Rule: "deny", Resource: "aws_db_instance.a", Message: "password is new-secret"}}})
	if res.Denials[0].Message != "password is "+Redacted {
		t.Errorf("finding message %q", res.Denials[0].Message)
	}
}

func TestRedactorEscapedForm(t *testing.T) {
	doc, err := DecodePlan([]byte(`{"resource_changes":[{"change":{"after":{"p":"a\"quoted\"pw"},"after_sensitive":{"p":true}}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	r := NewRedactor(doc)
	if got := r.Redact(`opa: parsing "a\"quoted\"pw": invalid`); strings.Contains(got, "quoted") {
		t.Errorf("escaped form survived: %s", got)
	}
}

// GitHub issue #2481, decided: the behaviour stays, and these pin it.
//
// A sensitive boolean is not redacted. Replacing every "true" or "false" in
// a message would hide nothing, since a boolean has only two values, and
// would garble every message that says either word.
func TestRedactorLeavesSensitiveBooleans(t *testing.T) {
	doc, err := DecodePlan([]byte(`{"resource_changes":[{"address":"x.a","change":{
	  "after":{"public":true,"locked":false,"name":"plain"},
	  "after_sensitive":{"public":true,"locked":true}}}],
	  "output_changes":{"o":{"after":true,"after_sensitive":true}}}`))
	if err != nil {
		t.Fatal(err)
	}
	r := NewRedactor(doc)
	msg := "x.a has public = true and locked = false"
	if got := r.Redact(msg); got != msg {
		t.Errorf("a sensitive boolean was redacted: %q", got)
	}
}

// A very short sensitive value is replaced wherever it appears in a
// message, inside other words too: a value is recognised as a substring,
// with no notion of word boundaries. A one-digit number is the same.
func TestRedactorReplacesShortValuesEverywhere(t *testing.T) {
	for _, tc := range []struct {
		plan, msg, want string
	}{
		{
			plan: `{"resource_changes":[{"address":"x.a","change":{"after":{"pin":"e","name":"plain"},"after_sensitive":{"pin":true}}}]}`,
			msg:  "the pin is e, see rule 17",
			want: "th" + Redacted + " pin is " + Redacted + ", s" + Redacted + Redacted + " rul" + Redacted + " 17",
		},
		{
			plan: `{"resource_changes":[{"address":"x.a","change":{"after":{"code":7},"after_sensitive":{"code":true}}}]}`,
			msg:  "code 7 breaks rule 17",
			want: "code " + Redacted + " breaks rule 1" + Redacted,
		},
	} {
		doc, err := DecodePlan([]byte(tc.plan))
		if err != nil {
			t.Fatal(err)
		}
		if got := NewRedactor(doc).Redact(tc.msg); got != tc.want {
			t.Errorf("Redact(%q) = %q\nwant %q", tc.msg, got, tc.want)
		}
	}
}

// Later passes must not scan the marker an earlier pass wrote (#2482).
func TestRedactorMarkerStaysWhole(t *testing.T) {
	r := func(vals ...string) *Redactor {
		// Longest first, as NewRedactor orders them.
		return &Redactor{values: vals}
	}
	for _, tc := range []struct {
		name string
		r    *Redactor
		msg  string
		want string
	}{
		{"two values, one a substring of the marker", r("7", "e"), "rule 17", "rul" + Redacted + " 1" + Redacted},
		{"value contained in another is replaced whole", r("abcdef", "cd"), "x abcdef y cd", "x " + Redacted + " y " + Redacted},
		{"message already holds the marker text", r("7"), "(sensitive value) 7", Redacted + " " + Redacted},
		{"value equal to a marker substring", r("sensitive"), "a sensitive b", "a " + Redacted + " b"},
		{"value equal to a marker substring beside another", r("sensitive", "e"), "see sensitive", "s" + Redacted + Redacted + " " + Redacted},
		{"message contains the placeholder rune", r("7", "\ue000"), "a\ue000b7\ue001", "a" + Redacted + "b" + Redacted + "\ue001"},
	} {
		if got := tc.r.Redact(tc.msg); got != tc.want {
			t.Errorf("%s: Redact(%q) = %q\nwant %q", tc.name, tc.msg, got, tc.want)
		}
	}
}

// GitHub issue #2483: a sensitive value is redacted in every escaped form a
// quoted string can give it, not only Go's HTML-escaping JSON.
func TestRedactorEveryEscapedForm(t *testing.T) {
	secret := "a\"b<c>&\\d\x01\té\u2028😀"
	planDoc, err := json.Marshal(map[string]any{"resource_changes": []any{map[string]any{
		"change": map[string]any{"after": map[string]any{"s": secret}, "after_sensitive": map[string]any{"s": true}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := DecodePlan(planDoc)
	if err != nil {
		t.Fatal(err)
	}
	r := NewRedactor(doc)

	inner := func(q string) string { return q[1 : len(q)-1] }
	goJSON := func(html bool) string {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(html)
		if err := enc.Encode(secret); err != nil {
			t.Fatal(err)
		}
		return inner(strings.TrimSuffix(b.String(), "\n"))
	}
	forms := map[string]string{
		"raw":                         secret,
		"Go JSON (OPA json.marshal)":  goJSON(true),
		"Go JSON without HTML escape": goJSON(false),
		"%q (OPA sprintf, strconv)":   inner(fmt.Sprintf("%q", secret)),
		"%+q":                         inner(fmt.Sprintf("%+q", secret)),
		"strconv.Quote":               inner(strconv.Quote(secret)),
		// JavaScript's JSON.stringify: only ", \ and control characters.
		"JSON.stringify": `a\"b<c>&\\d\u0001\té` + "\u2028😀",
		// Python's json.dumps: non-ASCII as \uXXXX, astral as a pair.
		"json.dumps": `a\"b<c>&\\d\u0001\t\u00e9\u2028\ud83d\ude00`,
	}
	for name, form := range forms {
		msg := "before " + form + " after"
		got := r.Redact(msg)
		if got != "before "+Redacted+" after" {
			t.Errorf("%s: Redact(%q) = %q", name, msg, got)
		}
	}
}

// A sensitive value with a backslash: its escaped form doubles the
// backslash, and the raw form stays found inside a longer message.
func TestRedactorBackslashValue(t *testing.T) {
	doc, err := DecodePlan([]byte(`{"resource_changes":[{"change":{"after":{"p":"C:\\key\\x"},"after_sensitive":{"p":true}}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	r := NewRedactor(doc)
	for _, msg := range []string{`path C:\key\x here`, `path "C:\\key\\x" here`} {
		if got := r.Redact(msg); strings.Contains(got, "key") {
			t.Errorf("Redact(%q) = %q", msg, got)
		}
	}
}

// Values added after the plan, such as what a data source returned as
// sensitive (GitHub issue #2497), are replaced like the plan's own, longest
// first.
func TestRedactorAdd(t *testing.T) {
	doc, err := DecodePlan([]byte(sensitivePlan))
	if err != nil {
		t.Fatal(err)
	}
	r := NewRedactor(doc)
	r.Add(map[string]any{"secret": "key-material", "n": json.Number("424242")}, "key-material-long", nil, true)
	got := r.Redact("a key-material-long b key-material c 424242 d new-secret e true")
	want := "a (sensitive value) b (sensitive value) c (sensitive value) d (sensitive value) e true"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
