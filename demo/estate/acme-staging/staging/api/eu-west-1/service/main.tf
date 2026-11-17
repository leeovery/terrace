variable "database_endpoint" {
  type = string
}

resource "terraform_data" "service" {
  input = {
    cluster           = "acme-staging"
    name              = "api"
    desired_count     = 1
    database_endpoint = var.database_endpoint
  }
}
