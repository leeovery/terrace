# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.4.0] - 2026-12-18

Approval now stays with you: the agent can never approve a run, and deletes no longer need a second sign-in unless a tier asks for one.

💥 Breaking
- `terrace claude` and the hidden `terrace hook` are gone, so Claude Code's ask rules, hook and skill are no longer written or checked — run `terrace init` instead.
- `terrace approve` run by the agent, with no terminal or with `--json`, is refused for every run (exit 3, kind `never`, reason `needs_a_person`) — approve in your own terminal with `terrace watch <code>` or `terrace approve <code>`.
- A delete, replace or destroy in a `human` tier no longer needs a delete sign-in unless the tier names a `delete_signin` — your approval alone now applies it, so name one in tiers where you want the second sign-in kept.
- `accounts --json` no longer gives `can_delete`, `tiers_without_delete_sign_in`, or the profiles' `can_delete`, `unchecked`, `deleters` and `checked_at`, and the `signin_missing` error reason is gone.
- Progress output no longer reports a `write_access` part.

✨ Added
- `terrace init` writes a starting `terrace.hcl` where the repo has none, and adds a section to `CLAUDE.md` that points the agent at `terrace agent` — safe to run again, with `--json` output.

🔧 Changed
- What you approve now leads with how many resources will be destroyed, in the question, the compact summary and Home's run rows.
- Runs whose tier names a delete sign-in that isn't set up now say "can't be approved: its delete sign-in wasn't set up" and give the steps to fix it and plan again.
- `terrace accounts` and Home no longer show write-access warnings, and `accounts` lists only the delete sign-ins that tiers name.
- `terrace setup` and the agent guide describe approval in your own terminal, with `terrace init` replacing the Claude Code wiring.

🗑️ Removed
- The daily write-access check, which asked AWS whether your everyday login could delete, no longer runs, and needs no IAM permissions.
- Records whose approval came via `claude_code_prompt` are no longer read.

## [0.3.0] - 2026-12-15

Every error, message and ending in terrace now leads with terrace's own words, with the raw text of tools and AWS kept as detail.

💥 Breaking
- `--json` errors now always carry a `kind` (new `cloud` and `internal` kinds), and `cloud` and `internal` errors exit 1 — scripts that read error documents should expect these.
- `terrace approve --question` now rejects text that isn't a question like `r1q1` as a usage error — only terrace's hook should pass it.

✨ Added
- Errors show terrace's explanation first, with the tool's, AWS's or the system's raw text indented and faint beneath it, and in `--json` as a new `detail` list.
- `--json` errors gain a `reason` that refines the kind, such as `logged_out`, `expired`, `tool_old`, `terrace_hcl` or `interrupted`.
- An interrupted command now says "the command was interrupted" and exits 130, with kind `state` and reason `interrupted`.
- `terrace accounts` flags each tier where you approve but no delete sign-in is named, with `tiers_without_delete_sign_in` in `--json`.
- `terrace accounts` explains what a delete sign-in is and names which logins can delete.
- Plans show what they're doing above the key line, such as "planning 40 units" or "planning round 2 of 2".
- A unit whose error its Terragrunt config ignores reads "error ignored" instead of "excluded".
- Home's logins line counts accounts logged in and logged out when the names won't fit, and points to `terrace accounts`.

🔧 Changed
- The question, compact summary and Claude Code's one-line prompt say what will change and what Yes does, such as "Yes applies 39 changes across 23 units; 3 resources will be destroyed".
- Every ending closes with "next", each step with a lead saying what its command does, and a run that ends without applying says to run it again.
- Expired runs say how far they came: "not approved", "approved, not applied", "waiting for the delete sign-in" or "plan expired, not applied".
- Vocabulary is consistent across the CLI: "approval", "login", "delete sign-in" and "git repository" replace "click", "sign-in" and "work tree".
- A plan taken to apply reads "applied" rather than "planned" in watch's last run and `runs`.
- `terrace runs` has a heading row, counts runs whose record can't be read, and words expiry as the close does.
- A plan held for later reads "can still be applied", and its key `q` reads "not now".
- Waiting runs show "plan expires" with its day where it falls on another day, and "you stopped watching at" after a detach.
- The delete sign-in block names your delete sign-in and its profile, and says your approval still counts when a sign-in fails.
- `terrace approve`'s success message says the run "goes on to apply" and its refusals are reworded.
- Terragrunt failures name the step that failed, and HCL diagnostics are shown in full under a lead that counts them.
- Usage errors for unknown commands and flags are in terrace's words and point to `--help`.
- `terrace claude` says what it will add and what each item does, then what to commit, and reports when a setting undoes the hook.
- The agent's guide, setup guide and docs use "user", "approval" and "delete sign-in", and the credentials page is retitled "Logins and the delete sign-in".

🗑️ Removed
- `terrace hook` no longer appears in `--help`.

🐛 Fixed
- The hook refuses `terrace approve` on a run with no delete sign-in set up, instead of asking you a Yes that always failed.
- A mistyped command before a flag is refused as "no such command", not as a missing flag.
- A late approve after an approval had already landed no longer plans the run again.
- `terrace claude` no longer says "nothing to add" when a setting undoes the hook.
- A login check AWS refused, or a failure of the AWS config or its cached files, is worded as such rather than as the cloud naming credentials.
- Home's waiting row keeps its flags visible when the line is tight.

🔒 Security
- Built with Go 1.27.5, fixing four reachable standard-library vulnerabilities in `net/http` and `encoding/json`.

## [0.2.0] - 2026-12-08

💥 Breaking
- `terrace setup` now prints a setup guide instead of writing Claude Code files, and `terrace guide` is now `terrace agent` — use `terrace claude` to write the ask rules, hook and skill into the repo.

✨ Added
- `terrace setup` prints a guide your AI agent follows to set terrace up for an estate — it reads the estate, works out tiers and profiles with you, writes `terrace.hcl` and checks it.
- `plan`, `apply`, `destroy`, `ls`, `accounts`, `output` and `cancel` show a live header and a working line while they check, with the time elapsed, then settle into the result.
- Home shows "checking logins" with a spinner until the first login answers, and says the accounts are unknown when no `account_guard` names them.
- Credentials that run a `credential_process` (such as an MFA prompt) are asked for before terrace takes over the terminal, and the answer is reused.

🔧 Changed
- Login and write-access checks run several accounts at once, which is faster across large estates without tripping Identity Center's rate limit.
- `terrace accounts` leaves out accounts terrace doesn't know when there is no `account_guard`, and points to the guard instead.
- Ctrl-\ now ends a list cleanly and puts the terminal back, and typed keys no longer disturb the live block while a list is gathering.

🐛 Fixed
- Concurrent renewals of an Identity Center session sign-in no longer race and refuse each other's refresh token.
- A terminal continued in the background and brought back to the foreground now has its key handling restored.
- Panics inside home's background work now report on one line.

## [0.1.0] - 2026-11-30

Initial release.
