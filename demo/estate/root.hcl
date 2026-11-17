# Every unit keeps its state on local disk, under .state/ at the estate's
# root, which the estate's .gitignore leaves out.
remote_state {
  backend = "local"
  generate = {
    path      = "backend.tf"
    if_exists = "overwrite_terragrunt"
  }
  config = {
    path = "${get_parent_terragrunt_dir()}/.state/${path_relative_to_include()}/tofu.tfstate"
  }
}

# The demo's switches that pace a run, each read as the run starts and
# acting once OpenTofu's init is done: TERRACE_DEMO_HOLD=<absolute path>
# holds every unit's plan, apply and destroy while the file exists, so a test
# decides when a unit stops running; TERRACE_DEMO_SLOW=<seconds> makes each
# take that much longer, so a tape shows it running.
terraform {
  before_hook "demo_hold" {
    if       = get_env("TERRACE_DEMO_HOLD", "") != ""
    commands = ["plan", "apply", "destroy"]
    execute  = ["sh", "${get_parent_terragrunt_dir()}/.demo/hold"]
  }

  before_hook "demo_slow" {
    if       = get_env("TERRACE_DEMO_SLOW", "") != ""
    commands = ["plan", "apply", "destroy"]
    execute  = ["sleep", get_env("TERRACE_DEMO_SLOW", "0")]
  }
}
