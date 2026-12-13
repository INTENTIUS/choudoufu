output "ingress_class" {
  value = local.ingress_class
}

output "namespace" {
  value = helm_release.ingress_nginx.namespace
}

output "tls_secret_name" {
  value = kubernetes_secret_v1.default_tls.metadata[0].name
}
