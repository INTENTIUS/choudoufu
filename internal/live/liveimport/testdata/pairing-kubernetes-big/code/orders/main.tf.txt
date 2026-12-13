locals {
  platform  = data.terraform_remote_state.platform.outputs
  edge      = data.terraform_remote_state.edge.outputs
  namespace = local.platform.namespaces["orders"]

  labels = {
    "app.kubernetes.io/part-of"   = "quillfield"
    "quillfield.example.com/team" = "orders"
    "quillfield.example.com/env"  = var.env
    "demo"                        = "qfl-k8s"
  }

  # The pause container is already on every kind node, so nothing is pulled.
  # The reconcile job runs the CoreDNS binary, which is also on every node
  # and exits at once when asked for its version.
  job_image = "registry.k8s.io/coredns/coredns:v1.14.1"
}

# Six objects in this namespace are named qfl-orders-api: the module's
# Deployment, Service and ServiceAccount, and the Ingress, autoscaler and
# disruption budget below.
module "api" {
  source  = "platform.example.com/quillfield/service/kubernetes"
  version = "1.0.0"

  name                = "qfl-orders-api"
  namespace           = local.namespace
  labels              = local.labels
  replicas            = 2
  priority_class_name = local.platform.priority_class
  env_from_config_map = kubernetes_config_map_v1.settings.metadata[0].name
}

resource "kubernetes_ingress_v1" "api" {
  metadata {
    name      = "qfl-orders-api"
    namespace = local.namespace
    labels    = local.labels
  }

  spec {
    ingress_class_name = local.edge.ingress_class

    tls {
      hosts       = ["orders.quillfield.example"]
      secret_name = local.edge.tls_secret_name
    }

    rule {
      host = "orders.quillfield.example"

      http {
        path {
          path      = "/"
          path_type = "Prefix"

          backend {
            service {
              name = "qfl-orders-api"
              port {
                number = 80
              }
            }
          }
        }
      }
    }
  }
}

resource "kubernetes_horizontal_pod_autoscaler_v2" "api" {
  metadata {
    name      = "qfl-orders-api"
    namespace = local.namespace
    labels    = local.labels
  }

  spec {
    min_replicas = 2
    max_replicas = 4

    scale_target_ref {
      api_version = "apps/v1"
      kind        = "Deployment"
      name        = "qfl-orders-api"
    }

    metric {
      type = "Resource"

      resource {
        name = "cpu"

        target {
          type                = "Utilization"
          average_utilization = 80
        }
      }
    }
  }

  depends_on = [module.api]
}

resource "kubernetes_pod_disruption_budget_v1" "api" {
  metadata {
    name      = "qfl-orders-api"
    namespace = local.namespace
    labels    = local.labels
  }

  spec {
    min_available = "1"

    selector {
      match_labels = module.api.selector
    }
  }
}

resource "kubernetes_config_map_v1" "settings" {
  metadata {
    name      = "qfl-orders-settings"
    namespace = local.namespace
    labels    = local.labels
  }

  data = {
    PAGE_SIZE      = "50"
    ORDER_TTL_DAYS = "90"
  }
}

# Generated on the first apply and given to partners. It exists only in state
# and in the Secret.
resource "random_password" "webhook_signing" {
  length  = 32
  special = false
}

resource "kubernetes_secret_v1" "webhook_signing" {
  metadata {
    name      = "qfl-webhook-signing"
    namespace = local.namespace
    labels    = local.labels
  }

  data = {
    signing_key = random_password.webhook_signing.result
  }
}

resource "kubernetes_role_v1" "settings" {
  metadata {
    name      = "qfl-orders-settings"
    namespace = local.namespace
    labels    = local.labels
  }

  rule {
    api_groups     = [""]
    resources      = ["configmaps"]
    resource_names = [kubernetes_config_map_v1.settings.metadata[0].name]
    verbs          = ["get", "update"]
  }
}

resource "kubernetes_role_binding_v1" "settings" {
  metadata {
    name      = "qfl-orders-settings"
    namespace = local.namespace
    labels    = local.labels
  }

  role_ref {
    api_group = "rbac.authorization.k8s.io"
    kind      = "Role"
    name      = kubernetes_role_v1.settings.metadata[0].name
  }

  subject {
    kind      = "ServiceAccount"
    name      = module.api.service_account_name
    namespace = local.namespace
  }
}

resource "kubernetes_cron_job_v1" "reconcile" {
  metadata {
    name      = "qfl-orders-reconcile"
    namespace = local.namespace
    labels    = local.labels
  }

  spec {
    schedule                      = "0 3 * * *"
    successful_jobs_history_limit = 3
    failed_jobs_history_limit     = 1

    job_template {
      metadata {
        labels = local.labels
      }

      spec {
        template {
          metadata {
            labels = local.labels
          }

          spec {
            restart_policy = "Never"

            container {
              name  = "reconcile"
              image = local.job_image
              args  = ["-version"]
            }
          }
        }
      }
    }
  }
}
