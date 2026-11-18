resource "terraform_data" "main" {
  input = {
    id         = "vpc-0f9e8d7c6b5a40312"
    cidr_block = "10.20.0.0/16"
  }
}

output "vpc_id" {
  value = terraform_data.main.output.id
}
