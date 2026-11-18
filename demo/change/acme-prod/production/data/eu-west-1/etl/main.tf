variable "stream_arn" {
  type = string
}

resource "terraform_data" "job" {
  input = {
    name   = "acme-prod-events"
    source = var.stream_arn
  }
}

resource "terraform_data" "trigger" {
  input = {
    job      = terraform_data.job.output.name
    schedule = "cron(0 * * * ? *)"
  }
}
