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
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// The small Azure estate (testdata/pairing-azure): ten blocks in one
// resource group, the subscription's Resource Graph listing as the lister
// wrote it, trimmed to each row's id, name, type, location and tags, and
// key.json, the id each block's state recorded after the stand-up. Six of
// the ten are in the listing (the group, and five in the Resources table);
// the storage container and the two queues are in no table, and the role
// assignment only in the authorization table, which this listing does not
// carry.

// azureKey is testdata/pairing-azure/key.json.
type azureKey struct {
	SubscriptionID string            `json:"subscription_id"`
	IDs            map[string]string `json:"ids"`
}

func readAzureKey(t *testing.T) azureKey {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "pairing-azure", "key.json"))
	if err != nil {
		t.Fatal(err)
	}
	var k azureKey
	if err := json.Unmarshal(raw, &k); err != nil {
		t.Fatal(err)
	}
	return k
}

// azureEstateSchemas is a schema for every type cfg declares, shaped as
// azurerm 5.10.0 serves it as far as identity reads it: every argument the
// block sets, in any module, every argument its row in the generated ARM id table reads
// (Required), its identity schema's attributes, a computed id, and tags.
func azureEstateSchemas(t *testing.T, cfg *configs.Config) map[string]providers.Schema {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "substrate", "azurerm-ids.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tab struct {
		Types []struct {
			Type       string `json:"type"`
			Components []struct {
				Attrs []string `json:"attrs"`
			} `json:"components"`
			IdentitySchema []string `json:"identity_schema"`
		} `json:"types"`
	}
	if err := json.Unmarshal(raw, &tab); err != nil {
		t.Fatal(err)
	}
	out := map[string]providers.Schema{}
	var resources []*configs.Resource
	cfg.DeepEach(func(c *configs.Config) {
		for _, rc := range c.Module.ManagedResources {
			resources = append(resources, rc)
		}
	})
	for _, rc := range resources {
		attrs := map[string]*configschema.Attribute{
			"id":   {Type: cty.String, Computed: true},
			"tags": {Type: cty.Map(cty.String), Optional: true},
		}
		body, _ := rc.Config.JustAttributes()
		for name := range body {
			if name != "tags" {
				attrs[name] = &configschema.Attribute{Type: cty.String, Optional: true}
			}
		}
		var ident *configschema.Object
		for _, row := range tab.Types {
			if row.Type != rc.Type {
				continue
			}
			for _, c := range row.Components {
				for _, a := range c.Attrs {
					attrs[a] = &configschema.Attribute{Type: cty.String, Required: true}
				}
			}
			if len(row.IdentitySchema) > 0 {
				ia := map[string]*configschema.Attribute{}
				for _, a := range row.IdentitySchema {
					ia[a] = &configschema.Attribute{Type: cty.String, Required: true}
				}
				ident = &configschema.Object{Nesting: configschema.NestingSingle, Attributes: ia}
			}
		}
		// Computed attributes a block reads off another.
		for _, a := range []string{"principal_id", "location"} {
			if _, ok := attrs[a]; !ok {
				attrs[a] = &configschema.Attribute{Type: cty.String, Computed: true}
			}
		}
		out[rc.Type] = providers.Schema{Block: &configschema.Block{Attributes: attrs}, IdentitySchema: ident}
	}
	return out
}

// azureListingVersion is the trimmed listing as one index version.
func azureListingVersion(t *testing.T) *adoption.IndexVersion {
	t.Helper()
	return azureListingWith(t, nil)
}

// azureListingWith is the listing with edit applied to its rows.
func azureListingWith(t *testing.T, edit func([]adoption.Node) []adoption.Node) *adoption.IndexVersion {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "pairing-azure", "listing.json"))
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

// azureConfig is the estate's code.
func azureConfig(t *testing.T) *configs.Config {
	t.Helper()
	files := map[string]string{}
	for _, name := range []string{"main.tf", "terraform.tf"} {
		src, err := os.ReadFile(filepath.Join("testdata", "pairing-azure", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(src)
	}
	return loadIDsConfig(t, files)
}

// azureData is what data.azurerm_client_config.current reads.
func azureData(k azureKey) map[string]cty.Value {
	return map[string]cty.Value{"data.azurerm_client_config.current": cty.ObjectVal(map[string]cty.Value{
		"subscription_id": cty.StringVal(k.SubscriptionID),
	})}
}

// pairingOutcome is one block's outcome in a pairing report.
type pairingOutcome struct {
	status, id, node, on, reason string
}

// outcomes is every block's outcome in rep, by address.
func outcomes(rep views.LiveImportPairingReport) map[string]pairingOutcome {
	out := map[string]pairingOutcome{}
	for _, p := range rep.Paired {
		out[p.Address] = pairingOutcome{status: "paired", id: p.ID, node: p.Node, on: p.On}
	}
	for _, i := range rep.Unmatched {
		out[i.Address] = pairingOutcome{status: "unmatched", reason: i.Reason}
	}
	for _, i := range rep.Ambiguous {
		out[i.Address] = pairingOutcome{status: "ambiguous", reason: i.Reason}
	}
	for _, i := range rep.NotListed {
		for _, a := range i.Addresses {
			out[a] = pairingOutcome{status: "not_listed", reason: i.Reason}
		}
	}
	return out
}

// runAzurePairing pairs the estate with the listing, every azurerm
// provider configuration taken to reach the listing's subscription.
func runAzurePairing(t *testing.T, cfg *configs.Config, k azureKey, schemas map[string]providers.Schema) *PairingResult {
	t.Helper()
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config:      cfg,
		Estate:      testEstate,
		Index:       azureListingVersion(t),
		IndexName:   "fixture",
		RootAccount: k.SubscriptionID,
		Providers: func(addr addrs.AbsProviderConfig) PairingProvider {
			return PairingProvider{Addr: addr, Name: addr.Provider.Type, Account: k.SubscriptionID}
		},
		Schemas:     schemas,
		DataResults: azureData(k),
		PairsPath:   "pairs.jsonl",
	})
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	return res
}

// Each of the ten blocks against the id its state recorded: the six the
// listing holds pair on their listed rows, the resource group through the
// containers table's spelling of its type; the storage container and the
// two queues, in no table, pair on the ids their configuration renders
// beside their paired parents; the role assignment, whose name is a GUID
// azurerm generates and whose row is in the authorization table, stays
// unmatched with that reason. -imports-out then writes nine import blocks
// with the state's ids.
func TestPairingAzure_smallEstateAgainstItsKey(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureConfig(t)
	schemas := azureEstateSchemas(t, cfg)
	res := runAzurePairing(t, cfg, k, schemas)
	got := outcomes(res.Report)

	listed := []string{
		"azurerm_resource_group.main", "azurerm_storage_account.data", "azurerm_servicebus_namespace.main",
		"azurerm_eventgrid_topic.events", "azurerm_log_analytics_workspace.app", "azurerm_user_assigned_identity.worker",
	}
	children := []string{"azurerm_storage_container.data", "azurerm_servicebus_queue.jobs", "azurerm_servicebus_queue.dead"}
	for _, a := range listed {
		o := got[a]
		if o.status != "paired" || o.id != k.IDs[a] || o.node == "" {
			t.Errorf("%s: %+v, want paired on its listed row with id %s", a, o, k.IDs[a])
		}
	}
	for _, a := range children {
		o := got[a]
		if o.status != "paired" || o.id != k.IDs[a] || o.node != "" || !strings.Contains(o.on, "beside paired") {
			t.Errorf("%s: %+v, want paired beside its parent on id %s", a, o, k.IDs[a])
		}
	}
	ra := got["azurerm_role_assignment.worker_jobs"]
	if ra.status == "paired" || !strings.Contains(ra.reason, "roleassignments") {
		t.Errorf("azurerm_role_assignment.worker_jobs: %+v, want it left out, the listing holding no role assignment row", ra)
	}
	for a, o := range got {
		t.Logf("%s\t%s\t%s\t%s", a, o.status, o.id, o.reason)
	}

	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(string(res.File)))
	if err != nil {
		t.Fatal(err)
	}
	cloud := &kubeCloud{schemas: schemas, live: map[string]bool{}}
	for a, id := range k.IDs {
		cloud.live[strings.SplitN(a, ".", 2)[0]+"/"+id] = true
	}
	rat, rdiags := RatifyPairs(context.Background(), PairsRequest{
		Request:     Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
		Pairs:       pf,
		Imports:     true,
		DataResults: azureData(k),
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
	want := map[string]string{}
	for _, a := range append(listed, children...) {
		want[a] = k.IDs[a]
	}
	compareImports(t, "azure", imports, want, rat)
}

// The listing's casing of an ARM id is not the one written: ARM compares
// ids without case, and the provider keeps the casing its own id builds.
func TestPairingAzure_caseOfTheListedIDIsNotWritten(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureConfig(t)
	v := azureListingVersion(t)
	for i := range v.Nodes {
		v.Nodes[i].NativeID = strings.ToLower(v.Nodes[i].NativeID)
	}
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: v, IndexName: "fixture", RootAccount: k.SubscriptionID,
		Providers: func(addr addrs.AbsProviderConfig) PairingProvider {
			return PairingProvider{Addr: addr, Name: addr.Provider.Type, Account: k.SubscriptionID}
		},
		Schemas: azureEstateSchemas(t, cfg), DataResults: azureData(k), PairsPath: "pairs.jsonl",
	})
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	o := outcomes(res.Report)["azurerm_storage_account.data"]
	if o.status != "paired" || o.id != k.IDs["azurerm_storage_account.data"] {
		t.Errorf("storage account: %+v, want paired with the configuration's casing %s", o, k.IDs["azurerm_storage_account.data"])
	}
}

// Two blocks that render one child id pair neither on it, and a child
// whose parent is no block of the folder pairs only on its provider's read,
// which a run with no provider does not make.
func TestPairingAzure_childNeedsOneRendererAndAPairedParent(t *testing.T) {
	k := readAzureKey(t)
	src, err := os.ReadFile(filepath.Join("testdata", "pairing-azure", "main.tf.txt"))
	if err != nil {
		t.Fatal(err)
	}
	tf, err := os.ReadFile(filepath.Join("testdata", "pairing-azure", "terraform.tf.txt"))
	if err != nil {
		t.Fatal(err)
	}
	extra := `
resource "azurerm_servicebus_queue" "twin" {
  name         = "jobs"
  namespace_id = azurerm_servicebus_namespace.main.id
}

resource "azurerm_storage_container" "orphan" {
  name               = "data"
  storage_account_id = "/subscriptions/${data.azurerm_client_config.current.subscription_id}/resourceGroups/elsewhere/providers/Microsoft.Storage/storageAccounts/other"
}
`
	cfg := loadIDsConfig(t, map[string]string{"main.tf": string(src) + extra, "terraform.tf": string(tf)})
	res := runAzurePairing(t, cfg, k, azureEstateSchemas(t, cfg))
	got := outcomes(res.Report)
	for _, a := range []string{"azurerm_servicebus_queue.jobs", "azurerm_servicebus_queue.twin"} {
		if o := got[a]; o.status == "paired" {
			t.Errorf("%s paired on an id another block renders: %+v", a, o)
		}
	}
	if o := got["azurerm_storage_container.orphan"]; o.status == "paired" || !strings.Contains(o.reason, "the provider's read of that id confirms it") {
		t.Errorf("a child whose parent is no block of the folder, with no provider to read it: %+v", o)
	}
	if o := got["azurerm_servicebus_queue.dead"]; o.status != "paired" {
		t.Errorf("an unrelated child: %+v", o)
	}
}

// A parent paired by a hand line, once its provider's read finds it, is a
// parent like a listing pair: the Service Bus queues and the storage
// container pair beside the namespace and the storage account a person
// answered. Without the data source read the two parents' names do not
// render, which is the walk that found this.
func TestPairingAzure_handPairedParentPlacesItsChildren(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureConfig(t)
	schemas := azureEstateSchemas(t, cfg)
	cloud := &kubeCloud{schemas: schemas, live: map[string]bool{}}
	for a, id := range k.IDs {
		cloud.live[strings.SplitN(a, ".", 2)[0]+"/"+id] = true
	}
	hand := `{"pairs":"v1"}
{"address":"azurerm_servicebus_namespace.main","id":"` + k.IDs["azurerm_servicebus_namespace.main"] + `","from":"hand"}
{"address":"azurerm_storage_account.data","id":"` + k.IDs["azurerm_storage_account.data"] + `","from":"hand"}
`
	req := PairingRequest{
		Config: cfg, Estate: testEstate, Index: azureListingVersion(t), IndexName: "fixture", RootAccount: k.SubscriptionID,
		Providers: func(addr addrs.AbsProviderConfig) PairingProvider {
			return PairingProvider{Addr: addr, Name: addr.Provider.Type, Account: k.SubscriptionID}
		},
		Schemas: schemas, PairsPath: "pairs.jsonl", Existing: []byte(hand),
	}
	children := []string{"azurerm_storage_container.data", "azurerm_servicebus_queue.jobs", "azurerm_servicebus_queue.dead"}

	// Without a provider to read with, nothing confirms the hand lines.
	res, diags := PairDeclared(context.Background(), req)
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	for _, a := range children {
		if o := outcomes(res.Report)[a]; o.status == "paired" {
			t.Errorf("no provider: %s %+v, want it not paired on an unconfirmed hand parent", a, o)
		}
	}

	req.Live = &fakeProviders{provider: cloud.provider()}
	res, diags = PairDeclared(context.Background(), req)
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	got := outcomes(res.Report)
	for _, a := range children {
		o := got[a]
		if o.status != "paired" || o.id != k.IDs[a] || !strings.Contains(o.on, "beside paired") {
			t.Errorf("%s: %+v, want paired beside its hand-paired parent on id %s", a, o, k.IDs[a])
		}
	}
}

// roleAssignmentRows adds Resource Graph's authorization rows the walk saw
// (synthetic GUIDs, the fixture's subscription): the estate's assignment on
// the jobs queue, one at subscription scope for a person, and, when twin is
// set, a second assignment of another role to the same principal on the
// same queue. The identity's row carries its principalId, as Resource
// Graph's does.
func roleAssignmentRows(k azureKey, twin bool) func([]adoption.Node) []adoption.Node {
	const principal = "17c219c9-0000-4000-8000-000000000001"
	sub := "/subscriptions/" + k.SubscriptionID
	row := func(scope, guid, role, who string) adoption.Node {
		table := scope + "/providers/Microsoft.Authorization/RoleAssignments/" + guid
		facts, _ := json.Marshal(map[string]any{"cloudIds": []map[string]string{
			{"kind": "provider-id", "value": table},
			{"kind": "import-id", "value": scope + "/providers/Microsoft.Authorization/roleAssignments/" + guid},
		}})
		return adoption.Node{
			ID: "azure/" + k.SubscriptionID + "/global/microsoft.authorization%2Froleassignments/" + table, Kind: "microsoft.authorization/roleassignments",
			Lexicon: "azure", ListedType: "microsoft.authorization/roleassignments", Location: "global", NativeID: table, PhysicalID: table,
			Attrs: map[string]any{"id": table, "name": guid, "properties": map[string]any{
				"principalId": who, "roleDefinitionId": "/providers/Microsoft.Authorization/RoleDefinitions/" + role, "scope": scope,
			}},
			Facts: facts,
		}
	}
	return func(nodes []adoption.Node) []adoption.Node {
		for i := range nodes {
			if nodes[i].NativeID == k.IDs["azurerm_user_assigned_identity.worker"] {
				if nodes[i].Attrs == nil {
					nodes[i].Attrs = map[string]any{}
				}
				nodes[i].Attrs["properties"] = map[string]any{"principalId": principal}
			}
		}
		queue := k.IDs["azurerm_servicebus_queue.jobs"]
		nodes = append(nodes,
			row(queue, "f01b1a75-0000-4000-8000-000000000002", "4f6d3b9b-027b-4f4c-9142-0e5a2a2247e0", principal),
			row(sub, "64027ea9-0000-4000-8000-000000000003", "8e3af657-a8ff-443c-a75c-2fe8c4bcb635", "62d26485-0000-4000-8000-000000000004"),
		)
		if twin {
			nodes = append(nodes, row(queue, "a1b2c3d4-0000-4000-8000-000000000005", "090c5cfd-751d-490a-894a-3ce6f1109419", principal))
		}
		return nodes
	}
}

// The role assignment is joined to the listing's authorization rows and
// paired on its scope (the paired queue's id) and its principal (read off
// the paired identity's row), with the import id in the provider's
// spelling, roleAssignments, never the table's RoleAssignments. A second
// row of the same scope and principal, which its role_definition_name
// cannot tell apart from a row's roleDefinitionId, leaves it ambiguous.
func TestPairingAzure_roleAssignmentPairsOnScopeAndPrincipal(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureConfig(t)
	schemas := azureEstateSchemas(t, cfg)
	run := func(twin bool) pairingOutcome {
		res, diags := PairDeclared(context.Background(), PairingRequest{
			Config: cfg, Estate: testEstate, Index: azureListingWith(t, roleAssignmentRows(k, twin)), IndexName: "fixture", RootAccount: k.SubscriptionID,
			Providers: func(addr addrs.AbsProviderConfig) PairingProvider {
				return PairingProvider{Addr: addr, Name: addr.Provider.Type, Account: k.SubscriptionID}
			},
			Schemas: schemas, DataResults: azureData(k), PairsPath: "pairs.jsonl",
		})
		if diags.HasErrors() {
			t.Fatal(diags.Err())
		}
		return outcomes(res.Report)["azurerm_role_assignment.worker_jobs"]
	}
	o := run(false)
	want := k.IDs["azurerm_servicebus_queue.jobs"] + "/providers/Microsoft.Authorization/roleAssignments/f01b1a75-0000-4000-8000-000000000002"
	if o.status != "paired" || o.id != want {
		t.Errorf("role assignment: %+v, want paired with %s", o, want)
	}
	if strings.Contains(o.id, "RoleAssignments") {
		t.Errorf("role assignment id %s carries the table's spelling", o.id)
	}
	if o := run(true); o.status != "ambiguous" || !strings.Contains(o.reason, "role_definition_id") {
		t.Errorf("two rows on one scope and principal: %+v, want ambiguous naming role_definition_id", o)
	}
}

// A type its provider answers it takes no import of is reported so, from
// that answer, whatever the type: its pair is undone with the provider's
// words and no "pair it by hand", since no pair can adopt it. The other
// children still pair.
func TestPairingAzure_aTypeItsProviderTakesNoImportOfSaysSo(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureConfig(t)
	schemas := azureEstateSchemas(t, cfg)
	cloud := &kubeCloud{schemas: schemas, live: map[string]bool{}}
	for a, id := range k.IDs {
		cloud.live[strings.SplitN(a, ".", 2)[0]+"/"+id] = true
	}
	p := cloud.provider()
	imp := p.ImportResourceStateFn
	p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
		if r.TypeName == "azurerm_storage_container" {
			var diags tfdiags.Diagnostics
			diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, "resource azurerm_storage_container doesn't support import", ""))
			return providers.ImportResourceStateResponse{Diagnostics: diags}
		}
		return imp(r)
	}
	hand := `{"pairs":"v1"}
{"address":"azurerm_servicebus_namespace.main","id":"` + k.IDs["azurerm_servicebus_namespace.main"] + `","from":"hand"}
{"address":"azurerm_storage_account.data","id":"` + k.IDs["azurerm_storage_account.data"] + `","from":"hand"}
`
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: azureListingVersion(t), IndexName: "fixture", RootAccount: k.SubscriptionID,
		Providers: func(addr addrs.AbsProviderConfig) PairingProvider {
			return PairingProvider{Addr: addr, Name: addr.Provider.Type, Account: k.SubscriptionID}
		},
		Schemas: schemas, Live: &fakeProviders{provider: p}, PairsPath: "pairs.jsonl", Existing: []byte(hand),
	})
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	got := outcomes(res.Report)
	if o := got["azurerm_storage_container.data"]; o.status != "unmatched" || !strings.Contains(o.reason, "takes no import") || strings.Contains(o.reason, "by hand") {
		t.Errorf("container: %+v, want unmatched as taking no import", o)
	}
	if o := got["azurerm_servicebus_queue.jobs"]; o.status != "paired" {
		t.Errorf("queue: %+v, want paired", o)
	}
}
