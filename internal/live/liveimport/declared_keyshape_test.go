// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"testing"

	"github.com/intentius/choudoufu/internal/addrs"
)

// The Azure estate's shapes: a for_each whose keys are static and whose
// values read resources or a required variable no run gave. The keys are
// known from configuration, so the instances are declared, and the
// arguments that do not read each.value still render.
const keyShapeModule = `
variable "subnets" {
  type = map(object({ cidr = string }))
}
variable "vnet" { type = string }
resource "azurerm_subnet" "this" {
  for_each             = var.subnets
  name                 = each.key
  virtual_network_name = var.vnet
  address_prefixes     = [each.value.cidr]
}
resource "azurerm_route_table" "this" { name = "rt" }
resource "azurerm_subnet_route_table_association" "this" {
  for_each       = azurerm_subnet.this
  subnet_id      = each.value.id
  route_table_id = azurerm_route_table.this.id
}
`

const keyShapeRoot = `
variable "vpc_cidr" { type = string }
resource "azurerm_virtual_network" "main" { name = "vnet" }
module "private_subnets" {
  source = "./modules/tier"
  vnet   = azurerm_virtual_network.main.name
  subnets = {
    apps = { cidr = cidrsubnet(var.vpc_cidr, 8, 10) }
    data = { cidr = cidrsubnet(var.vpc_cidr, 8, 11) }
  }
}
resource "azurerm_key_vault" "orders" { name = "kv" }
module "orders_queue" {
  source  = "./modules/tier"
  vnet    = "x"
  subnets = {}
}
locals {
  worker_queues = {
    orders-worker    = azurerm_key_vault.orders.id
    shipments-worker = module.orders_queue.subnet_ids
  }
  settings = {
    "orders-queue" = azurerm_key_vault.orders.name
    "orders-table" = azurerm_key_vault.orders.id
  }
}
resource "azurerm_role_assignment" "handler_send" {
  for_each = local.worker_queues
  scope    = each.value
  role_definition_name = "Sender"
}
resource "azurerm_role_assignment" "this" {
  for_each = {
    deployer       = { scope = azurerm_key_vault.orders.id, role = "Officer" }
    orders-handler = { scope = azurerm_key_vault.orders.id, role = "User" }
  }
  scope                = each.value.scope
  role_definition_name = each.value.role
}
resource "azurerm_key_vault_secret" "setting" {
  for_each = local.settings
  name     = each.key
  value    = each.value
}
`

func TestCheckDeclared_forEachKeysKnownByShape(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{
		"main.tf":              keyShapeRoot,
		"modules/tier/main.tf": keyShapeModule,
		"modules/tier/outs.tf": `output "subnet_ids" { value = { for k, s in azurerm_subnet.this : k => s.id } }`,
	})
	declared := []string{
		`module.private_subnets.azurerm_subnet.this["apps"]`,
		`module.private_subnets.azurerm_subnet.this["data"]`,
		`module.private_subnets.azurerm_subnet_route_table_association.this["apps"]`,
		`module.private_subnets.azurerm_subnet_route_table_association.this["data"]`,
		`azurerm_role_assignment.handler_send["orders-worker"]`,
		`azurerm_role_assignment.handler_send["shipments-worker"]`,
		`azurerm_role_assignment.this["deployer"]`,
		`azurerm_role_assignment.this["orders-handler"]`,
		`azurerm_key_vault_secret.setting["orders-queue"]`,
		`azurerm_key_vault_secret.setting["orders-table"]`,
	}
	for _, a := range declared {
		addr, diags := addrs.ParseAbsResourceInstanceStr(a)
		if diags.HasErrors() {
			t.Fatal(diags.Err())
		}
		if got := CheckDeclared(context.Background(), cfg, addr); got.Verdict != Declared {
			t.Errorf("%s: %s %s", a, got.Verdict, got.Reason)
		}
	}
	// A key the shape does not have is undeclared, never a guess.
	for _, a := range []string{
		`module.private_subnets.azurerm_subnet_route_table_association.this["web"]`,
		`azurerm_role_assignment.this["other"]`,
	} {
		addr, _ := addrs.ParseAbsResourceInstanceStr(a)
		if got := CheckDeclared(context.Background(), cfg, addr); got.Verdict != Undeclared {
			t.Errorf("%s: %s, want undeclared", a, got.Verdict)
		}
	}
	// The pairing's forward expansion lists the same instances.
	insts, und := expandDeclared(context.Background(), cfg)
	have := map[string]bool{}
	for _, i := range insts {
		have[i.Addr.String()] = true
	}
	for _, a := range declared {
		if !have[a] {
			t.Errorf("expansion lacks %s; undetermined: %+v", a, und)
		}
	}
}
