resource "terraform_data" "cloudtrail" {
  input = {
    bucket = "acme-shared-cloudtrail"
  }
}

removed {
  from = terraform_data.cloudtrail_2019

  lifecycle {
    destroy = false
  }
}
