locals {
  platform  = data.terraform_remote_state.platform.outputs
  namespace = local.platform.namespaces["shipments"]

  labels = {
    "app.kubernetes.io/part-of"   = "quillfield"
    "quillfield.example.com/team" = "integrations"
    "quillfield.example.com/env"  = var.env
    "demo"                        = "qfl-k8s"
  }

  cache_labels = merge(local.labels, {
    "app.kubernetes.io/name" = "qfl-route-cache"
  })

  routes = {
    east = { origin = "Rotterdam", destination = "Hamburg" }
    west = { origin = "Lisbon", destination = "Madrid" }
  }

  # The pause container is already on every kind node, so nothing is pulled.
  image = "registry.k8s.io/pause:3.10"
}

resource "kubernetes_stateful_set_v1" "route_cache" {
  metadata {
    name      = "qfl-route-cache"
    namespace = local.namespace
    labels    = local.cache_labels
  }

  spec {
    replicas     = 1
    service_name = kubernetes_service_v1.route_cache.metadata[0].name

    selector {
      match_labels = {
        "app.kubernetes.io/name" = "qfl-route-cache"
      }
    }

    template {
      metadata {
        labels = local.cache_labels
      }

      spec {
        container {
          name  = "cache"
          image = local.image

          volume_mount {
            name       = "cache"
            mount_path = "/var/cache/routes"
          }
        }
      }
    }

    volume_claim_template {
      metadata {
        name   = "cache"
        labels = local.labels
      }

      spec {
        access_modes = ["ReadWriteOnce"]

        resources {
          requests = {
            storage = "64Mi"
          }
        }
      }
    }
  }
}

resource "kubernetes_service_v1" "route_cache" {
  metadata {
    name      = "qfl-route-cache"
    namespace = local.namespace
    labels    = local.cache_labels
  }

  spec {
    cluster_ip = "None"

    selector = {
      "app.kubernetes.io/name" = "qfl-route-cache"
    }

    port {
      name        = "cache"
      port        = 6379
      target_port = 6379
    }
  }
}

resource "kubernetes_config_map_v1" "routing" {
  metadata {
    name      = "qfl-routing"
    namespace = local.namespace
    labels    = local.labels
  }

  data = {
    DEFAULT_MODE   = "road"
    REFRESH_PERIOD = "15m"
  }
}

resource "kubernetes_network_policy_v1" "cache" {
  metadata {
    name      = "qfl-route-cache"
    namespace = local.namespace
    labels    = local.labels
  }

  spec {
    pod_selector {
      match_labels = {
        "app.kubernetes.io/name" = "qfl-route-cache"
      }
    }

    policy_types = ["Ingress"]

    ingress {
      from {
        pod_selector {
          match_labels = {
            "quillfield.example.com/team" = "integrations"
          }
        }
      }
    }
  }
}

# Needs the CRD from the platform folder established in the cluster at plan
# time.
resource "kubernetes_manifest" "route" {
  for_each = local.routes

  manifest = {
    apiVersion = "quillfield.example.com/v1"
    kind       = "ShipmentRoute"

    metadata = {
      name      = "qfl-${each.key}"
      namespace = local.namespace
      labels    = local.labels
    }

    spec = {
      origin      = each.value.origin
      destination = each.value.destination
      mode        = "road"
    }
  }
}

# Adds keys to a ConfigMap the platform folder owns. The provider cannot
# import this type.
resource "kubernetes_config_map_v1_data" "cluster_info" {
  metadata {
    name      = local.platform.cluster_info.name
    namespace = local.platform.cluster_info.namespace
  }

  data = {
    "shipments.routes" = join(",", [for key in keys(local.routes) : "qfl-${key}"])
    "shipments.team"   = "integrations"
  }

  field_manager = "qfl-shipments"
  force         = true
}
