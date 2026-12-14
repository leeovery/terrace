# terrace: build spec

This is the spec terrace v1 is built from, and the plan of milestones it's built in. It turns the design (`docs/design.md`), the decision log (`docs/decisions.md`, entries 1 to 56) and the terminal-UI spec (`design/terminal-ui.md`) into checkable points, one to a numbered line.

How to read it:

- Each numbered line ends with its source in brackets: a decision by its number in the log, a section of the design, a section of the terminal-UI spec, or the project's rules (`CLAUDE.md`). Where the log amends an earlier entry, the line cites the later one.
- `Claude's derivation` marks a call with one defensible answer that the sources imply but don't state.
- `Claude's proposal` marks anything Lee hasn't agreed: the gaps the sources leave, and the whole milestone plan. A proposal stays a proposal until Lee ticks it.
- `Left to the builder:` marks what's open on purpose: engineering with no consequence Lee would see.
- Each section's scenarios follow it (N.S1, N.S2, …), each naming the lines it proves.
- The terminal UI is specified by `design/terminal-ui.md` and its golden frames. §8 says how they fit with this spec and doesn't restate them.

Examples use the frames' world: a repo at `~/infra` with the accounts acme-prod, acme-staging and acme-shared, and the run k7f2, the agent's apply of acme-prod/production.

## Contents

- §1 What terrace is
- §2 The repo and its configuration
- §3 The CLI
- §4 A run's life
- §5 Policy and approval
- §6 Credentials and the environment
- §7 The summary and `show`
- §8 The terminal UI
- §9 The agent's side
- §10 Run records
- §11 Testing
- §12 Release
- §13 Milestones

## 1. What terrace is

### 1.1 The tool

1.1.1 terrace is a single Go binary that runs on top of Terragrunt, which runs OpenTofu or Terraform underneath. The binary holds the engine and the CLI, and the CLI holds the terminal UI and the `--json` mode the agent uses. [docs/design.md §1, §4.1; decision 6]

1.1.2 It adds three things those tools lack: shared runs that anyone can follow live, policy that says what each verb needs in each part of the tree, and a human gate that only a person can pass. [docs/design.md §1]

1.1.3 Over an agent running Terragrunt directly, it adds policy that depends on which units a command touches, an approval the agent can't give that is tied to the plan the person reviewed, one live view of every run, and the same risk flags on every plan. [decision 15]

1.1.4 terrace builds the command, runs it, records it and applies policy. It reimplements nothing Terragrunt or OpenTofu already does: ordering units, passing outputs between them, state, locking, and binding a plan to state. [decision 1; docs/design.md §1, §3]

1.1.5 Every verb behaves the same on one unit and on a folder: a unit is a folder of one. [decision 2]

1.1.6 terrace assumes no layout. It asks Terragrunt what the repo holds, and names units from the folder tree alone. [decisions 7, 32]

1.1.7 A missing or incomplete config makes terrace too strict, never too loose. [docs/design.md §3; decision 10]

1.1.8 OpenTofu's and Terragrunt's own diagnostics reach the user verbatim. [docs/design.md §3]

1.1.9 People approve against the round's plan: OpenTofu's own text of each unit's changes, gathered across the run's units, each unit's status in words, and the dangers flagged. The agent's chat carries terrace's compact summary (7.1.1). [docs/design.md §3, §8; decision 70]

1.1.10 terrace never logs in. It notices missing or expired credentials and gives the command that fixes them. The delete sign-in is part of approval, not a login. [decision 46]

### 1.2 Who it's for

1.2.1 terrace is for a person and an AI agent working on the same infrastructure. The agent drives most runs and reports back. The person browses, plans and applies from the terminal, watches the agent's runs, and approves where a tier needs it. [decision 15; docs/design.md §2]

1.2.2 terrace is a standalone open-source project under the MIT licence, at `leeovery/terrace`, private until it's ready. It's built for anyone's Terragrunt estate, not for the estate it came from. [decision 5]

1.2.3 The name is terrace. Neither "Terraform" nor "Terragrunt" appears in its name or branding; naming the tools it runs is fine. [decision 8; CLAUDE.md]

1.2.4 The repo holds nothing specific to one estate: no account IDs, no account or repo names, no estate's rules. Examples use the demo world's acme accounts and AWS's documentation account IDs. [CLAUDE.md; design/paper/round3/README.md, "The world"]

### 1.3 v1's limits

1.3.1 v1 supports Terragrunt only, Stacks included. Plain OpenTofu or Terraform isn't supported or promised. If it's ever built, a run covers one root module, and terrace never orders roots, passes outputs between them, generates config or holds per-environment wiring. [decisions 14, 16]

1.3.2 The cloud parts (the account check, login status, the write-access check and the delete sign-in) support AWS in v1, with AWS IAM Identity Center for the sign-in. Other clouds, and other AWS sign-in setups, are adapters of their own, later. [decision 21; docs/design.md §6]

1.3.3 terrace runs the Terragrunt it finds on the PATH, which runs OpenTofu or Terraform as its own config says. terrace refuses versions below its minimum, and never installs or pins tools: that's left to mise and the like. [decision 46]

1.3.4 The minimum versions are Terragrunt 1.1.6, the version folder runs from saved per-unit plans were proven on, and OpenTofu 1.7 or Terraform 1.7, the first with `removed` blocks. [docs/design.md §7; Claude's proposal]

1.3.5 Runs are shared between the clones and worktrees of a repo on one machine. Runs on other machines are left to the cloud's state lock. [decisions 41, 42]

1.3.6 terrace supports macOS only. There are no Linux builds and no Linux-only code paths. [decision 48]

### 1.4 Not in v1

1.4.1 No MCP server: the agent drives the CLI. A thin MCP adapter may come later if one is wanted. [decision 17]

1.4.2 No Claude Code mod and no Mac app: the terminal is the only human surface. [decision 18]

1.4.3 No housekeeping commands: init, format and clearing caches stay with Terragrunt, which the person or the agent runs directly. [decision 19]

1.4.4 No import, state-move or state-remove command: OpenTofu's `import`, `moved` and `removed` blocks carry them through plan and apply, and so through the gate. [decision 19]

1.4.5 No `deploy` command that walks the dependency graph, and no confirming a tier by echoing the target's name. [decision 19]

1.4.6 No queue: a run that overlaps another is refused, never held until the units are free. [decision 42]

1.4.7 No themes or user-set colours, no ASCII fallback, no mouse. [decision 26; design/terminal-ui.md, "Out of scope"]

1.4.8 terrace doesn't create or manage cloud identities or permission sets. It recommends a setup in its docs, and checks for that setup's weak spot. [decisions 21, 30]

1.4.9 A local gate stops the agent's mistakes and misreadings. It can't stop an agent that sets out to get round it while its shell holds credentials that can write. Only credentials the agent doesn't hold can stop that, which is what the delete sign-in gives. [docs/design.md §6; decisions 20, 21]

## 1-S. Scenarios for §1

1.S1 Given a repo of Terragrunt units with no `terrace.hcl`, when the agent plans a folder, then the plan runs and is recorded, and an apply of the same folder waits for a person. (1.1.7, 2.2.1, 2.2.2)

1.S2 Given Terragrunt 1.0 on the PATH, when anyone starts a run, then terrace refuses it before it starts, naming the version it found and the minimum. (1.3.3, 1.3.4)

1.S3 Given a folder of OpenTofu roots with no Terragrunt config, when a person plans it, then terrace says it found no Terragrunt units there and runs nothing. (1.3.1, 2.6.5)

## 2. The repo and its configuration

### 2.1 Finding the repo

2.1.1 terrace finds `terrace.hcl` by walking up from the current directory, as git finds `.git`. The folder that holds it is the repo's root. [docs/design.md §5; decision 9]

2.1.2 With no `terrace.hcl` above the current directory, the root is the top of the git work tree. With neither, terrace says it isn't in a repo, names the file that would make one, and runs nothing. [Claude's proposal]

2.1.3 A target is a path, read from the current directory as any path is. It must be inside the root. Views name it by its path from the root (`acme-prod/production`). [Claude's proposal]

2.1.4 A unit is known by its path from the root, so the same unit in two clones or worktrees of a repo is the same unit. [decision 41; Claude's derivation]

2.1.5 The search for `terrace.hcl` stops at the top of the git work tree it starts in. A worktree nested in another checkout reads its own `terrace.hcl`, or gets zero config. [Claude's derivation, from 1.1.7 and 2.1.4]

2.1.6 A `terrace.hcl` with another above it in the same git work tree is a config error that names both. [Claude's proposal, from 1.1.7]

2.1.7 A run's root and each of its targets sit in one git work tree and under one `terrace.hcl`. A target in a nested work tree (a worktree, a submodule or a nested clone), or below another `terrace.hcl`, is refused, and a target git can't place is a config error. Work trees are compared by file identity, never by spelling. [decision 53; Claude's call]

2.1.8 A next step's command writes its target from the folder the command ran in, as targets are read (2.1.3): `.`, `api`, `../acme-prod/x`. A target or unit that starts with `-` is written `./-x`, so it never reads as a flag. [decision 60; Claude's call]

2.1.9 An explicit empty target names no folder. terrace refuses it as a usage error, exit 2, before anything runs, so an unset variable never widens a run to the whole repo. [decision 61; Claude's call]

### 2.2 Zero config

2.2.1 With no `terrace.hcl`, plan and output run anywhere, from any surface. [decision 10]

2.2.2 With no `terrace.hcl`, apply and destroy need a person everywhere, so the agent can do neither without a person's approval. [decision 10]

2.2.3 With no `terrace.hcl`, there's no account check. OpenTofu's `allowed_account_ids` still protects any repo that sets it. [decision 10; docs/design.md §5]

2.2.4 A fresh install gets live runs, shared run records and agent plans at once. The agent applies nothing until the config opens a tier. [docs/design.md §5]

### 2.3 terrace.hcl

2.3.1 `terrace.hcl` is HCL, decoded with HashiCorp's `hcl/v2`, and `terragrunt hcl format` formats it. [decision 9; docs/design.md §5]

2.3.2 It holds only what terrace can't work out from the tools: which units are dangerous and what each verb needs there, extra arguments per tier, each tier's plan expiry, the profiles each tier uses, where each unit's expected cloud account comes from, the resource types it adds to the data-holding list, the module source map `--local` uses, and how many units run at once. Units, dependencies and run order come from Terragrunt. [docs/design.md §4.2, §5; decisions 12, 19, 21, 22; that the cap on units at once lives here is Claude's proposal]

2.3.3 A `default` block sets what applies to units that match no tier. [docs/design.md §5]

2.3.4 Each `tier "<name>"` block has a `match` list of path globs, read from the root. `*` matches within one folder name, and `**` matches any number of folders, none included. [docs/design.md §5; Claude's derivation]

2.3.5 A unit takes the first tier whose `match` it fits, in file order. [decision 9]

2.3.6 `apply` and `destroy` each take `allow`, `human` or `never`. `allow` runs with no approval, `human` waits until a person approves, and `never` refuses the run before it starts. [decision 9; docs/design.md §5]

2.3.7 A tier that leaves out `apply` or `destroy` takes the `default` block's setting. A `default` block that leaves one out, or no `default` block, gives `human`. [docs/design.md §5; Claude's proposal]

2.3.8 Plan and output are always allowed. A tier can't refuse them, but it can add arguments to them, as `plan_args` does: `-lock=false` for a state that mustn't be locked. [docs/design.md §5]

2.3.9 The attribute for output's extra arguments is `output_args`. [Claude's proposal]

2.3.10 Plans expire after one hour by default, and each tier can set its own expiry. [decision 12]

2.3.11 A tier's expiry is `plan_expiry`, a duration such as `"30m"` or `"2h"`. [Claude's proposal]

2.3.12 Each tier names the AWS profile for its plans, the profile for its applies, and the delete sign-in that unlocks deletes. [decision 21]

2.3.13 The attributes are `plan_profile`, `apply_profile` and `delete_signin`, each the name of a profile in the AWS config. [Claude's proposal]

2.3.14 A profile's name may hold `{account}`, which terrace fills with the name of the unit's account (2.5.6), so one tier serves many accounts: `delete_signin = "{account}-delete"` gives `acme-prod-delete` in acme-prod. [Claude's proposal]

2.3.15 An `account_guard` block names the file each unit's expected account comes from, the nearest one above the unit, and the attribute in it that holds the account ID. [docs/design.md §5]

2.3.16 `data_holding` adds resource types to the list terrace ships (7.4.1): `data_holding = ["terraform_data"]`. [decision 22; the name is Claude's proposal]

2.3.17 `source_map` holds the mapping `--local` uses, from a module source to a local checkout: `source_map = { "git::https://github.com/acme/modules.git" = "../modules" }`. [decision 19; the name is Claude's proposal]

2.3.18 `parallelism` caps how many units run at once, passed to Terragrunt's `--parallelism`. Left unset, Terragrunt's own default holds. Planning about 90 units at once in one account hit AWS SSO's credential rate limit, so it must be controllable. [docs/design.md §4.2; the attribute is Claude's proposal]

2.3.19 A config terrace can't read (bad HCL, an unknown block or attribute, a value out of its set) stops every command with HCL's diagnostic at the file and line, and runs nothing. [docs/design.md §3; Claude's proposal]

2.3.20 A full example, with every attribute this section names. [Claude's proposal]

```hcl
default {
  apply   = "allow"
  destroy = "human"
}

tier "legacy-dns-writers" {
  match   = ["legacy/common/global/dns-writer-*"]
  apply   = "human"
  destroy = "never"
}

tier "legacy" {
  match     = ["legacy/**"]
  apply     = "never"
  destroy   = "never"
  plan_args = ["-lock=false"]
}

tier "production" {
  match         = ["*/production/**"]
  apply         = "human"
  destroy       = "never"
  plan_expiry   = "1h"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}

account_guard {
  file      = "account.hcl"
  attribute = "locals.account_id"
}

data_holding = ["terraform_data"]
parallelism  = 10
source_map   = { "git::https://github.com/acme/modules.git" = "../modules" }
```

2.3.21 `{account}` in a profile's name with no `account_guard` block is a config error at its file and line. [Claude's derivation, from 2.5.6 and 2.3.19]

2.3.22 A config terrace can't read stops every command that starts a run or reads the estate. `show`, `wait`, `cancel`, `note` and `runs` read past it, so a run under way can still be followed and cancelled (4.8.8). It amends 2.3.19 and 2.S5. [decision 61; Claude's call]

2.3.23 `watch` and `approve` read past a config terrace can't read too, so a run under way can still be watched and approved. It amends 2.3.22. [Claude's call, from the code]

### 2.4 Tiers across a run

2.4.1 Tiers match units, not targets. A run over a folder takes, for each verb, the strictest setting across its units: `never` over `human` over `allow`. A target above the environment level takes the strictest tier beneath it. [decision 9; docs/design.md §5]

2.4.2 `destroy` governs the `destroy` command. Deletes and replacements inside an apply are governed by `apply`, and raise its approval to the sign-in where a human approves (5.1.3). [decision 20; docs/design.md §5, §8; Claude's derivation]

2.4.3 A run's plans expire at the shortest expiry among its units' tiers. [Claude's derivation]

2.4.4 A run's plan arguments are those of every tier its units match, each once, in file order. Terragrunt passes one set to every unit, and leaving one out would lock a state that mustn't be locked. [Claude's proposal]

2.4.5 A run whose units need different profiles for the same phase, or different delete sign-ins, is refused before it starts. The refusal names the accounts and the profile each needs, with one command per account as next steps. A run whose units share one profile may span accounts. [Claude's proposal]

2.4.6 The tier a run shows, on the line under its title, in `runs` and in `--json`, is the tier of its strictest unit for its verb; between tiers equally strict, the first in the file. [design/terminal-ui.md, "The output seam"; Claude's proposal; decision 70]

2.4.7 A tier that names no profile for a phase sets no requirement for it. A run's profile for a phase is the one its units' tiers name; where none names one, the run uses the environment's own credentials (6.1.3). A conflict (2.4.5) is two units naming different profiles. [Claude's derivation, so a plan of an account folder works under 2.3.20's example]

2.4.8 Under `--with-deps`, 2.4.5's refusal says the run's units, with their dependencies, cross accounts, and gives each account's units of the run, by their shared folder, without `--with-deps`, in the order Terragrunt's find lists them. [decision 61; Claude's call]

### 2.5 The account guard

2.5.1 The account guard has two layers. OpenTofu's `allowed_account_ids` in the provider is the hard one, and holds even when terrace is bypassed. terrace's pre-flight is the fast one: it refuses before touching state, with a clear message. [docs/design.md §6]

2.5.2 The pre-flight reads each unit's expected account ID from the tree, in the nearest guard file above the unit, so nothing is written twice. [docs/design.md §5; decision 9]

2.5.3 Before a run starts, terrace asks AWS whose credentials the run holds (`sts get-caller-identity`, one call per account) and refuses the run when the account isn't the one its units expect, naming the unit, both account IDs and the profile. [docs/design.md §6, §4.7]

2.5.4 The pre-flight is optional: with no `account_guard` block there's none. [docs/design.md §5, §6]

2.5.5 With the guard set, a unit with no guard file above it can't be applied or destroyed: terrace refuses the run, naming the unit. Plans and outputs of it run without the check. [Claude's proposal]

2.5.6 An account is a folder that holds the guard's file. Its name is that folder's name (`acme-prod`), and its units are the units under it. With no guard there are no accounts: `accounts` lists the profiles the tiers name instead, and home's accounts column lists the root's top-level folders. [design/terminal-ui.md, "The lists"; Claude's proposal]

2.5.7 A guard file at the root names its account after the repo: the last segment of the repo's identity (10.1.3), so clones and worktrees agree. [Claude's derivation, from 2.1.4]

### 2.6 Discovering units

2.6.1 terrace lists units with `terragrunt find --json --dependencies --dag`: every unit with its dependencies, in run order. The target browser, tier matching and run progress all come from it. [decision 7; docs/design.md §4.2]

2.6.2 Before discovery, terrace runs `terragrunt stack generate`, so a stack's units are found. A stack is then a folder like any other, and tiers match the generated paths. [decision 16; docs/design.md §4.4]

2.6.3 A run's units are the units under its target, narrowed or widened by its flags as Terragrunt's own filters would (3.2.1 to 3.2.3). [decision 19]

2.6.4 A unit that its exclude block leaves out is shown as excluded, with its reason, and doesn't run. [design/terminal-ui.md, "The summary"]

2.6.5 A target with no units under it is refused, saying so. [Claude's derivation]

2.6.6 The engine talks to Terragrunt through one narrow internal interface: list units, plan, apply, read results. Terragrunt's CLI details live in one place, and engine tests run against a fake. [decision 16; docs/design.md §4.3]

2.6.7 Left to the builder: whether and how discovery is cached between commands, provided every run takes its units, and so its tiers, from a discovery made as it starts, never from a cache; a cache may serve home's browsing alone. Home keeps its last discovery of each checkout of a repo in the state folder, written whole, and opens on it while a fresh discovery runs; a worktree on another branch keeps its own. [design/terminal-ui.md, "The full-screen views"; the proviso on runs is Claude's derivation, from 1.1.7; decision 76]

2.6.8 Every unit under the target counts toward the run's tier policy (2.4.1), whether or not its exclude block leaves it out. Exclusions come from Terragrunt's own report as the run goes, and the summary lists them with their reasons (2.6.4). [decision 50]

2.6.9 Discovery leaves out the units of checkouts nested in the repo: a submodule, an agent's worktree, or a clone git doesn't track. git names them, and Terragrunt's own filter leaves them out. [decision 53; Claude's call]

2.6.10 A unit Terragrunt finds inside a folder git ignores, with a `.git` between it and that folder, is placed by git. In another work tree, or in a checkout git can't read, it's that checkout's and is left out. In the repo's own work tree it's kept, as a stack's generated units are. It refines 2.6.9. [decision 61; Claude's call]

### 2.7 Unit names

2.7.1 A unit's name is its path from the run's target, less any segment every unit in the run shares at the same depth. The view names that segment once: `api/database`, with `eu-west-1` on the line under a run's title. [decision 32; decision 70]

2.7.2 In the columns, a chain of folders that each hold one folder shows as one row, `api · eu-west-1`. The search tree folds into "folders", never "projects". [decision 32]

2.7.3 With `--with-deps`, a unit outside the target is named from the folder the run's units share, as every unit then is. [design/terminal-ui.md, "Per command"]

## 2-S. Scenarios for §2

2.S1 Given a tier "legacy" matching `legacy/**` with `apply = "never"`, when the agent applies the repo's root, then the run is refused before it starts, naming the legacy units and the tier. (2.3.6, 2.4.1)

2.S2 Given the tiers "legacy-dns-writers" and then "legacy", when a unit matches both, then it takes "legacy-dns-writers", the first in the file. (2.3.5)

2.S3 Given a folder whose units fall in a tier that allows apply and one that needs a human, when anyone applies the folder, then the whole run waits for a person. (2.4.1)

2.S4 Given the example's default block and a tier that sets only `destroy`, when the agent applies a unit in that tier, then the apply takes the default's `allow` and runs with no approval. (2.3.7)

2.S5 Given `apply = "alow"` in `terrace.hcl`, when anyone runs any command, then terrace stops with HCL's diagnostic at the file and line, and runs nothing. (2.3.19)

2.S6 Given the guard set and acme-prod's `account.hcl` naming 111122223333, when the run's profile reaches 444455556666, then the run is refused before touching state, naming the unit, both IDs and the profile. (2.5.3)

2.S7 Given a tier with `apply_profile = "{account}-apply"`, when the agent applies a folder that spans acme-prod and acme-staging in that tier, then the run is refused before it starts, naming both accounts and their profiles, with a command for each. (2.3.14, 2.4.5)

2.S8 Given a tier "production" with `destroy = "never"`, when an apply there replaces a database, then the apply isn't refused: it waits for the click and the sign-in. (2.4.2, 5.1.3)

2.S9 Given a repo with a `terragrunt.stack.hcl`, when a person runs `terrace ls`, then the stack's generated units are listed and matched to tiers by their generated paths. (2.6.2)

2.S10 Given a run of acme-prod/production whose units all sit under `eu-west-1`, when its plan prints, then the units read `api/database` and the line under its title names `eu-west-1` once. (2.7.1)

2.S11 Given units in tiers "legacy" (`plan_args = ["-lock=false"]`) and "production" (none), when the agent plans their common folder, then every unit plans with `-lock=false`. (2.4.4)

## 3. The CLI

### 3.1 Commands

3.1.1 The commands are `terrace` (home), `plan`, `apply`, `destroy`, `output`, `watch`, `wait`, `show`, `runs`, `note`, `approve`, `cancel`, `accounts` and `ls`, the fourteen of the design, and `claude`, `hook`, `agent` and `setup` for the agent's side (3.1.18 to 3.1.20, 3.1.23): eighteen in all. [decision 19; docs/design.md §4.7; decision 21 for `claude`; `hook` is Claude's proposal; decision 84]

3.1.2 Every command works from flags alone, with no prompts, so the agent runs the same CLI the person does. [decision 17]

3.1.3 `terrace`, with no command, opens home full screen. When its output isn't a terminal, it prints the runs going or waiting and the account logins. [design/terminal-ui.md, "Scope", "Per command"]

3.1.4 `terrace plan <target>` plans the target's units, saves the plan files and prints the round's plan (7.1.2). In a terminal, a plan with changes ends by offering to apply them (§4.7). [decisions 19, 34; decision 70]

3.1.5 `terrace apply <target>` plans, shows the round's plan (7.1.2), waits for approval where the tier needs it, then applies the plan files approved. In a tier that allows it, it applies directly. [decisions 12, 19; decision 70]

3.1.6 `terrace destroy <target>` does the same for a destroy. Any destroy in a human tier needs the click and the sign-in. [decisions 19, 20]

3.1.7 `terrace output <target>` prints each unit's outputs. It's a read, not a run: it gets no code and no record, and it asks nothing. [docs/design.md §4.7; design/terminal-ui.md, "Per command"; Claude's derivation]

3.1.8 `terrace watch [code]` follows a run as its starter's terminal draws it, and answers its questions. With no code, it follows the run waiting for approval, else the newest running; when that run ends, or none is going, it waits for the next run in the repo until Ctrl-C. [decision 33; design/terminal-ui.md, "Per command"]

3.1.9 With no code and several runs waiting, `watch` follows the one whose plan expires first. [Claude's proposal]

3.1.10 `terrace wait <code>` is the agent's. It blocks until the run ends or needs approval, then returns the run's state and summary (§9.2). It draws nothing. [decisions 17, 20]

3.1.11 `terrace show <code> [unit | address] [--log]` prints the run as its view settled it, a unit's plans, one resource's block, or the log (§7.6). [decision 22; decision 72]

3.1.12 `terrace runs` lists today's runs, newest first. [decision 39; design/terminal-ui.md, "The lists"]

3.1.13 `terrace note <code> "<text>"` attaches the agent's read to a run (§9.3). [decision 22]

3.1.14 `terrace approve <code>` approves a run that waits for approval (§5.4). [decision 20]

3.1.15 `terrace cancel <code>` stops a run cleanly, waits while its running units finish, then prints the run's close. [decision 39]

3.1.16 `terrace accounts` lists each account's login status with the login command, its delete sign-in, and the write-access warning. [decisions 19, 30]

3.1.17 `terrace ls [path]` lists the units under the path with their tiers, last applies, drift and the runs that hold them. With no path, it lists the current directory. [decision 19; design/terminal-ui.md, "Per command"; the default path is Claude's proposal]

3.1.18 `terrace claude` writes terrace's ask rules and hook into the repo's `.claude/settings.json` (§9.4). [decision 21; decision 84]

3.1.19 `terrace hook` is the PreToolUse hook's entry point. Claude Code runs it; people don't. [Claude's proposal]

3.1.20 `terrace agent` prints the agent's guide (§9.1). [Claude's proposal; decision 84]

3.1.21 `terrace --version` prints terrace's version, and `--help` on any command prints its usage. [Claude's proposal]

3.1.22 `plan`, `apply`, `destroy` and `output` need a target; `.` names the current directory. [Claude's proposal]

3.1.23 `terrace setup` prints the setup guide (9.1.11). It runs anywhere, reads nothing, and takes no flag but `--help`, whose text says to hand it to the agent. [decision 84]

### 3.2 Flags

3.2.1 `--with-deps` takes the target and the units it depends on, as Terragrunt's `--filter '{./unit}...'`. [decision 19]

3.2.2 `--local` takes modules from a local checkout, as Terragrunt's `--source-map`, with the mapping in `terrace.hcl` (2.3.17). [decision 19]

3.2.3 `--affected` takes only the units changed between main and the current branch, as Terragrunt's `--filter-affected`. [decision 19]

3.2.4 The three flags work on `plan`, `apply` and `destroy`. A run names them on its start line after its tier, and its next steps carry them. [design/terminal-ui.md, "Per command", "Next"; that they work on these three commands alone is Claude's proposal]

3.2.5 `--json` works on `plan`, `apply`, `destroy`, `output`, `wait`, `show`, `runs`, `cancel`, `accounts` and `ls`. `terrace`, `watch`, `note` and `approve` take none. [design/terminal-ui.md, "Per command"; Claude's derivation]

3.2.6 `--log` works on `show` alone. With `--json` it's refused: `--json` never carries the log, and plain `show <code> --log` prints it. [decision 17; Claude's proposal]

3.2.7 `--affected` takes the units Terragrunt's own `--filter-affected` lists, within the target. Terragrunt picks the default branch it compares with, so 3.2.3's "main" is whatever branch that is. [decision 61; Claude's call]

### 3.3 Terminal, plain and JSON

3.3.1 What a command draws depends on where its output goes. A terminal gets the views of §8, output that isn't a terminal gets plain text, and `--json` gets one JSON document. The run, its record, its exit status and its words don't change with the mode. [design/terminal-ui.md, "Scope"]

3.3.2 A question needs stdin and stdout to be terminals. Without them terrace never asks: a run that waits prints its round's plan, what it waits for and `terrace watch <code>`, and the command ends while the run goes on waiting. [design/terminal-ui.md, "Scope"; decision 70]

3.3.3 `--json` never asks and never draws, whether stdout is a terminal or not. [design/terminal-ui.md, "Scope"]

3.3.4 With `--json`, `plan`, `apply` and `destroy` return as soon as the run is under way, with its code. [decision 17]

3.3.5 Every line a person or the agent reads, `--json`'s prose included, follows decision 86's vocabulary and CLAUDE.md's Words: approval, never click; login for the everyday AWS login; the delete sign-in, always in full; `planned` for a finished plan. This spec's earlier points keep the words they were written in, "the click" among them, as names for the same things; the wire values `click`, `click_and_signin` and `done` stay. Where a point quotes a line terrace prints, the build's frames hold its words (decision 88). [decision 86; decision 88; Claude's call]

### 3.4 JSON shapes

3.4.1 Every `--json` command prints one JSON object on stdout and nothing else. Times are RFC 3339 with their offset, and durations are seconds. [Claude's proposal]

3.4.2 No field holds a colour, a style or a width, and no field holds the log. Sensitive values are masked in every field. [design/terminal-ui.md, "Scope"; decisions 17, 22]

3.4.3 A run is an object with `code`, `verb`, `target`, `flags`, `tier`, `by` (`agent` or `you`), `started_at`, `state`, `needs` (`none`, `click` or `click_and_signin`), `round` and `rounds`, `expires_at` while a plan is live, `ended_at` once it has ended, `watch` (the command that follows it), and `next` (each step as `lead` and `command`). [Claude's proposal]

3.4.4 A run's `state` is one of `planning`, `planned` (a plan whose offer stands), `waiting` (for the click), `signing_in` (for the delete sign-in), `applying`, `destroying`, `cancelling`, `done`, `failed`, `cancelled`, `rejected` and `expired`. [Claude's proposal]

3.4.5 `rejected` and `cancelled` stay apart, so the agent knows when a person said no. [decision 37]

3.4.6 Once a run has planned, it also carries `summary`, and the summary carries `compact`: the compact summary as one text field, which the agent pastes unchanged. [design/terminal-ui.md, "Scope"; decision 22; the field's name is Claude's proposal]

3.4.7 `summary` holds `round`, `planned_at`, `expires_at`, `needs`, `flags`, `totals`, `destroyed_or_replaced`, `units`, `unchanged`, `excluded`, `notes` and `compact`. [decision 22; design/terminal-ui.md, "Scope", "The output seam"; Claude's proposal]

3.4.8 A flag holds `level` (`red`, `amber`, `note` or `error`), `kind`, `address`, `unit`, and the facts its words come from: the attributes that force a replacement, whether the resource holds data, the unit a mock output came from, a folded count. An error flag holds OpenTofu's diagnostic lines verbatim. [decision 22; design/terminal-ui.md, "The output seam"; Claude's proposal]

3.4.9 `totals` counts `add`, `change`, `replace`, `destroy`, `import`, `move` and `forget` (removed from state). Each unit with changes has its name, its counts and its changes, each change a kind, an address and the attributes that change. [decision 22; Claude's proposal]

3.4.10 Once a run has applied, it carries `results`: each unit's outcome (`applied`, `failed`, `skipped`, `not_reached` or `cancelled`), its duration, the changes it applied of how many, OpenTofu's diagnostic where it failed, and the unit it needed where it didn't run. [decision 22; design/terminal-ui.md, "The output seam"; Claude's proposal]

3.4.11 `wait --json` returns a run. `runs --json` returns `{"runs": [...]}`, today's runs, each without its summary. [Claude's proposal]

3.4.12 `show <code> --json` returns the run. `show <code> <unit> --json` returns the unit's resources, each with its kind, address, flags, and the attributes that change as `name`, `before`, `after`, `why`, `sensitive` and `known_after_apply`. `show <code> <address> --json` returns one resource with every attribute, before and after. [decision 22; Claude's proposal]

3.4.13 `accounts --json` returns each account with its name, ID, profile, whether it's signed in and until when, its login command, its delete sign-in and whether that's set up, and `can_delete`: true, false, or null where terrace couldn't check. [decision 30; Claude's proposal]

3.4.14 `ls --json` returns each unit with its path, tier, last apply (when, by which run, and how that run ended), drift, whether it's excluded, and the runs that hold it. [Claude's proposal]

3.4.15 `output --json` returns each unit's outputs by name. A sensitive output has `"sensitive": true` and no value. [decision 22; Claude's proposal]

3.4.16 A refusal or an error returns `{"error": {...}}` with `kind`, `message`, the run in the way where there is one, and `next`. Its kinds are `usage`, `config`, `no_repo`, `no_units`, `never`, `profiles`, `overlap`, `signed_out`, `account_mismatch`, `version`, `not_found` and `not_waiting`. [decision 42; Claude's proposal]

3.4.17 Left to the builder: the shape of each flag kind's facts and of the fields below these, provided the agent's guide documents every field and a field, once released, keeps its meaning. [Claude's proposal]

3.4.18 A unit's outcome in `results` may also be `unknown`: the unit may have applied, and terrace can't say (4.8.10, 4.8.11). It amends 3.4.10. [decision 56; Claude's call]

3.4.19 3.4.16's kinds gain `no_account`, for 2.5.5's refusal of a unit with no guard file above it. [Claude's proposal]

3.4.20 3.4.16's kinds gain `state`, for terrace's own state folder failing: permission denied, an I/O error, a failed write or rename, a full disk. `version` stays the kind for a record a later terrace wrote. [Claude's proposal]

3.4.21 The time an account is signed in until (3.4.13) is unknown for an Identity Center sign-in through an `sso-session`, which renews itself, and `accounts` says so rather than give a time. [Claude's derivation]

3.4.22 Every run carries `notes`, whether it has a summary or not, so a note on an allow-tier apply shows for all its life. The summary keeps its own `notes` (3.4.7). [decision 60; Claude's call]

3.4.23 A run whose click is held (4.4.7, 4.4.9) carries `held`, with the profile to log in to, so the agent tells a login from an approval. [decision 60; Claude's call]

3.4.24 A run whose record terrace can't read carries `unreadable`: its `kind` (`version` for one a later terrace wrote, `state` for one terrace is denied) and its `folder`. [decision 60; Claude's call]

3.4.25 A run whose process stopped without closing it carries `stopped_said`: the last 20 lines its process wrote to stderr, led by the first `panic:` or `fatal error:` line where that falls outside them. [decision 60; Claude's call]

3.4.26 A run's close carries `unchanged` and `excluded`, each excluded unit with Terragrunt's reason. Once a run has applied, each of its units is in exactly one of `results`, `unchanged` and `excluded`; a plan whose offer wasn't taken has no `results` (3.4.10). [decisions 59, 60; Claude's call]

3.4.27 A unit that reads `unknown`, or reads failed where the run's log was read short, carries its plan's count and what OpenTofu's lines say applied, but no changes not applied and no resources standing. A unit never reached carries the count of its plan in the round the run was in, and none where it had no plan there. [decision 59; Claude's call]

3.4.28 An error is worded from its facts where terrace knows its kind. Any other error prints whole, never cut. [decision 60; Claude's call]

3.4.29 An `unknown` outcome carries `why: "killed"` where terrace killed Terragrunt at the end of its grace (4.8.11), and no `why` where terrace knows nothing more. [decision 61; Claude's call]

3.4.30 A closed run keeps the need of the last round that asked, through its close, so `needs` is on every run once its first plan has asked. It amends 3.4.3. [decision 61; Claude's call]

3.4.31 `summary` also holds `not_planned`: each unit the round didn't plan, with `needs`, the unit whose failure stopped it, where Terragrunt names one. Every unit of a round is in exactly one of `units`, `unchanged`, `excluded` and `not_planned`. [decision 61; Claude's call]

3.4.32 `held` also carries `login`, the command that signs the profile in, read from the AWS config when the run is shown. For a role chained from an Identity Center profile, it names that profile. It amends 3.4.23. [decision 61; Claude's call]

3.4.33 `output --json` gives each unit of the target as a row: its `result` as Terragrunt reported it, with its reason and cause where it didn't run, OpenTofu's diagnostic where it failed, and its `outputs` by name where it read. A unit's failure stays on its row. [decision 61; Claude's call]

3.4.34 In `ls --json`, a unit's `excluded` is what Terragrunt's report said in the newest kept run that covered it, with the reason and that run's code, and null where no kept run did. Its last apply counts a unit an applied run listed as unchanged (4.3.3). The runs that hold it are those the record says hold it (4.2). [decision 61; Claude's call]

3.4.35 `accounts --json` lists every plan and apply profile an account's tiers name, each with its login and write check. A login or check terrace couldn't make is a fact on its row, `unchecked` with its reason, and never fails the command. A login the environment can't tell, with no account guard and no credentials in it (6.3.6), reads `environment_empty`. [decision 61; Claude's call]

3.4.36 `summary` also holds `applies`: the units of its `units` the round applies, in run order, those that wait for a later round and those planned against mock outputs from outside the run left out. The run's view counts its question, raises its round's risks, and begins its apply, from these alone. `applies` is left out where it holds none: a summary that needs an approval with none, from a record written before it held them, reads as every unit of its `units`; one that needs none, as a round that applies nothing, reads as applying none. A change's flag of a unit outside its `applies` is raised with the round that applies it, never with this one; such a unit keeps its next-round flag, which its row says, and its mocked and error flags. [decision 73; decision 74]

3.4.37 Every error has a `kind`. 3.4.16's error also carries `reason`, optional, which refines its kind, and `detail`, optional: a list of lines of an outside tool's or AWS's own text, which follows terrace's words and never leads them. Its `message` is terrace's own words. The kinds gain `cloud`, for AWS not answering, and `internal`, the fallback for an error terrace has no words of its own for, whose `message` is the error as it came. The reasons are, for `signed_out`: `logged_out`, `expired`, `no_profile`, `role_refused`, `refused` and `none_in_environment`; for `version`: `tool_missing`, `tool_old`, `tool_failed` and `newer_record`; for `config`: `terrace_hcl`, `unit_config` and `signin_missing`; for `state`: `folder`, `launch` and `interrupted`. It amends 3.4.16, 3.4.19 and 3.4.20, and is additive. [decision 86; Claude's call]

3.4.38 A command interrupted by a signal returns kind `state`, reason `interrupted`, the message `the command was interrupted`, and, where the inner error says more than that the command stopped, its own text as `detail`. A run whose process never started (reason `launch`) leaves `run` out; its message and its next step carry the code. [decision 87; Claude's call]

3.4.39 Each account in `accounts --json` also carries `tiers_without_delete_sign_in`, optional: each of its tiers where a human approves that names no delete sign-in, as `{tier, cannot_approve}`, where `cannot_approve` is `deletes_and_replaces` where the tier's applies need approval, or `destroys` where only its destroys do. It amends 3.4.13 and 3.4.35, and is additive. [decision 87; Claude's call]

### 3.5 Exit statuses

3.5.1 Exit 0: the command did what it was asked. A run started with `--json`, a run done, a plan with or without changes, a list printed, an approval recorded, a detach. [Claude's proposal]

3.5.2 Exit 1: a run failed, or terrace hit an error of its own. [Claude's proposal]

3.5.3 Exit 2: a usage error, such as an unknown command or flag, a missing argument, or a code no kept run has. [Claude's proposal]

3.5.4 Exit 3: refused before it started, for a `never` tier, an overlap, profiles that differ, signed-out credentials, the wrong account, a unit with no guard file where the guard is set (2.5.5), a tool below its minimum, an invalid config, or no units under the target. [Claude's proposal]

3.5.5 Exit 4: the command ended while the run waits for a person, for the click or the sign-in: plain output, `wait`, or the agent's `approve` of a run that needs the sign-in. [Claude's proposal]

3.5.6 Exit 5: the run ended without applying, as rejected, cancelled or expired. [Claude's proposal]

3.5.7 The exit status doesn't change with the mode: a terminal, plain output and `--json` exit the same for the same outcome. [design/terminal-ui.md, "Scope"]

3.5.8 `cancel` exits 0 when it cancelled the run. Reading a record a later terrace wrote, in `wait`, `cancel`, `show` or `note`, exits 1, and so does `not_waiting`: 3.5.4's exit 3 is for refusals before a run starts. [decision 60; Claude's call]

3.5.9 `approve` in a terminal exits as its view ends: 0 once the question it asked is approved and the run needs nothing more of the person, the delete sign-in done where it was needed, or once the person detaches or leaves a plan's offer standing; as the run ended where it closes while asked, 5 for a rejection; and 1 where the run isn't waiting for the click or holding a plan's offer (`not_waiting`, 3.5.8). With no terminal, `approve` is the agent's (5.4.2) and exits as its Yes lands: 0 once the click is in and the run goes on, 4 where the run then waits for the delete sign-in (3.5.5), and 5 where the Yes came after the expiry and a new run plans again (4.4.6); 1 where the run isn't waiting for the click or holding a plan's offer, or its question moved on (`not_waiting`, 5.4.7); 2 where it names no question Claude Code's prompt showed; and 3 where the repo's Claude Code settings lack terrace's ask rules and hook, or undo them (5.4.5), or where nothing can approve the run (5.1.6). [decision 60; Claude's call]

3.5.10 The lists' refusals before they read (a tool below its minimum, config, no units, profiles, signed out) exit 3, as a start's do; a read's own failure exits 1. `no_repo` exits 3. It amends 3.5.4. [decision 61; Claude's call]

3.5.11 `cloud` and `internal` exit 1: AWS out of reach is a failure to retry, not a refusal. `config`, an AWS config terrace can't read among them, is a refusal and exits 3. A command interrupted by a signal exits 130 (3.4.38). It amends 3.5.2 and 3.5.4. [decision 87; Claude's call]

## 3-S. Scenarios for §3

3.S1 Given the agent, when it runs `terrace apply acme-prod/production --json`, then terrace returns at once a run with its code, state `planning` and `watch`, exits 0, and the run goes on detached. (3.3.4, 3.4.3, 3.5.1)

3.S2 Given `terrace apply` with its output piped to a file, when the run reaches its question, then the file holds the settled lines, the round's plan, `k7f2 waits for your click and sign-in · expires 15:02` and `terrace watch k7f2`, with no escape codes, and the command exits 4. (3.3.2, 3.5.5) [decision 70]

3.S3 Given `terrace show k7f2 --log --json`, then terrace refuses it as a usage error whose next step is `terrace show k7f2 --log`, and exits 2. (3.2.6, 3.5.3)

3.S4 Given an apply refused for overlap with `--json`, then the error names the run in the way and its state, its next steps are `terrace watch` and `terrace cancel` for that run, and terrace exits 3. (3.4.16, 3.5.4, 4.2.2)

3.S5 Given a run rejected at its question, when the agent's `wait --json` returns, then its state is `rejected`, not `cancelled`, and `wait` exits 5. (3.4.5, 3.5.6)

3.S6 Given an apply whose summary masks a database password, when the agent reads `show k7f2 api/database --json`, then the attribute has `"sensitive": true` and its value appears nowhere in the output. (3.4.2, 3.4.12)

3.S7 It amends 3.S1: the run returned is the run as it stands once its process has started, `planning` unless it has moved on already, as an apply in an allow tier may on a loaded machine. (3.3.4, 3.4.3) [decision 78]

## 4. A run's life

### 4.1 Start

4.1.1 A run starts in this order: check the tool versions, before Terragrunt runs anything; find the root and read the config; generate stacks and list the units under the target; settle each verb's tier; check the profiles, the logins and the account guard; check for overlapping runs; give the run its code and write its record; start it detached. [docs/design.md §4.7; decisions 19, 42, 46; the order is Claude's derivation]

4.1.2 A check that fails refuses the run before anything runs. A refused run gets no code and no record. [Claude's proposal]

4.1.3 A run's code is four lowercase characters, letter-digit-letter-digit, such as `k7f2`. It leaves out the characters that look alike: `l`, `o`, `i`, `0` and `1`. [decision 43]

4.1.4 A code is unique among the repo's kept runs, so it's reused only once a record is older than 30 days. [decision 43]

4.1.5 A run starts detached and outlives the command that started it. Closing the terminal doesn't stop it. [decisions 17, 19]

4.1.6 In a terminal, the command that starts a run shows it live: it's a view of the run, as `watch` is. With `--json`, it returns the code at once. [decisions 17, 19]

4.1.7 A run started with no terminal on stdin and stdout is the agent's (`agent`, `by the agent`); one started in a terminal, home's `p` and `a` included, is the person's (`you`). [design/terminal-ui.md, "The lists"; Claude's proposal]

4.1.8 Every run records the Terragrunt and OpenTofu or Terraform versions it ran with. [decision 46]

4.1.9 Left to the builder: how the run's process detaches, and how views and answers reach it. [Claude's derivation]

4.1.10 It amends 4.1.1's order. Terragrunt's own version is checked first. A first `terragrunt find` gives the units' paths and evaluates no config, and the tiers settle from those paths. Then, under the plan profile's clean environment, `terragrunt hcl validate`, the per-unit tool versions and a second `find` with dependencies run, before any plan. They wait for the profile because each evaluates the estate's config, such as `get_aws_account_id()`, which under the shell's stray credentials reads the wrong account or fails. [decision 55; Claude's call]

4.1.11 The second find's units and dependencies are the run's, in place of 2.6.1's single listing. If its set of units differs from the first find's, on which the tiers were settled, the run is refused, naming the difference. [decision 55; Claude's call]

4.1.12 With `--affected`, a unit removed on the branch, which Terragrunt lists from its base worktree and which has no config in the work tree, is reported as removed. It's never planned, version-checked or destroyed. [Claude's derivation]

### 4.2 Overlapping runs

4.2.1 Before a run starts, terrace checks the repo's other runs, across every clone and worktree. [decision 42]

4.2.2 An apply or destroy that overlaps units held by a run that's applying, destroying or waiting for approval is refused. The refusal names that run and what it's doing, with `terrace watch` and `terrace cancel` as next steps. `--json` says the same, so the agent can `terrace wait` and try again. [decision 42]

4.2.3 An apply or destroy holds its units against other applies and destroys from the moment it starts: while it plans, waits for approval and applies. So two applies or destroys of the same units never wait for approval at once; a plan's open offer holds no units (4.2.5). A plan is refused only while an apply or destroy is changing its units. [decision 42; that an apply holds its units while it plans is Claude's derivation from decision 42's reasoning]

4.2.4 A plan may overlap plans and waiting runs, since it only reads. It's refused only while an apply or destroy is changing its units. [decision 42]

4.2.5 A plan's open offer holds no units. If another run changes them first, taking the offer finds the plan stale, and terrace plans again and asks again (4.5.3). [Claude's proposal]

4.2.6 Runs on other machines are left to the cloud's state lock. [decision 42]

4.2.7 Left to the builder: how the check and the new record are made atomic, provided two runs that start at once can't both pass. [Claude's derivation]

### 4.3 Planning

4.3.1 Where the run's verb needs a person, and for every `plan`, terrace plans every unit with its plan saved to a file (`-out`), builds the summary from those files' JSON, and keeps the files in the run's record. [decisions 12, 34]

4.3.2 A destroy that needs a person plans with `-destroy` and saves its files, as an apply does. [decision 12; Claude's derivation]

4.3.3 Where the verb is `allow`, `apply` and `destroy` run `terragrunt run --all <verb>` with no plan phase and no question: Terragrunt plans as it applies. A unit with no changes joins the line of units with no changes, live and as the block settles, and counts as applied. [decision 12; design/terminal-ui.md, "Per command"; decision 70]

4.3.4 A run's events and summary come from Terragrunt itself: `--log-format json` gives one JSON object per line, prefixed with the unit's path, and `--report-file` gives a row per unit with its result (succeeded, failed, excluded, early exit), reason and cause. [decision 3; docs/design.md §4.2]

4.3.5 A unit planned against mock outputs waits for the next round, and the summary says so. Terragrunt's log says which units were. [decision 12; docs/design.md §7]

4.3.6 A unit whose dependency's apply, in the same run, changes an output it reads waits for the next round. Each plan's JSON lists its output changes. [decision 12]

4.3.7 terrace can't tell which outputs a unit reads without reading its config, so any output change in a unit it depends on makes it wait. [Claude's proposal]

4.3.8 A unit that depends on a waiting unit waits too, since the outputs its plan read may change. [Claude's derivation]

4.3.9 A plan with no changes asks nothing and prints no round's plan: its units settle on the line of units with no changes, and it closes as `✓ planned 14:46 · no changes · 1m 47s`. An apply or a destroy with nothing to change closes the same way, `✓ applied 14:46 · no changes · 1m 47s`, never on a zero count; one that changed outputs alone closes on them, `✓ applied 14:46 · output changes · 1m 47s`, as its plan's close and a round's line do. [decision 34; design/terminal-ui.md, "The close"; decision 70; decision 74]

4.3.10 A destroy that needs a person plans with `-destroy` for the summary and the question. Once it's approved, terrace runs `terragrunt run --all destroy`, which orders the units and plans again as it destroys. The destroy's saved plans serve only the summary, and their plan files go once their JSON is written. Applies keep their saved plans. It amends 4.3.2 and 4.5.1 for destroys. [decision 49]

4.3.11 Only reviewed units run. An apply of saved plans refuses, before anything runs, a unit with no reviewed plan file. A destroy refuses a unit with no reviewed plan JSON, or whose folder still holds plan files. [decision 56; Claude's call]

4.3.12 A plan clears its folder of plan files before it runs, so the folder holds only the plans it gives of the run's own units. [decision 56; Claude's call]

4.3.13 Plan arguments that change what terrace reads are refused before the run starts: `-destroy`, `-json`, `-out` and `-detailed-exitcode`. So are arguments that narrow a destroy's plan (`-target`, `-exclude` and their file forms), since Terragrunt's destroy runs with no plan and wouldn't narrow the same way. [decision 56; Claude's call]

4.3.14 In a destroy or a `plan -destroy`, Terragrunt 1.1.6 reports the unit it ran as an early exit, naming one of that unit's own dependencies. terrace reads an early exit that none of its in-run dependents stopped as the unit Terragrunt ran, since Terragrunt runs a unit only once every in-run dependent has succeeded. [decision 56; Claude's call]

### 4.4 Waiting for approval

4.4.1 A run that needs a person stops after planning, shows its round's plan and waits. [decision 19; decision 70]

4.4.2 terrace sets the approval level from the plan JSON, never from anyone noticing (§5.1). [decision 20]

4.4.3 The run waits until it's approved, rejected or cancelled, or its plan expires. A prompt that's dismissed or never finished runs nothing. [decision 20]

4.4.4 An expired run closes as expired and not approved, and its plan files are deleted. Its next step is to plan again and ask again. [decisions 12, 41; design/terminal-ui.md, "The close"]

4.4.5 A Yes given after the plan expires, such as on a Claude Code prompt left open, approves nothing. terrace plans again and asks again: the run has already closed as expired (4.4.4), so the late Yes starts a new run of the same verb, target and flags, started by whoever started the expired run, which plans and asks afresh. [decision 20; that it's a new run is Claude's derivation]

4.4.6 `approve` acts only on a run waiting for the click or a plan whose offer stands (4.7.9). On an expired run it approves nothing, and starts a new run of the same verb and target, which plans and asks again (4.4.5): it says `h3w8 expired 12:21, nothing approved; planning again as m5k3`, with `terrace watch m5k3` as next. [decision 20; the wording is Claude's proposal]

4.4.7 Before applying, terrace checks the apply profile's login again. If it has expired, the run doesn't apply: it says to log in, gives the command, and holds the click until the plan expires. [Claude's proposal]

4.4.8 Two answers can't both land: the first wins, and a later one is told what happened (`already approved 14:10`). The one exception is `r` at the delete sign-in, which rejects after the click (4.4.10). [Claude's derivation]

4.4.9 When 4.4.7 holds the click, the run reads `waiting` with the click recorded and the login command among its facts, and it goes on holding its units. Once the login is fixed it goes on to apply. At the plan's expiry it closes as `expired`. [Claude's derivation, from 4.4.7 and 4.4.4]

4.4.10 A reject at the delete sign-in, after the click, ends the run rejected: it lands though the click was the question's first answer (4.4.8), and every view's sign-in stops. Cancel still stops the run (4.8.3). [Lee's ruling, as the sign-in's frames show `r reject`]

4.4.11 A click on a plan's offer takes it, whether the delete sign-in has come or not. From then the run is an apply: its close carries results, and its next steps run it again as `apply`. [decision 60; Claude's call]

### 4.5 Applying and rounds

4.5.1 After approval, terrace applies exactly the plan files the summary came from, never a fresh plan. With a saved plan, the summary the person approves and the apply come from the same file. [decision 12; docs/design.md §7]

4.5.2 A stale plan never applies: OpenTofu refuses it, and terrace plans again and asks again. [decision 12]

4.5.3 A unit whose plan OpenTofu refuses as stale joins the next round, flagged as planned again because its state changed. [Claude's proposal]

4.5.4 Units go in rounds. Round 1 applies every unit whose saved plan holds. The units that wait are then planned again against real outputs, and the run asks again with a summary of that round alone. A routine change is one round; building from nothing is about one round per layer of the dependency graph. [decisions 12, 28]

4.5.5 Each round has its own plan time, expiry and approval level, set from its own plan. [design/terminal-ui.md, "The summary"; Claude's derivation]

4.5.6 A round whose plan has no changes asks nothing, and the run goes on to its next round or its close. [Claude's derivation]

4.5.7 The `m` of a run's `round n of m` is one more than the layers of dependency among the units that wait. It grows if a later round finds more units waiting. [Claude's proposal]

4.5.8 Each round that deletes asks for the click and the delete sign-in, whatever an earlier round signed in. A round's sign-in credentials are dropped once its apply ends. [Lee, 2026-11-23]

4.5.9 Plan files are deleted once applied or expired. [decision 41]

4.5.10 A run that's rejected, cancelled or failed deletes the plan files it still holds as it closes, as an expired one does. A unit's plan file that's superseded, by a plan of the unit in a later round or after OpenTofu refused it as stale, is deleted as soon as its replacement is saved. [Claude's proposal]

### 4.6 Failure

4.6.1 A unit that fails has OpenTofu's diagnostic shown verbatim, once: a plan's failure with its round's risks, an apply's under the run's close. [docs/design.md §8; design/terminal-ui.md, "Failure"; decision 70]

4.6.2 A unit that needs a failed unit doesn't run. Units that don't need it go on as Terragrunt runs them. [design/terminal-ui.md, "Failure"]

4.6.3 A failed round doesn't reach the next round. [design/terminal-ui.md, "Failure"]

4.6.4 The close after a failure says what applied in full and in part, what failed and what stands, what didn't run and what each needs, what wasn't reached and why, and what's unchanged. It says only what the tools reported. [design/terminal-ui.md, "Failure"]

4.6.5 Next after a failure: the whole log with `terrace show <code> --log`, and, once it's fixed, plan what's left and ask again, with the run's own target and flags. [design/terminal-ui.md, "Next"]

4.6.6 A run whose process ended without closing it, after a crash or a reboot, is closed as failed by the next terrace command that reads it. Its close says the run's process stopped and what it was doing; its plan files are deleted, and it holds no units. [Claude's proposal]

4.6.7 4.6.6's close carries a failure's next steps (4.6.5), with `apply` for a plan whose offer was taken. A run whose cancel landed while it applied still closes failed, since nobody knows whether the interrupt reached Terragrunt. A run that had already ended while it waited (rejected, expired or cancelled), but whose process died before writing its close, is closed with that end. It amends 4.6.6. [decisions 59, 60; Claude's call]

4.6.8 Once an apply's Terragrunt has started, a run whose own process is told to stop still writes what applied and its close. It has 5 seconds from the later of the stop and Terragrunt's exit, and ends at most the runner's grace plus 10 seconds after the stop. It closes failed, saying what it was doing, unless Terragrunt had finished cleanly. [decision 59; Claude's call]

4.6.9 The run's process takes SIGTERM as it takes an interrupt, so a `kill` or a logout reaches 4.6.8's stop path. [decision 61; Claude's call]

4.6.10 Where the record closes a dead run (4.6.6), it builds the close from the run's own events, as the engine would: what applied, failed or was skipped, the units never reached, and `unknown` for a unit of a begun round that no event settled. [decision 61; Claude's call]

### 4.7 A plan's offer

4.7.1 `terrace plan` saves its plan files, as an apply does. [decision 34]

4.7.2 In a terminal, a plan with changes ends with its plan and its question, such as `3 destroyed. Apply 39 changes across 23 units?`: `a` applies and `q` finishes, with no default. [decision 34; decision 70]

4.7.3 The offer's approval is the tier's, as for `apply`: `a` is the click, and a delete or replacement goes on to the sign-in. [decision 34]

4.7.4 In a tier that allows apply, `a` applies at once. [Claude's derivation]

4.7.5 The offer applies exactly the plan files the summary came from, with no second plan. [decision 34]

4.7.6 The offer lasts until the plan expires, then is withdrawn, and next says to plan again. [decision 34]

4.7.7 `q` ends the command, not the offer: the offer stands for `watch` and `approve` until the plan expires. [Claude's proposal]

4.7.8 A plan with no changes asks nothing. A plan started with `--json` never asks, but `watch` on it shows the offer, since the person watching is who'd approve it. [decision 34]

4.7.9 `approve <code>` on a plan whose offer stands takes the offer, as `a` does. `approve` and the hook count an offer that stands as waiting for approval (4.4.6, 5.4.6, 5.6.7). [Claude's proposal]

4.7.10 `watch` with no code doesn't follow a plan's open offer; `watch <code>` does. [Claude's proposal]

### 4.8 Cancel and detach

4.8.1 Ctrl-C in a run's view asks whether to detach or cancel. Enter answers nothing, and Esc goes back. [decisions 19, 38; design/terminal-ui.md, "Questions"]

4.8.2 Cancel lets running units finish what they started and starts no more, since stopping OpenTofu mid-apply can leave a lock held and a resource half made. `terrace cancel` waits for them. [decision 39]

4.8.3 Cancelling a run that waits for approval or the sign-in ends it at once, since nothing is running. [Claude's derivation]

4.8.4 The close of a cancelled run says what applied, what didn't run because it was cancelled, and what wasn't reached. Next offers `terrace show <code>` and an apply of what's left. [design/terminal-ui.md, "The close"]

4.8.5 Detaching leaves the run going. Mid-run, the live block clears to `k7f2 still running · detached 14:17`, then next: `terrace watch k7f2`. [decision 39]

4.8.6 Detaching while the run waits at the question or the sign-in says what it waits for: `k7f2 waits for your click and sign-in · expires 15:02 · detached 14:05`, then next: `terrace watch k7f2`. [decision 40]

4.8.7 A hangup or a terminate signal detaches, never cancels. [design/terminal-ui.md, "The live region"]

4.8.8 The agent can cancel any run, as the person can. [docs/design.md §4.7]

4.8.9 It amends 4.8.2 and 3.1.15. Cancelling an applying run sends Terragrunt alone one interrupt, as Ctrl-C on `terragrunt` does, and terrace waits for it to exit and write its report. No more units start. A unit still running gets Terragrunt's 15 seconds, then OpenTofu's graceful stop, which saves state and releases the lock but cancels work in flight. terrace never signals OpenTofu itself, and kills what's left of the process group only once Terragrunt has exited. [decision 52; Claude's call]

4.8.10 A unit an interrupt stopped reads as failed where its own words give a reason before any of them says the interrupt; as unknown, "may have applied", where its OpenTofu ran the run's command; and as cancelled otherwise. [decision 56; Claude's call]

4.8.11 A run that didn't end cleanly reads its unreported units as unknown. A run whose Terragrunt hasn't exited by the end of terrace's grace is killed and has no report, so its units read "unknown: the run was killed", never "not run". [decision 56; Claude's call]

4.8.12 Where a run's process has gone and its Terragrunt runs on, a cancel sends Terragrunt's leader one interrupt itself, checked by its recorded pid and start time. Whoever sends Terragrunt its interrupt records it, so it never gets two (decision 52), and a cancel tries again until one is sent. [decision 61; Claude's call]

### 4.9 The end of a run

4.9.1 A run ends done, failed, cancelled, rejected or expired, and each ending prints its close, then its next steps. A plan with no changes is the one exception: its close, `✓ b6m3 planned · no changes`, has no next (4.3.9). [design/terminal-ui.md, "The close"]

4.9.2 A rejected run reads with `■`, as a cancelled one does, with its own words: `rejected 14:10 by you`. [decision 37]

4.9.3 The agent reports the summary at the end. The detail stays behind `terrace show <code>`, never a file path. [decision 19]

## 4-S. Scenarios for §4

4.S1 Given k7f2 waiting for approval on acme-prod/production, when the agent starts `terrace apply acme-prod/production/api`, then terrace refuses it before it starts, naming k7f2 and that it waits for approval, with `terrace watch k7f2` and `terrace cancel k7f2` as next steps. (4.2.2, 4.2.3)

4.S2 Given k7f2 waiting for approval, when the agent plans acme-prod/production/api, then the plan runs. (4.2.4)

4.S3 Given k7f2 applying, when the agent plans acme-prod/production/api, then terrace refuses the plan, naming k7f2 and that it's applying. (4.2.4)

4.S4 Given an apply waiting in one worktree, when the agent applies an overlapping folder from a second worktree of the same repo, then terrace refuses it, naming the first run. (2.1.4, 4.2.1, 10.1.2)

4.S5 Given the agent's apply of acme-prod/production still planning, when the person starts an apply of the same target, then it's refused, naming the agent's run and what it's doing, with `terrace watch` and `terrace cancel` as next steps; a plan of the same target started then runs. (4.2.2, 4.2.3)

4.S6 Given data/stream doesn't exist yet and data/etl reads its outputs, when k7f2 plans, then data/etl is flagged as waiting for round 2; round 1 applies the rest; data/etl is planned again against data/stream's real outputs; and the run asks again with a summary of round 2 alone. (4.3.5, 4.5.4, 7.3.4)

4.S7 Given api/service depends on api/database, whose planned apply changes its `endpoint` output, when k7f2 plans, then api/service waits for the next round, even if it doesn't read `endpoint`. (4.3.6, 4.3.7)

4.S8 Given h3w8 waiting for the click in a tier with the default expiry, when no one answers for an hour, then it closes as `◷ h3w8 expired 12:21 · not approved`, its plan files are deleted, and next is `terrace apply acme-shared/shared`. (4.4.3, 4.4.4, 4.5.9)

4.S9 Given the agent's `terrace approve h3w8` raised Claude Code's prompt while h3w8 waited, when the person says Yes after h3w8 has expired, then nothing is approved, a new apply of acme-shared/shared starts and plans, and the agent is told `h3w8 expired 12:21, nothing approved; planning again as m5k3`, with `terrace watch m5k3` as next. (4.4.5, 4.4.6)

4.S10 Given k7f2 approved, when another tool changes api/cache's state before api/cache applies, then OpenTofu refuses api/cache's plan as stale, and api/cache is planned again in the next round and asked again. (4.5.2, 4.5.3)

4.S11 Given a plan of a unit in a tier that allows apply, when the person presses `a` at the offer, then the plan's own files apply with no second plan and no further question. (4.7.4, 4.7.5)

4.S12 Given the agent planned k7f2 with `--json`, when the person runs `terrace watch k7f2`, then watch shows the round's plan and the offer, and `a` there goes on to the sign-in because the plan replaces a database. (4.7.3, 4.7.8) [decision 70]

4.S13 Given a plan offer left standing after `q`, when its plan expires, then the offer is withdrawn, the run closes `◷ expired 15:02 · nothing applied · 1h 02m`, and next is `terrace plan acme-prod/production`. (4.7.6, 4.7.7) [decision 70]

4.S14 Given k7f2 applying with four units running, when the person runs `terrace cancel k7f2`, then no more units start, the four running get Terragrunt's own interrupt and stop gracefully, and the command waits for Terragrunt to exit, then prints `■ k7f2 cancelled 14:17 by you` with what applied, what may have applied, and what didn't run. (4.8.2, 4.8.4, 4.8.9, 4.8.10)

4.S15 Given k7f2 waiting for approval and the person following it with `terrace watch k7f2`, when the agent runs `terrace cancel k7f2`, then the run ends at once as cancelled, and the person's `watch` answers its question `cancelled`, then prints the close. (4.8.3, 4.8.8)

4.S16 Given the person's terminal closes mid-apply, then the run goes on, and `terrace watch k7f2` shows every line settled so far, then the live block. (4.1.5, 4.8.7)

4.S17 Given api/database fails in round 1 and api/service needs it, then api/service doesn't run, units that don't need api/database go on, round 2 isn't reached, and the close says so with the diagnostic verbatim. (4.6.1, 4.6.2, 4.6.3, 4.6.4)

4.S18 Given the machine reboots while k7f2 applies, when the person next runs `terrace runs`, then k7f2 reads as failed because its process stopped, and an apply of its units is no longer refused. (4.6.6)

4.S19 Given a run with code k7f2 kept from 20 days ago, when a new run starts, then it never gets k7f2. (4.1.4)

4.S20 Given an apply in a tier that allows it, when the agent starts it, then Terragrunt applies as it plans, there's no round's plan and no question, and units with no changes join the line of units with no changes. (4.3.3) [decision 70]

4.S21 Given k7f2 waiting for the click for 50 minutes, when the apply profile's SSO session has expired by the time the person approves, then nothing applies, the view gives the login command, and the click holds until the plan expires. (4.4.7)

## 5. Policy and approval

### 5.1 Three levels

5.1.1 None: tiers that allow the verb. The run applies with no question. [decision 20]

5.1.2 Click: a human tier. The approval is the person's Yes on Claude Code's permission prompt for `terrace approve <code>`, `terrace approve` run by the person, or the approve key at the run's question in a terminal (its own view or `watch`). [decision 20; docs/design.md §6; design/terminal-ui.md, "Questions"; decision 72]

5.1.3 Click and sign-in: in a human tier, any plan that deletes or replaces a resource, and any destroy. The approval is the click, then the delete sign-in (§5.5). [decisions 20, 21]

5.1.4 terrace sets the level from the plan JSON: any delete or replace action raises it. A move, a removal from state that destroys nothing, and a clean import don't. [decision 20; docs/design.md §8; the last sentence is Claude's derivation]

5.1.5 Words in chat never approve. [decision 20]

5.1.6 Where a run needs the sign-in and its tier names no delete sign-in, or the AWS config has no such profile, the run can't be approved. Its question says the sign-in isn't set up and how to set it up, offers no approve key, and the run waits until it's rejected or cancelled or expires. [decision 30; Claude's proposal]

5.1.7 A delete sign-in is set up only where the AWS config makes its profile an Identity Center sign-in of its own: one whose own settings name its start URL, region, account and permission set, with no role assumed on top and no sign-in taken from another profile, since the device sign-in's keys are the permission set's own (5.5.1). Where a run's tier names a delete sign-in that isn't set up, the run can't be approved, as where it names none. It amends 5.1.6. [Claude's call]

### 5.2 The question

5.2.1 Only `a` and `r` answer the approval question, and `a` and `q` a plan's offer. Enter answers nothing, and keys typed before it's drawn are thrown away. [decision 38; decision 70]

5.2.2 The question has no `d` and opens no drill-down: the round's plan is printed above it whole, and a plan too big for the screen is read by scrolling back (8.2.9). [docs/design.md §8; design/terminal-ui.md, "Questions"; decision 70]

5.2.3 An approval given elsewhere (Claude Code's prompt, `terrace approve`, another `watch`) answers the question the same way in every view. [design/terminal-ui.md, "Questions"]

5.2.4 Only a person rejects, with `r` at a question in a terminal, or at the delete sign-in, after the click (4.4.10). The agent has no reject; it can cancel. [Claude's derivation]

### 5.3 Claude Code's prompt

5.3.1 The prompt comes from Claude Code, because `terrace approve` matches an `ask` rule in the repo's `.claude/settings.json`, and the agent can't answer it. [decision 20]

5.3.2 An explicit ask rule prompts in auto and bypass modes too, and beats any allow rule. In dontAsk mode and in headless `-p` runs, the command is refused. [decision 20]

5.3.3 Claude Code keeps a permission prompt open until someone answers it, including a prompt forwarded to Remote Control, and never approves one by itself. [decision 20]

5.3.4 The prompt shows terrace's own words: the hook answers "ask" for `terrace approve` with the run's one-line summary as its reason, and Claude Code shows that reason inside the prompt. The person's Yes is given against terrace's summary, not the agent's retelling. [decision 20]

### 5.4 approve

5.4.1 Run by the person in a terminal, `approve` prints the round's plan under the run's title and asks the question, then follows to the sign-in where one is needed. After a click-only approval it ends on next: `follow the apply`, `terrace watch <code>`. [design/terminal-ui.md, "Per command"; decision 70]

5.4.2 Run by the agent, with no terminal, `approve` records the click. The ask rule and the hook put every `approve` the agent runs through Claude Code's tools behind Claude Code's prompt. That stops mistakes and accidental approvals, not a hostile agent: an `approve` run inside a script, or by another agent or process running as the same user, reaches terrace with no prompt. That's why deletes and replacements also need the delete sign-in, whose credentials only the person can obtain, with their MFA (1.4.9, 5.5.1). While a delete applies, those credentials are open to the agent's commands unless Setup 2 is in place (5.5.10, 5.5.11). [decisions 20, 21, 47; docs/design.md §6; design/terminal-ui.md, "Per command"]

5.4.3 After a Yes on the prompt, `approve` returns `approved; u3k9 is applying: terrace watch u3k9` for a click-only run, and `approved; waiting for the delete sign-in in the user's terminal: terrace watch k7f2` for a run that needs the sign-in. It never returns the sign-in's link or code. [decisions 36, 39]

5.4.4 terrace knows no names: what it tells the agent calls the person "the user", the agent's own word for them. [decision 39]

5.4.5 With no terminal, `approve` refuses in a repo whose `.claude/settings.json` lacks terrace's ask rules and hook, naming `terrace claude`, since without them nothing stops the agent approving. It refuses too where a settings file Claude Code reads there undoes the hook: `disableAllHooks` set true, as their precedence settles it (the managed settings over the project's local ones, over its shared ones, over the person's own), in that file, any `.claude/settings.local.json` of the repo's root, its git work tree's top or main checkout, the person's own settings (`$CLAUDE_CONFIG_DIR` or `~/.claude`) or the machine's managed settings, `managed-settings.json` and each drop-in of `managed-settings.d` beside it, in order; the managed settings' `allowManagedHooksOnly`; or, on terrace's hook entry, an `if`, `async`, `asyncRewake`, `args`, a shell other than bash, or a `timeout` without `onFailure: "block"`, but on the repo's own entry, where `terrace claude` sets `onFailure` and approve names it. A file among them it can't read refuses too. Managed settings delivered by a configuration profile, or by Claude's servers, are beyond what it reads: a known limit. The hook entry it takes is matched on `Bash|Monitor`, with `onFailure: "block"`. [decision 62; Claude's call; decision 84]

5.4.6 `approve` on a run that's neither waiting for the click nor holding a plan's offer approves nothing. On an expired run it starts a new run that plans and asks again (4.4.6). On any other run it starts nothing, and says what the run is doing, or how and when it ended. [decision 20; Claude's proposal]

5.4.7 An approval answers the question it was given against. A Yes on a prompt raised for one round or question approves nothing once that question is answered or gone; terrace says so and asks again. [Claude's derivation, from 5.3.4]

### 5.5 The delete sign-in

5.5.1 The code for the click-and-sign-in level is the cloud's own sign-in. For AWS, terrace starts an IAM Identity Center device sign-in for the profile the tier's delete sign-in names, whose permission set can delete. The person approves it in a browser, as the user who holds that permission set, with whatever MFA their organisation requires. [decision 21]

5.5.2 terrace holds the credentials in memory for that one round's apply (4.5.8) and never writes them to disk. AWS does the check, so terrace keeps no secret of its own. [decision 21]

5.5.3 The sign-in's link and code appear only in terrace's own views in the person's terminal: the run's view, `watch`, and `approve` run by the person. Nothing returned to the agent holds them, `--json` included. [decision 36]

5.5.4 The sign-in view says to enter only a code shown there, never one from chat. [decision 36]

5.5.5 Once the click is recorded, each view of the run in the person's terminal, open then or opened later, starts the sign-in itself (5.5.8). The first sign-in to finish unlocks the round, and the others clear. [Claude's proposal]

5.5.6 When the code expires unused, the click holds until the plan expires, and `s` starts a new sign-in with a new link and code. [decision 39]

5.5.7 A sign-in by a user who can't take the delete permission set in the run's account approves nothing. terrace says who signed in and that the delete user must, and `s` starts again. [Claude's proposal]

5.5.8 The sign-in's link and code come only from the terrace process in the person's own terminal: the view that shows them (the run's view, `watch`, or `approve` run by the person) starts the device sign-in itself and shows what AWS returned to it, never a link or code read from the run's record, which the agent can write. The record holds only that a sign-in is under way: the seam's `SignInStarted` holds who it's for, what the run deletes and when the code expires, never the link or the code, which travel only in that view's own `flow.DeviceSignIn`. The device code that collects the token stays in that process, and the credentials pass from it to the run's process without touching disk. [decision 36; Claude's proposal]

5.5.9 As soon as the view that signed in has the delete permission set's role credentials, it signs the delete user's session out of AWS and drops the sign-in's token, which never leaves that view. The run's process holds only the role credentials, and drops them once the round's apply ends (4.5.8). A known limit where Setup 2 isn't in place (5.5.11): signing out ends the sign-in's session, but doesn't revoke the role credentials already issued, which stay valid until they expire. [decisions 21, 47; signing out is Claude's proposal, brought forward to when the credentials are taken]

5.5.10 A known limit where Setup 2 isn't in place (5.5.11): while a delete applies, its credentials are in the tools' environment, where any process of the same user, the agent's included, can read them and use them until they expire. The delete user's MFA guards their issuing, not their use. A short session for the delete permission set (6.4.7) shortens that window; it doesn't close it. [docs/design.md §6; decisions 21, 47]

5.5.11 Setup 2 is meant to close the two gaps of 5.5.12, as the spike must prove: Claude Code's sandbox, with terrace excluded from it, denies the agent's commands reading `~/.aws`, inspecting terrace's processes, and writing terrace's state folder. [decisions 21, 47]

5.5.12 v1 brings Setup 2 in as the recommended setup, after a spike proves the sandbox closes both gaps: the agent reading the delete credentials from the apply's environment, which signing out doesn't revoke (5.5.9, 5.5.10); and the agent writing terrace's records, so that a record can't be trusted to say who approved what (5.5.8 already keeps the sign-in's link and code out of them). If it can't, both are documented as known limits of v1. Without Setup 2, the gate still stops mistakes and a careless agent. [decision 47]

5.5.13 The spike showed Claude Code's sandbox closes only the direct routes to 5.5.12's two gaps: an excluded terrace runs Terragrunt and OpenTofu outside it, over files the agent can write. v1 leaves Setup 2 out and never sets up or recommends a sandbox, and `docs/credentials.md` gives both gaps as known limits, and a third that follows from the second: a run's folder the agent writes, its record or its socket, can send a genuine sign-in's keys to a listener of its own. It amends 5.5.10, 5.5.11, 5.5.12 and 6.4.9. [decision 63]

5.5.14 A sign-in by a user who can't take the delete permission set says the delete user must sign in, and how to sign in as another user, without naming the user who signed in. It amends 5.5.7. [decision 69; Claude's call]

5.5.15 The known limits of 5.5.13 live on a page of their own, `docs/known-limits.md`, with every other known limit; `docs/credentials.md` points to it. It amends 5.5.13. [Claude's call]

5.5.16 An agent that drives a view through a pseudo-terminal, as `script` or `tmux` does, reads the sign-in's link and code as the person would, and can press its keys. 5.5.3 and 5.5.8 hold for what terrace returns to the agent, not for a terminal the agent drives; this is a known limit, stated in `docs/known-limits.md`. It amends 5.5.3 and 5.5.8. [Claude's call]

### 5.6 The hook

5.6.1 A PreToolUse hook reads, in full, each command the agent runs. [decision 20; docs/design.md §6]

5.6.2 It refuses raw `terragrunt`, `tofu` and `terraform` applies, destroys and state commands. [decision 20]

5.6.3 The commands it refuses, under `terragrunt` in any form (`run --all` included), `tofu` or `terraform`: `apply`, `destroy`, `apply -destroy`, `import`, `taint`, `untaint`, `force-unlock`, `refresh`, `test`, `init` with `-migrate-state` or `-force-copy`, `workspace delete`, and `state rm`, `state mv`, `state push` and `state replace-provider`; and Terragrunt's `backend delete`, `backend migrate` and `backend bootstrap`, and its older `apply-all` and `destroy-all`. Reads stay allowed: `plan`, `show`, `output`, `validate`, `state list`, `state show` and `state pull`, as do `init` and `fmt`, and any command with `-help` or `--help`. A command counts only as the tool's command word, under whatever command runs the tool; a word whose place the hook can't tell is taken as a command word, failing closed. A command the hook doesn't know is read as running the words after its first `--`, but for an option there, or a computed word with nothing after it; and, keeping only the refusals it tells for certain, from every word that names a tool, terrace or a shell, and every word of several, read as a script, since either may be no command at all. A command known only to write the files it names, as `rm` or `cp`, runs none of its words. The refusals say what to run instead, as 5.6.9 does. [decision 62; Claude's call]

5.6.4 It refuses `terrace approve` in forms the ask rule doesn't match, such as `sh -c`, `mise exec` and full paths. [decision 20]

5.6.5 Only `terrace approve <code>` alone on its command line passes to the prompt. Anything before it or after it, `env` and `command` included, is refused. [Claude's proposal]

5.6.6 For `terrace approve <code>`, the hook answers "ask", with the run's one-line summary as the reason. [decision 20]

5.6.7 For `terrace approve` on a code whose run is neither waiting for the click nor holding a plan's offer, the hook refuses, saying what the run is doing or how it ended, as 5.4.6 does, so the person isn't asked about nothing. [Claude's proposal]

5.6.8 For a shell command that writes `terrace.hcl`, the repo's `.claude/settings.json` or its `.claude/settings.local.json` (a redirect into it, an edit in place, `tee`, `cp`, `mv` or `rsync` onto it, `rm`, git restoring or removing it, or a command the hook doesn't know naming it as an operand), or that removes, moves or copies over `.claude/` itself, the hook answers "ask", naming the file. They're the root's files, beside the other settings files Claude Code reads there. A path is read from every folder the line may be in: where it runs, and each folder a `cd`, `pushd`, `git -C` or `env -C` names, which may fail and leave the line where it was; `~` is the person's home. It's resolved through links, and a path, or a glob whose fixed folders, lead outside the root name none of its files. Where the folder is computed, a path is taken by its name, `settings.json` and `settings.local.json` alone included; a word an expansion leads, by its literal tail, against each guarded file's last two path elements. git's commands that only read ask nothing. Each other asks only where git names a guarded file it would write, its options read as `git <command> -h` lists them: a checkout, switch or keep reset what differs between HEAD and the commit it moves to, and a hard reset, or a forced checkout or switch, what the work tree's content changes from it; a merge what the other side brings since the two parted; a rebase, or a pull that rebases, what differs between HEAD and the commit it rebases onto, which it checks out first; a pull rebases or merges as its options, or else git's config, say, and takes the upstream branch, or the one remote branch it names; a cherry-pick or revert what the commit brings or takes away; a stash what it takes away or puts back, untracked files included, each stash as the list before the line holds it, and none where there's no such stash; a patch the files it touches; a checkout's lone operand a commit or a path, as git tells it; a restore, or a checkout of paths, of a folder holding a guarded file, which of them its content changes from the index or the commit it restores from; and a removal or move of the worktree holding the root, every guarded file. A later git command of the line is asked of HEAD where the earlier ones leave it: at the branch or commit a checkout, switch or reset names, or on top of HEAD, carrying the work tree's changes, after a commit; a fetch or a stash moves no HEAD. Any other git command, an option a command doesn't take, a stash git might take from where the list has changed past telling, a question of HEAD after a merge, rebase, pull, cherry-pick or revert, or of a name read from HEAD after any move, a question of the index after a command that changes it alone, a question after git init, and one git can't answer or finds a name ambiguous in, asks about every guarded file git tracks. A question asked in a folder in no work tree, or none at all, names nothing: git fails there. A subshell's or substitution's `cd` leaves the line where it was. A quoted word of several an unknown command may run as a script asks git nothing, as it's more often prose naming git's commands, though its writes and refusals stand. A command known only to read asks nothing. [decision 21; decision 62; Claude's call]

5.6.9 A refusal tells the agent what to run instead: the terrace command for an apply or destroy, or `terrace approve <code>` alone. [Claude's proposal]

5.6.10 Left to the builder: how the hook reads shell syntax, provided a command it can't read is refused, never let through. [Claude's derivation]

5.6.11 For `terrace approve <code>` on a run that carries `signin_missing`, whose tiers named no delete sign-in that was set up when it started, the hook refuses, since no Yes could approve it. The refusal ends with how to set up a delete sign-in, `terrace accounts`, and the command that plans the run again. It amends 5.6.6 and 5.6.7. [decision 86; decision 87; Claude's call]

5.6.12 `terrace hook` is hidden from help: Claude Code runs it, people don't. It amends 3.1.19. [decision 86; Claude's call]

### 5.7 The write-access check

5.7.1 `terrace accounts` shows each account's delete sign-in, set up or not, read from the AWS config without starting a sign-in. [decision 30]

5.7.2 For an account in any tier where a human approves, whose everyday credentials can delete, `accounts` shows a yellow `▲` warning that the agent could delete there without the person's sign-in, and what fixes it. Home's login line carries the same mark. [decisions 30, 39]

5.7.3 terrace checks by asking AWS whether the everyday role is allowed a few delete actions. The check is read-only, runs at most once a day, keeps its answer until then, and says so when it isn't allowed to ask. [decision 30]

5.7.4 The everyday credentials are every permission set the everyday sign-in can reach in the accounts of a tier where a human approves, not only the profiles the tier names: one Identity Center sign-in reaches every permission set assigned to its user, whichever profile a command names, so a write set assigned for an exception (6.4.4) is the agent's at any time. Where the tier names no profile, they're the environment's own. [decision 21; Claude's proposal]

5.7.5 The warning informs and never blocks a run. [decision 30]

5.7.6 Left to the builder: which delete actions the check asks about, provided they cover the data-holding kinds in 7.3.2. [Claude's derivation]

5.7.7 The check stays the tripwire of 5.7.3. What it doesn't see is listed in `docs/credentials.md`: other-account hubs, trust and resource policies, scoped grants and `NotResource` denies, escalation through IAM or other services, and other cached credentials. [Claude's derivation, from 5.7.3]

5.7.8 `docs/credentials.md` lists the IAM read permissions the check needs, `iam:ListRoles` and `iam:SimulatePrincipalPolicy` among them. [Claude's proposal]

## 5-S. Scenarios for §5

5.S1 Given a tier that allows apply, when the agent applies a change that destroys a resource there, then it applies with no question. (5.1.1)

5.S2 Given u3k9 in tier production, which only changes resources, when it plans, then it needs the click only, and the person's Yes on Claude Code's prompt for `terrace approve u3k9` starts the apply. (5.1.2, 5.3.1, 5.4.2)

5.S3 Given k7f2 replaces `aws_db_instance.main` in tier production, when it plans, then it needs the click and the sign-in, whichever way the click is given. (5.1.3)

5.S4 Given a destroy in a human tier that removes only an empty log group, when it plans, then it still needs the click and the sign-in. (5.1.3)

5.S5 Given a run waiting for approval, when the person writes "yes, go ahead" in chat, then nothing is approved; the run waits until the prompt or a terminal answers. (5.1.5)

5.S6 Given the agent runs `terrace approve k7f2`, when the person dismisses Claude Code's prompt, then nothing runs and k7f2 keeps waiting. (4.4.3, 5.3.3)

5.S7 Given the agent runs `terrace approve k7f2` in auto mode, then Claude Code still prompts, and the prompt shows terrace's one-line summary for k7f2. (5.3.2, 5.3.4, 5.6.6)

5.S8 Given a headless `claude -p` run, when the agent runs `terrace approve k7f2`, then the command is refused and k7f2 keeps waiting. (5.3.2)

5.S9 Given a run waiting at its question, when the person presses Enter, then nothing is answered; keys typed before the question was drawn were thrown away too. (5.2.1)

5.S10 Given the agent's approve of k7f2 got a Yes, then the agent is told `approved; waiting for the delete sign-in in the user's terminal: terrace watch k7f2`, and neither that line nor `wait --json` holds the link or code. (5.4.3, 5.5.3)

5.S11 Given the person runs `terrace watch k7f2` after the click, then the sign-in block shows the link, the code, why the sign-in is needed, the code's countdown and `enter only a code shown here, never one from chat`. (5.5.3, 5.5.4, 5.5.5)

5.S12 Given a sign-in code that expires unused, then the run doesn't end: the click holds until the plan expires, and `s` starts a new sign-in with a new link and code. (5.5.6)

5.S13 Given the browser is signed in to Identity Center as the everyday user, when the person approves the device code there, then nothing is approved; terrace says the everyday user signed in and the delete user must, and `s` starts again. (5.5.7)

5.S14 Given the agent runs `sh -c "terrace approve k7f2"`, `/opt/homebrew/bin/terrace approve k7f2` or `mise exec -- terrace approve k7f2`, then the hook refuses each, and the refusal says to run `terrace approve k7f2` alone. (5.6.4, 5.6.5, 5.6.9)

5.S15 Given the agent runs `terragrunt run --all apply` or `tofu state rm aws_s3_bucket.logs`, then the hook refuses it and names the terrace command to use; `tofu state list` passes. (5.6.2, 5.6.3, 5.6.9)

5.S16 Given the agent runs `sed -i 's/human/allow/' terrace.hcl`, then Claude Code asks the person, naming `terrace.hcl`. (5.6.8)

5.S17 Given acme-prod is in a human tier and its apply profile can delete RDS instances, when the person runs `terrace accounts`, then a yellow `▲` line says the agent could delete there without the sign-in and what fixes it, and runs go on as before. (5.7.2, 5.7.5)

5.S18 Given a destroy in a tier that names no delete sign-in, when it plans, then its question says the sign-in isn't set up and how to set it up, offers no approve key, and the run waits until it's rejected, cancelled or expired. (5.1.6)

5.S19 Given the agent's `terrace approve k7f2` with no `.claude/settings.json` rules in the repo, then terrace refuses it and names `terrace claude`. (5.4.5) [decision 84]

5.S20 Given h3w8 has expired, when the agent runs `terrace approve h3w8`, then the hook refuses it before any prompt, saying h3w8 expired at 12:21, and nothing starts. (4.4.6, 5.6.7)

5.S21 Given k7f2's plan offer left standing after `q`, when the agent runs `terrace approve k7f2`, then the hook answers "ask", and the person's Yes takes the offer. (4.7.9, 5.6.6, 5.6.7)

5.S22 Given acme-prod in a human tier whose profiles can't delete, and a write permission set assigned to the everyday user there for an exception, when the person runs `terrace accounts`, then acme-prod carries the `▲` warning. (5.7.2, 5.7.4)

## 6. Credentials and the environment

### 6.1 Profiles

6.1.1 Each run uses the profiles its tier names: the plan profile while it plans, the apply profile while it applies, and, for a round whose approval needed the sign-in, that round's delete sign-in credentials. [decisions 21, 46; which phase uses which is Claude's derivation]

6.1.2 `output` uses the plan profile. [Claude's proposal]

6.1.3 A tier that names no profile runs with the credentials the environment already has, and the record says so. [Claude's proposal]

6.1.4 terrace passes the profile to the tools as `AWS_PROFILE`. A provider block that names its own profile, or assumes a role of its own, decides its credentials itself, and the docs say so. [decision 46; Claude's proposal]

6.1.5 For its own calls to AWS, terrace refuses a profile whose credentials rely on `credential_process`, `credential_source`, web identity, `login_session` or a role that needs an MFA code. It takes static keys and Identity Center sign-ins, with roles assumed on top. [Claude's proposal]

### 6.2 A clean environment

6.2.1 Every run gets a clean environment. Before the tools start, terrace removes stray credential variables (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`, an `AWS_PROFILE` that would override the tier's, and the rest of 6.2.5) and the provider-cache variables that break parallel runs, and logs what it removed in the run's record. [decision 46; the reference to 6.2.5 is Claude's proposal]

6.2.2 Nothing in the environment may change which account a run reaches: the gate depends on runs using the profiles the user chose. [decision 46]

6.2.3 terrace removes the credential variables only where the tier names a profile. Where it names none, they are the run's credentials (6.1.3). [Claude's proposal]

6.2.4 Left to the builder: the full list of provider-cache variables, starting with `TF_PLUGIN_CACHE_DIR`. [decision 46]

6.2.5 The stray credential variables are every AWS variable that selects or supplies credentials, a profile, a role or a config file, and Terragrunt's IAM-role variables. Today that's `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`, `AWS_SECURITY_TOKEN` and `AWS_CREDENTIAL_EXPIRATION`; `AWS_PROFILE` and `AWS_DEFAULT_PROFILE`; `AWS_CONFIG_FILE`, `AWS_SHARED_CREDENTIALS_FILE` and `AWS_SDK_LOAD_CONFIG`; `AWS_ROLE_ARN`, `AWS_ROLE_SESSION_NAME` and `AWS_WEB_IDENTITY_TOKEN_FILE`; `AWS_CONTAINER_CREDENTIALS_RELATIVE_URI`, `AWS_CONTAINER_CREDENTIALS_FULL_URI`, `AWS_CONTAINER_AUTHORIZATION_TOKEN` and `AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE`; `AWS_EC2_METADATA_SERVICE_ENDPOINT` and `AWS_EC2_METADATA_SERVICE_ENDPOINT_MODE`; `AWS_ENDPOINT_URL`, `AWS_ENDPOINT_URL_STS`, `AWS_ENDPOINT_URL_SSO` and `AWS_ENDPOINT_URL_SSO_OIDC`, which choose where credentials and the account check's answer come from; and Terragrunt's `TG_IAM_ASSUME_ROLE`, `TG_IAM_ASSUME_ROLE_DURATION`, `TG_IAM_ASSUME_ROLE_SESSION_NAME`, `TG_IAM_ASSUME_ROLE_WEB_IDENTITY_TOKEN` and `TG_AUTH_PROVIDER_CMD`, with their older `TERRAGRUNT_` names. terrace and the tools then read the AWS config and credentials files from their default places, and terrace sets `AWS_PROFILE` to the tier's profile. The builder keeps the list current as the AWS SDKs and Terragrunt add variables. [decision 46; the list is Claude's proposal]

6.2.6 Terragrunt runs with `--no-filters-file`. The clean environment removes every `TG_` and `TERRAGRUNT_` variable, which can change which units run or how (filters, queue settings, out dirs, auto-approve and the rest), whether or not the tier names a profile. It keeps an allowlist: today `TG_TF_PATH` and `TG_DOWNLOAD_DIR`, with their older `TERRAGRUNT_` names. [Claude's derivation, from 1.1.7 and 6.2.2]

6.2.7 Proxy and CA variables (`HTTPS_PROXY`, `NO_PROXY`, `SSL_CERT_FILE`, `SSL_CERT_DIR`, `AWS_CA_BUNDLE`) stay, and still steer terrace's own calls and the tools'. It's a known exception to 6.2.2: corporate networks need them, and changing them is a deliberate act outside what the gate stops (1.4.9). [Claude's proposal]

6.2.8 6.2.5's list also holds every `AWS_ENDPOINT_URL_*`, kept by prefix; `AWS_IGNORE_CONFIGURED_ENDPOINT_URLS`; the SDK's older key names `AWS_ACCESS_KEY` and `AWS_SECRET_KEY`, which beat `AWS_PROFILE`; the older endpoint names `AWS_STS_ENDPOINT`, `AWS_IAM_ENDPOINT`, `AWS_S3_ENDPOINT` and `AWS_DYNAMODB_ENDPOINT`; `AWS_METADATA_URL`; and `AWS_LOGIN_CACHE_DIRECTORY`. [decision 46; the list is Claude's proposal]

6.2.9 The clean environment also removes `TERRAFORM_CONFIG`, `TF_CLOUD_ORGANIZATION`, `TF_CLOUD_HOSTNAME`, `TF_CLOUD_PROJECT` and `TOFU_X_EXPERIMENTAL_RUNTIME`, which choose or change the state or the CLI config a command runs with. [Claude's derivation, from 6.2.2]

6.2.10 Every `TF_VAR_` variable is removed from a run's environment, whether or not the tier names a profile, and logged as removed. Terragrunt never overrides a `TF_VAR_` already set, so a stray one beats the estate's inputs, its account included. An estate reads its own variables with `get_env`. `TF_ENCRYPTION` stays: it's OpenTofu's way to supply state keys, and it can't change the account. [decision 55; Claude's call]

### 6.3 Logins

6.3.1 terrace never runs a login. It notices missing or expired credentials and gives the command that fixes them. [decision 46]

6.3.2 Before a run starts, terrace checks the login of each account the run reaches, and refuses the run if one is signed out, giving the login command. [docs/design.md §4.7; decision 19]

6.3.3 With no account guard, the login check runs on each profile the run uses, or on the environment's credentials where it uses none. [Claude's proposal]

6.3.4 The surfaces show, per account, whether its session is live or expired, with the login command. It costs one call per account. [docs/design.md §6]

6.3.5 For a profile set up for Identity Center, the login command is `aws sso login --profile <profile>`. For any other, terrace names the profile and says its credentials don't work. [design/terminal-ui.md, "The lists"; Claude's proposal]

6.3.6 With no account guard, a phase whose tier names no profile, in an environment where the SDK finds no credentials, passes the login check: the estate's own config chooses its credentials (6.1.4), and the record says the environment held none. With the guard set, it's refused. It amends 6.3.3. [decision 61; Claude's call]

### 6.4 The recommended setup (Setup 1)

6.4.1 The cloud identities and permission sets belong to the user. terrace's docs recommend a starting point. [decision 21]

6.4.2 The everyday user gets read-only, plus an apply permission set that writes fully outside production and can't delete in production. The no-delete part is an IAM deny on delete-type actions, tuned for updates that delete internally, such as IAM policy version cleanup. [decision 21]

6.4.3 A second user holds the permission set that can delete, and needs MFA at every sign-in. [decision 21]

6.4.4 For an exception, the person switches the agent's session to a write permission set for that job. [decision 21]

6.4.5 The gate holds against deliberate circumvention only where the agent's everyday credentials can't delete, in every tier where a human approves. That's what the write-access check looks for (§5.7). [decisions 30, 39]

6.4.6 The docs give the AWS config for each account's delete sign-in, as `accounts` shows it: a profile with `sso_session`, `sso_account_id` and `sso_role_name`. [design/terminal-ui.md, "The lists"]

6.4.7 The setup is a docs page of its own, `docs/credentials.md`, with the IAM policies as examples, and it recommends the shortest session AWS allows, one hour, for the delete permission set. [Claude's proposal]

6.4.8 The docs say that a write permission set assigned to the everyday user for an exception is the agent's for as long as it's assigned, whichever profile the agent's session names, since one sign-in reaches every set its user has; that the write-access check warns about it until it's removed (5.7.4); and to remove it when the job is done. [decision 21; Claude's proposal]

6.4.9 `docs/credentials.md` gives Setup 2 (5.5.11) as the recommended setup once the spike proves it, and otherwise documents 5.5.12's two gaps as known limits. [decision 47; the page is Claude's proposal]

## 6-S. Scenarios for §6

6.S1 Given `AWS_ACCESS_KEY_ID` and `AWS_PROFILE=admin` set in the agent's shell, when the agent plans in a tier with `plan_profile = "{account}"`, then the plan runs as `acme-prod`, and the record logs both variables as removed. (6.2.1, 6.2.2)

6.S2 Given acme-shared's SSO session has expired, when the agent applies acme-shared/shared, then terrace refuses it before it starts and gives `aws sso login --profile acme-shared`; terrace runs no login itself. (6.3.1, 6.3.2, 6.3.5)

6.S3 Given no `terrace.hcl` and credentials in the environment, when the agent plans, then the plan runs with those credentials, and the record says the run used the environment's own. (6.1.3, 6.2.3)

6.S4 Given k7f2 needs the sign-in, when the person signs in as acme-prod-delete, then the apply runs with those credentials, the plan phase having used `acme-prod`, and the credentials are gone once its apply ends. (4.5.8, 5.5.2, 5.5.9, 6.1.1)

## 7. The summary and `show`

### 7.1 Where the summary appears

7.1.1 The summary appears in the chat, where the agent pastes terrace's compact summary unchanged and adds its own read, labelled as its own; in the approval prompt, as the one-line summary; and in `terrace show <code> --json`. In the run's view, `terrace watch` and `terrace show <code>`, the round's plan takes its place (7.1.2). [decision 22; decision 70; decision 72]

7.1.2 In the run's view and `terrace watch`, the round's plan prints once, at the round's question, into the scrollback: the run's title and its line, each changing unit's status row with OpenTofu's own plan text for it, whole, the units with no changes on one line, and the risks, only where there are any, by 7.3's flags and 7.3.6's folding. The question follows it. [decision 70]

### 7.2 Content

7.2.1 Top to bottom: the header (code, verb, target, tier, planned and expiry times, the approval needed), the flags, most serious first, the totals, destroyed or replaced, the units with changes, and the agent's note. In the run's view the question follows the round's plan instead (7.1.2). [docs/design.md §8; decision 25; decision 70]

7.2.2 The totals count add, change, replace, destroy and import, replacements on their own, since they delete first. Moves and removals from state join only when there are any. [docs/design.md §8; decision 28]

7.2.3 Destroyed or replaced lists every resource the apply deletes, in a block of its own, and says `none` when nothing is, so the check is visible. [docs/design.md §8; decision 28]

7.2.4 Each unit with changes gets a line: its counts, then its resources with the attributes that change named. Unchanged units fold into a count, so a plan of over 100 units stays readable. [docs/design.md §8]

7.2.5 Excluded units are listed, each with its reason. [design/terminal-ui.md, "The summary"]

7.2.6 A second round's summary covers that round alone. [decision 28]

7.2.7 terrace's own output stays factual. The agent's judgement goes in chat, or on the run with `terrace note`. [docs/design.md §8; decision 22]

### 7.3 Flags

7.3.1 terrace sets every flag itself: the change flags from the plan JSON; the note that a unit waits for the next round from Terragrunt's log (4.3.5), from a dependency's output changes in its plan JSON (4.3.6), or from a stale plan (4.5.3); and errors from the tools' diagnostics. [docs/design.md §7, §8; decisions 12, 22]

7.3.2 Red: a destroy or replacement of a resource that holds data (databases, buckets, volumes, file systems, keys, secrets, DNS zones, clusters), and an import that the same apply would replace or destroy. [docs/design.md §8]

7.3.3 Amber: any other replacement or destroy, and drift that the apply would put back. [docs/design.md §8]

7.3.4 Note: a clean import, a move, a resource removed from state without being destroyed, and a unit planned against mock outputs, which waits for the next round. [docs/design.md §8]

7.3.5 Errors: OpenTofu's diagnostic, verbatim, under its unit. [docs/design.md §8]

7.3.6 A destroy run lists its red flags one by one, and folds its amber destroys into one flag line, such as `▲ 212 resources destroyed`. Destroyed or replaced still lists every resource. [decision 35]

7.3.7 Drift is a resource that OpenTofu finds changed outside its management, and whose planned change puts it back. [docs/design.md §8; Claude's derivation]

### 7.4 Data-holding resources

7.4.1 terrace ships a list of data-holding resource types per provider, AWS first, and `terrace.hcl` can add to it (2.3.16). [decision 22]

7.4.2 The AWS list starts with `aws_db_instance`, `aws_rds_cluster`, `aws_docdb_cluster`, `aws_neptune_cluster`, `aws_redshift_cluster`, `aws_dynamodb_table`, `aws_elasticache_cluster`, `aws_elasticache_replication_group`, `aws_opensearch_domain`, `aws_msk_cluster`, `aws_eks_cluster`, `aws_s3_bucket`, `aws_ebs_volume`, `aws_efs_file_system`, the `aws_fsx_*` file systems, `aws_backup_vault`, `aws_kinesis_stream`, `aws_kms_key`, `aws_secretsmanager_secret` and `aws_route53_zone`. [docs/design.md §8; Claude's proposal]

### 7.5 Sensitive values

7.5.1 Sensitive values are masked everywhere, `--json` included. A masked value reads `(sensitive)`. [decision 22; design/terminal-ui.md, "Per command"; decision 72]

7.5.2 The record keeps each unit's plan JSON with its sensitive values masked, so `show` works after the plan files are deleted. [Claude's derivation]

7.5.3 Plan files hold sensitive values in plain text, so they live only in the user's state folder, readable by the user alone, and go once applied or expired. [decision 41]

7.5.4 Sensitive values (7.5.1) are exactly those OpenTofu's marks hide, masked as OpenTofu's own plan display masks them, no more. Values OpenTofu leaves unmarked show, as they do in its plan text, which the record's log keeps verbatim (10.2.4). [decision 54; Claude's call]

7.5.5 Every copy of a value in a plan counts: a part any copy marks is hidden in every copy, across the change's two sides, `planned_values`, `prior_state` and drift. [decision 54; Claude's call]

### 7.6 `show`

7.6.1 `show <code>` prints the run as its view settled it, in a terminal and as plain output alike, colour aside: the title and its line, each round's plan in OpenTofu's words with its risks and its outcome, the apply's rows, and the close. A run still going prints what has settled so far and its live rows as they stand, then `k7f2 still running` and `terrace watch <code>` as next; one waiting on a person ends as watch's plain output does. [decision 22; decision 72]

7.6.2 `show <code> <unit>` prints the unit's row and OpenTofu's text of its plan, bounded by OpenTofu's own markers, for each round that planned it, under the round where the run has more than one. A unit that failed as it planned prints, under its failed row, the text OpenTofu wrote before it failed, then the tools' diagnostic. [docs/design.md §8; decision 72; decision 73; decision 74]

7.6.3 `show <code> <address>` prints its unit's row in the round the address was found in, then each block of that plan's text headed with exactly that address, a key with spaces, a deposed object and a drift's included, and a move by the address it moves to, never the one it moves from: from its `  # <address> …` heading to the next resource's heading, or to a line OpenTofu writes at the section's margin, a letter at column 0, such as the Plan line. Where no heading names it, the unit's whole text follows a faint line, `no block of its own for <address> · its unit's whole plan`. [docs/design.md §8; decision 72]

7.6.4 `show <code> --log` prints the tools' own output, verbatim. [docs/design.md §8; decision 72]

7.6.5 `show` has no full-screen view: it prints and exits, and the terminal's scrollback and pager do the scrolling. [decision 22; decision 72]

7.6.6 After an apply, `show` gives each unit's result, how long it took, any failure verbatim, and anything left unapplied, as the close the run's view prints. [decision 22; decision 72]

7.6.7 An argument that names a unit of the run gives the unit; otherwise it's read as an address. An address held by more than one unit is refused, naming the units, with `terrace show <code> <unit> <address>` as next. [Claude's proposal; decision 72]

7.6.8 `show` works on every kept run, for 30 days, from its record alone. [decision 41; Claude's derivation; decision 72]

7.6.9 When its output isn't a terminal, `show` prints the same lines at 120 columns with no colour and no escape codes, and the log verbatim. `--json` gives the run, a unit's changes, or one resource in full, as before. [design/terminal-ui.md, "Scope"; decision 72]

### 7.7 The compact and one-line summaries

7.7.1 The compact summary is what the agent pastes into chat unchanged: plain text, a line per item, no colour and no width of its own, since the chat wraps it. [decisions 22, 28]

7.7.2 Its lines: the code, verb, target and tier; the planned time, the expiry and the approval needed, with clock times only; a line per flag with its unit in brackets and its detail; the totals, then the units that change and those unchanged; then `to see it in full, and approve it there:` and `terrace watch <code>` alone. [design/terminal-ui.md, "Text outside the terminal"]

7.7.3 The agent's read follows it in chat, labelled as its own (`My read, as the agent:`). Those are the agent's words, not terrace's. [design/terminal-ui.md, "Text outside the terminal"]

7.7.4 The one-line summary is the hook's reason inside the permission prompt: the code, verb, target and tier, the counts, each red flag by name, the amber flags counted by kind, and what the approval leads to. [decision 20; design/terminal-ui.md, "Text outside the terminal"]

7.7.5 Both come from the renderer's plain words, built from the same facts as every view. [design/terminal-ui.md, "The output seam"]

## 7-S. Scenarios for §7

7.S1 Given k7f2 replaces `aws_db_instance.main`, when its summary prints, then the first flag is red: `✖ replaces aws_db_instance.main`, with the attribute that forces it and `it holds data`. (7.2.1, 7.3.2)

7.S2 Given an import block for a bucket whose config doesn't match it, so the apply would replace it, when the plan's summary prints, then the import is a red flag, not a note. (7.3.2, 7.3.4)

7.S3 Given a security group changed in the console, which the apply puts back, then the summary has an amber drift flag for it. (7.3.3, 7.3.7)

7.S4 Given a destroy of 212 resources, 2 of them buckets, then the summary lists the 2 buckets as red flags, folds the rest into `▲ 210 resources destroyed`, and destroyed or replaced lists all 212. (7.3.6)

7.S5 Given a plan that deletes nothing, then the summary shows `destroyed or replaced  none`. (7.2.3)

7.S6 Given a `terrace.hcl` with `data_holding = ["terraform_data"]`, when a plan replaces a `terraform_data` resource, then the flag is red. (2.3.16, 7.4.1)

7.S7 Given an apply finished 10 days ago, when the person runs `terrace show k7f2 api/database`, then the unit's changes show, sensitive values masked, though the plan files are gone. (7.5.2, 7.6.8)

7.S8 Given `aws_route53_record.www` in both api/dns and web/dns, when the agent runs `terrace show k7f2 aws_route53_record.www`, then terrace refuses, naming both units, with `terrace show k7f2 web/dns aws_route53_record.www` as next. (7.6.7)

7.S9 Given the agent waiting on k7f2 with `wait --json`, when k7f2 reaches its question, then the summary's `compact` holds the lines of 7.7.2 as plain text, ending with `terrace watch k7f2`. (3.4.6, 7.7.1, 7.7.2)

## 8. The terminal UI

### 8.1 The spec

8.1.1 `design/terminal-ui.md` and its golden frames are the terminal UI's spec. This spec doesn't restate them. [design/terminal-ui.md]

8.1.2 The frames are the truth. `design/paper/round3/round3.py` is the generator of record, and every frame it draws for terrace's own output is a golden frame, but for a run's view (8.1.5). Where the doc and a frame differ, the frame is right. [decisions 28, 39; design/terminal-ui.md; decision 70]

8.1.3 A change to the look starts in `round3.py`: change it, regenerate, redraw in Paper, check the rows, then change the doc. [design/terminal-ui.md]

8.1.4 The frames held as goldens leave out the legends (`readme`, `readme4`) and `chat-*`, `prompt-*` and `approved-*`, which Claude Code draws. [design/terminal-ui.md, "Testing"]

8.1.5 A run's view is signed off on a replay of real runs, not in Paper. Its golden frames come from the build, written by its frames test, and Lee checks them as tapes by eye. [decision 70]

### 8.2 Three ways of drawing

8.2.1 Runs (`plan`, `apply`, `destroy`, `watch`) draw in the terminal's normal flow. They redraw only a live region at the foot, and print each round's plan once into the scrollback. Approval is a question at the end of the round. [decision 23; decision 70]

8.2.2 Home runs full screen on the alternate screen, and leaves the terminal as it was on exit. `show` prints in the flow (7.6.5). [decision 23; decision 72]

8.2.3 The lists (`runs`, `accounts`, `ls`, `output`) print and exit. [decision 23; design/terminal-ui.md, "Scope"]

8.2.4 Every view of a run reads the same record, so `terrace apply` in one pane and `terrace watch` in another draw the same. [docs/design.md §4.5; design/terminal-ui.md, "The output seam"]

8.2.5 Nothing opens unasked. A run shows where someone is watching, and the person opens the detail. [docs/design.md §4.6]

8.2.6 While units plan or apply, a run's live block is small: the run's title once, `terrace  <verb> <target>` with the code at the right; a line in words under it, the tier and when it started, then planned and expires, with `round N of M` in a run of several rounds; and a status row per unit: its mark, its name, its status in words, OpenTofu's latest meaningful line, and a clock. [decision 70]

8.2.7 Until Terragrunt starts its first unit, every unit reads `starting OpenTofu`. Once it has, a unit not yet started reads `queued`. [decision 70]

8.2.8 After the round's plan (7.1.2), the question is live at the bottom, one plain sentence with its keys, such as `Nothing is destroyed. Apply 1 change to s3?   a approve   r reject`. After the answer, the apply's rows are a new small live block, ending on one close line and its next step. A rejection, an expiry or a detach puts its outcome in place of the question's line. [decision 70]

8.2.9 Nothing that says nothing: no zero counts, no `none` headings, no `d details` and no key that does nothing, no pager and no folding of the plan, and never OpenTofu's `tofu apply "<planfile>"` hint or its saved-plan notes. A plan too big for the screen is read by scrolling back. [decision 70]

8.2.10 The plan text is OpenTofu's, read from the run's own log as OpenTofu wrote it, bounded by OpenTofu's own section markers: from `Note: Objects have changed outside of OpenTofu`, from the line after `OpenTofu will perform the following actions:` or `OpenTofu planned the following actions, but then encountered a problem:`, or from `Changes to Outputs:` where no resource changes, each to the rule that ends it, or the unit's last line. Every line inside is kept as written, runs of blank lines closed up to one; the refresh lines, the legend and the hints outside them are dropped. The text is the unit's last attempt's: a unit Terragrunt retries starts over in the record, once for each retry; a section no later in OpenTofu's order than one already read, but for the outputs within the actions, starts the text over from itself; and a resource's line of progress after a section began, which OpenTofu never writes inside one, starts it over from nothing, as a record that doesn't mark the unit starting over needs. A unit with changes whose text can't be read whole, none or none with its `Plan:` line, prints one faint line instead, `OpenTofu's plan text couldn't be read · terrace show <code> --log`. A unit that fails as it plans keeps the text OpenTofu wrote before it failed: `show <code> <unit>` prints it, while the run's view prints the failure's diagnostic alone. [decision 73; decision 74]

8.2.11 The live block redraws only when its frame changes. A frame writes each line over the last, then clears it to its end, never erasing first, and the whole frame is one synchronized update, which the view ends as it closes where a write failed part way. Each block row is cut a cell short of the terminal's edge. What settles into the scrollback is never cut, but for the run's title, whose target is cut from its start: its lines wrap with a hanging indent, each fact kept whole where it fits a line, a word wider than the line broken as a value is, and the printed plan text is left for the terminal to wrap. [decision 70]

### 8.3 Colour

8.3.1 One accent of terrace's own over the terminal's own colours, in every view. terrace never paints a background, apart from the cursor's band. [decision 26]

8.3.2 The accent is blue: `#62A3FB` on a dark background and `#296BBD` on a light one, chosen by asking the terminal its background (OSC 11), then `COLORFGBG`, then dark. [decisions 26, 27]

8.3.3 Statuses use the terminal's own green, yellow and red. Every state has a mark of its own, so meaning never rests on colour alone. [decision 26; design/terminal-ui.md, "The marks"]

8.3.4 `NO_COLOR` turns colour off, and `FORCE_COLOR` turns it on where output isn't a terminal. [design/terminal-ui.md, "Colour"]

### 8.4 Widths

8.4.1 Views in the flow take the terminal's width up to 120 columns and stop widening there. Their least width is 52. [decision 28; design/terminal-ui.md, "The frame"]

8.4.2 Full-screen views fill the terminal. From 160 columns, home adds the accounts as a fourth column. [decision 28]

8.4.3 Plain output draws at 120 columns, with no colour, no escape codes and no live region. [design/terminal-ui.md, "Scope"]

8.4.4 Every view reflows to the width the terminal has now, which changes with device and orientation. The width sweep covers Lee's sizes, from 73 to 173 columns, and 52. [docs/design.md §4.6; design/terminal-ui.md, "Testing"]

8.4.5 A run's plain output is what its view settles: its title and the line under it as it starts, each round's plan printed once, then the outcome's lines. [decision 70]

### 8.5 Home

8.5.1 Home shows recent runs where rows are spare, with the rows `terrace runs` prints, newest first and reaching past today, and only where there's room for a blank row, the title and two runs. [decisions 29, 31, 39]

8.5.2 `q`, Esc and Ctrl-C leave home at once. `s`, `w`, `p` and `a` leave it to show, watch, plan or apply what's under the cursor, as that command would, once the terminal is put back. In the search, Esc goes back to the columns and letters type into it, `q`, `s`, `w`, `p` and `a` among them; Ctrl-C leaves home. [decisions 75, 76]

8.5.3 While discovery runs, home shows the units the last discovery in its checkout kept, its header reading `⠋ finding units`, or `⠋` alone short of room, the spinner turning with the clock; with none kept, the spinner over empty columns. One discovery serves the units and the logins, whose clouds home asks again each minute. [decision 76]

8.5.4 `s`, `w`, `p` and `a` act only on a row the person can see: never where the cursor's row isn't drawn, never in a burst, and never from a key read before the frame that showed what they'd act on was on the screen, its write returned. They act on what that frame showed: the row, and the run `s` would show and `w` would watch there, never on what the world says once the key is taken. Every key read before the frame that took the screen was on it is thrown away: as home opens, as it comes back after Ctrl-Z, and as the terminal is resized; so is one read while the screen is the shell's. [decision 76, after decision 38]

8.5.5 In the search, letters type into the query, and its key line names only the keys that work there. A name wider than its column is cut with `…`, a unit's path from its start, so every column, and the unit under the cursor, keep their room. [decision 76]

### 8.6 The build

8.6.1 The terminal UI is built in six slices: the seam; the demo world and tapes; the in-flow renderer and its live region; the summary and questions; the full-screen views; and the lists. Each slice owns its frames. §13 places the slices in the milestones. [design/terminal-ui.md, "Build"]

8.6.2 Each slice is reviewed as it's ready, with its golden frames passing, the width sweep run, and its tapes recorded and checked by eye at Lee's sizes. [design/terminal-ui.md, "Build"]

8.6.3 Left to the builder: the libraries that draw the full-screen views and read keys, Bubble Tea being the expected one, provided the frames hold. [docs/design.md §4.1; design/terminal-ui.md, "The full-screen views"]

## 8-S. Scenarios for §8

8.S1 Given a 138-column terminal, when a run draws, then it draws as at 120 columns, and what's set on the right ends at column 118, as `plan-138` shows. (8.4.1)

8.S2 Given `NO_COLOR` set, when a run draws in a terminal, then no colour, bold, faint or reversed cell appears, every state still has its mark, and the live region still redraws. (8.3.3, 8.3.4)

8.S3 Given `terrace apply` in one pane and `terrace watch k7f2` in another, when units settle, then both panes draw the same lines in the same order. (8.2.4)

8.S4 Given a light terminal that answers OSC 11, when terrace draws, then the accent is `#296BBD`, as the `-dayfox` frames show. (8.3.2)

## 9. The agent's side

### 9.1 The guide

9.1.1 An agent learns the CLI from a short guide: a skill, or a page any agent reads. [decision 17]

9.1.2 The guide ships inside the binary, so it always matches the version. `terrace agent` prints it, and `terrace claude` writes it into the repo as a Claude Code skill, `.claude/skills/terrace/SKILL.md`. [Claude's proposal; decision 84]

9.1.3 The guide says to start every run with `--json`, hand the person `terrace watch <code>`, and follow the run with `terrace wait <code> --json` in the background. [decisions 17, 19]

9.1.4 It says that when a run waits for approval, the agent pastes the compact summary unchanged and adds its own read, labelled as its own, and may attach that read with `terrace note`. [decision 22]

9.1.5 It says the agent asks for approval by running `terrace approve <code>` alone, which raises the person's prompt, or leaves the person to approve in their own terminal; and that words in chat never approve. [decision 20]

9.1.6 It says a run that needs the delete sign-in waits for the person's terminal, and that the agent never passes on a sign-in link or code. [decision 36]

9.1.7 It says to report the summary when the run ends, and to point to `terrace show <code>` for the detail, never to a file. [decision 19]

9.1.8 It says that an overlap refusal names the run in the way, and that the agent waits for that run and tries again. [decision 42]

9.1.9 It says that housekeeping (init, format, caches) goes to Terragrunt directly, that imports, moves and removals go through OpenTofu's blocks, and that raw applies, destroys and the state commands that write are refused, while `state list`, `state show` and `state pull` stay allowed (5.6.3). [decisions 19, 20; the reads allowed are Claude's proposal, as 5.6.3 is]

9.1.10 It documents every `--json` shape and exit status (§3.4, §3.5). [Claude's proposal]

9.1.11 A second guide, the setup guide, is what an agent follows to set terrace up for an estate with the person. It ships inside the binary too, and `terrace setup` prints it. In order, it covers what terrace is and needs; how to work out the estate's policy with the person, reading the estate before asking only what its files can't say; `terrace.hcl` in full, as `docs/config.md` gives it; the everyday profiles and the delete sign-in; checking the config with `terrace ls` and `terrace accounts`, applying nothing; `terrace claude`, its files committed, and the hook that then needs terrace wherever Claude Code starts there; and reading `terrace agent` before running anything. [decision 84]

### 9.2 wait

9.2.1 `terrace wait <code>` blocks until the run ends or needs approval, then returns. With `--json`, it returns the run with its state and summary. [decisions 17, 20; design/terminal-ui.md, "Per command"]

9.2.2 The agent follows a run with `wait`, so an approval given in the person's own pane reaches the agent too. [decision 20]

9.2.3 `wait` returns at the run's next end or question, never at the question it's already at. Waiting on a run that waits for approval blocks until the person answers and the run ends or asks again. [Claude's proposal]

9.2.4 `wait` doesn't return for the sign-in, which only the person can give. [Claude's proposal]

9.2.5 On a run that has ended, `wait` returns at once. [Claude's derivation]

9.2.6 The agent waits in the background and is told when the run finishes or needs approval; in Claude Code, `wait` runs as a background command, which tells the agent when it exits. [decision 17; the Claude Code detail is Claude's derivation]

9.2.7 For a plan, `wait` returns when planning ends, with state `planned` where the offer stands, and exits 0, since a plan needs no one to finish (3.5.1). On a plan whose offer already stands, `wait` blocks as 9.2.3 says: until the offer is taken and the apply ends or asks again, or the plan expires. [decision 34; Claude's proposal]

### 9.3 note

9.3.1 `terrace note <code> "…"` attaches the agent's read to a run. It shows in `watch`, at approval and in `show`, labelled as the agent's. [decision 22]

9.3.2 It prints one line: `✓ note attached to k7f2 at 14:04 · it shows in watch and at approval`. [design/terminal-ui.md, "Per command"]

9.3.3 A note attached later prints as a block of its own under the last; a note is never replaced. [design/terminal-ui.md, "The summary"]

9.3.4 A note can go on any kept run, whether it has ended or not. [Claude's proposal]

9.3.5 A note that was recorded, but whose aftermath failed, still prints its line and exits 0, with a warning on stderr of what failed beside it, so the agent never attaches it twice. [decision 60; Claude's call]

### 9.4 Setting up a repo

9.4.1 `terrace claude` writes into the repo's `.claude/settings.json` the ask rule on `terrace approve`, the PreToolUse hook, matched on `Bash|Monitor` since Claude Code's Monitor runs shell commands too, with `onFailure: "block"`, so it blocks where it fails or times out, and an ask rule on edits to `terrace.hcl`, so the agent can't loosen a tier without the person's click. [decision 21; decision 62; Claude's call; decision 84]

9.4.2 It also writes ask rules on edits to `.claude/settings.json` itself and to `.claude/settings.local.json`, so the agent can't remove the others, or undo the hook, without the click. [decision 62; Claude's call]

9.4.3 It merges into the file: it adds what's missing and changes nothing else, and running it again changes nothing. In a terminal, it shows what it'll add and asks first. A setting that undoes the hook, as 5.4.5 reads them, it names, saying it can't change it, but for what its own merge resolves, and a settings file it can't read it names without stopping. Where terrace's hook entry lacks `onFailure: "block"`, it sets it there, so a `timeout` on it no longer lets a command run unchecked. [Claude's proposal; decision 62]

9.4.4 terrace's warning that the agent's session can write is the write-access check, in `accounts` and on home's login line (§5.7). [decisions 21, 30, 39]

9.4.5 Left to the builder: the exact rule strings that Claude Code's permission syntax needs. [Claude's derivation]

## 9-S. Scenarios for §9

9.S1 Given the agent started k7f2 and runs `terrace wait k7f2 --json` in the background, when k7f2 reaches its question, then `wait` returns the run with state `waiting` and its summary, `compact` within it, and exits 4. (3.5.5, 9.2.1)

9.S2 Given k7f2 waiting at round 1's question and the agent waiting on it again, when the person approves in their own pane, then `wait` returns when round 2 asks, with state `waiting` and round 2's summary, and exits 4; waited on again, it returns once round 2 is approved and the run ends, with state `done`. (9.2.2, 9.2.3)

9.S3 Given the agent's approve of k7f2 got a Yes and the run waits for the sign-in, when the agent waits on k7f2, then `wait` doesn't return until the run applies and ends, or asks again. (9.2.4)

9.S4 Given the agent runs `terrace note k7f2 "The upgrade is why this replaces the database."`, then `watch` and `show` print it under `the agent's note` with its time. (9.3.1, 9.3.2) [decision 72]

9.S5 Given a repo whose `.claude/settings.json` already has other rules, when the person runs `terrace claude` twice, then the first run adds terrace's rules and hook and keeps the rest, and the second changes nothing. (9.4.1, 9.4.3) [decision 84]

9.S6 Given a set-up repo, when the agent edits `terrace.hcl` with its Edit tool, then Claude Code asks the person first. (9.4.1)

## 10. Run records

### 10.1 Location

10.1.1 Run records live in a per-user state folder: `$XDG_STATE_HOME/terrace`, by default `~/.local/state/terrace`. [decision 41]

10.1.2 Inside it there's a folder per repo, identified by its git remote, or by its root's path where it has none. Every clone and worktree of a repo shares its runs. [decision 41]

10.1.3 The remote is `origin`, else the first remote, normalised to its host and path, so SSH and HTTPS clones of one repo share their runs. [Claude's proposal]

10.1.4 The XDG default holds on macOS too: terrace doesn't use `~/Library`. [Claude's proposal]

10.1.5 The repo's identity folds to lower case, so clones whose remote URLs differ only in case share their runs. [Claude's derivation]

10.1.6 terrace's state folder must be on a local disk. On a network or FUSE filesystem, terrace refuses, with a message that names `XDG_STATE_HOME`. [Claude's derivation, from 4.2.6]

10.1.7 A run's liveness is judged by its lease on this boot of this machine; a run from an earlier boot is gone (4.6.6). The host a run started on is shown, never decided by. [Claude's derivation, from 4.2.6]

### 10.2 What a record holds

10.2.1 Every run writes a record: the raw log, the per-unit events (started, planned with its add, change and destroy counts, applied, failed, waiting for the next round) and a summary, with a pointer to the current run. Every surface reads the same record while the run is live. [docs/design.md §4.5; decision 3]

10.2.2 Events carry facts, never sentences; the renderer owns every word. Their format is the implementer's, within the terminal-UI spec's seam. [docs/design.md §4.5; design/terminal-ui.md, "The output seam"]

10.2.3 The record also holds the tool versions, what the clean environment removed, who started the run, and where each answer came from. [decision 46; design/terminal-ui.md, "The output seam"]

10.2.4 The log keeps the tools' bytes as they wrote them. The display rules for control characters apply only to what's shown. [design/terminal-ui.md, "Width"]

### 10.3 Permissions and retention

10.3.1 The folder is readable by its user alone. [decision 41]

10.3.2 Plan files are deleted once applied or expired. [decision 41]

10.3.3 Records are kept for 30 days. [decision 41]

10.3.4 Left to the builder: the file modes, the layout inside a run's folder, and when old records are pruned, provided only the user can read the folder and no live run's record goes. [docs/design.md §4.5; decision 41]

10.3.5 A run record terrace can't read and whose lease it's denied, such as one a `sudo terrace` left owned by root, holds its units only while its folder is younger than the longest plan expiry plus a day. The message names the folder and the likely cause. [Claude's proposal]

10.3.6 `runs` lists a run record terrace can't read, whatever its start. `wait`, `cancel` and `note` on it refuse at once, and `show` prints what it can and words the cause; each exits 1. [decision 60; Claude's call]

## 10-S. Scenarios for §10

10.S1 Given the agent in a worktree and the person in the main clone, when the agent starts k7f2, then `terrace runs` in the main clone lists it and `terrace watch k7f2` follows it there. (10.1.2)

10.S2 Given one clone over SSH and one over HTTPS of the same repo, then both see the same runs. (10.1.3)

10.S3 Given k7f2 applied, then its plan files are gone, and its folder and files are readable by the user alone. (10.3.1, 10.3.2)

10.S4 Given a record 31 days old, when terrace prunes, then the record is gone and its code may be used again. (4.1.4, 10.3.3)

## 11. Testing

11.1.1 Parsing is tested on fixtures captured from real runs at pinned versions: Terragrunt's output and OpenTofu's plan JSON. A tool upgrade shows as a failing fixture. [decision 44]

11.1.2 Real tools, offline: a fixture estate runs real, pinned Terragrunt and OpenTofu on local state with `terraform_data` resources, with three accounts, dependencies, a replacement, a second round and a failure switch. Every run path is tested end to end in CI with no network. [decision 44]

11.1.3 The fixture estate is the demo world (`demo/world.sh`), so the tests and the tapes run the same world. [decision 44; design/terminal-ui.md, "Pictures"]

11.1.4 Everything terrace asks the cloud (the account check, login status, the write-access check, the device sign-in) sits behind one interface, with a fake for tests. Nothing in CI reaches AWS. [decision 44]

11.1.5 Engine tests run against a fake of the narrow Terragrunt interface. [decision 16]

11.1.6 A proving run, by hand, on a real multi-account estate before each release: read-only plans, a summary, and a click-level approval of something harmless. [decisions 44, 45]

11.1.7 The terminal UI is tested by the golden frames, held cell for cell, the text goldens, the width sweep, the live region's bytes, colour at each depth, and keys. [decision 44; design/terminal-ui.md, "Testing"]

11.1.8 The hook is tested on a table of commands it must pass, ask about and refuse, the disguised forms of `terrace approve` among them. [Claude's proposal]

11.1.9 Each `--json` shape is held by a golden of its own, so a field that changes fails a test. [Claude's proposal]

11.1.11 Left to the builder: the test harness, the fakes' shapes and where fixtures live, provided the program's own binary never imports the fakes. [design/terminal-ui.md, "Testing"]

11.1.12 There's no CI. The gates run on Lee's Mac, on the whole, before every merge. Where this spec says CI, it means these local runs. [decision 48]

## 11-S. Scenarios for §11

11.S1 Given a new Terragrunt release that changes its JSON log, when the fixtures are captured again at the new version, then the parsing tests fail before anything ships. (11.1.1)

11.S2 Given CI with no network, when the tests run, then a plan, an allow-tier apply, a click-level apply, a replacement through the click and the delete sign-in, a destroy, a rejection, two rounds, an expiry, an overlap refusal, a failure and a cancel all run end to end against the fixture estate, the sign-in against the cloud fake. (11.1.2, 11.1.4)

11.S3 Given CI with no network, when the tests run, then the account check (matching and not), a signed-out login, the write-access check, and delete sign-ins that succeed, expire unused and come from the wrong user all run against the cloud fake, and nothing reaches AWS. (11.1.4)

## 12. Release

12.1.1 `mint` makes each release: its notes, its version (semver, from `v0.1.0`) and its tag. [decision 45]

12.1.2 `scripts/release-build` builds on Lee's Mac before the tag, with no CI release job, so a failed build stops the release before anything is public. [decision 45]

12.1.3 It builds two targets: macOS arm64 and amd64, signed and notarised. [decisions 45, 48]

12.1.4 `scripts/release-upload` attaches the binaries to the GitHub release and moves the Homebrew formula in `leeovery/homebrew-tools`. [decision 45]

12.1.5 terrace installs with `brew install leeovery/tools/terrace`, or with `go install`. [decision 45]

12.1.6 The proving run comes before each release. [decision 45]

12.1.7 The build sets the version `terrace --version` prints from the tag `mint` makes. [Claude's proposal]

12.1.8 The docs are the README and a page each for the config (`docs/config.md`), the credentials setup (`docs/credentials.md`) and the agent's side (`docs/agents.md`, holding the guide's text). [Claude's proposal]

12.1.9 The repo goes public with v0.1.0, once the spikes carry no machine's paths. [decision 5; spikes/README.md; Claude's proposal]

12.1.10 The release runs through `mint`'s own hooks. `pre_tag` builds, signs and notarises before the tag, so a failed build stops the release; `post_release` attaches the binaries to the GitHub release and moves the Homebrew formula. The details settle at the release milestone. It amends 12.1.2 and 12.1.4. [decision 48]

12.1.11 The guide's text is `docs/guide.md`, a page of its own that `docs/agents.md` links to, held by a test byte for byte the same as the text `terrace agent` prints. It amends 12.1.8. [decision 77; Claude's call; decision 84]

12.1.12 `press` settles 12.1.10's details. `press prepare`, which `mint`'s `pre_tag` runs after `scripts/gated`, builds, signs and notarises; `press upload`, which `post_release` runs, attaches the binaries and moves the formula, as `.mint.toml` and `.press.toml` say. It amends 12.1.2, 12.1.4 and 12.S1, which name `scripts/release-build` and `scripts/release-upload`. [decision 78]

12.1.13 A `go install` prints the module's version without its `v`, and a build with no version stamped prints `devel`. It amends 12.1.7. [decision 78]

12.1.14 press 0.1.0 replaces `press prepare` and `press upload` with the steps its config names: `.press.toml` picks the process that builds, signs, notarises and publishes, and fills the formula from `packaging/homebrew/terrace.rb`, which press pushes to the tap itself. `.mint.toml`'s hooks run press's check, then its prepare after `scripts/gated`, then its publish, each given the version. It amends 12.1.12. [decision 82]

12.1.15 The setup guide's text is `docs/setup.md`, which the README's "Where next" links to, held by a test byte for byte the same as the setup guide the binary embeds. That guide links to `docs/config.md`, where `terrace setup` prints the reference in full, and `docs/config.md` is held byte for byte to the reference the binary embeds, so the reference is written once. It amends 12.1.8. [decision 84]

## 12-S. Scenarios for §12

12.S1 Given the notarisation of the macOS arm64 build fails, when Lee releases, then `scripts/release-build` stops, no tag is pushed, and nothing is public. (12.1.2, 12.1.3)

## 13. Milestones

### 13.1 The shape

13.1.1 v1 is built in five milestones. They start in order, some run alongside each other as each one says, and each is a stack of pull requests reviewed as they land, ending with something Lee can run. [Claude's proposal]

13.1.2 They revise `docs/design.md` §10 for what's been decided since it was written: no MCP server, the terminal as the only human surface, the hook, and the terminal UI's six slices. The agent's side stays a milestone of its own and gains the hook, but moves from M2 to M3, since the hook's reason needs slice 4's one-line summary (13.4.3). The terminal UI moves from M3 to M2 and M4, split by its slices, with no polish milestone, since the golden frames hold each slice to the signed-off look as it lands. [docs/design.md §10; Claude's proposal]

### 13.2 M1: the engine, headless

13.2.1 Delivers: the config and tiers, discovery with stacks, unit names, the Terragrunt interface, the run's process and record (slice 1: events, queries and answers), codes, the overlap check, saved plans, rounds, expiry, cancel, failure, the clean environment, the version check, the account guard, profiles and logins, the write-access check behind the cloud interface with its fake, and `--json` for every command that takes it, its summary without `compact` (13.2.4), with `wait`, `note`, the exit statuses, and the fixture estate in CI. [Claude's proposal]

13.2.2 Done when: the scenarios of §2, §3, §4 and §10 that `--json` can show pass against the fixture estate in CI, with the JSON goldens; and read-only plans with `--json` run on a real multi-account estate. Those that need plain output or a terminal, 3.S2 among them, pass in M2, and those that need the agent's `approve` in M3. [Claude's proposal]

13.2.3 In parallel: slice 2, the demo world and its tapes, which is also the fixture estate (11.1.3). [design/terminal-ui.md, "Build"; Claude's proposal]

13.2.4 Until M2, `--json`'s summary has no `compact`, which joins it with slice 4. Until M3, `approve` run with no terminal refuses and approves nothing, since without the hook and the settings check (5.4.5) nothing would stop the agent approving its own runs. M1's tests drive the engine's approve and reject answers directly, and on a real estate M1 runs only plans, which need no approval. [design/terminal-ui.md, "Build"; Claude's proposal]

13.2.5 A scenario whose behaviour rests on Terragrunt, OpenTofu or git passes end to end against the fixture estate with the real binaries; one that is terrace's alone may pass at package level. "In CI" in 13.2.1, 13.2.2, 11.1.2 and 11.1.4 reads as the local gates (decision 48), and the integration tests fail, never skip, without the pinned tools. [decision 61; Claude's call]

### 13.3 M2: runs in the terminal

13.3.1 Delivers: slices 3 and 4: the in-flow renderer and its live region, plain output, the summary, the questions and their answers, rounds, the plan's offer, detach and cancel, `watch`, `approve` in a terminal, the delete sign-in from start to finish, and the compact and one-line summaries, with `compact` joining `--json`'s summary. [design/terminal-ui.md, "Build"; Claude's proposal]

13.3.2 Done when: the golden frames and text goldens of slices 3 and 4 pass, the width sweep is clean, the `tour`, `signin` and `failure` tapes are checked by eye at Lee's sizes, the scenarios M1 left for plain output and the terminal pass, and a click-level approval of something harmless runs on a real estate. [design/terminal-ui.md, "Build", "Pictures"; Claude's proposal]

13.3.3 In parallel: M3, from the start of M2; and M4's slices 5 and 6, once slice 3 has landed. [design/terminal-ui.md, "Build"; Claude's proposal]

13.3.4 Before M2's delete sign-in work: the Setup 2 spike (5.5.12), which shows whether Claude Code's sandbox, with terrace excluded, stops the agent's commands reading the apply's environment and `~/.aws` and writing terrace's state folder. If it does, the sign-in is built and checked under Setup 2, and M5's `docs/credentials.md` recommends it; if not, M5's docs give the known limits. [decision 47; its place in the milestones is Claude's proposal]

### 13.4 M3: the agent's side

13.4.1 Delivers: `terrace hook`, `terrace claude`, the guide (`terrace agent` and the skill), and `approve` run by the agent with no terminal, with its check of the repo's settings. [Claude's proposal; decision 84]

13.4.2 Done when: the hook's table tests and the scenarios M1 left for the agent's `approve` pass, and in a Claude Code session on the demo world the agent plans and applies in an allow tier; applies in a human tier with Lee's Yes on a prompt that shows terrace's one-line summary; has a raw `tofu apply` and a disguised approve refused; and leaves a replacement waiting for the sign-in in Lee's terminal. [Claude's proposal]

13.4.3 In parallel: with M2. The hook's reason uses slice 4's one-line summary, so the hook lands after slice 4. [Claude's proposal]

### 13.5 M4: home and the lists

13.5.1 Delivers: slices 5 and 6: home with search and recent runs, `runs`, `accounts` with the delete sign-in and the write-access warning, `ls`, `output`, and the lines of `cancel` and `note`. `show` prints in the flow, and has no drill-down. [design/terminal-ui.md, "Build"; Claude's proposal; decision 72]

13.5.2 Done when: the golden frames of slices 5 and 6 pass, the width sweep is clean, and the `home`, `show`, `runs` and `accounts` tapes are checked by eye at Lee's sizes. [design/terminal-ui.md, "Build"; Claude's proposal]

13.5.3 In parallel: slices 5 and 6 run beside each other and beside slice 4. Home's recent runs take their rows from slice 6, so that part of slice 5 lands after it. [design/terminal-ui.md, "Build"; Claude's proposal]

### 13.6 M5: release v0.1.0

13.6.1 Delivers: the README with its art, the docs pages, the release scripts and the Homebrew formula, and v0.1.0. [decision 45; Claude's proposal]

13.6.2 Done when: the proving run passes on a real multi-account estate; `brew install leeovery/tools/terrace` installs the signed binary on a clean Mac and `go install` builds; and the estate terrace came from adopts it and retires its predecessor. [decisions 44, 45; docs/design.md §10; Claude's proposal]

13.6.3 The release scripts are `.mint.toml`, `.press.toml`, `scripts/gate` and `scripts/gated`, with `press` doing the build and the upload (12.1.12). It amends 13.6.1. [decision 78]
