// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// The shapes of a six-root Azure estate's data, messaging and app roots,
// recovered cold with their state gone: role assignments whose principal is
// another root's output read through terraform_remote_state and whose scope
// is a block of the same folder, Key Vault secrets whose id the server
// mints, and a Service Bus subscription on another root's topic. Every id
// here is a placeholder.

const (
	appPrincipalHandler  = "00000000-0000-0000-0000-0000000000a1"
	appPrincipalInstance = "00000000-0000-0000-0000-0000000000a2"
	appDeployer          = "00000000-0000-0000-0000-0000000000a3"
	appRoleDefinition    = "/providers/Microsoft.Authorization/RoleDefinitions/00000000-0000-0000-0000-0000000000aa"
	// appSecretValue is what the fake vault holds in every secret. It must
	// appear in no report, pairs file or log line.
	appSecretValue = "placeholder-secret-value-7f3c"
	appSecretVer   = "0000000000000000000000000000abcd"
)

// azureAppRemote is what reading identity's and messaging's state through
// terraform_remote_state gives: the outputs, each the object its state
// file records.
func azureAppRemote(k azureKey) map[string]cty.Value {
	messagingRG := "/subscriptions/" + k.SubscriptionID + "/resourceGroups/qfl-prod-messaging"
	namespace := messagingRG + "/providers/Microsoft.ServiceBus/namespaces/qfl-prod-bus"
	return map[string]cty.Value{
		"data.terraform_remote_state.identity": cty.ObjectVal(map[string]cty.Value{
			"outputs": cty.ObjectVal(map[string]cty.Value{
				"principal_ids": cty.ObjectVal(map[string]cty.Value{
					"orders-handler": cty.StringVal(appPrincipalHandler),
					"app-instance":   cty.StringVal(appPrincipalInstance),
				}),
			}),
		}),
		"data.terraform_remote_state.messaging": cty.ObjectVal(map[string]cty.Value{
			"outputs": cty.ObjectVal(map[string]cty.Value{
				"topic_ids": cty.ObjectVal(map[string]cty.Value{
					"order-events":    cty.StringVal(namespace + "/topics/order-events"),
					"shipment-events": cty.StringVal(namespace + "/topics/shipment-events"),
				}),
			}),
		}),
	}
}

// azureAppData is the client configuration's read and the remote states.
func azureAppData(k azureKey, remote bool) map[string]cty.Value {
	out := map[string]cty.Value{"data.azurerm_client_config.current": cty.ObjectVal(map[string]cty.Value{
		"subscription_id": cty.StringVal(k.SubscriptionID),
		"tenant_id":       cty.StringVal("00000000-0000-0000-0000-0000000000ee"),
		"object_id":       cty.StringVal(appDeployer),
	})}
	if remote {
		for a, v := range azureAppRemote(k) {
			out[a] = v
		}
	}
	return out
}

// assignmentRow is a row of Resource Graph's authorization table for an
// assignment of principal on scope.
func assignmentRow(k azureKey, scope, principal, guid string) adoption.Node {
	table := scope + "/providers/Microsoft.Authorization/RoleAssignments/" + guid
	facts, _ := json.Marshal(map[string]any{"cloudIds": []map[string]string{
		{"kind": "provider-id", "value": table},
		{"kind": "import-id", "value": assignmentID(scope, guid)},
	}})
	return adoption.Node{
		ID: "azure/" + k.SubscriptionID + "/global/microsoft.authorization%2Froleassignments/" + table, Kind: "microsoft.authorization/roleassignments",
		Lexicon: "azure", ListedType: "microsoft.authorization/roleassignments", Location: "global", NativeID: table, PhysicalID: table,
		Attrs: map[string]any{"id": table, "name": guid, "properties": map[string]any{
			"principalId": principal, "roleDefinitionId": appRoleDefinition, "scope": scope,
		}},
		Facts: facts,
	}
}

func assignmentID(scope, guid string) string {
	return scope + "/providers/Microsoft.Authorization/roleAssignments/" + guid
}

// appCloud is the live objects behind the fixture's provider: the import
// and read of every id in live, and the Key Vault secret data source,
// which answers a secret's current version and its value as azurerm does.
type appCloud struct {
	kubeCloud
	secrets map[string]bool // vault name + "/" + secret name
	reads   int
}

func (c *appCloud) provider() *tofu.MockProvider {
	p := c.kubeCloud.provider()
	p.GetProviderSchemaResponse.DataSources = map[string]providers.Schema{
		"azurerm_key_vault_secret": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":             {Type: cty.String, Computed: true},
			"name":           {Type: cty.String, Required: true},
			"key_vault_id":   {Type: cty.String, Required: true},
			"version":        {Type: cty.String, Optional: true},
			"value":          {Type: cty.String, Computed: true, Sensitive: true},
			"versionless_id": {Type: cty.String, Computed: true},
		}}},
	}
	p.ReadDataSourceFn = func(r providers.ReadDataSourceRequest) (resp providers.ReadDataSourceResponse) {
		c.reads++
		vaultID := r.Config.GetAttr("key_vault_id").AsString()
		vault := vaultID[strings.LastIndex(vaultID, "/")+1:]
		name := r.Config.GetAttr("name").AsString()
		if !c.secrets[vault+"/"+name] {
			resp.Diagnostics = resp.Diagnostics.Append(errors.New("KeyVault Secret " + name + " does not exist"))
			return resp
		}
		base := "https://" + vault + ".vault.azure.net/secrets/" + name
		resp.State = cty.ObjectVal(map[string]cty.Value{
			"id":             cty.StringVal(base + "/" + appSecretVer),
			"name":           cty.StringVal(name),
			"key_vault_id":   cty.StringVal(vaultID),
			"version":        cty.StringVal(appSecretVer),
			"value":          cty.StringVal(appSecretValue),
			"versionless_id": cty.StringVal(base),
		})
		return resp
	}
	read := p.ReadResourceFn
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		got := read(r)
		if r.TypeName != "azurerm_key_vault_secret" || got.NewState.IsNull() {
			return got
		}
		// The resource's read returns the value too.
		vals := got.NewState.AsValueMap()
		vals["value"] = cty.StringVal(appSecretValue)
		got.NewState = cty.ObjectVal(vals)
		return got
	}
	return p
}

// pairAzureApp pairs cfg with the fixture listing and rows, reading
// through cloud, with log lines captured.
func pairAzureApp(t *testing.T, cfg *configs.Config, k azureKey, rows []adoption.Node, data map[string]cty.Value, cloud *appCloud, unread, after map[string]string) (*PairingResult, map[string]pairingOutcome, string) {
	t.Helper()
	var logs bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(prev)
	req := PairingRequest{
		Config: cfg, Estate: testEstate, Index: azureListingWith(t, func(nodes []adoption.Node) []adoption.Node { return append(nodes, rows...) }),
		IndexName: "fixture", RootAccount: k.SubscriptionID,
		Providers: func(addr addrs.AbsProviderConfig) PairingProvider {
			return PairingProvider{Addr: addr, Name: addr.Provider.Type, Account: k.SubscriptionID}
		},
		Schemas: cloud.schemas, DataResults: data, PairsPath: "pairs.jsonl",
		DataUnread: unread, DataUnreadAfter: after,
	}
	if cloud != nil {
		req.Live = &fakeProviders{provider: cloud.provider()}
	}
	res, diags := PairDeclared(context.Background(), req)
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	got := outcomes(res.Report)
	for a, o := range got {
		t.Logf("%s\t%s\t%s\t%s\t%s", a, o.status, o.id, o.on, o.reason)
	}
	return res, got, logs.String()
}

const azureAppDataRoot = `
data "azurerm_client_config" "current" {}

data "terraform_remote_state" "identity" {
  backend = "local"

  config = {
    path = "../identity/terraform.tfstate"
  }
}

locals {
  identity   = data.terraform_remote_state.identity.outputs
  containers = toset(["raw", "curated"])
}

resource "azurerm_resource_group" "data" {
  name     = "qfl-prod-data"
  location = "eastus2"
}

resource "azurerm_storage_account" "lake" {
  name                     = "qflprodlake"
  resource_group_name      = azurerm_resource_group.data.name
  location                 = azurerm_resource_group.data.location
  account_tier             = "Standard"
  account_replication_type = "LRS"
}

resource "azurerm_storage_container" "this" {
  for_each = local.containers

  name               = each.key
  storage_account_id = azurerm_storage_account.lake.id
}

resource "azurerm_role_assignment" "curated_reader" {
  scope                = azurerm_storage_container.this["curated"].id
  role_definition_name = "Storage Blob Data Reader"
  principal_id         = local.identity.principal_ids["orders-handler"]
  principal_type       = "ServicePrincipal"
}
`

// data's curated_reader: its principal_id is identity's output, read
// through terraform_remote_state and a local, and indexed by key. The
// remote state is no part of any id, so the demands pairing makes ask for
// it only because the principal_id a row is matched on reads it. Read, the
// assignment pairs on its scope (the curated container, same folder) and
// its principal; unread, it is the walk's line, "its principal_id argument
// is not known from configuration and the data sources read".
func TestPairingAzureApp_principalFromAnotherRootsState(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureFixtureConfig(t, map[string]string{"main.tf": azureAppDataRoot})

	demands := PairingDataDemands(cfg, azureListingVersion(t).Substrate())
	var remote *PairingDataSource
	for i, d := range demands {
		if d.Resource.String() == "data.terraform_remote_state.identity" {
			remote = &demands[i]
		}
	}
	if remote == nil {
		t.Fatalf("pairing does not ask for identity's remote state: %+v", demands)
	}
	if !strings.Contains(remote.NeededBy, "azurerm_role_assignment.curated_reader's principal_id") {
		t.Errorf("the remote state is asked for %q, want curated_reader's principal_id", remote.NeededBy)
	}

	rg := "/subscriptions/" + k.SubscriptionID + "/resourceGroups/qfl-prod-data"
	account := rg + "/providers/Microsoft.Storage/storageAccounts/qflprodlake"
	curated := account + "/blobServices/default/containers/curated"
	raw := account + "/blobServices/default/containers/raw"
	want := assignmentID(curated, "00000000-0000-0000-0000-000000000c01")
	rows := []adoption.Node{
		azureRow(k, "microsoft.resources/subscriptions/resourcegroups", rg, nil),
		azureRow(k, "microsoft.storage/storageaccounts", account, nil),
		assignmentRow(k, curated, appPrincipalHandler, "00000000-0000-0000-0000-000000000c01"),
		// The same principal on the raw container, and another principal
		// on the curated one: only both arguments tell the right row.
		assignmentRow(k, raw, appPrincipalHandler, "00000000-0000-0000-0000-000000000c02"),
		assignmentRow(k, curated, appPrincipalInstance, "00000000-0000-0000-0000-000000000c03"),
	}
	cloud := &appCloud{kubeCloud: kubeCloud{schemas: azureEstateSchemas(t, cfg), live: map[string]bool{}}}
	for _, id := range []string{rg, account, curated, raw} {
		cloud.live[azureTypeOf(id)+"/"+id] = true
	}
	cloud.live["azurerm_role_assignment/"+want] = true

	_, got, _ := pairAzureApp(t, cfg, k, rows, azureAppData(k, true), cloud, nil, nil)
	o := got["azurerm_role_assignment.curated_reader"]
	if o.status != "paired" || o.id != want {
		t.Fatalf("curated_reader: %+v, want paired with %s", o, want)
	}
	if !strings.Contains(o.on, "principal_id") || !strings.Contains(o.on, "scope") {
		t.Errorf("curated_reader paired on %q, want its scope and principal_id", o.on)
	}

	// Without the remote state's read: the walk's report.
	_, got, _ = pairAzureApp(t, cfg, k, rows, azureAppData(k, false), cloud, nil, nil)
	if o := got["azurerm_role_assignment.curated_reader"]; o.status == "paired" || !strings.Contains(o.reason, "principal_id argument is not known from configuration and the data sources read") {
		t.Errorf("curated_reader with identity's state unread: %+v", o)
	}
}

// azureTypeOf is the fixture's azurerm type for an id it lists.
func azureTypeOf(id string) string {
	switch {
	case strings.Contains(id, "/containers/"):
		return "azurerm_storage_container"
	case strings.Contains(id, "/storageAccounts/"):
		return "azurerm_storage_account"
	case strings.Contains(id, "/vaults/"):
		return "azurerm_key_vault"
	case strings.Contains(id, "/registries/"):
		return "azurerm_container_registry"
	case strings.Contains(id, "/queues/"):
		return "azurerm_servicebus_queue"
	case strings.Contains(id, "/namespaces/"):
		return "azurerm_servicebus_namespace"
	}
	return "azurerm_resource_group"
}

const azureAppMessagingRoot = `
data "terraform_remote_state" "identity" {
  backend = "local"

  config = {
    path = "../identity/terraform.tfstate"
  }
}

locals {
  identity = data.terraform_remote_state.identity.outputs

  worker_queues = {
    orders-worker    = module.orders_queue.id
    shipments-worker = module.shipments_queue.id
  }
}

resource "azurerm_resource_group" "messaging" {
  name     = "qfl-prod-messaging"
  location = "eastus2"
}

resource "azurerm_servicebus_namespace" "main" {
  name                = "qfl-prod-bus"
  resource_group_name = azurerm_resource_group.messaging.name
  location            = azurerm_resource_group.messaging.location
  sku                 = "Standard"
}

module "orders_queue" {
  source       = "./queue"
  name         = "orders-worker"
  namespace_id = azurerm_servicebus_namespace.main.id
}

module "shipments_queue" {
  source       = "./queue"
  name         = "shipments-worker"
  namespace_id = azurerm_servicebus_namespace.main.id
}

resource "azurerm_role_assignment" "handler_send" {
  for_each = local.worker_queues

  scope                = each.value
  role_definition_name = "Azure Service Bus Data Sender"
  principal_id         = local.identity.principal_ids["orders-handler"]
  principal_type       = "ServicePrincipal"
}
`

// messaging's handler_send: scope each.value over a local of module
// outputs (each a queue of this folder), principal from identity's state.
// Both instances pair.
func TestPairingAzureApp_messagingHandlerSend(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureFixtureConfig(t, map[string]string{"main.tf": azureAppMessagingRoot, "queue/main.tf": siblingAzureQueueModule})

	rg := "/subscriptions/" + k.SubscriptionID + "/resourceGroups/qfl-prod-messaging"
	namespace := rg + "/providers/Microsoft.ServiceBus/namespaces/qfl-prod-bus"
	want := map[string]string{}
	var rows []adoption.Node
	rows = append(rows, azureRow(k, "microsoft.resources/subscriptions/resourcegroups", rg, nil), azureRow(k, "microsoft.servicebus/namespaces", namespace, nil))
	cloud := &appCloud{kubeCloud: kubeCloud{schemas: azureEstateSchemas(t, cfg), live: map[string]bool{}}}
	for _, id := range []string{rg, namespace} {
		cloud.live[azureTypeOf(id)+"/"+id] = true
	}
	for i, q := range []string{"orders-worker", "shipments-worker"} {
		queue := namespace + "/queues/" + q
		guid := "00000000-0000-0000-0000-00000000050" + string(rune('1'+i))
		cloud.live["azurerm_servicebus_queue/"+queue] = true
		cloud.live["azurerm_role_assignment/"+assignmentID(queue, guid)] = true
		rows = append(rows, assignmentRow(k, queue, appPrincipalHandler, guid))
		want[`azurerm_role_assignment.handler_send["`+q+`"]`] = assignmentID(queue, guid)
	}
	// The same principal on the namespace, which only the scope tells apart.
	rows = append(rows, assignmentRow(k, namespace, appPrincipalHandler, "00000000-0000-0000-0000-000000000509"))

	_, got, _ := pairAzureApp(t, cfg, k, rows, azureAppData(k, true), cloud, nil, nil)
	for addr, id := range want {
		if o := got[addr]; o.status != "paired" || o.id != id {
			t.Errorf("%s: %+v, want paired with %s", addr, o, id)
		}
	}
}

const azureAppAppRoot = `
data "azurerm_client_config" "current" {}

data "terraform_remote_state" "identity" {
  backend = "local"

  config = {
    path = "../identity/terraform.tfstate"
  }
}

data "terraform_remote_state" "messaging" {
  backend = "local"

  config = {
    path = "../messaging/terraform.tfstate"
  }
}

variable "partner_api_token" {
  type      = string
  sensitive = true
  default   = "placeholder"
}

locals {
  identity  = data.terraform_remote_state.identity.outputs
  messaging = data.terraform_remote_state.messaging.outputs
}

resource "azurerm_resource_group" "app" {
  name     = "qfl-prod-app"
  location = "eastus2"
}

resource "azurerm_key_vault" "orders" {
  name                = "qfl-prod-orders"
  resource_group_name = azurerm_resource_group.app.name
  location            = azurerm_resource_group.app.location
  tenant_id           = data.azurerm_client_config.current.tenant_id
  sku_name            = "standard"
}

resource "azurerm_container_registry" "orders_api" {
  name                = "qflprodordersapi"
  resource_group_name = azurerm_resource_group.app.name
  location            = azurerm_resource_group.app.location
  sku                 = "Basic"
}

resource "azurerm_role_assignment" "this" {
  for_each = {
    deployer = {
      scope     = azurerm_key_vault.orders.id
      role      = "Key Vault Secrets Officer"
      principal = data.azurerm_client_config.current.object_id
      type      = null
    }
    orders-handler = {
      scope     = azurerm_key_vault.orders.id
      role      = "Key Vault Secrets User"
      principal = local.identity.principal_ids["orders-handler"]
      type      = "ServicePrincipal"
    }
    app-instance = {
      scope     = azurerm_container_registry.orders_api.id
      role      = "AcrPull"
      principal = local.identity.principal_ids["app-instance"]
      type      = "ServicePrincipal"
    }
  }

  scope                = each.value.scope
  role_definition_name = each.value.role
  principal_id         = each.value.principal
  principal_type       = each.value.type
}

resource "azurerm_key_vault_secret" "partner_api_token" {
  name         = "partner-api-token"
  value        = var.partner_api_token
  key_vault_id = azurerm_key_vault.orders.id

  depends_on = [azurerm_role_assignment.this]
}

resource "azurerm_key_vault_secret" "absent" {
  name         = "never-written"
  value        = "x"
  key_vault_id = azurerm_key_vault.orders.id
}

resource "azurerm_servicebus_subscription" "orders_handler" {
  name               = "orders-handler"
  topic_id           = local.messaging.topic_ids["order-events"]
  max_delivery_count = 10
}

resource "azurerm_servicebus_subscription" "gone" {
  name               = "orders-handler"
  topic_id           = local.messaging.topic_ids["shipment-events"]
  max_delivery_count = 10
}
`

// app's three role assignments (scope a key vault or a registry of this
// folder, principal identity's output or the client's object id), a Key
// Vault secret paired on the id its provider's data source answers for its
// name and paired vault, and a Service Bus subscription on messaging's
// topic, confirmed by its provider's read of the id it renders though no
// block of this folder is its parent. A secret the vault does not hold and
// a subscription the read does not find stay unpaired. The secret's value
// is in no report, pairs file or log line.
func TestPairingAzureApp_appAssignmentsSecretsAndSubscription(t *testing.T) {
	k := readAzureKey(t)
	cfg := azureFixtureConfig(t, map[string]string{"main.tf": azureAppAppRoot})

	rg := "/subscriptions/" + k.SubscriptionID + "/resourceGroups/qfl-prod-app"
	vault := rg + "/providers/Microsoft.KeyVault/vaults/qfl-prod-orders"
	acr := rg + "/providers/Microsoft.ContainerRegistry/registries/qflprodordersapi"
	namespace := "/subscriptions/" + k.SubscriptionID + "/resourceGroups/qfl-prod-messaging/providers/Microsoft.ServiceBus/namespaces/qfl-prod-bus"
	subscription := namespace + "/topics/order-events/subscriptions/orders-handler"
	secret := "https://qfl-prod-orders.vault.azure.net/secrets/partner-api-token/" + appSecretVer

	rows := []adoption.Node{
		azureRow(k, "microsoft.resources/subscriptions/resourcegroups", rg, nil),
		azureRow(k, "microsoft.keyvault/vaults", vault, nil),
		azureRow(k, "microsoft.containerregistry/registries", acr, nil),
	}
	want := map[string]string{}
	for key, a := range map[string]struct{ scope, principal, guid string }{
		"deployer":       {vault, appDeployer, "00000000-0000-0000-0000-000000000d01"},
		"orders-handler": {vault, appPrincipalHandler, "00000000-0000-0000-0000-000000000d02"},
		"app-instance":   {acr, appPrincipalInstance, "00000000-0000-0000-0000-000000000d03"},
	} {
		rows = append(rows, assignmentRow(k, a.scope, a.principal, a.guid))
		want[`azurerm_role_assignment.this["`+key+`"]`] = assignmentID(a.scope, a.guid)
	}
	want["azurerm_key_vault_secret.partner_api_token"] = secret
	want["azurerm_servicebus_subscription.orders_handler"] = subscription

	cloud := &appCloud{kubeCloud: kubeCloud{schemas: azureEstateSchemas(t, cfg), live: map[string]bool{}}, secrets: map[string]bool{"qfl-prod-orders/partner-api-token": true}}
	for _, id := range []string{rg, vault, acr} {
		cloud.live[azureTypeOf(id)+"/"+id] = true
	}
	for addr, id := range want {
		cloud.live[strings.SplitN(addr, ".", 2)[0]+"/"+id] = true
	}

	res, got, logs := pairAzureApp(t, cfg, k, rows, azureAppData(k, true), cloud, nil, nil)
	for addr, id := range want {
		if o := got[addr]; o.status != "paired" || o.id != id {
			t.Errorf("%s: %+v, want paired with %s", addr, o, id)
		}
	}
	if o := got["azurerm_key_vault_secret.partner_api_token"]; !strings.Contains(o.on, "data source answered for its key_vault_id (read from paired azurerm_key_vault.orders) and name") {
		t.Errorf("the secret paired on %q, want the data source's answer for its paired vault and name", o.on)
	}
	if o := got["azurerm_servicebus_subscription.orders_handler"]; !strings.Contains(o.on, "provider's read of that id confirms it") {
		t.Errorf("the subscription paired on %q, want the provider's read named", o.on)
	}
	if o := got["azurerm_key_vault_secret.absent"]; o.status == "paired" || !strings.Contains(o.reason, "does not exist") {
		t.Errorf("a secret the vault does not hold: %+v", o)
	}
	if o := got["azurerm_servicebus_subscription.gone"]; o.status == "paired" || !strings.Contains(o.reason, "found no object") {
		t.Errorf("a subscription the provider's read does not find: %+v", o)
	}
	if cloud.reads != 2 {
		t.Errorf("read the secret data source %d times, want once per secret", cloud.reads)
	}

	doc, err := json.Marshal(res.Report)
	if err != nil {
		t.Fatal(err)
	}
	for what, text := range map[string]string{"report": string(doc), "pairs file": string(res.File), "log": logs} {
		if strings.Contains(text, appSecretValue) {
			t.Errorf("the secret's value is in the %s", what)
		}
	}
	if !strings.Contains(string(res.File), secret) {
		t.Errorf("the pairs file does not carry the secret's id:\n%s", res.File)
	}
}

// An unread read is named once, a read that reads it follows from it in
// its line, and the opening counts every read left.
func TestPairingAzureApp_unreadReadsNamedOnce(t *testing.T) {
	unread := map[string]string{
		"data.terraform_remote_state.network":   "Reading data.terraform_remote_state.network from its backend failed; the backend said: unreachable.",
		"data.terraform_remote_state.messaging": "Reading data.terraform_remote_state.messaging from its backend failed; the backend said: unreachable.",
		"data.azurerm_subnet.apps":              "data.azurerm_subnet.apps reads data.terraform_remote_state.network, which was left unread.",
	}
	after := map[string]string{"data.azurerm_subnet.apps": "data.terraform_remote_state.network"}
	notes := unreadNotes(unread, after)
	if len(notes) != 3 {
		t.Fatalf("notes = %q, want an opening and one line for each of the two reads left on their own", notes)
	}
	if !strings.HasPrefix(notes[0], "Read every data source but three,") {
		t.Errorf("opening %q, want the count of every read left", notes[0])
	}
	all := strings.Join(notes, "\n")
	if n := strings.Count(all, "data.terraform_remote_state.network"); n != 1 {
		t.Errorf("network named %d times, want once:\n%s", n, all)
	}
	if !strings.Contains(notes[2], "data.azurerm_subnet.apps follows from it") {
		t.Errorf("network's line %q does not name the subnet read as following from it", notes[2])
	}
	if strings.Contains(notes[1], "subnet") {
		t.Errorf("messaging's line names the subnet read: %q", notes[1])
	}
	if got := unreadNotes(map[string]string{"data.x.y": "Reading data.x.y failed."}, nil); len(got) != 2 || !strings.HasPrefix(got[0], "Read every data source but one,") {
		t.Errorf("one unread read: %q", got)
	}
}
