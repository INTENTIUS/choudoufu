// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// A small Google estate in the shape of a recovery walk's identity, app and
// observability folders, with placeholder names: service accounts whose ids
// end in one random suffix, the IAM members that name them, the APIs the
// project enables, a bucket with a suffix of its own and an instance
// template named through name_prefix. The listing is in the lister's shape:
// one coverage entry per searchable asset type, and "*" unsupported-kind.

const gwProject, gwNumber = "example-project", "123456789012"

const gwConfig = `
provider "google" {
  project = "example-project"
  region  = "us-central1"
}

resource "random_id" "account_suffix" {
  byte_length = 2
}

resource "random_id" "uploads_suffix" {
  byte_length = 4
}

locals {
  accounts = {
    worker = "Runs the worker"
    reader = "Reads the data"
  }
  member = { for key, account in google_service_account.this : key => "serviceAccount:${account.email}" }
}

resource "google_project_service" "this" {
  for_each = toset(["iam.googleapis.com", "pubsub.googleapis.com"])

  service = each.key
}

resource "google_service_account" "this" {
  for_each = local.accounts

  account_id   = "app-${each.key}-${random_id.account_suffix.hex}"
  display_name = each.value
}

resource "google_project_iam_member" "logs" {
  project = "example-project"
  role    = "roles/logging.logWriter"
  member  = local.member["worker"]
}

resource "google_storage_bucket" "uploads" {
  name     = "app-uploads-${random_id.uploads_suffix.hex}"
  location = "US"
}

resource "google_compute_instance_template" "api" {
  name_prefix  = "app-api-"
  machine_type = "e2-small"
}
`

// gwNode is one listed asset in the lister's shape.
func gwNode(listedType, location, native string) adoption.Node {
	return adoption.Node{
		ID:         "gcp/" + gwProject + "/" + location + "/" + strings.ReplaceAll(listedType, "/", "%2F") + "/" + native,
		Kind:       listedType,
		Lexicon:    "gcp",
		ListedType: listedType,
		Location:   location,
		NativeID:   native,
		PhysicalID: native,
		Attrs:      map[string]any{"name": native, "assetType": listedType, "project": "projects/" + gwNumber},
	}
}

// gwListing is the listing of the walk's project: the project, its two
// accounts with suffix 1a2b, every enabled API by the project's number, the
// uploads bucket and the instance template. edit changes the rows.
func gwListing(t *testing.T, edit func([]adoption.Node) []adoption.Node) *adoption.IndexVersion {
	t.Helper()
	project := gwNode("cloudresourcemanager.googleapis.com/Project", "global", "//cloudresourcemanager.googleapis.com/projects/"+gwProject)
	project.Attrs["additionalAttributes"] = map[string]any{"projectId": gwProject}
	project.ListedFacts = json.RawMessage(`{"accessBindings":[{"role":"roles/logging.logWriter","members":["serviceAccount:app-worker-1a2b@example-project.iam.gserviceaccount.com"]}]}`)
	nodes := []adoption.Node{
		project,
		gwNode("iam.googleapis.com/ServiceAccount", "global", "//iam.googleapis.com/projects/"+gwProject+"/serviceAccounts/app-worker-1a2b@"+gwProject+".iam.gserviceaccount.com"),
		gwNode("iam.googleapis.com/ServiceAccount", "global", "//iam.googleapis.com/projects/"+gwProject+"/serviceAccounts/app-reader-1a2b@"+gwProject+".iam.gserviceaccount.com"),
		gwNode("iam.googleapis.com/ServiceAccount", "global", "//iam.googleapis.com/projects/"+gwProject+"/serviceAccounts/"+gwNumber+"-compute@developer.gserviceaccount.com"),
		gwNode("storage.googleapis.com/Bucket", "us", "//storage.googleapis.com/app-uploads-0a1b2c3d"),
		gwNode("storage.googleapis.com/Bucket", "us", "//storage.googleapis.com/app-logs"),
		gwNode("compute.googleapis.com/InstanceTemplate", "global", "//compute.googleapis.com/projects/"+gwProject+"/global/instanceTemplates/app-api-20260101000000000000000001"),
	}
	for _, api := range []string{"iam.googleapis.com", "pubsub.googleapis.com", "storage.googleapis.com"} {
		nodes = append(nodes, gwNode("serviceusage.googleapis.com/Service", "global", "//serviceusage.googleapis.com/projects/"+gwNumber+"/services/"+api))
	}
	if edit != nil {
		nodes = edit(nodes)
	}
	coverage := []adoption.CoverageEntry{{ListedType: "*", Location: "*", Verdict: "unsupported-kind", Detail: "an asset type outside the searchable asset types"}}
	seen := map[string]bool{}
	for _, n := range nodes {
		if !seen[n.ListedType] {
			seen[n.ListedType] = true
			coverage = append(coverage, adoption.CoverageEntry{ListedType: n.ListedType, Location: "*", Verdict: "listed"})
		}
	}
	scope := map[string]any{"kind": "cloud", "substrate": "gcp", "scopeId": gwProject, "locations": "*", "types": "*", "projectId": gwProject, "projectNumber": gwNumber}
	data, _, _, err := adoption.EncodeIndexVersion(scope, adoption.Source{Kind: "cloud", Name: "fixture"}, "2026-01-01T00:00:00Z", coverage, nodes)
	if err != nil {
		t.Fatal(err)
	}
	v, err := adoption.ParseIndexVersion(data)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// gwSchemas is a schema for every declared type, with identity schemas in
// the shape hashicorp/google serves them: the type's own name argument
// required, project optional for import.
func gwSchemas(cfg *configs.Config) map[string]providers.Schema {
	out := map[string]providers.Schema{}
	for _, rc := range cfg.Module.ManagedResources {
		attrs := map[string]*configschema.Attribute{"id": {Type: cty.String, Computed: true}}
		body, _ := rc.Config.JustAttributes()
		for name := range body {
			attrs[name] = &configschema.Attribute{Type: cty.String, Optional: true}
		}
		out[rc.Type] = providers.Schema{Block: &configschema.Block{Attributes: attrs}}
	}
	ident := func(name string) *configschema.Object {
		return &configschema.Object{Nesting: configschema.NestingSingle, Attributes: map[string]*configschema.Attribute{
			name:      {Type: cty.String, Required: true},
			"project": {Type: cty.String, Optional: true},
		}}
	}
	for typ, name := range map[string]string{"google_storage_bucket": "name", "google_project_service": "service"} {
		s, ok := out[typ]
		if !ok {
			continue
		}
		s.Block.Attributes[name] = &configschema.Attribute{Type: cty.String, Required: true}
		s.IdentitySchema = ident(name)
		out[typ] = s
	}
	out["google_bigquery_dataset"] = providers.Schema{
		Block:          &configschema.Block{Attributes: map[string]*configschema.Attribute{"dataset_id": {Type: cty.String, Required: true}}},
		IdentitySchema: ident("dataset_id"),
	}
	return out
}

// gwCloud is what the provider reads, by "type/import id": the two
// accounts, the suffix, the bucket, the template and the member binding.
func gwCloud() *roundsCloud {
	c := &roundsCloud{objects: map[string]map[string]string{}}
	for _, k := range []string{"worker", "reader"} {
		email := "app-" + k + "-1a2b@" + gwProject + ".iam.gserviceaccount.com"
		id := "projects/" + gwProject + "/serviceAccounts/" + email
		c.objects["google_service_account/"+id] = map[string]string{"id": id, "email": email, "name": id, "account_id": "app-" + k + "-1a2b"}
	}
	c.objects["random_id/Gis"] = map[string]string{"id": "Gis", "hex": "1a2b"}
	c.objects["random_id/ChssPQ"] = map[string]string{"id": "ChssPQ", "hex": "0a1b2c3d"}
	c.objects["google_storage_bucket/app-uploads-0a1b2c3d"] = map[string]string{"id": "app-uploads-0a1b2c3d", "name": "app-uploads-0a1b2c3d"}
	tmpl := "projects/" + gwProject + "/global/instanceTemplates/app-api-20260101000000000000000001"
	c.objects["google_compute_instance_template/"+tmpl] = map[string]string{"id": tmpl}
	member := gwProject + " roles/logging.logWriter serviceAccount:app-worker-1a2b@" + gwProject + ".iam.gserviceaccount.com"
	c.objects["google_project_iam_member/"+member] = map[string]string{"id": member}
	return c
}

// runGW pairs config with v; live, when set, is the provider the pairs are
// read through.
func runGW(t *testing.T, config string, v *adoption.IndexVersion, live *roundsCloud) *PairingResult {
	t.Helper()
	return runGWWith(t, config, v, live, nil)
}

// runGWWith is runGW with the provider changed by edit before the pairs are
// read through it.
func runGWWith(t *testing.T, config string, v *adoption.IndexVersion, live *roundsCloud, edit func(*tofu.MockProvider)) *PairingResult {
	t.Helper()
	cfg := loadIDsConfig(t, map[string]string{"main.tf": config})
	schemas := gwSchemas(cfg)
	if sa, ok := schemas["google_service_account"]; ok {
		sa.Block.Attributes["email"] = &configschema.Attribute{Type: cty.String, Computed: true}
		sa.Block.Attributes["name"] = &configschema.Attribute{Type: cty.String, Computed: true}
	}
	if r, ok := schemas["random_id"]; ok {
		r.Block.Attributes["hex"] = &configschema.Attribute{Type: cty.String, Computed: true}
	}
	req := PairingRequest{
		Config:      cfg,
		Estate:      testEstate,
		Index:       v,
		IndexName:   "fixture",
		RootAccount: gwProject,
		Providers: func(addr addrs.AbsProviderConfig) PairingProvider {
			return PairingProvider{Addr: addr, Name: addr.Provider.Type, Account: gwProject}
		},
		Schemas:   schemas,
		PairsPath: "pairs.jsonl",
	}
	if live != nil {
		p := live.provider()
		p.GetProviderSchemaResponse.ResourceTypes = schemas
		if edit != nil {
			edit(p)
		}
		req.Live = &fakeProviders{provider: p}
	}
	res, diags := PairDeclared(context.Background(), req)
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	for _, o := range res.Report.Unpaired {
		t.Logf("unpaired %s\t%s\t%s", o.Address, o.Status, o.Reason)
	}
	return res
}

// gwOutcomes is every declared address's status, id and reason: the paired
// ones and every entry of unpaired.
func gwOutcomes(rep views.LiveImportPairingReport) map[string]pairingOutcome {
	out := map[string]pairingOutcome{}
	for _, p := range rep.Paired {
		out[p.Address] = pairingOutcome{status: "paired", id: p.ID, node: p.Node, on: p.On}
	}
	for _, u := range rep.Unpaired {
		out[u.Address] = pairingOutcome{status: u.Status, reason: u.Reason}
	}
	return out
}

func gwAccountID(name string) string {
	return "projects/" + gwProject + "/serviceAccounts/" + name + "@" + gwProject + ".iam.gserviceaccount.com"
}

func gwAccountNode(name string) adoption.Node {
	return gwNode("iam.googleapis.com/ServiceAccount", "global", "//iam.googleapis.com/"+gwAccountID(name))
}

// withoutAccounts is the listing's rows less its service accounts, with
// accounts added.
func withAccounts(accounts ...string) func([]adoption.Node) []adoption.Node {
	return func(nodes []adoption.Node) []adoption.Node {
		var out []adoption.Node
		for _, n := range nodes {
			if n.ListedType != "iam.googleapis.com/ServiceAccount" {
				out = append(out, n)
			}
		}
		for _, a := range accounts {
			out = append(out, gwAccountNode(a))
		}
		return out
	}
}

// Group A: the accounts' ids end in one random suffix. The part that
// renders (the project from the provider configuration, the account's own
// text) fixes a pattern, exactly one listed account fits each, both fit the
// same suffix, so both pair on their listed assets and the suffix's import
// id is read out of their names. The default compute account fits neither.
func TestPairingGoogleWalk_suffixNamedAccountsPairAndTheSuffixIsDerived(t *testing.T) {
	got := gwOutcomes(runGW(t, gwConfig, gwListing(t, nil), nil).Report)
	for _, k := range []string{"worker", "reader"} {
		a := `google_service_account.this["` + k + `"]`
		o := got[a]
		if o.status != "paired" || o.id != gwAccountID("app-"+k+"-1a2b") || o.node == "" || !strings.Contains(o.on, "<random_id.account_suffix.hex>") {
			t.Errorf("%s: %+v, want paired on its listed account", a, o)
		}
	}
	if o := got["random_id.account_suffix"]; o.status != "paired" || o.id != "Gis" {
		t.Errorf("random_id.account_suffix: %+v, want the import id read out of the names (Gis)", o)
	}
}

// Group A, status: an account type the listing lists, with no listed
// account fitting the name, is unmatched with the reason, never not_listed.
func TestPairingGoogleWalk_aListedKindWithNoFitIsUnmatched(t *testing.T) {
	got := gwOutcomes(runGW(t, gwConfig, gwListing(t, withAccounts("app-worker-old", "other")), nil).Report)
	for _, k := range []string{"worker", "reader"} {
		a := `google_service_account.this["` + k + `"]`
		o := got[a]
		if o.status != "unmatched" || !strings.Contains(o.reason, "The listing lists iam.googleapis.com/ServiceAccount") || !strings.Contains(o.reason, "no listed object's id fits it") {
			t.Errorf("%s: %+v, want unmatched: the kind is listed and nothing fits", a, o)
		}
	}
	if o := got["random_id.account_suffix"]; o.status == "paired" {
		t.Errorf("random_id.account_suffix paired with no name to read it from: %+v", o)
	}
}

// Two listed accounts fit one name: both are candidates, and that name
// pairs nothing. The other name fits one account whose suffix the first
// name's candidates include, so it pairs, and the suffix is read from it.
func TestPairingGoogleWalk_twoFitsAreCandidates(t *testing.T) {
	res := runGW(t, gwConfig, gwListing(t, withAccounts("app-worker-1a2b", "app-worker-3c4d", "app-reader-1a2b")), nil)
	got := gwOutcomes(res.Report)
	if o := got[`google_service_account.this["worker"]`]; o.status != "ambiguous" {
		t.Errorf("worker: %+v, want ambiguous between two fitting accounts", o)
	}
	for _, e := range res.Report.Ambiguous {
		if e.Address == `google_service_account.this["worker"]` && len(e.Candidates) != 2 {
			t.Errorf("worker's candidates: %d, want 2", len(e.Candidates))
		}
	}
	if o := got[`google_service_account.this["reader"]`]; o.status != "paired" || o.id != gwAccountID("app-reader-1a2b") {
		t.Errorf("reader: %+v, want paired", o)
	}
	if o := got["random_id.account_suffix"]; o.status != "paired" || o.id != "Gis" {
		t.Errorf("random_id.account_suffix: %+v, want Gis from the one paired name", o)
	}
}

// The suffix disagrees: each name fits one listed account, and the two
// fit different values of the one generated suffix. Neither pairs, and the
// suffix is derived from nothing.
func TestPairingGoogleWalk_aSuffixTheNamesDisagreeOnPairsNothing(t *testing.T) {
	got := gwOutcomes(runGW(t, gwConfig, gwListing(t, withAccounts("app-worker-1a2b", "app-reader-3c4d")), nil).Report)
	for _, k := range []string{"worker", "reader"} {
		a := `google_service_account.this["` + k + `"]`
		if o := got[a]; o.status != "ambiguous" || !strings.Contains(o.reason, "share random_id.account_suffix.hex") {
			t.Errorf("%s: %+v, want ambiguous: the names disagree on the suffix", a, o)
		}
	}
	if o := got["random_id.account_suffix"]; o.status == "paired" {
		t.Errorf("random_id.account_suffix paired from names that disagree: %+v", o)
	}
}

// Group B: an IAM member is a binding in its parent's policy, no asset. Its
// member names an account through a local value, so its id renders once the
// account pairs and its provider read gives the email; the paired account,
// reached through that local, places it in the listing's scope, and the
// provider's read of the binding confirms it. With no provider to read
// with, the email is never known, and the listing's coverage for every
// kind it does not name ("*", unsupported-kind) makes it cannot_tell.
func TestPairingGoogleWalk_aMemberPairsOnceItsAccountIsRead(t *testing.T) {
	want := gwProject + " roles/logging.logWriter serviceAccount:app-worker-1a2b@" + gwProject + ".iam.gserviceaccount.com"
	got := gwOutcomes(runGW(t, gwConfig, gwListing(t, nil), gwCloud()).Report)
	if o := got["google_project_iam_member.logs"]; o.status != "paired" || o.id != want || o.node != "" || !strings.Contains(o.on, "beside paired google_service_account.this") {
		t.Errorf("member: %+v, want paired beside a paired account on %q", o, want)
	}

	res := runGW(t, gwConfig, gwListing(t, nil), nil)
	if o := gwOutcomes(res.Report)["google_project_iam_member.logs"]; o.status != "cannot_tell" || !strings.Contains(o.reason, `"unsupported-kind"`) {
		t.Errorf("member with no provider read: %+v, want cannot_tell under the unsupported-kind coverage", o)
	}
	for _, c := range res.Report.CannotTell {
		if c.Address == "google_project_iam_member.logs" && (len(c.Kinds) != 1 || c.Kinds[0] != "*") {
			t.Errorf("member's kinds: %v, want [*]", c.Kinds)
		}
	}
}

// Group D: the bucket's name ends in its own suffix and pairs on the one
// listed bucket that fits, and that suffix's import id is read from it; the
// template, named through name_prefix, pairs on the one listed template
// whose name is the prefix and a provider's unique suffix. The provider's
// read confirms both.
func TestPairingGoogleWalk_aSuffixBucketAndAPrefixTemplatePair(t *testing.T) {
	got := gwOutcomes(runGW(t, gwConfig, gwListing(t, nil), gwCloud()).Report)
	if o := got["google_storage_bucket.uploads"]; o.status != "paired" || o.id != "app-uploads-0a1b2c3d" || o.node == "" {
		t.Errorf("bucket: %+v, want paired on its listed asset", o)
	}
	if o := got["random_id.uploads_suffix"]; o.status != "paired" || o.id != "ChssPQ" {
		t.Errorf("random_id.uploads_suffix: %+v, want ChssPQ", o)
	}
	tmpl := "projects/" + gwProject + "/global/instanceTemplates/app-api-20260101000000000000000001"
	if o := got["google_compute_instance_template.api"]; o.status != "paired" || o.id != tmpl || !strings.Contains(o.on, "name_prefix") {
		t.Errorf("template: %+v, want paired on its prefix", o)
	}
}

// A second template with the same prefix and the provider's suffix: two
// fit, and the prefix pairs neither.
func TestPairingGoogleWalk_twoTemplatesOnOnePrefixAreCandidates(t *testing.T) {
	v := gwListing(t, func(nodes []adoption.Node) []adoption.Node {
		return append(nodes, gwNode("compute.googleapis.com/InstanceTemplate", "global", "//compute.googleapis.com/projects/"+gwProject+"/global/instanceTemplates/app-api-20260102000000000000000002"))
	})
	if o := gwOutcomes(runGW(t, gwConfig, v, nil).Report)["google_compute_instance_template.api"]; o.status != "ambiguous" {
		t.Errorf("template: %+v, want ambiguous between two on one prefix", o)
	}
}

const gwParameterConfig = `
provider "google" {
  project = "example-project"
}

resource "google_parameter_manager_parameter" "limit" {
  for_each = toset(["email", "sms"])

  parameter_id = "app-${each.key}-limit"
}

resource "google_parameter_manager_parameter_version" "limit" {
  for_each = toset(["email", "sms"])

  parameter            = google_parameter_manager_parameter.limit[each.key].id
  parameter_version_id = "v1"
}
`

// Group D: each version names its own parameter by each.key, so only that
// parameter's one listed version is its candidate, and each pairs; the
// other parameter's version is no candidate of it.
func TestPairingGoogleWalk_aVersionIsListedUnderItsOwnParameter(t *testing.T) {
	v := gwListing(t, func(nodes []adoption.Node) []adoption.Node {
		for _, k := range []string{"email", "sms"} {
			param := "projects/" + gwProject + "/locations/global/parameters/app-" + k + "-limit"
			nodes = append(nodes,
				gwNode("parametermanager.googleapis.com/Parameter", "global", "//parametermanager.googleapis.com/"+param),
				gwNode("parametermanager.googleapis.com/ParameterVersion", "global", "//parametermanager.googleapis.com/"+param+"/versions/v1"))
		}
		return nodes
	})
	got := gwOutcomes(runGW(t, gwParameterConfig, v, nil).Report)
	for _, k := range []string{"email", "sms"} {
		a := `google_parameter_manager_parameter_version.limit["` + k + `"]`
		want := "projects/" + gwProject + "/locations/global/parameters/app-" + k + "-limit/versions/v1"
		if o := got[a]; o.status != "paired" || o.id != want || !strings.Contains(o.on, `google_parameter_manager_parameter.limit["`+k+`"]`) {
			t.Errorf("%s: %+v, want paired on %s under its own parameter", a, o, want)
		}
	}
}
