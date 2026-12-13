locals {
  namespace = "qfl-${var.env}-notify"
  channels  = toset(["email", "sms", "push"])

  labels = {
    "app.kubernetes.io/part-of"   = "quillfield"
    "quillfield.example.com/team" = "comms"
    "quillfield.example.com/env"  = var.env
    "demo"                        = "qfl-k8s"
  }

  # The pause container is already on every kind node, so nothing is pulled.
  image = "registry.k8s.io/pause:3.10"
}

resource "kubernetes_namespace_v1" "this" {
  metadata {
    name   = local.namespace
    labels = local.labels
  }
}

# A ConfigMap and a Deployment share each name in the namespace.
resource "kubernetes_config_map_v1" "limits" {
  for_each = local.channels

  metadata {
    name      = "qfl-notify-${each.key}"
    namespace = kubernetes_namespace_v1.this.metadata[0].name
    labels    = local.labels
  }

  data = {
    DAILY_SEND_LIMIT = tostring(var.daily_send_limits[each.key])
  }
}

resource "kubernetes_deployment_v1" "sender" {
  for_each = local.channels

  metadata {
    name      = "qfl-notify-${each.key}"
    namespace = kubernetes_namespace_v1.this.metadata[0].name
    labels    = local.labels
  }

  spec {
    replicas = 1

    selector {
      match_labels = {
        "app.kubernetes.io/name" = "qfl-notify-${each.key}"
      }
    }

    template {
      metadata {
        labels = merge(local.labels, {
          "app.kubernetes.io/name" = "qfl-notify-${each.key}"
        })
      }

      spec {
        container {
          name  = "sender"
          image = local.image

          env_from {
            config_map_ref {
              name = kubernetes_config_map_v1.limits[each.key].metadata[0].name
            }
          }
        }
      }
    }
  }
}
