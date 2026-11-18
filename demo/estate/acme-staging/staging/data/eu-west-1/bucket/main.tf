resource "terraform_data" "raw" {
  input = {
    bucket = "acme-staging-data-raw"
  }
}

resource "terraform_data" "raw_policy" {
  input = {
    bucket = terraform_data.raw.output.bucket
    policy = "deny-insecure-transport"
  }
}

output "bucket" {
  value = terraform_data.raw.output.bucket
}
