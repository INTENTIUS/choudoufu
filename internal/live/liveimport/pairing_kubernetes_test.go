// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// Pairing over a listing of a Kubernetes cluster. The listing is a kind
// cluster running the small cold-start estate (testdata/pairing-kubernetes:
// the qfl-tracker namespace's sixteen objects as chant's lister wrote them,
// and the cluster-scoped Namespace from the whole-cluster listing), and the
// configuration is that estate's own code. Seven of the sixteen are not the
// code's: a ReplicaSet, two Pods and an EndpointSlice its controllers made
// (owner references), the Endpoints object (no owner reference), and the
// default ServiceAccount and kube-root-ca.crt ConfigMap. Five of the seven
// carry the estate's labels, copied from a template or a Service.

const kubeCluster = "qfl-coldstart"

const kubeNamespace = "qfl-tracker"

// kubeListing is the fixture listing as one index version.
func kubeListing(t *testing.T, scopeID string) (*adoption.IndexVersion, []byte, string, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "pairing-kubernetes", "listing.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Scope      map[string]any           `json:"scope"`
		Source     adoption.Source          `json:"source"`
		ObservedAt string                   `json:"observedAt"`
		Coverage   []adoption.CoverageEntry `json:"coverage"`
		Nodes      []adoption.Node          `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if scopeID != "" {
		f.Scope["scopeId"] = scopeID
	}
	data, key, name, err := adoption.EncodeIndexVersion(f.Scope, f.Source, f.ObservedAt, f.Coverage, f.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	v, err := adoption.ParseIndexVersion(data)
	if err != nil {
		t.Fatalf("the fixture version does not parse: %s", err)
	}
	return v, data, key, name
}

// kubeConfig is the estate's code, with extra files beside it.
func kubeConfig(t *testing.T, extra map[string]string) *configs.Config {
	t.Helper()
	files := map[string]string{}
	for _, name := range []string{"main.tf", "variables.tf", "providers.tf"} {
		src, err := os.ReadFile(filepath.Join("testdata", "pairing-kubernetes", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(src)
	}
	for name, src := range extra {
		files[name] = src
	}
	return loadIDsConfigVars(t, files, map[string]cty.Value{"partner_token": cty.StringVal("not-the-token")})
}

// kubeObjectMetaSchema is hashicorp/kubernetes's object-metadata shape,
// namespaced or not, as identity's object-metadata rule reads it.
func kubeObjectMetaSchema(namespaced bool) providers.Schema {
	attrs := map[string]*configschema.Attribute{
		"name":             {Type: cty.String, Optional: true, Computed: true},
		"generation":       {Type: cty.Number, Computed: true},
		"labels":           {Type: cty.Map(cty.String), Optional: true},
		"annotations":      {Type: cty.Map(cty.String), Optional: true},
		"generate_name":    {Type: cty.String, Optional: true},
		"resource_version": {Type: cty.String, Computed: true},
		"uid":              {Type: cty.String, Computed: true},
	}
	if namespaced {
		attrs["namespace"] = &configschema.Attribute{Type: cty.String, Optional: true}
	}
	return providers.Schema{Block: &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"id": {Type: cty.String, Optional: true, Computed: true},
		},
		BlockTypes: map[string]*configschema.NestedBlock{
			"metadata": {Block: configschema.Block{Attributes: attrs}, Nesting: configschema.NestingList, MinItems: 1, MaxItems: 1},
		},
	}}
}

// kubeManifestSchema is kubernetes_manifest's shape.
func kubeManifestSchema() providers.Schema {
	return providers.Schema{Block: &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"manifest":        {Type: cty.DynamicPseudoType, Required: true},
			"object":          {Type: cty.DynamicPseudoType, Optional: true, Computed: true},
			"computed_fields": {Type: cty.List(cty.String), Optional: true},
		},
	}}
}

func kubeSchemas() map[string]providers.Schema {
	out := map[string]providers.Schema{
		"kubernetes_namespace_v1": kubeObjectMetaSchema(false),
		"kubernetes_manifest":     kubeManifestSchema(),
	}
	for _, ty := range []string{
		"kubernetes_service_account_v1", "kubernetes_config_map_v1", "kubernetes_secret_v1",
		"kubernetes_deployment_v1", "kubernetes_service_v1", "kubernetes_ingress_v1",
		"kubernetes_role_v1", "kubernetes_role_binding_v1", "kubernetes_network_policy_v1",
	} {
		out[ty] = kubeObjectMetaSchema(true)
	}
	return out
}

func kubeProviders(addr addrs.AbsProviderConfig) PairingProvider {
	return PairingProvider{Addr: addr, Name: addr.Provider.Type, File: "providers.tf", Line: 10, Account: kubeCluster}
}

func runKubePairing(t *testing.T, cfg *configs.Config, rootCluster string) (*PairingResult, error) {
	t.Helper()
	v, _, key, name := kubeListing(t, "")
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config:      cfg,
		Estate:      testEstate,
		Index:       v,
		IndexScope:  key,
		IndexName:   name,
		IndexStore:  "/store",
		RootAccount: rootCluster,
		Providers:   kubeProviders,
		Schemas:     kubeSchemas(),
		PairsPath:   "pairs.jsonl",
	})
	if diags.HasErrors() {
		return nil, diags.Err()
	}
	return res, nil
}

func kubeNodeID(listedType, location, native string) string {
	return "kubernetes/" + kubeCluster + "/" + location + "/" + strings.ReplaceAll(listedType, "/", "%2F") + "/" + native
}

// The estate's ten blocks pair with the ten objects the answer key's state
// holds, on kind, namespace and name, with the import ids the provider
// takes; nothing else in the listing is paired.
func TestPairingKubernetes_pairsTheEstateFromAClusterListing(t *testing.T) {
	res, err := runKubePairing(t, kubeConfig(t, nil), kubeCluster)
	if err != nil {
		t.Fatalf("PairDeclared: %s", err)
	}
	rep := res.Report
	ns := kubeNamespace + "/"
	// The answer key: the ids the estate's own tfstate records.
	want := map[string]struct{ id, listed, location string }{
		"kubernetes_namespace_v1.tracker":    {kubeNamespace, "v1/Namespace", "cluster"},
		"kubernetes_service_account_v1.api":  {ns + "tracker-api", "v1/ServiceAccount", kubeNamespace},
		"kubernetes_config_map_v1.settings":  {ns + "tracker-settings", "v1/ConfigMap", kubeNamespace},
		"kubernetes_secret_v1.partner_token": {ns + "partner-token", "v1/Secret", kubeNamespace},
		"kubernetes_deployment_v1.api":       {ns + "tracker-api", "apps/v1/Deployment", kubeNamespace},
		"kubernetes_service_v1.api":          {ns + "tracker-api", "v1/Service", kubeNamespace},
		"kubernetes_ingress_v1.api":          {ns + "tracker-api", "networking.k8s.io/v1/Ingress", kubeNamespace},
		"kubernetes_role_v1.read_settings":   {ns + "read-settings", "rbac.authorization.k8s.io/v1/Role", kubeNamespace},
		"kubernetes_role_binding_v1.api":     {ns + "tracker-api", "rbac.authorization.k8s.io/v1/RoleBinding", kubeNamespace},
		"kubernetes_network_policy_v1.api":   {ns + "tracker-api-ingress", "networking.k8s.io/v1/NetworkPolicy", kubeNamespace},
	}
	paired := pairedOf(rep)
	for address, w := range want {
		got, ok := paired[address]
		if !ok {
			t.Errorf("%s is not paired; report:\n%s", address, reportText(t, rep))
			continue
		}
		node := kubeNodeID(w.listed, w.location, w.id)
		if got.ID != w.id || got.Node != node || got.ListedType != w.listed {
			t.Errorf("%s paired with %s (%s, %s), want %s (%s, %s)", address, got.ID, got.Node, got.ListedType, w.id, node, w.listed)
		}
		line := string(pairLine(Pair{Address: address, ID: w.id, From: PairFromIndex + ":" + node}))
		if !bytes.Contains(res.File, []byte(line+"\n")) {
			t.Errorf("the pairs file has no line %s:\n%s", line, res.File)
		}
	}
	if len(rep.Paired) != len(want) {
		t.Errorf("paired %d, want exactly the estate's %d:\n%s", len(rep.Paired), len(want), reportText(t, rep))
	}
	if rep.Counts.Declared != len(want) || rep.Counts.Ambiguous != 0 || rep.Counts.Unmatched != 0 || rep.Counts.OutsideListing != 0 {
		t.Errorf("counts %+v, want ten declared, all paired", rep.Counts)
	}
	if rep.Index.Account != kubeCluster {
		t.Errorf("the report's scope is %q, want cluster %s", rep.Index.Account, kubeCluster)
	}
	if _, err := ParsePairs("pairs.jsonl", bytes.NewReader(res.File)); err != nil {
		t.Errorf("the pairs file does not parse: %s\n%s", err, res.File)
	}
	// No object is paired twice.
	seen := map[string]string{}
	for _, p := range rep.Paired {
		if prev, dup := seen[p.Node]; dup {
			t.Errorf("node %s paired with %s and %s", p.Node, prev, p.Address)
		}
		seen[p.Node] = p.Address
	}
}

// What the code does not declare is never paired: the objects a controller
// made are no block's candidates even where they carry the estate's labels,
// and the rest of the declared kinds' objects (the default ServiceAccount,
// kube-root-ca.crt) are left unclaimed, with no error.
func TestPairingKubernetes_controllerMadeAndUndeclaredObjectsStayUnpaired(t *testing.T) {
	res, err := runKubePairing(t, kubeConfig(t, nil), kubeCluster)
	if err != nil {
		t.Fatalf("PairDeclared: %s", err)
	}
	rep := res.Report
	for _, p := range append(append([]views.LiveImportPairingPaired{}, rep.Paired...), rep.Owned...) {
		for _, never := range []string{"ReplicaSet", "Pod", "EndpointSlice", "Endpoints", "kube-root-ca.crt", "/default"} {
			if strings.Contains(p.Node, never) {
				t.Errorf("%s paired with %s, which is not the code's", p.Address, p.Node)
			}
		}
	}
	unclaimed := map[string]string{}
	for _, u := range rep.Unclaimed {
		unclaimed[u.Node] = u.Reason
	}
	for _, node := range []string{
		kubeNodeID("v1/ServiceAccount", kubeNamespace, kubeNamespace+"/default"),
		kubeNodeID("v1/ConfigMap", kubeNamespace, kubeNamespace+"/kube-root-ca.crt"),
	} {
		if _, ok := unclaimed[node]; !ok {
			t.Errorf("%s is not listed as unclaimed:\n%s", node, reportText(t, rep))
		}
	}
	for node := range unclaimed {
		for _, never := range []string{"ReplicaSet", "%2FPod", "EndpointSlice"} {
			if strings.Contains(node, never) {
				t.Errorf("%s, a controller's object, is offered as unclaimed", node)
			}
		}
	}
	found := false
	for _, n := range rep.Notes {
		if strings.Contains(n, "Left out 4 listed object(s) a controller made") {
			found = true
		}
	}
	if !found {
		t.Errorf("no note counts the four objects with owner references: %q", rep.Notes)
	}
}

// One object two blocks name pairs neither, and a block whose object is not
// listed pairs nothing even though listed objects carry its labels.
func TestPairingKubernetes_oneToOneOrNothing(t *testing.T) {
	cfg := kubeConfig(t, map[string]string{"extra.tf": `
resource "kubernetes_config_map_v1" "settings_again" {
  metadata {
    name      = "tracker-settings"
    namespace = kubernetes_namespace_v1.tracker.metadata[0].name
    labels    = local.labels
  }
}

resource "kubernetes_service_v1" "missing" {
  metadata {
    name      = "not-deployed"
    namespace = kubernetes_namespace_v1.tracker.metadata[0].name
    labels    = local.app_labels
  }
}
`})
	res, err := runKubePairing(t, cfg, kubeCluster)
	if err != nil {
		t.Fatalf("PairDeclared: %s", err)
	}
	rep := res.Report
	paired := pairedOf(rep)
	for _, address := range []string{"kubernetes_config_map_v1.settings", "kubernetes_config_map_v1.settings_again"} {
		if p, ok := paired[address]; ok {
			t.Errorf("%s paired with %s, which another block names too", address, p.Node)
		}
		if _, ok := instanceIn(rep.Ambiguous, address); !ok {
			t.Errorf("%s is not ambiguous:\n%s", address, reportText(t, rep))
		}
	}
	if p, ok := paired["kubernetes_service_v1.missing"]; ok {
		t.Errorf("kubernetes_service_v1.missing paired with %s; no listed object has its name", p.Node)
	}
	if e, ok := instanceIn(rep.Unmatched, "kubernetes_service_v1.missing"); !ok || !strings.Contains(e.Reason, "qfl-tracker/not-deployed") {
		t.Errorf("kubernetes_service_v1.missing: %+v, want unmatched naming its id", e)
	}
	// The other blocks still pair.
	if _, ok := paired["kubernetes_service_v1.api"]; !ok {
		t.Errorf("kubernetes_service_v1.api lost its pair")
	}
}

// A kubernetes_manifest block pairs on the apiVersion, kind, namespace and
// name its manifest states, with the provider's manifest import id; one of
// a kind the listing did not read pairs on that id alone.
func TestPairingKubernetes_manifestPairsOnItsApiVersionAndKind(t *testing.T) {
	cfg := kubeConfig(t, map[string]string{"extra.tf": `
resource "kubernetes_manifest" "policy" {
  manifest = {
    apiVersion = "networking.k8s.io/v1"
    kind       = "NetworkPolicy"
    metadata = {
      name      = "tracker-api-ingress"
      namespace = "qfl-tracker"
    }
    spec = {}
  }
}

resource "kubernetes_manifest" "unlisted" {
  manifest = {
    apiVersion = "example.com/v1"
    kind       = "Widget"
    metadata = {
      name      = "w"
      namespace = "qfl-tracker"
    }
  }
}
`})
	// The typed block names the same object; keep only the manifest's claim.
	delete(cfg.Module.ManagedResources, "kubernetes_network_policy_v1.api")
	res, err := runKubePairing(t, cfg, kubeCluster)
	if err != nil {
		t.Fatalf("PairDeclared: %s", err)
	}
	rep := res.Report
	got, ok := pairedOf(rep)["kubernetes_manifest.policy"]
	wantID := "apiVersion=networking.k8s.io/v1,kind=NetworkPolicy,namespace=qfl-tracker,name=tracker-api-ingress"
	wantNode := kubeNodeID("networking.k8s.io/v1/NetworkPolicy", kubeNamespace, kubeNamespace+"/tracker-api-ingress")
	if !ok || got.ID != wantID || got.Node != wantNode {
		t.Errorf("kubernetes_manifest.policy: %+v, want %s on %s\n%s", got, wantID, wantNode, reportText(t, rep))
	}
	// A kind the listing never read pairs on the id its configuration
	// gives, with no listed object behind it, as an unlisted AWS type does:
	// the provider's read (here, or at -ids) confirms it.
	if got, ok := pairedOf(rep)["kubernetes_manifest.unlisted"]; !ok || got.Node != "" || got.ID != "apiVersion=example.com/v1,kind=Widget,namespace=qfl-tracker,name=w" {
		t.Errorf("kubernetes_manifest.unlisted: %+v, want paired on its rendered id with no listed object", got)
	}
}

// A listing of another cluster is refused, as one of another account is.
func TestPairingKubernetes_refusesAListingOfAnotherCluster(t *testing.T) {
	_, err := runKubePairing(t, kubeConfig(t, nil), "kind-elsewhere")
	if err == nil || !strings.Contains(err.Error(), "Listing of another cluster") {
		t.Fatalf("err = %v; want the cluster refusal", err)
	}
}

// The store holds listings per family and scope; a Kubernetes cluster's is
// chosen by its cluster.
func TestPairingKubernetes_chooseListingByCluster(t *testing.T) {
	store := t.TempDir()
	_, data, key, name := kubeListing(t, "")
	path := adoption.VersionPath(store, adoption.IndexRef{ScopeKey: key, Version: name})
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	choice, err := ChooseListing(store, "kubernetes", kubeCluster)
	if err != nil {
		t.Fatalf("ChooseListing: %s", err)
	}
	if choice.ScopeKey != key || choice.Name != name || !strings.Contains(choice.Note, "of cluster "+kubeCluster) {
		t.Errorf("choice = %+v, want %s/%s", choice, key, name)
	}
	if _, err := ChooseListing(store, "kubernetes", "kind-elsewhere"); err == nil || !strings.Contains(err.Error(), "listings of cluster "+kubeCluster) {
		t.Errorf("another cluster: %v", err)
	}
	if _, err := ChooseIndexVersion(store, pairAccount); err == nil || !strings.Contains(err.Error(), "holds no listing of an AWS account") {
		t.Errorf("an AWS account in a store of a cluster's listing: %v", err)
	}
}
