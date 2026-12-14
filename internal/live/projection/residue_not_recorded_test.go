// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package projection

import (
	"testing"

	"github.com/intentius/choudoufu/internal/command/jsonentities"
	"github.com/intentius/choudoufu/internal/tfdiags"
)

// TestResidueNotRecordedNamesTheInstance: an apply that could not record an
// instance's argument values still exits 0, so the warning is the only
// signal a caller has that the next plan proposes the same update again.
// In -json it carries the instance in the diagnostic's "address" field, so a
// caller can tell which apply would not settle without parsing prose.
func TestResidueNotRecordedNamesTheInstance(t *testing.T) {
	var diags tfdiags.Diagnostics
	diags = diags.Append(residueNotRecorded("kubernetes_secret_v1.ci_token", "detail"))
	if len(diags) != 1 {
		t.Fatalf("want one diagnostic, got %d", len(diags))
	}
	d := diags[0]
	if d.Severity() != tfdiags.Warning {
		t.Errorf("severity %v, want a warning: the apply itself succeeded", d.Severity())
	}
	desc := d.Description()
	if desc.Summary != SummaryResidueNotClassified {
		t.Errorf("summary %q, want %q", desc.Summary, SummaryResidueNotClassified)
	}
	j := jsonentities.NewDiagnostic(d, nil)
	if j.Address != "kubernetes_secret_v1.ci_token" {
		t.Errorf("the -json diagnostic's address is %q, want the instance", j.Address)
	}
}
