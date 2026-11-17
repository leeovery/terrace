include "root" {
  path = find_in_parent_folders("root.hcl")
}

dependency "database" {
  config_path = "../../../api/eu-west-1/database"

  mock_outputs                            = { endpoint = "mock.rds.amazonaws.com:5432" }
  mock_outputs_allowed_terraform_commands = ["validate", "plan"]
}

inputs = {
  database_endpoint = dependency.database.outputs.endpoint
}
