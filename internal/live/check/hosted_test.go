// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package check

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// GitHub issue #2448: live-check gathers what a configuration still asks of
// the hosted platform under one section, with file and line.

func writeHostedFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func hostedFor(t *testing.T, dir string) *HostedReport {
	t.Helper()
	load := Load(context.Background(), dir)
	if load.Config == nil {
		t.Fatalf("configuration did not load: %v", load.Diags)
	}
	report := Analyze(context.Background(), load.Config, Context{})
	report.Load = load
	report.AttributeUnsetVariables(load.UnsetVariables(), load.Sources())
	rep := HostedService(dir, load, HostedOptions{Env: []string{}})
	if report.Blocked() && rep != nil {
		// The section never decides the verdict; a blocked fixture here
		// would only be blocked by its own content.
		t.Logf("fixture is blocked on its own: %d finding(s)", len(report.Findings))
	}
	return rep
}

func hostedKinds(rep *HostedReport) map[string]HostedFinding {
	out := map[string]HostedFinding{}
	for _, f := range rep.Findings {
		if _, ok := out[f.Kind]; !ok {
			out[f.Kind] = f
		}
	}
	return out
}

const hostedMain = `terraform {
  cloud {
    organization = "acme"
    workspaces {
      name = "app-prod"
    }
  }
}

module "vpc" {
  source = "app.terraform.io/acme/vpc/aws"
}

data "terraform_remote_state" "net" {
  backend = "remote"
  config = {
    organization = "acme"
    workspaces = {
      name = "net-prod"
    }
  }
}

variable "region_name" {
  type = string
}
`

func TestHostedSectionListsModuleRemoteStateAndVariable(t *testing.T) {
	dir := t.TempDir()
	writeHostedFiles(t, dir, map[string]string{"main.tf": hostedMain})
	rep := hostedFor(t, dir)
	if rep == nil {
		t.Fatal("no hosted section for a configuration with a cloud block")
	}
	if rep.Host != "app.terraform.io" {
		t.Errorf("host = %q, want the default host", rep.Host)
	}
	kinds := hostedKinds(rep)
	want := map[string]int{
		HostedModuleSource:  10,
		HostedRemoteState:   14,
		HostedUnsetVariable: 24,
	}
	for kind, line := range want {
		f, ok := kinds[kind]
		if !ok {
			t.Errorf("no %s finding in %+v", kind, rep.Findings)
			continue
		}
		if f.File != "main.tf" || f.Line != line {
			t.Errorf("%s at %s:%d, want main.tf:%d", kind, f.File, f.Line, line)
		}
		if f.Message == "" || f.Replacement == "" {
			t.Errorf("%s has an empty message or replacement: %+v", kind, f)
		}
	}
}

func TestHostedSectionSkipsAnInstalledModule(t *testing.T) {
	dir := t.TempDir()
	writeHostedFiles(t, dir, map[string]string{
		"main.tf": hostedMain,
		".terraform/modules/modules.json": `{"Modules":[` +
			`{"Key":"","Source":"","Dir":"."},` +
			`{"Key":"vpc","Source":"app.terraform.io/acme/vpc/aws","Dir":".terraform/modules/vpc"}]}`,
		".terraform/modules/vpc/main.tf": "output \"id\" { value = \"x\" }\n",
	})
	rep := hostedFor(t, dir)
	if rep == nil {
		t.Fatal("no hosted section")
	}
	if _, ok := hostedKinds(rep)[HostedModuleSource]; ok {
		t.Errorf("an installed module is listed: %+v", rep.Findings)
	}
}

func TestHostedSectionIgnoresPublicRegistryAndNoCloudBlock(t *testing.T) {
	dir := t.TempDir()
	writeHostedFiles(t, dir, map[string]string{"main.tf": `
module "vpc" {
  source = "terraform-aws-modules/vpc/aws"
}
`})
	if rep := hostedFor(t, dir); rep != nil {
		t.Errorf("a configuration with no cloud block or remote backend has a section: %+v", rep)
	}

	dir = t.TempDir()
	writeHostedFiles(t, dir, map[string]string{"main.tf": `
terraform {
  cloud {
    organization = "acme"
    workspaces { name = "app" }
  }
}

module "vpc" {
  source = "terraform-aws-modules/vpc/aws"
}
`})
	rep := hostedFor(t, dir)
	if rep == nil {
		t.Fatal("no section for a cloud block")
	}
	if _, ok := hostedKinds(rep)[HostedModuleSource]; ok {
		t.Errorf("a public registry module is reported as a hosted one: %+v", rep.Findings)
	}
}

func TestHostedSectionNamesTheProducingEstateForAnOutputsRead(t *testing.T) {
	repo := t.TempDir()
	writeHostedFiles(t, repo, map[string]string{
		".git/HEAD": "ref: refs/heads/main\n",
		"network/main.tf": `
terraform {
  cloud {
    organization = "acme"
    workspaces { name = "net-prod" }
  }
}
output "vpc_id" { value = "vpc-1" }
`,
		"app/main.tf": `
terraform {
  cloud {
    organization = "acme"
    workspaces { name = "app-prod" }
  }
  required_providers {
    tfe = { source = "hashicorp/tfe" }
  }
}

data "tfe_outputs" "net" {
  organization = "acme"
  workspace    = "net-prod"
}

resource "tfe_variable" "v" {
  key          = "k"
  value        = "v"
  category     = "env"
  workspace_id = "ws-1"
}
`,
	})
	rep := hostedFor(t, filepath.Join(repo, "app"))
	if rep == nil {
		t.Fatal("no hosted section")
	}
	kinds := hostedKinds(rep)
	out, ok := kinds[HostedOutputsRead]
	if !ok {
		t.Fatalf("no outputs_read finding in %+v", rep.Findings)
	}
	if !strings.Contains(out.Replacement, "terraform_estate_outputs") || !strings.Contains(out.Replacement, `estate = "network"`) {
		t.Errorf("replacement does not name the data source and the producing estate: %s", out.Replacement)
	}
	if out.File != "main.tf" || out.Line != 12 {
		t.Errorf("outputs_read at %s:%d, want main.tf:12", out.File, out.Line)
	}
	if _, ok := kinds[HostedProviderResource]; !ok {
		t.Errorf("the platform provider's own resource is not reported: %+v", rep.Findings)
	}
}

func TestHostedSectionReportsVendoredSensitiveAndCredentialItems(t *testing.T) {
	dir := t.TempDir()
	writeHostedFiles(t, dir, map[string]string{
		"main.tf": `
terraform {
  cloud {
    organization = "acme"
    workspaces { name = "app" }
  }
}

module "outer" {
  source = "./vendor/outer"
}

variable "db_password" {
  type      = string
  sensitive = true
}

provider "google" {
  project = "acme-prod"
}
`,
		"vendor/outer/main.tf": `
module "inner" {
  source = "app.terraform.io/acme/inner/aws"
}
`,
	})
	rep := hostedFor(t, dir)
	if rep == nil {
		t.Fatal("no hosted section")
	}
	kinds := hostedKinds(rep)
	nested, ok := kinds[HostedNestedModuleSource]
	if !ok {
		t.Fatalf("no nested_module_source finding in %+v", rep.Findings)
	}
	if nested.File != "vendor/outer/main.tf" || nested.Line != 2 {
		t.Errorf("nested module at %s:%d, want vendor/outer/main.tf:2", nested.File, nested.Line)
	}
	sens, ok := kinds[HostedSensitiveVariable]
	if !ok || sens.Address != "var.db_password" {
		t.Errorf("sensitive variable not reported on its own: %+v", rep.Findings)
	}
	if _, ok := kinds[HostedUnsetVariable]; ok {
		t.Errorf("a sensitive variable is also listed as an ordinary unset one: %+v", rep.Findings)
	}
	cred, ok := kinds[HostedProviderCredential]
	if !ok || cred.Address != "provider.google" {
		t.Errorf("provider without credentials not reported: %+v", rep.Findings)
	}
}

func TestHostedSectionProviderWithCredentialsInEnvironmentIsQuiet(t *testing.T) {
	dir := t.TempDir()
	writeHostedFiles(t, dir, map[string]string{"main.tf": `
terraform {
  cloud {
    organization = "acme"
    workspaces { name = "app" }
  }
}

provider "google" {
  project = "acme-prod"
}
`})
	load := Load(context.Background(), dir)
	rep := HostedService(dir, load, HostedOptions{Env: []string{"GOOGLE_APPLICATION_CREDENTIALS=/tmp/key.json"}})
	if rep == nil {
		t.Fatal("no section")
	}
	if _, ok := hostedKinds(rep)[HostedProviderCredential]; ok {
		t.Errorf("credentials in the environment were not seen: %+v", rep.Findings)
	}
}

// A variable set as TF_VAR_<name> is a value the run has: the remedy names
// it, so following the remedy clears the finding.
func TestHostedSectionVariableSetInEnvironmentIsQuiet(t *testing.T) {
	dir := t.TempDir()
	writeHostedFiles(t, dir, map[string]string{"main.tf": hostedMain})
	load := Load(context.Background(), dir)
	rep := HostedService(dir, load, HostedOptions{Env: []string{"TF_VAR_region_name=us-east-2"}})
	if rep == nil {
		t.Fatal("no hosted section")
	}
	if _, ok := hostedKinds(rep)[HostedUnsetVariable]; ok {
		t.Errorf("a variable set with TF_VAR_ is still reported unset: %+v", rep.Findings)
	}
}

// A -var-file passed to the load sets the variable: one folder run as
// several deployments passes each its own file.
func TestHostedSectionVariableFromExtraVarFileIsQuiet(t *testing.T) {
	dir := t.TempDir()
	writeHostedFiles(t, dir, map[string]string{"main.tf": hostedMain, "prod.tfvars": "region_name = \"us-east-2\"\n"})
	load := Load(context.Background(), dir, filepath.Join(dir, "prod.tfvars"))
	rep := HostedService(dir, load, HostedOptions{Env: []string{}})
	if rep == nil {
		t.Fatal("no hosted section")
	}
	if _, ok := hostedKinds(rep)[HostedUnsetVariable]; ok {
		t.Errorf("a variable set in the extra variables file is still reported unset: %+v", rep.Findings)
	}
}

// A sensitive variable that a resource argument reads may still be held by
// the live resource: the finding names the resource and says a different
// value changes the live one.
func TestHostedSectionSensitiveVariableNamesTheResourceThatHoldsIt(t *testing.T) {
	dir := t.TempDir()
	writeHostedFiles(t, dir, map[string]string{"main.tf": `
terraform {
  cloud {
    organization = "acme"
    workspaces { name = "app" }
  }
}

variable "partner_token" {
  type      = string
  sensitive = true
}

resource "aws_ssm_parameter" "partner" {
  name  = "/app/partner"
  type  = "SecureString"
  value = var.partner_token
}
`})
	rep := hostedFor(t, dir)
	if rep == nil {
		t.Fatal("no hosted section")
	}
	sens, ok := hostedKinds(rep)[HostedSensitiveVariable]
	if !ok {
		t.Fatalf("no sensitive variable finding: %+v", rep.Findings)
	}
	if !strings.Contains(sens.Message, "aws_ssm_parameter.partner (value)") || !strings.Contains(sens.Message, "the live resource may still hold it") && !strings.Contains(sens.Message, "The live resource may still hold it") {
		t.Errorf("the finding does not name the resource that may hold the value: %q", sens.Message)
	}
	if strings.Contains(sens.Message, "cannot be rebuilt") {
		t.Errorf("the finding says the value cannot be rebuilt while a resource holds it: %q", sens.Message)
	}
	if !strings.Contains(sens.Replacement, "TF_VAR_partner_token") {
		t.Errorf("the remedy does not name TF_VAR_partner_token: %q", sens.Replacement)
	}
}

// A provider block that signs in with a nested credential block names its
// credential: the kubernetes provider's exec block, in either the static or
// the dynamic form, inside helm's kubernetes block or object argument, and
// github's app_auth block. A block that names a host and nothing to sign in
// with, or an exec block with no command, is still reported.
func TestHostedSectionProviderCredentialBlocks(t *testing.T) {
	const eksData = `
data "aws_eks_cluster" "main" {
  name = "example"
}
`
	cases := []struct {
		name     string
		provider string
		want     bool
	}{
		{"exec block", `
provider "kubernetes" {
  host                   = data.aws_eks_cluster.main.endpoint
  cluster_ca_certificate = base64decode(data.aws_eks_cluster.main.certificate_authority[0].data)

  exec {
    api_version = "client.authentication.k8s.io/v1beta1"
    command     = "aws"
    args        = ["eks", "get-token", "--cluster-name", data.aws_eks_cluster.main.name, "--region", "us-east-2"]
  }
}
`, false},
		{"host and no credential", `
provider "kubernetes" {
  host                   = data.aws_eks_cluster.main.endpoint
  cluster_ca_certificate = base64decode(data.aws_eks_cluster.main.certificate_authority[0].data)
}
`, true},
		{"dynamic exec block", `
provider "kubernetes" {
  host = data.aws_eks_cluster.main.endpoint

  dynamic "exec" {
    for_each = [1]
    content {
      api_version = "client.authentication.k8s.io/v1beta1"
      command     = "aws"
      args        = ["eks", "get-token", "--cluster-name", data.aws_eks_cluster.main.name]
    }
  }
}
`, false},
		{"exec block with no command", `
provider "kubernetes" {
  host = data.aws_eks_cluster.main.endpoint

  exec {
    api_version = "client.authentication.k8s.io/v1beta1"
    args        = ["eks", "get-token"]
  }
}
`, true},
		{"exec block with a null command", `
provider "kubernetes" {
  host = data.aws_eks_cluster.main.endpoint

  exec {
    api_version = "client.authentication.k8s.io/v1beta1"
    command     = null
  }
}
`, true},
		{"helm kubernetes block with exec", `
provider "helm" {
  kubernetes {
    host = data.aws_eks_cluster.main.endpoint
    exec {
      api_version = "client.authentication.k8s.io/v1beta1"
      command     = "aws"
    }
  }
}
`, false},
		{"helm kubernetes object with exec", `
provider "helm" {
  kubernetes = {
    host = data.aws_eks_cluster.main.endpoint
    exec = {
      api_version = "client.authentication.k8s.io/v1beta1"
      command     = "aws"
    }
  }
}
`, false},
		{"helm kubernetes block with config_path", `
provider "helm" {
  kubernetes {
    config_path = "~/.kube/config"
  }
}
`, false},
		{"helm kubernetes block with host only", `
provider "helm" {
  kubernetes {
    host = data.aws_eks_cluster.main.endpoint
  }
}
`, true},
		{"github app_auth block", `
provider "github" {
  owner = "example-org"
  app_auth {
    id              = "1"
    installation_id = "2"
    pem_file        = file("app.pem")
  }
}
`, false},
		{"azurerm features block", `
provider "azurerm" {
  features {
    key_vault {
      purge_soft_deleted_keys_on_destroy = true
    }
  }
}
`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeHostedFiles(t, dir, map[string]string{"main.tf": `
terraform {
  cloud {
    organization = "acme"
    workspaces { name = "app" }
  }
}
` + eksData + tc.provider})
			load := Load(context.Background(), dir)
			if load.Config == nil {
				t.Fatalf("configuration did not load: %v", load.Diags)
			}
			rep := HostedService(dir, load, HostedOptions{Env: []string{}})
			if rep == nil {
				t.Fatal("no hosted section")
			}
			_, got := hostedKinds(rep)[HostedProviderCredential]
			if got != tc.want {
				t.Errorf("provider_credentials reported = %v, want %v: %+v", got, tc.want, rep.Findings)
			}
		})
	}
}
