variable "database_endpoint" {
  type = string
}

resource "terraform_data" "service" {
  input = {
    cluster           = "acme-prod"
    name              = "api"
    desired_count     = 4
    database_endpoint = var.database_endpoint
  }
}

resource "terraform_data" "autoscaling_cpu" {
  input = {
    target_value = 70
  }
}
