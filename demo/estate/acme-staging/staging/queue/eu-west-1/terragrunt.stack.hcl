# The catalog stands in for a repo of its own, found through HOME, as a
# real estate names a catalog by its git URL: a path relative to the estate
# breaks in every copy of it, as Terragrunt's worktree for a branch.
unit "worker" {
  source = "${get_env("HOME")}/catalog/units/worker"
  path   = "worker"
}
