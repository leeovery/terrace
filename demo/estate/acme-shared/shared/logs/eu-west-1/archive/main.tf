resource "terraform_data" "cloudtrail" {
  input = {
    bucket = "acme-shared-cloudtrail"
  }
}

resource "terraform_data" "cloudtrail_2019" {
  input = {
    bucket = "acme-shared-cloudtrail-2019"
  }
}
