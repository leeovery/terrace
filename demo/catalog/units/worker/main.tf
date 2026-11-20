resource "terraform_data" "queue" {
  input = {
    name = "acme-staging-jobs"
  }
}

output "queue_name" {
  value = terraform_data.queue.output.name
}
