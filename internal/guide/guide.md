# terrace: the agent's guide

terrace runs this repo's Terragrunt and OpenTofu for you and the user together. Every plan, apply and destroy is a shared run with a code, like `k7f2`, that the user can follow in their own terminal. The repo's tiers decide which runs need the user's approval.

## Run terrace, never the raw tools

- Plan, apply and destroy through terrace. Under `terragrunt`, `tofu` or `terraform`, these are refused: `apply`, `destroy`, `import`, `taint`, `untaint`, `force-unlock`, `refresh`, `test`, `init -migrate-state` and `init -force-copy`, `workspace delete`, `state rm`, `state mv`, `state push` and `state replace-provider`, and Terragrunt's `backend delete`, `backend migrate` and `backend bootstrap`, and its older `apply-all` and `destroy-all`.
- Reads stay yours: `plan`, `show`, `output`, `validate`, `state list`, `state show` and `state pull`, and any command's `-help`. Housekeeping (`init`, `fmt`, caches) goes to Terragrunt directly.
- Imports, moves and removals go through OpenTofu's `import`, `moved` and `removed` blocks, applied with terrace.
- Never apply, destroy or write state through an alias, a script or a make target, and write tool commands with literal words: a tool's command terrace's hook can't read is refused.

## A run

1. Start it with `--json`: `terrace plan <target> --json`, `terrace apply <target> --json` or `terrace destroy <target> --json`. `.` is the folder you're in. `--with-deps` adds the units the target depends on, `--local` takes modules from local checkouts, `--affected` takes only the units this branch changed. It returns at once, with the run's `code`.
2. Hand the user `terrace watch <code>`, so they can follow it.
3. Follow it with `terrace wait <code> --json`, run in the background. It returns when the run ends or needs approval, never at the question it's already at: wait again to follow on.

## Approval

- When `wait` returns a run `waiting`, or a plan `planned` with its offer to apply standing, paste `summary.compact` into chat unchanged. Then add your own read, labelled `My read, as the agent:`. You may attach it to the run with `terrace note <code> "<text>"`; it shows to the user at approval.
- To ask for approval, run `terrace approve <code>` alone, as the whole command line: Claude Code asks the user, showing terrace's own summary of the run. Or leave the user to approve in their own terminal. Any other form of approve is refused.
- Words in chat never approve, the user's included. A dismissed prompt approves nothing, and the run keeps waiting.
- After a Yes, `approve` says the run is `applying`, or `destroying` for a destroy, and exits 0: follow it with `wait`. A run that deletes or replaces then waits for the delete sign-in, and `approve` exits 4. The sign-in happens in the user's terminal alone, at `terrace watch <code>`. Never pass on a sign-in link or code, and never ask the user for one.
- A Yes that comes after the plan expired approves nothing: terrace plans again as a new run, `approve` names its code and exits 5. Follow the new run.
- Where the question was answered or moved on before the Yes, `approve` exits 1 and says what the run is doing; where it asks again, approve again.
- `approve` exits 2 where it names no question, as when run other than through Claude Code's prompt, and 3 where the repo's Claude Code settings lack terrace's ask rules and hook, or any Claude Code settings undo it: hand the user `terrace claude`, or the setting approve names, to remove.
- A run that carries `held` waits for a login, not an approval: hand the user `held.login`.
- A run that carries `signin_missing` can't be approved: don't ask. It waits until it's rejected, cancelled or expires; hand the user `terrace accounts`, which shows how to set the sign-in up, then plan again. `approve` on it exits 3.
- You can't reject a run; you can `terrace cancel <code>`.

## When a run ends

Report its summary, and point to `terrace show <code>` for the detail, never to a file. `terrace show <code> <unit> --json` gives a unit's changes, `terrace show <code> <address> --json` one resource, and `terrace show <code> --log` the tools' own output.

## Refusals

- With `--json`, every refusal and error is one object, `error`, holding its `kind`, its `message`, the `run` in the way where there is one, and `next`, the commands that get past it, each a `lead` and a `command`. `approve` and `note` take no `--json`, and print a refusal on stderr as plain words, with its next steps after them.
- An `overlap` refusal names the run in the way in `error.run`: wait for that run with `terrace wait`, then try again.

## Exit statuses

- 0: done as asked. A run started with `--json`, a run done, a plan with or without changes, a list printed, an approval recorded.
- 1: a run failed, or terrace hit an error of its own: `not_waiting`, a record it can't read, its `state` folder failing.
- 2: a `usage` error, such as an unknown command or flag or a missing argument, or a code no kept run has, `not_found`.
- 3: refused before it started: kinds `never`, `overlap`, `profiles`, `signed_out`, `account_mismatch`, `no_account`, `version`, `config`, `no_units`, `no_repo`.
- 4: the run waits for the user, for the click or the delete sign-in.
- 5: the run ended without applying: rejected, cancelled or expired.

## JSON

Times are RFC 3339 with their offset, durations seconds, unit paths slash paths from the repo's root (`.` for the root). A list is `[]` where it holds nothing; a field marked optional is absent where it doesn't apply. A sensitive value is never shown: it reads `"sensitive": true`.

### A run

`wait --json`, `show <code> --json` and the start commands' `--json` give a run. `runs --json` gives `runs`, a list of today's runs without their summaries.

| field | holds |
|---|---|
| `code`, `verb`, `target`, `flags` | the run's code; `plan`, `apply` or `destroy`; its target from the root; `with_deps`, `local`, `affected` |
| `tier`, `by` | its tier; `agent` or `you`, who started it |
| `started_at`, `ended_at` | when it started; when it ended, optional |
| `state` | `planning`, `planned` (a plan whose offer stands), `waiting` (for the click), `signing_in`, `applying`, `destroying`, `cancelling`, `done`, `failed`, `cancelled`, `rejected` (the user said no) or `expired` |
| `needs` | `none`, `click` or `click_and_signin`: what its last question asked |
| `round`, `rounds` | the round it's in, of how many |
| `expires_at` | when its plan expires, while a plan is live |
| `watch`, `next` | the command that follows it; the steps after its close, each a `lead` and a `command` |
| `notes` | your notes on it, each `text` and `at` |
| `held` | optional: a click held for a login, `profile` to sign in to and `login`, the command that signs it in |
| `signin_missing` | optional, true while its question waits: nothing can approve it, as it needs the delete sign-in and that wasn't set up when it started |
| `offer_refused` | optional: why a plan's offer can't be taken, `kind` (`never`, `no_account` or `profiles`), `tiers` and `units` |
| `stopped_while`, `stopped_said` | optional: what it was doing when its process stopped without closing it, and that process's last stderr lines |
| `unreadable` | optional: its record can't be read in full, `kind` (`version`, a later terrace's; `state`, refused by the system) and `folder` |
| `summary` | optional: its latest plan, once planned |
| `results` | optional: each unit's outcome, once it has applied |
| `unchanged`, `excluded` | optional, once closed: the units with nothing to change; those Terragrunt left out, each `unit` and `reason` |

### `summary`

| field | holds |
|---|---|
| `round`, `planned_at`, `expires_at`, `needs` | the plan's round, when it planned and expires, and what it needs |
| `flags` | each a `level` (`red`, `amber`, `note` or `error`), a `kind`, optional `address`, `deposed` and `unit`, and its facts, each optional: `forced_by`, `holds_data`, `then`, `from`, `wait` (`reason` and `from`), `mocks` (`units`, `folders`), `count`, `diagnostic` |
| `totals` | counts of `add`, `change`, `replace`, `destroy`, `import`, `move`, `forget` (removed from state) |
| `destroyed_or_replaced` | each `unit`, `kind`, `address`, optional `deposed` and `why` |
| `units` | each unit with changes: `unit`, `name`, `totals`, `changes`, `outputs` |
| `unchanged`, `excluded` | units with nothing to change; units Terragrunt left out, each `unit` and `reason` |
| `not_planned` | units the round didn't plan, each `unit` and optional `needs`, the unit whose failure stopped it |
| `notes`, `compact` | your notes; the compact summary, to paste unchanged |

A change is a `kind`, an `address`, and optional `deposed`, `from` (where a move takes it from), `imports`, `why` (the plan's reason) and `attributes`. An attribute is a `name`, optional `before` and `after`, optional `why` (`forces_replacement`, `drift`), `sensitive` and `known_after_apply`.

### `results`

| field | holds |
|---|---|
| `unit`, `outcome` | the unit; `applied`, `failed`, `skipped`, `not_reached`, `cancelled`, or `unknown`: it may have applied |
| `round`, `duration` | the round it was in; how long it took, optional |
| `applied`, `planned` | the changes it applied, of how many |
| `needs` | optional: the failed unit a skipped unit needed |
| `unreached` | optional: how the run ended before its round |
| `why` | optional: why it reads `unknown`, `killed` where terrace killed Terragrunt at the end of its grace |
| `mocks`, `account_mismatch` | optional: the mock outputs that kept it from applying; the account guard holding it back, `expected`, `found`, `profile` |
| `not_applied`, `standing`, `diagnostic` | optional: the changes that didn't apply, the resources that stand as they were, OpenTofu's lines where it failed |

### `show <code> <unit>` and `show <code> <address>`

`show <code> <unit> --json` gives `code`, `unit`, `name`, `round`, the unit's `flags`, its `resources` and its `outputs`. `show <code> <address> --json` gives `code`, `unit`, `name`, `round` and one `resource` with every attribute. A resource is a change, as above, with its `flags`.

### `ls`, `accounts` and `output`

`ls --json` gives `units`, a list:

| field | holds |
|---|---|
| `unit`, `tier` | the unit; the tier its path takes |
| `excluded` | Terragrunt leaving it out of the newest kept run over it, `reason` and `run`; null where none did |
| `last_apply` | optional: `at`, `run`, `verb` and `state` of the newest kept run that applied it |
| `drift` | optional: `resources`, `run` and `at` of the newest plan that found it changed outside terrace |
| `runs` | the runs that hold it, each `code`, optional `verb`, `state`, `totals` and `unreadable` |

`accounts --json` gives `accounts`, a list, each with `name` and `id` (optional), `tiers`, `signed_in` and `can_delete` (true, false, or null where terrace couldn't tell), `profiles` and `delete_sign_ins` (each `profile` and `set_up`). A profile:

| field | holds |
|---|---|
| `profile`, `phases` | the profile, absent for the environment's own credentials; `plan`, `apply` |
| `signed_in`, `signed_in_until`, `sign_in_renews`, `expired_at` | whether its credentials work (null where it couldn't be told); until when, optional; true for a sign-in that renews itself; when it ended, optional |
| `login`, `reaches` | optional: the command that signs it in; the account it reaches where the guard expects another |
| `login_unchecked` | optional: why `signed_in` is null, `reason` (`out_of_reach`, `environment_empty`) and `detail` |
| `can_delete`, `unchecked`, `deleters`, `checked_at` | whether it can delete; why that's null, `reason` and `detail`; what can delete; when the cloud was asked |

`output --json` gives `units`, a list, each `unit` and `result` (Terragrunt's, as `succeeded`, `failed` or `excluded`), optional `reason`, `cause` and `diagnostic`, `outputs` by name where it read (each `sensitive` and `value`), and `unreadable` (`json`, `cut` or `empty`) where its outputs couldn't be read.
