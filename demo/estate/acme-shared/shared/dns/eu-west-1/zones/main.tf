resource "terraform_data" "acme" {
  input = {
    name    = "acme.example"
    zone_id = "Z04812733KQ1V9F5XHC2R"
  }
}

output "zone_id" {
  value = terraform_data.acme.output.zone_id
}
