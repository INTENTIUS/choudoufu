# The log group's name is built from a data source identity resolution asks
# for. A second data source of the same provider takes an argument from the
# log group's computed arn, so it cannot be read before the plan.
data "aws_region" "current" {}

resource "aws_cloudwatch_log_group" "named" {
  name = "logs-${data.aws_region.current.name}"
}

data "aws_region" "from_arn" {
  name = aws_cloudwatch_log_group.named.arn
}
