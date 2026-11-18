resource "terraform_data" "main" {
  input = {
    id         = "vpc-0a1b2c3d4e5f60718"
    cidr_block = "10.10.0.0/16"
  }
}

output "vpc_id" {
  value = terraform_data.main.output.id
}
