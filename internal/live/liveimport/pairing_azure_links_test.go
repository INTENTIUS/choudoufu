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

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// azureRow is a Resource Graph row of the fixture's subscription for the ARM
// id id, in the shape the lister writes; props, when set, are its
// properties.
func azureRow(k azureKey, listedType, id string, props map[string]any) adoption.Node {
	name := id[strings.LastIndex(id, "/")+1:]
	attrs := map[string]any{"id": id, "name": name, "type": listedType, "location": "eastus2", "subscriptionId": k.SubscriptionID}
	if props != nil {
		attrs["properties"] = props
	}
	return adoption.Node{
		ID:   "azure/" + k.SubscriptionID + "/eastus2/" + strings.ReplaceAll(listedType, "/", "%2F") + "/" + id,
		Kind: listedType, Lexicon: "azure", ListedType: listedType, Location: "eastus2",
		NativeID: id, PhysicalID: id, Attrs: attrs, Tags: map[string]string{},
	}
}

// azureFixtureConfig loads the files in files beside the small estate's
// terraform.tf.
func azureFixtureConfig(t *testing.T, files map[string]string) *configs.Config {
	t.Helper()
	tf, err := os.ReadFile(filepath.Join("testdata", "pairing-azure", "terraform.tf.txt"))
	if err != nil {
		t.Fatal(err)
	}
	files["terraform.tf"] = string(tf)
	return loadIDsConfig(t, files)
}

func pairAzureFixture(t *testing.T, cfg *configs.Config, k azureKey, edit func([]adoption.Node) []adoption.Node) map[string]pairingOutcome {
	t.Helper()
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: azureListingWith(t, edit), IndexName: "fixture", RootAccount: k.SubscriptionID,
		Providers: func(addr addrs.AbsProviderConfig) PairingProvider {
			return PairingProvider{Addr: addr, Name: addr.Provider.Type, Account: k.SubscriptionID}
		},
		Schemas: azureEstateSchemas(t, cfg), DataResults: azureData(k), PairsPath: "pairs.jsonl",
	})
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	got := outcomes(res.Report)
	for a, o := range got {
		t.Logf("%s\t%s\t%s\t%s\t%s", a, o.status, o.id, o.on, o.reason)
	}
	return got
}

const azureTierModule = `
variable "name" { type = string }
variable "resource_group_name" { type = string }
variable "location" { type = string }
variable "virtual_network_name" { type = string }
variable "subnets" { type = map(string) }
variable "service_endpoints" {
  type    = list(string)
  default = []
}

resource "azurerm_subnet" "this" {
  for_each = var.subnets

  name                 = each.key
  resource_group_name  = var.resource_group_name
  virtual_network_name = var.virtual_network_name
  address_prefixes     = [each.value]

  dynamic "service_endpoint" {
    for_each = var.service_endpoints

    content {
      service = service_endpoint.value
    }
  }
}

resource "azurerm_route_table" "this" {
  name                = "${var.name}-rt"
  resource_group_name = var.resource_group_name
  location            = var.location
}

resource "azurerm_subnet_route_table_association" "this" {
  for_each = azurerm_subnet.this

  subnet_id      = each.value.id
  route_table_id = azurerm_route_table.this.id
}
`

// A subnet declared in a module, whose virtual network is the caller's
// argument, pairs beside the caller's paired virtual network: a variable of
// the module refers, through the call, to the block the caller passes. A
// dynamic block's iterator is never taken for a parent. Each subnet's route
// table association is imported by the subnet's id, which the id table's
// grammar says is the linked subnet's, so the two render one id and both
// pair, each as its own type. A module call whose arguments refer to no
// block of the folder renders an id only its provider's read can confirm,
// and with no provider configured it stays unpaired.
func TestPairingAzure_moduleSubnetsAndTheirAssociations(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureFixtureConfig(t, map[string]string{
		"main.tf": `
data "azurerm_client_config" "current" {}

resource "azurerm_resource_group" "main" {
  name     = "cs1-rg"
  location = "eastus2"
}

resource "azurerm_virtual_network" "main" {
  name                = "cs1-vnet"
  resource_group_name = azurerm_resource_group.main.name
  location            = azurerm_resource_group.main.location
  address_space       = ["10.0.0.0/16"]
}

module "edge" {
  source               = "./tier"
  name                 = "cs1-edge"
  resource_group_name  = azurerm_resource_group.main.name
  location             = azurerm_resource_group.main.location
  virtual_network_name = azurerm_virtual_network.main.name
  subnets              = { web = "10.0.1.0/24", ingress = "10.0.2.0/24" }
  service_endpoints    = ["Microsoft.Storage"]
}

module "elsewhere" {
  source               = "./tier"
  name                 = "cs1-far"
  resource_group_name  = "far-rg"
  location             = "eastus2"
  virtual_network_name = "far-vnet"
  subnets              = { apps = "10.9.1.0/24" }
}
`,
		"tier/main.tf": azureTierModule,
	})
	rg := "/subscriptions/" + k.SubscriptionID + "/resourceGroups/cs1-rg"
	vnet := rg + "/providers/Microsoft.Network/virtualNetworks/cs1-vnet"
	rt := rg + "/providers/Microsoft.Network/routeTables/cs1-edge-rt"
	got := pairAzureFixture(t, cfg, k, func(nodes []adoption.Node) []adoption.Node {
		return append(nodes,
			azureRow(k, "microsoft.network/virtualnetworks", vnet, nil),
			azureRow(k, "microsoft.network/routetables", rt, nil),
		)
	})

	if o := got["azurerm_virtual_network.main"]; o.status != "paired" || o.id != vnet {
		t.Fatalf("virtual network: %+v, want paired on %s", o, vnet)
	}
	if o := got["module.edge.azurerm_route_table.this"]; o.status != "paired" || o.id != rt {
		t.Fatalf("route table: %+v, want paired on %s", o, rt)
	}
	for _, key := range []string{"web", "ingress"} {
		subnet := vnet + "/subnets/" + key
		sa := `module.edge.azurerm_subnet.this["` + key + `"]`
		if o := got[sa]; o.status != "paired" || o.id != subnet || !strings.Contains(o.on, "beside paired") {
			t.Errorf("%s: %+v, want paired beside the caller's virtual network on %s", sa, o, subnet)
		}
		aa := `module.edge.azurerm_subnet_route_table_association.this["` + key + `"]`
		if o := got[aa]; o.status != "paired" || o.id != subnet || !strings.Contains(o.on, "beside paired") {
			t.Errorf("%s: %+v, want paired on its subnet's id %s", aa, o, subnet)
		}
	}
	far := `module.elsewhere.azurerm_subnet.this["apps"]`
	o := got[far]
	if o.status == "paired" || !strings.Contains(o.reason, "the provider's read of that id confirms it") {
		t.Errorf("%s: %+v, want it unpaired, left to a provider's read no provider here makes", far, o)
	}
	if strings.Contains(o.reason, "service_endpoint") {
		t.Errorf("%s: the reason names a dynamic block's iterator as a parent: %s", far, o.reason)
	}
}

// Two blocks of one association type that render one id are still two
// claims on one object, and neither pairs.
func TestPairingAzure_twoAssociationsOfOneTypeOnOneSubnetPairNeither(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureFixtureConfig(t, map[string]string{
		"main.tf": `
data "azurerm_client_config" "current" {}

resource "azurerm_resource_group" "main" {
  name     = "cs1-rg"
  location = "eastus2"
}

resource "azurerm_virtual_network" "main" {
  name                = "cs1-vnet"
  resource_group_name = azurerm_resource_group.main.name
  location            = azurerm_resource_group.main.location
  address_space       = ["10.0.0.0/16"]
}

resource "azurerm_subnet" "web" {
  name                 = "web"
  resource_group_name  = azurerm_resource_group.main.name
  virtual_network_name = azurerm_virtual_network.main.name
  address_prefixes     = ["10.0.1.0/24"]
}

resource "azurerm_route_table" "a" {
  name                = "cs1-a-rt"
  resource_group_name = azurerm_resource_group.main.name
  location            = azurerm_resource_group.main.location
}

resource "azurerm_subnet_route_table_association" "a" {
  subnet_id      = azurerm_subnet.web.id
  route_table_id = azurerm_route_table.a.id
}

resource "azurerm_subnet_route_table_association" "b" {
  subnet_id      = azurerm_subnet.web.id
  route_table_id = azurerm_route_table.a.id
}
`,
	})
	rg := "/subscriptions/" + k.SubscriptionID + "/resourceGroups/cs1-rg"
	vnet := rg + "/providers/Microsoft.Network/virtualNetworks/cs1-vnet"
	got := pairAzureFixture(t, cfg, k, func(nodes []adoption.Node) []adoption.Node {
		return append(nodes,
			azureRow(k, "microsoft.network/virtualnetworks", vnet, nil),
			azureRow(k, "microsoft.network/routetables", rg+"/providers/Microsoft.Network/routeTables/cs1-a-rt", nil),
		)
	})
	if o := got["azurerm_subnet.web"]; o.status != "paired" {
		t.Errorf("subnet: %+v, want paired", o)
	}
	for _, a := range []string{"azurerm_subnet_route_table_association.a", "azurerm_subnet_route_table_association.b"} {
		if o := got[a]; o.status == "paired" {
			t.Errorf("%s paired on an id another block of its type renders: %+v", a, o)
		}
	}
}

// A role assignment whose principal is read off an identity named by an
// index its own instance computes (this[each.value.identity]) pairs on the
// principal the paired identity's row carries. One whose role definition
// is a block the listing holds no row of is matched without it: its scope
// and principal pick one row.
func TestPairingAzure_roleAssignmentReadsAnIdentityByComputedKey(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureFixtureConfig(t, map[string]string{
		"main.tf": `
data "azurerm_client_config" "current" {}

locals {
  assignments = {
    worker-custom = { identity = "worker", custom = "reader" }
    builder-read  = { identity = "builder", role = "Reader" }
  }
}

resource "azurerm_resource_group" "main" {
  name     = "cs1-rg"
  location = "eastus2"
}

resource "azurerm_user_assigned_identity" "this" {
  for_each = toset(["worker", "builder"])

  name                = "cs1-${each.key}"
  resource_group_name = azurerm_resource_group.main.name
  location            = azurerm_resource_group.main.location
}

resource "azurerm_role_definition" "this" {
  for_each = toset(["reader"])

  name  = "cs1-${each.key}"
  scope = "/subscriptions/${data.azurerm_client_config.current.subscription_id}"
}

resource "azurerm_role_assignment" "custom" {
  for_each = { for k, a in local.assignments : k => a if can(a.custom) }

  scope              = azurerm_resource_group.main.id
  principal_id       = azurerm_user_assigned_identity.this[each.value.identity].principal_id
  role_definition_id = azurerm_role_definition.this[each.value.custom].role_definition_resource_id
}

resource "azurerm_role_assignment" "builtin" {
  for_each = { for k, a in local.assignments : k => a if can(a.role) }

  scope                = azurerm_resource_group.main.id
  principal_id         = azurerm_user_assigned_identity.this[each.value.identity].principal_id
  role_definition_name = each.value.role
}
`,
	})
	rg := "/subscriptions/" + k.SubscriptionID + "/resourceGroups/cs1-rg"
	const (
		workerPrincipal  = "00000000-0000-4000-8000-0000000000a1"
		builderPrincipal = "00000000-0000-4000-8000-0000000000a2"
		workerGUID       = "00000000-0000-4000-8000-0000000000b1"
		builderGUID      = "00000000-0000-4000-8000-0000000000b2"
	)
	assignment := func(guid, who string) adoption.Node {
		table := rg + "/providers/Microsoft.Authorization/RoleAssignments/" + guid
		facts, _ := json.Marshal(map[string]any{"cloudIds": []map[string]string{
			{"kind": "provider-id", "value": table},
			{"kind": "import-id", "value": rg + "/providers/Microsoft.Authorization/roleAssignments/" + guid},
		}})
		n := azureRow(k, "microsoft.authorization/roleassignments", table, map[string]any{
			"principalId": who, "scope": rg, "roleDefinitionId": "/providers/Microsoft.Authorization/RoleDefinitions/00000000-0000-4000-8000-0000000000c1",
		})
		n.Facts = facts
		return n
	}
	idOf := func(name string) string {
		return rg + "/providers/Microsoft.ManagedIdentity/userAssignedIdentities/" + name
	}
	got := pairAzureFixture(t, cfg, k, func(nodes []adoption.Node) []adoption.Node {
		for i := range nodes {
			if nodes[i].NativeID == idOf("cs1-worker") {
				nodes[i].Attrs["properties"] = map[string]any{"principalId": workerPrincipal}
			}
		}
		return append(nodes,
			azureRow(k, "microsoft.managedidentity/userassignedidentities", idOf("cs1-builder"), map[string]any{"principalId": builderPrincipal}),
			assignment(workerGUID, workerPrincipal),
			assignment(builderGUID, builderPrincipal),
		)
	})
	want := map[string]string{
		`azurerm_role_assignment.custom["worker-custom"]`: rg + "/providers/Microsoft.Authorization/roleAssignments/" + workerGUID,
		`azurerm_role_assignment.builtin["builder-read"]`: rg + "/providers/Microsoft.Authorization/roleAssignments/" + builderGUID,
	}
	for a, id := range want {
		if o := got[a]; o.status != "paired" || o.id != id {
			t.Errorf("%s: %+v, want paired on %s", a, o, id)
		}
	}
}

// An association whose subnet is a module's output renders its id once the
// module's subnet is paired and read: it then pairs beside its paired
// security group, and the subnet, its route table association and it are
// three objects on one id.
func TestPairingAzure_associationThroughAModuleOutputPairsOnceTheSubnetIsRead(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureFixtureConfig(t, map[string]string{
		"main.tf": `
data "azurerm_client_config" "current" {}

resource "azurerm_resource_group" "main" {
  name     = "cs1-rg"
  location = "eastus2"
}

resource "azurerm_virtual_network" "main" {
  name                = "cs1-vnet"
  resource_group_name = azurerm_resource_group.main.name
  location            = azurerm_resource_group.main.location
  address_space       = ["10.0.0.0/16"]
}

resource "azurerm_network_security_group" "internal" {
  name                = "cs1-nsg"
  resource_group_name = azurerm_resource_group.main.name
  location            = azurerm_resource_group.main.location
}

module "edge" {
  source               = "./tier"
  name                 = "cs1-edge"
  resource_group_name  = azurerm_resource_group.main.name
  location             = azurerm_resource_group.main.location
  virtual_network_name = azurerm_virtual_network.main.name
  subnets              = { web = "10.0.1.0/24" }
}

resource "azurerm_subnet_network_security_group_association" "web" {
  subnet_id                 = module.edge.subnet_ids["web"]
  network_security_group_id = azurerm_network_security_group.internal.id
}
`,
		"tier/main.tf": azureTierModule + `
output "subnet_ids" {
  value = { for key, subnet in azurerm_subnet.this : key => subnet.id }
}
`,
	})
	rg := "/subscriptions/" + k.SubscriptionID + "/resourceGroups/cs1-rg"
	vnet := rg + "/providers/Microsoft.Network/virtualNetworks/cs1-vnet"
	nsg := rg + "/providers/Microsoft.Network/networkSecurityGroups/cs1-nsg"
	rt := rg + "/providers/Microsoft.Network/routeTables/cs1-edge-rt"
	subnet := vnet + "/subnets/web"
	schemas := azureEstateSchemas(t, cfg)
	cloud := &kubeCloud{schemas: schemas, live: map[string]bool{}}
	for _, obj := range []string{
		"azurerm_resource_group/" + rg, "azurerm_virtual_network/" + vnet, "azurerm_network_security_group/" + nsg, "azurerm_route_table/" + rt,
		"azurerm_subnet/" + subnet, "azurerm_subnet_route_table_association/" + subnet, "azurerm_subnet_network_security_group_association/" + subnet,
	} {
		cloud.live[obj] = true
	}
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, IndexName: "fixture", RootAccount: k.SubscriptionID,
		Index: azureListingWith(t, func(nodes []adoption.Node) []adoption.Node {
			return append(nodes,
				azureRow(k, "microsoft.network/virtualnetworks", vnet, nil),
				azureRow(k, "microsoft.network/routetables", rt, nil),
				azureRow(k, "microsoft.network/networksecuritygroups", nsg, nil),
			)
		}),
		Providers: func(addr addrs.AbsProviderConfig) PairingProvider {
			return PairingProvider{Addr: addr, Name: addr.Provider.Type, Account: k.SubscriptionID}
		},
		Schemas: schemas, DataResults: azureData(k), PairsPath: "pairs.jsonl", Live: &fakeProviders{provider: cloud.provider()},
	})
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	got := outcomes(res.Report)
	for _, a := range []string{
		`module.edge.azurerm_subnet.this["web"]`,
		`module.edge.azurerm_subnet_route_table_association.this["web"]`,
		"azurerm_subnet_network_security_group_association.web",
	} {
		if o := got[a]; o.status != "paired" || o.id != subnet {
			t.Errorf("%s: %+v, want paired on %s", a, o, subnet)
		}
	}
}
