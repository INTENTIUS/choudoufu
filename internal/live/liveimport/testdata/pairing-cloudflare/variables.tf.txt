variable "account_id" {
  type        = string
  description = "Account id. Held in a workspace variable on the platform, which no longer answers."
}

variable "partner_token" {
  type        = string
  sensitive   = true
  description = "Bound to the Worker as a secret. Held in a workspace variable on the platform."
}

variable "tunnel_secret" {
  type        = string
  sensitive   = true
  description = "Base64 secret of the tunnel, at least 32 bytes. Held in a workspace variable on the platform."
}

variable "zone_name" {
  type        = string
  description = "A zone in the account, such as example.com. Every zone resource sits under cs1- labels of it. Held in a workspace variable on the platform."
}
