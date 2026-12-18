<div align="center">

<img src="art/logo.webp" alt="terrace's logo: three limestone terraces stepping down, each holding a turquoise pool behind its rim, on slate" width="128">

# terrace

**Shared, gated infrastructure runs for you and your AI agent.**

Working on a Terragrunt estate with an AI agent? Every plan and apply becomes a shared run you can watch live from any terminal. The agent applies only where your tiers allow, and the rest waits for an approval it can't give by mistake.

You approve the plan in OpenTofu's own words, with every deletion of data flagged, and an apply uses exactly the plan you saw. What you approve leads with what gets destroyed. Where you already have a separate AWS role that can delete, a delete can also need you to sign in as it. Terragrunt still does the work: terrace adds the record, the policy and the gate.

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
- **An approval only you give.** A run in a `human` tier waits for `a` in your own terminal, or your own `terrace approve`. The agent's approve is refused, and words in chat never approve. [Agents](docs/agents.md)
- **What you approve is what applies.** The question shows each unit's plan as OpenTofu writes it, and an apply uses exactly those saved plan files. A stale plan never applies. A destroy is the exception: it plans again as it runs. [Known limits](docs/known-limits.md)
- **Deletes lead what you approve.** A plan that deletes or replaces says how many resources it destroys before anything else. If a tier names a delete sign-in, a delete there also needs a second AWS sign-in in your browser, as a user allowed to delete. [Logins and the delete sign-in](docs/credentials.md)
- **The wrong account is refused.** With the account guard set, terrace checks that a run's login reaches the account ID in the unit's `account.hcl`, before it touches state. [terrace.hcl](docs/config.md)

With no `terrace.hcl` at all, plans run anywhere, and every apply and destroy waits for you.

## Screens

|  |  |
|:---:|:---:|
| <a href="docs/agents.md"><img src="art/home.webp" alt="Home: the estate's accounts, folders and units in columns, a run waiting above them" width="420"></a><br>**Home**<br>The estate, its runs and its logins, in one place | <a href="docs/credentials.md"><img src="art/signin.webp" alt="The delete sign-in: a link and a code in your terminal, then the apply" width="420"></a><br>**The delete sign-in**<br>Deletes can wait for a second sign-in |
| <a href="docs/agents.md"><img src="art/show.webp" alt="terrace show of an applied run of one unit: its plan in OpenTofu's words, the apply and the close" width="420"></a><br>**show**<br>Any run of the last 30 days, as it happened | <a href="docs/agents.md"><img src="art/failure.webp" alt="A failed apply of one unit: its plan, the delete sign-in, OpenTofu's error and the next steps" width="420"></a><br>**A failure**<br>OpenTofu's own error, and what to do next |
| <a href="docs/agents.md"><img src="art/runs.webp" alt="terrace runs: today's runs, one waiting for approval, newest first" width="420"></a><br>**runs**<br>Today's runs, yours and the agent's | <a href="docs/credentials.md"><img src="art/accounts.webp" alt="terrace accounts: each account's login and delete sign-in" width="420"></a><br>**accounts**<br>Logins and delete sign-ins |

## Install

You need macOS, and Terragrunt 1.1.6 or later on your `PATH`, running OpenTofu 1.7 or Terraform 1.7 or later. The cloud checks and any delete sign-in support AWS.

```bash
brew install leeovery/tools/terrace
```

Or, with Go 1.27 or later:

```bash
go install \
  github.com/leeovery/terrace/cmd/terrace@latest
```

To remove it, run `brew uninstall terrace`. For the `go install` route, delete `terrace` from `$(go env GOBIN)`, or `$(go env GOPATH)/bin` where that's empty. Your run records stay in `~/.local/state/terrace`.

## Quick start

Paste this into Claude Code, in your estate or a workspace that holds it:

```text
Set terrace up for the Terragrunt estate here:
run terrace setup and follow it. If terrace is
missing, install it first with
brew install leeovery/tools/terrace.
```

Claude then sets terrace up with you, asking only what the estate's files can't tell it:

- Claude checks that Terragrunt and OpenTofu or Terraform are installed. Then it finds the estate, from a workspace above it too, and reads it: its accounts, its root config and where each account's ID is kept.
- Claude proposes the tiers: which parts of the estate need your approval to apply or destroy, and which AWS profiles each one uses. It also proposes the account guard, which checks that each run reaches the account it should. You correct it, and Claude keeps to what you agree.
- Claude runs `terrace init`. It writes a starting `terrace.hcl`, as strict as no file. It also adds a short section to `CLAUDE.md` telling any agent there to read `terrace agent` first. Started in a workspace, Claude adds a line to the workspace's `CLAUDE.md` pointing to the estate. Then Claude writes your tiers into `terrace.hcl`.
- If a profile a tier names isn't in your AWS config, Claude gives you the lines to add, and you add them. terrace never writes your AWS config.
- Claude checks every unit's tier with `terrace ls` and each login with `terrace accounts`. Then it asks you to commit `terrace.hcl` and `CLAUDE.md`.

To see the guide Claude follows, read [Setting up](docs/setup.md). To set up by hand instead, run `terrace init` anywhere in the estate's repository and write your tiers into `terrace.hcl`. Check them with `terrace ls` and `terrace accounts`, then commit both files. [terrace.hcl](docs/config.md) lists every setting.

## Your first plan

Ask Claude to plan something, or plan it yourself:

```bash
# Plan a folder, and watch it run
terrace plan acme-prod/production
# Browse the estate, its runs and logins
terrace
```

A plan shows a small live block while its units run, a line each, with OpenTofu's latest words. Then it prints each changing unit's plan into your scrollback, with the risks under them. A question follows, such as `2 resources will be destroyed. Apply 11 changes across 5 units?` Press `a` to apply exactly the plan you read, or `q` for not now. Until it expires, the plan can still be applied with `terrace watch`.

## The approval gate

What a run needs comes from its tiers and from the plan itself:

| The run | It needs |
|---|---|
| in a tier that allows it | nothing |
| in a `human` tier | your approval |
| a delete, replace or destroy, in a `human` tier | your approval |
| a delete, replace or destroy, in a `human` tier that names a `delete_signin` | your approval, then your delete sign-in |
| in a `never` tier | it's refused |

An apply goes in rounds. A unit planned against mock outputs, or one that reads outputs the apply changes, waits for round 2. Round 2 plans it again, and asks again where its tier needs you. Tiers are set in [terrace.hcl](docs/config.md), and the delete sign-in is set up as [Logins and the delete sign-in](docs/credentials.md) says.

## The agent's side

The agent starts each run with `--json`, gets its code back at once, and waits in the background with `terrace wait`. When a run needs you, it pastes the summary terrace gives, unchanged, and adds its own read. Then it hands you `terrace watch <code>`, where you approve it. The agent never approves: its `terrace approve` is refused, whatever the run's state.

terrace blocks nothing outside itself: the agent can run Terragrunt or OpenTofu directly, and your AWS permissions limit it. The guide has it plan and apply through terrace. [Agents](docs/agents.md) covers it, and [the guide](docs/guide.md) is what the agent reads.

## Home

`terrace` on its own opens home, full screen. It shows the estate in columns of accounts, folders and units, with each unit's tier, last apply and runs. Runs going or waiting sit above the columns, and the logins below.

- `/` searches for a unit.
- `p` or `a` plans or applies what's under the cursor.
- `s` or `w` shows or watches its run.
- `q` leaves.

## Questions you may have

- **Does it replace Terragrunt?** No. Each run is `terragrunt run --all`, which orders the units and passes their outputs. terrace never re-derives what Terragrunt does. [terrace.hcl](docs/config.md)
- **Can a determined agent get round it?** Yes. terrace guards against mistakes, not a hostile agent, and lists every way round it that's known. [Known limits](docs/known-limits.md)
- **Does it work with agents other than Claude Code?** Yes. Any agent can read the guide with `terrace agent` and run terrace. `terrace init` writes its pointer into `CLAUDE.md`, which Claude Code reads; point another agent to `terrace agent` the way it takes instructions. [Agents](docs/agents.md)
- **Does it log in for me?** No. It checks each login before a run, and gives the command that fixes one. [Logins and the delete sign-in](docs/credentials.md)
- **Linux, or plain OpenTofu without Terragrunt?** Not in v1: macOS and Terragrunt only.

## Where next

- [terrace.hcl](docs/config.md): tiers, the account guard, profiles and every setting.
- [Logins and the delete sign-in](docs/credentials.md): the profiles and the delete sign-in.
- [Agents](docs/agents.md): `terrace init`, and how you approve the agent's runs.
- [Known limits](docs/known-limits.md): what terrace doesn't protect against.
- [The guide](docs/guide.md): what the agent reads, with every `--json` field and exit status.
- [Setting up](docs/setup.md): the guide an agent follows to set terrace up, as `terrace setup` prints it.

## License

MIT
