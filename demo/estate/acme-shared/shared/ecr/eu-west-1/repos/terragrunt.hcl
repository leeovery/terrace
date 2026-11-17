include "root" {
  path = find_in_parent_folders("root.hcl")
}

dependency "sso" {
  config_path = "../../../iam/eu-west-1/sso"

  mock_outputs                            = { read_only_arn = "arn:aws:sso:::permissionSet/mock" }
  mock_outputs_allowed_terraform_commands = ["validate", "plan"]
}

inputs = {
  read_only_arn = dependency.sso.outputs.read_only_arn
}
