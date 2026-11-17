variable "database_endpoint" {
  type = string
}

resource "terraform_data" "api_5xx" {
  input = {
    metric    = "HTTPCode_Target_5XX_Count"
    threshold = 25
  }
}

resource "terraform_data" "database_cpu" {
  input = {
    database  = var.database_endpoint
    threshold = 80
  }
}
