# terrace: preliminary design

**Status:** preliminary. Lee is the author and decision-maker; Claude is the design partner and the agent terrace is first being built with. This document gathers the thinking from the discussions between 1 and 20 October 2026 into one place, as the starting point for a fresh pass over the whole design. Nothing here is final. Each point is marked:

- **Agreed (date):** settled in discussion. Still open to the fresh pass, but expected to stand.
- **Proposed:** recommended, waiting on a decision.
- **Open:** not yet discussed, or reopened.

Decisions and their reasoning are logged in [`decisions.md`](decisions.md). This document says what terrace is; the log says why.

---

## 1. What terrace is

terrace is a single Go binary that sits on top of Terragrunt and OpenTofu/Terraform. It adds three things those tools don't have:

1. **Shared, visible runs.** Every plan and apply, whoever starts it and from whatever surface, writes a run record that any surface can follow live. The human sees what the agent is running and the agent sees what the human ran.
2. **Policy.** A config file says which parts of the tree are dangerous and what each verb needs there: allowed, needs a human, or never.
3. **A real human gate.** Where a tier says a human must approve, the approval is an act only a person can perform. An agent can plan anything, but it cannot approve.

It does not reimplement anything Terragrunt or OpenTofu already does: ordering, dependency outputs, state, locking, plan binding.

## 2. Why it exists

**The original problem.** A human and an AI agent were working the same multi-account Terragrunt estate. When the agent ran Terraform, the human couldn't watch the logs as it ran, and the reverse was true too. A wrapper (TypeScript on Bun, inside the estate's repo) was built as the shared surface: one core, a CLI menu for the human and an MCP server for the agent. It added an account guard and safety tiers.

**What went wrong (1 October 2026, building a production account).** The wrapper had drifted from "a thin, safe front door onto Terragrunt" into reimplementing parts of Terragrunt: saved plans for whole folders, and a `deploy` command that walked the dependency graph by hand. During the build:

- On Terragrunt 0.67, with the relative working directory the wrapper used, `--terragrunt-out-dir` wrote every unit's plan to the same file. A multi-unit "plan bundle" held one plan; the others were overwritten. An absolute working directory fixed the layout but scattered stray directories outside the bundle.
- A unit planned before its dependency existed silently carried Terragrunt's mock outputs (`arn:aws:s3:::mock-bucket`). Applying that plan would have created IAM roles for a bucket that didn't exist.
- Terragrunt swallowed OpenTofu's own diagnostics: a `prevent_destroy` refusal came through as a bare `exit 1`.

The build was finished unit by unit, with a fresh plan just before each apply.

**The lesson:** keep the layer thin. Let Terragrunt order units and pass outputs; terrace adds visibility and policy only.

**Why it's still worth building (29 October 2026).** Lee's first tooling existed so he didn't have to recall the tools' verbose syntax. The MCP server was added because the agent couldn't drive a tool that needed a terminal. Both reasons matter less now that the agent drives most runs. What's left is what the agent running Terragrunt directly can't give:
- policy that depends on which units a command touches
- an approval the agent can't give, tied to the plan Lee reviewed
- one live view of every run
- the same risk flags on every plan

The agent drives most runs and reports back. Lee can still browse, plan and apply from a surface.

**Why standalone (2 October 2026).** The idea is useful to anyone pairing with an AI agent on infrastructure, so terrace is its own open-source project. It is used by the estate it came from, but it isn't built for it. That means it can't assume anyone's layout.

## 3. Principles

| Principle | Status |
|---|---|
| **Thin layer.** Terragrunt and OpenTofu do the work. terrace builds the command, runs it, records it and applies policy. | Agreed (2026-10-02) |
| **One code path.** A unit is a folder of one. Every verb behaves the same on one unit and on a folder. | Agreed (2026-10-02) |
| **No layout assumptions.** terrace asks the tools what the repo contains instead of expecting a tree shape. | Agreed (2026-10-02) |
| **Every run is shared.** Any run, from any surface, writes a record any surface can follow live. | Agreed (2026-10-02) |
| **The human gate is real.** Approval is a human act. terrace's own interfaces give an agent no way to approve. | Agreed (2026-10-02) |
| **Strict by default.** A missing or incomplete config is too strict, never too loose. | Agreed (2026-10-03) |
| **The tools' own words.** OpenTofu and Terragrunt diagnostics reach the user verbatim. | Agreed (2026-10-02) |
| **Show the impact, not the output.** People approve against a clear summary of what will be added, changed and removed, with the dangers flagged, not against raw plan output. | Agreed in principle (2026-10-15); design open, see §8 |
| **Never log in.** terrace detects missing or wrong credentials and says how to fix them; authentication stays the user's concern. | Carried over from the predecessor; confirm |

## 4. Architecture

### 4.1 The binary — Agreed (2026-10-02, reaffirmed 2026-10-29)

One Go binary holds the engine, the CLI and terminal UI, and the MCP server (`terrace mcp`). Go because Terragrunt, OpenTofu and Terraform are Go (their plan JSON and HCL libraries exist already), it ships as a single static binary per platform, there is an official MCP Go SDK, and Bubble Tea covers the terminal UI. Details in the decision log.

### 4.2 The engine — Agreed (2026-10-02)

- **Verbs:** `plan`, `apply`, `destroy`, `output`. Each runs as `terragrunt run --all <verb>` from the target directory. Terragrunt orders the units and passes real outputs between them.
- **Discovery:** `terragrunt find --json --dependencies --dag` lists every unit with its dependencies, in run order. The target browser, tier matching and run progress all come from that.
- **Run data:** Terragrunt's `--log-format json` gives one JSON object per line, prefixed with the unit's path, carrying OpenTofu's output. `--report-file <file>.json` gives one row per unit: name, start, end, result (succeeded, failed, excluded, early exit), reason and cause. Between them they are the run record's events and summary, produced by Terragrunt itself.
- **Provisional plans:** a unit planned against mock outputs is marked provisional in the summary.
- **Parallelism:** must be controllable. Planning about 90 units at once in one account hit AWS SSO's credential rate limit (HTTP 429).

### 4.3 Backends — Agreed (2026-10-03; plain backend refined 2026-10-29)

The engine sits behind a backend interface from the start. A backend is an orchestrator, or the absence of one. terrace expects no directory structure: the backend says what a unit is.

- **Terragrunt** when the target holds `terragrunt.hcl` files. It covers folder runs, ordering and output passing, as above. It's the first milestone, proven on a real estate.
- **Plain OpenTofu/Terraform** otherwise (decision log 14):
  - A run is one root module. terrace runs `tofu`/`terraform` in it directly, and their `-json` output streams per-resource events and a change summary, enough for the run record.
  - terrace never orders roots, passes outputs between them, generates backend, provider or variable config, or holds per-environment wiring. A repo that needs those needs an orchestrator, and an orchestrator is a backend.
  - terrace doesn't run `init`. It refuses an uninitialised root and prints the command to run.
  - There are no folders and no mock outputs, so there are no re-plan rounds.
  - Open, for the milestone's spike:
    - how a run identifies its environment: the path, the selected workspace, or, for roots switched by `-var-file` and `-backend-config`, the state location
    - how terrace lists candidate roots to browse: a `backend` or `cloud` block or a lock file marks a root, with globs in config where that guess is wrong
  - It's its own milestone before v1, starting with a spike repo.

### 4.4 Terragrunt Stacks — Agreed (2026-10-03)

Probed on Terragrunt 1.1.6 (`spikes/stacks-probe/`):

- `run --all` generates a `terragrunt.stack.hcl`'s units and runs them in dependency order. Dependencies and mock outputs work through `autoinclude`.
- `terragrunt find` doesn't see a stack's units until they are generated, so terrace runs `terragrunt stack generate` before discovery. A stack is then just another folder target, and tiers match the generated unit paths.
- State keys gain a `.terragrunt-stack/` path segment unless the unit sets `no_dot_terragrunt_stack = true`.
- Generated units are gitignored, which matters for repos that commit per-unit lock files. The lock file survives regeneration.

### 4.5 Run records — Open

What's agreed: every run writes a record holding the raw log, per-unit events (started, planned with add/change/destroy counts, applied, failed, provisional) and a summary, plus a pointer to the current run. Every surface reads the same record while the run is live.

Still to decide:
- **Location:** inside the repo and gitignored (`.runs/<id>/`), or a per-user state directory.
- **Format:** of the events and the summary.
- **Concurrency:** what happens when two runs hit the same target.
- **Plan files:** these hold sensitive values in plain text, so they need restricted permissions and deletion after the apply (see §7).

### 4.6 Surfaces — Reopened (2026-10-20)

As discussed so far:

- **CLI:** renders runs live. `terrace watch` follows whatever is running, including a run the agent started. Approval is `y/N` at a real terminal.
- **MCP:** how an agent drives terrace. It returns the run summary, the run id and the log. It can plan anything and can apply only where the tier allows it without a human. It has no approve command.
- **A Claude Code mod** (TypeScript, same repo): a thin client that runs the binary with `--json` and reads the run records. A sidebar with live runs, the approval dialog, a target browser and account login status, plus a band above the prompt, the status line and toasts that work at phone width. Spiked against real data on 2 October (`spikes/claude-mod/`).

**Reopened questions (2026-10-20):**
- **A Mac app instead of, or alongside, the mod.** It would be the human's surface for runs and approvals, with any agent still driving terrace over MCP.
- **Agent-neutral.** People who use other agents, or none, get nothing from a Claude Code mod. MCP is already agent-neutral; the human surface may need to be too.
- **Context cost.** A mod adds context to every Claude Code session it loads into. If there is a mod, it probably installs per project, not globally.

What the spike taught, whichever surface wins:
- The docked sidebar worked well at the widths used day to day (iPad over mosh/tmux, under 144 columns).
- A Claude Code pane that opens on its own needs at least 144 columns; one the user opens works at any width. So nothing should open unasked: runs announce themselves in the band, and the user opens the detail.
- Layouts must reflow to the current width, which changes with device and orientation.
- "Hard to see what's what" in the spike's sidebar. Hierarchy, spacing and colour need proper design (planned in Paper) before building.

## 5. Configuration — Agreed (2026-10-03)

**Purpose.** terrace works out everything structural from the tools: units, dependencies, run order. The config holds what it can't work out, which is policy:
- which units are dangerous, and what each verb needs there
- extra arguments per tier (for example `-lock=false` for plans against a state the user mustn't lock)
- where each unit's expected cloud account comes from, for the pre-flight account check

**Format.** HCL, in a `terrace.hcl` at the repo root, found by walking up from the current directory the way git finds `.git`. Anyone using terrace already writes HCL, `terragrunt hcl format` formats it, labelled blocks fit the schema, and HashiCorp's `hcl/v2` decodes it in Go.

**Schema rules:**
1. **Tiers match units, not targets.** terrace knows every unit under a target, so a folder run takes the strictest setting for each verb across its units. A target above the environment level automatically takes the strictest tier beneath it.
2. **The first matching tier wins**, in file order.
3. **Each verb takes `allow`, `human` or `never`.** `human` means a person approves at a terminal or in the human surface; over MCP it is refused. Plan and output are always allowed; a tier can add arguments to them.
4. **A `default` block** sets what applies to units that match no tier.
5. **The account guard reads the account ID from the tree** (for Terragrunt estates, the nearest `account.hcl`), so nothing is duplicated.

**Zero config is strict:**
- Plan and output run anywhere, from any surface.
- Apply and destroy need a human everywhere. MCP can run neither.
- No account pre-flight. OpenTofu's own `allowed_account_ids` still protects any repo that sets it.

A fresh install gets live runs, shared run records and agent plans straight away, but the agent applies nothing until the config opens a tier.

**Sketch** (the exact schema is for the spec):

```hcl
default {
  apply   = "allow"
  destroy = "allow"
}

# A legacy account that must never be changed, except two DNS roles.
tier "legacy-dns-writers" {
  match   = ["live/legacy/common/global/dns-writer-*"]
  apply   = "human"
  destroy = "never"
}

tier "legacy" {
  match     = ["live/legacy/**"]
  apply     = "never"
  destroy   = "never"
  plan_args = ["-lock=false"]
}

tier "production" {
  match   = ["live/*/production/**", "live/prod-account/common/**"]
  apply   = "human"
  destroy = "never"
}

tier "staging" {
  match   = ["live/*/staging/**"]
  destroy = "human"
}

account_guard {
  file      = "account.hcl" # the nearest one above each unit
  attribute = "locals.account_id"
}
```

## 6. Safety model

- **Account guard — Agreed.** Two layers. OpenTofu's `allowed_account_ids` in the provider is the hard one and works even when terrace is bypassed. terrace's pre-flight (for AWS, `sts get-caller-identity` compared with the unit's expected account) is the fast, friendly one: it refuses before touching state, with a clear message. The pre-flight is optional and cloud-specific.
- **Tiers — Agreed.** From the config, as in §5.
- **The human gate — Agreed in principle; mechanics open (§9).** Where a tier says `human`, only a person approves: at a real terminal, or in the human surface. MCP plans but cannot approve.
- **The gap terrace can't close.** An agent with unrestricted shell access could run the binary itself. terrace's docs should recommend an agent permission rule that blocks shell access to `terrace apply` and `terrace destroy`. The exact rule is part of the approval mechanics (§9).
- **Login status.** The surfaces show, per account, whether the session is live or expired, with the command to log in. It costs one call per account.

## 7. What an approval binds to — Proposed (decision log 12)

**The question:** when a human approves an apply, does terrace apply exactly the plan behind what they reviewed, or plan again at apply time?

**History.** The predecessor applied saved plans and never planned again, which worked for single units but broke for folders on Terragrunt 0.67 (§2). On 1 October the proposal was saved plans for single units and `run --all apply` for folders. On 2 October Lee's requirement that a unit and a folder behave the same led to dropping saved plans entirely. The same afternoon, Terragrunt 1.1.6 fixed per-unit plan files for folder runs, and two 11-unit folders were applied from saved per-unit plans without a problem. That reopened the question.

**Proposal:**
- **Tiers that need a human apply from saved plans.** terrace plans every unit with `-out`, builds the summary from those plan files, and after approval applies exactly those files.
- **Units whose saved plan is wrong wait for another round.** That's a unit planned against mock outputs, or one whose dependency's apply in the same run changes an output it reads. terrace detects both: Terragrunt's log flags mock-output plans, and each plan's JSON lists output changes. terrace applies the rest, re-plans the waiting units against real outputs, and asks again. A routine change is one round; building from nothing is roughly one round per layer of the dependency graph.
- **A stale plan never applies.** OpenTofu refuses it. terrace plans again and asks again.
- **Plans expire.** One hour by default, configurable per tier.
- **Tiers that don't need a human** run `run --all apply` and plan as they go.
- **Plan files** stay in the run record with restricted permissions and are deleted after the apply.

**Why a saved plan rather than a fresh one (discussed 2026-10-15).** Lee's view: they won't read raw plans anyway, so what matters is that what's applied matches the summary they approved, and that nothing has changed since the plan. Against that, here is what OpenTofu checks when applying a saved plan:

| Change after the plan | Saved plan | Fresh plan at apply time |
|---|---|---|
| The state changed (another apply, an import, a `state mv`) | OpenTofu refuses: "Saved plan is stale" | Picked up silently |
| Code merged, a module or provider released, a new AMI or add-on version published | Can't reach it: the plan file carries its own copy of the configuration, the provider lock and every data source result | Picked up silently |
| Real resources changed in the cloud (a console edit, another tool) | Not detected: the apply makes its planned calls, so it fails partway or overwrites the change | Picked up silently |

A fresh plan picks up all three without showing the human, so it would need terrace to re-plan, compare with what was approved, and stop on any difference. A saved plan needs none of that, and its one gap (the third row) is what the expiry covers.

The decisive point: **with a saved plan, the summary the human approves and the apply come from the same file.**

Lee leans towards saved plans for their simplicity and determinism. The final word is pending.

## 8. Presenting impact — Open (raised 2026-10-15)

The human approving a change will not read plan output, especially for large estates. They want, for any plan or apply:

- what will be added, changed and removed
- what to look out for: red flags, anything that would cause hesitation
- deletions called out unless they are expected

This is where the agent's reasoning earns its place. The proposed split:
- **terrace flags the mechanical risks** from the plan JSON: deletes, replacements, data-bearing resources (buckets, databases, volumes, file systems), `prevent_destroy`, and changes in tiers marked dangerous.
- **The agent judges** whether each one is expected, given what the change set out to do, and says so in plain language.

Open: what the summary looks like, where it appears, and how an approval is recorded against it. This ties into the surface question (§4.6) and the UI design.

## 9. Open decisions

| Decision | Status |
|---|---|
| What an approval binds to (§7) | Proposed, pending Lee's word (decision log 12) |
| The human surface: a Claude Code mod, a Mac app, or both, and how it ships (§4.6) | Reopened 2026-10-20 (decision log 13) |
| Presenting impact (§8) | Open |
| Run records: location, format, concurrent runs (§4.5) | Open |
| Approval mechanics across surfaces, and the recommended agent permission rule (§6) | Open |
| Testing without a cloud account: a fixture repo on the local backend with `null`/`terraform_data` resources, and golden tests for parsing Terragrunt's output | Open |
| Release: goreleaser, a Homebrew tap, versioning | Open |
| Which predecessor behaviours carry over: environment hygiene (unsetting stray cloud credentials and provider-cache variables), tool version pinning (or leaving it to mise and similar), never logging in | Open |

## 10. Plan of work — Proposed (2026-10-02, revisit after the fresh pass)

1. Settle the open decisions.
2. Design the UI in Paper: sidebar, band, approval dialog, terminal UI screens, or whatever the surface decision calls for.
3. Write the spec and milestone plan here.
4. Milestones:
   - **M1:** the engine and a plain CLI, proven on a real multi-account Terragrunt estate.
   - **M2:** MCP.
   - **M3:** the human surface.
   - **M4:** terminal UI polish.
   - **Plain OpenTofu/Terraform backend** as its own milestone before v1, starting with a spike repo.
   - **M5:** release. The estate terrace came from adopts it and deletes its predecessor.

## 11. Spikes

- **`spikes/claude-mod/`** (2 October 2026): a Claude Code mod with a `/infra` sidebar (run, targets and accounts tabs), live Terragrunt plans of real units, real SSO status, and a simulated production approval after a real plan. An "ask Claude" button hands a run to the agent. Its paths point at one machine's checkout.
- **`spikes/stacks-probe/`** (3 October 2026): a two-unit Terragrunt stack on local state and `terraform_data`, used to establish the findings in §4.4.
