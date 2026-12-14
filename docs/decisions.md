# Decision log

Every design decision, newest at the bottom. Each entry records the date, the context, what was decided, why, and what else was considered. A reopened or superseded decision keeps its entry; the new decision gets its own entry pointing back.

Entries 1–11 were consolidated on 20 October 2026 from discussions between Lee and Claude between 1 and 15 October. From here on, decisions are logged as they are made.

---

## 1. Keep the layer thin

**Date:** 2026-10-01 · **Status:** agreed

**Context.** terrace's predecessor, a TypeScript wrapper inside one estate's repo, had drifted into reimplementing Terragrunt: saved plan bundles for whole folders and a `deploy` command that walked the dependency graph by hand. Both failed while building a production account (see design §2). Lee: "we don't want to redo what Terragrunt does for us. It was just meant to make things safer and accessible to you via MCP / CLI."

**Decision.** terrace builds the command, runs it, records it and applies policy. Terragrunt orders units and passes outputs; OpenTofu binds plans to state. terrace reimplements neither.

---

## 2. One command path: a unit is a folder of one

**Date:** 2026-10-02 · **Status:** agreed

**Context.** Lee: "my hesitation on the tooling is how it will be different for 1 item vs a folder. It should be the same really."

**Decision.** Every verb runs as `terragrunt run --all <verb>` from the target directory, whether the target is one unit or a folder of many.

**Considered.** Saved plans for single units and `run --all apply` for folders (proposed 1 October). Rejected because the two paths behave differently.

---

## 3. Every run is a shared record

**Date:** 2026-10-02 · **Status:** agreed (location and format open: design §4.5)

**Context.** The original reason for the tooling: when Claude ran Terraform, Lee couldn't easily watch it, and vice versa. Lee's requirements: "shared surfaces (CLI + MCP = same engine), can plan and both of us can see the results, same with apply, and applying is safe."

**Decision.** Every run, from any surface, writes a record (raw log, per-unit events, summary) that every surface can follow live, built from Terragrunt's `--log-format json` and `--report-file`.

---

## 4. Production needs a human; MCP cannot approve

**Date:** 2026-10-02 · **Status:** agreed in principle (mechanics open: design §9)

**Context.** The predecessor let an agent apply production by echoing the target name back as a confirmation token. That's behavioural, not a gate.

**Decision.** Where a tier needs a human, only a person approves: `y/N` at a real terminal, or Approve in the human surface. MCP plans but has no approve command. The docs recommend an agent permission rule blocking shell access to `terrace apply` and `terrace destroy`, because terrace can't stop an agent with unrestricted shell access running the binary itself.

---

## 5. A standalone, open-source tool

**Date:** 2026-10-02 · **Status:** agreed. Private repo while it's built (2026-10-20)

**Context.** Lee: "let's build this as a standalone tool … I will open source it and it can be used on any system. Do we need to think about this as not everyone lays out their infra like me."

**Decision.** terrace is its own project: MIT licence, on Lee's personal GitHub (`leeovery/terrace`), private until it's ready. Lee proves it on a real multi-account Terragrunt estate, but it's not built for that estate, so nothing specific to it goes in this repo.

---

## 6. Go

**Date:** 2026-10-02 · **Status:** agreed; reaffirmed 2026-10-29, once terrace was standalone and Linux and outside contributors mattered more

**Decision.** The binary is Go: engine, CLI and terminal UI, and MCP server in one.

**Why.**
- Terragrunt, OpenTofu and Terraform are Go, so libraries for their plan JSON and HCL exist already (terraform-json, hcl/v2).
- A single static binary per platform, released through goreleaser and Homebrew.
- An official MCP Go SDK (v1.8.0 at the time, actively maintained).
- Bubble Tea, the standard Go terminal-UI library.

**Considered.**
- **TypeScript compiled with Bun.** It would reuse the predecessor's code and match the Claude Code mod's language, but the binaries are much larger and it's a less natural fit for infrastructure people.
- **Rust.** No advantage here.

---

## 7. Discovery from Terragrunt, no layout assumptions

**Date:** 2026-10-02 · **Status:** agreed

**Context.** Other people's repos aren't laid out like Lee's `account/env/project/region/unit` tree.

**Decision.** terrace asks Terragrunt what the repo contains (`terragrunt find --json --dependencies --dag`) and builds everything from that: the target browser, tier matching and run progress. Policy comes from config (entry 9), not from directory names.

---

## 8. The name: terrace

**Date:** 2026-10-02 · **Status:** agreed

**Context.** The first shortlist named the safety model: spotter, countersign, twokey, preflight, then belay and crosscheck. Lee rejected them: "What is this tool? It sits on top of Terragrunt, right? And below that Terraform? It's nothing without them. So should we own that in the name somehow?"

**Decision.** `terrace`: terra plus a level built on top, and a terrace is a tier cut into a hillside, which is what the safety tiers add. `terrace plan …` reads well. It was free on Lee's GitHub and in Homebrew.

**Constraint.** Never "Terraform" or "Terragrunt" in the name: Terraform is HashiCorp's trademark, and Terragrunt is Gruntwork's product name. The `terra-` prefix is common practice (Terratest, Terramate, Terrateam, Terrakube).

**Considered.** sarge (grunts do the work, the sergeant signs off), gruntle, tgx (clashes with Telegram X).

---

## 9. Configuration: HCL, tiers that match units

**Date:** 2026-10-03 · **Status:** agreed

**Decision.** A `terrace.hcl` at the repo root, found by walking up. Tiers match units, not targets, so a folder run takes the strictest setting per verb across its units. The first matching tier wins. Each verb takes `allow`, `human` or `never`. A tier can add plan arguments. A `default` block covers units no tier matches. The account guard reads the expected account ID from the tree. Details in design §5.

**Why HCL.** Anyone using terrace already writes HCL; `terragrunt hcl format` formats it; labelled blocks fit the schema; `hcl/v2` decodes it.

**Considered.** YAML, for editor autocomplete through JSON Schema. Not enough to justify a second config language in an HCL repo.

---

## 10. Zero config is strict

**Date:** 2026-10-03 · **Status:** agreed

**Decision.** With no config: plan and output run anywhere; apply and destroy need a human everywhere, so MCP can do neither; there's no account pre-flight. A missing config ends up too strict, never too loose. A fresh install still gets live runs, shared records and agent plans immediately.

---

## 11. Two backends: Terragrunt, then plain OpenTofu/Terraform

**Date:** 2026-10-03 · **Status:** agreed

**Context.** Lee asked whether terrace needs Terragrunt at all, since working with plain OpenTofu/Terraform might be better. Lee's own estate does need it: generated backends and providers, the account/environment hierarchy, dependency blocks between 136 units, per-environment module versions. OpenTofu still can't run many root modules in dependency order and pass outputs between them. But plain OpenTofu/Terraform users are the bigger audience.

**Decision.** The engine sits behind a backend interface from day one. Terragrunt is the first backend, proven on Lee's estate. Plain OpenTofu/Terraform is its own milestone before v1: one root per apply, with discovery by backend block or lock file. That milestone starts with a spike repo, to get a feel for how plain repos are structured. Lee keeps Terragrunt for his own estate.

**Also (2026-10-03): Terragrunt Stacks.** Lee asked whether moving to Stacks would help. Probed on 1.1.6 (`spikes/stacks-probe/`): it makes little difference to terrace, which runs `terragrunt stack generate` before discovery and then treats a stack as a folder. Whether Lee's estate migrates to Stacks is that estate's decision, not terrace's.

---

## 12. What an approval binds to

**Date:** proposed 2026-10-03, discussed 2026-10-15, agreed 2026-11-03 · **Status:** agreed

**Proposal.** Tiers that need a human apply exactly the saved plans behind the summary that was approved. Units planned against mock outputs, or against outputs that change during the run, are re-planned in rounds and approved again. Stale or expired plans (one hour by default, configurable per tier) are re-planned and approved again. Other tiers run `run --all apply`. Plan files are deleted after the apply. Full reasoning in design §7.

**Lee (2026-10-15).** "That does feel like the right choice to me." Lee won't read raw plans, and wants the agent to present each apply's impact clearly (design §8). If state and the real infrastructure haven't changed, applying the saved plan or a fresh one should make no difference. Lee sees the saved plan as probably the safe and simpler choice, because it's more deterministic.

**Analysis (2026-10-15).** It matters in one place: with a saved plan, the approved summary and the apply come from the same file. OpenTofu already refuses stale plans, and the plan file pins its configuration, providers and data source results. The remaining gap, real resources changing after the plan, is what the expiry covers.

**Lee (2026-11-03).** Agreed, including that tiers which don't need a human never ask: "I don't want to be asked when we're building out infrastructure in dev." How an approval is given is a separate decision.

---

## 13. The human surface, reopened

**Date:** 2026-10-20 · **Status:** open

**Context.** Until now the human surface was a Claude Code mod (design §4.6), spiked on 2 October. Lee raised:
- a Mac app might suit better, with agents still driving terrace over MCP
- people who use other agents, or no agent, get nothing from a Claude Code mod
- a mod adds context to every session it loads into, so it would probably install per project

To be settled in the fresh pass over the design.

---

## 14. Plain OpenTofu/Terraform: one root per run, and terrace never orchestrates

**Date:** 2026-10-29 · **Status:** agreed. Refines entry 11.

**Context.** In the fresh pass, Lee asked whether supporting plain OpenTofu/Terraform would push terrace into recreating Terragrunt wherever Terragrunt is missing, and whether terrace expects a directory structure. Lee's own estate stays on Terragrunt for its DRY features, Stacks among them.

**Decision.**
- A plain run is one root module. terrace never orders roots, passes outputs between them, generates backend, provider or variable config, or holds per-environment wiring. A repo that needs those needs an orchestrator. Today that's the Terragrunt backend; another orchestrator, Terramate for example, would be another backend, not new behaviour in terrace.
- terrace expects no directory structure. With Terragrunt, Terragrunt decides what a unit is. With plain, a unit is the root a run targets.
- terrace doesn't run `init` in plain roots, because init often takes per-environment arguments. It refuses an uninitialised root and prints the command to run.
- A plain run has no folders and no mock outputs, so it needs no re-plan rounds.

**Why.** terrace's three jobs, policy, the human gate and shared runs, all work on a single root. What Terragrunt adds sits between roots and around them, and that's where terrace stops.

**Considered.** Asking plain repos to put an empty `terragrunt.hcl` in each root, so terrace would only need one backend. On Terragrunt 1.1.6, Terragrunt copied the root into `.terragrunt-cache` and ran it there, which broke relative module sources such as `../../modules/thing`, the most common plain layout.

**Native alternatives, checked 2026-10-29.**
- Terraform Stacks went GA in September 2025, but deployments run only in HCP Terraform. The CLI can validate a stack locally, but deployments don't run there.
- OpenTofu has no multi-root orchestration. Its open proposal on the subject, from May 2025, leans towards letting large single configurations stay large, with subgraphs and partitioned state, rather than coordinating many roots. It has no design yet.

**Open, for the plain milestone's spike.**
- How a plain run identifies its environment: the path, the selected workspace, or, for roots switched by `-var-file` and `-backend-config`, the state location.
- How terrace lists candidate roots for browsing.

---

## 15. Why terrace is still worth building

**Date:** 2026-10-29 · **Status:** agreed

**Context.** In the fresh pass, Lee asked what terrace adds over the agent running Terragrunt directly. Lee's first tooling, built years ago, existed so he didn't have to recall Terragrunt's and OpenTofu's verbose syntax. The MCP server came later, because the agent couldn't drive a tool that needed a terminal. Both reasons matter less now that the agent drives most runs.

**Decision.** Build it. The agent drives most runs and reports back. Lee can still browse, plan and apply from a surface. Environments such as production are protected mechanically: an apply there needs Lee's approval, and the agent has no way to give it.

**Why.** Four things the agent running Terragrunt directly can't give:
- policy that depends on which units a command touches, not on the command's text
- an approval the agent can't give, tied to the exact plan Lee reviewed
- one live view of every run, whoever started it
- the same risk flags on every plan, whichever agent is driving

**Considered.** Blocking the agent from applying at all, with Lee running every apply himself. It keeps most of the safety for free, but loses three things: the agent's applies in tiers where they're safe, the shared live view, and the approval's tie to the reviewed plan.

---

## 16. Terragrunt only for v1

**Date:** 2026-10-29 · **Status:** agreed. Replaces the plain backend's place in the plan of work (entries 11 and 14).

**Context.** Lee won't use plain OpenTofu/Terraform: Terragrunt is easy to set up and encourages a better structure, especially with Stacks. A plain backend would never be tested on a real estate, and its hard parts (environments chosen by workspace or arguments, finding roots, `init`) would add config concepts for users terrace isn't serving yet.

**Decision.**
- v1 supports Terragrunt only, Stacks included.
- Supporting Stacks mostly comes free with Terragrunt. terrace's one extra step is running `terragrunt stack generate` before discovery.
- The engine talks to Terragrunt through one narrow internal interface: list units, plan, apply, read results. That keeps Terragrunt's CLI details in one place, and engine tests can run against a fake.
- Plain support isn't promised. If it's ever built, entry 14's line holds: one root per run, and terrace never orchestrates.

**Considered.** Plain support before v1, as entries 11 and 14 planned. Plain users who want an agent gate may be the bigger audience, but they shouldn't drive v1 of a tool built for a Terragrunt estate.

---

## 17. The agent drives the CLI; no MCP server in v1

**Date:** 2026-11-03 · **Status:** agreed. Replaces the MCP server in entries 4 and 6.

**Context.** Lee asked whether the agent needs an MCP server or could use the CLI. The MCP server existed because Lee's earlier tooling was interactive menus that needed a terminal, which the agent couldn't drive.

**Decision.**
- The agent runs the same CLI Lee uses. Every command works from flags alone, with no prompts.
- `--json` returns the summary and the run code, never the log. The log goes to the run record, which Lee watches.
- A run starts detached and outlives the command that started it. The command returns once the run is under way. The agent waits in the background and is told when the run finishes or needs approval.
- An agent learns the CLI from a short guide: a skill, or a page any agent reads.
- No MCP server in v1.

**Why.**
- One interface over the engine instead of two.
- Every agent has a shell; not every agent setup has MCP configured.
- An MCP server doesn't make the gate. If approving is a terrace command, an agent with a shell can run it either way. The gate comes from approving being an act only a person can perform (approval mechanics, still open). Until then, a permission rule blocks the agent from running that command.
- A long apply fits a detached run better than a single request and response.

**Considered.** Keeping the MCP server as the agent's interface. Permission rules by tool name are more exact than rules that match shell command text, and an MCP server serves agents that have no shell. Both are reasons to add a thin MCP adapter later if one is wanted.

---

## 18. The terminal is the only human surface in v1

**Date:** 2026-11-03 · **Status:** agreed. Settles entry 13.

**Context.** Entry 13 reopened the human surface: a Claude Code mod, a Mac app, or both.

**Decision.** v1's human surface is the terminal: the CLI and its terminal UI, with `terrace watch` in another pane. There's no Claude Code mod and no Mac app. Lee: "maybe forever actually. We'll see how it goes."

**Why.**
- Everything Lee wants is terminal-shaped: the CLI, watching runs in another pane, and a terminal UI in the style of his other terminal tools.
- It works with any agent and adds nothing to an agent's context.
- Lee often works from an iPad over mosh. A Mac app doesn't reach him there, and neither does a Touch ID prompt on the Mac's screen, so approval has to work in a terminal.

**Considered.**
- A Claude Code mod, spiked on 2 October. It ties the human surface to one agent and adds context to every session.
- A Mac app. It doesn't reach Lee on the iPad.

---

## 19. The commands and the life of a run

**Date:** 2026-11-03 · **Status:** agreed. The detail goes in the spec, and anything product-specific in it comes back to Lee.

**Decision.**
- **Commands:** `terrace` (the terminal UI's home), `plan`, `apply`, `destroy`, `output`, `watch`, `wait`, `show`, `runs`, `approve`, `cancel`, `accounts` and `ls`. Lee uses each one interactively, and the agent uses it with `--json`. The agent can't approve.
- **A run's life:**
  - **Start.** terrace lists the units under the target, checks their tiers and account logins, writes the run record, starts the run detached and gives it a short code.
  - **Follow.** In Lee's terminal the command shows the run live. Closing the terminal doesn't stop the run, and Ctrl-C asks whether to detach or cancel. The agent gets the code back at once, hands Lee `terrace watch <code>`, and waits with `terrace wait <code>` in the background.
  - **Approve.** A run that needs a human stops after planning, shows its summary and waits.
  - **Finish.** The agent reports the summary. The detail stays behind `terrace show <code>`, never a file path.
- **Flags that map to Terragrunt 1.x:**
  - `--with-deps`: the target and the units it depends on (`--filter '{./unit}...'`)
  - `--local`: modules from a local checkout (`--source-map`, with the mapping named in `terrace.hcl`)
  - `--affected`: only the units changed between main and the current branch (`--filter-affected`)
- **Kept from the predecessor:** the tree browser, plan, apply, destroy, output, the account check before every run, per-unit change counts, applying the plan that was reviewed, and offering an apply after a plan.
- **Dropped:**
  - `deploy` (entry 1)
  - confirming production by echoing the target name (entry 4)
  - the init, format and clear-cache menus: they don't touch infrastructure, so the agent runs Terragrunt for them
  - the separate import command. Importing goes through OpenTofu `import` blocks, which go through plan and apply and so through the gate. `moved` and `removed` blocks do the same for moving and removing state.
- **The recommended agent permission rule** blocks the approve command, plus raw `terragrunt` and `tofu` applies and destroys, so the agent can't go around terrace.

**Why import blocks rather than an import command.** The `import` command writes to state immediately, with no plan to review. An import block makes the import part of the plan (`1 to import`), so it shows in the summary, is approved where the tier needs it, and is applied from the saved plan. On Terragrunt 1.1.6, an `imports.tf` beside a unit's `terragrunt.hcl` is copied into the module's working copy, the root module, which is where import blocks have to go. Checked on 2026-11-03. With config that didn't match the real resource, the plan read `1 to import, 1 to add, 0 to change, 1 to destroy` and OpenTofu warned "this will destroy the imported resource". The import command would already have written that resource into state before any plan showed the problem.

**Left for the spec.** The short code's format, and what happens when two runs cover the same units.

---

## 20. How approval works: three levels

**Date:** 2026-11-03 · **Status:** agreed. Where the code comes from is still open.

**Context.** Lee wanted to approve in chat, explicitly, without approval becoming annoying. He asked whether the agent could be made unable to proceed without him. On one machine, an agent whose shell holds credentials that can write can get round anything that runs as the same user. A local gate stops mistakes and misreadings, not deliberate circumvention.

**Decision.**
- **Three levels, set by what the plan does:**
  - **None:** tiers that allow it. For Lee that's dev, and probably staging.
  - **Click:** human tiers, such as production. The approval is Lee's Yes on Claude Code's permission prompt for `terrace approve <code>`, or `terrace approve` run in his own pane, or the approve key in `terrace watch`.
  - **Click and code:** in a human tier, any plan that deletes or replaces a resource, and any destroy. The approval is the click plus a code checked somewhere the agent can't reach. This is in v1.
- **Words in chat never approve.** The prompt is Claude Code's own, raised because the command matches an `ask` rule in the repo's `.claude/settings.json`, and the agent can't answer it. An explicit ask rule still prompts in auto and bypass modes, and it beats any allow rule. In dontAsk mode and in headless `-p` runs, the command is refused.
- **Fail closed.** A prompt that's dismissed or never finished runs nothing. The run keeps waiting until it's approved, its plan expires, or it's cancelled.
  - Claude Code keeps a permission prompt open until someone answers it, including a prompt forwarded to Remote Control. It never approves one by itself.
  - A Yes given after the plan has expired approves nothing. terrace plans again and asks again.
- **The prompt shows terrace's own words.** The hook answers "ask" for `terrace approve` with terrace's one-line summary of the run, and Claude Code shows that reason inside the prompt. Lee's Yes is given against terrace's summary, not the agent's retelling.
- **A PreToolUse hook** refuses raw `terragrunt`, `tofu` and `terraform` applies, destroys and state commands. It also refuses `terrace approve` in forms the ask rule doesn't match: `sh -c`, `mise exec` and full paths.
- **The agent follows a run with `terrace wait`**, so an approval given in Lee's own pane reaches the agent too.
- **terrace sets the level from the plan JSON**, never from anyone noticing.

**Why.** Lee wants production protected mechanically, without annoyance. Dev and staging never ask, a normal production apply is one click, and only deletes and replacements need more.

**Considered.**
- Approval in chat, relayed by the agent, which was the predecessor's model. It makes the agent the gate (entry 4).
- AskUserQuestion. The agent calls it and gets the answer back as text, so the agent is still the gate.
- A code for every production apply. Too much friction for routine changes.

**Open.** Where the code comes from, and how the agent's credentials are limited.

---

## 21. The approval code is the cloud's own sign-in; terrace recommends the credential setup

**Date:** discussed 2026-11-03, recorded 2026-11-16 · **Status:** agreed in shape. The detail goes in the spec.

**Context.** On one machine, the agent's shell can do whatever the user's cloud sign-in can do. One AWS Identity Center sign-in caches one token, and that token works for every permission set assigned to the user, whichever profile a command names. A local gate stops the agent's mistakes. Only credentials the agent can't use stop deliberate circumvention. Lee wants the agent to read everything and write only through terrace, with exceptions he grants himself.

**Decision.**
- **The code for the click-and-code level is the cloud's own sign-in.**
  - For AWS, terrace starts an Identity Center sign-in as a user whose permission set can delete. The person approves it in a browser, with whatever MFA their organisation requires.
  - terrace holds the credentials in memory for that one run and never writes them to disk.
  - AWS does the check, so terrace keeps no secret of its own, which suits an open-source tool.
- **AWS Identity Center comes first.** Other clouds, and other AWS sign-in setups, are adapters of their own.
- **terrace's part:**
  - In `terrace.hcl`, each tier names the profile for plans, the profile for applies, and the sign-in that unlocks deletes.
  - The delete sign-in, from start to finish.
  - A setup command that writes the approve ask rule and the hook into the repo's `.claude/settings.json`, plus an ask rule on edits to `terrace.hcl`, so the agent can't loosen a tier without the person's click.
  - A warning whenever the agent's own session can write.
- **Not terrace's part:** the cloud identities and permission sets. The user decides those. terrace's docs give a recommended starting point:
  - The everyday user gets read-only, plus an apply permission set that writes fully outside production and can't delete in production. The no-delete part is an IAM deny on delete-type actions, tuned for updates that delete internally, such as IAM policy version cleanup.
  - A second user holds the permission set that can delete, and requires MFA at every sign-in.
  - For exceptions, the person switches the agent's session to a write permission set for that job.

**Why.** Lee: "Happy to go with approving on AWS initially." Because the cloud enforces the delete gate, it holds even against deliberate circumvention, and terrace needs no secret.

**Considered.**
- A code that terrace checks against a secret only its signed binary can read, held in the OS keychain. terrace would hold a secret, and it's unproven that the keychain can be reached from a mosh session.
- terrace holding every write credential in a long-running process the agent can't read. That makes every write deterministic, but it's a much larger v1.
- Walling the agent's shell off from the person's tokens with Claude Code's sandbox, with terrace running outside it. It's stronger, but the agent then needs its own read path, and the sandbox breaks git over SSH on macOS. Kept as a later option.

---

## 22. Plan summaries and the detail behind them

**Date:** 2026-11-16 · **Status:** agreed. Visual design happens in Paper.

**Decision.**
- **Where the summary appears:**
  - `terrace watch`, with the approve action when the run needs approval
  - the chat, where the agent pastes terrace's compact summary unchanged and adds its own read, labelled as its own
  - the approval prompt, as terrace's one-line summary
  - `terrace show <code>`
- **Content, top to bottom:**
  - a header: run code, verb, target, tier, planned and expiry times, and the approval needed
  - totals: add, change, replace, destroy and import, with replacements counted on their own
  - flags, most serious first
  - units with changes, with unchanged units folded into a count
- **Flags,** all set mechanically from the plan JSON:
  - Red: a destroy or replacement of a resource that holds data, or an import that the same apply would replace or destroy.
  - Amber: any other replacement or destroy, and drift that the apply would put back.
  - Note: a clean import, a move, removal from state without a destroy, and a unit waiting for its next round after planning against mock outputs.
  - Errors appear verbatim under their unit.
  - The list of data-holding resource types ships per provider, AWS first, and `terrace.hcl` can extend it.
  - Sensitive values are masked everywhere.
- **The detail:**
  - `show <code>` gives the summary.
  - `show <code> <unit>` gives the changing attributes, old to new.
  - `show <code> <address>` gives one resource, before and after.
  - `show <code> --log` gives the tools' own output.
  - After an apply, `show` adds each unit's result, its duration, any failure, and anything left unapplied.
  - In the terminal UI, these are drill-downs.
- **The agent's read** stays out of terrace's own output. The agent can attach its read to a run with `terrace note <code> "…"`, and it then shows in `terrace watch` and at approval, labelled as the agent's.

**Why.** Lee wants to see what's added, changed and removed, the warnings and the drift, with the noise stripped out and the detail one command away. He doesn't want to be pointed at a file.

---

## 23. How terrace's views are drawn

**Date:** 2026-11-16 · **Status:** agreed, to be judged on the drawings in Paper.

**Decision.**
- **Runs** (`plan`, `apply`, `destroy`, `watch`) draw in place in the terminal's normal flow. They redraw only a live region at the bottom and settle into the summary, which stays in the scrollback. Approval is a question at the end of the run.
- **Navigation** (`terrace` home and `show`'s drill-down) runs full screen on the alternate screen, and the terminal is left as it was on exit.
- **Lists** (`runs`, `accounts`, `ls`) print and exit.

**Why.** A run's record belongs in the scrollback. Browsing and drilling down need room to scroll and to move between levels. Lee: "Go with your recommendation… We'll judge based on the output."

**Considered.**
- Everything in place: the drill-down becomes a printed tree.
- Everything full screen, like a dashboard: runs no longer stay in the scrollback.

---

## 24. terrace is themed with the shared theme system

**Date:** 2026-11-16 · **Status:** agreed. The default pair is for the full spec.

**Context.** The draft proposed the terminal's own colours plus one accent and no theme system. Lee: "I want to introduce theming in the same way that Portal, Switchboard, and the new version of Stitch will have. They all use the same system… the same theme token format and naming so that the themes can be shared between projects."

**Decision.**
- terrace uses the shared token format and names: 19 base tokens named by meaning and prominence, never by hue.
- Themes are flat `.theme` files of `token = #RRGGBB`, with built-ins embedded and a light and dark pair chosen by asking the terminal's background.
- `NO_COLOR` turns colour off, and meaning never rests on colour alone.
- Round one is drawn in the default dark theme, Nord.

**Considered.** The terminal's own colours plus one accent. It's simpler, but a theme then can't move between Lee's tools.

---

## 25. Round one's picks

**Date:** 2026-11-16 · **Status:** agreed; round two draws them as one look.

**Context.** Round one drew alternatives for each job in Paper, in one visual language, after a survey of other tools: Bazel, buildx and process-compose for many tasks at once; Pulumi, tf-summarize and Atlantis for approving; yazi, broot, ncdu and k9s for moving around; lazygit for panes.

**Decision.**
- Watching a run: the live block (1B). Running units live, finished units printed above.
- The approval summary (2), flags before totals. `docs/design.md` §8 now has that order.
- Browsing: Miller columns with rollups (3A), and a trimmed tree behind `/` for search (3B).
- Drilling into a unit: the stack (4A).
- A failure in the live block's style (5).

**Why.** A rail of every unit (1A) took 48 rows for 40 units, and dependency layers (1C) keep every unit on screen too. A live region can't be taller than the terminal, and runs reach 130 units. Side-by-side panes (4B) squeeze a policy diff and don't fit at 73 columns. A flat table (3C) hides the hierarchy in breadcrumbs.

**Considered.** 1A, 1C, 3B as the browser, 3C, 4B.

---

## 26. One accent over the terminal's colours, not themes

**Date:** 2026-11-16 · **Status:** agreed. Replaces entry 24. The accent itself is chosen in round two.

**Context.** Entry 24 took the shared theme system. Once the looks were picked, Lee asked whether terrace takes over the screen or is a runner like Mint. It's mostly a runner: runs, the summary, failures and lists print into the scrollback, and only the browser and the drill-down are full screen.

**Decision.**
- One accent of terrace's own over the terminal's own colours, as Mint does, in the full-screen views too. terrace never paints a background.
- The accent has a dark-background shade and a light-background shade, chosen by asking the terminal its background (OSC 11), then `COLORFGBG`, then dark.
- The cursor band is mixed from the terminal's background, as agntc's is.

**Why.**
- Output in the scrollback can't paint a canvas, so a theme there only picks text colours, which then fight the user's terminal theme.
- lazygit, k9s and yazi use the terminal's colours full screen.
- Themes pay off for a tool that owns its screen for long stretches. terrace's full-screen views are visits.
- Lee: "I agree that this is the right shape for Terrace, even with the full screen. I think it works because we won't take over the background colour."
- Lee asked how tools handle printing on a background they don't control. Most use only the terminal's sixteen colours, or adapt to light and dark (Lip Gloss's adaptive colours, glow, fzf's presets), or let the user configure colours (k9s skins, lazygit). Some terminals also enforce a minimum contrast themselves: Ghostty, iTerm2, Windows Terminal. terrace's statuses take the first approach, and its accent the second.

**Considered.**
- The shared theme system (entry 24).
- One accent with no light shade, as Mint and agntc do today: it reads poorly on a light background.
- User-set colours: not for v1.

---

## 27. terrace's accent is blue

**Date:** 2026-11-16 · **Status:** agreed.

**Context.** Round two drew the picked looks in three candidate accents, terracotta, blue and rose, each with a shade for dark backgrounds and one for light, on Nordfox and Dayfox.

**Decision.** Blue: `#62A3FB` on dark backgrounds and `#296BBD` on light, one OKLCH hue. The nearest 256-colours are 75 and 25.

**Why.**
- It's the only candidate no status colour resembles in any of the seven themes checked.
- All four of its values clear 4.5:1 on the backgrounds checked: Nordfox, Tokyo Night, Catppuccin Mocha, Solarized Dark and black for dark; Dayfox, white, Solarized Light and Catppuccin Latte for light.
- It's distinct from Mint's green and agntc's violet.

**Considered.**
- Terracotta, for the name. Light themes darken yellow towards orange, so it sits between the yellow and red statuses, and its 256-colour fallback becomes orange-brown or red.
- Rose. The rose-coloured reds of Tokyo Night and Catppuccin are close to it, and its light 256-colour fallback misses 4.5:1.

---

## 28. terrace's look is signed off

**Date:** 2026-11-17 · **Status:** agreed.

**Context.** Round three drew every screen at every width in the picked look and in blue: 72 frames. The full-screen views are at Lee's pane sizes plus 52×30, and the views in the flow are at 52, 73, 108 and 138 columns, with three frames on a light background.

**Decision.** The look is signed off, with the defaults the frames draw:
- **Width:** views in the flow stop widening at 120 columns; full-screen views fill the terminal, and from 160 columns home adds the accounts as a fourth column.
- **A plan's live view** folds units with no changes into a count, and its finished lines repeat the summary's.
- **A second round** asks again in the same run, with a summary of that round alone.
- **Moves and removals from state** join the totals only when there are any.
- **"destroyed or replaced: none"** shows when nothing is, so the check is visible.
- **The sign-in** shows the device link and code, why it's needed, and a countdown to the code's expiry. Below the link's width it shows the base link, and the code is typed.
- **The agent's chat summary** is plain text, which wraps on a phone.

The Paper page is "FINAL · terminal look · signed off 2026-11-17". `design/paper/round3/round3.py` is the generator of record, and its frames are the golden frames.

**Left for later.** Two questions are parked, to be taken one at a time:
- whether home fills spare rows on a tall terminal
- whether `accounts` shows the delete sign-in and warns when the agent's credentials can write

---

## 29. Home shows recent runs in its spare rows

**Date:** 2026-11-17 · **Status:** agreed.

**Context.** On a tall terminal (173×53), home's columns end about 15 rows down and leave the rest empty, more so where folders are small.

**Decision.** When there's room below the columns, home shows recent runs, newest first, with the same rows `terrace runs` prints: code, verb, target, state, time and who started it. The list is cut to the room it has, and left out when there's none.

**Why.** Home is where Lee looks first. What happened lately belongs next to what's running now, which home already shows at the top. It costs nothing at the usual sizes, because it only appears where rows would be empty.

**Considered.** Leaving the rows empty.

---

## 30. accounts shows the delete sign-in and warns about write access

**Date:** 2026-11-17 · **Status:** agreed.

**Context.** The approval gate stops deliberate circumvention only when the agent's everyday credentials can't delete in production (Setup 1, decision 21). A delete needs the delete sign-in set up, and without it the approval fails only when it's reached.

**Decision.**
- `terrace accounts` shows each account's delete sign-in, set up or not, read from the AWS config without starting a sign-in.
- For a production-tier account whose everyday credentials can delete, it shows a yellow `▲` warning that the agent could delete there without Lee's sign-in, and what fixes it. Home's login line carries the same mark.
- terrace checks by asking AWS whether the everyday role is allowed a few delete actions. The check is read-only, runs at most once a day, and says so when it isn't allowed to ask.
- The warning informs and never blocks a run, as terrace recommends the credential setup and the user owns it (decision 21).

**Considered.** Showing the delete sign-in only. Showing sign-in state only.

---

## 31. When home's recent runs show

**Date:** 2026-11-17 · **Status:** agreed.

**Decision.** Home shows recent runs only where there's room for a blank row, the title and two runs. The columns take the rows the longest list in the whole tree needs, not the open folder's, so recent runs stay put as the cursor moves.

**Why.** `home-108x24` stays as signed off, and the list doesn't jump while browsing.

**Considered.** Showing them whenever one run fits, with the columns shrinking to the open folder: more runs, but the list moves with the cursor.

---

## 32. Unit names come from the folder tree alone

**Date:** 2026-11-17 · **Status:** agreed.

**Context.** The frames named units without their region (`api/database`, with `eu-west-1` in the header) and folded folders as "projects", which assumes a layout. terrace assumes none (`docs/design.md` §3), so it can't know a folder is a region or a project.

**Decision.**
- A unit's name is its path from the run's target, less any segment every unit in the run shares at the same depth. The header names that segment once.
- In the columns, a chain of folders that each hold one folder shows as one row: `api · eu-west-1`.
- The search tree folds into "folders", not "projects".

**Why.** These rules give the frames' names in the usual case without knowing what any folder means, and keep the region in names when a run spans regions.

**Considered.** The full path from the target, every segment kept: never ambiguous, but longer, and cut sooner on a narrow terminal.

---

## 33. What watch follows with no code

**Date:** 2026-11-17 · **Status:** agreed.

**Decision.** `terrace watch` with no code follows the run waiting for approval, else the newest running. When that run ends, or when none is going, it waits for the next run in the repo, showing the last run's outcome, until Ctrl-C.

**Why.** The run that needs Lee comes first, and a pane left on `watch` always shows whatever the agent starts next.

**Considered.** Following the newest run only and exiting when it ends: Lee would restart `watch` after every run. Always asking which run: a step every time.

---

## 34. A plan offers to apply its own saved plan

**Date:** 2026-11-17 · **Status:** agreed.

**Context.** Decision 19 keeps the predecessor's offer of an apply after a plan. Its form was open.

**Decision.**
- `terrace plan` saves its plan files, as an apply does.
- In a terminal, a plan with changes ends with its summary and `Apply k7f2's plan to acme-prod/production?`: `a` applies, `q` finishes, with no default.
- The approval is the tier's, as for `apply`: `a` is the click, and a delete or replacement goes on to the sign-in.
- It applies exactly the plan files the summary came from, with no second plan.
- The offer lasts until the plan expires, then is withdrawn, and next says to plan again.
- A plan with no changes asks nothing. A plan started with `--json` never asks, but `watch` on it shows the offer.

**Why.** It saves a second plan, minutes on a large folder, and keeps what's approved and what's applied in the same files (decision 12).

**Considered.** No question, with next pointing to `terrace apply`, which plans again: `plan` stays strictly read-only, but every apply after a plan costs a second plan.

---

## 35. A destroy's summary folds its amber destroys

**Date:** 2026-11-17 · **Status:** agreed.

**Context.** Every destroy is an amber flag (§8). A destroy run can remove hundreds of resources, which would bury its red flags.

**Decision.** A destroy run's summary lists its red flags one by one: the data-holding resources it removes. It folds the amber destroys into one flag line, such as `▲ 212 resources destroyed`. "Destroyed or replaced" still lists every resource.

**Why.** The resources worth reading stand out, and nothing is hidden: the full list is in the summary, the scrollback and `show`.

**Considered.** Every destroy as its own flag, as an apply has them: consistent, but the dangerous ones are lost among the routine ones.

---

## 36. The sign-in shows only in the person's terminal

**Date:** 2026-11-17 · **Status:** agreed.

**Context.** A run that deletes or replaces needs the delete sign-in after the click (decisions 20 and 21). When the click comes from Claude Code's permission prompt, the device link and code have to reach the person somehow. The spec's draft returned them to the agent to paste into chat.

**Decision.**
- The sign-in's link and code appear only in terrace's own views in the person's terminal: the run's view, `watch`, and `approve` run by the person.
- Nothing returned to the agent holds them, `--json` included. After a Yes on the prompt, `approve` tells the agent the run waits for the delete sign-in in Lee's terminal, with `terrace watch <code>`.
- The sign-in view says to enter only a code shown there, never one from chat.

**Why.** The device sign-in only asks the person to confirm that the code on the page matches the one they were shown. If the code came through the agent, the agent could start a device sign-in of its own and pass on its link and code, which would match. The person would then sign the agent in as the delete user, defeating the gate. terrace's output in the person's own pane is the one channel the agent doesn't write.

**Cost.** A delete can't be finished from Claude Code alone on a phone; it needs a terminal, which Lee has on the iPad and phone through Blink, mosh and tmux. Click-only approvals still work from the prompt anywhere.

**Considered.** Returning the link and code to the agent for chat: convenient, but it opens that hole.

---

## 37. A rejected run reads with the cancelled mark

**Date:** 2026-11-17 · **Status:** agreed.

**Decision.** A run rejected at the question shows `■`, as a cancelled run does, with its own words: `rejected 14:10 by you`. The record and `--json` keep `rejected` and `cancelled` apart, so the agent knows Lee said no.

**Why.** `■` means a person stopped the run, and the words say how. That's one mark fewer to learn.

**Considered.** A state with a mark of its own: more precise at a glance, but one more mark.

---

## 38. The approval question has no default key

**Date:** 2026-11-17 · **Status:** agreed.

**Decision.** Enter answers nothing at the approval question, and keys typed before it's drawn are thrown away. Only `a`, `r` and `d` answer it.

**Why.** A stray Enter in a busy pane must never approve a change, nor reject a plan Lee meant to approve.

**Considered.** Enter rejects: safe, but a stray Enter throws away a plan. Enter approves: never, for this question.

---

## 39. Round four is signed off, with the answers it draws

**Date:** 2026-11-17 · **Status:** agreed. Amends 30 and 36.

**Context.** Round four drew every screen the spec described but no frame held: 103 new frames, plus the search frames, home at 173×53 and the sign-in frames changed by decisions 29 to 36. It drew an answer to seven questions the spec had left open.

**Decision.** Round four is signed off, and with it:
1. Each phase of a run in one flow opens on the run's header, so a phase scrolled back to reads whole.
2. Cancel lets running units finish what they started and starts no more, since stopping OpenTofu mid-apply can leave a lock held and a resource half made. `terrace cancel` waits for them.
3. When the sign-in's code expires, the click holds until the plan expires, and `s` starts a new sign-in.
4. `approve` tells the agent the run waits for the delete sign-in "in the user's terminal": terrace doesn't know names. This amends the wording in 36.
5. Home's recent runs reach past today, shown with their ages; `runs` keeps to today.
6. The write-access warning covers every tier where a human approves, not only production, since that's where the gate holds. This widens 30.
7. Detaching at the Ctrl-C question clears the live block to `k7f2 still running · detached 14:17`, faint, then a `next` item with `terrace watch k7f2`.

The frames join the FINAL page, and `design/paper/round3/round3.py` stays the generator of record.

---

## 40. Detaching from a waiting run says what it waits for

**Date:** 2026-11-17 · **Status:** agreed.

**Decision.** Detaching while a run waits at the approval question or the sign-in prints what it waits for, faint, as plain output does: `k7f2 waits for your click and sign-in · expires 15:02 · detached 14:05`. Then next: `to see it in full, and approve it there`, with `terrace watch k7f2`. Detaching mid-apply keeps `k7f2 still running · detached 14:17` (decision 39).

**Why.** A waiting run isn't running, and the line should say what the person has to do.

**Considered.** One line, "still running", for every detach: simpler, but wrong for a waiting run.

---

## 41. Run records live in a per-user state folder

**Date:** 2026-11-17 · **Status:** agreed.

**Decision.**
- Run records live in a per-user state folder: `$XDG_STATE_HOME/terrace`, by default `~/.local/state/terrace`.
- Inside it there's a folder per repo, identified by its git remote, or by its root's path where it has none. Every clone and worktree of a repo shares its runs.
- The folder is readable by its user alone. Plan files are deleted once applied or expired, and records are kept for 30 days.

**Why.**
- The agent works in worktrees, and two worktrees can plan the same units. They need to see each other's runs, and what they share is the cloud's state, not a checkout.
- Plan files hold sensitive values in plain text. Outside the repo, a missing `.gitignore` line can't put them in a commit.

**Considered.** A gitignored `.terrace/runs/` inside the repo: easy to find, but split per worktree, and it puts plan files in the working tree.

---

## 42. Overlapping runs are refused before they start

**Date:** 2026-11-17 · **Status:** agreed.

**Decision.**
- Before a run starts, terrace checks the other runs of the repo, across every clone and worktree (decision 41).
- An apply or destroy that overlaps units held by a run that's applying, destroying or waiting for approval is refused. The refusal names that run and what it's doing, with `terrace watch` and `terrace cancel` as next steps. `--json` says the same, so the agent can `terrace wait` and try again.
- A plan may overlap plans and waiting runs, since it only reads. It's refused only while an apply or destroy is changing its units.
- Runs on other machines are left to the cloud's state lock.

**Why.** The state lock stops two writes at once, but only as a lock error partway through a run. Two approvals pending for the same units would leave Lee reading two summaries, one of which OpenTofu would then refuse as stale.

**Considered.**
- Queueing the new run until the units are free: smoother for the agent, but a queued apply can start long after Lee expects it.
- No check of terrace's own: the least work, and the worst failure.

---

## 43. Run codes are four characters, like k7f2

**Date:** 2026-11-17 · **Status:** agreed.

**Decision.** A run's code is four lowercase characters, letter-digit-letter-digit, such as `k7f2`. It leaves out the characters that look alike (`l`, `o`, `i`, `0`, `1`). A code is unique among the repo's kept runs, so it's reused only once a record is older than 30 days.

**Why.** It's short to type and quick to read, even on a phone, and it can be read aloud or off a screen without mistakes. With about 30,000 codes, there are far more than 30 days of runs need.

**Considered.**
- A number counting up per repo: ordered, but easy to mix up (`142`, `124`), and it grows long.
- Two words: memorable, but slower to type and wider in every column.

---

## 44. How terrace is tested without a cloud account

**Date:** 2026-11-17 · **Status:** agreed.

**Decision.**
- **Parsing:** Terragrunt's output and OpenTofu's plan JSON are tested on fixtures captured from real runs at pinned versions, so a tool upgrade shows as a failing fixture.
- **Real tools, offline:** a fixture estate runs real, pinned Terragrunt and OpenTofu on local state with `terraform_data` resources. It's the demo's world: three accounts, dependencies, a replacement, a second round and a failure switch. Every run path is tested end to end in CI with no network.
- **The cloud behind a fake:** everything terrace asks the cloud (the account check, the write-access check, the device sign-in) sits behind one interface, with a fake for tests. Nothing in CI reaches AWS.
- **A proving run** by hand on a real multi-account estate before each release: read-only plans, a summary, and a click-level approval of something harmless.
- The terminal UI is tested by the golden frames and the width sweep (`design/terminal-ui.md`).

**Why.** Every path runs in CI without credentials, and the proving run catches what a fake can't: real Identity Center behaviour and real provider output.

---

## 45. terrace is released as Mint is

**Date:** 2026-11-17 · **Status:** agreed.

**Decision.**
- `mint` makes each release: its notes, its version (semver, from `v0.1.0`) and its tag.
- `scripts/release-build` builds on Lee's Mac before the tag, with no CI release job, so a failed build stops the release before anything is public. It builds four targets: macOS arm64 and amd64, signed and notarised, and Linux arm64 and amd64.
- `scripts/release-upload` attaches the binaries to the GitHub release and moves the Homebrew formula in `leeovery/homebrew-tools`.
- terrace installs with `brew install leeovery/tools/terrace`, or with `go install`.
- The proving run (decision 44) comes before each release.

**Why.** It's how Lee's other tools release, so there's one process to keep. Linux builds matter for an infrastructure tool used in CI and on servers.

**Considered.** goreleaser in GitHub Actions: the common open-source route, but the only one of Lee's tools that would release differently.

---

## 46. The predecessor habits terrace keeps

**Date:** 2026-11-17 · **Status:** agreed.

**Decision.**
- **A clean environment for every run.** Each run gets the AWS profile its tier names in `terrace.hcl`. Before the tools start, terrace removes stray credential variables (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`, an `AWS_PROFILE` that would override the tier's) and the provider-cache variables that break parallel runs, and logs what it removed in the run record.
- **Tool versions are left to mise and the like.** terrace uses the Terragrunt and OpenTofu on the PATH, refuses versions below the minimum it supports, and records the versions in every run.
- **Never logging in.** terrace notices missing or expired credentials and gives the command that fixes them, but never runs a login itself. The delete sign-in is part of approval, not a login.

**Why.** The gate depends on runs using the profiles the user chose, so nothing in the environment may change which account a run reaches. Lee pins tools with mise, and a second pinning mechanism would fight it.

---

## 47. Setup 2 comes into v1, once a spike proves it

**Date:** 2026-11-17 · **Status:** agreed. Amends 21, which left Setup 2 for later.

**Context.** A cold review of the build spec found that an agent deliberately hostile and running as the same user can:
- read the delete credentials from the environment of the apply that uses them (MFA guards their issue, not their use)
- write the run record, so a sign-in link read from it could be swapped

Signing out doesn't revoke credentials already issued. The click level can be got round by a script, which decision 21's model already allows for.

**Decision.** v1 brings Setup 2 in as the recommended setup: Claude Code's sandbox, with terrace excluded from it, denies the agent's commands reading `~/.aws`, inspecting terrace's processes, and writing terrace's state folder.
- A spike comes first, and it must show that the sandbox closes both gaps.
- If it can't, both gaps are documented as known limits of v1.
- Without Setup 2, the gate still stops mistakes and a careless agent.

**Why.** The delete sign-in exists to resist deliberate circumvention, and without the sandbox that holds only until a delete is applying.

**Considered.** Keeping v1 as it is, with the gaps documented as known limits.


---

## 48. terrace is macOS only, with no CI

**Date:** 2026-11-17 · **Status:** agreed. Amends 45, which built Linux targets too.

**Context.** During M1's build, the reviews spent time on Linux behaviour that Lee doesn't use and can't support. One of the bugs they found existed only on Linux: GNU tar keeps whole-second file times, which hid the demo world's staged change from Terragrunt. CI ran the gates on Linux and macOS for every push and pull request. Every gate already runs on Lee's Mac before each merge, so on macOS, CI only repeated them.

**Decision.**
- terrace supports macOS only. The release builds macOS arm64 and amd64, signed and notarised. No Linux targets, and no Linux-only code paths.
- No CI until the repo goes public. The gates in CLAUDE.md run locally, on the whole, before every merge. A macOS check on pull requests can come back once there are contributors.
- The release runs through mint's own hooks, as Lee's other tools now do. `pre_tag` builds, signs and notarises before the tag, so a failed build stops the release. `post_release` attaches the binaries to the GitHub release and moves the Homebrew formula. The details settle at the release milestone, with `mint setup`.

**Why.** Lee: "It's not possible really for me to support Linux properly because I don't use Linux." Supporting a platform no one runs means untested promises. Without Linux, CI adds nothing the local gates don't already do.

**Considered.**
- Keeping Linux, with Linux-only CI: it covers the platform the local gates can't, but it is support Lee can't give.
- A macOS check on pull requests: it adds little for a private repo that one person merges.

A cost: agent sessions that run on Linux, such as cloud sessions and dev containers, can't run terrace.


---

## 49. A destroy runs Terragrunt's own destroy once its plan is approved

**Date:** 2026-11-18 · **Status:** agreed. Narrows 12 for destroys.

**Context.** Decision 12 has tiers that need a human apply exactly the saved plans behind the summary they approved. Building M1 showed that Terragrunt 1.1.6 can't apply saved destroy plans in a destroy's order. `run --all --out-dir D -- apply` applies them dependencies first, so a database goes before the service that reads it, and the service's destroy then fails. Terragrunt orders a destroy right only when it runs `destroy` itself, and then it rewrites a saved plan into `tofu destroy <planfile>`, which OpenTofu refuses. No flag or variable changes the order: `--queue-construct-as` belongs to `find` alone.

**Decision.** A destroy that needs a person plans with `-destroy` for the summary and the question. Once it's approved, terrace runs `terragrunt run --all destroy`: Terragrunt orders the units and plans again as it destroys. Applies keep their saved plans.

**Why.** Lee: "Isn't this just reinventing Terragrunt? Why aren't we just leveraging what Terragrunt does?" The ways to keep saved destroy plans both put terrace in Terragrunt's place: walking the dependency graph a level at a time, or a wrapper between Terragrunt and the tool. What a saved plan guards against is a change between the review and the destroy. A destroy waiting for approval already holds its units (42), so no terrace run can change them, and a destroy removes everything in those units either way.

**Considered.**
- One `run --all` per level of the dependency graph, in reverse, each applying its saved plans: it keeps the plan files, but terrace orders the units.
- A wrapper set as Terragrunt's tool path, turning `destroy <planfile>` into `apply <planfile>`: it keeps both, but terrace sits between Terragrunt and the tool, tied to how Terragrunt rewrites the command.

A cost: a change made outside terrace while the destroy waits, such as someone running `terragrunt` directly, isn't in what was reviewed.


---

## 50. Every unit under a target counts toward its tier policy, excluded or not

**Date:** 2026-11-18 · **Status:** agreed.

**Context.** A run's tiers are settled before it starts (4.1.1). To leave out units that their own exclude blocks skip, terrace predicted Terragrunt's exclusions, re-deriving its exclude logic. The prediction was wrong for runs that need a person: they issue `plan` and then `apply`, and Terragrunt checks an exclude block against each command. Terragrunt's own answer, `find --queue-construct-as <verb>`, is wrong in 1.1.6 for some blocks, such as a literal `if = false`.

**Decision.** Every unit under the target counts toward the run's tier policy, whether or not its exclude block leaves it out. Exclusions come from Terragrunt's own report as the run goes, and the summary lists them with their reasons (2.6.4).

**Why.** It re-derives nothing of Terragrunt's, and errs strict: a policy is never looser than the units under the target.

**Considered.** Predicting exclusions per command, so excluded units don't count: it keeps a copy of Terragrunt's exclude logic in terrace.

A cost: a unit in a `never` tier that its exclude block would leave out still refuses the run, so the target has to be narrowed.


---

## 51. Rounds stay

**Date:** 2026-11-18 · **Status:** agreed. Reaffirms 12 and 28.

**Context.** An audit of M1's build against Lee's rule, don't reinvent Terragrunt, OpenTofu or git, flagged rounds (4.3.5 to 4.3.8, 4.5.4 to 4.5.7) as the nearest thing in the spec to the predecessor's hand-walked dependency graph.

**Decision.** Rounds stay. terrace marks the units whose saved plan can't hold: those Terragrunt's log says planned against mock outputs, and the dependants of units whose plan changes an output, read from Terragrunt's own dependency list. Terragrunt orders each round.

**Why.** terrace orders nothing. Deciding which approved plans can't be trusted is terrace's own policy, which follows from 12.

**Considered.** Planning for review, then `run --all apply`, which plans again as it goes, as a destroy does (49): Terragrunt-native, but an approval would no longer bind to the plan reviewed for any multi-unit apply.


---

## 52. Cancel is Terragrunt's own interrupt

**Date:** 2026-11-18 · **Status:** Claude's call, under Lee's rule not to reinvent the tools. Amends 39.

**Context.** Decision 39 has a cancel let running units finish what they started and start no more. Terragrunt 1.1.6 has no such stop. On an interrupt it starts no more units, then after 15 seconds passes one interrupt to each running OpenTofu, which stops gracefully: it saves state and releases the lock, but cancels work in flight. The only way to let running units finish would be for terrace to schedule units itself.

**Decision.** Cancelling an applying run sends Terragrunt alone one interrupt, and terrace waits for it to exit and write its report. No more units start. A unit still running gets Terragrunt's 15 seconds, then OpenTofu's graceful stop. terrace never signals OpenTofu itself, and kills what's left of the process group only once Terragrunt has exited.

**Why.** It's what Ctrl-C on `terragrunt` does, so terrace adds no scheduling of its own.

**Considered.** Stopping only at the end of the round, sending no signal: nothing is cut, but every unit left in the round still applies, so a cancel isn't a stop.

A cost: a resource mid-change when OpenTofu stops can be left half made, as with Ctrl-C on Terragrunt.


---

## 53. A target's boundary is the root, a nested `terrace.hcl` and git's own work tree

**Date:** 2026-11-18 · **Status:** Claude's call, under Lee's rule not to reinvent the tools.

**Context.** Review rounds on M1's groundwork had grown `internal/repo` past spec 2.1.3, which asks only that a target sit inside the root. It spelled paths through its own walk of the disk, resolving links, case and Unicode forms by hand. It also refused a bare repo, a `.git` folder, a `core.worktree` clone and a garbled `.git` file, each with an error of its own. An audit against Lee's rule found both re-deriving what macOS and git already answer.

**Decision.**
- A path is spelled as macOS names it: `fcntl(F_GETPATH)` on the folder, opened with `O_SEARCH`, so nothing but a folder is ever opened.
- A target is accepted when all three hold:
  - it sits inside the root
  - no other `terrace.hcl` sits above it below the root
  - `git rev-parse --show-toplevel` from it names the root's own work tree, compared by file identity
- Anything else git can't place is a config error. The special cases are gone.

**Why.** The OS and git already answer both questions, and the extra cases came from reviews, not from Lee or the spec.

**Considered.** Keeping the walk and the cases: about 300 lines that the OS and git make unnecessary.

A cost: a `core.worktree` clone pointed at the root is accepted, as git places it in the root's work tree.


---

## 54. terrace masks exactly what OpenTofu marks sensitive

**Date:** 2026-11-19 · **Status:** Claude's call, under Lee's rule not to reinvent the tools. It narrows spec 7.5.1's "sensitive values" to the values OpenTofu's marks hide.

**Context.** The record keeps each unit's plan JSON masked (spec 7.5.2), and the summary shows each change's attributes. OpenTofu 1.12.1 leaves some copies of sensitive values unmarked. terraform_data's `output` is one, so the first masker also hid any value equal to a marked one: strings, objects and member names. Four review rounds then found leaks, a regression the masker itself caused, and misreads: a replaced database's id and engine hidden, list elements shifted, exceptions in the read-back. Every value the rule hid beyond the marks is one OpenTofu prints in its own plan text, which the record's log keeps verbatim (10.2.4).

**Decision.**
- **What's hidden:** exactly what OpenTofu's sensitive marks hide, as OpenTofu's own plan display does.
- **What shows:**
  - values OpenTofu leaves unmarked, as they do in its plan text;
  - copies it makes unmarked and never prints, such as terraform_data's `output` and terraform_remote_state's `outputs`.
- **Every copy of a value counts.** A plan holds a value more than once: the change's two sides, `planned_values`, `prior_state` and drift. A part any copy marks is hidden in every copy. OpenTofu's `planned_values` lack the provider schema's marks on a replacement's create half and on a data source read during apply, and the union closes that.
- **Union across a change's sides:** both sides are masked along it, on attributes and object members. It doesn't reach inside arrays, which OpenTofu pairs by value.
- **Marks that don't fit:** a mark whose shape doesn't fit its value hides the whole value.
- **What's dropped from the masked copy:** variables, configuration, checks, generated config and every output's type.
- **What reads the masked copy:** `show` and the engine read the stored summary facts. The masked copy is the record's evidence.

**Why.** OpenTofu decides what is sensitive. Hiding beyond its marks protected nothing the record's log doesn't already hold, and it cost misreads and rounds of fixes without end.

**Considered.** Masking every value equal to a marked one: removed after four rounds, along with 151 lines of code.

**Costs:**
- A drift is masked where its change marks it, so it may hide what OpenTofu's text of a drift shows.
- A list element made sensitive may show its old public value on the before side.


---

## 55. terrace reads the estate's config only under the run's profile, and removes every `TF_VAR_`

**Date:** 2026-11-19 · **Status:** Claude's call, from spec 6.2.2 (Lee's decision 46: nothing in the environment may change which account a run reaches). It amends spec 4.1.1's order.

**Context.** `hcl validate`, the per-unit tool versions and `find --dependencies` all evaluate an estate's config: `get_aws_account_id()`, `run_cmd` and a `config_path` built from locals. Run with the shell's own credentials, they read the wrong account, or fail, before terrace has chosen a profile. Separately, Terragrunt never overrides a `TF_VAR_` already set in the environment. A stray one in the agent's shell beat the estate's `inputs`, account ID included.

**Decision.**
- **Order:**
  1. Terragrunt's own version is checked first.
  2. A first `find` gives the paths, and tiers are settled from them.
  3. Then, under the plan profile's cleaned environment, `hcl validate`, the per-unit tool versions and a second `find` run before any plan. The second find's units and dependencies are the run's.
  4. If its unit set differs from the first find's, the run is refused, naming the difference.
- **`TF_VAR_`:** every one is removed from a run's environment and logged as removed. An estate reads its own variables with `get_env`. `TF_ENCRYPTION` stays: it's OpenTofu's way to supply state keys, and it can't change the account.

**Why.** Config read under the wrong credentials can name the wrong account, and an input the agent's shell can override can move the run. Both break 6.2.2.

**Considered.** Removing only the `TF_VAR_` names a unit's inputs set: that needs a render of every unit, which comes close to re-deriving Terragrunt.

---

## 56. How terrace reads a run's units from Terragrunt 1.1.6

**Date:** 2026-11-19 · **Status:** Claude's call, under Lee's rule not to reinvent the tools. It adds `unknown` to spec 3.4.10's outcomes, beside `cancelled`.

**Context.** terrace reads each unit's outcome from Terragrunt's report and log. Review against real runs found three things:
- **Down runs:** in a `destroy` or a `plan -destroy`, Terragrunt 1.1.6 reports the unit it ran as `early exit`, naming one of that unit's own dependencies, so a destroyed unit read as not run.
- **Exit status:** Terragrunt exits with the failing child's own status.
- **Interrupts:** an interrupted run's report can't say what a unit got through.

**Decision.**
- **Down runs:** an early exit none of whose in-run dependents stopped is the unit Terragrunt ran. Terragrunt runs a unit only once every in-run dependent has succeeded.
- **Exit status:** any exit that isn't a signal is Terragrunt's own. A crash is a run with no report and Go's crash words, or Terragrunt's crash banner.
- **Interrupted runs:** a unit the interrupt stopped reads:
  - **failed** where its own words give a reason before any of them says the interrupt;
  - **unknown** ("may have applied") where its OpenTofu ran the run's command;
  - **cancelled** otherwise.
- **Unclean ends:** a run that didn't end cleanly reads its unreported units as unknown.
- **Only reviewed units run:**
  - an apply refuses a unit with no reviewed plan file;
  - a destroy refuses one with no reviewed plan JSON, or whose folder still holds plan files;
  - a plan clears its folder first;
  - plan arguments that change what terrace reads (`-destroy`, `-json`, `-out`, `-detailed-exitcode`) are refused, as is narrowing on a destroy.

**Why.**
- terrace never claims a unit didn't run when it may have.
- It never applies or destroys what wasn't reviewed.
- It reads Terragrunt's own report, log and dependency order, rather than rebuilding them.

**Considered.**
- Reading the log alone for down runs: it missed failures before OpenTofu ran.
- Patching each interrupt case as reviews found it: three rounds of new cases before the rule above bounded them.

**Costs.**
- A real failure Terragrunt logged nothing about, caught by an interrupt, reads cancelled.
- A hook that traps the forwarded interrupt reads failed.
- An estate's `extra_arguments` adding `-json` to apply hides OpenTofu's output from the reading.

Terragrunt's down-run report is parked for Lee to report upstream.


---

## 57. The write-access check stays a tripwire

**Date:** 2026-11-19 · **Status:** Claude's call. Claude stepping back from its own bound, from the cloud slice's review (2026-11-17).

**Context.** The write-access check (5.7.3) asks AWS whether the everyday credentials can delete. A review round on the cloud slice proposed a bound: the check would answer "no" only once it had found and simulated every principal the credentials can act as. Each round of review then found another way to reach a delete it couldn't see: hubs in other accounts, trust and resource policies, scoped grants, NotResource denies, and escalation through IAM or other services.

**Decision.** The check stays 5.7.3's tripwire. It warns where it sees a delete, and says so where it can't ask. `docs/credentials.md` lists what it can't see (spec 5.7.7).

**Why.** A complete answer would mean re-deriving IAM's policy evaluation. The check only informs and never blocks a run (5.7.5). The delete sign-in, whose credentials only the person can obtain, is what guards deletes.

**Considered.** The bound itself, which met new cases every round without ever closing.


---

## 58. Terragrunt writes a run's output to the run's own log, so it outlives terrace

**Date:** 2026-11-19 · **Status:** Claude's call. Spec 4.1.9 leaves the mechanism to the builder.

**Context.** A run's process read Terragrunt's output through a pipe. A review of the engine reproduced, with the real tools, what follows when that process dies, by a crash or a kill:
1. Terragrunt dies of SIGPIPE at its next line.
2. Then OpenTofu dies, mid-apply, leaving its state lock held and a resource half made, which decisions 39 and 52 exist to avoid.

Ignoring the signal doesn't help: Go programs die of it on a broken stdout whatever the parent set.

**Decision.**
- **Plan and apply, destroy included:** Terragrunt writes its stdout and stderr to the run's log file, opened to append. terrace reads that file as it grows, through a kqueue watch with a short timeout, and the reading is the same as before.
- **Everything else** stays on pipes: discovery, validate, the version calls and render are short, run before a run exists, and change nothing.
- **If terrace dies,** Terragrunt and OpenTofu run on to their end. The run's crash close holds its units while Terragrunt's group lives (4.6.6), and closes it failed once the group has gone.
- **A follow that fails** never reads as a clean end: its units read unknown.

**Why.** A file never loses its reader, so nothing terrace does, or fails to do, can stop OpenTofu mid-change.

**Considered.**
- Ignoring SIGPIPE in the child, which Go's runtime undoes.
- A relay process between terrace and Terragrunt: one more process to lose.

**Costs.**
- A line reaches terrace a few milliseconds later than through a pipe.
- If the log can't be written (a full disk), its lines are lost to the reading as well as to the log.
- A hook's daemon that leaves Terragrunt's group but keeps the file writes outside what's read.


---

## 59. How the engine closes a run

**Date:** 2026-11-20 · **Status:** Claude's calls, each following from the spec or from decisions 52, 56 and 58. None changes what Lee approved.

**Context.** The engine takes a started run from its plan to its close. Eight review rounds settled what its close says, and what happens when its own process is stopped. Neither the spec nor the decisions said these to the line.

**Decision.**
1. **Every unit appears once.** Once a run has applied, each of its units appears exactly once in its close: in its results, unchanged, or left out (`excluded`, with Terragrunt's reason). A plan whose offer wasn't taken has no results whatever its end (3.4.10: results come once a run has applied); its summary carries its units.
2. **What a unit claims.** No unit claims more than the tools reported (decision 56):
   - a unit whose outcome is unknown carries its plan's count and what OpenTofu's lines say applied, but never which changes didn't apply or which resources stand;
   - nor does a failed unit where the run's log was read short;
   - an interrupted unit read from a short log reads unknown, never cancelled.
3. **Units never reached.** A unit the run never reached carries the count of its plan in the round the run was in, and none where it had no plan there. An earlier round's plan may be against mocks, or refused as stale.
4. **Cancels win.** A cancel outranks every end the engine writes: the record takes only `cancelled` once a cancel has landed. The one exception is the record's own close of a run whose process died. That close is `failed`, with what the run was doing (4.6.6), since nobody knows whether the interrupt reached Terragrunt. A run ended by an answer (rejected or expired) whose process died before its close is closed with its own end.
5. **Holding a dead run's units.** The record holds them while Terragrunt's group lives. Terragrunt outlives terrace by design (decision 58). The group counts as alive only while one of its members is this user's and sits in the group's own session, in the same boot.
6. **When the run's process is stopped.**
   - Before an apply starts, the run is left to the record.
   - Once an apply's Terragrunt has started, everything after it (settle, the round's finish, the close) is written however the stop lands. The writing gets 5 seconds from the later of the stop and Terragrunt's exit.
   - Terragrunt's lines reach the record for 5 seconds after the stop, then wherever the record is free; the run's log keeps every line.
   - The process ends at the latest the runner's grace plus 10 seconds after the stop, however long another process holds the record.
   - A process stopped just as Terragrunt finished cleanly keeps done. Otherwise the run closes failed, saying what it was doing.
7. **Mocks that can never become real.** Mocks of a unit Terragrunt left out of the run (its exclude block, or its errors block), in any round, are never real, so a unit reading them is mocked rather than waiting.

**Why.** Each follows a rule already set: decision 56's "never claim a unit didn't run when it may have", decision 52's interrupt, decision 58's outliving tools, and 4.6.6's crash close. Where a review found a new case on the stop path three rounds running, the fix went to the cause: no write after Terragrunt depends on when the stop lands.

**Considered.**
- Closing a dead cancelling run `cancelled`: rejected, because it claims the interrupt landed.
- A grace that starts at the stop: rejected, because Terragrunt winds down for up to a minute and the grace ran out first.
- Retrying failed writes of a unit's result: rejected, because those events aren't de-duplicated.


---

## 60. What the CLI shows, and how it words what went wrong

**Date:** 2026-11-20 · **Status:** Claude's calls, under Lee's handover of the build. Spec 2.1.8, 3.4.22–3.4.28, 3.5.8–3.5.9, 4.4.11, 4.6.7, 9.3.5 and 10.3.6 hold them.

**Context.** Seven review rounds of the `--json` commands and the glue left shapes and words that the spec had left to the builder (3.4.17) or hadn't met. Each follows from what the agent needs to act on a run without guessing.

**Decision.**
1. **New fields on the run object:**
   - **`notes`,** on every run, so a note on a run with no summary shows.
   - **`held: {profile}`** while a click is held, so the agent tells a login from an approval.
   - **`unreadable: {kind, folder}`,** as facts rather than words.
   - **`stopped_said`,** for a run whose process stopped without closing it: the first `panic:` or `fatal error:` line, then the last 20 lines of its own stderr, made valid UTF-8. Go prints a crash's cause first and the stack after, so the last lines alone are frames.
   - **`unchanged` and `excluded: [{unit, reason}]`,** from the close, so every unit of an applied run appears exactly once.
2. **Next steps** write their targets from the folder the command ran in, as targets are read. A target starting with `-` is written `./-x`.
3. **Exit statuses:**
   - `cancel` exits 0 when it cancelled;
   - a record a later terrace wrote exits 1 when read, and so does `not_waiting`;
   - exit 3 stays for refusals before a run starts.
4. **`approve` in M1** refuses with exit 3: the terminal's question comes in M2 and the agent's in M3.
5. **A click on a plan's offer takes it,** sign-in or not. The record owns the rule (`Rerun`, `Applies`), and the engine and the CLI both read it, so the stored next steps and what `show` prints never differ.
6. **A note that was recorded, but whose aftermath failed,** reads as attached, with a warning, and exits 0. Otherwise the agent would retry and attach it twice.
7. **The record's close of a dead run** carries a failure's next steps. A run an answer had already ended is closed with that end.
8. **Wording.** An error the CLI knows is worded from its facts. Any other prints whole, as `err.Error()`, never cut. Each package's errors carry every fact in their own text: Terragrunt's error prints its words, then each error beside them.

**Why.**
- **Wording:** the rule took four rounds to settle. "The first error with a kind" cut facts, and splitting joins while dropping prefixes cut others: a Ctrl-C during find read as two "context canceled" lines with nothing saying what was interrupted. The bound that holds is exact where terrace knows the error, and the whole text where it doesn't.
- **The rest:** each follows from the agent needing facts, not prose (3.4.17), and from the spec's own lines.

**Accepted.**
- A failed close written in the instant a click lands carries no results for the taken offer; `show`'s next step is right.
- The record's close of a dead, answer-ended run carries no results.
- A refusal the engine can close on drops anything else beside it, such as a journal close failing in the same call.


---

## 61. What M1's phase review and its run on a real estate changed

**Date:** 2026-11-20 · **Status:** Claude's calls, under Lee's handover of the build. Each follows from a spec line, a decision of Lee's, or "don't reinvent the tools". The spec lines that hold them are marked "[decision 61; Claude's call]".

**Context.** Two reviewers read all of M1 as one change. Read-only plans then ran on a real multi-account estate: five accounts and 138 units, against real AWS, with no state locked. Every unit's counts matched OpenTofu's own "Plan:" line, and the stored plan JSON held only OpenTofu's masks. The review and the run between them found the gaps below.

**Decision.**
1. **The stop and the close:**
   - **SIGTERM:** the run's process takes it as a stop, as it takes an interrupt, so `kill` and a logout reach 4.6.8's stop path.
   - **A dead run's close:** where the record closes a dead run, it builds the close from the run's own events. A unit of a round that began, whose outcome no event gives, reads `unknown`.
   - **One owner:** the engine and the record share one owner of what a close says of units.
2. **The cancel's interrupt is a fact of the record.**
   - **Who sends it:** where the run's process has gone and its Terragrunt runs on, a cancel sends Terragrunt's leader the interrupt itself. The leader is checked by pid and start time, so a reused pid is never signalled.
   - **Once:** whoever sends the interrupt marks it, so Terragrunt never gets two (decision 52).
   - **Retried:** a cancel follows the run and tries again until it has sent.
   - **Fresh for each Terragrunt:** the mark is cleared before each Terragrunt starts.
3. **What a close says:**
   - an `unknown` outcome carries `why: killed` where terrace killed Terragrunt;
   - a closed run keeps the need of the last round that asked;
   - a plan's summary carries `not_planned`, each unit it didn't plan, with the unit whose failure stopped it, so every unit of a round appears once (4.6.4);
   - progress lines carry no next-round or remaining counts, which nothing could fill truthfully.
4. **Credentials an estate chooses itself.** With no account guard, a phase whose tier names no profile, in an environment where the SDK finds no credentials, passes the login check (amends 6.3.3). The estate's own config chooses its credentials (6.1.4), and the record says the environment held none. With the guard set, it's still refused.
5. **Nested checkouts in ignored folders** (2.6.9).
   - Each unit Terragrunt finds in a folder git ignores, with a `.git` between it and that folder, is placed by git:
     - in another work tree, or in a checkout git can't read: left out;
     - in the repo's own work tree: kept.
   - Backed out: leaving out every unit under an ignored folder. It dropped stacks' generated units and hid removed units whose caches stayed on disk.
6. **`--affected`.** Terragrunt's own `--filter-affected` decides what changed. terrace intersects its units with the target's by path, and no longer works out the default branch.
7. **Refusals and facts:**
   - `held` carries the login command, derived from the AWS config when shown, so a chained profile names its root;
   - under `--with-deps`, the profiles refusal gives each account's units without `--with-deps`, in find's order;
   - an explicit empty target is a usage error (exit 2), never the root;
   - commands on runs under way read past a config terrace can't read, so a run stays cancellable (amends 2.3.19);
   - `no_repo` exits 3.
8. **`output`, `accounts` and `ls` are built in M1,** as 13.2.1 says.
   - **`output`:** one `terragrunt run --all`, its log streamed through an append-only file in a private folder that is removed once read. `TF_CLI_ARGS_output=-json` makes Terragrunt tag each unit's JSON with its folder, so Terragrunt decides exclusions, order and parallelism.
   - **`ls`:** its exclusions come from the newest run whose report named the unit, and its holds from the record's own rule.
   - **`accounts`:** it lists every plan and apply profile, and checks each gated profile's write access at most once a day. A check or login it can't make is a fact on that row, never a failure of the command. Where a login can't be told, `signed_in` is null rather than false. That includes an environment holding no credentials for a phase naming no profile, which reads `environment_empty`, as item 4 lets a start pass it.
   - **Exits:** the lists' refusals exit 3, and a read's own failure exits 1.
9. **The done-when.** A scenario whose behaviour rests on Terragrunt, OpenTofu or git is proven end to end against the demo world with the real binaries. A scenario that is terrace's alone may pass at package level. "In CI" reads as the local gates (decision 48). The integration tests fail, never skip, without the pinned tools.

**Why.**
- **What the review found:** a run killed mid-apply lost what applied, and a cancel couldn't stop a Terragrunt whose terrace had died.
- **What the real estate found:** an estate whose provider blocks pick their own profiles couldn't be planned without a profile, and a failed plan hid the units it skipped.
- **Where terrace had reinvented the tools,** in ignored folders and in predicting exclusions, it gave way to git and Terragrunt.

**Accepted.**
- After a round has finished, outcomes no event carries (cancelled, error-ignored, not run, stale) read `unknown` in the record's close of a dead run. A round that never finished takes its totals from its units' changes.
- An apply recorded as begun but never handed to Terragrunt reads `unknown` in that close.
- A run's process that dies in the instant between Terragrunt starting and its tools being recorded reads gone.
- `output` reads each unit with its dependencies' outputs mocked (`--no-dependency-outputs`). So a unit whose backend config uses a dependency's output reads state where the mocks point. The alternative read every dependency under one plan profile, which fails across accounts.
- A `terraform_data` whose sensitive `input` OpenTofu copies, unmarked, into its `output` shows that copy (decision 54).
- Terragrunt's log cuts a tool's stdout into 32 KiB messages and writes a character split at a cut as U+FFFD. So a unit whose outputs carry a non-ASCII character at a cut reads as unreadable, never as a wrong value. Re-reading such a unit alone, with its stdout forwarded raw, would be lossless, and waits for a need.
- Where one account's needs interleave by glob, the profiles refusal of `output` can give a step that is refused again, as a start's refusal can (2.4.5). It fails safe, as a refusal.
- The plan files go before an event that ends the run is written, so a run never reads closed while they're still on disk. Where that write fails (a full disk, an I/O error), the run reads as before with its plans gone. A later approve then fails, refused as unreviewed, and nothing applies unreviewed.


---

## 62. What the hook guards, and how the agent's approve is pinned

**Date:** 2026-11-20 · **Status:** Claude's calls, under Lee's handover of the build. Each follows decisions 20 and 21: the hook stops the agent's mistakes and accidents, and fails closed on what it can't read. The spec lines that hold them are marked "[decision 62; Claude's call]".

**Context.** M3 builds the agent's side: `terrace hook`, `terrace setup`, the guide, and `approve` run by the agent. Two reviewers tried to get past the hook, and found gaps in the spec's own lists as well as in the code.

**Decision.**
1. **The pin.** Only Claude Code's prompt can lead to an approval.
   - For `terrace approve <code>` alone, the hook answers "ask" with the run's one-line summary. Its `updatedInput` rewrites the command to name the question the person was shown, as a hidden `--question` flag.
   - With no terminal, `approve` refuses without that flag.
   - The hook refuses any line where the agent writes the flag itself, or names `approve` anywhere but alone.
   - If Claude Code ever dropped `updatedInput`, approve would refuse, approving nothing.
   - The approval is recorded `by` the user, `via` Claude Code's prompt.
2. **What the hook refuses** gains, beyond 5.6.3's first list:
   - `refresh` and `test`;
   - `init` with `-migrate-state` or `-force-copy`;
   - `workspace delete`;
   - Terragrunt's `backend delete`, `migrate` and `bootstrap`, and its older `apply-all` and `destroy-all`.

   Each writes state or real infrastructure.
3. **How the hook reads a line.**
   - **The parser:** it reads the line with a real shell parser (`mvdan.cc/sh`), as bash.
   - **Command position:** a tool's name counts only in command position, or after a wrapper (`env`, `sudo`, `mise exec`, `xargs`, `find -exec` and the like). So a line that only mentions a tool, such as `grep terraform`, passes.
   - **Fails closed:** a line it can't read is refused. That includes zsh-only syntax and glob qualifiers, a computed command, and a glob in a command's name.
   - **Writes:** only a write to a guarded file asks, never a mention of it.
4. **What `setup` guards** adds `.claude/settings.local.json`, since it can switch hooks off. The settings check refuses settings where either file sets `disableAllHooks`, or gives terrace's hook a timeout.
5. **The hook's reach.**
   - **Tools:** it guards Claude Code's Monitor tool as well as Bash, since both run shell commands.
   - **Its command:** `terrace hook || exit 2`, so a hook that can't run blocks rather than lets a command through.

**Why.** Each closes a way past the gate that a reviewer reproduced, or one the agent could fall into by mistake. Each over-refusal cut was costing the agent a retry in ordinary work.

**Accepted.**
- **Indirect routes.** The hook can't see into scripts, make targets, interpreters such as `python -c`, git's command-running config, or the person's shell aliases and functions. The guide tells the agent never to apply through them. 5.4.2 already names the hostile agent as out of the gate's reach.
- **The fail-closed cost.** A repo's committed settings name `terrace hook || exit 2`, so a teammate without terrace on the PATH has every shell command in a Claude Code session blocked until they install it.
- **Zsh syntax.** A line written in zsh-only syntax is refused as unreadable. The agent rewrites it in plain shell.


---

## 63. Setup 2 stays out of v1

**Date:** 2026-11-20 · **Status:** agreed with Lee. Follows decision 47's fallback.

**Context.** Decision 47 brought Setup 2 into v1 on one condition: a spike had to prove that Claude Code's sandbox, with terrace excluded from it, closes the delete sign-in's two gaps (5.5.12):
- the agent's commands reading the delete credentials from the apply's environment;
- the agent's commands writing terrace's state folder.

The spike (`spikes/setup2/`) ran real Claude Code sessions.
- **What the sandbox closes:** the direct routes. The agent's commands couldn't read `~/.aws`, read another process's environment, or write the state folder.
- **What it can't close:** the indirect route. An excluded `terrace` runs Terragrunt and OpenTofu outside the sandbox, and they run code the agent can write, such as a `run_cmd` in a `terragrunt.hcl`. In the spike, that code read `~/.aws`, wrote the state folder, and took the stand-in delete credentials. So against a deliberately hostile agent both gaps stay open.
- **What it costs:** Setup 2 also means sandboxing the person's Claude Code sessions, rules that stop the agent editing a project's skills, and `terrace` breaking whenever it isn't alone on its line.

**Decision.** v1 leaves Setup 2 out. terrace never sets up or recommends a sandbox. `docs/credentials.md` states the two gaps plainly as known limits: while a delete applies, a deliberately hostile agent running as the same user could in principle read that apply's credentials or write terrace's run records. terrace guards against mistakes, not a hostile agent (5.4.2).

**Why.** The spike didn't prove the condition decision 47 set. Lee doesn't want his Claude Code sessions sandboxed for a gate that would still leave both gaps open.

**Considered.** Offering Setup 2 in the docs as optional hardening of the direct routes. Left out unless Lee asks for it.


---

## 64. The name column is never narrower than 16 cells

**Date:** 2026-11-20 · **Status:** agreed with Lee.

**Context.** The signed-off layout sets a run's name column as wide as its longest name plus one, and puts a running unit's ◆ or ◇ mark two cells before the gutter. So the longest names always reach the mark while they run, and are cut from the start. With long paths that reads well (`…/endpoints`). But unit names are relative to the target (decision 32), so a run in one account and region has short names, and the cut left them as `…rvice`, `…abase`, or nothing at all. The same narrow column let a rollup's names overwrite its label (`○ 2 queudns · kms`).

**Decision.** The name column is never narrower than 16 cells. A running unit's name is cut only where it would reach its mark, so a short name never is. `design/terminal-ui.md` says so where it defines the name column.

**Why.** No drawn frame's longest name is under 16 cells, so every signed-off view stays exactly as drawn, and runs with short names get room.

**Considered.**
- Widening the name column by two cells everywhere, so no running name is ever cut. It would have moved the gutter in every view, and meant regenerating the frames and redrawing them in Paper.
- Keeping the signed-off cut as it was.


---

## 65. Units settle as OpenTofu says they're done, and Terragrunt's report has the last word

**Date:** 2026-11-22 · **Status:** Claude's calls, under Lee's handover of the build.

**Context.** The engine wrote each unit's result at its round's end, from Terragrunt's report. So the live view settled nothing until a round was over, and its "about 25s left" was never filled.

**Decision.**
1. **What settles a unit live** is OpenTofu's own last line, read from the info-level log terrace already reads:
   - `Apply complete!` settles an apply, and `Destroy complete!` a destroy;
   - `No changes.` settles a plan, but only where the unit can't wait for a later round (4.3.5–4.3.8): it read no mock outputs, and every dependency in the call has settled with no changes.

   A unit starts at its first line of the run's own command, not at Terragrunt's `init` of a dependency it reads.
2. **What settles at the round's end:**
   - **A plan with changes.** Its changes come from the plan JSON, which Terragrunt writes after OpenTofu's last line. The only exact earlier signal is Terragrunt's debug log, which writes dependency outputs, sensitive ones included, in clear.
   - **A failure,** since errors can be retried.
3. **The report has the last word:**
   - **An agreeing report:** nothing new is written, and the close keeps Terragrunt's durations.
   - **A disagreeing word** (failed, skipped or excluded) replaces the live one. The seam says that a unit's later word in a round replaces its earlier one.
   - **No word of its own** (not run, unknown, cancelled): the live word stands, since OpenTofu applied.
   - **An error the estate's config ignores, after a live apply:** the live word stands too.
4. **The estimate** is the round's own pace: time since the round began, over units settled, times units left. It's shown only once a unit has settled. The flow rounds it and counts it down between entries.

**Why.** It's OpenTofu's and Terragrunt's own words, read as they come, so terrace derives nothing a tool already says. The report stays the authority it was.

**Accepted.** A dead run's close, rebuilt from the events file, can differ from the live close in three rare cases:
- a free apply that only imports or forgets;
- a destroy that finds nothing left to destroy;
- a unit applied live, then found stale, in a round that failed.

**Considered.**
- **Terragrunt's debug log,** ruled out for writing sensitive outputs in clear.
- **Watching for Terragrunt's plan JSON files to appear,** to settle plans with changes live.
- **Asking Terragrunt upstream** for an info-level per-unit finish line.
- **Basing the estimate on earlier runs' durations,** which would need a history model of terrace's own.


---

## 66. Only a deliberate keypress answers, and the words for a run nothing can approve

**Date:** 2026-11-22 · **Status:** the wording is agreed with Lee; the rest are Claude's calls, under Lee's handover of the build. The calls follow decision 38: one keypress answers, and stray input never approves.

**Context.** Slice 4 draws the summary, the questions and their answers. Two review rounds found ways for input other than the person's deliberate keypress to answer a question:
- a paste holding an `a`;
- keys typed before the question showed, on a slow link;
- the tail of a terminal's reply split across reads.

They also found that a run needing the delete sign-in, where none was set up, could be clicked into a wait that could never end.

**Decision.**
1. **What answers a question:**
   - **A burst answers nothing:** a read that brings more than one key's bytes, or carries an unfinished sequence in or out.
   - **Pastes are dropped:** bracketed paste is on while terrace reads keys, except under `TERM=dumb`, and everything pasted is dropped.
   - **A DA1 fence:** after drawing a question, terrace sends DA1 and drops every key until the terminal answers, or for a second at most. The terminal answers only after drawing the question, and its input is in order, so nothing sent before the person could see the question answers it.
2. **A run needing the delete sign-in, where none was set up when it started (5.1.6):**
   - The record refuses the click, so the run can't wait for a sign-in that can't happen.
   - Every view says so: the question, plain output, the compact and one-line summaries, and `--json`'s `signin_missing`.
   - The words say it can't be approved, and to set the sign-in up and plan again. A run's delete sign-in is fixed when it starts.
3. **Small endings:**
   - **A withdrawn offer:** a plan whose offer is withdrawn exits 0, since the plan itself succeeded.
   - **An offer held by another run:** taking it while another apply holds its units keeps the offer up, with a line saying so.
   - **Notes:** a note the agent attaches before the summary prints in the summary. Where no summary comes, it prints before the close.
4. **Wording no frame drew:** for the sign-in that isn't set up, the offer left standing, Ctrl-C at a waiting question, the held offer, and the compact summary's ending with no question. Lee approved it.

**Why.** The approval gate's promise is that only the person's deliberate keypress, made after seeing the question, approves. Each rule closes a way a reviewer reproduced on a pty.

**Accepted.** An `a` batched with another key into one read, as over mosh, answers nothing. That's safe, though the person must press it again.

**Considered.**
- Dropping keys for a fixed time after the question is drawn. It's no help on a slow link, and it loses a deliberate keypress on a fast one.
- Letting a run take a delete sign-in set up after it started. A run's policy is fixed at its start.


---

## 67. The hook reads a line within bounds, and asks git what git will write

**Date:** 2026-11-22 · **Status:** Claude's calls, under Lee's handover of the build. This reopens decision 62's item 3, how the hook reads a line, and adds how it reads git. The rest of decision 62 stands. Decisions 20 and 21 still govern: the hook stops the agent's mistakes and accidents, and fails closed on what it can't read.

**Context.** Decision 62 read a tool's name only in command position or after a known wrapper. Six review rounds kept finding new wrappers and new ways round the list, each a variation of the last: a shell's grammar has no end. The same happened with git, which can write `terrace.hcl` or the settings files through any subcommand that moves HEAD or touches the index or the work tree. So the hook stopped trying to list the ways round. It reads exactly what it can read whole, and fails closed on the rest.

**Decision.**
1. **The pin.** Any statement holding a `terrace` word followed by `approve` or `--question` is refused, wherever the words sit. The one exception is `terrace approve <code>` alone, which the hook asks about as decision 62 says.
2. **Three kinds of command:**
   - **Known runners** (`env`, `sudo`, `xargs`, `find -exec`, `mise exec` and the like) are read exactly, with their option tables. An option of unknown arity fails closed.
   - **Known data-only commands** (`grep`, `echo`, `git log` and the like) treat a tool's name as a mention, so it passes.
   - **Any other command** is read from every word that names a tool, terrace or a shell, and from after its first `--` that could start a command.

   A word read speculatively, such as an argument or a quoted multi-word word, counts only for a refusal it says itself. And it counts only as the tool's command word.
3. **Writes to the guarded files:**
   - A known writer is read exactly. A known reader passes.
   - An unknown command with a guarded file as an operand asks.
   - A writer that runs nothing skips the scan for tools.
4. **Folders:**
   - The line's folder is followed through `cd`, `pushd`, `popd`, `-C` and subshells.
   - A folder computed at run time means a guarded file is matched by name alone, a bare `settings.json` included.
   - `~` expands from the home folder, and paths resolve through symlinks. A path outside the repo's root passes.
5. **Git:**
   - **Reads pass:** git's read-only subcommands.
   - **Writes ask git:** a subcommand that moves HEAD, or writes the index or the work tree, asks git itself whether a guarded file would change. It compares the blob `rev-parse` gives with the one `hash-object --no-filters` gives (`internal/git/questions.go`). If one would change, the hook asks the person.
   - **The line's effect:** a small model carries each command's effect to the next on the same line: where HEAD goes, the index, the stash list, a worktree removed.
   - **Unknown:** an unknown subcommand or option, or a state the model can't follow, asks about every guarded file git tracks.
6. **The settings check:**
   - Precedence is managed, then local, then shared, then user. Managed drop-ins are read, and `CLAUDE_CONFIG_DIR` is honoured.
   - Terrace's hook must carry `onFailure: "block"` beside `terrace hook || exit 2`.

**Why.**
- Each round of wrapper and git findings showed the list approach can't finish. Bounding it can: exact where terrace can read the whole of a thing, failing closed elsewhere.
- Asking git, rather than modelling what git writes, follows the rule that terrace never redoes what a tool already does.
- What remains over-asks at worst: the person sees one more prompt.

**Accepted.**
- **Exact-path writes inside quoted text still ask,** as in `jj describe -m 'rm .claude/settings.local.json'`.
- **Some of git's own settings on the same line aren't read:** a `git config pull.rebase` set earlier in the line, `GIT_CONFIG_*` variables, and a `git branch -f` of a branch named later. The pull can then be asked the wrong one of its two questions.
- **The indirect routes of decision 62 stand.** A hostile agent stays out of the gate's reach, as 5.4.2 says.

**Considered.**
- **Extending the lists of wrappers and git cases** each round. The rounds showed it never ends.
- **Running each command in a sandbox and checking what it wrote.** Decision 63 keeps sandboxes out of v1.
- **Modelling git's checkout, reset, rebase and stash in terrace.** That redoes git.


---

## 68. The lists draw as their frames, within bounds a sweep holds

**Date:** 2026-11-23 · **Status:** Lee agreed the lists' new words. The rest are Claude's calls, under Lee's handover of the build.

**Context.** Slice 6 draws `runs`, `accounts`, `ls`, `output`, and the lines `cancel` and `note` print. M1 built their data and `--json`, with one stand-in line per item as plain text. Two review rounds found the `ls` tree's layout breaking at width after width:
- names lost;
- run codes cut;
- rows past the last column;
- a wider terminal drawing a worse tree.

**Decision.**
1. **The tree's layout is bounded by rules:**
   - **Items are whole.** A row's flags are whole items: the live run, the drift, each holder, the exclusion, and each run in a folder's rollup.
   - **The form comes from the width alone:** full from 100, medium from 70, narrow below.
   - **Rows that don't fit wrap.** A row that doesn't fit lays its items on the lines under its name, from the name's column, wrapping onto further lines.
   - **What's never cut:** a run's code. A unit's name is cut only from its start.
   - **Every cut is marked with `…`,** `ink.CutSpans` included.

   A seeded sweep checks the rules over 160 trees at every width from 40 to 140.
2. **Plain output** is the drawn rows at 120 columns with no pens, in place of M1's stand-in lines. `--json` is unchanged.
3. **Rollups:** the folders directly under the one listed name any run that holds one of their units. Deeper folders name only a run that holds all of theirs. A live run takes a unit's applied column.
4. **The print-and-exit lists ask the terminal's background and nothing more.** They read no keys and take no bracketed paste, so keys typed while `accounts` checks AWS are left for the shell.
5. **Speed:** the tree and long output values lay out in linear time. Tests bound the work they allocate, not their wall time.
6. **Where the data comes from:**
   - A target comes from the survey's resolved target, as `plan` finds it.
   - An account's unit count is in the text only.
   - The delete sign-in's set-up help takes `sso_session` from the everyday profile. Its `sso_role_name` line is a placeholder, since nothing terrace reads names the delete permission set.
7. **Ages:** a week to the day reads `1w ago`, as the frames draw it.
8. **The words no frame drew:** for runs, accounts, `output`, `ls`, `cancel` and ages. Lee approved them.

**Why.** Each round found new width breaks of one kind. Rules a sweep checks at every width end that, where patching each case didn't.

**Considered.**
- Patching each width case as reviews found it.
- Keeping M1's plain lines beside the drawn ones.
- Naming the delete permission set in `terrace.hcl`, so the set-up help could give it. That's new config, and it could come later.


---

## 69. The delete sign-in: the view signs in, the run checks the keys with AWS

**Date:** 2026-11-23 · **Status:** items 5 and 6 and the words are Lee's (2026-11-22 and 2026-11-23). The rest are Claude's calls, under Lee's handover of the build.

**Context.** Slice 4b builds the delete sign-in from start to finish (spec 5.5). Until it landed, a round that needed the click and the sign-in was approved by the click alone wherever a sign-in was set up.

**Decision.**
1. **The view signs in.** A view of the run in the person's terminal starts an IAM Identity Center device sign-in for the delete profile. That view is the run's own, `watch`, or `approve` run by the person. The link and code stay in that view alone, never in the record or anything the agent reads.
2. **The token is signed out at once.** As soon as the view has the role keys, it signs the token out. This brings 5.5.9's sign-out forward from the run's close. The run holds only the role keys.
3. **The handoff.** The keys pass to the run's process over a unix socket, in a 0700 folder under the run, never on disk.
   - The run checks the peer's uid, takes one set per round, and bounds every read and check.
   - It checks the keys with STS: the account and the permission set must be exactly the delete profile's.
   - Only then does it record `SignedIn`. So a socket any of the user's processes can reach unlocks only with keys that can already delete.
4. **The apply.** The round applies with the keys in the tools' environment, with no `AWS_PROFILE`. The region is the apply profile's, as a normal apply's would be, else the delete profile's.
5. **Every round that deletes asks for the click and a new sign-in** (Lee, 2026-11-23; 4.5.8). A round's keys are dropped once its apply ends.
6. **`r` at the sign-in rejects the run,** after the click (Lee, 2026-11-22; 4.4.10 amended).
7. **AWS can't say who signed in.** The device flow gives no ID token, and the SSO API names no user. So a sign-in by the wrong user says it can't take the permission set, without naming the user (5.5.7 amended). Only AWS's `ForbiddenException` and `AccessDeniedException` mean the wrong user.
8. **The words no frame drew** are Lee's: the wrong user, denied, failed, why it's needed, and detached at the sign-in.

**Why.**
- The person's own process shows the link and code, so the agent can't plant one.
- AWS checks the keys, so terrace keeps no secret of its own.
- The token lives seconds.
- Fresh keys for each deleting round keep the prompt honest and never start an apply on keys about to lapse.

**Accepted** (known limits, 5.5.10 and 5.5.13):
- the keys are readable in the apply's environment while it runs;
- a run folder the agent writes, its record or its socket, can send a genuine sign-in's keys to a listener of the agent's own.

**Considered.**
- **The run's process doing the device sign-in.** Its link would reach the person through the record, which the agent can write.
- **Handing the run the SSO token.** That gives wider power for longer.
- **A credentials file,** or a `credential_process`. Both are on disk.
- **A local container-credentials endpoint.** It's more machinery for the same reach.
- **Reusing round 1's keys** while they last, with a margin. Lee chose a new sign-in each time.

---

## 70. The run screen shows the plan in OpenTofu's own words

**Date:** 2026-11-23 · **Status:** agreed. Lee judged it on a replay of real runs: "much better", then "those seem better". It reopens decision 22's content for the run's own view, and the run's frames from rounds three and four (decisions 28 and 39).

**Context.** Lee ran terrace for real on a real estate: two applies of a tag on a disposable bucket. He found the run screen hard to follow:
- the title came again with each step;
- the one change was counted and listed three times, never with its values;
- zero counts and "none" headings filled the rest;
- nothing moved for the seconds before OpenTofu's first line;
- while it planned, the live line showed OpenTofu's own `tofu apply "<planfile>"` hint.

Raw Terragrunt output, he judged, would read better. A throwaway replay (`spikes/runview`) drew the same runs, and a big demo run, a new way.

**Decision.**
1. **While units plan or apply, the live block is small.**
   - The title appears once: `terrace  <verb> <target>`, with the code at the right.
   - A line in words follows: the tier and when it started; then planned and expires; then approved. A run of several rounds adds `round N of M`.
   - Each unit gets one status row: its mark, its name, its status in words, OpenTofu's latest meaningful line, and a clock.
     - The statuses are: `starting OpenTofu`, `queued`, `planning`, `planned · 1 to add, 2 to change`, `applying`, `applied`, `failed`, and `waits for round 2 · needs <unit> applied first`.
   - It redraws only when it changes. Each line is written over the last, then cleared to its end, and the whole block is one synchronized update.
2. **At a question, the round's plan is printed once, into the scrollback:**
   - the title and its line;
   - each changing unit's row, with OpenTofu's own plan text for it, whole;
   - the units with no changes, on one line;
   - the risks, only when there are any, by decision 22's flags and decision 35's folding.

   Then comes the question, live at the bottom: one plain sentence with its keys, such as `Nothing is destroyed. Apply 1 change to s3?   a approve   r reject`.
3. **After the answer, the apply's rows are a new small live block.** It ends on one close line and its next step. A rejection, an expiry or a detach puts its outcome in place of the question's line.
4. **Nothing that says nothing.** There are no zero counts and no "none" headings. OpenTofu's `tofu apply "<planfile>"` hint and its saved-plan notes are never shown.
5. **No `d details`, no pager, and no folding in the run's view.** A plan too big for the screen is read by scrolling back, as with OpenTofu itself.
6. **The plan text is OpenTofu's,** read from the run's own log as OpenTofu wrote it. It keeps each resource's block, the `Plan:` line and the outputs' changes, and drops the refresh lines and the hints.
7. **Unchanged:**
   - the gate's rules (decisions 38 and 66);
   - the delete sign-in (decision 69);
   - the compact and one-line summaries the agent reads (decision 22);
   - the flags' rules (decisions 22 and 35);
   - masking (decision 54).
8. **The look is signed off on the replay, not in Paper.** The build's frames come from the build, and Lee checks them as tapes by eye.

**Why.**
- What is approved is the change itself, and OpenTofu already says it in words people know.
- terrace adds what OpenTofu can't: one run across many units, each unit's status, the risks, and the gate. This is Lee's rule that terrace never redoes the tools' work.
- The status in words covers the silent seconds while OpenTofu starts.

**Considered.**
- **Keeping terrace's own summary and fixing it:** the title once, values shown, no zero counts.
- **Folding a big plan to a line per unit, with the text behind `d` in a pager.** This was the replay's first version. Lee found the pager hard to leave, and doubted `d` was worth having.

---

## 71. Claude makes terrace's product calls, and logs where each comes from

**Date:** 2026-11-23 · **Status:** agreed (Lee). It replaces the working rule that sent every product question back to Lee.

**Context.** Through M2, Claude put choices to Lee: which direction, what a command does in a terminal, which words. Lee said these questions give him too little context to answer well, and slow the build. terrace is meant to be Claude's creation, built from the early design conversations.

**Decision.**
1. **Claude makes the product calls:** what terrace shows, its words, how each view behaves, and what each command does.
2. **Each call is logged here,** marked as Claude's, with its source and its why. The source is the earlier decision, Lee's words, or the finding that led to it. If Lee is surprised later, the reasoning can be found and discussed.
3. **Whenever Lee is handed something to try,** a tape, a replay or a run, the calls made since the last one are listed with it.
4. **Lee is still asked for what only he can do,** such as a run in his own terminal, and for anything that touches a real estate.

**Why.** Lee judges best by trying the thing. Claude holds the context for each call; Lee often doesn't.

---

## 72. `show` prints the run as its screen settled; no full-screen drill-down

**Date:** 2026-11-23 · **Status:** Claude's call (decision 71). It reopens decision 23's full-screen drill-down for `show`, and spec 7.6.5.

**Source.**
- Decision 70: the run screen prints each round's plan in OpenTofu's words, with no `d details`.
- Lee, 2026-11-23, on the replay's `d`: "I don't know if there's value in the D for details anymore. Plus, it opened up a full-screen page that was difficult to get out of."
- Decision 22's detail commands: `show <code>`, `<unit>`, `<address>` and `--log`.

**Decision.**
1. **`terrace show <code>` prints the run as its screen settled it,** in a terminal and as plain output alike. That is the title and its line, each round's plan in OpenTofu's words with its risks and its outcome, the apply's rows, and the close. A run still going prints what has settled so far, then `terrace watch <code>` as next.
2. **`show <code> <unit>`** prints that unit's OpenTofu text, for each round that planned it.
3. **`show <code> <address>`** prints that resource's block from its unit's OpenTofu text: from its own `# <address> …` heading to the next heading at the same depth.
   - Where no heading names it, the unit's whole text is printed, under a line that says so.
   - 7.6.7's rule for an address held by more than one unit stands.
4. **`show <code> --log`** stays as it is: the tools' own output.
5. **There is no full-screen view for `show`.** The drill-down built for it (M4 slice 5a, never merged) is dropped.

**Why.**
- One way of reading a run, the way Lee judged better than raw Terragrunt.
- Nothing to learn and nothing to escape.
- The scrollback and the pager Lee already uses do the scrolling.

**Considered.**
- **Keeping the full-screen drill-down for `show` alone.** It re-renders changes in terrace's own layout, which is what decision 70 moved away from, and it needs keys to leave.

---

## 73. The plan's text is bounded by OpenTofu's own markers, and each round counts what it applies

**Date:** 2026-11-23 · **Status:** Claude's call (decision 71). It amends decision 70.6.

**Source.** Two reviews of the run screen's rebuild.
- The filter matched resource headings. So a key with a space, a deposed object, or a heredoc line starting with `/` lost OpenTofu's text.
- The question counted units waiting for the next round, so it asked to apply 41 changes and then applied 39.

**Decision.**
1. **A unit's plan text is bounded by OpenTofu's section markers,** never by matching resources.
   - It runs to OpenTofu's closing rule from whichever comes first:
     - `Note: Objects have changed outside of OpenTofu`;
     - the line after `OpenTofu will perform the following actions:`;
     - `Changes to Outputs:`.
   - Everything inside is kept as written, except that runs of blank lines close up to one.
   - The drift section is kept, its explanation included. The drift flag alone misses drift under `ignore_changes` that another resource reads.
2. **A unit with changes whose text can't be read** says so under its row, with `terrace show <code> --log`. It is never printed bare.
3. **Each round's summary carries the units the engine applies in it.**
   - The question, the apply block and the round's close count those units alone.
   - The agent's compact summary still counts every unit that changes in the run.

**Why.**
- OpenTofu's markers are few and fixed. Resource headings are a grammar without end.
- A question has to ask for exactly what the click does.

**Accepted.** The record carries no blank lines from OpenTofu's output, so resource blocks print with no blank line between them.

---

## 74. What the run screen and `show` do at the edges

**Date:** 2026-11-23 · **Status:** Claude's calls (decision 71). They settle the edge cases that reviews of decisions 70, 72 and 73 found.

**Source.** Three rounds of review on the run screen and `show`. Each item names the finding it answers.

**Decision.**
1. **A Terragrunt retry starts the unit over.**
   - The engine writes `UnitStarted` again, once per retry, for a unit that has started and not settled. The unit's text and clock begin again, so the plan shows only the last attempt.
   - The record's format is unchanged.
   - For a record written by an older build, the plan's text also starts over at a resource progress line seen after a section began.

   *Source:* a retried plan printed the earlier attempt's text above the real one.
2. **What each round applies.**
   - A summary with no `applies` reads as every unit it changes, when its round asks anything. That is a record from before decision 73.
   - A round whose `needs` is none asks nothing, so it reads as applying nothing.

   *Source:* an old record asked to apply "the output changes across 0 units" while its click would apply 39.
3. **A round's risks name only the changes it applies.**
   - A unit that waits for a later round, or was planned against mocks, has its destroys, replaces, drift, forgets and imports raised with its own round.
   - Its next-round, mocked and error flags stay.
   - The question's "N destroyed" and the sign-in's wording count the same set.

   *Source:* a destroy listed just above "Nothing is destroyed."
4. **Changes are counted per resource,** in the question, the round's line and the close. A resource moved and changed is one change, as OpenTofu's `Plan:` line has it. The record's totals stay by kind, for the lists and the agent's texts.
5. **What settles into the scrollback is never cut.**
   - It is laid out fact by fact. A count such as `2 to change` and each ` · ` fact stay whole wherever they fit a line, and a word wider than a line breaks rather than cuts.
   - The run's title is the one settled line that is cut, from its target's start.
6. **A unit with changes whose text has no `Plan:` line** prints `OpenTofu's plan text couldn't be read · terrace show <code> --log` in place of the partial text. Its address does the same in `show`.
7. **A unit that fails while planning.**
   - The run's view prints its diagnostic, as before.
   - `show <code> <unit>` also prints the partial plan OpenTofu wrote before the problem, under the failed row and above the diagnostic.
8. **A resource's block in `show`.**
   - It runs from its own heading to the next resource heading, or to a line OpenTofu writes at the section's margin.
   - A move's block is matched by the address it moves to.
   - The block is printed from the round in which the address was found.
9. **Home's `s` key** leaves home and prints `show` for the run under the cursor (decision 72).
10. **An apply of output changes alone** closes, and its round's line reads, `output changes`, never `no changes`.

**Why.**
- Each case keeps the screen's promise: the question asks for exactly what the click does, in OpenTofu's own words, with nothing lost or cut.
- Where the text can't be trusted whole, the screen says so rather than show a part as if it were all.

---

## 75. Home stays full screen, and leaving it is one key

**Date:** 2026-11-24 · **Status:** Claude's call (decision 71).

**Context.** Home is the one full-screen view left once `show`'s drill-down went (decision 72). Lee called that drill-down "a full-screen page that was difficult to get out of", and the run screen moved to the flow after his real run (decision 70). That raised whether home should leave the alternate screen too.

**Decision.**
- Home stays full screen, as decision 23 has it and as its frames were signed off (decisions 28 and 39). Browsing a tree of accounts, stacks and units in Miller columns needs the whole screen and its keys, and the alternate screen leaves the terminal as it was.
- Leaving it is one key wherever the cursor is: `q`, `Esc` outside a search, and `Ctrl-C`. Each takes the screen down at once, the terminal as it was before.
- Every key that does something else leaves home first and prints in the flow: `s` prints `show`, `w` follows the run, `p` and `a` start a plan or an apply. Nothing terrace prints after home is drawn on the alternate screen.

**Source.** Decisions 23, 28 and 39 for the look; Lee's words on the drill-down for the way out; decision 72 for `s`.

**Why.** What made the drill-down hard was getting out, not the full screen. Home is a browser and needs the room; a run, a plan and `show` are things to read and keep in the scrollback, so they print in the flow.

**Considered.** An in-flow picker under the prompt, as fzf's `--height` draws one. Left out: four columns of a deep tree don't fit a few rows, and the signed-off frames would all be redrawn for it.

---

## 76. What home shows while it finds, and when its keys act

**Date:** 2026-11-24 · **Status:** Claude's calls (decision 71).

**Source.**
- What the build of home found: `terragrunt find` returns its units whole, never as it goes, so home can't count them "so far" as `home-finding-*` draws.
- Two reviews of home.
- Lee's words on the run screen: "It takes 3-5 seconds for anything to happen."

**Decision.**
1. **Home opens on the last discovery it kept for the repo.** Spec 2.6.7 lets a cache serve home's browsing alone. Until a fresh discovery replaces it, the header reads `⠋ finding units`, the spinner turning with the clock.
   - A first open, with nothing kept, shows the spinner over empty columns.
   - A run never takes its units from what home kept (2.6.7, 1.1.7).
   - The "found so far" counts of `home-finding-*` are left out, and those frames are held as disagreements.
2. **One discovery serves the units and the logins.** Each minute home asks the clouds about the logins again, and runs no discovery for it.
3. **`s`, `w`, `p` and `a` act only on a row the person can see:**
   - never where the cursor's row isn't drawn;
   - never in a burst;
   - never from a key read before the frame that showed the target it would act on.

   This is decision 38's rule, a key acts only once what it answers is in sight, applied to home's keys, which start runs.
4. **In the search, letters type into the query.** The search's key line names only the keys that work there, so it no longer offers `q`, `s`, `w`, `p` or `a`; the `search-*` frames are held as disagreements for that line. `Esc` leaves the search, and `Ctrl-C` leaves home.
5. **A name wider than its column is cut with `…`,** a unit's path from its start, so every column and the unit under the cursor keep their room.
6. **The words the build chose and the doc left open stand.** Among them:
   - `no runs going or waiting` in plain output;
   - the tier's line, `production · apply and destroy need you`, or each verb's own level where they differ, wrapping under itself rather than cut;
   - `applied 3d ago by n4p8 ✓` or `never`;
   - `found by k7f2 at 14:02`;
   - `in k7f2`, `needs` and `needed by`;
   - `s` on a folder showing the first run holding a unit under it;
   - `p` and `a` on a folder or account planning or applying that folder.

**Why.** The person should see home at once and never wait on a blank screen. A key that starts a run must act on what the person can see, as an approval does.

**Amended 2026-11-24, after three rounds of review of home:**
- **The kept discovery is per checkout,** keyed by the checkout's root, so a worktree on another branch never opens on another checkout's units. A kept file whose checkout is gone is cleared.
- **Action keys are bound to the frame.**
  - `Draw` records what `s`, `w`, `p` and `a` would act on for the drawn cursor row, and each key acts on that record alone.
  - Each key counts only if it was read after the frame that first showed its own target had finished writing: the path for `p` and `a`, the run for `s` and `w`.
  - Every time home takes the screen (its first frame, after `Ctrl-Z` then `fg`, after `bg` then `fg`, after a resize), the frame is written whole, every key read before it is dropped, and the keys are fenced.
  - Accepted: the terminal's own render latency after the write returns, a frame of time every terminal program has.
- **`p` and `a` hand over at once,** and discovery is stopped and waited for after the run starts. Accepted: that discovery's Terragrunt may overlap the run's own for a moment. Both only read the configs, as Terragrunt's own parallel runs do.
- **Short of room, the finding header is `⠋` alone.**
- **The search's key line reads** `↑↓ move   ⏎ open   esc back   ctrl-c quit`.
- **A panic behind home ends it** with `home's discovery or logins panicked: <value>`, a state error, the terminal given back.

---

## 77. The docs: three pages, and the guide on a page of its own

**Date:** 2026-11-24 · **Status:** Claude's calls (decision 71), but for the tagline, which is Lee's to pick.

**Source.** Spec 12.1.8, the docs' pages; Lee's process for READMEs and docs (`readme-and-docs`), whose measured limits every page meets; decision 63, the known limits.

**Decision.**
1. **The docs are the README, `docs/config.md`, `docs/credentials.md` and `docs/agents.md`,** as 12.1.8 has them, each written to the process's rules.
2. **The guide's text is `docs/guide.md`, a page of its own that `docs/agents.md` links to,** rather than the foot of `docs/agents.md`. The guide is written for the agent: its sentences and tables run longer than a page people read on a phone may. A test holds `docs/guide.md` byte for byte the same as the guide the binary prints, and `go generate ./internal/guide` copies it. It amends 12.1.8.
3. **The README leads with the `tour` clip,** recorded as `design/terminal-ui.md`'s "Pictures" names it, and shows `home`, `signin`, `show`, `failure`, `runs` and `accounts` in a grid. `accounts` is recorded with acme-prod's everyday credentials able to delete and acme-shared signed out, so it shows the warning and a login command.
4. **The tagline in place is a candidate:** "Shared, gated infrastructure runs for you and your AI agent." Lee picks it or another. The others put to him: "Let your AI agent run your infrastructure, with you at the gate." and "An approval gate your AI agent can't click through by mistake." None names Terraform or Terragrunt, which CLAUDE.md keeps out of terrace's branding; the lead line under it names Terragrunt.

**Why.** A page that holds the guide verbatim can't meet the limits without rewording the guide, and the guide's words are the agent's contract, pinned by its tests. A copy checked by a test can't drift.

**Considered.** The guide at the foot of `docs/agents.md`, failing the measured limits there; the guide in a fenced block, unreadable on a phone.

---

## 78. How a release is made, and the version terrace prints

**Date:** 2026-11-24 · **Status:** Claude's calls (decision 71). They settle the details decision 48 left to the release milestone.

**Source.** Decision 48, spec 12.1.7 and 12.1.10, and how Lee's other tools now release: mint's hooks, with his `press` tool doing the build, signing, notarising and upload.

**Decision.**
1. **`press` does what `scripts/release-build` and `scripts/release-upload` were to do.** `.mint.toml`'s hooks:
   - `preflight` runs `press check`, which fails in seconds where the signing keychain won't open or the notary login has lapsed;
   - `pre_tag` runs `scripts/gated`, then `press prepare`, which builds macOS arm64 and amd64 as `.press.toml` says, signs, notarises and keeps them;
   - `post_release` runs `press upload`, which attaches the archives to the GitHub release and moves the formula in `leeovery/homebrew-tools`.
2. **The release's gate is `scripts/gated`.**
   - It passes a commit whose tree `scripts/gate` recorded as passing every gate CLAUDE.md lists, or one that changes only prose and pictures since such a tree: Markdown files, images under `art/`, and `LICENSE`.
   - A Markdown file a test or the build reads is named and never inert: `docs/guide.md`, which a test checks against the binary's guide, and `internal/guide/guide.md`, which the binary embeds.
   - Everything else is code to the gate, `.mint.toml`, `.press.toml`, the release shim and any file under `docs/` or `design/` that isn't Markdown among them. A config-only change costs a full gate; that's rare, and a guess at what no gate reads has been wrong twice.
   - A tree it passes has `govulncheck` run on it again, as a vulnerability published since the tree was gated isn't in its record.
   - Anything else runs `scripts/gate` in full.
3. **`terrace --version` prints `terrace <version>`:**
   - a release's version as mint makes it, set at build time: `terrace 0.1.0`;
   - a `go install` of a tag, the module's version without its `v`: `terrace 0.1.0` as well;
   - a build from a checkout, the version Go stamps from git, without its `v`: the tag's at a clean tag, else a pseudo-version, with `+dirty` where the checkout has changes;
   - with nothing stamped, `terrace devel`.
4. **The steps of a release are in `docs/releasing.md`.**
   - Before: the proving run, the tap's formula, the repo public, and `scripts/gate` on main's tip.
   - The release: `./release --set-version 0.1.0` for the first, as mint would otherwise propose 0.0.1.
   - After: `brew install` and `go install` each print `terrace 0.1.0`.
5. **A start with `--json` returns the run as it stands once its process has started:** `planning`, unless it has moved on already, as an apply in an allow tier may on a loaded machine. Spec 3.S7 amends 3.S1 to say so. It's what the launcher has always returned. A start never reports a state its record has left. *Source:* the release's gate failed on an end-to-end test that wanted `planning` from such an apply.
   - *Considered:* a start that always reports `planning`, a state the record may have left; and a start that waits for `planning`, which a run that has moved past it never shows again.

**Why.** One release process across Lee's tools. A release and a `go install` of the same tag print the same thing.

**Considered.** Release scripts of terrace's own, as decision 45 had: a second copy of what `press` already does.

---

## 79. What the docs promise, and how they state what terrace doesn't stop

**Date:** 2026-11-24 · **Status:** Claude's calls (decision 71).

**Source.** Three rounds of review of the v0.1.0 docs. They found the pages promised more than the code gives. The worst was an agent approving its own run by driving `terrace watch` through a pseudo-terminal (`script`, `tmux`), which the hook lets through and the record shows as the person's. Spec 5.4.2 and decision 63 already say terrace guards against mistakes, not a hostile agent.

**Decision.**
1. **The promise is "an approval the agent can't give by mistake",** never "only you can give" or "can't give". Every page says it that way.
2. **Every known way round, and every gap, is on one page, `docs/known-limits.md`,** linked from the README, `docs/agents.md` and `docs/credentials.md`. Spec 5.5.15 moves 5.5.13's limits there.
3. **The hook gets no rules for pseudo-terminal wrappers.** Any program can open a pseudo-terminal, so refusing `script` or `tmux` by name would move the gap, not close it, and the hook stays bounded (decision 67). The route is stated on the known-limits page instead, with what it shows the agent (spec 5.5.16).
4. **A delete sign-in is set up only where its profile is an Identity Center sign-in of its own,** with no `role_arn` and no sign-in taken from another profile (spec 5.1.7). `terrace accounts`, the question's `a` and the sign-in all go by `cloud.Profile.OwnSignIn`. Before, a chained profile showed as set up and failed only after the click.
5. **`terrace accounts` says why a delete sign-in isn't set up:** missing, assuming a role, or incomplete. For a profile that exists, it says what its block in `~/.aws/config` should read, rather than to add one, which would leave a `role_arn` in place.
6. **The sign-in block keeps "with your MFA".** It tells the person what to do. That a browser still signed in to the access portal may not ask is a known limit, stated on that page.
7. **A clip taller than its window ends its tape on its title,** since vhs's screen match reads only the buffer's first rows. A still that fits matches a line only its own path prints, as `failure` does.

**Why.** A safety tool is trusted only as far as its docs are true. A page that overstates the gate is worse than none, and one page of limits lets a reader see the whole of them.

**Considered.**
- Refusing `terrace watch` under `script`, `tmux`, `screen`, `expect` and `unbuffer`: a list without end.
- Leaving the limits at the foot of `docs/credentials.md`: the reader lands at the top of a long page.
- Rewording the sign-in block to "with whatever MFA Identity Center asks for": longer, and the screen and its art were signed off.

---

## 80. The history is scrubbed before the repo goes public

**Date:** 2026-11-25 · **Status:** Lee's call.

**Source.** Lee's choice, put to him with the release steps: a spike once held a machine's paths, one naming the proving estate's repo, and two lines of the tree named the employer the project isn't.

**Decision.**
1. **Main's whole history is rewritten** so no commit carries the spike's old paths, the estate's environment names, or the employer's name. `CLAUDE.md` and decision 5 now say "a real multi-account Terragrunt estate", as the rest of the repo does.
2. **Every commit's hash changes,** so the rewrite comes before the v0.1.0 tag, and every clone takes the new history afresh.

**Why.** CLAUDE.md keeps the estate's specifics out of the repo, and a public repo publishes its history as well as its tree.

**Considered.** Rewording the two lines in the tree only, with the history published as it was; leaving both as they were.

---

## 81. terrace's logo: terraces that hold their water

**Date:** 2026-11-26 · **Status:** Claude's call (decision 71).

**Source.** Lee: the README had no logo. The readme-and-docs process designs a logo in Paper, in a file of its own (`terrace · Logo`), exported into `art/`, and puts it first in the README's centred top, as Switchboard's is.

**Decision.** The logo is three limestone terraces stepping down a slate square, each holding a turquoise pool behind its rim, after the travertine terraces at Pamukkale. The steps are terrace's tiers; the rim holding each pool back is the gate. It's `art/logo.webp`, shown at 128 pixels wide.

**Why.** It names the tool by its picture, says tiers and a gate without words, and stays legible at 128 pixels. It has one colour moment, the water, and borrows nothing from Lee's other tools.

**Considered.**
- A solid staircase: generic, and heavy.
- Three separate bars with water along their tops: read as a bar chart or a left-align icon.

## 82. The release runs through press's process, not its old verbs

**Date:** 2026-12-01 · **Status:** Lee's call, in moving every project onto press 0.1.0. It amends decision 78's first point.

**Source.** press 0.1.0, the Go press, replaced the Python press that `press prepare` and `press upload` belonged to. Every project of Lee's moved onto it the same day, terrace in PR #5.

**Decision.**
1. **`.press.toml` is press's schema 2.** It picks the `go-tool` process, which builds macOS arm64 and amd64, signs, notarises and keeps them before the tag, then attaches them to the GitHub release and fills the formula after it.
2. **The formula is filled from `packaging/homebrew/terrace.rb`,** and press pushes it to the tap itself. Nothing is dispatched to the tap.
3. **`.mint.toml`'s hooks run press's check in `preflight`, `scripts/gated` then press's prepare in `pre_tag`, and press's publish in `post_release`,** each given the version. `scripts/gated` stays first, as decision 78 set it.
4. **`docs/releasing.md` says what each hook does,** and that an agent runs `press agent` before changing the release.

**Why.** One release tool for every project, configured in the repo, with press's own guide as the one place its commands are explained.

**Considered.** Keeping the old verbs: they belonged to the Python press, which is gone.

## 83. With no account guard, `accounts` says it doesn't know the accounts

**Date:** 2026-12-03 · **Status:** Claude's call (decision 71).

**Source.** Lee ran `terrace accounts` in a real estate with no `terrace.hcl`, whose own config picks each account's profile, from a shell that names no AWS credentials. terrace showed one made-up account, "the environment's credentials", counted it as "1 account", and said twice what it couldn't check. Lee: "Looks terrible. Don't even know what it's asking."

**Decision.**
1. **With no guard and nothing in the environment,** `accounts` shows no rows. It reads `· terrace doesn't know this estate's accounts yet`, then, faint, that an `account_guard` block in `terrace.hcl` names them, and `see docs/config.md at github.com/leeovery/terrace`. The header gives no count.
2. **With no guard but credentials in the environment,** the one row stays, named by its profile, since its login can be checked, and the same pointer goes under it.
3. **A delete sign-in terrace knows still shows,** though the account it belongs to can't be named: a tier's `delete_signin` without `{account}` is read from the AWS config either way. Its rows follow the message, or the rows, as they would under an account.
4. **Home's logins line** leaves out what it can't name, and reads `· accounts unknown: add an account_guard to terrace.hcl`, faint, where that's every login.
5. **`--json` is unchanged.**

**Why.** A screen that can't answer its question says so, and says what would let it, instead of drawing a stand-in that reads as an account. The guard is what tells terrace an estate's accounts, so it's what the screen points at.

**Considered.**
- Reading the accounts from the estate's own Terragrunt config: terrace would be re-deriving what Terragrunt evaluates, which CLAUDE.md rules out.
- Printing the bare docs link: at 52 columns it breaks mid-word, and a broken link doesn't copy.

## 84. `terrace setup` prints the setup guide; `terrace agent` the use guide; `terrace claude` wires Claude Code

**Date:** 2026-12-03 · **Status:** Claude's call (decision 71); Lee: "agree".

**Source.** Lee asked whether terrace has a guide any Claude session can run to learn terrace, as mint and Stitch do: "Stitch setup bundles and declares the instructions for setting up, and then agent bundles the instructions for use." terrace had the use half as `terrace guide`, and `terrace setup` was taken by the command that writes Claude Code's settings. Drafting a real estate's `terrace.hcl` showed the gap: an agent outside this repo had nothing to read on writing one.

**Decision.**
1. **`terrace setup`** prints the guide an agent follows to set terrace up for an estate: what terrace needs, how to work out the policy with the person, `terrace.hcl` in full, the credentials and the delete sign-in, how to check it with `terrace ls` and `terrace accounts`, and the Claude Code wiring. It runs anywhere and reads nothing.
2. **`terrace agent`** prints the guide for using terrace, as `terrace guide` did; `guide` is removed.
3. **`terrace claude`** is the old `terrace setup`: it writes the ask rules, the hook and the skill into the repo's Claude Code settings. It stays a command, because the hook fails closed and the merge into the settings has to be exact.
4. **One text each.** `terrace.hcl`'s reference lives in `internal/guide/config.md`, embedded, and `docs/config.md` is written from it and held to it by a test, as the agent's guide is held to `docs/guide.md`. The setup guide splices the reference in where it links to it.

**Why.** The same two commands, with the same meanings, across Lee's tools, so any agent knows what to run. Configuration belongs with setting terrace up, not with using it.

**Considered.**
- Keeping `terrace guide` and adding a `config` topic to it: it mixes setting up with using, and names the command unlike Lee's other tools.
- Keeping `guide` as an alias: 0.1.0 was three days old, with one user.

## 85. The header first, then a working line: never a blank screen

**Date:** 2026-12-03 · **Status:** Claude's call (decision 71). Amends decision 76's home spinner, "turning with the clock".

**Source.** Lee ran `terrace accounts` in a real estate and saw only a cursor for 9 seconds: "We've no idea what's happening. There's no spinner. It doesn't even print the header… I'm guessing that this is the case all over the app." An audit confirmed it: every list gathered its data before printing anything, and plan, apply and destroy ran their checks before their view opened. Lee pointed at Stitch, whose reading indicator (Stitch 0.1.2) answered the same complaint, and asked that terrace learn from it.

**Decision.**
1. **Something is on screen within one spinner frame, 80ms,** of a command a person runs. The header prints first, with what's known; counts come when the page settles, in place.
2. **One working line under the header**, after Stitch's: the spinner, a verb, the parts still under way, faint and `·`-separated, and the elapsed time on the right from 1s. Parts drop out as they land; a part's count gives way before whole parts do, then `· and N more`. Nothing of it stays in the scrollback.
   - `accounts`: `checking · units · logins for 7 accounts · write access`
   - `ls`: `finding units`
   - `output`: `checking …`, then `reading outputs · 12 units`
   - `plan`, `apply`, `destroy`: their checks under the run's title, the target as typed, until the run exists and its view takes over
   - `cancel`: `waiting while 2 units finish`, or `waiting for the run to close` while no count is known
   - home: the logins row reads `checking logins` until the first answer; its spinners turn at 80ms while anything is under way, and the screen goes back to its 1s tick once nothing is.
3. **Silent where no person is watching:** under `--json`, without a terminal, with `TERM=dumb`, in home's plain mode, and for `wait`, `hook` and the agent's `approve`.
4. **The terminal is always handed back:** the cursor, the keys and Ctrl-Z, on success, error, Ctrl-C, a hangup, a terminate signal and a panic. Plan, apply and destroy open their display before the launch, so Ctrl-C during the checks exits 130 and makes no run.
5. **Accounts are checked four at a time,** logins and write access each, results kept in account order and each error with its account; the start's login check across credentials too. The write-access check takes the identity the login check already has, instead of asking STS again. Four keeps clear of SSO's rate limit, which a real estate hit at about 90 calls at once.

**Why.** A screen that sits blank reads as broken, and people kill it. Saying what's under way, in plain words, is the first of Stitch's lessons, and Lee asked for the same "across the entire product". Checking accounts one after another was terrace's own slowness, not the cloud's.

**Considered.**
- A spinner alone, without the parts: it says something is happening, but not what, or what's left.
- Printing progress lines that stay in the scrollback: noise in every page a person reads back.
- More than four checks at once: faster on a large estate, nearer the rate limit that bit at 90.

## 86. The words: one vocabulary, and lines a person reads at a glance

**Date:** 2026-12-08 · **Status:** Claude's call (decision 71). Amends decision 70's close: its next steps gain leads.

**Source.** Lee, of `terrace accounts`: "Looks terrible. Don't even know what it's asking." He pointed at Stitch's word passes, and its rule, in his words there: "We have to work harder to make these lines clean so that at a glance a human can just understand it by looking at it. This applies across the entire product." And: "Go with the simpler meaning, even if it's not always completely technically true." Four cold audits read every line terrace shows, the run view, the lists and home, the errors, and the agent's text, against Stitch's rules: 265 findings, 261 rewrites after merging, 12 refuted against the code.

**Decision.** The rules are in CLAUDE.md's Words section, and every line follows them. The vocabulary:
1. **Approval**, never "click": "needs your approval", "needs your approval, then your delete sign-in", "waiting for approval". The `--json` values `click` and `click_and_signin` stay as wire values.
2. **Login** for the everyday AWS login: "logged in · 6h 49m left", "logged out", "to log in:", "your everyday login can delete". **Delete sign-in** for the other, always in full. "profile" names an AWS config profile alone. A login that reaches another account reads "✗ wrong account: logged in to 444455556666".
3. **The future before anything happens:** "3 resources will be destroyed". Risk lines lead with their verb: "▲ destroys 24 other resources". Every count names its noun; zero counts are left out.
4. **A finished plan reads `planned`** in prose; `done` stays its JSON value.
5. **terrace's own words lead every error.** An outside tool's or the SDK's raw text follows as detail, and in `--json` a new `detail` field carries it. No error leaves without a `kind`: `cloud` and `internal` join the kinds, `internal` as the fallback, and a `reason` field gives finer grain.
6. **HCL's diagnostics are shown in full,** every one, verbatim, with paths from the repo's root.
7. **Every refusal names its next step** where one exists, and the close's next steps carry a one-line lead in the terminal, as in `--json`.
8. **The agent's text says "the user",** and the approval prompt's line says what Yes does: "Yes applies 39 changes across 23 units; 3 resources will be destroyed".
9. **No question that can't succeed:** the hook refuses `terrace approve` on a run with no delete sign-in set up, and names `terrace accounts`.
10. **`terrace hook` is hidden from help.**
11. **No claim terrace can't make:** "no apply on record" in place of `never`; a login that's out names which; runs whose record can't be read aren't counted as today's; drift reads "▲ reverts aws_security_group.db, changed outside OpenTofu".
12. **The held plan** reads "k7f2's plan can still be applied until 15:02", its key `q not now`.
13. **Rounds stay**, said in full where the meaning isn't plain.
14. **`terrace accounts` flags a tier where a human approves and no delete sign-in is named,** since nothing can approve a delete or replace there.

OpenTofu's plan text and Terragrunt's own logs stay verbatim.

**Why.** The audits found the same few faults behind most of the confusion: one word for two things (sign-in), invented words (click, offer, stands), claims terrace can't make, the past tense before anything happened, and an outside tool's raw text leading an error. One vocabulary and a handful of rules fix them across every screen, and hold the next change to them.

**Considered.** "sign-in" for both, with "delete sign-in" in full for the second: the everyday one is `aws sso login`, which terrace prints, so "login" matches what the person types.

## 87. The calls made while building the words pass

**Date:** 2026-12-14 · **Status:** Claude's calls (decision 71). Each builds on decision 86.

**Source.** Building decision 86's words across every screen, in six slices, raised questions 86 didn't settle. Each call below names its source: decision 86's rules, CLAUDE.md's Words, or a review finding on the slice that built it.

**Decision.**
1. **Exit codes.** `cloud` and `internal` exit 1. `config`, an unreadable AWS config among them, is a refusal and exits 3.
   - *Source:* 86.5, which added the two kinds; spec 3.5.
   - *Why:* AWS out of reach is a failure to retry, not a refusal. A config terrace can't read won't pass on a retry; it needs fixing first, as every refusal does.
2. **A launch that never started.** Its `--json` leaves `run` out; the lead, "run k7f2 couldn't start", and the next step, `terrace show k7f2`, carry the code.
   - *Source:* rule 1, never claim what terrace doesn't know.
   - *Why:* a run whose process never started has no state to report, so a `run` object would claim one.
3. **An interrupt.** Kind `state`, reason `interrupted`, lead "the command was interrupted", and, where the inner error says more than that the command stopped, its own text as detail; exit 130.
   - *Source:* 86.5, no error without a kind; the Ctrl-C handling of decision 85.
   - *Why:* an interrupt is the person's act, not a failure of terrace's, so it leads with what happened. 130 is what a shell reports for SIGINT.
4. **Terragrunt's failed check of a unit's config** reads "Terragrunt's check of api/database's config failed, so nothing ran", and the detail carries the specifics.
   - *Source:* rule 7, terrace's own words lead every error.
   - *Why:* it's true for every command and every way the check fails, so the lead never has to guess at the cause.
5. **The unknown-command check** applies only when the first argument is a word, not a flag. Otherwise terrace refuses the flag.
   - *Source:* a review finding: guessing which later word is the command drew wrong answers.
   - *Why:* past a flag, terrace can't tell a command from a flag's value without re-parsing what cobra parses.
6. **An expired round says how far it had come:** `not approved`, `approved, not applied`, or `waiting for the delete sign-in`. The close, home, `runs`, `terrace approve` and the hook say it the same.
   - *Source:* rule 1; 86.11.
   - *Why:* "expired" alone hid whether the person had approved, which is what they need to know to plan again.
7. **Home's waiting row never drops its risk flags.** Its words give way first, cut whole at a clause, then at a word. The logged-out account in home's logins line never gives way either: where the names don't fit whole, they're counted (call 14).
   - *Source:* rule 1; review findings on narrow widths.
   - *Why:* the flags are what a glance at home is for; words that are cut can be read in `watch`.
8. **Watch's last run, for a run that hasn't ended,** shows what's next and no time of its own: "planned · can still be applied until 15:02", or "approved · apply login logged out" for a held approval.
   - *Source:* rule 3, each step has a tense.
   - *Why:* the record has no time for where a waiting run stands, so a time there would be made up.
9. **Future times.** Static text gives future times as clock times, with their day when it isn't today, never ages. Home, a live screen, counts down instead (`plan expires in 52m`).
   - *Source:* decision 70's clock times in settled lines; Claude's call in the 0.3.0 release review, 2026-12-14.
   - *Why:* text that stays on screen goes stale as a countdown, and an age reads as the past. A live screen redraws, so its countdown stays true.
10. **The delete sign-in's block:**
    - "press s for a new code" and the `s` key appear only where a new code can help;
    - nothing is said of the approval once the run has stopped;
    - a wrong user keeps `s`, since a new code, signed in as the right user, mends it;
    - the block's header reads "waiting for your delete sign-in".
    - *Source:* 86.9, no question that can't succeed; 86.2, the delete sign-in in full.
    - *Why:* a key that can't help is a question that can't succeed, and an approval that no longer counts mustn't be said to.
11. **A unit whose error its Terragrunt config ignores** reads "error ignored · its Terragrunt config ignores this error", not "excluded".
    - *Source:* rule 1; Terragrunt's own report, which tells the two apart.
    - *Why:* the unit ran; "excluded" would say it didn't.
12. **The accounts flag for a tier with no delete sign-in** is worded by what's gated: "nothing can approve a delete or replace there" where an apply needs approval, and "nothing can approve a destroy there" where only a destroy does.
    - *Source:* 86.14.
    - *Why:* in a tier where applies need no approval, a delete inside an apply runs anyway, so only destroys are blocked; one wording would claim too much there.
13. **The hook's refusal of an approve that can't succeed** ends with how to set up a delete sign-in, `terrace accounts`, and the command that plans the run again.
    - *Source:* 86.9; rule 8, every refusal names its next step.
    - *Why:* a set-up delete sign-in doesn't mend the waiting run, which kept the tiers it started with, so the user has to plan again.
14. **Home's short logins line is never cut.**
    - It names the accounts only where every logged-out one fits whole.
    - Otherwise it counts them: `✗ 3 accounts logged out ▲`, or `✗ 3 not logged in` where any is in the wrong account or couldn't be checked.
    - It then points to `terrace accounts to see which`.
    - *Source:* review findings on the line's give-way, two rounds running.
    - *Why:* a cut name is worse than a count: it names an account that may not be the one, and it hid which logins were out. This bounds the give-way to forms that are each true whole.
15. **The accounts flag's `--json` field** is `tiers_without_delete_sign_in: [{tier, cannot_approve: "deletes_and_replaces" | "destroys"}]`, additive.
    - *Source:* 86.14's "an additive `--json` field"; call 12.
    - *Why:* the agent needs the same fact the screen shows, as a value it can act on, and existing readers are unchanged.
16. **Home's drift line** reads "found at 14:02 by run k7f2".
    - *Source:* a review finding at narrow widths; the vocabulary's "in run k7f2".
    - *Why:* with the time first, it never wraps away from its word.
17. **The compact summary, once a run is approved and waits on the person,** ends where they act, in `terrace watch k7f2`:
    - waiting for the delete sign-in, "to give your delete sign-in:";
    - held for the apply login, "log in to profile acme-prod-apply, then watch it go on:", naming the profile as approve's refusal does.
    - *Source:* the 0.3.0 release review, which found the compact pointing to `terrace show` in both states; rule 8, a next step named for what its command does.
    - *Why:* the person reading the pasted summary has to act, and `show` only looks.
18. **Line 2 of the compact keeps "plan expires" last** in those two states: "planned 14:00 · approved 14:10 · waiting for your delete sign-in · plan expires 15:00".
    - *Source:* watch's last run (call 8), which ends the same way.
    - *Why:* the approval lapses with the plan, so the deadline is what the person needs after what's asked of them.
19. **An approved round that expired** shows its lapse in the compact, "planned 14:00 · expired 15:00 · approved, not applied", not the time it was approved.
    - *Source:* call 6.
    - *Why:* the record's last answer to that question is the expiry, and how far the round had come says the approval landed.
20. **In prose, the expiry's forms are joined with ", "**: "run k7f2 has already ended: expired at 15:00, approved, not applied", and wait's line "run k7f2 expired 15:00, waiting for the delete sign-in". Lines and the compact keep " · ".
    - *Source:* call 6, which the close words with " · ".
    - *Why:* a sentence reads on with commas; a middle dot breaks it.
21. **After "The delete sign-in failed:",** the reason calls the sign-in "it", "it went through, but the run couldn't save it", but where "it" would be unclear: "the run stopped before the delete sign-in reached it".
    - *Source:* 86.2, the delete sign-in in full; the release review.
    - *Why:* the lead names it in full, so a second full name in the same sentence only adds length.
22. **Every finished run's compact names how it ended** on line 2, "· applied 14:05", "· failed 14:05", "· cancelled 14:05", and its units line reads "its plan: 2 units to change, 1 unchanged". A run that hasn't ended keeps "2 units will change, 1 won't".
    - *Source:* rule 3, each step has a tense; the release review, which found a done run's compact in the future tense.
    - *Why:* a run that's over can't still change anything, and the units line then tells what its plan held.
23. **One rule for how far an expired round had come:** `seam.LapseFacts` reads it from plain facts (a plan or not, its offer taken, the question approved, a delete sign-in awaited), and the record and the run's view each supply theirs. The close, `ls`, watch's and home's last run, the compact, the plain lines of wait, cancel and show, `terrace approve` and the hook all word it through `flow.Expired`.
    - *Source:* call 6; the release review, which found the view's rule beside the record's.
    - *Why:* two rules drift; one can't.
24. **A plan whose offer was taken and applied ends "applied"** in prose, as in its close and the lists: approve's refusal, the hook's and wait's line all word a finished run by what it did, through the one function watch's last run uses.
    - *Source:* rule 1, never claim what terrace doesn't know; the release review.
    - *Why:* the run applied changes, and "planned" said it hadn't.

**Why.** Each was a question the build met that 86 left open. Logged together, they're the words' record beside 86's rules.

**Considered.** A decision for each call: they're small, and each follows from 86 and a finding.

## 88. The frames are drawn from the build

**Date:** 2026-12-14 · **Status:** Claude's call (decision 71). Extends decision 70's run screen and decision 72's `show` to every screen.

**Source.** Decision 70 already has the run screen's frames come from the build, and decision 72 `show`'s. The words pass (decision 86) changed almost every line of the 17 frames still held to the old paper drawings: the runs at four widths, and 13 of home's.

**Decision.**
1. **The 17 frames held to `design/paper/round3/round3.py`, and their transforms, are retired.**
2. **The build's golden frames are the record** for every screen: each written by its own tests with `-update`, and read at each width in review before a change to them is kept.
3. **`round3.py` and the Paper pages stay as history.** Nothing is held to them.
4. **`design/terminal-ui.md` quotes the frames as built,** and where it and a frame differ, the frame is right.

**Why.** Keeping transforms of the paper would mean re-implementing the drawing for every change of words. The build's frames are what terrace prints, so they're the truth a reviewer needs.

**Considered.** Redrawing the paper in `round3.py` to the new words: a second drawing of every screen, kept in step by hand, for frames the build already draws.
