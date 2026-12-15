# terrace.hcl: say what each part of the estate needs

`terrace.hcl` tells terrace which parts of your Terragrunt estate are dangerous, and what each verb needs there. Terragrunt already knows your units and their order, so the file holds only policy: tiers, the account guard, the AWS profiles each tier runs with, and a few settings beside them.

## An example estate's config

```hcl
default {
  apply         = "allow"
  destroy       = "human"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
}

tier "production" {
  match         = ["*/production/**"]
  apply         = "human"
  destroy       = "never"
  plan_expiry   = "1h"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}

tier "legacy" {
  match     = ["*/legacy/**"]
  apply     = "never"
  destroy   = "never"
  plan_args = ["-lock=false"]
}

account_guard {
  file      = "account.hcl"
  attribute = "locals.account_id"
}

data_holding = ["terraform_data"]
parallelism  = 10
```

With this file:

- the agent applies anything outside production and legacy with no approval, and waits for your approval before any destroy there;
- every apply under `acme-prod/production` waits for your approval, and one that deletes or replaces also needs your delete sign-in, as the tier names one;
- nothing under `acme-shared/legacy` can be applied or destroyed, and its plans never lock state;
- before it touches state, each run checks that its login reaches the account whose ID the account's `account.hcl` names.

## Where terrace finds it

terrace walks up from the folder you're in to find `terrace.hcl`, the way git finds `.git`. That folder is the root, and every target and tier path is read from there. The walk stops at the top of the checkout you're in, so a worktree nested in another checkout reads its own file.

A second `terrace.hcl` above the first, in the same checkout, is an error that names both. With no `terrace.hcl` at all, the root is the top of the checkout you're in.

## No file means strict

Without `terrace.hcl`, terrace still runs:

- `terrace plan` and `terrace output` run anywhere;
- every apply and destroy waits for your approval;
- there's no account check, though OpenTofu's own `allowed_account_ids` still holds wherever a provider sets it.

So the agent can plan from the first minute, and applies nothing until the file opens a tier. A file that leaves something out is strict in the same way: a `default` block without `apply` or `destroy`, or no `default` block, gives `human`.

## Tiers match units

Each `tier` block names the units it covers in `match`, a list of path globs read from the root:

| Glob | Matches |
|---|---|
| `*` | any one folder name, or part of one |
| `**` | any number of folders, including none |
| `?` and `[a-c]` | one character, as in a shell |
| `[^a-c]` | one character not in the class |

A unit takes the first tier it matches, in file order, so put narrow tiers above broad ones. Units that match no tier take the `default` block.

A run takes the strictest setting among all its units, so a folder that holds one production unit is a production run. `never` beats `human`, which beats `allow`. This holds for a target as high as the root: applying the whole estate asks what its strictest unit needs.

## What each verb can need

`apply` and `destroy` each take one of three values:

| Value | The run |
|---|---|
| `allow` | applies with no question |
| `human` | waits for your approval |
| `never` | is refused before it starts |

`destroy` governs the `destroy` command. Deletes and replacements inside an apply are the `apply` setting's. In a `human` tier, a delete, a replace or a destroy takes the same approval as any change, and what you approve leads with what gets destroyed. Where the tier names a `delete_signin`, it also needs the delete sign-in after your approval, set up in [Logins and the delete sign-in](credentials.md).

An approved apply uses exactly the saved plans you saw. An approved destroy doesn't: it runs Terragrunt's own destroy, which plans again as it goes. [Known limits](known-limits.md) says what that means.

Plans and outputs are always allowed. A tier can't refuse them, but it can add arguments to them.

A tier that leaves out `apply` or `destroy` takes the `default` block's value. It takes nothing else from `default`: a tier sets its own profiles, arguments and expiry.

## Every setting

Inside `default` and each `tier`:

| Setting | What it holds |
|---|---|
| `match` | the tier's path globs; tiers only |
| `apply`, `destroy` | `allow`, `human` or `never` |
| `plan_args` | extra arguments for OpenTofu's plan |
| `output_args` | extra arguments for its output |
| `plan_expiry` | how long a plan lasts, as `"30m"` or `"2h"`; one hour if unset |
| `plan_profile` | the AWS profile plans run with |
| `apply_profile` | the AWS profile applies run with |
| `delete_signin` | optional: the profile of a delete sign-in, which a delete, a replace or a destroy then also needs after your approval. Name one only where you already have a separate AWS role that can delete; terrace never needs one made for it |

At the top of the file:

| Setting | What it holds |
|---|---|
| `account_guard` | a block: the guard `file` and the `attribute` that holds the account ID |
| `data_holding` | resource types to add to the list that raises a red flag |
| `parallelism` | how many units run at once |
| `source_map` | module sources mapped to local checkouts, for `--local` |

## How a run combines its tiers

One run often spans several tiers. terrace combines them so that nothing gets looser:

- **Plan arguments:** every tier's, each once, in file order. Terragrunt passes one set to every unit, and leaving out `-lock=false` would lock a state that mustn't be locked.
- **Expiry:** the shortest of any tier in the run.
- **Profiles:** all the units must agree on one profile for each phase. If two units need different ones, the run is refused, with a command for each account.

A few plan arguments are refused before the run starts, because terrace reads the plan itself: `-destroy`, `-json`, `-out` and `-detailed-exitcode`. A destroy also refuses `-target` or `-target-file`, and `-exclude` or `-exclude-file`, because Terragrunt's destroy can't narrow the same way.

## Profiles and `{account}`

A profile name may hold `{account}`, which terrace fills with the unit's account name. One tier then serves every account:

```hcl
delete_signin = "{account}-delete"
```

In `acme-prod`, that gives `acme-prod-delete`. An account is a folder holding the guard file, and its name is that folder's name. So `{account}` needs an `account_guard` block: without one it's an error.

A tier that names no profile for a phase runs with the AWS login already in your environment, and the run's record says so. [Logins and the delete sign-in](credentials.md) covers the profiles in full.

## The account guard

```hcl
account_guard {
  file      = "account.hcl"
  attribute = "locals.account_id"
}
```

```hcl
# acme-prod/account.hcl
locals {
  account_id = "111122223333"
}
```

Before a run starts, terrace asks AWS, once per account, which account the run's profile logs in to. If the account isn't the one in the nearest `account.hcl` above the unit, the run is refused before it touches state. The refusal names the unit, both account IDs and the profile.

With the guard set, a unit with no guard file above it can't be applied or destroyed. Its plans and outputs still run.

The guard is the fast check. OpenTofu's `allowed_account_ids` in a provider is the hard one, and it holds even when someone runs OpenTofu without terrace.

## Data-holding types

A delete or replacement of a resource that holds data raises a red flag in the plan. terrace ships a list of AWS types, including:

- `aws_db_instance`, `aws_rds_cluster` and `aws_dynamodb_table`;
- `aws_s3_bucket`, `aws_ebs_volume` and `aws_efs_file_system`;
- `aws_kms_key`, `aws_secretsmanager_secret` and `aws_route53_zone`.

`data_holding` adds your own types to that list. A name ending in `*` covers every type it begins, as `aws_fsx_*` does.

## Units at once, and local modules

`parallelism` caps how many units Terragrunt runs at once, through its `--parallelism`. Left unset, Terragrunt's own default holds. Set it if a large plan in one account hits the AWS login rate limit.

`source_map` maps a module source to a local checkout. `--local` on a plan, apply or destroy passes it to Terragrunt's `--source-map`:

```hcl
source_map = {
  "git::https://example.com/mods.git" = "../mods"
}
```

## When the file has a mistake

A file terrace can't read stops every command that starts a run or reads the estate. It prints HCL's own diagnostic, at the file and line, and runs nothing. That covers bad HCL, an unknown block or setting, and a value out of its set, such as `apply = "alow"`.

`show`, `watch`, `wait`, `approve`, `cancel`, `note` and `runs` still work, so a run already going can be watched and cancelled while you fix the file.

## Related

- [Logins and the delete sign-in](credentials.md): the profiles and the delete sign-in.
- [Agents](agents.md): how the agent runs terrace, and how you approve its runs.
