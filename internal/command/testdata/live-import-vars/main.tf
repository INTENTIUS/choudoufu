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

# GitHub issue #2455's follow-up: count and for_each driven by root
# variables, whose values come from terraform.tfvars here. The defaults
# alone would declare one bucket under "many" and none under "named".
variable "n" {
  type    = number
  default = 1
}

variable "names" {
  type    = set(string)
  default = []
}

resource "aws_s3_bucket" "many" {
  count  = var.n
  bucket = "many-${count.index}"
}

resource "aws_s3_bucket" "named" {
  for_each = var.names
  bucket   = "named-${each.key}"
}

# Its count reads a resource attribute, which no variable value settles.
resource "aws_s3_bucket" "derived" {
  count  = length(aws_s3_bucket.many[0].bucket) > 0 ? 1 : 0
  bucket = "derived"
}

# Set only through a TF_VAR_ variable in the tests.
variable "from_env" {
  type    = set(string)
  default = []
}

resource "aws_s3_bucket" "from_env" {
  for_each = var.from_env
  bucket   = "env-${each.key}"
}
