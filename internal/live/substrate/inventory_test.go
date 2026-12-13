// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package substrate

import "testing"

// TestEveryFamilyNamesItsOwnInventory: a listing's declared substrate picks
// exactly one family, and every family can be picked.
func TestEveryFamilyNamesItsOwnInventory(t *testing.T) {
	seen := map[string]string{}
	for _, s := range All {
		inv := s.Inventory()
		if inv == "" {
			t.Errorf("%s names no inventory", s.Name())
			continue
		}
		if prev, dup := seen[inv]; dup {
			t.Errorf("inventory %q belongs to both %s and %s", inv, prev, s.Name())
		}
		seen[inv] = s.Name()
		if got, ok := ForInventory(inv); !ok || got != s {
			t.Errorf("ForInventory(%q) = %v, %v; want %s", inv, got, ok, s.Name())
		}
	}
	if _, ok := ForInventory("nowhere"); ok {
		t.Error("ForInventory answered for an inventory no family has")
	}
}
