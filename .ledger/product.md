# Product

terrace is a Go CLI over Terragrunt, which runs OpenTofu or Terraform. It gives a person and an AI agent shared live runs, tiered policy, and a real human approval gate. v1 was built from its build spec, milestone by milestone. 0.4.0 is released and public, through Homebrew and `go install`.

## Approval

- terrace uses the person's own AWS permissions, and never needs a profile, role or permission set made for it (D1).
- In a tier where a person approves, deletes, replaces and destroys take the same approval as any change; every surface the person approves from leads with what gets destroyed or replaced; a delete sign-in is needed only where a tier names one (D6).
- A tier that names a delete sign-in this Mac hasn't set up can't be approved, and every surface says so, pointing to `terrace accounts` and planning again (D12 (Claude's call)).
- With no delete sign-in named, an approved destroy runs under the apply profile, whose login and account the start checks (D13 (Claude's call)).
- Home's waiting row leads with what the run destroys and always says it waits for the person (D14 (Claude's call)).
- terrace doesn't check or warn whether the everyday login can delete (D9 (Claude's call)).
- The setup guide reads the root config's provider and backend, and names in the tiers the profile terrace's checks should test, the provider's own where it names one (D6678x (Claude's call)).
- The account guard checks the account a profile logs in to and assumes no role itself: an account reached through another's role gets a role-chained profile; a provider assuming a role from terrace's profile runs without the guard (D7squx (Claude's call)).
- Tiers match units by path alone, never by an attribute of the estate's own files (D32pak (Claude's call)).

## The agent's side

- terrace blocks nothing outside itself: the agent may run Terragrunt, OpenTofu or Terraform directly, and terrace presents itself as the way to plan and apply (D3).
- The agent never approves; the person approves in their own terminal, in `terrace watch`, from home, or with `terrace approve` typed there (D7).
- `terrace setup` prints how a Claude session sets an estate up, `terrace init` writes a starting `terrace.hcl` and a CLAUDE.md section that points at `terrace agent`, and `terrace agent` prints how to use terrace; no skill, hook or permission rule (D2, D4, D5).
- `terrace setup` works from a workspace above the estate: the agent works in the estate, and points the workspace's CLAUDE.md at it (D32w9r (Claude's call)).
- `terrace agent` opens with where the estate stands: its folder, its tiers and what each needs, and the runs going or waiting, read locally, makes no state folder, and speaks of the user, since the agent reads it (D7d9w9 (Claude's call), D35m32 (Claude's call)).
- The agent's `terrace approve`, and any with `--json`, is refused before a run is looked up (D10 (Claude's call)).
- `terrace init` writes at the git work tree's top where there's no `terrace.hcl`, refuses above one git lists below, and adds its CLAUDE.md section only once (D25qmu (Claude's call)).
- terrace runs no checks of its own before a unit: Terragrunt's `before_hook` does that, inside every run (D854jq (Claude's call)).
- terrace keeps no code whose only job is an earlier release: no commands kept for habit, no cleanup of what an earlier release wrote, no reading of its records (D9wjrn).

## Screens

- `terrace show` names no next step that shows the run it shows; watch keeps it (D4vn6u (Claude's call)).

## The record before Ledger

Until work first reaches an area, its record stays in these docs.

- **The build spec and milestones:** what v1 is, one checkable point to a numbered line. See `specs/built/spec.md`, with its review in `specs/built/spec.review.md`.
- **The design:** each point is marked agreed, proposed or open. See `docs/design.md`.
- **The decision log to 15 December 2026:** decisions 1 to 88, each with its context, why, and what else was considered. See `docs/decisions.md`.
- **The terminal UI:** the run screen, the close, home, the lists, and the words every line follows. See `design/terminal-ui.md`, with the build's golden frames under `internal/*/testdata` as the record of what's drawn.
- **Configuration:** `terrace.hcl`, tiers, the account guard and profiles. See `docs/config.md`, generated from `internal/guide/config.md`.
- **Logins:** AWS logins, and the optional delete sign-in. See `docs/credentials.md`.
- **The agent's guides:** what `terrace agent` and `terrace setup` print. See `docs/guide.md`, `docs/setup.md` and `docs/agents.md`, generated from `internal/guide/`.
- **What terrace doesn't do yet:** see `docs/known-limits.md`.
- **Releasing:** mint and press, from this Mac, with local gates and no CI. See `docs/releasing.md`.
- **The demo world:** a throwaway acme estate for tapes and trying terrace. See `demo/README.md`.
