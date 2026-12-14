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

// Custom role definitions are rows of the authorization table. A block
// pairs with the one row whose role name is its name and whose assignable
// scopes hold its scope. Its import id is the id table's
// `{scope}/providers/Microsoft.Authorization/roleDefinitions/{roleDefinitionId}|{scope}`
// (parse.RoleDefinitionId splits it at the pinned azurerm) with the row's
// GUID: for a role at a subscription, the id terraform keeps in state for
// the role it created, which none of the row's cloud ids spells, since
// the table and ARM both list the role without its scope. A role
// assignment whose role_definition_id reads a paired definition is
// matched on it.

const roleDefConfig = `
data "azurerm_client_config" "current" {}

resource "azurerm_resource_group" "main" {
  name     = "cs1-rg"
  location = "eastus2"
}

resource "azurerm_role_definition" "reader" {
  name  = "cs1-reader"
  scope = "/subscriptions/${data.azurerm_client_config.current.subscription_id}"
}

resource "azurerm_role_definition" "ops" {
  name  = "cs1-ops"
  scope = azurerm_resource_group.main.id
}

resource "azurerm_role_assignment" "reader" {
  scope              = azurerm_resource_group.main.id
  principal_id       = "00000000-0000-4000-8000-0000000000a1"
  role_definition_id = azurerm_role_definition.reader.role_definition_resource_id
}
`

const (
	readerGUID  = "00000000-0000-4000-8000-0000000000c1"
	opsGUID     = "00000000-0000-4000-8000-0000000000c2"
	otherGUID   = "00000000-0000-4000-8000-0000000000c3"
	builtinGUID = "00000000-0000-4000-8000-0000000000c4"
	principalA1 = "00000000-0000-4000-8000-0000000000a1"
)

// roleDefRow is a custom role definition row as the lister writes it: the
// id as the table spells it, and ARM's spelling as the import id.
func roleDefRow(k azureKey, guid, roleName string, scopes ...string) adoption.Node {
	table := "/providers/Microsoft.Authorization/RoleDefinitions/" + guid
	facts, _ := json.Marshal(map[string]any{"cloudIds": []map[string]string{
		{"kind": "provider-id", "value": table},
		{"kind": "provider-id", "value": strings.ToLower(table)},
		{"kind": "import-id", "value": "/providers/Microsoft.Authorization/roleDefinitions/" + guid},
	}})
	assignable := make([]any, len(scopes))
	for i, s := range scopes {
		assignable[i] = s
	}
	n := azureRow(k, "microsoft.authorization/roledefinitions", table, map[string]any{
		"roleName": roleName, "type": "CustomRole", "assignableScopes": assignable,
	})
	n.Location = "global"
	n.ID = "azure/" + k.SubscriptionID + "/global/microsoft.authorization%2Froledefinitions/" + table
	n.Attrs["location"] = "global"
	n.Facts = facts
	return n
}

// roleAssignmentRow is a role assignment row on scope for principal and the
// role definition guid.
func roleAssignmentRow(k azureKey, scope, guid, principal, role string) adoption.Node {
	table := scope + "/providers/Microsoft.Authorization/RoleAssignments/" + guid
	facts, _ := json.Marshal(map[string]any{"cloudIds": []map[string]string{
		{"kind": "provider-id", "value": table},
		{"kind": "import-id", "value": scope + "/providers/Microsoft.Authorization/roleAssignments/" + guid},
	}})
	n := azureRow(k, "microsoft.authorization/roleassignments", table, map[string]any{
		"principalId": principal, "scope": scope, "roleDefinitionId": "/providers/Microsoft.Authorization/RoleDefinitions/" + role,
	})
	n.Facts = facts
	return n
}

// roleDefSchemas is the fixture's schemas with a role definition's as
// azurerm serves it: role_definition_id optional and computed (a GUID
// azurerm generates when it is left out), and the resource id computed.
func roleDefSchemas(t *testing.T, cfg *configs.Config) map[string]providers.Schema {
	t.Helper()
	schemas := azureEstateSchemas(t, cfg)
	s := schemas["azurerm_role_definition"]
	attrs := map[string]*configschema.Attribute{}
	for k, v := range s.Block.Attributes {
		attrs[k] = v
	}
	attrs["role_definition_id"] = &configschema.Attribute{Type: cty.String, Optional: true, Computed: true}
	attrs["role_definition_resource_id"] = &configschema.Attribute{Type: cty.String, Computed: true}
	s.Block = &configschema.Block{Attributes: attrs}
	schemas["azurerm_role_definition"] = s
	return schemas
}

// pairRoleDefs pairs cfg with the fixture's listing plus rows, under
// coverage when it is set.
func pairRoleDefs(t *testing.T, cfg *configs.Config, k azureKey, rows []adoption.Node, coverage []adoption.CoverageEntry) map[string]pairingOutcome {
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
	f.Nodes = append(f.Nodes, rows...)
	if coverage != nil {
		f.Coverage = coverage
	}
	data, _, _, err := adoption.EncodeIndexVersion(f.Scope, f.Source, f.ObservedAt, f.Coverage, f.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	index, err := adoption.ParseIndexVersion(data)
	if err != nil {
		t.Fatal(err)
	}
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: index, IndexName: "fixture", RootAccount: k.SubscriptionID,
		Providers: func(addr addrs.AbsProviderConfig) PairingProvider {
			return PairingProvider{Addr: addr, Name: addr.Provider.Type, Account: k.SubscriptionID}
		},
		Schemas: roleDefSchemas(t, cfg), DataResults: azureData(k), PairsPath: "pairs.jsonl",
	})
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	got := outcomes(res.Report)
	for _, st := range res.Report.CannotTell {
		got[st.Address] = pairingOutcome{status: "cannot_tell", reason: st.Reason}
	}
	for a, o := range got {
		t.Logf("%s\t%s\t%s\t%s\t%s", a, o.status, o.id, o.on, o.reason)
	}
	return got
}

func TestPairingAzure_roleDefinition(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureFixtureConfig(t, map[string]string{"main.tf": roleDefConfig})
	sub := "/subscriptions/" + k.SubscriptionID
	rg := sub + "/resourceGroups/cs1-rg"
	importID := func(guid, scope string) string {
		return scope + "/providers/Microsoft.Authorization/roleDefinitions/" + guid + "|" + scope
	}
	// The id terraform's own state holds for a custom role created at a
	// subscription, spelled out rather than built by importID.
	if want := "/subscriptions/" + k.SubscriptionID + "/providers/Microsoft.Authorization/roleDefinitions/" + readerGUID + "|/subscriptions/" + k.SubscriptionID; importID(readerGUID, sub) != want {
		t.Fatalf("importID spells %s, terraform's state holds %s", importID(readerGUID, sub), want)
	}

	t.Run("one fit pairs, and an assignment on it pairs exactly", func(t *testing.T) {
		got := pairRoleDefs(t, cfg, k, []adoption.Node{
			roleDefRow(k, readerGUID, "cs1-reader", sub),
			roleDefRow(k, opsGUID, "cs1-ops", rg),
			// The same principal on the same scope under a built-in role:
			// only the role definition tells the two assignments apart.
			roleAssignmentRow(k, rg, "00000000-0000-4000-8000-0000000000d1", principalA1, readerGUID),
			roleAssignmentRow(k, rg, "00000000-0000-4000-8000-0000000000d2", principalA1, builtinGUID),
		}, nil)
		if o := got["azurerm_role_definition.reader"]; o.status != "paired" || o.id != importID(readerGUID, sub) {
			t.Errorf("reader: %+v, want paired on %s", o, importID(readerGUID, sub))
		}
		if o := got["azurerm_role_definition.ops"]; o.status != "paired" || o.id != importID(opsGUID, rg) {
			t.Errorf("ops: %+v, want paired on %s", o, importID(opsGUID, rg))
		}
		want := rg + "/providers/Microsoft.Authorization/roleAssignments/00000000-0000-4000-8000-0000000000d1"
		if o := got["azurerm_role_assignment.reader"]; o.status != "paired" || o.id != want {
			t.Errorf("assignment: %+v, want paired on %s", o, want)
		}
	})

	t.Run("the same role name in two scopes picks by scope", func(t *testing.T) {
		got := pairRoleDefs(t, cfg, k, []adoption.Node{
			roleDefRow(k, opsGUID, "cs1-ops", rg),
			roleDefRow(k, otherGUID, "cs1-ops", sub+"/resourceGroups/other-rg"),
		}, nil)
		if o := got["azurerm_role_definition.ops"]; o.status != "paired" || o.id != importID(opsGUID, rg) {
			t.Errorf("ops: %+v, want paired on %s", o, importID(opsGUID, rg))
		}
	})

	t.Run("two fits are candidates", func(t *testing.T) {
		got := pairRoleDefs(t, cfg, k, []adoption.Node{
			roleDefRow(k, opsGUID, "cs1-ops", rg),
			roleDefRow(k, otherGUID, "CS1-OPS", rg, sub),
		}, nil)
		if o := got["azurerm_role_definition.ops"]; o.status != "ambiguous" || !strings.Contains(o.reason, "role_definition_id") {
			t.Errorf("ops: %+v, want ambiguous naming role_definition_id", o)
		}
	})

	t.Run("no row, the kind listed", func(t *testing.T) {
		got := pairRoleDefs(t, cfg, k, nil, []adoption.CoverageEntry{
			{ListedType: "*", Location: "*", Verdict: "listed"},
			{ListedType: "microsoft.authorization/roledefinitions", Location: "*", Verdict: "listed"},
		})
		// The listing read the kind and holds no row of it: nothing listed
		// is this block's object.
		if o := got["azurerm_role_definition.ops"]; o.status != "unmatched" || !strings.Contains(o.reason, "No listed microsoft.authorization/roledefinitions row matches") {
			t.Errorf("ops: %+v, want unmatched, the kind listed and no row matching", o)
		}
	})

	t.Run("no row, the kind not observed", func(t *testing.T) {
		got := pairRoleDefs(t, cfg, k, nil, []adoption.CoverageEntry{
			{ListedType: "*", Location: "*", Verdict: "listed"},
			{ListedType: "microsoft.authorization/roledefinitions", Location: "*", Verdict: "denied", Detail: "the query was refused"},
		})
		if o := got["azurerm_role_definition.ops"]; o.status != "cannot_tell" || !strings.Contains(o.reason, "denied") {
			t.Errorf("ops: %+v, want cannot_tell with the coverage verdict", o)
		}
	})
}
