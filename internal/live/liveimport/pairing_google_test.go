// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// The small Google estate (testdata/pairing-google): ten blocks in one
// project, the project's Cloud Asset listing trimmed to each asset's name,
// type, project and parent, and key.json, the id each block's state
// recorded after the stand-up and what data.google_project.this read.
// Eight of the ten are assets; the two IAM members are bindings in their
// parents' IAM policies, which no asset listing holds. The secret and its
// version are assets named by the project's number, and the project's own
// asset says which number its id has.

// googleKey is testdata/pairing-google/key.json.
type googleKey struct {
	Project struct {
		ProjectID string `json:"project_id"`
		Number    string `json:"number"`
	} `json:"project"`
	IDs map[string]string `json:"ids"`
}

func readGoogleKey(t *testing.T) googleKey {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "pairing-google", "key.json"))
	if err != nil {
		t.Fatal(err)
	}
	var k googleKey
	if err := json.Unmarshal(raw, &k); err != nil {
		t.Fatal(err)
	}
	return k
}

// googleConfig is the estate's code, its project variable set as the
// workspace held it.
func googleConfig(t *testing.T, k googleKey) *configs.Config {
	t.Helper()
	files := map[string]string{}
	for _, name := range []string{"main.tf", "terraform.tf", "variables.tf"} {
		src, err := os.ReadFile(filepath.Join("testdata", "pairing-google", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(src)
	}
	return loadIDsConfigVars(t, files, map[string]cty.Value{"project": cty.StringVal(k.Project.ProjectID)})
}

// googleData is what data.google_project.this reads.
func googleData(k googleKey) map[string]cty.Value {
	return map[string]cty.Value{"data.google_project.this": cty.ObjectVal(map[string]cty.Value{
		"project_id": cty.StringVal(k.Project.ProjectID),
		"number":     cty.StringVal(k.Project.Number),
	})}
}

// googleSchemas is a schema for every type cfg declares (each argument the
// block sets, and a computed id), with the bucket's and a second type's
// identity schemas in the shape hashicorp/google serves them
// (gcpShapedSchemas in internal/live/identity's tests): a required name,
// and project optional for import, which the second type corroborates as
// the provider's context.
func googleSchemas(cfg *configs.Config) map[string]providers.Schema {
	out := map[string]providers.Schema{}
	for _, rc := range cfg.Module.ManagedResources {
		attrs := map[string]*configschema.Attribute{"id": {Type: cty.String, Computed: true}}
		body, _ := rc.Config.JustAttributes()
		for name := range body {
			attrs[name] = &configschema.Attribute{Type: cty.String, Optional: true}
		}
		out[rc.Type] = providers.Schema{Block: &configschema.Block{Attributes: attrs}}
	}
	identity := func(name string) *configschema.Object {
		return &configschema.Object{Nesting: configschema.NestingSingle, Attributes: map[string]*configschema.Attribute{
			name:      {Type: cty.String, Required: true},
			"project": {Type: cty.String, Optional: true},
		}}
	}
	bucket := out["google_storage_bucket"]
	bucket.Block.Attributes["name"] = &configschema.Attribute{Type: cty.String, Required: true}
	bucket.IdentitySchema = identity("name")
	out["google_storage_bucket"] = bucket
	out["google_bigquery_dataset"] = providers.Schema{
		Block:          &configschema.Block{Attributes: map[string]*configschema.Attribute{"dataset_id": {Type: cty.String, Required: true}}},
		IdentitySchema: identity("dataset_id"),
	}
	return out
}

func googleListingVersion(t *testing.T) *adoption.IndexVersion {
	t.Helper()
	return googleListingWith(t, nil)
}

// googleListingWith is the listing with edit applied to its rows.
func googleListingWith(t *testing.T, edit func([]adoption.Node) []adoption.Node) *adoption.IndexVersion {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "pairing-google", "listing.json"))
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
	if edit != nil {
		f.Nodes = edit(f.Nodes)
	}
	data, _, _, err := adoption.EncodeIndexVersion(f.Scope, f.Source, f.ObservedAt, f.Coverage, f.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	v, err := adoption.ParseIndexVersion(data)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func runGooglePairing(t *testing.T, v *adoption.IndexVersion, cfg *configs.Config, k googleKey, schemas map[string]providers.Schema) *PairingResult {
	t.Helper()
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config:      cfg,
		Estate:      testEstate,
		Index:       v,
		IndexName:   "fixture",
		RootAccount: k.Project.ProjectID,
		Providers: func(addr addrs.AbsProviderConfig) PairingProvider {
			return PairingProvider{Addr: addr, Name: addr.Provider.Type, Account: k.Project.ProjectID}
		},
		Schemas:     schemas,
		DataResults: googleData(k),
		PairsPath:   "pairs.jsonl",
	})
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	return res
}

// Each of the ten blocks against its state's id. The topics, the
// subscription, the service account (named by its email) and the bucket
// (named with no project) pair on their listed assets; the secret pairs on
// its asset, named by the project's number, which the project's asset
// declares is this project's; the two IAM members pair beside their
// paired parents on the ids their configuration renders, the import id's
// space-separated spelling of the state's id; the secret version, whose
// version number is the cloud's, pairs with the one asset listed under its
// paired secret, by project id. -imports-out writes ten import blocks.
func TestPairingGoogle_smallEstateAgainstItsKey(t *testing.T) {
	k := readGoogleKey(t)
	cfg := googleConfig(t, k)
	schemas := googleSchemas(cfg)
	res := runGooglePairing(t, googleListingVersion(t), cfg, k, schemas)
	got := outcomes(res.Report)
	for a, o := range got {
		t.Logf("%s\t%s\t%s\t%s", a, o.status, o.id, o.reason)
	}

	// The import id an IAM member takes is its state id with its parent,
	// role and member apart.
	iamImport := func(id string) string {
		id = strings.Replace(id, "/roles/", " roles/", 1)
		return strings.Replace(id, "/serviceAccount:", " serviceAccount:", 1)
	}
	want := map[string]string{}
	for a, id := range k.IDs {
		want[a] = id
	}
	for _, a := range []string{"google_pubsub_subscription_iam_member.worker", "google_storage_bucket_iam_member.worker"} {
		want[a] = iamImport(k.IDs[a])
	}
	// The state recorded the version by the project's number; its import
	// id names the project by id, as the secret's does, or the plan
	// replaces it.
	want["google_secret_manager_secret_version.queue"] = strings.Replace(k.IDs["google_secret_manager_secret_version.queue"], "projects/"+k.Project.Number+"/", "projects/"+k.Project.ProjectID+"/", 1)

	for _, a := range []string{"google_pubsub_topic.dead", "google_pubsub_topic.jobs", "google_pubsub_topic.events", "google_pubsub_subscription.jobs", "google_service_account.worker", "google_storage_bucket.data", "google_secret_manager_secret.queue"} {
		if o := got[a]; o.status != "paired" || o.id != want[a] || o.node == "" {
			t.Errorf("%s: %+v, want paired on its listed asset with id %s", a, o, want[a])
		}
	}
	for _, a := range []string{"google_pubsub_subscription_iam_member.worker", "google_storage_bucket_iam_member.worker"} {
		if o := got[a]; o.status != "paired" || o.id != want[a] || o.node != "" || !strings.Contains(o.on, "beside paired") {
			t.Errorf("%s: %+v, want paired beside its parent on id %s", a, o, want[a])
		}
	}
	if o := got["google_secret_manager_secret_version.queue"]; o.status != "paired" || o.id != want["google_secret_manager_secret_version.queue"] || !strings.Contains(o.on, "google_secret_manager_secret.queue") {
		t.Errorf("the secret version: %+v, want paired under its secret with id %s", o, want["google_secret_manager_secret_version.queue"])
	}
	for _, u := range res.Report.Unclaimed {
		if strings.Contains(u.ListedType, "SecretVersion") && u.Type == "google_secret_manager_secret" {
			t.Errorf("a version asset %s is typed as the secret", u.NativeID)
		}
	}

	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(string(res.File)))
	if err != nil {
		t.Fatal(err)
	}
	cloud := &kubeCloud{schemas: schemas, live: map[string]bool{}}
	for a, id := range want {
		cloud.live[strings.SplitN(a, ".", 2)[0]+"/"+id] = true
	}
	rat, rdiags := RatifyPairs(context.Background(), PairsRequest{
		Request:     Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
		Pairs:       pf,
		Imports:     true,
		DataResults: googleData(k),
		Schemas:     schemas,
	})
	if rdiags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", rdiags.Err())
	}
	blocks, _ := rat.ImportBlocks()
	imports := map[string]string{}
	for _, b := range blocks {
		imports[b.Addr.String()] = b.ID
	}
	compareImports(t, "google", imports, want, rat)
}

// The project number stands for the project id only where the listing
// says so: without the project's own asset, the secret named by number
// pairs nothing.
func TestPairingGoogle_projectNumberOnlyAsTheListingDeclaresIt(t *testing.T) {
	k := readGoogleKey(t)
	cfg := googleConfig(t, k)
	v := googleListingVersion(t)
	var kept []adoption.Node
	for _, n := range v.Nodes {
		if !strings.HasPrefix(n.NativeID, "//cloudresourcemanager.googleapis.com/") {
			kept = append(kept, n)
		}
	}
	v.Nodes = kept
	res := runGooglePairing(t, v, cfg, k, googleSchemas(cfg))
	if o := outcomes(res.Report)["google_secret_manager_secret.queue"]; o.status == "paired" {
		t.Errorf("the secret paired with no project asset to say its number is this project's: %+v", o)
	}
}

// Two versions listed under the paired secret: the cloud numbered both, and
// nothing in configuration picks one, so the version is asked, never
// guessed.
func TestPairingGoogle_twoVersionsUnderTheSecretAreAsked(t *testing.T) {
	k := readGoogleKey(t)
	cfg := googleConfig(t, k)
	v := googleListingWith(t, func(nodes []adoption.Node) []adoption.Node {
		for _, n := range nodes {
			if strings.HasSuffix(n.NativeID, "/secrets/cs1-app-queue/versions/1") {
				two := n
				two.NativeID = strings.TrimSuffix(n.NativeID, "1") + "2"
				two.ID = strings.TrimSuffix(n.ID, "1") + "2"
				two.PhysicalID = two.NativeID
				return append(nodes, two)
			}
		}
		t.Fatal("no version asset in the listing")
		return nil
	})
	o := outcomes(runGooglePairing(t, v, cfg, k, googleSchemas(cfg)).Report)["google_secret_manager_secret_version.queue"]
	if o.status != "ambiguous" || !strings.Contains(o.reason, "2 assets") {
		t.Errorf("secret version: %+v, want ambiguous between the two listed versions", o)
	}
}

// The listing's scope names the project's number beside its id when the
// lister read both, and that is as good as the project's asset: with the
// asset gone and the scope naming both, the secret and its version pair,
// by project id.
func TestPairingGoogle_projectNumberFromTheListingScope(t *testing.T) {
	k := readGoogleKey(t)
	cfg := googleConfig(t, k)
	v := googleListingWith(t, func(nodes []adoption.Node) []adoption.Node {
		var kept []adoption.Node
		for _, n := range nodes {
			if !strings.HasPrefix(n.NativeID, "//cloudresourcemanager.googleapis.com/") {
				kept = append(kept, n)
			}
		}
		return kept
	})
	var scope map[string]any
	if err := json.Unmarshal(v.Stamp.Scope, &scope); err != nil {
		t.Fatal(err)
	}
	scope["projectId"], scope["projectNumber"] = k.Project.ProjectID, k.Project.Number
	raw, err := json.Marshal(scope)
	if err != nil {
		t.Fatal(err)
	}
	v.Stamp.Scope = raw
	got := outcomes(runGooglePairing(t, v, cfg, k, googleSchemas(cfg)).Report)
	for _, a := range []string{"google_secret_manager_secret.queue", "google_secret_manager_secret_version.queue"} {
		o := got[a]
		if o.status != "paired" || strings.Contains(o.id, k.Project.Number) {
			t.Errorf("%s: %+v, want paired by project id", a, o)
		}
	}
}
