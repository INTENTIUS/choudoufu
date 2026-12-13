data "azurerm_client_config" "current" {}

locals {
  # Globally named resources carry a suffix taken from the subscription.
  sfx = substr(sha1(data.azurerm_client_config.current.subscription_id), 0, 6)

  tags = {
    team    = "platform"
    service = "jobs"
    env     = "prod"
    demo    = "cs1"
  }
}

resource "azurerm_resource_group" "main" {
  name     = "cs1-rg"
  location = "eastus2"
  tags     = local.tags
}

resource "azurerm_storage_account" "data" {
  name                     = "cs1${local.sfx}data"
  resource_group_name      = azurerm_resource_group.main.name
  location                 = azurerm_resource_group.main.location
  account_tier             = "Standard"
  account_replication_type = "LRS"
  account_kind             = "StorageV2"

  blob_properties {
    versioning_enabled = true
  }

  tags = local.tags
}

resource "azurerm_storage_container" "data" {
  name                  = "data"
  storage_account_id    = azurerm_storage_account.data.id
  container_access_type = "private"
}

resource "azurerm_servicebus_namespace" "main" {
  name                = "cs1-${local.sfx}-bus"
  resource_group_name = azurerm_resource_group.main.name
  location            = azurerm_resource_group.main.location
  sku                 = "Basic"
  tags                = local.tags
}

resource "azurerm_servicebus_queue" "dead" {
  name         = "jobs-dead"
  namespace_id = azurerm_servicebus_namespace.main.id
}

resource "azurerm_servicebus_queue" "jobs" {
  name         = "jobs"
  namespace_id = azurerm_servicebus_namespace.main.id

  forward_dead_lettered_messages_to = azurerm_servicebus_queue.dead.name
}

resource "azurerm_eventgrid_topic" "events" {
  name                = "cs1-events"
  resource_group_name = azurerm_resource_group.main.name
  location            = azurerm_resource_group.main.location
  tags                = local.tags
}

resource "azurerm_log_analytics_workspace" "app" {
  name                = "cs1-app"
  resource_group_name = azurerm_resource_group.main.name
  location            = azurerm_resource_group.main.location
  sku                 = "PerGB2018"
  retention_in_days   = 30
  tags                = local.tags
}

resource "azurerm_user_assigned_identity" "worker" {
  name                = "cs1-worker"
  resource_group_name = azurerm_resource_group.main.name
  location            = azurerm_resource_group.main.location
  tags                = local.tags
}

# No name: azurerm generates the GUID.
resource "azurerm_role_assignment" "worker_jobs" {
  scope                = azurerm_servicebus_queue.jobs.id
  role_definition_name = "Azure Service Bus Data Receiver"
  principal_id         = azurerm_user_assigned_identity.worker.principal_id
  principal_type       = "ServicePrincipal"
}
