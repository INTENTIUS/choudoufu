// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package planning

import (
	"testing"

	"github.com/intentius/choudoufu/internal/addrs"
)

// TestResourceInstanceObjectsBuilder_lateObjectAfterClose is the choudoufu
// fork patch in [resourceInstanceObjectsBuilder.Put]: a worker that
// finishes after the plan closed the builder (one instance of a reference
// cycle, once CheckAll has returned the cycle's error) has its object
// dropped, where it used to dereference the closed builder and crash the
// whole process.
func TestResourceInstanceObjectsBuilder_lateObjectAfterClose(t *testing.T) {
	addr := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: "test", Name: "a"}.
		Instance(addrs.NoKey).Absolute(addrs.RootModuleInstance).CurrentObject()

	b := newResourceInstanceObjectsBuilder()
	objs := b.Close()
	b.Put(&resourceInstanceObject{Addr: addr})
	if _, ok := b.Get(addr); ok {
		t.Errorf("Get after Close found %s, want nothing", addr)
	}
	if objs.objects.Has(addr) {
		t.Errorf("the closed result gained %s from a Put after Close", addr)
	}
}
