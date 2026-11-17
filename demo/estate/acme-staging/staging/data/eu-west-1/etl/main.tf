variable "bucket" {
  type = string
}

resource "terraform_data" "job" {
  input = {
    name   = "acme-staging-events"
    source = "s3://${var.bucket}/events/"
  }
}

resource "terraform_data" "trigger" {
  input = {
    job      = terraform_data.job.output.name
    schedule = "cron(0 * * * ? *)"
  }
}
