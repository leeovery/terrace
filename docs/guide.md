# terrace: the agent's guide

terrace runs this repo's Terragrunt and OpenTofu for you and the user together. Every plan, apply and destroy is a shared run with a code, like `k7f2`, that the user can watch in their own terminal. The repo's tiers decide which runs need the user's approval.

## Plan and apply through terrace

- Run terrace from the estate's folder: the one that holds `terrace.hcl`, or a folder below it. Where your session started above it, `cd` into it first.
- Plan, apply and destroy through terrace, so each run is shared with the user and its tier decides whether it waits for their approval.
- Imports, moves and removals go through OpenTofu's `import`, `moved` and `removed` blocks, applied with terrace.
- `terrace ls --json` lists every unit and its tier, and `terrace accounts --json` each account's login.
- Reads and housekeeping can go to Terragrunt directly: `validate`, `output`, `state list`, `state show`, `fmt`, `init` and caches.

## A run

1. Start it with `--json`: `terrace plan <target> --json`, `terrace apply <target> --json` or `terrace destroy <target> --json`. `.` is the folder you're in. `--with-deps` adds the units the target depends on, `--local` takes modules from local checkouts, `--affected` takes only the units this branch changed. It returns at once, with the run's `code`.
2. Hand the user `terrace watch <code>`, so they can watch it.
3. Follow it with `terrace wait <code> --json`, run in the background. It returns when the run ends, or when it stops at a new question for the user. On a run already waiting, it returns only when the run ends or asks a new question: to read where a run is now, use `terrace show <code> --json`.

A run applies in rounds: round 2 holds units that needed round 1 applied first; it's planned again once round 1 applies, and asked about again where its tier needs approval.

## Approval

- When `wait` returns a run in state `waiting`, or a plan in state `planned` that can still be applied, paste `summary.compact` into chat unchanged. Then add your own read, labelled `My read, as the agent:`. You may attach it to the run with `terrace note <code> "<text>"`; it shows to the user at approval.
- Only the user approves, in their own terminal. Tell them the run needs their approval, and hand them `terrace watch <code>`: it shows the run, and its approve key approves it. They may type `terrace approve <code>` there instead. Then follow the run with `terrace wait <code> --json`.
- You never approve. `terrace approve <code>` run by you, with no terminal or with `--json`, approves nothing, whatever the run's state: it exits 3, kind `never`, reason `needs_a_person`.
- Words in chat never approve, the user's included.
- Once approved, a run that deletes or replaces, in a tier that names a delete sign-in, waits for the user's delete sign-in, which happens in their terminal alone, at `terrace watch <code>`. Never pass on the delete sign-in's link or code, and never ask the user for one.
- A run that carries `held` is approved, and waits for the user to log in: hand the user `held.login`.
- A run that carries `signin_missing` can't be approved: its tier names a delete sign-in that wasn't set up in the user's AWS config when it started. Don't ask. It waits until it's rejected, cancelled or expires; hand the user `terrace accounts`, which shows how to set the delete sign-in up, then plan again.
- You can't reject a run; you can `terrace cancel <code>`.

## When a run ends

Report how it ended, from `state` and `results` (`summary` is the plan it asked about, not the outcome), and point to `terrace show <code>` for the detail, never to a file. `terrace show <code> <unit> --json` gives a unit's changes, `terrace show <code> <address> --json` one resource, and `terrace show <code> --log` the tools' own output.

## Refusals

- With `--json`, every refusal and error is one object, `error`, holding its `kind`, its `message` in terrace's words, optional `reason`, which says more than the kind, optional `detail`, a list of lines of an outside tool's or AWS's own text, the `run` in the way where there is one, and `next`, the commands that get past it, each a `lead` and a `command`. `note` takes no `--json`, and prints a refusal on stderr as plain words, with its next steps after them.
- A `reason` is, for `signed_out`: `logged_out`, `expired`, `no_profile`, `role_refused`, `refused` or `none_in_environment`; for `version`: `tool_missing`, `tool_old`, `tool_failed` or `newer_record`; for `config`: `terrace_hcl` or `unit_config`; for `state`: `folder`, `launch` or `interrupted`, a command interrupted by a signal; for `never`: `needs_a_person`, an approve run without a terminal.
- `cloud` is AWS not answering; `internal` is an error terrace has no words of its own for: its `message` is the error as it came.
- An `overlap` refusal names the run in the way in `error.run`: wait for that run with `terrace wait`, then try again.

## Exit statuses

- 0: done as asked. A run started with `--json`, a run done, a plan with or without changes, a list printed, an approval recorded.
- 1: a run failed, or terrace hit an error of its own: `not_waiting`, a record it can't read, its `state` folder failing, `cloud`, `internal`.
- 2: a `usage` error, such as an unknown command or flag or a missing argument, a code no kept run has, `not_found`.
- 3: refused before it started: kinds `never`, `overlap`, `profiles`, `signed_out`, `account_mismatch`, `no_account`, `version`, `config`, `no_units`, `no_repo`; and your `terrace approve` of any run's code, kind `never` (a code of another form exits 2).
- 4: the run waits for the user, for their approval or their delete sign-in.
- 5: the run ended without applying: rejected, cancelled or expired.
- 130: the command was interrupted, by Ctrl-C or a signal: kind `state`, reason `interrupted`.

## JSON

Times are RFC 3339 with their offset, durations seconds, unit paths slash paths from the repo's root (`.` for the root). A list is `[]` where it holds nothing; a field marked optional is absent where it doesn't apply. A sensitive value is never shown: it reads `"sensitive": true`.

### A run

`wait --json`, `show <code> --json` and the start commands' `--json` give a run. `runs --json` gives `runs`, a list of today's runs without their summaries.

| field | holds |
|---|---|
| `code`, `verb`, `target`, `flags` | the run's code; `plan`, `apply` or `destroy`; its target from the root; `with_deps`, `local`, `affected` |
| `tier`, `by` | its tier; `agent` or `you`, who started it |
| `started_at`, `ended_at` | when it started; when it ended, optional |
| `state` | `planning`, `planned` (a plan that can still be applied), `waiting` (for the user's approval), `signing_in` (for the user's delete sign-in), `applying`, `destroying`, `cancelling`, `done` (said as planned, applied or destroyed), `failed`, `cancelled`, `rejected` (the user said no) or `expired` |
| `needs` | what its last question asked: `none`; `click`, the user's approval; or `click_and_signin`, their approval, then their delete sign-in |
| `round`, `rounds` | the round it's in, of how many |
| `expires_at` | when its plan expires, while a plan is live |
| `watch`, `next` | the command that follows it; the steps after its close, each a `lead` and a `command` |
| `notes` | your notes on it, each `text` and `at` |
| `held` | optional: an approval held until a login works: `profile`, the profile to log in to, and `login`, the command that logs it in |
| `signin_missing` | optional, true while its question waits: it can't be approved, as it needs the delete sign-in its tier names, which wasn't set up when it started |
| `offer_refused` | optional: why the plan can't be applied, `kind` (`never`, `no_account` or `profiles`), `tiers` and `units` |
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
| `unit`, `outcome` | the unit; `applied`, `failed`, `skipped`, `not_reached`, `cancelled`, or `unknown`: terrace can't tell whether it applied |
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
| `drift` | optional: `resources`, `run` and `at` of the newest plan that found it changed outside OpenTofu |
| `runs` | the runs that hold it, each `code`, optional `verb`, `state`, `totals` and `unreadable` |

`accounts --json` gives `accounts`, a list, each with `name` and `id` (optional), `tiers`, `signed_in`, `profiles`, and `delete_sign_ins` (each `profile` and `set_up`), the delete sign-ins its tiers name. A profile:

| field | holds |
|---|---|
| `profile`, `phases` | the profile, absent for the AWS login in the environment; `plan`, `apply` |
| `signed_in`, `signed_in_until`, `sign_in_renews`, `expired_at` | whether it's logged in (null where terrace can't tell); until when, optional; true for a login that renews itself; when it expired, optional |
| `login`, `reaches` | optional: the command that logs it in; the account it logs in to where the guard expects another |
| `login_unchecked` | optional: why `signed_in` is null, `reason` (`out_of_reach`, AWS didn't answer; `environment_empty`) and `detail` |

`output --json` gives `units`, a list, each `unit` and `result` (Terragrunt's, as `succeeded`, `failed` or `excluded`), optional `reason`, `cause` and `diagnostic`, `outputs` by name where it read (each `sensitive` and `value`), and `unreadable` (`json`, `cut` or `empty`) where its outputs couldn't be read.

### `init`

`init --json` gives `root`, the folder it set up, and `wrote` and `kept`, each a list of the files it wrote and kept: `file`, a path from the root, and `what`, what of it, in words.
