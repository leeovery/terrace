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

output "endpoint" {
  value = "${local.identifier}.h4k8w2pzq7nd.eu-west-1.rds.amazonaws.com:5432"
}
