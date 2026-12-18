// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package policy

import (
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
