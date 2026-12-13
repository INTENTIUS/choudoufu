# Fixture for TestScanTypeContentMatchChildModuleUsesItsOwnBlock
# (contentmatch_child_module_test.go): the root and module.logs each declare
# aws_cloudfront_realtime_log_config.x, a content-match type, with different
# names. Each instance must be matched on its own block's name.

module "logs" {
  source = "./child"
}

resource "aws_cloudfront_realtime_log_config" "x" {
  name = "root-log"
}
