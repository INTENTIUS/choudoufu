# live-import -estate against a root with no live block whose resources
# stamp their own tofu-estate tag: a different name is refused.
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

resource "aws_s3_bucket" "data" {
  bucket = "tofu-import-unit-data"
  tags = {
    tofu-estate = "stamped-estate"
  }
}
