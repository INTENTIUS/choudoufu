// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package views

import "github.com/intentius/choudoufu/internal/tfdiags"

// DiagnosticsOnStderr makes every later [View.Diagnostics] call on v send
// every diagnostic to Stderr, warnings included, and turns off the compact
// warnings summary (which prints to Stdout). It is for a command whose
// Stdout under -json must hold exactly one JSON document: set it once when
// the run starts, and no warning can land after the document, whichever
// call site prints it. [View.DiagnosticsToStderr] is the per-call form.
func (v *View) DiagnosticsOnStderr() {
	if v == nil || v.streams == nil {
		return
	}
	v.compactWarnings = false
	streams := v.streams
	v.diagsPrinter = func(_ tfdiags.Severity, msg string) {
		_, _ = streams.Eprint(msg)
	}
}
