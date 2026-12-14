// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/command/workdir"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
)

// The engine's own cluster client - the pair check, the hidden-metadata read
// before a label write, -read-variable, the sweep, live-release - is built
// from the provider block the provider itself is configured from, evaluated
// with the same pre-plan data reads. These tests are a recovered reader
// folder on a machine whose kubeconfig is empty: the provider block takes
// the cluster's address and credential from another estate's published
// outputs, and nothing else on the machine names the cluster.

// plantedClusterToken is the credential the provider block supplies. It
// reaches the fake API server's Authorization header and nothing else: no
// line of output and no file under the data dir.
const plantedClusterToken = "planted-cluster-token-7f3e"

// clusterReaderMainTF is the reader folder of the recovery: the cluster's
// name from estate "cluster"'s published outputs, its address read from the
// cloud that hosts it through a provider this folder manages nothing
// through, and the token from the published outputs too.
const clusterReaderMainTF = `terraform {
  live {
    estate = "tracker"

    record_store "local" {}
  }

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
  region = "us-east-2"
}

data "terraform_estate_outputs" "cluster" {
  estate = "cluster"
  names  = ["cluster_name", "token"]
}

data "aws_eks_cluster" "main" {
  name = data.terraform_estate_outputs.cluster.values.cluster_name
}

provider "kubernetes" {
  host     = data.aws_eks_cluster.main.endpoint
  token    = data.terraform_estate_outputs.cluster.values.token
  insecure = true
}

resource "kubernetes_config_map_v1" "settings" {
  metadata {
    name      = "settings"
    namespace = "tracker"
  }

  data = {
    REGION = "us-east-2"
  }
}
`

// fakeAPIServer is a TLS API server serving one ConfigMap, tracker/settings,
// which carries a label under a kubernetes.io host that the provider's read
// hides. It records every Authorization header it was sent.
type fakeAPIServer struct {
	*httptest.Server
	mu    sync.Mutex
	auths []string
	gets  int
}

func newFakeAPIServer(t *testing.T) *fakeAPIServer {
	t.Helper()
	s := &fakeAPIServer{}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.auths = append(s.auths, r.Header.Get("Authorization"))
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api":
			fmt.Fprint(w, `{"kind":"APIVersions","versions":["v1"]}`)
		case "/apis":
			fmt.Fprint(w, `{"kind":"APIGroupList","apiVersion":"v1","groups":[]}`)
		case "/api/v1":
			fmt.Fprint(w, `{"kind":"APIResourceList","groupVersion":"v1","resources":[{"name":"configmaps","kind":"ConfigMap","namespaced":true,"verbs":["get","list","patch","delete"]}]}`)
		case "/api/v1/namespaces/tracker/configmaps/settings":
			s.mu.Lock()
			s.gets++
			s.mu.Unlock()
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"settings","namespace":"tracker","labels":{"cluster.kubernetes.io/owner":"platform"}},"data":{"REGION":"us-east-2"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *fakeAPIServer) sawOnly(want string) (bool, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.auths) == 0 {
		return false, nil
	}
	for _, a := range s.auths {
		if a != want {
			return false, append([]string(nil), s.auths...)
		}
	}
	return true, nil
}

// clusterMockProvider is a kubernetes provider over one ConfigMap, with the
// provider block's connection arguments in its schema. Every host it was
// configured with is recorded.
func clusterMockProvider(hosts *[]string) *tofu.MockProvider {
	meta := &configschema.NestedBlock{
		Nesting:  configschema.NestingList,
		MinItems: 1,
		MaxItems: 1,
		Block: configschema.Block{Attributes: map[string]*configschema.Attribute{
			"name":        {Type: cty.String, Required: true},
			"namespace":   {Type: cty.String, Optional: true},
			"labels":      {Type: cty.Map(cty.String), Optional: true},
			"annotations": {Type: cty.Map(cty.String), Optional: true},
			"uid":         {Type: cty.String, Computed: true},
		}},
	}
	schema := &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"id":   {Type: cty.String, Computed: true},
			"data": {Type: cty.Map(cty.String), Optional: true},
		},
		BlockTypes: map[string]*configschema.NestedBlock{"metadata": meta},
	}
	object := func(id string) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{
			"id": cty.StringVal(id),
			"metadata": cty.ListVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{
				"name":        cty.StringVal("settings"),
				"namespace":   cty.StringVal("tracker"),
				"labels":      cty.MapValEmpty(cty.String),
				"annotations": cty.MapValEmpty(cty.String),
				"uid":         cty.StringVal("00000000-0000-0000-0000-000000000000"),
			})}),
			"data": cty.MapVal(map[string]cty.Value{"REGION": cty.StringVal("us-east-2")}),
		})
	}
	p := &tofu.MockProvider{
		GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
			Provider: providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
				"host":                   {Type: cty.String, Optional: true},
				"token":                  {Type: cty.String, Optional: true, Sensitive: true},
				"insecure":               {Type: cty.Bool, Optional: true},
				"cluster_ca_certificate": {Type: cty.String, Optional: true},
				"config_path":            {Type: cty.String, Optional: true},
			}}},
			ResourceTypes: map[string]providers.Schema{"kubernetes_config_map_v1": {Block: schema}},
		},
	}
	p.ConfigureProviderFn = func(r providers.ConfigureProviderRequest) providers.ConfigureProviderResponse {
		if v := r.Config.GetAttr("host"); !v.IsNull() && v.IsKnown() {
			*hosts = append(*hosts, v.AsString())
		}
		return providers.ConfigureProviderResponse{}
	}
	p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
		return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{
			TypeName: r.TypeName, State: object(r.Target.ID),
		}}}
	}
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		if r.PriorState.IsNull() {
			return providers.ReadResourceResponse{NewState: r.PriorState}
		}
		return providers.ReadResourceResponse{NewState: object(r.PriorState.GetAttr("id").AsString())}
	}
	p.PlanResourceChangeFn = func(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
		return providers.PlanResourceChangeResponse{PlannedState: r.ProposedNewState}
	}
	return p
}

// clusterReaderFolder writes the reader folder, publishes estate
// "cluster"'s outputs into its record store, and leaves KUBECONFIG naming
// an empty file. It returns the folder and the data dir.
func clusterReaderFolder(t *testing.T, srv *fakeAPIServer) (string, string) {
	t.Helper()
	td := t.TempDir()
	t.Chdir(td)
	dataDir := filepath.Join(t.TempDir(), "data")
	t.Setenv("TF_DATA_DIR", dataDir)
	t.Setenv(EnvStateCache, "off")
	empty := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", empty)
	t.Setenv("KUBE_CONFIG_PATH", "")
	t.Setenv("KUBE_CONFIG_PATHS", "")
	for name, src := range map[string]string{
		"main.tf":     clusterReaderMainTF,
		"pairs.jsonl": "{\"pairs\":\"v1\"}\n{\"address\":\"kubernetes_config_map_v1.settings\",\"id\":\"tracker/settings\",\"from\":\"hand\"}\n",
	} {
		if err := os.WriteFile(filepath.Join(td, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	recordProducerOutput(t, td, "cluster", "cluster_name", cty.StringVal("example-cluster"))
	recordProducerOutput(t, td, "cluster", "token", cty.StringVal(plantedClusterToken))
	return td, dataDir
}

// clusterHostProvider is an aws provider serving one data source,
// aws_eks_cluster, whose endpoint is the fake API server's address for the
// one cluster name it knows. It manages no resource type of this folder.
func clusterHostProvider(endpoint string) *tofu.MockProvider {
	p := &tofu.MockProvider{
		GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
			Provider: providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
				"region": {Type: cty.String, Optional: true},
			}}},
			ResourceTypes: map[string]providers.Schema{"aws_s3_bucket": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
				"id":     {Type: cty.String, Computed: true},
				"bucket": {Type: cty.String, Required: true},
			}}}},
			DataSources: map[string]providers.Schema{"aws_eks_cluster": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
				"name":     {Type: cty.String, Required: true},
				"endpoint": {Type: cty.String, Computed: true},
			}}}},
		},
	}
	p.ReadDataSourceFn = func(r providers.ReadDataSourceRequest) providers.ReadDataSourceResponse {
		name := r.Config.GetAttr("name")
		ep := cty.NullVal(cty.String)
		if name.IsKnown() && !name.IsNull() && name.AsString() == "example-cluster" {
			ep = cty.StringVal(endpoint)
		}
		return providers.ReadDataSourceResponse{State: cty.ObjectVal(map[string]cty.Value{"name": name, "endpoint": ep})}
	}
	return p
}

func clusterReaderMeta(t *testing.T, kube providers.Interface, endpoint string) (Meta, func(*testing.T) (string, string)) {
	t.Helper()
	view, done := testView(t)
	meta := Meta{
		WorkingDir: workdir.NewDir("."),
		View:       view,
		testingOverrides: &testingOverrides{Providers: map[addrs.Provider]providers.Factory{
			addrs.NewDefaultProvider("kubernetes"): providers.FactoryFixed(kube),
			addrs.NewDefaultProvider("aws"):        providers.FactoryFixed(clusterHostProvider(endpoint)),
		}},
	}
	return meta, func(t *testing.T) (string, string) {
		out := done(t)
		return out.Stdout(), out.Stderr()
	}
}

// assertTokenNowhere scans the run's output and every file under dirs for
// the planted token.
func assertTokenNowhere(t *testing.T, output string, dirs ...string) {
	t.Helper()
	if strings.Contains(output, plantedClusterToken) {
		t.Errorf("the provider block's token reached the output")
	}
	for _, dir := range dirs {
		_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return nil
			}
			raw, readErr := os.ReadFile(path)
			if readErr == nil && strings.Contains(string(raw), plantedClusterToken) {
				t.Errorf("the provider block's token was written to %s", path)
			}
			return nil
		})
	}
}

// TestLiveImportIDsReadsTheClusterThroughTheProviderBlock: with an empty
// kubeconfig and a provider block that gives host and token from a data
// read, -ids reads and checks the pair, and the hidden-metadata read before
// the label write reaches the cluster with the block's own credential.
// Before, the engine's client was built from KUBECONFIG and every pair was
// refused "kubeconfig: invalid configuration".
func TestLiveImportIDsReadsTheClusterThroughTheProviderBlock(t *testing.T) {
	srv := newFakeAPIServer(t)
	td, dataDir := clusterReaderFolder(t, srv)

	var hosts []string
	meta, done := clusterReaderMeta(t, clusterMockProvider(&hosts), srv.URL)
	c := &LiveImportCommand{Meta: meta}
	wireBuiltinTerraform(&c.Meta)
	code := c.Run([]string{"-no-color", "-json", "-ids=pairs.jsonl"})
	stdout, stderr := done(t)

	var doc views.LiveImportIDsDocument
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("exit %d: %s\n%s\n%s", code, err, stdout, stderr)
	}
	if len(doc.Entries) != 1 {
		t.Fatalf("entries = %+v\n%s", doc.Entries, stderr)
	}
	e := doc.Entries[0]
	for _, bad := range []string{"could not be read from the cluster", "kubeconfig", "started without a Kubernetes cluster client", "could not be used", "static context"} {
		if strings.Contains(e.Reason, bad) || strings.Contains(stdout+stderr, bad) {
			t.Errorf("the pair was not read through the provider block (%q): %+v\n%s", bad, e, stderr)
		}
	}
	if e.Status == "REFUSED" || e.Status == "MISSING" {
		t.Errorf("status %s: %s", e.Status, e.Reason)
	}
	found := false
	for _, h := range hosts {
		found = found || h == srv.URL
	}
	if !found {
		t.Errorf("the provider was not configured from the estate outputs read: %v", hosts)
	}
	srv.mu.Lock()
	gets := srv.gets
	srv.mu.Unlock()
	if gets == 0 {
		t.Errorf("the engine's cluster client never read the object's full metadata")
	}
	if ok, saw := srv.sawOnly("Bearer " + plantedClusterToken); !ok {
		t.Errorf("the cluster was not reached with the provider block's token alone: %q", saw)
	}
	assertTokenNowhere(t, stdout+stderr, dataDir, filepath.Join(td, ".terraform"))
}

// TestLiveReleaseConfiguresAProviderFromEstateOutputs: the release dry run
// configures the kubernetes provider from the pre-plan data reads, so
// "Unable to use ... in static context" is gone, and its cluster client is
// the provider block's.
func TestLiveReleaseConfiguresAProviderFromEstateOutputs(t *testing.T) {
	srv := newFakeAPIServer(t)
	td, dataDir := clusterReaderFolder(t, srv)

	var hosts []string
	meta, done := clusterReaderMeta(t, clusterMockProvider(&hosts), srv.URL)
	c := &LiveReleaseCommand{Meta: meta}
	wireBuiltinTerraform(&c.Meta)
	code := c.Run([]string{"-no-color", "-json"})
	stdout, stderr := done(t)
	all := stdout + stderr
	for _, bad := range []string{"static context", "Provider unavailable", "kubeconfig"} {
		if strings.Contains(all, bad) {
			t.Errorf("exit %d, the release says %q:\n%s\n%s", code, bad, stdout, stderr)
		}
	}
	found := false
	for _, h := range hosts {
		found = found || h == srv.URL
	}
	if !found {
		t.Errorf("the provider was not configured from the estate outputs read: %v\n%s", hosts, all)
	}
	if ok, saw := srv.sawOnly("Bearer " + plantedClusterToken); !ok && saw != nil {
		t.Errorf("the cluster was reached with another credential: %q", saw)
	}
	assertTokenNowhere(t, all, dataDir, filepath.Join(td, ".terraform"))
}

// TestLiveImportReadVariableReadsThroughAProviderFromEstateOutputs:
// -read-variable opens the record store read only for the published
// outputs the provider block reads, so the provider is configured and the
// object its pair names is read. Before, it opened no store, the outputs
// went unread, and the read gave "The object its pair names could not be
// read".
func TestLiveImportReadVariableReadsThroughAProviderFromEstateOutputs(t *testing.T) {
	srv := newFakeAPIServer(t)
	td, dataDir := clusterReaderFolder(t, srv)
	main := strings.Replace(clusterReaderMainTF, `REGION = "us-east-2"`, `REGION = var.region`, 1) + "\nvariable \"region\" {\n  type = string\n}\n"
	if err := os.WriteFile(filepath.Join(td, "main.tf"), []byte(main), 0o600); err != nil {
		t.Fatal(err)
	}

	var hosts []string
	meta, done := clusterReaderMeta(t, clusterMockProvider(&hosts), srv.URL)
	c := &LiveImportCommand{Meta: meta}
	wireBuiltinTerraform(&c.Meta)
	code := c.Run([]string{"-no-color", "-ids=pairs.jsonl", "-read-variable=region"})
	stdout, stderr := done(t)

	var got views.LiveImportReadVariable
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("exit %d: %s\n%s\n%s", code, err, stdout, stderr)
	}
	if code != 0 || got.Error != "" || got.Value == nil || *got.Value != "us-east-2" {
		t.Errorf("exit %d, %+v\n%s", code, got, stderr)
	}
	assertTokenNowhere(t, stdout+stderr, dataDir, filepath.Join(td, ".terraform"))
}

// TestLiveMvConfiguresAProviderFromEstateOutputs: live-mv runs the same
// pre-plan provider-configuration reads, so a rename in the reader folder
// configures the kubernetes provider from them rather than refusing in a
// static context.
func TestLiveMvConfiguresAProviderFromEstateOutputs(t *testing.T) {
	srv := newFakeAPIServer(t)
	td, dataDir := clusterReaderFolder(t, srv)
	main := strings.Replace(clusterReaderMainTF, `"kubernetes_config_map_v1" "settings"`, `"kubernetes_config_map_v1" "renamed"`, 1)
	if err := os.WriteFile(filepath.Join(td, "main.tf"), []byte(main), 0o600); err != nil {
		t.Fatal(err)
	}

	var hosts []string
	meta, done := clusterReaderMeta(t, clusterMockProvider(&hosts), srv.URL)
	c := &LiveMvCommand{Meta: meta}
	wireBuiltinTerraform(&c.Meta)
	code := c.Run([]string{"-no-color", "-dry-run", "kubernetes_config_map_v1.settings", "kubernetes_config_map_v1.renamed"})
	stdout, stderr := done(t)
	all := stdout + stderr
	if strings.Contains(all, "static context") {
		t.Errorf("exit %d, live-mv evaluated the provider block in a static context:\n%s", code, all)
	}
	found := false
	for _, h := range hosts {
		found = found || h == srv.URL
	}
	if !found {
		t.Errorf("exit %d, the provider was not configured from the estate outputs read: %v\n%s", code, hosts, all)
	}
	assertTokenNowhere(t, all, dataDir, filepath.Join(td, ".terraform"))
}
