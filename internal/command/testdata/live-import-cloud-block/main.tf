# A root that ran on the hosted platform: its only state block is a cloud
# block naming a host that does not resolve, and it has no live block and no
# estate.chdf.hcl. The read-only -ids runs never configure the backend.
terraform {
  cloud {
    hostname     = "platform.invalid"
    organization = "acme"

    workspaces {
      name = "app-prod"
    }
  }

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
}
