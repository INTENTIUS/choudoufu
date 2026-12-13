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
	"github.com/intentius/choudoufu/pkg/adoption"
)

// One folder deployed twice (stage and prod) with different variables. The
// role ARN names the account, so pairing makes no caller-identity read.
const deploymentsAccount = "123456789012"

const deploymentsMain = `
terraform {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }
}

provider "aws" {
  region = "us-east-1"
  assume_role {
    role_arn = "arn:aws:iam::123456789012:role/read"
  }
}

variable "env" {
  type = string
}

resource "aws_s3_bucket" "data" {
  bucket = "app-${var.env}-data"
}
`

// deploymentsRoot writes the root, two var files and an index store
// listing both deployments' buckets, and changes into the root. It returns
// the store's directory.
func deploymentsRoot(t *testing.T, cloudBlock string) string {
	t.Helper()
	td := t.TempDir()
	root := filepath.Join(td, "app")
	store := filepath.Join(td, "store")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"main.tf":      deploymentsMain + cloudBlock,
		"stage.tfvars": "env = \"stage\"\n",
		"prod.tfvars":  "env = \"prod\"\n",
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	east := "us-east-1"
	var nodes []adoption.Node
	for _, env := range []string{"stage", "prod"} {
		name := "app-" + env + "-data"
		nodes = append(nodes, adoption.Node{
			ID: "aws/" + deploymentsAccount + "/" + east + "/AWS::S3::Bucket/" + name, Kind: "AWS::S3::Bucket", Lexicon: "aws",
			ListedType: "AWS::S3::Bucket", Location: east, NativeID: name, Attrs: map[string]any{"BucketName": name},
		})
	}
	scope := map[string]any{"kind": "cloud", "substrate": "aws", "scopeId": deploymentsAccount, "locations": []any{east}, "types": "*"}
	data, key, name, err := adoption.EncodeIndexVersion(scope, adoption.Source{Kind: "cloud", Name: "behold-lister"}, "2026-12-12T10:00:00Z",
		[]adoption.CoverageEntry{{ListedType: "AWS::S3::Bucket", Location: east, Verdict: "listed"}}, nodes)
	if err != nil {
		t.Fatal(err)
	}
	path := adoption.VersionPath(store, adoption.IndexRef{ScopeKey: key, Version: name})
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	return store
}

func deploymentsCloud() *importCloud {
	cloud := importNewCloud()
	for _, env := range []string{"stage", "prod"} {
		name := "app-" + env + "-data"
		cloud.put("aws_s3_bucket", name, map[string]string{"id": name, "bucket": name}, map[string]string{})
	}
	return cloud
}

// deploymentsProvider is the cloud's provider with the assume_role block
// the root's provider configuration sets.
func deploymentsProvider(cloud *importCloud) providers.Interface {
	p := cloud.provider().(*tofu.MockProvider)
	p.GetProviderSchemaResponse.Provider.Block.BlockTypes = map[string]*configschema.NestedBlock{
		"assume_role": {Nesting: configschema.NestingList, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{
			"role_arn": {Type: cty.String, Optional: true},
		}}},
	}
	return p
}

func runDeploymentsCommand(t *testing.T, cloud *importCloud, args ...string) (int, string, string) {
	t.Helper()
	view, done := testView(t)
	c := &LiveImportCommand{Meta: Meta{
		WorkingDir: workdir.NewDir("."),
		View:       view,
		testingOverrides: &testingOverrides{Providers: map[addrs.Provider]providers.Factory{
			addrs.NewDefaultProvider("aws"): providers.FactoryFixed(deploymentsProvider(cloud)),
		}},
	}}
	code := c.Run(append([]string{"-no-color"}, args...))
	out := done(t)
	return code, out.Stdout(), out.Stderr()
}

// Each deployment runs the whole read path from the same folder with its
// own var file, file names and estate label: -pair-out, the -ids dry run and
// -imports-out. Each pairs its own bucket, the bar holds for each, and no
// file of one is read or written by the other.
func TestLiveImport_twoDeploymentsFromOneFolder(t *testing.T) {
	store := deploymentsRoot(t, "")
	cloud := deploymentsCloud()

	for _, env := range []string{"stage", "prod"} {
		varFile := "-var-file=" + env + ".tfvars"
		estate := "-estate=app-" + env
		pairs := "pairs." + env + ".jsonl"
		imports := "imports." + env + ".tf"
		other := map[string]string{"stage": "prod", "prod": "stage"}[env]

		code, stdout, stderr := runDeploymentsCommand(t, cloud, "-json", "-pair-out="+pairs, "-index-store="+store, varFile, estate)
		if code != 0 {
			t.Fatalf("%s -pair-out: exit %d\n%s\n%s", env, code, stdout, stderr)
		}
		assertOneJSONDocument(t, stdout)
		got, err := os.ReadFile(pairs)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), `"id":"app-`+env+`-data"`) || strings.Contains(string(got), "app-"+other+"-data") {
			t.Errorf("%s: %s does not pair its own bucket alone:\n%s", env, pairs, got)
		}
		if _, err := os.Stat(pairs + ".report.json"); err != nil {
			t.Errorf("%s: no report beside %s: %v", env, pairs, err)
		}

		code, stdout, stderr = runDeploymentsCommand(t, cloud, "-json", "-ids="+pairs, varFile, estate)
		if code != 0 {
			t.Fatalf("%s -ids: exit %d\n%s\n%s", env, code, stdout, stderr)
		}
		var doc views.LiveImportIDsDocument
		if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
			t.Fatalf("%s -ids: %s\n%s", env, err, stdout)
		}
		if !doc.BarHolds || doc.Estate != "app-"+env || len(doc.Entries) != 1 || doc.Entries[0].ID != "app-"+env+"-data" {
			t.Errorf("%s -ids: bar %v (%s), estate %q, entries %+v", env, doc.BarHolds, doc.BarReason, doc.Estate, doc.Entries)
		}

		code, stdout, stderr = runDeploymentsCommand(t, cloud, "-ids="+pairs, "-imports-out="+imports, varFile, estate)
		if code != 0 || !strings.Contains(stdout, "The plan has no create, destroy or replace.") {
			t.Fatalf("%s -imports-out: exit %d\n%s\n%s", env, code, stdout, stderr)
		}
		blocks, err := os.ReadFile(imports)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(blocks), `id = "app-`+env+`-data"`) || !strings.Contains(string(blocks), "from "+pairs) {
			t.Errorf("%s: %s:\n%s", env, imports, blocks)
		}

		// Stage's import file stays in the root through prod's runs: the
		// bar's plan leaves out blocks -imports-out wrote, so it is not
		// read as prod's. With both files there, the root no longer loads
		// (TestLiveImport_twoImportFilesInTheRootDoNotLoad).
	}
	if len(cloud.applied) != 0 {
		t.Errorf("the read path wrote %v", cloud.applied)
	}
	if _, err := os.Stat(".terraform"); !os.IsNotExist(err) {
		t.Errorf("the read path made .terraform: %v", err)
	}
}

// Two deployments' import files in the root at once is a configuration
// with two import blocks for one address, which stock OpenTofu refuses to
// load, and so does every live-import run there.
func TestLiveImport_twoImportFilesInTheRootDoNotLoad(t *testing.T) {
	deploymentsRoot(t, "")
	for _, env := range []string{"stage", "prod"} {
		src := "# Written by choudoufu live-import -imports-out from pairs." + env + ".jsonl.\n\nimport {\n  to = aws_s3_bucket.data\n  id = \"app-" + env + "-data\"\n}\n"
		if err := os.WriteFile("imports."+env+".tf", []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile("pairs.jsonl", []byte("{\"pairs\":\"v1\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runDeploymentsCommand(t, deploymentsCloud(), "-ids=pairs.jsonl", "-var-file=prod.tfvars")
	if code == 0 || !strings.Contains(stderr, "Duplicate import configuration") {
		t.Errorf("exit %d\n%s", code, stderr)
	}
}

// A cloud block with workspaces by tags or by prefix: the read path never
// configures it, and the estate label is the root's path either way, so each
// deployment names its own with -estate.
func TestLiveImport_cloudBlockWorkspacesTagsOrPrefix(t *testing.T) {
	for name, ws := range map[string]string{
		"tags":   `tags = ["app"]`,
		"prefix": `prefix = "app-"`,
	} {
		t.Run(name, func(t *testing.T) {
			block := "\nterraform {\n  cloud {\n    hostname     = \"platform.invalid\"\n    organization = \"acme\"\n    workspaces {\n      " + ws + "\n    }\n  }\n}\n"
			store := deploymentsRoot(t, block)
			cloud := deploymentsCloud()
			code, stdout, stderr := runDeploymentsCommand(t, cloud, "-pair-out=pairs.prod.jsonl", "-index-store="+store, "-var-file=prod.tfvars")
			if code != 0 {
				t.Fatalf("-pair-out: exit %d\n%s\n%s", code, stdout, stderr)
			}
			code, stdout, stderr = runDeploymentsCommand(t, cloud, "-json", "-ids=pairs.prod.jsonl", "-var-file=prod.tfvars")
			if code != 0 {
				t.Fatalf("-ids: exit %d\n%s\n%s", code, stdout, stderr)
			}
			var doc views.LiveImportIDsDocument
			if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
				t.Fatalf("%s\n%s", err, stdout)
			}
			if !doc.BarHolds || doc.Estate != "app" {
				t.Errorf("bar %v (%s), estate %q; want the bar holding under the path's label \"app\"", doc.BarHolds, doc.BarReason, doc.Estate)
			}
			if strings.Contains(stdout+stderr, "platform.invalid") {
				t.Errorf("the run reached for the cloud block's host:\n%s\n%s", stdout, stderr)
			}
		})
	}
}

// Another deployment's import blocks in the root do not stand in for a pair:
// with prod's pairs file naming nothing, prod's bar does not hold although
// stage's file imports stage's bucket at the same address.
func TestLiveImport_anotherDeploymentsImportFileIsNotAPair(t *testing.T) {
	deploymentsRoot(t, "")
	src := "# Written by choudoufu live-import -imports-out from pairs.stage.jsonl.\n\nimport {\n  to = aws_s3_bucket.data\n  id = \"app-stage-data\"\n}\n"
	if err := os.WriteFile("imports.stage.tf", []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("pairs.prod.jsonl", []byte("{\"pairs\":\"v1\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runDeploymentsCommand(t, deploymentsCloud(), "-json", "-ids=pairs.prod.jsonl", "-var-file=prod.tfvars", "-estate=app-prod")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
	var doc views.LiveImportIDsDocument
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("%s\n%s", err, stdout)
	}
	if doc.BarHolds {
		t.Errorf("the bar holds on another deployment's import block: plan %+v", doc.Plan)
	}
}

// -pair-out with -imports-out pairs, writes the pairs file and its report,
// then does what -ids=<that file> -imports-out does, in one process. The
// JSON document is the pairing report with the -ids report under
// imports_out.
func TestLiveImport_pairOutWithImportsOut(t *testing.T) {
	store := deploymentsRoot(t, "")
	cloud := deploymentsCloud()

	code, stdout, stderr := runDeploymentsCommand(t, cloud, "-json", "-pair-out=pairs.jsonl", "-imports-out=imports.tf", "-index-store="+store, "-var-file=prod.tfvars")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
	assertOneJSONDocument(t, stdout)
	var rep views.LiveImportPairingReport
	if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
		t.Fatalf("%s\n%s", err, stdout)
	}
	if rep.Pairing != "v1" || len(rep.Paired) != 1 || rep.ImportsOut == nil {
		t.Fatalf("report = %+v", rep)
	}
	ids := rep.ImportsOut
	if !ids.BarHolds || ids.PairsFile != "pairs.jsonl" || ids.Imports == nil || ids.Imports.File != "imports.tf" || ids.Imports.Blocks != 1 || len(ids.Entries) != 1 {
		t.Errorf("imports_out = %+v (imports %+v)", ids, ids.Imports)
	}
	blocks, err := os.ReadFile("imports.tf")
	if err != nil || !strings.Contains(string(blocks), `id = "app-prod-data"`) {
		t.Errorf("imports.tf: %v\n%s", err, blocks)
	}
	saved, err := os.ReadFile("pairs.jsonl.report.json")
	if err != nil || strings.Contains(string(saved), "imports_out") {
		t.Errorf("the report file beside the pairs file: %v\n%s", err, saved)
	}
	if len(cloud.applied) != 0 {
		t.Errorf("the run wrote %v", cloud.applied)
	}

	// The text report prints both, and the -imports-out refusal comes
	// before anything is read or written.
	code, stdout, stderr = runDeploymentsCommand(t, cloud, "-pair-out=pairs.jsonl", "-imports-out=imports.tf", "-index-store="+store, "-var-file=prod.tfvars")
	if code != 0 || !strings.Contains(stdout, "Wrote 1 import block(s) to imports.tf") {
		t.Errorf("text: exit %d\n%s\n%s", code, stdout, stderr)
	}
	if err := os.WriteFile("mine.tf", []byte("# mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("pairs2.jsonl", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = runDeploymentsCommand(t, cloud, "-pair-out=pairs2.jsonl", "-imports-out=mine.tf", "-index-store="+store, "-var-file=prod.tfvars")
	if got, _ := os.ReadFile("pairs2.jsonl"); code == 0 || !strings.Contains(stderr, "was not written by live-import") || len(got) != 0 {
		t.Errorf("refusal: exit %d, pairs2.jsonl %q\n%s", code, got, stderr)
	}
}

// Pairing configures each provider as -imports-out does. Here the
// provider block of the paired bucket takes an argument from a data
// source, as a kubernetes provider reads a terraform_remote_state: the
// read that confirms the pair configures it from the provider-configuration
// data reads, where before it failed with a dynamic value in a static
// context and the pair was dropped.
func TestLiveImport_pairOutConfiguresAProviderFromADataSource(t *testing.T) {
	store := deploymentsRoot(t, `
provider "aws" {
  alias  = "reader"
  region = "us-east-1"
  assume_role {
    role_arn = "arn:aws:iam::123456789012:role/read"
  }
}

data "aws_s3_bucket" "config" {
  provider = aws.reader
  bucket   = "app-config"
}
`)
	src, err := os.ReadFile("main.tf")
	if err != nil {
		t.Fatal(err)
	}
	withEndpoint := strings.Replace(string(src), "  region = \"us-east-1\"\n  assume_role", "  region   = \"us-east-1\"\n  endpoint = data.aws_s3_bucket.config.region\n  assume_role", 1)
	if withEndpoint == string(src) {
		t.Fatal("the fixture's provider block moved")
	}
	if err := os.WriteFile("main.tf", []byte(withEndpoint), 0o644); err != nil {
		t.Fatal(err)
	}

	cloud := deploymentsCloud()
	p := deploymentsProvider(cloud).(*tofu.MockProvider)
	p.GetProviderSchemaResponse.Provider.Block.Attributes["endpoint"] = &configschema.Attribute{Type: cty.String, Optional: true}
	p.GetProviderSchemaResponse.DataSources = map[string]providers.Schema{
		"aws_s3_bucket": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":     {Type: cty.String, Computed: true},
			"bucket": {Type: cty.String, Required: true},
			"region": {Type: cty.String, Computed: true},
		}}},
	}
	p.ReadDataSourceFn = func(r providers.ReadDataSourceRequest) providers.ReadDataSourceResponse {
		b := r.Config.GetAttr("bucket")
		return providers.ReadDataSourceResponse{State: cty.ObjectVal(map[string]cty.Value{"id": b, "bucket": b, "region": cty.StringVal("us-west-2")})}
	}
	var endpoints []string
	p.ConfigureProviderFn = func(r providers.ConfigureProviderRequest) providers.ConfigureProviderResponse {
		if v := r.Config.GetAttr("endpoint"); !v.IsNull() && v.IsKnown() {
			endpoints = append(endpoints, v.AsString())
		}
		return providers.ConfigureProviderResponse{}
	}

	view, done := testView(t)
	c := &LiveImportCommand{Meta: Meta{
		WorkingDir:       workdir.NewDir("."),
		View:             view,
		testingOverrides: &testingOverrides{Providers: map[addrs.Provider]providers.Factory{addrs.NewDefaultProvider("aws"): providers.FactoryFixed(p)}},
	}}
	code := c.Run([]string{"-no-color", "-json", "-pair-out=pairs.jsonl", "-index-store=" + store, "-var-file=prod.tfvars"})
	out := done(t)
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out.Stdout(), out.Stderr())
	}
	var rep views.LiveImportPairingReport
	if err := json.Unmarshal([]byte(out.Stdout()), &rep); err != nil {
		t.Fatalf("%s\n%s", err, out.Stdout())
	}
	if len(rep.Paired) != 1 || rep.Paired[0].ID != "app-prod-data" {
		t.Errorf("paired = %+v; unpaired %+v", rep.Paired, rep.Unpaired)
	}
	if strings.Contains(out.Stdout(), "static context") {
		t.Errorf("the provider was configured without its data read:\n%s", out.Stdout())
	}
	found := false
	for _, e := range endpoints {
		found = found || e == "us-west-2"
	}
	if !found {
		t.Errorf("no configuration took the data source's value: %v", endpoints)
	}
}
