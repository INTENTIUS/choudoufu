// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package views

import (
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/terminal"
)

// A type whose record holds secret material imports by the secret itself
// (a random password imports by its value). Its import id is never printed.
func TestImportHooks_secretIDIsNotPrinted(t *testing.T) {
	streams, done := terminal.StreamsForTesting(t)
	h := NewUiHook(NewView(streams))
	addr := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: "random_password", Name: "p"}.Instance(addrs.NoKey).Absolute(addrs.RootModuleInstance)
	const secret = "Zq7Rk2mW9xTb"
	if _, err := h.PreImportState(addr, secret); err != nil {
		t.Fatal(err)
	}
	if _, err := h.PrePlanImport(addr, providers.ImportTarget{ID: secret}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.PreApplyImport(addr, plans.ImportingSrc{ID: secret}); err != nil {
		t.Fatal(err)
	}
	out := done(t).Stdout()
	if strings.Contains(out, secret) {
		t.Errorf("the secret was printed:\n%s", out)
	}
	for _, want := range []string{
		"random_password.p: Importing from ID (sensitive value)...",
		"random_password.p: Preparing import... [id=(sensitive value)]",
		"random_password.p: Importing... [id=(sensitive value)]",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}
