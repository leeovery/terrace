include "root" {
  path = find_in_parent_folders("root.hcl")
}

dependency "stream" {
  config_path = "../stream"

  mock_outputs                            = { stream_arn = "arn:aws:kinesis:eu-west-1:111122223333:stream/mock" }
  mock_outputs_allowed_terraform_commands = ["validate", "plan"]
}

inputs = {
  stream_arn = dependency.stream.outputs.stream_arn
}
