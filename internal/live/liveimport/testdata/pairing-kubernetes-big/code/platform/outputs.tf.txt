output "kube_context" {
  value = var.kube_context
}

output "namespaces" {
  value = { for key, ns in kubernetes_namespace_v1.this : key => ns.metadata[0].name }
}

output "priority_class" {
  value = kubernetes_priority_class_v1.business.metadata[0].name
}

output "readonly_cluster_role" {
  value = kubernetes_cluster_role_v1.readonly.metadata[0].name
}

output "route_crd_version" {
  value = kubernetes_manifest.shipment_route_crd.object.spec.versions[0].name
}

output "cluster_info" {
  value = {
    namespace = kubernetes_config_map_v1.cluster_info.metadata[0].namespace
    name      = kubernetes_config_map_v1.cluster_info.metadata[0].name
  }
}
