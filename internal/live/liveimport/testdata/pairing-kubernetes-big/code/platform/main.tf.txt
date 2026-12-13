locals {
  labels = {
    "app.kubernetes.io/part-of"   = "quillfield"
    "quillfield.example.com/team" = "platform"
    "quillfield.example.com/env"  = var.env
    "demo"                        = "qfl-k8s"
  }

  # The namespaces the other teams deploy into. ci holds the deployer's
  # identity and has no quota.
  namespaces       = toset(["orders", "shipments", "observability", "ci"])
  quota_namespaces = toset(["orders", "shipments", "observability"])
}

resource "kubernetes_namespace_v1" "this" {
  for_each = local.namespaces

  metadata {
    name   = "qfl-${each.key}"
    labels = local.labels
  }
}

resource "kubernetes_resource_quota_v1" "this" {
  for_each = local.quota_namespaces

  metadata {
    name      = "qfl-quota"
    namespace = kubernetes_namespace_v1.this[each.key].metadata[0].name
    labels    = local.labels
  }

  spec {
    hard = {
      "pods"            = "20"
      "requests.cpu"    = "2"
      "requests.memory" = "2Gi"
      "limits.cpu"      = "4"
      "limits.memory"   = "4Gi"
    }
  }
}

# Pods that name no requests or limits get these, so the quota above admits
# them. The defaults land on the Pods, not on the Deployments that made them.
resource "kubernetes_limit_range_v1" "this" {
  for_each = local.quota_namespaces

  metadata {
    name      = "qfl-limits"
    namespace = kubernetes_namespace_v1.this[each.key].metadata[0].name
    labels    = local.labels
  }

  spec {
    limit {
      type = "Container"

      default_request = {
        cpu    = "50m"
        memory = "32Mi"
      }

      default = {
        cpu    = "200m"
        memory = "128Mi"
      }
    }
  }
}

resource "kubernetes_priority_class_v1" "business" {
  metadata {
    name   = "qfl-business"
    labels = local.labels
  }

  value          = 1000
  description    = "Customer-facing workloads."
  global_default = false
}

resource "kubernetes_cluster_role_v1" "readonly" {
  metadata {
    name   = "qfl-readonly"
    labels = local.labels
  }

  rule {
    api_groups = [""]
    resources  = ["namespaces", "pods", "services", "endpoints", "configmaps"]
    verbs      = ["get", "list", "watch"]
  }

  rule {
    api_groups = ["apps"]
    resources  = ["deployments", "replicasets", "statefulsets"]
    verbs      = ["get", "list", "watch"]
  }

  rule {
    api_groups = ["batch"]
    resources  = ["cronjobs", "jobs"]
    verbs      = ["get", "list", "watch"]
  }
}

resource "kubernetes_cluster_role_binding_v1" "readonly" {
  metadata {
    name   = "qfl-readonly"
    labels = local.labels
  }

  role_ref {
    api_group = "rbac.authorization.k8s.io"
    kind      = "ClusterRole"
    name      = kubernetes_cluster_role_v1.readonly.metadata[0].name
  }

  subject {
    kind      = "Group"
    name      = "quillfield:readers"
    api_group = "rbac.authorization.k8s.io"
  }
}

# The shipments team's custom resource. Its folder plans only once this is
# established in the cluster.
resource "kubernetes_manifest" "shipment_route_crd" {
  manifest = {
    apiVersion = "apiextensions.k8s.io/v1"
    kind       = "CustomResourceDefinition"

    metadata = {
      name   = "shipmentroutes.quillfield.example.com"
      labels = local.labels
    }

    spec = {
      group = "quillfield.example.com"
      scope = "Namespaced"

      names = {
        kind     = "ShipmentRoute"
        listKind = "ShipmentRouteList"
        plural   = "shipmentroutes"
        singular = "shipmentroute"
      }

      versions = [{
        name    = "v1"
        served  = true
        storage = true

        schema = {
          openAPIV3Schema = {
            type = "object"

            properties = {
              spec = {
                type = "object"

                properties = {
                  origin      = { type = "string" }
                  destination = { type = "string" }
                  mode        = { type = "string" }
                }
              }
            }
          }
        }
      }]
    }
  }
}

# A shared object in a namespace the estate does not own. The shipments folder
# adds keys to it, so the values here are not this folder's to revert.
resource "kubernetes_config_map_v1" "cluster_info" {
  metadata {
    name      = "qfl-cluster-info"
    namespace = "kube-public"
    labels    = local.labels
  }

  data = {
    cluster = var.kube_context
    owner   = "platform"
  }

  lifecycle {
    ignore_changes = [data]
  }
}
