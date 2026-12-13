# Each workspace set TF_CLI_ARGS_plan and TF_CLI_ARGS_apply to
# -var-file=<env>.tfvars, so env and daily_send_limits come from stage.tfvars
# or prod.tfvars. kube_context is a workspace variable on both.

variable "kube_context" {
  type        = string
  description = "Context in the kubeconfig that reaches the cluster."
}

variable "env" {
  type = string
}

variable "daily_send_limits" {
  type        = map(number)
  description = "Messages a day, per channel."
}
