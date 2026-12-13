# Both set on the k8s-platform-prod workspace. The context name is published
# as an output, and five other folders configure their providers from it.
variable "kube_context" {
  type        = string
  description = "Context in the kubeconfig that reaches the cluster."
}

variable "env" {
  type = string
}
