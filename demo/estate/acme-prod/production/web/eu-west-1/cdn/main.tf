variable "origin" {
  type = string
}

resource "terraform_data" "distribution" {
  input = {
    id          = "E2Q4M8ZK1XW7PL"
    origin      = var.origin
    price_class = "PriceClass_100"
  }
}

output "domain_name" {
  value = "d1x2y3z4a5b6c7.cloudfront.net"
}
