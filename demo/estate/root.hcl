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

# The demo's switches that pace a run, each read as the run starts:
# TERRACE_DEMO_HOLD=<file> holds every unit's plan and apply while the file
# exists, so a test decides when a unit stops running; TERRACE_DEMO_SLOW=<s>
# makes each one take that many seconds longer, so a tape shows it running.
terraform {
  before_hook "demo_hold" {
    if       = get_env("TERRACE_DEMO_HOLD", "") != ""
    commands = ["plan", "apply"]
    execute  = ["sh", "-c", "echo \"holding while $TERRACE_DEMO_HOLD exists\" >&2; while [ -e \"$TERRACE_DEMO_HOLD\" ]; do sleep 0.1; done"]
  }

  before_hook "demo_slow" {
    if       = get_env("TERRACE_DEMO_SLOW", "") != ""
    commands = ["plan", "apply"]
    execute  = ["sleep", get_env("TERRACE_DEMO_SLOW", "0")]
  }
}
