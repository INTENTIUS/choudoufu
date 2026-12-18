// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package views

import "strings"

// PolicyCheck is "choudoufu policy-check"'s stdout: the result document
// under -json, or the one-line verdict of a check nothing denied. Every
// diagnostic goes to stderr through [View.DiagnosticsToStderr], so that
// under -json stdout holds the document and nothing else.
type PolicyCheck struct {
	view *View
}

func NewPolicyCheck(view *View) *PolicyCheck {
	return &PolicyCheck{view: view}
}

// Output writes text, already rendered, to stdout as one line.
func (v *PolicyCheck) Output(text string) {
	_, _ = v.view.streams.Println(strings.TrimRight(text, "\n"))
}
