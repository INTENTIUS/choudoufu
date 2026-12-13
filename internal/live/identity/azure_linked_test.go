// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package identity

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
)

// A subnet and the two associations imported by its id (the id table's
// composite rows of one part) render one ARM id and are three objects: no
// duplicate-identity refusal. Two associations of one type on one subnet
// are still one object declared twice.
func TestAzureLinkedIDIsNotTheLinkedObject(t *testing.T) {
	schemas := map[string]providers.Schema{
		"azurerm_subnet": {
			Block: azurermSchema("name", "resource_group_name", "virtual_network_name").Block,
			IdentitySchema: &configschema.Object{Nesting: configschema.NestingSingle, Attributes: map[string]*configschema.Attribute{
				"name":                 {Type: cty.String, Required: true},
				"resource_group_name":  {Type: cty.String, Required: true},
				"subscription_id":      {Type: cty.String, Required: true},
				"virtual_network_name": {Type: cty.String, Required: true},
			}},
		},
		"azurerm_subnet_route_table_association":            azurermSchema("subnet_id", "route_table_id"),
		"azurerm_subnet_network_security_group_association": azurermSchema("subnet_id", "network_security_group_id"),
	}
	resolve := func(body string) string {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(`
terraform {
  required_providers {
    azurerm = { source = "hashicorp/azurerm" }
  }
}
resource "azurerm_subnet" "web" {
  name                 = "web"
  resource_group_name  = "rg"
  virtual_network_name = "vnet"
}
`+body), 0o600); err != nil {
			t.Fatal(err)
		}
		_, diags := ResolveWith(context.Background(), loadConfig(t, dir, nil), Context{Schemas: schemas})
		if diags.HasErrors() {
			return diags.Err().Error()
		}
		return ""
	}
	if errs := resolve(`
resource "azurerm_subnet_route_table_association" "web" {
  subnet_id      = azurerm_subnet.web.id
  route_table_id = "/subscriptions/` + azureSub + `/resourceGroups/rg/providers/Microsoft.Network/routeTables/rt"
}
resource "azurerm_subnet_network_security_group_association" "web" {
  subnet_id                 = azurerm_subnet.web.id
  network_security_group_id = "/subscriptions/` + azureSub + `/resourceGroups/rg/providers/Microsoft.Network/networkSecurityGroups/nsg"
}
`); errs != "" {
		t.Errorf("a subnet and its associations refused: %s", errs)
	}
	errs := resolve(`
resource "azurerm_subnet_route_table_association" "a" {
  subnet_id      = azurerm_subnet.web.id
  route_table_id = "/subscriptions/` + azureSub + `/resourceGroups/rg/providers/Microsoft.Network/routeTables/rt"
}
resource "azurerm_subnet_route_table_association" "b" {
  subnet_id      = azurerm_subnet.web.id
  route_table_id = "/subscriptions/` + azureSub + `/resourceGroups/rg/providers/Microsoft.Network/routeTables/rt"
}
`)
	if !strings.Contains(errs, "Two resources with the same identity") || !strings.Contains(errs, "azurerm_subnet_route_table_association.a") {
		t.Errorf("errors = %q, want the duplicate-identity refusal for two associations of one type", errs)
	}
}
