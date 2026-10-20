variable "name" { type = string }
variable "upstream" {
  type    = string
  default = ""
}
resource "terraform_data" "this" { input = "${var.name}${var.upstream}" }
output "id" { value = terraform_data.this.output }
