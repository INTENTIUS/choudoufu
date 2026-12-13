locals {
  platform = data.terraform_remote_state.platform.outputs

  labels = {
    "app.kubernetes.io/part-of"   = "quillfield"
    "quillfield.example.com/team" = "security"
    "quillfield.example.com/env"  = var.env
    "demo"                        = "qfl-k8s"
  }

  # The namespaces the deployer may change things in.
  app_namespaces = toset(["orders", "shipments", "observability"])
}

resource "kubernetes_service_account_v1" "ci" {
  metadata {
    name      = "qfl-deployer"
    namespace = local.platform.namespaces["ci"]
    labels    = local.labels
  }
}

# The token controller fills in the data; the code never holds it.
resource "kubernetes_secret_v1" "ci_token" {
  metadata {
    name      = "qfl-deployer-token"
    namespace = local.platform.namespaces["ci"]
    labels    = local.labels

    annotations = {
      "kubernetes.io/service-account.name" = kubernetes_service_account_v1.ci.metadata[0].name
    }
  }

  type = "kubernetes.io/service-account-token"
}

resource "kubernetes_cluster_role_v1" "deployer" {
  metadata {
    name   = "qfl-deployer"
    labels = local.labels
  }

  rule {
    api_groups = ["", "apps", "batch", "networking.k8s.io", "autoscaling", "policy"]
    resources = [
      "configmaps", "services", "serviceaccounts", "deployments", "statefulsets",
      "cronjobs", "ingresses", "horizontalpodautoscalers", "poddisruptionbudgets",
    ]
    verbs = ["get", "list", "watch", "create", "update", "patch"]
  }
}

resource "kubernetes_role_binding_v1" "deployer" {
  for_each = local.app_namespaces

  metadata {
    name      = "qfl-deployer"
    namespace = local.platform.namespaces[each.key]
    labels    = local.labels
  }

  role_ref {
    api_group = "rbac.authorization.k8s.io"
    kind      = "ClusterRole"
    name      = kubernetes_cluster_role_v1.deployer.metadata[0].name
  }

  subject {
    kind      = "ServiceAccount"
    name      = kubernetes_service_account_v1.ci.metadata[0].name
    namespace = kubernetes_service_account_v1.ci.metadata[0].namespace
  }
}
