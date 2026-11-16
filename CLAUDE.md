# terrace

A Go tool over Terragrunt, which runs OpenTofu or Terraform: shared live runs for a human and an AI agent, tiered policy, and a real human approval gate. It's in the design phase, with no code yet.

- `docs/design.md`: the preliminary design. Each point is marked agreed, proposed or open.
- `design/terminal-ui.md`: the terminal UI. It's a draft until Lee picks a look in Paper.
- `docs/decisions.md`: the decision log. Add an entry whenever a decision is made: date, context, decision, why, and what else was considered. Reopened decisions get a new entry that points back to the old one.
- `spikes/`: throwaway experiments. Not maintained.

## Working rules

- Settle decisions one at a time with Lee, and record each one in `docs/decisions.md` when it's made. Update `docs/design.md` to match.
- Anything product-specific goes back to Lee to shape: what terrace shows, what it asks, and how it behaves for him or the agent. Implementation detail is the implementer's call.
- terrace is Lee's open-source project, not his employer's. Keep the specifics of the estate it's proven on out of this repo: account IDs, account and repo names, and that estate's rules. Describe it only as "a real multi-account Terragrunt estate".
- Never put "Terraform" or "Terragrunt" in terrace's name or branding.
