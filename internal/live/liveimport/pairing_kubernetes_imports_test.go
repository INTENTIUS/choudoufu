// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	version "github.com/hashicorp/go-version"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
	"github.com/intentius/choudoufu/pkg/adoption"
	pkgidentity "github.com/intentius/choudoufu/pkg/identity"
	"github.com/intentius/choudoufu/pkg/kubesweep"
)

// From a cluster listing to import blocks: pairing writes the pairs file,
// and -imports-out (RatifyPairs with Imports) checks each pair through the
// provider and writes one import block per pair it passed. The provider is
// a fake that holds exactly the objects the stand-up made (the answer key's
// ids, and the listing's custom resources), so every block's id is
// compared with the id the estate's own state recorded.
//
// The big estate is seven folders on one kind cluster
// (testdata/pairing-kubernetes-big): the whole-cluster listing trimmed to
// each object's metadata, the folders' code, and key.json, the ids each
// root's state recorded after the stand-up and the outputs the folders read
// from each other through terraform_remote_state.

const kubeBigCluster = "qfl-coldstart-big"

// kubeClusterScoped is the estate's kinds that are not namespaced.
var kubeClusterScoped = map[string]bool{
	"kubernetes_namespace_v1":            true,
	"kubernetes_cluster_role_v1":         true,
	"kubernetes_cluster_role_binding_v1": true,
	"kubernetes_priority_class_v1":       true,
}

// kubeFakeSchemas is a schema for every type the fixtures declare: the
// object-metadata shape, the manifest shape, and a release.
func kubeFakeSchemas(types []string) map[string]providers.Schema {
	out := map[string]providers.Schema{}
	for _, ty := range types {
		switch {
		case ty == "kubernetes_manifest":
			out[ty] = kubeManifestSchema()
		case strings.HasPrefix(ty, kubesweep.TypePrefix):
			out[ty] = kubeObjectMetaSchema(!kubeClusterScoped[ty])
		default:
			// A release, and the generated values: what their state holds.
			out[ty] = providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
				"id":        {Type: cty.String, Computed: true},
				"name":      {Type: cty.String, Optional: true},
				"namespace": {Type: cty.String, Optional: true},
			}}}
		}
	}
	return out
}

// declaredTypes is every managed resource type cfg declares.
func declaredTypes(cfg *configs.Config) []string {
	set := map[string]bool{}
	cfg.DeepEach(func(c *configs.Config) {
		for _, rc := range c.Module.ManagedResources {
			set[rc.Type] = true
		}
	})
	var out []string
	for ty := range set {
		out = append(out, ty)
	}
	sort.Strings(out)
	return out
}

// kubeCloud is the fake cluster: the import ids of the objects that exist.
type kubeCloud struct {
	schemas map[string]providers.Schema
	live    map[string]bool // "type/import id"
}

// object is the value of typeName imported by id: id, and the metadata,
// manifest object or release arguments id names.
func (c *kubeCloud) object(typeName, id string) cty.Value {
	schema := c.schemas[typeName]
	vals := map[string]cty.Value{}
	for name, a := range schema.Block.Attributes {
		vals[name] = cty.NullVal(a.ImpliedType())
	}
	for name, b := range schema.Block.BlockTypes {
		vals[name] = cty.NullVal(b.ImpliedType())
	}
	ns, name, found := strings.Cut(id, "/")
	if !found {
		ns, name = "", id
	}
	switch {
	case typeName == "kubernetes_manifest":
		apiVersion, kind, mns, mname, _ := kubesweep.ParseManifestImportID(id)
		md := map[string]cty.Value{"name": cty.StringVal(mname)}
		if mns != "" {
			md["namespace"] = cty.StringVal(mns)
		}
		vals["object"] = cty.ObjectVal(map[string]cty.Value{
			"apiVersion": cty.StringVal(apiVersion), "kind": cty.StringVal(kind), "metadata": cty.ObjectVal(md),
		})
	case schema.Block.BlockTypes["metadata"] != nil:
		vals["id"] = cty.StringVal(id)
		mb := schema.Block.BlockTypes["metadata"].Block
		md := map[string]cty.Value{}
		for an, a := range mb.Attributes {
			md[an] = cty.NullVal(a.ImpliedType())
		}
		md["name"] = cty.StringVal(name)
		md["uid"] = cty.StringVal("uid-" + id)
		if _, ok := mb.Attributes["namespace"]; ok {
			md["namespace"] = cty.StringVal(ns)
		}
		vals["metadata"] = cty.ListVal([]cty.Value{cty.ObjectVal(md)})
	case schema.Block.Attributes["namespace"] != nil:
		// A release: its id is its name.
		vals["id"] = cty.StringVal(name)
		vals["name"] = cty.StringVal(name)
		vals["namespace"] = cty.StringVal(ns)
	default:
		vals["id"] = cty.StringVal(id)
	}
	return cty.ObjectVal(vals)
}

func (c *kubeCloud) provider() *tofu.MockProvider {
	p := &tofu.MockProvider{
		GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
			Provider:      providers.Schema{Block: &configschema.Block{}},
			ResourceTypes: c.schemas,
		},
	}
	p.ConfigureProviderCalled = true
	p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
		return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{
			TypeName: r.TypeName,
			State:    c.object(r.TypeName, r.Target.ID),
			Private:  []byte(r.Target.ID),
		}}}
	}
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		if !c.live[r.TypeName+"/"+string(r.Private)] {
			return providers.ReadResourceResponse{NewState: cty.NullVal(r.PriorState.Type())}
		}
		return providers.ReadResourceResponse{NewState: r.PriorState, Private: r.Private}
	}
	return p
}

// kubeImports pairs cfg with v and runs -imports-out over the pairs file it
// wrote: the pairing result, and the import blocks by address.
func kubeImports(t *testing.T, cfg *configs.Config, v *adoption.IndexVersion, cluster string, data map[string]cty.Value, cloud *kubeCloud) (*PairingResult, *PairsRatification, map[string]string) {
	t.Helper()
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config:      cfg,
		Estate:      testEstate,
		Index:       v,
		IndexName:   "fixture",
		RootAccount: cluster,
		Providers: func(addr addrs.AbsProviderConfig) PairingProvider {
			return PairingProvider{Addr: addr, Name: addr.Provider.Type, Account: cluster}
		},
		Schemas:     cloud.schemas,
		DataResults: data,
		PairsPath:   "pairs.jsonl",
	})
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(string(res.File)))
	if err != nil {
		t.Fatalf("ParsePairs: %s\n%s", err, res.File)
	}
	rat, rdiags := RatifyPairs(context.Background(), PairsRequest{
		Request:     Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
		Pairs:       pf,
		Imports:     true,
		DataResults: data,
		Schemas:     cloud.schemas,
	})
	if rdiags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", rdiags.Err())
	}
	blocks, _ := rat.ImportBlocks()
	got := map[string]string{}
	for _, b := range blocks {
		got[b.Addr.String()] = b.ID
	}
	return res, rat, got
}

// The small estate: ten import blocks, each with the id its state holds.
func TestPairingKubernetes_importBlocksForTheSmallEstate(t *testing.T) {
	cfg := kubeConfig(t, nil)
	v, _, _, _ := kubeListing(t, "")
	cloud := &kubeCloud{schemas: kubeFakeSchemas(declaredTypes(cfg)), live: map[string]bool{}}
	want := map[string]string{
		"kubernetes_namespace_v1.tracker":    "qfl-tracker",
		"kubernetes_service_account_v1.api":  "qfl-tracker/tracker-api",
		"kubernetes_config_map_v1.settings":  "qfl-tracker/tracker-settings",
		"kubernetes_secret_v1.partner_token": "qfl-tracker/partner-token",
		"kubernetes_deployment_v1.api":       "qfl-tracker/tracker-api",
		"kubernetes_service_v1.api":          "qfl-tracker/tracker-api",
		"kubernetes_ingress_v1.api":          "qfl-tracker/tracker-api",
		"kubernetes_role_v1.read_settings":   "qfl-tracker/read-settings",
		"kubernetes_role_binding_v1.api":     "qfl-tracker/tracker-api",
		"kubernetes_network_policy_v1.api":   "qfl-tracker/tracker-api-ingress",
	}
	for address, id := range want {
		cloud.live[strings.SplitN(address, ".", 2)[0]+"/"+id] = true
	}
	_, rat, got := kubeImports(t, cfg, v, kubeCluster, nil, cloud)
	compareImports(t, "small", got, want, rat)
}

func compareImports(t *testing.T, root string, got, want map[string]string, rat *PairsRatification) {
	t.Helper()
	for address, id := range want {
		if got[address] != id {
			why := ""
			for _, r := range rat.Results {
				if r.Pair.Addr.String() == address {
					why = string(r.Status) + ": " + r.Reason
				}
			}
			t.Errorf("%s: %s: import block id %q, want %q %s", root, address, got[address], id, why)
		}
	}
	for address, id := range got {
		if _, ok := want[address]; !ok {
			t.Errorf("%s: an import block for %s (%s), which the answer key does not hold", root, address, id)
		}
	}
}

// kubeBigKey is testdata/pairing-kubernetes-big/key.json.
type kubeBigKey struct {
	Roots map[string]struct {
		Folder    string `json:"folder"`
		Resources map[string]struct {
			Type string  `json:"type"`
			ID   *string `json:"id"`
		} `json:"resources"`
	} `json:"roots"`
	Outputs map[string]json.RawMessage `json:"outputs"`
}

// kubeBigTree copies the big estate's code into a directory with the .txt
// suffixes off, and returns it.
func kubeBigTree(t *testing.T) string {
	t.Helper()
	src := filepath.Join("testdata", "pairing-kubernetes-big", "code")
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		out := filepath.Join(dst, strings.TrimSuffix(rel, ".txt"))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(out, data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// loadKubeBigRoot loads one folder with its tfvars, its private-registry
// module answered by the vendored copy under modules/.
func loadKubeBigRoot(t *testing.T, tree, folder, tfvars string) *configs.Config {
	t.Helper()
	dir := filepath.Join(tree, folder)
	parser := configs.NewParser(nil)
	vars := map[string]cty.Value{"env": cty.StringVal("prod")}
	if tfvars != "" {
		src, err := os.ReadFile(filepath.Join(dir, tfvars))
		if err != nil {
			t.Fatal(err)
		}
		file, diags := hclsyntax.ParseConfig(src, tfvars, hcl.InitialPos)
		if diags.HasErrors() {
			t.Fatal(diags.Error())
		}
		attrs, diags := file.Body.JustAttributes()
		if diags.HasErrors() {
			t.Fatal(diags.Error())
		}
		for name, a := range attrs {
			val, diags := a.Expr.Value(nil)
			if diags.HasErrors() {
				t.Fatal(diags.Error())
			}
			vars[name] = val
		}
	}
	call := configs.NewStaticModuleCall(addrs.RootModule, hcl.Range{},
		func(v *configs.Variable) (cty.Value, hcl.Diagnostics) {
			if val, ok := vars[v.Name]; ok {
				return val, nil
			}
			return v.Default, nil
		}, dir, "default")
	mod, diags := parser.LoadConfigDir(dir)
	if diags.HasErrors() {
		t.Fatalf("loading %s: %s", dir, diags.Error())
	}
	cfg, cfgDiags := configs.BuildConfig(context.Background(), mod, call, configs.ModuleWalkerFunc(
		func(_ context.Context, req *configs.ModuleRequest) (*configs.Module, *version.Version, hcl.Diagnostics) {
			child, d := parser.LoadConfigDir(filepath.Join(tree, "modules", "service"))
			return child, nil, d
		}, parser.LoadSymbolFilesInDir,
	))
	if cfgDiags.HasErrors() {
		t.Fatalf("building %s: %s", folder, cfgDiags.Error())
	}
	return cfg
}

// kubeBigRemoteStates is what each terraform_remote_state data source
// reads, from the answer key's outputs: the folders' repointed reads.
func kubeBigRemoteStates(t *testing.T, key kubeBigKey) map[string]cty.Value {
	t.Helper()
	out := map[string]cty.Value{}
	for name, raw := range key.Outputs {
		ty, err := ctyjson.ImpliedType(raw)
		if err != nil {
			t.Fatal(err)
		}
		v, err := ctyjson.Unmarshal(raw, ty)
		if err != nil {
			t.Fatal(err)
		}
		out["data.terraform_remote_state."+name] = cty.ObjectVal(map[string]cty.Value{"outputs": v})
	}
	return out
}

// Every root of the big estate, each from the one whole-cluster listing:
// an import block for every kubernetes and helm resource its state holds,
// with that state's id; the generated values (tls_*, random_*) none; the
// type the provider cannot import none, named with its reason.
func TestPairingKubernetes_importBlocksForTheBigEstate(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "pairing-kubernetes-big", "key.json"))
	if err != nil {
		t.Fatal(err)
	}
	var key kubeBigKey
	if err := json.Unmarshal(raw, &key); err != nil {
		t.Fatal(err)
	}
	v := kubeBigListing(t)
	tree := kubeBigTree(t)
	data := kubeBigRemoteStates(t, key)

	// Every object the stand-up made, across the roots.
	live := map[string]bool{}
	for _, root := range key.Roots {
		for _, r := range root.Resources {
			if r.ID != nil {
				live[r.Type+"/"+*r.ID] = true
			}
		}
	}

	roots := make([]string, 0, len(key.Roots))
	for name := range key.Roots {
		roots = append(roots, name)
	}
	sort.Strings(roots)
	for _, name := range roots {
		root := key.Roots[name]
		t.Run(name, func(t *testing.T) {
			tfvars := ""
			if _, env, ok := strings.Cut(name, "."); ok {
				tfvars = env + ".tfvars"
			}
			cfg := loadKubeBigRoot(t, tree, root.Folder, tfvars)
			cloud := &kubeCloud{schemas: kubeFakeSchemas(declaredTypes(cfg)), live: live}
			res, rat, got := kubeImports(t, cfg, v, kubeBigCluster, data, cloud)

			want := map[string]string{}
			for address, r := range root.Resources {
				switch {
				case r.ID == nil:
					// A generated value: no cloud object, no pair.
				case !importable(r.Type):
					e, ok := instanceIn(res.Report.Unmatched, address)
					if !ok || !strings.Contains(e.Reason, "cannot be imported by its provider") {
						t.Errorf("%s: %+v, want it unmatched as a type its provider cannot import", address, e)
					}
				default:
					want[address] = *r.ID
				}
			}
			compareImports(t, name, got, want, rat)
			if t.Failed() {
				t.Logf("pairing report:\n%s", reportText(t, res.Report))
			}
		})
	}
}

// importable is whether the provider imports typeName.
func importable(typeName string) bool {
	return !pkgidentity.NotImportable(typeName)
}

// kubeBigListing is the big estate's whole-cluster listing as one index
// version.
func kubeBigListing(t *testing.T) *adoption.IndexVersion {
	t.Helper()
	v, _, _, _ := kubeBigListingFile(t, "", nil)
	return v
}

// kubeBigListingFile is the big listing encoded as a store version, with
// observedAt and the scope's locations replaced when given; the nodes are
// then only those in those locations.
func kubeBigListingFile(t *testing.T, observedAt string, locations []string) (*adoption.IndexVersion, []byte, string, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "pairing-kubernetes-big", "listing.json"))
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
	if observedAt != "" {
		f.ObservedAt = observedAt
	}
	if locations != nil {
		locs := make([]any, len(locations))
		for i, l := range locations {
			locs[i] = l
		}
		f.Scope["locations"] = locs
		var kept []adoption.Node
		for _, n := range f.Nodes {
			for _, l := range locations {
				if n.Location == l {
					kept = append(kept, n)
				}
			}
		}
		f.Nodes = kept
	}
	data, key, name, err := adoption.EncodeIndexVersion(f.Scope, f.Source, f.ObservedAt, f.Coverage, f.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	v, err := adoption.ParseIndexVersion(data)
	if err != nil {
		t.Fatal(err)
	}
	return v, data, key, name
}

// A store holds one scope per location set a cluster was listed with, as
// the big estate's stand-up wrote it: the whole cluster first, then each
// namespace. -index-scope with the whole-cluster scope's digest reads that
// scope, though a namespace's listing is newer; with no digest the newest
// wins, as for an account.
func TestPairingKubernetes_indexScopePinsOneScope(t *testing.T) {
	store := t.TempDir()
	put := func(data []byte, key, name string) {
		path := adoption.VersionPath(store, adoption.IndexRef{ScopeKey: key, Version: name})
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, whole, wholeKey, wholeName := kubeBigListingFile(t, "", nil)
	put(whole, wholeKey, wholeName)
	_, ns, nsKey, nsName := kubeBigListingFile(t, "2026-12-13T05:12:28Z", []string{"kube-system"})
	put(ns, nsKey, nsName)
	if nsName <= wholeName {
		t.Fatalf("the namespace's listing %s is not the newer", nsName)
	}

	scope, err := ParseIndexScope("kubernetes/" + kubeBigCluster + "/" + filepath.Base(wholeKey))
	if err != nil {
		t.Fatal(err)
	}
	choice, err := ChooseScopedListing(store, scope)
	if err != nil {
		t.Fatal(err)
	}
	if choice.ScopeKey != wholeKey || choice.Name != wholeName {
		t.Errorf("pinned choice = %s/%s, want %s/%s", choice.ScopeKey, choice.Name, wholeKey, wholeName)
	}
	newest, err := ChooseScopedListing(store, IndexScope{Inventory: "kubernetes", ScopeID: kubeBigCluster})
	if err != nil {
		t.Fatal(err)
	}
	if newest.ScopeKey != nsKey {
		t.Errorf("unpinned choice = %s, want the newest, %s", newest.ScopeKey, nsKey)
	}
	if _, err := ChooseScopedListing(store, IndexScope{Inventory: "kubernetes", ScopeID: kubeBigCluster, Digest: "000000000000"}); err == nil || !strings.Contains(err.Error(), "holds no scope 000000000000 of cluster "+kubeBigCluster) {
		t.Errorf("a digest the store does not hold: %v", err)
	}
	if !scope.Holds(addrs.NewDefaultProvider("helm")) || !scope.Holds(addrs.NewDefaultProvider("kubernetes")) || scope.Holds(addrs.NewDefaultProvider("tls")) {
		t.Errorf("the cluster scope holds the wrong providers")
	}
	for _, bad := range []string{"kubernetes", "kubernetes/", "nowhere/x", "kubernetes/c/d/e", "kubernetes/c/"} {
		if _, err := ParseIndexScope(bad); err == nil {
			t.Errorf("ParseIndexScope(%q) took it", bad)
		}
	}
}
