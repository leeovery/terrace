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
  - `outputs.json`: outputs alone change, one of them sensitive, one only made sensitive, beside
    one that doesn't and a resource left as it was
  - `import-replaced.json`: an import the apply replaces, alone
  - `mapkey.json`: a sensitive map, its keys and values, in a resource and an output
  - `conskey.json`: an object whose key is a sensitive variable
  - `unkkey.json`: an object whose key is sensitive and whose value is known only after apply
  - `outtype.json`: a sensitive output whose type names a sensitive key
  - `boolsec.json`: a sensitive boolean and number, which terraform_data's `output` copies
    unmarked, as OpenTofu prints it too
  - `deposed.json`: a deposed object beside the current one, as a `create_before_destroy` whose
    destroy failed leaves; the test writes the deposed object into the state
  - `partly-unknown.json`: a list and a map known only after apply, inside an attribute
  - `sensitivity-flips.json`: outputs made sensitive and no longer, their values unchanged
  - `copied-key.json`: a sensitive value terraform_data copies unmarked, then used as a key in a
    resource and in outputs that aren't sensitive
  - `escaped.json`: a sensitive object holding a `<`, which OpenTofu writes escaped, copied
    unmarked into another resource
  - `exported.json`: a resource a sensitive output exports whole, replaced
  - `made-sensitive.json`: a value and a part of one made sensitive, unchanged
  - `copied-keys-unknown.json`: a sensitive value terraform_data copies unmarked, used as a key
    whose value is known only after apply, in a resource, a map, a list and an output
  - `copied-key-later.json`: the same, in one resource alone
  - `list-shift.json`: a list grown before its sensitive element, and a sensitive
    `triggers_replace` that changes, forcing a replacement
  - `made-sensitive-trigger.json`: a `triggers_replace` and an output made sensitive, unchanged,
    which the prior state holds unmarked
  - `made-plain-trigger.json`: the same no longer sensitive, which the planned values hold
    unmarked
  - `data-source-path.json`: a path the configuration reads into a data source's sensitive map,
    by a key; terraform_remote_state copies that map into its `outputs` unmarked, as OpenTofu
    marks it
- `review/`: real plans the reviewers made with OpenTofu 1.12.1, from configs of terraform_data
  alone, a deposed object written into the state where there is one:
  - `deposed-cbd.json`: a deposed object's destroy, and a removal from state
  - `keys.json`: a sensitive `for_each` key, which OpenTofu prints in the address, and sensitive
    keys elsewhere
  - `life.json`: a replacement created before it's destroyed, and a removal from state
  - `over.json`: sensitive values in child modules and a sensitive output, beside changes to
    numbers and strings no secret equals
  - `partial.json`: an attribute partly known only after apply
  - `state-destroy.json`: a destroy plan
  - `deferred-data.json`: a data source read during apply, from the tls provider; its planned
    values lack the marks the provider's schema gives its change's after
  - `webhook.json`: a replacement, from the github provider, of a block whose secret the planned
    values leave unmarked within a list
  - `local-replace.json`: a replacement, from the local provider, whose planned values leave its
    content unmarked
  - `check-data.json`: a local provider data source inside a `check` block, read during apply,
    whose planned values lack its schema's marks
  - `helm-deferred.json`: helm provider `helm_template` data sources with `set_sensitive`, one
    read now and one deferred to apply, whose planned values lack its schema's marks

  Their secrets are planted strings.

  and plans the reviewers wrote by hand, in the form OpenTofu writes, to hold marks no config
  makes:
  - `drift-made-sensitive.json`: a drift whose change marks the value it drifted to
  - `pathmisfit.json`: a path forcing a replacement, by a name, past a list its marks don't fit
  - `toplevel.json`: a resource marked sensitive whole
  - `unkmisfit.json`: unknown marks naming a part under a list its marks don't fit
  - `replace-nested.json`: a replacement whose planned values leave a nested block's secret
    unmarked, as `webhook.json`'s do
  - `copy-marks.json`: planned values that mark a list's element its change leaves unmarked
  - `prior-output-after.json`: an output made sensitive in part, whose prior copy holds its after,
    as OpenTofu writes an output's new value there once it's known
  - `names-under-absent.json`: marks that mark nothing, naming a part under an attribute the
    after leaves out
- `errored/`: real plans that failed, which Read refuses:
  - `precondition.json`: a precondition failed after a delete was planned
  - `import-id.json`: an import whose id is sensitive
- `drift-deleted.json`: real drift, made once by hand: the time provider's `time_rotating`,
  applied, its rotation moved into the past in the state, then planned; OpenTofu finds it gone and
  plans it back. The demo world can't make drift: terraform_data never changes outside OpenTofu.
- `drift-update.json`: written by hand, in the form OpenTofu writes, as no offline provider makes
  a resource change outside OpenTofu. It holds together: each change's before is the drift's after
  and the prior state, and its after the planned values. A database's storage grown outside
  OpenTofu and put back, beside its sensitive password, which changes nowhere; an instance's tags
  changed and left alone (no-op); a bucket's setting changed outside and left while its plan
  changes its tags; and a security group's rule added outside and taken away, its ingress a set
  of objects. The password is a planted secret.
