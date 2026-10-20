# Spikes

Throwaway experiments that informed the design. They aren't maintained and aren't part of terrace.

## claude-mod (2 October 2026)

A Claude Code mod with an `/infra` sidebar, built against a real multi-account Terragrunt estate:

- **run tab:** units appear as Terragrunt reaches them, with live add/change/destroy counts. Select a unit to see its resource changes. Failures show OpenTofu's own error. "ask claude" hands the run and its log to the session.
- **targets tab:** the estate's tree, coloured by tier. Plan runs a real, read-only `terragrunt run --all plan -lock=false` on the selection. On a production target, a real plan is followed by a simulated apply that waits for Approve or Cancel.
- **accounts tab:** real SSO status per account, with the login command for an expired one.
- **band, status line and toasts:** work at narrow widths when the sidebar is closed.

`ROOT` and `LOGS` in `hooks/register.tsx` point at one machine's checkout and scratch directory. The `.claude-plugin/types/` folder Claude Code generates isn't copied.

Findings are in `docs/design.md` §4.6.

## stacks-probe (3 October 2026)

A two-unit Terragrunt stack (`live/env-a/terragrunt.stack.hcl`) on local state with `terraform_data` resources, run with Terragrunt 1.1.6. Unit `first` sets `no_dot_terragrunt_stack`; unit `second` depends on it through `autoinclude` with mock outputs. Findings are in `docs/design.md` §4.4.
