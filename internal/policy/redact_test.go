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
