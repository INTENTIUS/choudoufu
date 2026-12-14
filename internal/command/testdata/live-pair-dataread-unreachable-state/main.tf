# The shape of a folder whose upstream root is not recovered yet: one log
# group's name reads the network root's state, which is not there, and
# another's is built from data.aws_region, the way a name suffix is built
# from data.azurerm_client_config. The failed remote-state read leaves only
# its own outputs unknown.
data "aws_region" "current" {}

data "terraform_remote_state" "network" {
  backend = "local"
  config = {
    path = "./testdata/live-pair-dataread-unreachable-state/absent.tfstate"
  }
}

resource "aws_cloudwatch_log_group" "named" {
  name = "logs-${data.aws_region.current.name}"
}

resource "aws_cloudwatch_log_group" "per_network" {
  name = "/networks/${data.terraform_remote_state.network.outputs.vpc_id}"
}
