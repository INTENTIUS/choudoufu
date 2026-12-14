// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package views

import (
	"fmt"
	"strings"
	"testing"
)

// The text view names an update the apply makes with no provider call and
// one that calls the provider and changes no value under different lines,
// each with its addresses, and prints neither line when its list is empty.
func TestWriteLiveImportPlan_namesQuietAndNoValueChangeApart(t *testing.T) {
	var b strings.Builder
	writeLiveImportPlan(&b, "The root's plan with every pair above marked", LiveImportIDsPlan{
		Ran:     true,
		Update:  3,
		Updates: []string{"example_dataset.curated", "example_dataset.marked", "example_table.daily"},
		Quiet:   []LiveImportIDsQuietUpdate{{Address: "example_dataset.marked", Classes: []string{LiveImportUpdateUnreadOnly}}},
		NoValueChange: []LiveImportIDsQuietUpdate{
			{Address: "example_dataset.curated", Classes: []string{LiveImportUpdateUnreadOnly}, Reason: LiveImportIDsNoValueChangeReason},
			{Address: "example_table.daily", Classes: []string{LiveImportUpdateUnreadOnly}, Reason: LiveImportIDsNoValueChangeReason},
		},
	})
	out := b.String()
	quiet := "  " + fmt.Sprintf(LiveImportQuietUpdatesLine, 1) + ":\n    example_dataset.marked\n"
	if !strings.Contains(out, quiet) {
		t.Errorf("the quiet update is not under its line:\n%s", out)
	}
	noValue := "  " + fmt.Sprintf(LiveImportNoValueChangeUpdatesLine, 2) + ":\n    example_dataset.curated\n    example_table.daily\n"
	if !strings.Contains(out, noValue) {
		t.Errorf("the updates changing no value are not under their line:\n%s", out)
	}

	b.Reset()
	writeLiveImportPlan(&b, "The root's plan", LiveImportIDsPlan{Ran: true, Update: 1, Updates: []string{"example_dataset.renamed"},
		Writing: []LiveImportIDsWritingUpdate{{Address: "example_dataset.renamed", Attributes: []string{"description"}}}})
	if out := b.String(); strings.Contains(out, "calls no provider") || strings.Contains(out, "modification time") {
		t.Errorf("a plan with a writing update alone prints a line for another kind:\n%s", out)
	}
}
