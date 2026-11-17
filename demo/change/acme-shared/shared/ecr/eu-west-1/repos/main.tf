variable "read_only_arn" {
  type = string
}

resource "terraform_data" "api" {
  input = {
    name   = "acme/api"
    reader = var.read_only_arn
  }
}

resource "terraform_data" "etl" {
  input = {
    name   = "acme/etl"
    reader = var.read_only_arn
  }
}

resource "terraform_data" "lifecycle_policy" {
  input = {
    keep_images = 50
  }
}
