variable "vpc_id" {
  type = string
}

locals {
  identifier = "acme-staging-api"
}

resource "terraform_data" "main" {
  input = {
    identifier     = local.identifier
    engine         = "postgres"
    engine_version = "16.1"
    vpc_id         = var.vpc_id
  }
}

# OpenTofu marks the password sensitive, and keeps no unmarked copy of a
# terraform_data's triggers_replace, as its output is of its input.
resource "terraform_data" "master_password" {
  triggers_replace = sensitive("acme-staging-db-Vq7mT2xR9kLp")
}

output "endpoint" {
  value = "${local.identifier}.h4k8w2pzq7nd.eu-west-1.rds.amazonaws.com:5432"
}
