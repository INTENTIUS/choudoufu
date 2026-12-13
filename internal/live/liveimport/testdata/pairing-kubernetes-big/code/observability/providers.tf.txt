data "terraform_remote_state" "platform" {
  backend = "remote"

  config = {
    hostname     = "platform.example.com"
    organization = "quillfield"
    workspaces = {
      name = "k8s-platform-${var.env}"
    }
  }
}

data "terraform_remote_state" "edge" {
  backend = "remote"

  config = {
    hostname     = "platform.example.com"
    organization = "quillfield"
    workspaces = {
      name = "k8s-edge-${var.env}"
    }
  }
}

# The provider's context comes from another folder's output, so this folder
# cannot plan until the platform workspace answers. The credentials stay in
# the kubeconfig (KUBE_CONFIG_PATH or ~/.kube/config), never in code.
provider "kubernetes" {
  config_context = data.terraform_remote_state.platform.outputs.kube_context
}

provider "helm" {
  kubernetes = {
    config_context = data.terraform_remote_state.platform.outputs.kube_context
  }
}
