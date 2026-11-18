Plan JSON as `tofu show -json` writes it, from OpenTofu 1.12.1 on macOS.

- `demo/`: Terragrunt's `--json-out-dir` from the demo world (`demo/world.sh applied`), as
  `terragrunt run --all plan --json-out-dir <dir>` writes it, renamed by unit:
  - `prod-api-database.json`: a replacement, an add and a change; an output unchanged
  - `prod-api-alb.json`: a destroy and a change
  - `prod-data-stream.json`: adds, and a new output
  - `prod-web-cdn.json`: no changes
  - `shared-iam-sso.json`: a move, and a change
  - `shared-logs-archive.json`: a removal from state
  - `staging-data-*-destroy.json`: acme-staging/staging/data's destroy plan,
    `terragrunt run --all --working-dir acme-staging/staging/data --json-out-dir <dir> -- plan -destroy`
- `tofu/`: written by `go test -tags integration ./internal/plan -run TestRealOpenTofu -update`,
  from configs of terraform_data alone under a temporary folder:
  - `state.json`: imports (clean, then replaced, then updated), a `moved` block, a `removed`
    block, and a destroy
  - `sensitive.json`: a sensitive variable, whole and nested in a list, an object and a set, in
    an output, and copied by terraform_data into its unmarked `output`
  - `outputs.json`: outputs alone change, one of them sensitive, beside one that doesn't and a
    resource left as it was
- `drift-deleted.json`: real drift, made once by hand: the time provider's `time_rotating`,
  applied, its rotation moved into the past in the state, then planned; OpenTofu finds it gone and
  plans it back. The demo world can't make drift: terraform_data never changes outside OpenTofu.
- `drift-update.json`: written by hand, in the form OpenTofu writes, as no offline provider makes
  a resource change outside OpenTofu: a security group and a database password changed outside it
  and put back, an instance's tags changed and left alone (no-op), and a bucket's setting changed
  while its plan changes another attribute. The passwords are planted secrets.
