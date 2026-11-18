include "root" {
  path = find_in_parent_folders("root.hcl")
}

dependency "vpc" {
  config_path = "../../../platform/eu-west-1/vpc"

  mock_outputs                            = { vpc_id = "vpc-mock" }
  mock_outputs_allowed_terraform_commands = ["validate", "plan"]
}

inputs = {
  vpc_id = dependency.vpc.outputs.vpc_id
  # The demo's output-change switch: TERRACE_DEMO_OUTPUT_CHANGE=1 takes the
  # endpoint from the instance, so upgrading it changes the endpoint output.
  endpoint_from_instance = get_env("TERRACE_DEMO_OUTPUT_CHANGE", "") == "1"
}
