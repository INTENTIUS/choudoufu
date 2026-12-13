# live-import -estate against a configuration that declares its estate: the
# same name is accepted and another is refused, as on plan and apply.
terraform {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }

  live {
    estate = "declared-estate"

    record_store "local" {}
  }
}

provider "aws" {
  region = "us-east-1"
}

resource "aws_s3_bucket" "data" {
  bucket = "tofu-import-unit-data"
}
