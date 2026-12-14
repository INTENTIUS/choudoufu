// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/command/workdir"
	"github.com/intentius/choudoufu/internal/providers"
)

// live-import -pair-out reads another estate's published outputs from the
// record store the folder's live block names (a local store here, the file
// form), the way a plan of the folder does, so an id built from one renders
// and pairs. An output not yet published leaves the id unrendered with a
// reason naming the estate and output it waits for.

const pairEstateOutputsBlocks = `
data "terraform_estate_outputs" "platform" {
  estate = "platform"
  names  = ["env", "token"]
}

locals {
  platform = data.terraform_estate_outputs.platform.values
}
`

const pairEstateOutputsLive = `
terraform {
  live {
    estate = "app"

    record_store "local" {}
  }
}
`

// pairEstateOutputsRoot is the deployments root with its bucket named from
// estate platform's published env output, and, when live is set, a live
// block whose local record store holds what the producer published.
func pairEstateOutputsRoot(t *testing.T, live bool, published map[string]cty.Value) string {
	t.Helper()
	store := deploymentsRoot(t, pairEstateOutputsBlocks)
	src, err := os.ReadFile("main.tf")
	if err != nil {
		t.Fatal(err)
	}
	named := strings.Replace(string(src), `bucket = "app-${var.env}-data"`, `bucket = "app-${local.platform.env}-data"`, 1)
	if named == string(src) {
		t.Fatal("the fixture's bucket moved")
	}
	if err := os.WriteFile("main.tf", []byte(named), 0o644); err != nil {
		t.Fatal(err)
	}
	if live {
		if err := os.WriteFile("live.tf", []byte(pairEstateOutputsLive), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, v := range published {
		recordProducerOutput(t, mustGetwd(t), "platform", name, v)
	}
	return store
}

func runPairEstateOutputs(t *testing.T, store string) (views.LiveImportPairingReport, string) {
	t.Helper()
	view, done := testView(t)
	c := &LiveImportCommand{Meta: Meta{
		WorkingDir: workdir.NewDir("."),
		View:       view,
		testingOverrides: &testingOverrides{Providers: map[addrs.Provider]providers.Factory{
			addrs.NewDefaultProvider("aws"): providers.FactoryFixed(deploymentsProvider(deploymentsCloud())),
		}},
	}}
	wireBuiltinTerraform(&c.Meta)
	code := c.Run([]string{"-no-color", "-json", "-pair-out=pairs.jsonl", "-index-store=" + store, "-var-file=prod.tfvars"})
	out := done(t)
	all := out.Stdout() + out.Stderr()
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, all)
	}
	var rep views.LiveImportPairingReport
	if err := json.Unmarshal([]byte(out.Stdout()), &rep); err != nil {
		t.Fatalf("%s\n%s", err, out.Stdout())
	}
	report, err := os.ReadFile("pairs.jsonl.report.json")
	if err != nil {
		t.Fatal(err)
	}
	pairs, err := os.ReadFile("pairs.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return rep, all + string(report) + string(pairs)
}

func unpairedReason(rep views.LiveImportPairingReport, addr string) string {
	for _, u := range rep.Unmatched {
		if u.Address == addr {
			return u.Reason
		}
	}
	for _, u := range rep.Unpaired {
		if u.Address == addr {
			return u.Reason
		}
	}
	return ""
}

func TestLiveImportPair_readsPublishedEstateOutputs(t *testing.T) {
	store := pairEstateOutputsRoot(t, true, map[string]cty.Value{
		"env":   cty.StringVal("prod"),
		"token": cty.StringVal("published-token-value"),
	})
	rep, all := runPairEstateOutputs(t, store)
	if len(rep.Paired) != 1 || rep.Paired[0].ID != "app-prod-data" {
		t.Fatalf("paired = %+v; unmatched %+v\n%s", rep.Paired, rep.Unmatched, all)
	}
	if strings.Contains(all, "published-token-value") {
		t.Errorf("an output no id reads is printed:\n%s", all)
	}
	// The store is read, never written: the reader's estate gets no
	// sentinel and no record.
	if entries, err := os.ReadDir(".tofu-records"); err == nil {
		for _, e := range entries {
			if strings.Contains(e.Name(), "app") {
				t.Errorf("pairing wrote under the reader's estate: %s", e.Name())
			}
		}
	}
}

func TestLiveImportPair_unpublishedEstateOutputWaits(t *testing.T) {
	// token is sensitive in estate platform, and a sensitive output is
	// never published: the id waits for it, and no value is printed.
	store := pairEstateOutputsRoot(t, true, map[string]cty.Value{"env": cty.StringVal("prod")})
	rep, all := runPairEstateOutputs(t, store)
	if len(rep.Paired) != 0 {
		t.Fatalf("paired with an output unpublished: %+v\n%s", rep.Paired, all)
	}
	reason := unpairedReason(rep, "aws_s3_bucket.data")
	want := `Its import id waits for platform's output token to be published`
	if !strings.Contains(reason, want) {
		t.Errorf("reason = %q, want it to contain %q\n%s", reason, want, all)
	}
	if strings.Contains(reason, "by hand") {
		t.Errorf("reason still sends the reader to pair by hand: %q", reason)
	}
	if strings.Contains(reason, "prod") {
		t.Errorf("a value read from the store is in the reason: %q", reason)
	}
}

func TestLiveImportPair_estateOutputsWithoutALiveBlock(t *testing.T) {
	store := pairEstateOutputsRoot(t, false, nil)
	rep, all := runPairEstateOutputs(t, store)
	reason := unpairedReason(rep, "aws_s3_bucket.data")
	if !strings.Contains(reason, "estate.chdf.hcl") || !strings.Contains(reason, "record_store") {
		t.Errorf("reason = %q, want it to name the file and block that supply the record store\n%s", reason, all)
	}
}
