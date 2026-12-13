# The platform's "service" module: one Deployment, a Service and the
# ServiceAccount the pods run as, all named alike. Published to the platform's
# private registry as platform.example.com/quillfield/service/kubernetes;
# this is the source it was published from.

terraform {
  required_providers {
    kubernetes = {
      source = "hashicorp/kubernetes"
    }
  }
}

variable "name" {
  type = string
}

variable "namespace" {
  type = string
}

variable "labels" {
  type = map(string)
}

variable "replicas" {
  type    = number
  default = 1
}

variable "priority_class_name" {
  type    = string
  default = null
}

variable "port" {
  type    = number
  default = 80
}

variable "target_port" {
  type    = number
  default = 8080
}

variable "env_from_config_map" {
  type    = string
  default = null
}

locals {
  # The pause container is already on every kind node, so nothing is pulled.
  image = "registry.k8s.io/pause:3.10"

  selector = { "app.kubernetes.io/name" = var.name }
}

resource "kubernetes_service_account_v1" "this" {
  metadata {
    name      = var.name
    namespace = var.namespace
    labels    = merge(var.labels, local.selector)
  }
}

resource "kubernetes_deployment_v1" "this" {
  metadata {
    name      = var.name
    namespace = var.namespace
    labels    = merge(var.labels, local.selector)
  }

  spec {
    replicas = var.replicas

    selector {
      match_labels = local.selector
    }

    template {
      metadata {
        labels = merge(var.labels, local.selector)
      }

      spec {
        service_account_name = kubernetes_service_account_v1.this.metadata[0].name
        priority_class_name  = var.priority_class_name

        container {
          name  = "app"
          image = local.image

          dynamic "env_from" {
            for_each = var.env_from_config_map == null ? [] : [var.env_from_config_map]

            content {
              config_map_ref {
                name = env_from.value
              }
            }
          }
        }
      }
    }
  }

  # A HorizontalPodAutoscaler may own the replica count.
  lifecycle {
    ignore_changes = [spec[0].replicas]
  }
}

resource "kubernetes_service_v1" "this" {
  metadata {
    name      = var.name
    namespace = var.namespace
    labels    = merge(var.labels, local.selector)
  }

  spec {
    type     = "ClusterIP"
    selector = local.selector

    port {
      name        = "http"
      port        = var.port
      target_port = var.target_port
    }
  }
}

output "service_account_name" {
  value = kubernetes_service_account_v1.this.metadata[0].name
}

output "selector" {
  value = local.selector
}
