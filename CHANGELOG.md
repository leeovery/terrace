# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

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
