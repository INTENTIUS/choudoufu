locals {
  labels = {
    "app.kubernetes.io/part-of"   = "quillfield"
    "quillfield.example.com/team" = "platform"
    "quillfield.example.com/env"  = var.env
    "demo"                        = "qfl-k8s"
  }

  ingress_class = "nginx"
}

# The key and certificate exist only in state; the Secret below holds the
# cluster's copy.
resource "tls_private_key" "default" {
  algorithm   = "ECDSA"
  ecdsa_curve = "P256"
}

resource "tls_self_signed_cert" "default" {
  private_key_pem = tls_private_key.default.private_key_pem

  subject {
    common_name  = "ingress.quillfield.example"
    organization = "Quillfield"
  }

  dns_names             = ["*.quillfield.example"]
  validity_period_hours = 8760
  allowed_uses          = ["key_encipherment", "digital_signature", "server_auth"]
}

# The chart's own objects carry the release annotation and are named by no
# block here. The namespace comes from create_namespace, which Helm does not
# record.
resource "helm_release" "ingress_nginx" {
  name             = "ingress-nginx"
  namespace        = "ingress-nginx"
  create_namespace = true

  repository = "https://kubernetes.github.io/ingress-nginx"
  chart      = "ingress-nginx"
  version    = "4.15.1"

  wait    = true
  timeout = 600

  values = [yamlencode({
    controller = {
      ingressClassResource = { name = local.ingress_class }
      service              = { type = "NodePort" }
    }
  })]
}

resource "kubernetes_secret_v1" "default_tls" {
  metadata {
    name      = "qfl-default-tls"
    namespace = helm_release.ingress_nginx.namespace
    labels    = local.labels
  }

  type = "kubernetes.io/tls"

  data = {
    "tls.crt" = tls_self_signed_cert.default.cert_pem
    "tls.key" = tls_private_key.default.private_key_pem
  }
}
