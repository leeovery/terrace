variable "vpc_id" {
  type = string
}

resource "terraform_data" "main" {
  input = {
    name     = "acme-prod-api"
    vpc_id   = var.vpc_id
    dns_name = "acme-prod-api-1846203917.eu-west-1.elb.amazonaws.com"
  }
}

resource "terraform_data" "https_listener" {
  input = {
    port       = 443
    ssl_policy = "ELBSecurityPolicy-TLS13-1-2-2021-06"
  }
}

resource "terraform_data" "legacy_redirect" {
  input = {
    priority = 10
    host     = "legacy.acme.example"
  }
}

output "dns_name" {
  value = terraform_data.main.output.dns_name
}
