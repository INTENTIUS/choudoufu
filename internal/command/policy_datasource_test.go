// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/command/workdir"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

// GitHub issue #2497: -policy-data-sources lets core::getdatasource in a
// .policy.hcl file read through the root module's providers in plan and
// apply. The provider is an in-process mock; nothing leaves the process.
// core::getdatasource's behaviour comes from its reference page,
// https://developer.hashicorp.com/terraform/policy/reference/functions/getdatasource:
// "Terraform policy passes the data source configuration to the provider,
// and returns a matching data source object."

const (
	dsApprovedARN = "arn:test:key/approved"
	dsSecret      = "s3cr3t-key-material"
)

// dsProvider is a mock "test" provider with a provider-level region, the
// test_instance resource and a test_key data source whose secret is
// sensitive.
func dsProvider() *tofu.MockProvider {
	p := testProvider()
	p.GetProviderSchemaResponse = &providers.GetProviderSchemaResponse{
		Provider: providers.Schema{Block: &configschema.Block{
			Attributes: map[string]*configschema.Attribute{
				"region": {Type: cty.String, Optional: true},
			},
		}},
		ResourceTypes: map[string]providers.Schema{
			"test_instance": {Block: &configschema.Block{
				Attributes: map[string]*configschema.Attribute{
					"id":  {Type: cty.String, Optional: true, Computed: true},
					"ami": {Type: cty.String, Optional: true},
				},
			}},
		},
		DataSources: map[string]providers.Schema{
			"test_key": {Block: &configschema.Block{
				Attributes: map[string]*configschema.Attribute{
					"key_id": {Type: cty.String, Required: true},
					"arn":    {Type: cty.String, Computed: true},
					"secret": {Type: cty.String, Computed: true, Sensitive: true},
				},
			}},
		},
	}
	p.PlanResourceChangeFn = func(req providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
		return providers.PlanResourceChangeResponse{PlannedState: req.ProposedNewState}
	}
	p.ApplyResourceChangeFn = func(req providers.ApplyResourceChangeRequest) providers.ApplyResourceChangeResponse {
		return providers.ApplyResourceChangeResponse{NewState: cty.UnknownAsNull(req.PlannedState)}
	}
	p.ReadDataSourceFn = func(req providers.ReadDataSourceRequest) providers.ReadDataSourceResponse {
		return providers.ReadDataSourceResponse{State: cty.ObjectVal(map[string]cty.Value{
			"key_id": req.Config.GetAttr("key_id"),
			"arn":    cty.StringVal(dsApprovedARN),
			"secret": cty.StringVal(dsSecret),
		})}
	}
	return p
}

// dsPolicy reads the approved key and requires every test_instance's ami
// to be its arn. The message quotes the sensitive secret, to show that it
// is redacted.
const dsPolicy = `
policy {
  required_providers {
    test = {
      source = "hashicorp/test"
    }
  }
}

locals {
  key = core::getdatasource("test_key", {
    key_id = "alias/approved"
  })
}

resource_policy "test_instance" "approved_key" {
  enforce {
    condition     = attrs.ami == local.key.arn
    error_message = "ami must be ${local.key.arn}, not ${attrs.ami} (secret ${local.key.secret})"
  }
}
`

// dsRoot writes a root module whose test_instance has ami, and the policy
// directory, and moves into the root. It returns the root and the policy
// directory.
func dsRoot(t *testing.T, ami, policy string) (string, string) {
	t.Helper()
	td := t.TempDir()
	cfg := `
variable "region" {
  type    = string
  default = "eu-test-1"
}

provider "test" {
  region = var.region
}

resource "test_instance" "foo" {
  ami = "` + ami + `"
}
`
	if err := os.WriteFile(filepath.Join(td, "main.tf"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(td, "policy")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "key.policy.hcl"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(td)
	return td, dir
}

// dsMeta is policyMeta with p as the provider.
func dsMeta(t *testing.T, p *tofu.MockProvider) (Meta, func(*testing.T) string, func(*testing.T) string) {
	t.Helper()
	view, done := testView(t)
	var out, errOut string
	finished := false
	finish := func(t *testing.T) {
		if !finished {
			o := done(t)
			out, errOut = o.Stdout(), o.Stderr()
			finished = true
		}
	}
	meta := Meta{
		WorkingDir:       workdir.NewDir("."),
		testingOverrides: metaOverridesForProvider(p),
		View:             view,
	}
	return meta, func(t *testing.T) string { finish(t); return out }, func(t *testing.T) string { finish(t); return errOut }
}

func TestPolicyDataSourcesDenyInPlan(t *testing.T) {
	td, dir := dsRoot(t, "ami-other", dsPolicy)
	outPath := filepath.Join(td, "p")
	p := dsProvider()
	meta, stdout, stderr := dsMeta(t, p)
	code := RunCommander(t, PlanCommander(), meta, []string{"-policies=" + dir, "-policy-data-sources", "-out=" + outPath})
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s\n%s", code, stdout(t), stderr(t))
	}
	all := policyUnwrapped(stdout(t) + stderr(t))
	if !strings.Contains(all, "ami must be "+dsApprovedARN+", not ami-other") {
		t.Fatalf("denial not reported:\n%s", all)
	}
	// The data source's schema marks secret sensitive: it is redacted like
	// the plan's sensitive values (issue #2497).
	if strings.Contains(all, dsSecret) || !strings.Contains(all, "(secret (sensitive value))") {
		t.Fatalf("the sensitive value was not redacted:\n%s", all)
	}
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Fatal("a denied plan left a plan file")
	}
	if !p.ReadDataSourceCalled || p.ReadDataSourceRequest.TypeName != "test_key" ||
		p.ReadDataSourceRequest.Config.GetAttr("key_id").AsString() != "alias/approved" {
		t.Fatalf("read request = %+v (called %v)", p.ReadDataSourceRequest, p.ReadDataSourceCalled)
	}
	// The provider was configured from the root module's provider block,
	// its variable included.
	if got := p.ConfigureProviderRequest.Config.GetAttr("region"); got.IsNull() || got.AsString() != "eu-test-1" {
		t.Fatalf("provider configured with region %#v", got)
	}
}

func TestPolicyDataSourcesPassInPlanAndApply(t *testing.T) {
	td, dir := dsRoot(t, dsApprovedARN, dsPolicy)
	outPath := filepath.Join(td, "p")

	p := dsProvider()
	meta, stdout, stderr := dsMeta(t, p)
	if code := RunCommander(t, PlanCommander(), meta, []string{"-policies=" + dir, "-policy-data-sources", "-out=" + outPath}); code != 0 {
		t.Fatalf("plan exit %d\n%s\n%s", code, stdout(t), stderr(t))
	}
	if !p.ReadDataSourceCalled {
		t.Fatal("the plan's check read no data source")
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("a passing plan wrote no plan file: %v", err)
	}

	p = dsProvider()
	meta, stdout, stderr = dsMeta(t, p)
	if code := RunCommander(t, ApplyCommander(), meta, []string{"-policies=" + dir, "-policy-data-sources", "-state-out=" + filepath.Join(td, "out.tfstate"), outPath}); code != 0 {
		t.Fatalf("apply exit %d\n%s\n%s", code, stdout(t), stderr(t))
	}
	if !p.ReadDataSourceCalled || !p.ApplyResourceChangeCalled {
		t.Fatalf("apply: read %v, applied %v", p.ReadDataSourceCalled, p.ApplyResourceChangeCalled)
	}

	// apply without a saved plan, -auto-approve.
	p = dsProvider()
	meta, stdout, stderr = dsMeta(t, p)
	if code := RunCommander(t, ApplyCommander(), meta, []string{"-policies=" + dir, "-policy-data-sources", "-auto-approve", "-state-out=" + filepath.Join(td, "out2.tfstate")}); code != 0 {
		t.Fatalf("apply -auto-approve exit %d\n%s\n%s", code, stdout(t), stderr(t))
	}
	if !p.ReadDataSourceCalled || !p.ApplyResourceChangeCalled {
		t.Fatalf("apply -auto-approve: read %v, applied %v", p.ReadDataSourceCalled, p.ApplyResourceChangeCalled)
	}
}

func TestPolicyDataSourcesRefusedWithoutTheFlag(t *testing.T) {
	_, dir := dsRoot(t, dsApprovedARN, dsPolicy)
	p := dsProvider()
	meta, stdout, stderr := dsMeta(t, p)
	if code := RunCommander(t, PlanCommander(), meta, []string{"-policies=" + dir}); code != 1 {
		t.Fatalf("exit %d, want 1\n%s\n%s", code, stdout(t), stderr(t))
	}
	all := policyUnwrapped(stderr(t))
	if !strings.Contains(all, `"core::getdatasource" is refused`) || !strings.Contains(all, "-policy-data-sources") {
		t.Fatalf("refusal does not name the function and the flag:\n%s", all)
	}
	if p.ReadDataSourceCalled {
		t.Fatal("a data source was read without the flag")
	}

	// apply refuses it the same way, and applies nothing.
	p = dsProvider()
	meta, stdout, stderr = dsMeta(t, p)
	if code := RunCommander(t, ApplyCommander(), meta, []string{"-policies=" + dir, "-auto-approve"}); code != 1 {
		t.Fatalf("apply exit %d, want 1\n%s\n%s", code, stdout(t), stderr(t))
	}
	if !strings.Contains(policyUnwrapped(stderr(t)), `"core::getdatasource" is refused`) || p.ApplyResourceChangeCalled || p.ReadDataSourceCalled {
		t.Fatalf("apply did not refuse before reading and applying:\n%s", stderr(t))
	}
}

func TestPolicyDataSourcesRefusedByPolicyCheck(t *testing.T) {
	td := t.TempDir()
	t.Chdir(td)
	if err := os.WriteFile(filepath.Join(td, "key.policy.hcl"), []byte(dsPolicy), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runPolicyCheck(t, policyCheckPlan, "-policies="+td)
	if code != 1 || !strings.Contains(policyUnwrapped(stderr), `"core::getdatasource" is refused`) || !strings.Contains(policyUnwrapped(stderr), "-policy-data-sources") {
		t.Fatalf("policy-check: exit %d\n%s", code, stderr)
	}
	code, _, stderr = runPolicyCheck(t, policyCheckPlan, "-policies="+td, "-policy-data-sources")
	if code != 1 || !strings.Contains(policyUnwrapped(stderr), "-policy-data-sources is not available on policy-check") {
		t.Fatalf("policy-check -policy-data-sources: exit %d\n%s", code, stderr)
	}
}

func TestPolicyDataSourcesFailClosed(t *testing.T) {
	t.Run("read fails", func(t *testing.T) {
		td, dir := dsRoot(t, dsApprovedARN, dsPolicy)
		outPath := filepath.Join(td, "p")
		p := dsProvider()
		p.ReadDataSourceFn = func(req providers.ReadDataSourceRequest) providers.ReadDataSourceResponse {
			var diags tfdiags.Diagnostics
			return providers.ReadDataSourceResponse{Diagnostics: diags.Append(errors.New("no key with alias alias/approved"))}
		}
		meta, stdout, stderr := dsMeta(t, p)
		if code := RunCommander(t, PlanCommander(), meta, []string{"-policies=" + dir, "-policy-data-sources", "-out=" + outPath}); code != 1 {
			t.Fatalf("exit %d, want 1\n%s\n%s", code, stdout(t), stderr(t))
		}
		all := policyUnwrapped(stderr(t))
		if !strings.Contains(all, policyFailedSummary) || !strings.Contains(all, "no key with alias alias/approved") {
			t.Fatalf("the failed read did not fail the check:\n%s", all)
		}
		if _, err := os.Stat(outPath); !os.IsNotExist(err) {
			t.Fatal("a failed check left a plan file")
		}
	})

	t.Run("read past the time limit", func(t *testing.T) {
		old := policyTimeout
		policyTimeout = 200 * time.Millisecond
		t.Cleanup(func() { policyTimeout = old })
		_, dir := dsRoot(t, dsApprovedARN, dsPolicy)
		p := dsProvider()
		read := p.ReadDataSourceFn
		p.ReadDataSourceFn = func(req providers.ReadDataSourceRequest) providers.ReadDataSourceResponse {
			time.Sleep(600 * time.Millisecond)
			return read(req)
		}
		meta, stdout, stderr := dsMeta(t, p)
		if code := RunCommander(t, PlanCommander(), meta, []string{"-policies=" + dir, "-policy-data-sources"}); code != 1 {
			t.Fatalf("exit %d, want 1\n%s\n%s", code, stdout(t), stderr(t))
		}
		if all := policyUnwrapped(stderr(t)); !strings.Contains(all, "the read did not finish") {
			t.Fatalf("a read past the time limit did not fail the check:\n%s", all)
		}
	})

	t.Run("provider the root does not use", func(t *testing.T) {
		pol := strings.Replace(dsPolicy, `test = {
      source = "hashicorp/test"
    }`, `test = {
      source = "example/test"
    }`, 1)
		_, dir := dsRoot(t, dsApprovedARN, pol)
		p := dsProvider()
		meta, stdout, stderr := dsMeta(t, p)
		if code := RunCommander(t, PlanCommander(), meta, []string{"-policies=" + dir, "-policy-data-sources"}); code != 1 {
			t.Fatalf("exit %d, want 1\n%s\n%s", code, stdout(t), stderr(t))
		}
		if all := policyUnwrapped(stderr(t)); !strings.Contains(all, "the root module does not use provider registry.opentofu.org/example/test") {
			t.Fatalf("stderr:\n%s", all)
		}
		if p.ReadDataSourceCalled {
			t.Fatal("a data source was read through a provider the root does not use")
		}
	})

	t.Run("data source the provider lacks", func(t *testing.T) {
		pol := strings.Replace(dsPolicy, `core::getdatasource("test_key"`, `core::getdatasource("test_nothing"`, 1)
		_, dir := dsRoot(t, dsApprovedARN, pol)
		meta, stdout, stderr := dsMeta(t, dsProvider())
		if code := RunCommander(t, PlanCommander(), meta, []string{"-policies=" + dir, "-policy-data-sources"}); code != 1 {
			t.Fatalf("exit %d, want 1\n%s\n%s", code, stdout(t), stderr(t))
		}
		if all := policyUnwrapped(stderr(t)); !strings.Contains(all, "has no data source test_nothing") {
			t.Fatalf("stderr:\n%s", all)
		}
	})

	t.Run("argument outside the schema", func(t *testing.T) {
		pol := strings.Replace(dsPolicy, `key_id = "alias/approved"`, `key_id = "alias/approved"
    colour = "blue"`, 1)
		_, dir := dsRoot(t, dsApprovedARN, pol)
		meta, stdout, stderr := dsMeta(t, dsProvider())
		if code := RunCommander(t, PlanCommander(), meta, []string{"-policies=" + dir, "-policy-data-sources"}); code != 1 {
			t.Fatalf("exit %d, want 1\n%s\n%s", code, stdout(t), stderr(t))
		}
		if all := policyUnwrapped(stderr(t)); !strings.Contains(all, `unexpected attribute "colour"`) {
			t.Fatalf("stderr:\n%s", all)
		}
	})

	t.Run("flag without -policies", func(t *testing.T) {
		dsRoot(t, dsApprovedARN, dsPolicy)
		meta, stdout, stderr := dsMeta(t, dsProvider())
		if code := RunCommander(t, PlanCommander(), meta, []string{"-policy-data-sources"}); code != 1 {
			t.Fatalf("exit %d, want 1\n%s\n%s", code, stdout(t), stderr(t))
		}
		if all := policyUnwrapped(stderr(t)); !strings.Contains(all, "-policies was not given") {
			t.Fatalf("stderr:\n%s", all)
		}
	})
}
