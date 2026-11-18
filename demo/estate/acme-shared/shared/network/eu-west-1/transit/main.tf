variable "zone_id" {
  type = string
}

resource "terraform_data" "gateway" {
  input = {
    id      = "tgw-0c4f1a9e7b2d38561"
    zone_id = var.zone_id
  }
}
