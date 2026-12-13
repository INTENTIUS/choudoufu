# Zone-scoped resources. Every name is a cs1- label of the zone, so none can
# collide with a record the zone already holds.

data "cloudflare_zone" "this" {
  filter = { name = var.zone_name }
}

locals {
  zone_id = data.cloudflare_zone.this.zone_id

  # Two records made from a map with for_each.
  services = {
    a = "192.0.2.40"
    b = "192.0.2.41"
  }
}

resource "cloudflare_dns_record" "api" {
  zone_id = local.zone_id
  type    = "A"
  name    = "cs1-api.${var.zone_name}"
  content = "192.0.2.20"
  proxied = true
  ttl     = 1
  comment = "cs1 api"
}

resource "cloudflare_dns_record" "origin" {
  zone_id = local.zone_id
  type    = "A"
  name    = "cs1-origin.${var.zone_name}"
  content = "192.0.2.21"
  proxied = false
  ttl     = 300
  comment = "cs1 origin"
}

resource "cloudflare_dns_record" "v6" {
  zone_id = local.zone_id
  type    = "AAAA"
  name    = "cs1-v6.${var.zone_name}"
  content = "2001:db8::20"
  proxied = false
  ttl     = 300
}

resource "cloudflare_dns_record" "assets" {
  zone_id = local.zone_id
  type    = "CNAME"
  name    = "cs1-assets.${var.zone_name}"
  content = "cs1-api.${var.zone_name}"
  proxied = false
  ttl     = 300
}

# A value with quotes inside it.
resource "cloudflare_dns_record" "verify" {
  zone_id = local.zone_id
  type    = "TXT"
  name    = "_cs1-verify.${var.zone_name}"
  content = "\"cs1-site-verification=\\\"abc 123\\\"\""
  ttl     = 300
}

# A value over 255 characters, which DNS stores as several strings.
resource "cloudflare_dns_record" "long" {
  zone_id = local.zone_id
  type    = "TXT"
  name    = "_cs1-long.${var.zone_name}"
  content = "\"${join(" ", [for i in range(40) : "cs1key${i}=value${i}"])}\""
  ttl     = 300
}

resource "cloudflare_dns_record" "mail" {
  zone_id  = local.zone_id
  type     = "MX"
  name     = "cs1-mail.${var.zone_name}"
  content  = "mail.example.net"
  priority = 10
  ttl      = 300
}

# Two records with the same name and type and different content.
resource "cloudflare_dns_record" "dup_a" {
  zone_id = local.zone_id
  type    = "A"
  name    = "cs1-dup.${var.zone_name}"
  content = "192.0.2.30"
  ttl     = 300
}

resource "cloudflare_dns_record" "dup_b" {
  zone_id = local.zone_id
  type    = "A"
  name    = "cs1-dup.${var.zone_name}"
  content = "192.0.2.31"
  ttl     = 300
}

resource "cloudflare_dns_record" "svc" {
  for_each = local.services

  zone_id = local.zone_id
  type    = "A"
  name    = "cs1-svc-${each.key}.${var.zone_name}"
  content = each.value
  ttl     = 300
}

resource "cloudflare_workers_route" "api" {
  zone_id = local.zone_id
  pattern = "cs1-api.${var.zone_name}/*"
  script  = cloudflare_workers_script.api.script_name
}

# One custom firewall rule, on a cs1- host only. The free plan allows five
# custom rules per zone.
resource "cloudflare_ruleset" "custom" {
  zone_id     = local.zone_id
  name        = "cs1-custom"
  description = "cs1 custom firewall rules"
  kind        = "zone"
  phase       = "http_request_firewall_custom"

  rules = [{
    action      = "block"
    description = "cs1 blocked path"
    enabled     = true
    expression  = "(http.host eq \"cs1-api.${var.zone_name}\" and http.request.uri.path eq \"/cs1-blocked\")"
  }]
}

resource "cloudflare_zero_trust_access_application" "portal" {
  zone_id          = local.zone_id
  name             = "cs1-portal"
  domain           = "cs1-portal.${var.zone_name}"
  type             = "self_hosted"
  session_duration = "24h"

  policies = [{
    name     = "cs1-staff-allow"
    decision = "allow"
    include  = [{ group = { id = cloudflare_zero_trust_access_group.staff.id } }]
  }]
}

resource "cloudflare_workers_custom_domain" "api" {
  account_id  = var.account_id
  zone_id     = local.zone_id
  hostname    = "cs1-worker.${var.zone_name}"
  service     = cloudflare_workers_script.api.script_name
  environment = "production"
}

resource "cloudflare_r2_custom_domain" "data" {
  account_id  = var.account_id
  bucket_name = cloudflare_r2_bucket.data.name
  domain      = "cs1-files.${var.zone_name}"
  zone_id     = local.zone_id
  enabled     = true
}
