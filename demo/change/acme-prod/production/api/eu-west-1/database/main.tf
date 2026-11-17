variable "vpc_id" {
  type = string
}

locals {
  identifier     = "acme-prod-api"
  engine_version = "16.1"
}

resource "terraform_data" "main" {
  triggers_replace = local.engine_version

  input = {
    identifier           = local.identifier
    engine               = "postgres"
    engine_version       = local.engine_version
    parameter_group_name = "acme-prod-api-pg16"
    vpc_id               = var.vpc_id
  }

  # The demo's failure switch: TERRACE_DEMO_FAIL=1 fails this unit's apply
  # wherever it creates or replaces the database.
  provisioner "local-exec" {
    quiet   = true
    command = "[ -z \"$TERRACE_DEMO_FAIL\" ] || { echo \"$ERROR\" >&2; exit 1; }"
    environment = {
      ERROR = "creating RDS DB Instance (${self.input.identifier}): api error InvalidParameterCombination: Cannot find version ${self.input.engine_version} for postgres"
    }
  }
}

resource "terraform_data" "parameter_group_pg16" {
  input = {
    name   = "acme-prod-api-pg16"
    family = "postgres16"
  }
}

resource "terraform_data" "security_group" {
  input = {
    name    = "acme-prod-api-db"
    vpc_id  = var.vpc_id
    ingress = ["10.10.0.0/16:5432"]
  }
}

output "endpoint" {
  value = "${local.identifier}.c9x2k4mzt1qa.eu-west-1.rds.amazonaws.com:5432"
}

output "engine_version" {
  value = terraform_data.main.output.engine_version
}
