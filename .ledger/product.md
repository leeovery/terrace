# Product

terrace is a Go CLI over Terragrunt, which runs OpenTofu or Terraform. It gives a person and an AI agent shared live runs, tiered policy, and a real human approval gate. v1 is built from the build spec, milestone by milestone. 0.3.0 is released and public, through Homebrew and `go install`.

Until work first reaches an area, its record stays in the docs below.

- **The build spec and milestones:** what v1 is, one checkable point to a numbered line, with the milestones and their amendments. See `docs/spec.md`, with its review in `docs/spec.review.md`.
- **The design:** each point is marked agreed, proposed or open. See `docs/design.md`.
- **The decision log, to date:** each decision with its context, why, and what else was considered. See `docs/decisions.md`.
- **The terminal UI:** the run screen, the close, home, the lists, and the words every line follows. See `design/terminal-ui.md`, with the build's golden frames under `internal/*/testdata` as the record of what's drawn.
- **Configuration:** `terrace.hcl`, tiers, the account guard, profiles and the delete sign-in. See `docs/config.md`, generated from `internal/guide/config.md`.
- **Logins and the delete sign-in:** AWS logins, and the second sign-in that keeps deletes behind a person. See `docs/credentials.md`.
- **The agent's side:** the use guide that `terrace agent` prints, the setup guide that `terrace setup` prints, and Claude Code's ask rules and hook. See `docs/guide.md`, `docs/setup.md` and `docs/agents.md`, generated from `internal/guide/`.
- **What terrace doesn't do yet:** see `docs/known-limits.md`.
- **Releasing:** mint and press, from this Mac, with local gates and no CI. See `docs/releasing.md`.
- **The demo world:** a throwaway acme estate for tapes and trying terrace. See `demo/README.md`.
