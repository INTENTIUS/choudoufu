// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package discovery

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/pkg/cloudcontrol"
)

// TestScanTypeContentMatchChildModuleUsesItsOwnBlock is GitHub issue #2451's
// discovery leg. The root and module.logs both declare
// aws_cloudfront_realtime_log_config.x, the root named "root-log" and the
// child "child-log". Before the fix, scanTypeContentMatch read the child's
// name from the root's block, so the child was matched on "root-log": with
// only the root's object live, both addresses claimed it. Each instance must
// bind only on its own block's value.
func TestScanTypeContentMatchChildModuleUsesItsOwnBlock(t *testing.T) {
	binding, ok := identity.ContentMatchTypes["aws_cloudfront_realtime_log_config"]
	if !ok {
		t.Fatal("aws_cloudfront_realtime_log_config is not in identity.ContentMatchTypes; this test's whole premise depends on it")
	}

	cfg := loadConfig(t, filepath.Join("testdata", "contentmatch-child-module"))
	rootAddr := mustAddr(t, "aws_cloudfront_realtime_log_config.x")
	childAddr := mustAddr(t, "module.logs.aws_cloudfront_realtime_log_config.x")

	const rootID = "11111111-1111-1111-1111-111111111111"
	const childID = "22222222-2222-2222-2222-222222222222"
	rootObj := ccResource{identifier: rootID, properties: map[string]any{"Id": rootID, "Name": "root-log"}}
	childObj := ccResource{identifier: childID, properties: map[string]any{"Id": childID, "Name": "child-log"}}

	discover := func(t *testing.T, live ...ccResource) *Result {
		t.Helper()
		srv := newCCServer(t)
		srv.listResources[binding.CFNType] = live
		server := srv.start()
		t.Cleanup(server.Close)

		res, diags := Discover(context.Background(), Request{
			Estate: ccEstate,
			Config: cfg,
			Resolutions: []identity.Resolution{
				{Addr: rootAddr, Class: identity.ClassNeedsDiscovery},
				{Addr: childAddr, Class: identity.ClassNeedsDiscovery},
			},
			Provider:     newFakeCloud(),
			CloudControl: cloudcontrol.New(cloudcontrol.Config{Endpoint: server.URL, MaxAttempts: 1}),
		})
		if diags.HasErrors() {
			t.Fatalf("unexpected errors: %s\n%s", diags.Err(), res)
		}
		return res
	}

	t.Run("only the root's object is live", func(t *testing.T) {
		res := discover(t, rootObj)
		if b, ok := res.BindingFor(childAddr); ok {
			t.Fatalf("%s was bound to %s, which carries the root block's name; its own block says child-log:\n%s", childAddr, b.ImportID, res)
		}
		if !containsAddr(res.Unbound, childAddr.String()) {
			t.Errorf("%s should be unbound (a create is proposed):\n%s", childAddr, res)
		}
		b, ok := res.BindingFor(rootAddr)
		if !ok || b.ImportID != rootID {
			t.Errorf("%s should bind %s on its own name:\n%s", rootAddr, rootID, res)
		}
	})

	t.Run("both objects are live", func(t *testing.T) {
		res := discover(t, rootObj, childObj)
		if b, ok := res.BindingFor(rootAddr); !ok || b.ImportID != rootID {
			t.Errorf("%s should bind %s:\n%s", rootAddr, rootID, res)
		}
		if b, ok := res.BindingFor(childAddr); !ok || b.ImportID != childID {
			t.Errorf("%s should bind %s:\n%s", childAddr, childID, res)
		}
		if p := res.ProblemsOfKind(ProblemAmbiguousContentMatch); len(p) != 0 {
			t.Errorf("each instance has exactly one object carrying its own name, yet: %v", p)
		}
	})
}
