locals {
  namespace = "qfl-tracker"

  labels = {
    "app.kubernetes.io/part-of"   = "quillfield"
    "quillfield.example.com/team" = "tracking"
    "demo"                        = "qfl-k8s-small"
  }

  app_labels = merge(local.labels, {
    "app.kubernetes.io/name" = "tracker-api"
  })

  # The pause container is already on every kind node, so nothing is pulled.
  image = "registry.k8s.io/pause:3.10"
}

resource "kubernetes_namespace_v1" "tracker" {
  metadata {
    name   = local.namespace
    labels = local.labels
  }
}

resource "kubernetes_service_account_v1" "api" {
  metadata {
    name      = "tracker-api"
    namespace = kubernetes_namespace_v1.tracker.metadata[0].name
    labels    = local.app_labels
  }
}

resource "kubernetes_config_map_v1" "settings" {
  metadata {
    name      = "tracker-settings"
    namespace = kubernetes_namespace_v1.tracker.metadata[0].name
    labels    = local.labels
  }

  data = {
    CARRIER_ENDPOINTS = "https://carrier-a.example.com,https://carrier-b.example.com"
    POLL_INTERVAL     = "90s"
  }
}

resource "kubernetes_secret_v1" "partner_token" {
  metadata {
    name      = "partner-token"
    namespace = kubernetes_namespace_v1.tracker.metadata[0].name
    labels    = local.labels
  }

  type = "Opaque"
  data = {
    token = var.partner_token
  }
}

resource "kubernetes_deployment_v1" "api" {
  metadata {
    name      = "tracker-api"
    namespace = kubernetes_namespace_v1.tracker.metadata[0].name
    labels    = local.app_labels
  }

  spec {
    replicas = 2

    selector {
      match_labels = {
        "app.kubernetes.io/name" = "tracker-api"
      }
    }

    template {
      metadata {
        labels = local.app_labels
      }

      spec {
        service_account_name = kubernetes_service_account_v1.api.metadata[0].name

        container {
          name  = "api"
          image = local.image

          env_from {
            config_map_ref {
              name = kubernetes_config_map_v1.settings.metadata[0].name
            }
          }
        }
      }
    }
  }
}

resource "kubernetes_service_v1" "api" {
  metadata {
    name      = "tracker-api"
    namespace = kubernetes_namespace_v1.tracker.metadata[0].name
    labels    = local.app_labels
  }

  spec {
    type = "ClusterIP"

    selector = {
      "app.kubernetes.io/name" = "tracker-api"
    }

    port {
      name        = "http"
      port        = 80
      target_port = 8080
    }
  }
}

resource "kubernetes_ingress_v1" "api" {
  metadata {
    name      = "tracker-api"
    namespace = kubernetes_namespace_v1.tracker.metadata[0].name
    labels    = local.app_labels
  }

  spec {
    rule {
      host = "track.quillfield.example"

      http {
        path {
          path      = "/"
          path_type = "Prefix"

          backend {
            service {
              name = kubernetes_service_v1.api.metadata[0].name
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

resource "kubernetes_role_v1" "read_settings" {
  metadata {
    name      = "read-settings"
    namespace = kubernetes_namespace_v1.tracker.metadata[0].name
    labels    = local.labels
  }

  rule {
    api_groups     = [""]
    resources      = ["configmaps"]
    resource_names = [kubernetes_config_map_v1.settings.metadata[0].name]
    verbs          = ["get"]
  }

  rule {
    api_groups     = [""]
    resources      = ["secrets"]
    resource_names = [kubernetes_secret_v1.partner_token.metadata[0].name]
    verbs          = ["get"]
  }
}

resource "kubernetes_role_binding_v1" "api" {
  metadata {
    name      = "tracker-api"
    namespace = kubernetes_namespace_v1.tracker.metadata[0].name
    labels    = local.app_labels
  }

  role_ref {
    api_group = "rbac.authorization.k8s.io"
    kind      = "Role"
    name      = kubernetes_role_v1.read_settings.metadata[0].name
  }

  subject {
    kind      = "ServiceAccount"
    name      = kubernetes_service_account_v1.api.metadata[0].name
    namespace = kubernetes_namespace_v1.tracker.metadata[0].name
  }
}

resource "kubernetes_network_policy_v1" "api" {
  metadata {
    name      = "tracker-api-ingress"
    namespace = kubernetes_namespace_v1.tracker.metadata[0].name
    labels    = local.labels
  }

  spec {
    pod_selector {
      match_labels = {
        "app.kubernetes.io/name" = "tracker-api"
      }
    }

    policy_types = ["Ingress"]

    ingress {
      from {
        namespace_selector {
          match_labels = {
            "kubernetes.io/metadata.name" = "ingress"
          }
        }
      }
    }
  }
}
