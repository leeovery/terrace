variable "vpc_id" {
  type = string
}

variable "endpoint_from_instance" {
  type    = bool
  default = false
}

locals {
  identifier     = "acme-prod-api"
  host           = "c9x2k4mzt1qa.eu-west-1.rds.amazonaws.com:5432"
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
  # wherever it creates or replaces the database. OpenTofu's error names the
  # command, so the switch's test is the interpreter's script, and the
  # command, which the shell never runs, reads as the call it stands in for.
  provisioner "local-exec" {
    quiet       = true
    interpreter = ["/bin/sh", "-c", "[ \"$TERRACE_DEMO_FAIL\" != 1 ] || { echo \"$ERROR\" >&2; exit 1; }", "aws"]
    command     = "aws rds create-db-instance --db-instance-identifier ${self.input.identifier} --engine postgres --engine-version ${self.input.engine_version}"
    environment = {
      ERROR = "An error occurred (InvalidParameterCombination) when calling the CreateDBInstance operation: Cannot find version ${self.input.engine_version} for postgres"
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

# Taken from the instance, the endpoint names its engine's major version, so
# a replacement that upgrades the engine changes it, known only after the
# apply.
output "endpoint" {
  value = (var.endpoint_from_instance
    ? "${local.identifier}-pg${split(".", terraform_data.main.output.engine_version)[0]}.${local.host}"
    : "${local.identifier}.${local.host}"
  )
}
