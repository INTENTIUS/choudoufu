resource "cloudflare_workers_kv_namespace" "cache" {
  account_id = var.account_id
  title      = "cs1-cache"
}

resource "cloudflare_workers_kv" "greeting" {
  account_id   = var.account_id
  namespace_id = cloudflare_workers_kv_namespace.cache.id
  key_name     = "greeting"
  value        = "hello from cs1"
  # KV entries carry free-form JSON metadata.
  metadata = jsonencode({ demo = "cs1" })
}

resource "cloudflare_d1_database" "jobs" {
  account_id = var.account_id
  name       = "cs1-jobs"
}

resource "cloudflare_queue" "dead" {
  account_id = var.account_id
  queue_name = "cs1-jobs-dead"
}

resource "cloudflare_queue" "jobs" {
  account_id = var.account_id
  queue_name = "cs1-jobs"
}

resource "cloudflare_workers_script" "api" {
  account_id         = var.account_id
  script_name        = "cs1-api"
  content            = file("${path.module}/worker.js")
  main_module        = "worker.js"
  compatibility_date = "2025-01-01"

  bindings = [
    { name = "CACHE", type = "kv_namespace", namespace_id = cloudflare_workers_kv_namespace.cache.id },
    { name = "DB", type = "d1", id = cloudflare_d1_database.jobs.id },
    { name = "JOBS", type = "queue", queue_name = cloudflare_queue.jobs.queue_name },
    { name = "ENV", type = "plain_text", text = "prod" },
    { name = "PARTNER_TOKEN", type = "secret_text", text = var.partner_token },
  ]
}

resource "cloudflare_queue_consumer" "api" {
  account_id        = var.account_id
  queue_id          = cloudflare_queue.jobs.queue_id
  type              = "worker"
  script_name       = cloudflare_workers_script.api.script_name
  dead_letter_queue = cloudflare_queue.dead.queue_name

  settings = {
    batch_size  = 10
    max_retries = 3
  }
}

resource "cloudflare_workers_cron_trigger" "api" {
  account_id  = var.account_id
  script_name = cloudflare_workers_script.api.script_name

  schedules = [{ cron = "*/30 * * * *" }]
}

resource "cloudflare_workers_script_subdomain" "api" {
  account_id       = var.account_id
  script_name      = cloudflare_workers_script.api.script_name
  enabled          = true
  previews_enabled = false
}

resource "cloudflare_r2_bucket" "data" {
  account_id = var.account_id
  name       = "cs1-data"
}

resource "cloudflare_zero_trust_access_group" "staff" {
  account_id = var.account_id
  name       = "cs1-staff"

  include = [{ email_domain = { domain = "example.com" } }]
}

resource "cloudflare_zero_trust_access_service_token" "ci" {
  account_id = var.account_id
  name       = "cs1-ci"
  duration   = "8760h"
}

resource "cloudflare_list" "office" {
  account_id  = var.account_id
  name        = "cs1_office"
  kind        = "ip"
  description = "cs1 office egress"

  items = [
    { ip = "192.0.2.10", comment = "cs1 office" },
    { ip = "192.0.2.11", comment = "cs1 office" },
  ]
}

resource "cloudflare_zero_trust_tunnel_cloudflared" "origin" {
  account_id    = var.account_id
  name          = "cs1-origin"
  config_src    = "cloudflare"
  tunnel_secret = var.tunnel_secret
}
