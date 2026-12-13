# Fixture for TestScanTypeContentMatchForEachInstances
# (contentmatch_keyed_test.go): a for_each content-match block whose name
# reads each.key, and one whose two instances carry the same name.

resource "aws_cloudfront_realtime_log_config" "x" {
  for_each = toset(["a", "b"])
  name     = "log-${each.key}"
}

resource "aws_cloudfront_realtime_log_config" "dup" {
  for_each = toset(["a", "b"])
  name     = "dup-log"
}
