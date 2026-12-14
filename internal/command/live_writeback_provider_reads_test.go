// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/workdir"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/providers"
)

// readerEstateMainTF is a reader folder: its provider block takes its region
// from another estate's published outputs, the shape of every reader folder
// in a recovered estate (`host = data.terraform_estate_outputs.platform...`
// for a cluster). The bucket's "acl" is an argument the provider's read
// never returns, so the plan proposes it until an apply records it as
// residue, and recording it needs the provider after the apply.
const readerEstateMainTF = `terraform {
  live {
    estate = "access"

    record_store "local" {}
  }

  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }
}

data "terraform_estate_outputs" "platform" {
  estate = "platform"
  names  = ["region"]
}

provider "aws" {
  region = data.terraform_estate_outputs.platform.values.region
}

resource "aws_s3_bucket" "data" {
  bucket = "tofu-access-data"
  acl    = "private"
}
`

func readerEstateMeta(t *testing.T, cloud *liveTestCloud) (Meta, func(*testing.T) (string, string)) {
	t.Helper()
	view, done := testView(t)
	meta := Meta{
		WorkingDir: workdir.NewDir("."),
		View:       view,
		testingOverrides: &testingOverrides{Providers: map[addrs.Provider]providers.Factory{
			addrs.NewDefaultProvider("aws"): providers.FactoryFixed(aclFromPrior(cloud.provider())),
		}},
	}
	return meta, func(t *testing.T) (string, string) {
		out := done(t)
		return out.Stdout(), out.Stderr()
	}
}

// aclFromPrior makes the caricature's read answer "acl" the way a legacy SDK
// provider answers an argument the remote API never returns: from the prior
// it was handed, or null when the prior holds none. That is what makes it
// residue, and what lets a record of it settle the next plan.
func aclFromPrior(p providers.Interface) providers.Interface {
	inst := p.(*liveTestProvider)
	read := inst.ReadResourceFn
	inst.ReadResourceFn = func(req providers.ReadResourceRequest) providers.ReadResourceResponse {
		resp := read(req)
		if resp.NewState.IsNull() || !resp.NewState.Type().HasAttribute("acl") || req.PriorState.IsNull() {
			return resp
		}
		attrs := resp.NewState.AsValueMap()
		attrs["acl"] = req.PriorState.GetAttr("acl")
		resp.NewState = cty.ObjectVal(attrs)
		return resp
	}
	return inst
}

// TestLiveApplyRecordsThroughAProviderConfiguredFromEstateOutputs is the
// apply loop a recovery walk hit on every reader folder: the apply
// succeeded, and then the write-back opened its own providers with none of
// the plan's reads behind them, so the provider block's
// data.terraform_estate_outputs reference stopped static evaluation
// ("Dynamic value in static context"), no argument values were recorded,
// and the next plan proposed the same update again, for ever.
//
// Now the write-back configures the provider from the reads the plan made.
// The apply records, says nothing about failing to, and the next plan has
// nothing to do.
func TestLiveApplyRecordsThroughAProviderConfiguredFromEstateOutputs(t *testing.T) {
	td := t.TempDir()
	t.Chdir(td)
	t.Setenv("TF_DATA_DIR", filepath.Join(t.TempDir(), "data"))
	t.Setenv(EnvStateCache, "off")
	if err := os.WriteFile(filepath.Join(td, "main.tf"), []byte(readerEstateMainTF), 0o600); err != nil {
		t.Fatal(err)
	}
	recordProducerOutput(t, td, "platform", "region", cty.StringVal("us-east-1"))

	cloud := newLiveTestCloud()
	cloud.putMarked("aws_s3_bucket", "tofu-access-data", "access", "aws_s3_bucket.data", map[string]string{
		"id": "tofu-access-data", "bucket": "tofu-access-data",
	})
	cloud.schemas = liveTestSchemas()
	delete(cloud.schemas["aws_s3_bucket"].Block.Attributes, "secret_policy_seed")
	cloud.schemas["aws_s3_bucket"].Block.Attributes["acl"] = &configschema.Attribute{Type: cty.String, Optional: true}

	meta, done := readerEstateMeta(t, cloud)
	apply := &ApplyCommand{Meta: meta}
	wireBuiltinTerraform(&apply.Meta)
	code := apply.Run([]string{"-no-color", "-auto-approve"})
	stdout, stderr := done(t)
	if code != 0 {
		t.Fatalf("apply exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if strings.Contains(stdout+stderr, projection.SummaryResidueNotClassified) {
		t.Fatalf("the apply could not record argument values through a provider configured from another estate's outputs:\n%s\n%s", stdout, stderr)
	}
	if strings.Contains(stdout+stderr, "static context") {
		t.Fatalf("the provider configuration was evaluated in a static context after the apply:\n%s\n%s", stdout, stderr)
	}

	// The record the write-back wrote holds the residue: "acl", which the
	// read does not return.
	recordDir := filepath.Join(td, ".tofu-records")
	found := false
	_ = filepath.Walk(recordDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		raw, readErr := os.ReadFile(path)
		if readErr == nil && strings.Contains(string(raw), "aws_s3_bucket.data") && strings.Contains(string(raw), `"residue"`) && strings.Contains(string(raw), `"acl"`) {
			found = true
		}
		return nil
	})
	if !found {
		_ = filepath.Walk(recordDir, func(path string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() {
				raw, _ := os.ReadFile(path)
				t.Logf("%s:\n%s", path, raw)
			}
			return nil
		})
		t.Logf("apply output:\n%s\n%s", stdout, stderr)
		t.Errorf("no record under %s holds aws_s3_bucket.data's residue", recordDir)
	}

	meta, done = readerEstateMeta(t, cloud)
	plan := &PlanCommand{Meta: meta}
	wireBuiltinTerraform(&plan.Meta)
	code = plan.Run([]string{"-no-color"})
	stdout, stderr = done(t)
	if code != 0 {
		t.Fatalf("plan exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "No changes.") {
		t.Errorf("the plan after the apply did not settle:\n%s", stdout)
	}
}
