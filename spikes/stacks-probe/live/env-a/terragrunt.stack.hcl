unit "first" {
  source = "../../catalog/units/thing"
  path   = "first"
  no_dot_terragrunt_stack = true
  values = { name = "a" }
}
unit "second" {
  source = "../../catalog/units/thing"
  path   = "second"
  values = { name = "b" }
  autoinclude {
    dependency "first" {
      config_path  = unit.first.path
      mock_outputs = { id = "mock" }
    }
    inputs = { upstream = dependency.first.outputs.id }
  }
}
