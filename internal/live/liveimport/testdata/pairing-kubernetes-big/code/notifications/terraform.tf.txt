terraform {
  required_version = ">= 1.6.0"

  # Deployed twice, as the k8s-notifications-stage and k8s-notifications-prod
  # workspaces, both tagged "k8s-notifications".
  cloud {
    hostname     = "platform.example.com"
    organization = "quillfield"

    workspaces {
      tags = ["k8s-notifications"]
    }
  }

  required_providers {
    kubernetes = {
      source  = "hashicorp/kubernetes"
      version = "3.3.0"
    }
  }
}
