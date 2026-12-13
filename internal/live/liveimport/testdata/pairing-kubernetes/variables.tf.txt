variable "kubeconfig_path" {
  type    = string
  default = "~/.kube/config"
}

variable "kube_context" {
  type        = string
  default     = "kind-qfl-coldstart"
  description = "Context in the kubeconfig. The default names the kind cluster setup.sh creates."
}

variable "partner_token" {
  type        = string
  sensitive   = true
  description = "Carrier API token. Held in a workspace variable on the platform, which no longer answers."
}
