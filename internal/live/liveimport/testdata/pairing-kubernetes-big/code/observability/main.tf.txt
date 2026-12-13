locals {
  platform = data.terraform_remote_state.platform.outputs
  edge     = data.terraform_remote_state.edge.outputs
  ns       = local.platform.namespaces["observability"]

  labels = {
    "app.kubernetes.io/part-of"   = "quillfield"
    "quillfield.example.com/team" = "sre"
    "quillfield.example.com/env"  = var.env
    "demo"                        = "qfl-k8s"
  }
}

# kube-system is not this estate's namespace, and the chart owns cluster-scoped
# objects too (an APIService and ClusterRoles). kind's kubelets serve a
# certificate the cluster does not trust.
resource "helm_release" "metrics_server" {
  name       = "metrics-server"
  namespace  = "kube-system"
  repository = "https://kubernetes-sigs.github.io/metrics-server/"
  chart      = "metrics-server"
  version    = "3.14.0"

  wait    = true
  timeout = 600

  values = [yamlencode({
    args = ["--kubelet-insecure-tls"]
  })]
}

resource "kubernetes_service_account_v1" "dashboard" {
  metadata {
    name      = "qfl-dashboard"
    namespace = local.ns
    labels    = local.labels
  }
}

resource "kubernetes_cluster_role_binding_v1" "dashboard" {
  metadata {
    name   = "qfl-dashboard"
    labels = local.labels
  }

  role_ref {
    api_group = "rbac.authorization.k8s.io"
    kind      = "ClusterRole"
    name      = local.platform.readonly_cluster_role
  }

  subject {
    kind      = "ServiceAccount"
    name      = kubernetes_service_account_v1.dashboard.metadata[0].name
    namespace = local.ns
  }
}

resource "kubernetes_config_map_v1" "alert_rules" {
  metadata {
    name      = "qfl-alert-rules"
    namespace = local.ns
    labels    = local.labels
  }

  data = {
    "rules.yaml" = yamlencode({
      groups = [{
        name = "ingress"
        rules = [{
          alert = "IngressDown"
          expr  = "absent(up{namespace=\"${local.edge.namespace}\"})"
          for   = "5m"
        }]
      }]
    })
  }
}
