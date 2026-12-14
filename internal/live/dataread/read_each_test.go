// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package dataread

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	tf "github.com/intentius/choudoufu/internal/builtin/providers/tf"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
)

// byTypeProviders hands the builtin terraform provider for its own sources
// and one mock for everything else.
type byTypeProviders struct {
	other providers.Interface
}

func (p *byTypeProviders) ConfiguredProvider(_ context.Context, addr addrs.AbsProviderConfig) (providers.Interface, error) {
	if addr.Provider == addrs.NewBuiltInProvider("terraform") {
		return tf.NewProvider(), nil
	}
	return p.other, nil
}

func zoneMock(read *[]string) *tofu.MockProvider {
	return &tofu.MockProvider{
		GetProviderSchemaResponse: testProviderSchema(),
		ConfigureProviderCalled:   true,
		ReadDataSourceFn: func(req providers.ReadDataSourceRequest) providers.ReadDataSourceResponse {
			*read = append(*read, req.TypeName)
			return providers.ReadDataSourceResponse{State: cty.ObjectVal(map[string]cty.Value{
				"name":    cty.StringVal("example.com."),
				"zone_id": cty.StringVal("Z0000000"),
			})}
		},
	}
}

// unreachableStateFixture writes, into a temporary directory, two
// independent reads in one pass. The network root's state is not there yet
// (its folder has not been recovered), so the remote-state read fails; the
// zone read, which a log group's name is built from, is answered all the
// same, the way a name suffix from data.azurerm_client_config is. It is
// written per test rather than committed so the identity golden's sweep of
// committed fixtures does not take it in.
func unreachableStateFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	tf := `
data "terraform_remote_state" "network" {
  backend = "local"
  config = {
    path = "` + filepath.ToSlash(filepath.Join(dir, "absent.tfstate")) + `"
  }
}

data "aws_zone" "current" {
  name = "example.com."
}

resource "aws_cloudwatch_log_group" "per_network" {
  name = "/networks/${data.terraform_remote_state.network.outputs.vpc_id}"
}

resource "aws_cloudwatch_log_group" "per_zone" {
  name = "/zones/${data.aws_zone.current.zone_id}"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(tf), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// One terraform_remote_state read whose state is not there fails, and the
// other read in the same pass is still returned: the name built from it
// resolves, and the failed read comes back once, with the backend's words.
func TestReadEachKeepsTheReadsBesideAFailedOne(t *testing.T) {
	cfg := loadConfig(t, unreachableStateFixture(t), nil)
	analysis := Analyze(context.Background(), cfg, Options{})
	for _, name := range []string{"network", "current"} {
		typ := "terraform_remote_state"
		if name == "current" {
			typ = "aws_zone"
		}
		if src, ok := analysis.SourceFor(addrs.RootModule, dataAddr(typ, name)); !ok || !src.Eligible {
			t.Fatalf("data.%s.%s is not demanded and eligible, so this proves nothing: %+v", typ, name, src)
		}
	}

	var read []string
	results, unread, diags := ReadEach(context.Background(), cfg, analysis, &byTypeProviders{other: zoneMock(&read)})
	if diags.HasErrors() {
		t.Fatalf("ReadEach raised an error: %s", diags.Err())
	}
	if _, ok := results["data.aws_zone.current"]; !ok {
		t.Fatalf("the zone read was dropped beside the failed one; got %v", keysOf(results))
	}
	if _, ok := results["data.terraform_remote_state.network"]; ok {
		t.Errorf("the failed remote-state read produced a value")
	}
	if len(unread) != 1 || unread[0].Address != "data.terraform_remote_state.network" {
		t.Fatalf("unread = %+v, want data.terraform_remote_state.network once", unread)
	}
	if unread[0].Class != SummaryCrossStackStateUnavailable || !strings.Contains(unread[0].Detail, "remote state") {
		t.Errorf("the unread read's reason is not the backend's: %+v", unread[0])
	}

	res, _ := identity.ResolveWith(context.Background(), cfg, identity.Context{DataResults: results})
	addr, addrDiags := addrs.ParseAbsResourceInstanceStr("aws_cloudwatch_log_group.per_zone")
	if addrDiags.HasErrors() {
		t.Fatal(addrDiags.Err())
	}
	got, ok := res.Get(addr)
	if !ok || got.ImportID != "/zones/Z0000000" {
		t.Errorf("aws_cloudwatch_log_group.per_zone resolved to %+v, want /zones/Z0000000", got)
	}

	// Read keeps its fatal contract for the plan paths.
	if results, diags := Read(context.Background(), cfg, analysis, &byTypeProviders{other: zoneMock(&read)}); results != nil || !diags.HasErrors() {
		t.Errorf("Read returned %v with %v; a plan's read stays fatal", results, diags)
	}
}

// A source that reads a value of an unread one is left unread too, naming
// the read it waited on, and is never sent to its provider.
func TestReadEachLeavesTheDependentOfAnUnreadRead(t *testing.T) {
	cfg := loadConfig(t, filepath.Join("testdata", "read-order"), nil)
	analysis := Analyze(context.Background(), cfg, Options{})
	var read []string
	mock := &tofu.MockProvider{
		GetProviderSchemaResponse: testProviderSchema(),
		ConfigureProviderCalled:   true,
		ReadDataSourceFn: func(req providers.ReadDataSourceRequest) (resp providers.ReadDataSourceResponse) {
			read = append(read, req.TypeName)
			resp.Diagnostics = resp.Diagnostics.Append(errQuota)
			return resp
		},
	}
	results, unread, diags := ReadEach(context.Background(), cfg, analysis, &fakeProviders{provider: mock})
	if diags.HasErrors() || len(results) != 0 {
		t.Fatalf("results %v, diags %v", keysOf(results), diags)
	}
	if len(read) != 1 {
		t.Errorf("read %v, want the first source alone", read)
	}
	if len(unread) != 2 {
		t.Fatalf("unread = %+v, want both sources", unread)
	}
	if !strings.Contains(unread[0].Detail, "Throttling") {
		t.Errorf("the failed read's reason is not the provider's: %+v", unread[0])
	}
	if !strings.Contains(unread[1].Detail, unread[0].Address) {
		t.Errorf("the dependent does not name the read it waited on: %+v", unread[1])
	}
	if unread[1].After != unread[0].Address || unread[0].After != "" {
		t.Errorf("After = %q and %q, want the dependent's to be the read it waited on and the first's empty", unread[0].After, unread[1].After)
	}
}
