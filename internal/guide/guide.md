# terrace: the agent's guide

terrace runs this repo's Terragrunt and OpenTofu for you and the user together. Every plan, apply and destroy is a shared run with a code, like `k7f2`, that the user can follow in their own terminal. The repo's tiers decide which runs need the user's approval.

## Run terrace, never the raw tools

- Plan, apply and destroy through terrace. Raw `apply`, `destroy`, `import`, `taint`, `untaint`, `force-unlock`, and `state rm`, `state mv`, `state push` and `state replace-provider`, under `terragrunt`, `tofu` or `terraform`, are refused.
- Reads stay yours: `plan`, `show`, `output`, `validate`, `state list`, `state show` and `state pull`. Housekeeping (`init`, `fmt`, caches) goes to Terragrunt directly.
- Imports, moves and removals go through OpenTofu's `import`, `moved` and `removed` blocks, applied with terrace.

## A run

1. Start it with `--json`: `terrace plan <target> --json`, `terrace apply <target> --json` or `terrace destroy <target> --json`. `.` is the folder you're in. `--with-deps` adds the units the target depends on, `--local` takes modules from local checkouts, `--affected` takes only the units this branch changed. It returns at once, with the run's `code`.
2. Hand the user `terrace watch <code>`, so they can follow it.
3. Follow it with `terrace wait <code> --json`, run in the background. It returns when the run ends or needs approval, never at the question it's already at: wait again to follow on.

## Approval

- When `wait` returns a run `waiting`, or a plan `planned` with its offer to apply standing, paste `summary.compact` into chat unchanged. Then add your own read, labelled `My read, as the agent:`. You may attach it to the run with `terrace note <code> "<text>"`; it shows to the user at approval.
- To ask for approval, run `terrace approve <code>` alone, as the whole command line: Claude Code asks the user, showing terrace's own summary of the run. Or leave the user to approve in their own terminal. Any other form of approve is refused.
- Words in chat never approve, the user's included. A dismissed prompt approves nothing, and the run keeps waiting.
- After a Yes, `approve` says the run is applying; follow it with `wait`. A run that deletes or replaces then waits for the delete sign-in, which happens in the user's terminal alone, at `terrace watch <code>`. Never pass on a sign-in link or code, and never ask the user for one.
- A run that carries `held` waits for a login, not an approval: hand the user `held.login`.
- You can't reject a run; you can `terrace cancel <code>`.

## When a run ends

Report its summary, and point to `terrace show <code>` for the detail, never to a file. `terrace show <code> <unit> --json` gives a unit's changes, `terrace show <code> <address> --json` one resource, and `terrace show <code> --log` the tools' own output.

## Refusals

- Every refusal and error is `{"error": {"kind", "message", "run", "next"}}`; `next` holds the commands that get past it, each a `lead` and a `command`.
- An `overlap` refusal names the run in the way in `error.run`: wait for that run with `terrace wait`, then try again.

## Exit statuses

- 0: done as asked. A run started with `--json`, a run done, a plan with or without changes, a list printed, an approval recorded.
- 1: a run failed, or terrace hit an error of its own: `not_waiting`, a record it can't read, its `state` folder failing.
- 2: a `usage` error, such as an unknown command or flag or a missing argument, or a code no kept run has, `not_found`.
- 3: refused before it started: kinds `never`, `overlap`, `profiles`, `signed_out`, `account_mismatch`, `no_account`, `version`, `config`, `no_units`, `no_repo`.
- 4: the run waits for the user, for the click or the delete sign-in.
- 5: the run ended without applying: rejected, cancelled or expired.

## JSON

- A run: `code`, `verb`, `target`, `flags`, `tier`, `by` (`agent` or `you`), `started_at`, `state`, `needs` (`none`, `click` or `click_and_signin`), `round` and `rounds`, `expires_at` while a plan is live, `ended_at` once it has ended, `watch`, `next`, `notes`; and where they apply, `held`, `unreadable` and `stopped_said` (the last lines a run's process wrote as it stopped).
- `state`: `planning`, `planned` (a plan whose offer stands), `waiting` (for the click), `signing_in`, `applying`, `destroying`, `cancelling`, `done`, `failed`, `cancelled`, `rejected` (the user said no) and `expired`.
- Once planned, `summary`: `round`, `planned_at`, `expires_at`, `needs`, `flags` (each a `level` of `red`, `amber`, `note` or `error`, a `kind`, an `address`, a `unit` and its facts), `totals` (`add`, `change`, `replace`, `destroy`, `import`, `move`, `forget`), `destroyed_or_replaced`, `units`, `unchanged`, `excluded`, `not_planned`, `notes` and `compact`.
- Once applied, `results`: each unit's `outcome` (`applied`, `failed`, `skipped`, `not_reached`, `cancelled`, or `unknown`: it may have applied), its duration, and OpenTofu's diagnostic where it failed.
- `runs --json` gives `{"runs": [...]}`, today's runs without their summaries. `ls --json`, `accounts --json` and `output --json` give the units, the accounts and their logins, and each unit's outputs. A sensitive value is never shown: it reads `"sensitive": true`.
