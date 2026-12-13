// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package projection

import (
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/live/identity"
)

// TestNeedsDiscoveryDetailKeyedInstance is GitHub issue #2443's coverage
// line: an unbound count or for_each member that already exists with no
// marker is never found by marker discovery, so its [NEEDS_DISCOVERY]
// detail must not promise that it will be. An instance with no key keeps
// the sentence it always had.
func TestNeedsDiscoveryDetailKeyedInstance(t *testing.T) {
	b := &builder{}
	for _, tc := range []struct {
		addr    string
		promise bool
	}{
		{addr: "aws_vpc.main", promise: true},
		{addr: "aws_vpc.pool[0]", promise: false},
		{addr: `aws_security_group.tier["web"]`, promise: false},
	} {
		t.Run(tc.addr, func(t *testing.T) {
			addr, diags := addrs.ParseAbsResourceInstanceStr(tc.addr)
			if diags.HasErrors() {
				t.Fatalf("bad address %q: %s", tc.addr, diags.Err())
			}
			got := b.needsDiscoveryDetail(identity.Resolution{Addr: addr, Class: identity.ClassNeedsDiscovery})
			promised := strings.Contains(got, "Marker discovery will find it")
			if promised != tc.promise {
				t.Errorf("promise of marker discovery = %v, want %v:\n%s", promised, tc.promise, got)
			}
			if !tc.promise && !strings.Contains(got, "live-import -ids") {
				t.Errorf("the keyed detail does not say how an existing object is paired:\n%s", got)
			}
		})
	}
}
