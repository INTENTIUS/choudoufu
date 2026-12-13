// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/command/workdir"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
)

// providerChainMain is the managed-cluster shape with two providers: the
// cluster's name comes from another root's state, provider "aws" reads
// the cluster (here a bucket, whose region stands for the endpoint), and
// provider "kubernetes" is configured from that read. The resource is
// kubernetes's.
const providerChainMain = `
terraform {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
    kubernetes = {
      source = "hashicorp/kubernetes"
    }
  }
}

provider "aws" {
  region = "us-east-1"
}

data "terraform_remote_state" "cluster" {
  backend = "local"
  config = {
    path = "upstream.tfstate"
  }
}

data "aws_s3_bucket" "cluster" {
  bucket = data.terraform_remote_state.cluster.outputs.cluster_name
}

provider "kubernetes" {
  host  = data.aws_s3_bucket.cluster.region
  token = data.aws_s3_bucket.cluster.id
}

resource "kubernetes_config_map_v1" "settings" {
  bucket = "settings"
}
`

const providerChainUpstream = `{
  "version": 4,
  "terraform_version": "1.6.0",
  "serial": 1,
  "lineage": "8f3c8a5e-0000-4000-8000-000000000001",
  "outputs": {
    "cluster_name": {"value": "cse1-cluster", "type": "string"}
  },
  "resources": []
}
`

// -ids configures a provider whose block reads a data source of another
// provider, itself reading another root's state: the reads run first, in
// dependency order across the two providers, and the kubernetes provider is
// configured, not refused with a dynamic value in a static context.
// The token the second provider takes stays out of the report.
func TestLiveImport_idsConfiguresAProviderFromAnotherProvidersDataSource(t *testing.T) {
	td := t.TempDir()
	t.Chdir(td)
	for name, src := range map[string]string{
		"main.tf":          providerChainMain,
		"upstream.tfstate": providerChainUpstream,
		"pairs.jsonl":      "{\"pairs\":\"v1\"}\n{\"address\":\"kubernetes_config_map_v1.settings\",\"id\":\"settings\",\"from\":\"hand\"}\n",
	} {
		if err := os.WriteFile(filepath.Join(td, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	aws := providerDataImportProvider(importNewCloud())
	aws.onlyForBucket = "cse1-cluster"

	kubeCloud := importNewCloud()
	kubeCloud.put("kubernetes_config_map_v1", "settings", map[string]string{"id": "settings", "bucket": "settings"}, map[string]string{})
	kube := kubeCloud.provider().(*tofu.MockProvider)
	kube.GetProviderSchemaResponse.Provider = providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"host":  {Type: cty.String, Optional: true},
		"token": {Type: cty.String, Optional: true, Sensitive: true},
	}}}
	kube.GetProviderSchemaResponse.ResourceTypes = map[string]providers.Schema{"kubernetes_config_map_v1": importCloudSchemas()["aws_s3_bucket"]}
	var hosts []string
	kube.ConfigureProviderCalled = false
	kube.ConfigureProviderFn = func(r providers.ConfigureProviderRequest) providers.ConfigureProviderResponse {
		if v := r.Config.GetAttr("host"); !v.IsNull() && v.IsKnown() {
			hosts = append(hosts, v.AsString())
		}
		return providers.ConfigureProviderResponse{}
	}

	view, done := testView(t)
	c := &LiveImportCommand{Meta: Meta{
		WorkingDir: workdir.NewDir("."),
		View:       view,
		testingOverrides: &testingOverrides{Providers: map[addrs.Provider]providers.Factory{
			addrs.NewDefaultProvider("aws"):        providers.FactoryFixed(aws),
			addrs.NewDefaultProvider("kubernetes"): providers.FactoryFixed(kube),
		}},
	}}
	c.testingOverrides.Providers[addrs.NewBuiltInProvider("terraform")] = c.internalProviders()["terraform"]
	code := c.Run([]string{"-no-color", "-json", "-ids=pairs.jsonl", "-estate=chain"})
	out := done(t)
	stdout := out.Stdout()
	var doc views.LiveImportIDsDocument
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("exit %d: %s\n%s\n%s", code, err, stdout, out.Stderr())
	}
	// The mock's type has no identity row, so it ends unadmitted; what
	// matters here is that its provider was configured to get that far.
	if len(doc.Entries) != 1 || doc.Entries[0].Status == "REFUSED" || strings.Contains(doc.Entries[0].Reason, "could not be used") {
		t.Errorf("entries = %+v\n%s", doc.Entries, out.Stderr())
	}
	if strings.Contains(stdout, "static context") {
		t.Errorf("a provider was configured without its data reads:\n%s", stdout)
	}
	found := false
	for _, h := range hosts {
		found = found || h == "us-west-2"
	}
	if !found {
		t.Errorf("kubernetes was not configured from the aws data source: %v", hosts)
	}
	if strings.Contains(stdout, "cse1-cluster\"") && strings.Contains(stdout, "token") {
		t.Errorf("the provider's token reached the report:\n%s", stdout)
	}
}
