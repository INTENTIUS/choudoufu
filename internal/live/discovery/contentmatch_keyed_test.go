// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package discovery

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/pkg/cloudcontrol"
)

// TestScanTypeContentMatchForEachInstances is GitHub issue #2443's discovery
// leg: a for_each instance is content-matched with its own each.key. One
// live candidate carrying an instance's name binds it; two bind neither; and
// two declared instances naming the same value bind neither, since content
// cannot say which one a live object is.
func TestScanTypeContentMatchForEachInstances(t *testing.T) {
	binding, ok := identity.ContentMatchTypes["aws_cloudfront_realtime_log_config"]
	if !ok {
		t.Fatal("aws_cloudfront_realtime_log_config is not in identity.ContentMatchTypes; this test's whole premise depends on it")
	}

	cfg := loadConfig(t, filepath.Join("testdata", "contentmatch-for-each"))
	xa := mustAddr(t, `aws_cloudfront_realtime_log_config.x["a"]`)
	xb := mustAddr(t, `aws_cloudfront_realtime_log_config.x["b"]`)
	dupA := mustAddr(t, `aws_cloudfront_realtime_log_config.dup["a"]`)
	dupB := mustAddr(t, `aws_cloudfront_realtime_log_config.dup["b"]`)

	obj := func(id, name string) ccResource {
		return ccResource{identifier: id, properties: map[string]any{"Id": id, "Name": name}}
	}
	const idA = "11111111-1111-1111-1111-111111111111"
	const idA2 = "22222222-2222-2222-2222-222222222222"
	const idDup = "33333333-3333-3333-3333-333333333333"

	discover := func(t *testing.T, resolve []addrs.AbsResourceInstance, live ...ccResource) *Result {
		t.Helper()
		srv := newCCServer(t)
		srv.listResources[binding.CFNType] = live
		server := srv.start()
		t.Cleanup(server.Close)

		var resolutions []identity.Resolution
		for _, a := range resolve {
			resolutions = append(resolutions, identity.Resolution{Addr: a, Class: identity.ClassNeedsDiscovery})
		}
		res, _ := Discover(context.Background(), Request{
			Estate:       ccEstate,
			Config:       cfg,
			Resolutions:  resolutions,
			Provider:     newFakeCloud(),
			CloudControl: cloudcontrol.New(cloudcontrol.Config{Endpoint: server.URL, MaxAttempts: 1}),
		})
		return res
	}

	t.Run("one candidate binds the keyed instance", func(t *testing.T) {
		res := discover(t, []addrs.AbsResourceInstance{xa, xb}, obj(idA, "log-a"))
		if b, ok := res.BindingFor(xa); !ok || b.ImportID != idA {
			t.Errorf("%s should bind %s on its own each.key:\n%s", xa, idA, res)
		}
		if b, ok := res.BindingFor(xb); ok {
			t.Errorf("%s was bound to %s, which carries another instance's name:\n%s", xb, b.ImportID, res)
		}
	})

	t.Run("two candidates bind neither", func(t *testing.T) {
		res := discover(t, []addrs.AbsResourceInstance{xa}, obj(idA, "log-a"), obj(idA2, "log-a"))
		if b, ok := res.BindingFor(xa); ok {
			t.Errorf("%s was bound to %s, one of two identical candidates:\n%s", xa, b.ImportID, res)
		}
		if p := res.ProblemsOfKind(ProblemAmbiguousContentMatch); len(p) != 1 {
			t.Errorf("want one ambiguous content match, got %v", p)
		}
	})

	t.Run("two declared instances naming one value bind neither", func(t *testing.T) {
		res := discover(t, []addrs.AbsResourceInstance{dupA, dupB}, obj(idDup, "dup-log"))
		for _, a := range []addrs.AbsResourceInstance{dupA, dupB} {
			if b, ok := res.BindingFor(a); ok {
				t.Errorf("%s was bound to %s, which both declared instances name:\n%s", a, b.ImportID, res)
			}
		}
	})
}
