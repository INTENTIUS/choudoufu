// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"strings"
	"testing"

	"github.com/intentius/choudoufu/pkg/adoption"
)

// azureSuffixConfig is a storage account named by a fixed text and a
// random_string suffix, in the small estate's resource group.
const azureSuffixConfig = `
resource "azurerm_resource_group" "main" {
  name     = "cs1-rg"
  location = "eastus2"
}

resource "random_string" "sfx" {
  length  = 6
  special = false
  upper   = false
}

resource "azurerm_storage_account" "uploads" {
  name                     = "upl${random_string.sfx.result}"
  resource_group_name      = azurerm_resource_group.main.name
  location                 = azurerm_resource_group.main.location
  account_tier             = "Standard"
  account_replication_type = "LRS"
}
`

func azureAccountID(k azureKey, name string) string {
	return "/subscriptions/" + k.SubscriptionID + "/resourceGroups/cs1-rg/providers/Microsoft.Storage/storageAccounts/" + name
}

// withStorageAccounts is the listing with the named storage accounts added.
func withStorageAccounts(k azureKey, names ...string) func([]adoption.Node) []adoption.Node {
	return func(nodes []adoption.Node) []adoption.Node {
		for _, n := range names {
			nodes = append(nodes, azureRow(k, "microsoft.storage/storageaccounts", azureAccountID(k, n), nil))
		}
		return nodes
	}
}

// A storage account's name ends in a random suffix, so its id does not
// render; the part that does (the subscription its provider reaches, and
// the resource group's name, read off the group's block) fixes a pattern, exactly one listed account
// fits it, and the account pairs on that row. The suffix's import id is
// then read out of the paired name. The estate's other accounts, named
// otherwise, fit nothing.
func TestPairingAzure_aSuffixNamedAccountPairsOnTheOneRowThatFits(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureFixtureConfig(t, map[string]string{"main.tf": azureSuffixConfig})
	got := pairAzureFixture(t, cfg, k, withStorageAccounts(k, "uplx7k2q9"))
	o := got["azurerm_storage_account.uploads"]
	if o.status != "paired" || !strings.EqualFold(o.id, azureAccountID(k, "uplx7k2q9")) || !strings.Contains(o.on, "<random_string.sfx.result>") {
		t.Errorf("storage account: %+v, want paired on the one fitting row", o)
	}
	if o := got["random_string.sfx"]; o.status != "paired" || o.id != "x7k2q9" {
		t.Errorf("random_string.sfx: %+v, want x7k2q9 read out of the paired name", o)
	}
}

// Two listed accounts fit the pattern: both are candidates, and nothing
// pairs, the suffix included.
func TestPairingAzure_twoRowsFittingASuffixNameAreCandidates(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureFixtureConfig(t, map[string]string{"main.tf": azureSuffixConfig})
	got := pairAzureFixture(t, cfg, k, withStorageAccounts(k, "uplx7k2q9", "upla1b2c3"))
	if o := got["azurerm_storage_account.uploads"]; o.status != "ambiguous" {
		t.Errorf("storage account: %+v, want ambiguous between two fitting rows", o)
	}
	if o := got["random_string.sfx"]; o.status == "paired" {
		t.Errorf("random_string.sfx paired with no one name to read it from: %+v", o)
	}
}
