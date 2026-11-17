variable "vpc_id" {
  type = string
}

variable "endpoint_from_instance" {
  type    = bool
  default = false
}

locals {
  identifier     = "acme-prod-api"
  endpoint       = "${local.identifier}.c9x2k4mzt1qa.eu-west-1.rds.amazonaws.com:5432"
  engine_version = "16.1"
}

resource "terraform_data" "main" {
  triggers_replace = local.engine_version

  input = {
    identifier           = local.identifier
    endpoint             = local.endpoint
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
    interpreter = ["/bin/sh", "-c", "[ -z \"$TERRACE_DEMO_FAIL\" ] || { echo \"$ERROR\" >&2; exit 1; }", "aws"]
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

# A replaced instance's output is known only after the apply, so taken from
# the instance the endpoint changes whenever the database is replaced.
output "endpoint" {
  value = var.endpoint_from_instance ? terraform_data.main.output.endpoint : local.endpoint
}
