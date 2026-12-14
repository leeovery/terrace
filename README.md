<div align="center">

<img src="art/logo.webp" alt="terrace's logo: three limestone terraces stepping down, each holding a turquoise pool behind its rim, on slate" width="128">

# terrace

**Shared, gated infrastructure runs for you and your AI agent.**

Working on a Terragrunt estate with an AI agent? Every plan and apply becomes a shared run you can watch live from any terminal. The agent applies only where your tiers allow, and the rest waits for an approval it can't give by mistake.

You approve the plan in OpenTofu's own words, with every deletion of data flagged, and an apply uses exactly the plan you saw. A delete in production also needs your delete sign-in, a second AWS sign-in of your own. Terragrunt still does the work: terrace adds the record, the policy and the gate.

[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27+-00ADD8.svg)](https://go.dev)
[![Platform: macOS](https://img.shields.io/badge/platform-macOS-lightgrey.svg)](#install)

[terrace.hcl](docs/config.md) · [Logins](docs/credentials.md) · [Agents](docs/agents.md) · [Known limits](docs/known-limits.md)

<img src="art/tour.webp" alt="terrace apply acme-prod/production: its units planning, the plan in OpenTofu's words with two red flags, the question, the delete sign-in, the apply, round 2's question and the close" width="840">

</div>

---

## Why terrace?

An agent that runs Terragrunt itself can apply whatever its AWS login allows, and you see only what it tells you afterwards. With terrace, every run is in view, and the risky ones wait for you. It guards against mistakes, not against an agent set on getting round it.

- **Every run, live, in any terminal.** The agent hands you `terrace watch k7f2`, and you watch its run in your own pane. Runs outlive the terminal that started them. [Agents](docs/agents.md)
- **Policy by unit, not by command.** Tiers in `terrace.hcl` match units by path, and a folder run takes the strictest tier among its units. [terrace.hcl](docs/config.md)
- **An approval the agent can't give by mistake.** A run in a `human` tier waits for your Yes on Claude Code's prompt, or `a` in your terminal. Words in chat never approve. [Agents](docs/agents.md)
- **What you approve is what applies.** The question shows each unit's plan as OpenTofu writes it, and an apply uses exactly those saved plan files. A stale plan never applies. A destroy is the exception: it plans again as it runs. [Known limits](docs/known-limits.md)
- **Deletes need your delete sign-in.** A plan that deletes or replaces in a `human` tier also needs a second AWS sign-in, as a user allowed to delete, in your browser, with whatever MFA Identity Center asks for. [Logins and the delete sign-in](docs/credentials.md)
- **The wrong account is refused.** With the account guard set, terrace checks the account a run's login reaches against the account ID in the unit's `account.hcl` before it touches state. [terrace.hcl](docs/config.md)

With no `terrace.hcl` at all, plans run anywhere, and every apply and destroy waits for you. Until a tier names a delete sign-in that's set up, though, nothing can approve a delete, a replace or a destroy.

## Screens

|  |  |
|:---:|:---:|
| <a href="docs/agents.md"><img src="art/home.webp" alt="Home: the estate's accounts, folders and units in columns, a run waiting above them" width="420"></a><br>**Home**<br>The estate, its runs and its logins, in one place | <a href="docs/credentials.md"><img src="art/signin.webp" alt="The delete sign-in: a link and a code in your terminal, then the apply" width="420"></a><br>**The delete sign-in**<br>Deletes wait for your delete sign-in |
| <a href="docs/agents.md"><img src="art/show.webp" alt="terrace show of an applied run of one unit: its plan in OpenTofu's words, the apply and the close" width="420"></a><br>**show**<br>Any run of the last 30 days, as it happened | <a href="docs/agents.md"><img src="art/failure.webp" alt="A failed apply of one unit: its plan, the delete sign-in, OpenTofu's error and the next steps" width="420"></a><br>**A failure**<br>OpenTofu's own error, and what to do next |
| <a href="docs/agents.md"><img src="art/runs.webp" alt="terrace runs: today's runs, one waiting for approval, newest first" width="420"></a><br>**runs**<br>Today's runs, yours and the agent's | <a href="docs/credentials.md"><img src="art/accounts.webp" alt="terrace accounts: each account's login and delete sign-in, with a write-access warning" width="420"></a><br>**accounts**<br>Logins, delete sign-ins and write access |

## Install

You need macOS, and Terragrunt 1.1.6 or later on your `PATH`, running OpenTofu 1.7 or Terraform 1.7 or later. The cloud checks and the delete sign-in support AWS.

```bash
brew install leeovery/tools/terrace
```

Or, with Go 1.27 or later:

```bash
go install \
  github.com/leeovery/terrace/cmd/terrace@latest
```

To remove it, first take terrace's hook out of each repo's `.claude/settings.json`: it fails closed, so without terrace it blocks every shell command in Claude Code. Then run `brew uninstall terrace`. For the `go install` route, delete `terrace` from `$(go env GOBIN)`, or `$(go env GOPATH)/bin` where that's empty. Your run records stay in `~/.local/state/terrace`.

## A first run

To set terrace up for an estate, ask your agent to run `terrace setup` and follow what it prints. The agent reads the estate, works out its tiers and profiles with you, writes `terrace.hcl` and checks it.

```bash
# In your estate: set up Claude Code's gate
terrace claude
# Plan a folder, and watch it run
terrace plan acme-prod/production
# Browse the estate, its runs and logins
terrace
```

`terrace claude` writes the ask rules and the hook that keep approval with you, and the guide the agent reads, as a skill. Commit them, and start Claude Code in terrace's root: the folder that holds `terrace.hcl`, or the repo's top without one. Everyone who starts Claude Code there then needs terrace installed, because the hook blocks every shell command without it.

A plan shows a small live block while its units run, a line each, with OpenTofu's latest words. Then it prints each changing unit's plan into your scrollback, with the risks under them. A question follows, such as `Nothing will be destroyed. Apply 11 changes across 5 units?` Press `a` to apply exactly the plan you read, or `q` for not now: the plan can still be applied, with `terrace watch`, until it expires.

## The approval gate

What a run needs comes from its tiers and from the plan itself:

| The run | It needs |
|---|---|
| in a tier that allows it | nothing |
| in a `human` tier | your approval |
| a delete or replace, in a `human` tier | your approval, then your delete sign-in |
| a destroy, in a `human` tier | your approval, then your delete sign-in |
| a delete, replace or destroy in a `human` tier, with no `delete_signin` set up | nothing can approve it |
| in a `never` tier | it's refused |

An apply goes in rounds. A unit planned against mock outputs, or one that reads outputs the apply changes, waits for a second round, which plans it again, and asks again where its tier needs you. Tiers are set in [terrace.hcl](docs/config.md), and the delete sign-in is set up as [Logins and the delete sign-in](docs/credentials.md) says.

## The agent's side

The agent starts each run with `--json`, gets its code back at once, and waits in the background with `terrace wait`. When a run needs you, it pastes the summary terrace gives, unchanged, adds its own read, and runs `terrace approve <code>`. Claude Code then asks you, showing terrace's one-line summary of the run.

The hook reads each command line the agent runs. It refuses raw applies, destroys and state writes written there, and any disguised approve. It can't see inside a script or a make target. [Agents](docs/agents.md) covers it, and [the guide](docs/guide.md) is what the agent reads.

## Home

`terrace` on its own opens home, full screen. It shows the estate in columns of accounts, folders and units, with each unit's tier, last apply and runs. Runs going or waiting sit above the columns, and the logins below.

- `/` searches for a unit.
- `p` or `a` plans or applies what's under the cursor.
- `s` or `w` shows or watches its run.
- `q` leaves.

## Questions you may have

- **Does it replace Terragrunt?** No. Each run is `terragrunt run --all`, which orders the units and passes their outputs. terrace never re-derives what Terragrunt does. [terrace.hcl](docs/config.md)
- **Can a determined agent get round it?** Yes. terrace guards against mistakes, not a hostile agent, and lists every way round it that's known. [Known limits](docs/known-limits.md)
- **Does it work with agents other than Claude Code?** Any agent can read the guide and run terrace. The prompt and the hook are Claude Code's, so another agent gets neither: nothing refuses its raw applies, and only its AWS login limits it. [Agents](docs/agents.md)
- **Does it log in for me?** No. It checks each login before a run, and gives the command that fixes one. [Logins and the delete sign-in](docs/credentials.md)
- **Linux, or plain OpenTofu without Terragrunt?** Not in v1: macOS and Terragrunt only.

## Where next

- [terrace.hcl](docs/config.md): tiers, the account guard, profiles and every setting.
- [Logins and the delete sign-in](docs/credentials.md): the profiles, the delete sign-in and the write-access check.
- [Agents](docs/agents.md): `terrace claude`, the hook and approval from Claude Code.
- [Known limits](docs/known-limits.md): what terrace doesn't protect against.
- [The guide](docs/guide.md): what the agent reads, with every `--json` field and exit status.
- [Setting up](docs/setup.md): the guide an agent follows to set terrace up, as `terrace setup` prints it.

## License

MIT
