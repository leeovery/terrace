include "root" {
  path = find_in_parent_folders("root.hcl")
}

# The transit gateway is run by hand while its peering is rebuilt.
exclude {
  if      = true
  actions = ["all"]
}

dependency "zones" {
  config_path = "../../../dns/eu-west-1/zones"

  mock_outputs                            = { zone_id = "Z0MOCK" }
  mock_outputs_allowed_terraform_commands = ["validate", "plan"]
}

inputs = {
  zone_id = dependency.zones.outputs.zone_id
}
