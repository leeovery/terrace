resource "terraform_data" "events" {
  input = {
    name        = "acme-prod-events"
    arn         = "arn:aws:kinesis:eu-west-1:111122223333:stream/acme-prod-events"
    shard_count = 2
  }
}

resource "terraform_data" "firehose_role" {
  input = {
    name = "acme-prod-events-firehose"
  }
}

resource "terraform_data" "firehose" {
  input = {
    name   = "acme-prod-events"
    stream = terraform_data.events.output.arn
    role   = terraform_data.firehose_role.output.name
  }
}

output "stream_arn" {
  value = terraform_data.events.output.arn
}
