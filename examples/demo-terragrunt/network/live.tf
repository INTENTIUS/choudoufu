# The only choudoufu-specific file in the unit: which estate it is and where its
# records go. choudoufu keeps one record per resource here.
terraform {
  live {
    estate = "tgc-network"

    record_store "s3" {
      bucket = "demo-terragrunt-choudoufu-records"
    }
  }
}
