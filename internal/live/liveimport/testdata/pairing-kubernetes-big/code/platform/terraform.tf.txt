terraform {
  required_version = ">= 1.6.0"

  cloud {
    hostname     = "platform.example.com"
    organization = "quillfield"

    workspaces {
      name = "k8s-platform-prod"
    }
  }

  required_providers {
    kubernetes = {
      source  = "hashicorp/kubernetes"
      version = "3.3.0"
    }
  }
}
