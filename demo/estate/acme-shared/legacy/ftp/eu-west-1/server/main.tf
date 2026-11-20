resource "terraform_data" "server" {
  input = {
    hostname      = "ftp.acme.example"
    instance_type = "m4.large"
  }
}
