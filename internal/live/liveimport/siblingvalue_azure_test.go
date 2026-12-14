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
	"github.com/intentius/choudoufu/pkg/adoption"
)

// Shape B: a role assignment whose scope reads another resource of the
// folder through its for_each, in the two forms the Azure walk met. The
// small Azure estate (testdata/pairing-azure) with these beside it:
//
//   - scope = each.value over a local map of module outputs, each a queue's
//     id in the queue module;
//   - scope = each.value.scope over an inline map whose values read a
//     queue's id.
//
// Both pair on the scope read from the paired queue, and say so.

const siblingAzureExtra = `
module "orders_queue" {
  source       = "./queue"
  name         = "orders-worker"
  namespace_id = azurerm_servicebus_namespace.main.id
}

locals {
  worker_queues = {
    orders-worker = module.orders_queue.id
  }
}

resource "azurerm_role_assignment" "handler_send" {
  for_each = local.worker_queues

  scope                = each.value
  role_definition_name = "Azure Service Bus Data Sender"
  principal_id         = "00000000-0000-0000-0000-000000000001"
  principal_type       = "ServicePrincipal"
}

resource "azurerm_role_assignment" "inline" {
  for_each = {
    dead = {
      scope     = azurerm_servicebus_queue.dead.id
      principal = "00000000-0000-0000-0000-000000000001"
    }
  }

  scope                = each.value.scope
  role_definition_name = "Azure Service Bus Data Receiver"
  principal_id         = each.value.principal
  principal_type       = "ServicePrincipal"
}
`

const siblingAzureQueueModule = `
variable "name" {
  type = string
}

variable "namespace_id" {
  type = string
}

resource "azurerm_servicebus_queue" "main" {
  name         = var.name
  namespace_id = var.namespace_id
}

output "id" {
  value = azurerm_servicebus_queue.main.id
}
`

func TestSiblingValues_azureRoleAssignmentScopeThroughForEach(t *testing.T) {
	k := readAzureKey(t)
	files := map[string]string{"queue/main.tf": siblingAzureQueueModule}
	for _, name := range []string{"main.tf", "terraform.tf"} {
		src, err := os.ReadFile(filepath.Join("testdata", "pairing-azure", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(src)
	}
	files["main.tf"] += siblingAzureExtra
	cfg := loadIDsConfig(t, files)
	schemas := azureEstateSchemas(t, cfg)

	const principal = "00000000-0000-0000-0000-000000000001"
	namespace := k.IDs["azurerm_servicebus_namespace.main"]
	ordersQueue := namespace + "/queues/orders-worker"
	deadQueue := k.IDs["azurerm_servicebus_queue.dead"]
	assignment := func(scope, guid string) string {
		return scope + "/providers/Microsoft.Authorization/roleAssignments/" + guid
	}
	sendID := assignment(ordersQueue, "00000000-0000-0000-0000-000000000011")
	inlineID := assignment(deadQueue, "00000000-0000-0000-0000-000000000012")

	rows := func(nodes []adoption.Node) []adoption.Node {
		row := func(scope, guid string) adoption.Node {
			table := scope + "/providers/Microsoft.Authorization/RoleAssignments/" + guid
			facts, _ := json.Marshal(map[string]any{"cloudIds": []map[string]string{
				{"kind": "provider-id", "value": table},
				{"kind": "import-id", "value": assignment(scope, guid)},
			}})
			return adoption.Node{
				ID: "azure/" + k.SubscriptionID + "/global/microsoft.authorization%2Froleassignments/" + table, Kind: "microsoft.authorization/roleassignments",
				Lexicon: "azure", ListedType: "microsoft.authorization/roleassignments", Location: "global", NativeID: table, PhysicalID: table,
				Attrs: map[string]any{"id": table, "name": guid, "properties": map[string]any{
					"principalId": principal, "roleDefinitionId": "/providers/Microsoft.Authorization/RoleDefinitions/00000000-0000-0000-0000-0000000000aa", "scope": scope,
				}},
				Facts: facts,
			}
		}
		// One assignment on each queue, and one for the same principal on
		// the namespace, which only the scope tells apart.
		return append(nodes,
			row(ordersQueue, "00000000-0000-0000-0000-000000000011"),
			row(deadQueue, "00000000-0000-0000-0000-000000000012"),
			row(namespace, "00000000-0000-0000-0000-000000000013"),
		)
	}

	cloud := &kubeCloud{schemas: schemas, live: map[string]bool{}}
	for a, id := range k.IDs {
		cloud.live[strings.SplitN(a, ".", 2)[0]+"/"+id] = true
	}
	cloud.live["azurerm_servicebus_queue/"+ordersQueue] = true
	cloud.live["azurerm_role_assignment/"+sendID] = true
	cloud.live["azurerm_role_assignment/"+inlineID] = true

	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: azureListingWith(t, rows), IndexName: "fixture", RootAccount: k.SubscriptionID,
		Providers: func(addr addrs.AbsProviderConfig) PairingProvider {
			return PairingProvider{Addr: addr, Name: addr.Provider.Type, Account: k.SubscriptionID}
		},
		Schemas: schemas, DataResults: azureData(k), PairsPath: "pairs.jsonl",
		Live: &fakeProviders{provider: cloud.provider()},
	})
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	got := outcomes(res.Report)
	if o := got["module.orders_queue.azurerm_servicebus_queue.main"]; o.status != "paired" || o.id != ordersQueue {
		t.Fatalf("the module's queue: %+v, want paired with %s", o, ordersQueue)
	}
	for addr, want := range map[string]struct{ id, rests string }{
		`azurerm_role_assignment.handler_send["orders-worker"]`: {sendID, "module.orders_queue.azurerm_servicebus_queue.main"},
		`azurerm_role_assignment.inline["dead"]`:                {inlineID, "azurerm_servicebus_queue.dead"},
	} {
		o := got[addr]
		if o.status != "paired" || o.id != want.id {
			t.Errorf("%s: %+v, want paired with %s", addr, o, want.id)
			continue
		}
		if !strings.Contains(o.on, "scope (read from paired "+want.rests+")") {
			t.Errorf("%s paired on %q, want its scope read from paired %s", addr, o.on, want.rests)
		}
	}
}
