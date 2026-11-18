include "root" {
  path = find_in_parent_folders("root.hcl")
}

dependency "bucket" {
  config_path = "../bucket"

  mock_outputs                            = { bucket = "mock-bucket" }
  mock_outputs_allowed_terraform_commands = ["validate", "plan"]
}

inputs = {
  bucket = dependency.bucket.outputs.bucket
}
