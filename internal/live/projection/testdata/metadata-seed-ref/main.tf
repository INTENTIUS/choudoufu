# Fixture for TestMetadataSeedKeepsDeclaredKeysWhoseValuesReadAnotherResource:
# a service-account token Secret's shape. Its one annotation under a
# kubernetes.io host takes its value from another resource of the same
# folder, which configuration alone does not evaluate before the read, so the
# seed has the key and no value for it. hashicorp/kubernetes keeps a live key
# under such a host only when the prior names it, whatever value it gives.

resource "stub_namespace" "sa" {
  metadata {
    name = "deployer"
  }
}

resource "stub_namespace" "token" {
  metadata {
    name = "deployer-token"
    annotations = {
      "kubernetes.io/service-account.name" = stub_namespace.sa.metadata[0].name
      "kubernetes.io/description"          = stub_namespace.sa.metadata[0].uid
      "team.example.com/owner"             = "platform"
    }
  }
}
