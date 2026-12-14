# Two independent reads in one pass. The network root's state is not there
# yet (its folder has not been recovered), so the remote-state read fails;
# the zone read, which a log group's name is built from, is answered all the
# same, the way a name suffix from data.azurerm_client_config is.
data "terraform_remote_state" "network" {
  backend = "local"
  config = {
    path = "./testdata/read-each-unreachable-state/absent.tfstate"
  }
}

data "aws_zone" "current" {
  name = "example.com."
}

resource "aws_cloudwatch_log_group" "per_network" {
  name = "/networks/${data.terraform_remote_state.network.outputs.vpc_id}"
}

resource "aws_cloudwatch_log_group" "per_zone" {
  name = "/zones/${data.aws_zone.current.zone_id}"
}
