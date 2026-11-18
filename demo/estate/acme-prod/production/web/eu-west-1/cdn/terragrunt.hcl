include "root" {
  path = find_in_parent_folders("root.hcl")
}

dependency "alb" {
  config_path = "../../../api/eu-west-1/alb"

  mock_outputs                            = { dns_name = "mock.elb.amazonaws.com" }
  mock_outputs_allowed_terraform_commands = ["validate", "plan"]
}

inputs = {
  origin = dependency.alb.outputs.dns_name
}
