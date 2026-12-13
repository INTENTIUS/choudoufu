// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package views

import (
	"fmt"
	"strings"
)

// LiveImportIDsGenerated is one declared resource the root's plan creates
// whose provider keeps its value nowhere but the state (a random password,
// a generated key, a time or null resource): with the state lost there is
// no object to pair it with, and the plan makes a new value. It is listed
// in plan.generated beside plan.blocked.
type LiveImportIDsGenerated struct {
	Address  string `json:"address"`
	Type     string `json:"type"`
	Provider string `json:"provider"`
	// Importable is true when the provider's schema says the type accepts
	// an import, so the old value can be supplied if the person has it.
	// Absent when the schema does not say.
	Importable *bool                            `json:"importable,omitempty"`
	Consumers  []LiveImportIDsGeneratedConsumer `json:"consumers"`
}

// LiveImportIDsGeneratedConsumer is a declared resource instance whose
// configuration reads a generated value, and what the plan proposes for it.
type LiveImportIDsGeneratedConsumer struct {
	Address string `json:"address"`
	// Action is "update", "replace", "create", "destroy" or "none".
	Action string `json:"action"`
	// Attributes are the top-level attributes the plan changes, or for a
	// replace the ones that force it; empty when none are known.
	Attributes []string `json:"attributes"`
}

// writeLiveImportGenerated prints the generated values section, or nothing
// when there are none.
func writeLiveImportGenerated(b *strings.Builder, gen []LiveImportIDsGenerated) {
	if len(gen) == 0 {
		return
	}
	fmt.Fprintf(b, "GENERATED (%d) - a value that existed only in the lost state; no pair or import block names these, and the plan makes a new value:\n", len(gen))
	for _, g := range gen {
		fmt.Fprintf(b, "  %-42s %s\n", g.Address, g.Provider)
		if g.Importable != nil && *g.Importable {
			b.WriteString("    the provider accepts an import: pair it with the old value to keep it\n")
		}
		if len(g.Consumers) == 0 {
			b.WriteString("    nothing declared reads it\n")
		}
		for _, c := range g.Consumers {
			line := c.Action
			switch c.Action {
			case "update":
				line = "updated in place"
			case "replace":
				line = "replaced"
			case "create":
				line = "created"
			case "destroy":
				line = "destroyed"
			case "none":
				line = "unchanged"
			}
			if len(c.Attributes) > 0 {
				line += ": " + strings.Join(c.Attributes, ", ")
			}
			fmt.Fprintf(b, "    read by %s, %s\n", c.Address, line)
		}
	}
	b.WriteString("  Supply the old value by importing it where the provider allows, accept a new value and the changes above, or leave the block out for now.\n\n")
}
