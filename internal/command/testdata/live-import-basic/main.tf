terraform {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }
}

provider "aws" {
  region = "us-east-1"
}

# live-import -state writes nothing for an address the configuration does
# not declare (GitHub issue #2455), and plans the root before it writes:
# a declared block with no instance in the state plans as a create, and
# -approve writes nothing. So this declares exactly what import.tfstate
# holds. live_progress_test.go writes its own configuration beside its own
# state.
resource "aws_s3_bucket" "data" {
  bucket = "tofu-import-unit-data"
}
