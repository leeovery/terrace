# terrace: preliminary design

**Status:** preliminary. Lee is the author and decision-maker; Claude is the design partner and the agent terrace is first being built with. This document gathers the thinking from the discussions between 1 and 20 October 2026 into one place, as the starting point for a fresh pass over the whole design. Nothing here is final. Each point is marked:

- **Agreed (date):** settled in discussion. Still open to the fresh pass, but expected to stand.
- **Proposed:** recommended, waiting on a decision.
- **Open:** not yet discussed, or reopened.

Decisions and their reasoning are logged in [`decisions.md`](decisions.md). This document says what terrace is; the log says why.

---

## 1. What terrace is

terrace is a single Go binary that sits on top of Terragrunt, which runs OpenTofu or Terraform underneath. It adds three things those tools don't have:

1. **Shared, visible runs.** Every plan and apply, whoever starts it and from whatever surface, writes a run record that any surface can watch live. The human sees what the agent is running and the agent sees what the human ran.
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
| **Every run is shared.** Any run, from any surface, writes a record any surface can watch live. | Agreed (2026-10-02) |
| **The human gate is real.** Approving is an act only a person can perform, whatever interface the agent uses. | Agreed (2026-10-02); mechanics open, see §6 |
| **Strict by default.** A missing or incomplete config is too strict, never too loose. | Agreed (2026-10-03) |
| **The tools' own words.** OpenTofu and Terragrunt diagnostics reach the user verbatim. | Agreed (2026-10-02) |
| **Lines read at a glance.** One vocabulary everywhere a person or the agent reads, `--json`'s prose included: approval, login, the delete sign-in in full, `planned` for a finished plan. terrace says only what it read, and "can't tell" otherwise; the future before anything happens; every count names its noun. terrace's own words lead every error, an outside tool's raw text follows as detail, and every error has a kind. The rules are CLAUDE.md's Words. | Claude's call (decision log 86, 87) |
| **Show the impact, not the output.** People approve against a clear summary of what will be added, changed and removed, with the dangers flagged, not against raw plan output. | Agreed (2026-10-15; design 2026-11-16, see §8) |
| **Never log in.** terrace detects a missing, logged-out or wrong login and says how to fix it; authentication stays the user's concern. The delete sign-in is part of approval, not a login. | Agreed (2026-11-17, decision log 46) |

## 4. Architecture

### 4.1 The binary — Agreed (2026-10-02, reaffirmed 2026-10-29)

One Go binary holds the engine and the CLI. The CLI includes the terminal UI and the `--json` mode the agent uses. Go because Terragrunt, OpenTofu and Terraform are Go (their plan JSON and HCL libraries exist already), it ships as a single static binary per platform, and Bubble Tea covers the terminal UI. Details in the decision log.

### 4.2 The engine — Agreed (2026-10-02)

- **Verbs:** `plan`, `apply`, `destroy`, `output`. Each runs as `terragrunt run --all <verb>` from the target directory. Terragrunt orders the units and passes real outputs between them.
- **Discovery:** `terragrunt find --json --dependencies --dag` lists every unit with its dependencies, in run order. The target browser, tier matching and run progress all come from that.
- **Run data:** Terragrunt's `--log-format json` gives one JSON object per line, prefixed with the unit's path, carrying OpenTofu's output. `--report-file <file>.json` gives one row per unit: name, start, end, result (succeeded, failed, excluded, early exit), reason and cause. Between them they are the run record's events and summary, produced by Terragrunt itself.
- **Plans against mock outputs:** a unit planned against mock outputs waits for the next round, and the summary says so (§7).
- **Parallelism:** must be controllable. Planning about 90 units at once in one account hit AWS SSO's credential rate limit (HTTP 429).

### 4.3 Terragrunt only — Agreed (2026-10-29)

v1 supports Terragrunt only, Stacks included (decision log 16). terrace expects no directory structure: Terragrunt says what a unit is, and a unit's environment comes from its path.

The engine talks to Terragrunt through one narrow internal interface: list units, plan, apply, read results. It keeps Terragrunt's CLI details in one place, and engine tests can run against a fake.

Plain OpenTofu/Terraform isn't promised. If it's ever built, the line in decision log 14 holds:
- a run covers one root module
- terrace never orders roots, passes outputs between them, generates config, or holds per-environment wiring

### 4.4 Terragrunt Stacks — Agreed (2026-10-03)

Probed on Terragrunt 1.1.6 (`spikes/stacks-probe/`):

- `run --all` generates a `terragrunt.stack.hcl`'s units and runs them in dependency order. Dependencies and mock outputs work through `autoinclude`.
- `terragrunt find` doesn't see a stack's units until they are generated, so terrace runs `terragrunt stack generate` before discovery. A stack is then just another folder target, and tiers match the generated unit paths.
- State keys gain a `.terragrunt-stack/` path segment unless the unit sets `no_dot_terragrunt_stack = true`.
- Generated units are gitignored, which matters for repos that commit per-unit lock files. The lock file survives regeneration.

### 4.5 Run records — Agreed (2026-11-17)

What's agreed: every run writes a record holding the raw log, per-unit events (started, planned with add/change/destroy counts, applied, failed, waiting for the next round) and a summary, plus a pointer to the current run. Every surface reads the same record while the run is live.

**Location** (decision log 41): a per-user state folder (`$XDG_STATE_HOME/terrace`, by default `~/.local/state/terrace`), with a folder per repo, identified by its git remote, so every clone and worktree of a repo shares its runs. The folder is the user's alone. Plan files are deleted once applied or expired. Records are kept 30 days.

**Overlapping runs** (decision log 42). terrace checks before a run starts, across every clone and worktree. An apply or destroy that overlaps units held by a run that's applying, destroying or waiting for approval is refused, naming that run and what it's doing, with `terrace watch` and `terrace cancel` as next steps, and the same in `--json`. A plan may overlap plans and waiting runs; it's refused only while an apply or destroy is changing its units. Runs on other machines are left to the state lock.

Still to decide:
- **Format:** of the events and the summary. This is the implementer's call, within the terminal-UI spec's seam (`design/terminal-ui.md`, "The output seam").
- **Plan files:** these hold sensitive values in plain text, so they need restricted permissions and deletion after the apply (see §7).

### 4.6 Surfaces — Agreed (2026-11-03)

- **The CLI, for both Lee and the agent — Agreed (decision log 17):**
  - Lee uses it interactively, to browse targets, run, watch and approve.
  - The agent runs the same commands from flags alone. `--json` returns the summary and the run code, never the log.
  - A run starts detached and outlives the command that started it. The agent waits in the background and is told when the run finishes or needs approval.
  - `terrace watch` watches a run from another terminal, including one the agent started.
  - There is no MCP server in v1.
- **The terminal is the only human surface in v1 — Agreed (decision log 18).**
  - Lee uses the CLI and its terminal UI, with `terrace watch` in another pane.
  - There is no Claude Code mod and no Mac app.
  - Approval has to work in a terminal, because a Mac app or a prompt on the Mac's screen doesn't reach Lee when he works from an iPad over mosh.

What the Claude Code mod spike (`spikes/claude-mod/`, 2 October) taught, which still applies in the terminal:
- A docked sidebar worked well at the widths used day to day: iPad over mosh and tmux, under 144 columns.
- Nothing should open unasked. Runs announce themselves, and the user opens the detail.
- Layouts must reflow to the current width, which changes with device and orientation.
- "Hard to see what's what" in the spike's sidebar. Hierarchy, spacing and colour need proper design (planned in Paper) before building.

### 4.7 Commands and the life of a run — Agreed (2026-11-03)

Decision log 19. The detail goes in the spec.

| Command | For Lee | For the agent (`--json`) |
|---|---|---|
| `terrace` | the terminal UI: browse the tree, runs, approvals waiting | — |
| `plan <target>` | the run, live | starts it, returns the code |
| `apply <target>` | plan, summary, approval where needed, then apply | the same; the run waits for approval |
| `destroy <target>` | the same, for destroy | the same |
| `output <target>` | outputs, readable | outputs |
| `watch [code]` | watch a run; with no code, the current or next one | — |
| `wait <code>` | — | blocks until the run ends or needs approval |
| `show <code>` | summary, per-unit changes and log, scrollable | summary, or one unit's changes |
| `runs` | recent runs | the same |
| `note <code> "…"` | — | attaches its read of the run, shown in `watch` and at approval |
| `approve <code>` | approve (mechanics open, §6) | blocked |
| `cancel <code>` | stop a run cleanly | the same |
| `accounts` | login status per account, with the login command | the same |
| `ls [path]` | units and their tiers | the same |

**A run's life:**
1. **Start.** terrace lists the units under the target, checks their tiers and account logins, writes the run record, starts the run detached and gives it a short code: four characters, letter-digit-letter-digit, with no look-alike characters (`k7f2`), unique among the repo's kept runs (decision log 43).
2. **Watch.** In Lee's terminal the command shows the run live. Closing the terminal doesn't stop the run, and Ctrl-C asks whether to detach or cancel. The agent gets the code back at once, hands Lee `terrace watch <code>`, and waits with `terrace wait <code>` in the background.
3. **Approve.** A run that needs a human stops after planning, shows its summary and waits.
4. **Finish.** The agent reports the summary. The detail stays behind `terrace show <code>`, never a file path.

**Flags, each one a Terragrunt 1.x option:**
- `--with-deps`: the target and the units it depends on (`--filter '{./unit}...'`)
- `--local`: modules from a local checkout (`--source-map`, with the mapping named in `terrace.hcl`)
- `--affected`: the units changed between main and the current branch (`--filter-affected`)

**Not commands:**
- Housekeeping (init, format, clearing caches) doesn't touch infrastructure, so it stays with Terragrunt.
- Importing goes through OpenTofu `import` blocks, in a `.tf` file beside the unit's `terragrunt.hcl`. The import becomes part of the plan, so it passes the gate. `moved` and `removed` blocks do the same for moving and removing state.

## 5. Configuration — Agreed (2026-10-03)

**Purpose.** terrace works out everything structural from the tools: units, dependencies, run order. The config holds what it can't work out, which is policy:
- which units are dangerous, and what each verb needs there
- extra arguments per tier (for example `-lock=false` for plans against a state the user mustn't lock)
- where each unit's expected cloud account comes from, for the pre-flight account check

**Format.** HCL, in a `terrace.hcl` at the repo root, found by walking up from the current directory the way git finds `.git`. Anyone using terrace already writes HCL, `terragrunt hcl format` formats it, labelled blocks fit the schema, and HashiCorp's `hcl/v2` decodes it in Go.

**Schema rules:**
1. **Tiers match units, not targets.** terrace knows every unit under a target, so a folder run takes the strictest setting for each verb across its units. A target above the environment level automatically takes the strictest tier beneath it.
2. **The first matching tier wins**, in file order.
3. **Each verb takes `allow`, `human` or `never`.** `human` means the run waits until a person approves it. Plan and output are always allowed; a tier can add arguments to them.
4. **A `default` block** sets what applies to units that match no tier.
5. **The account guard reads the account ID from the tree** (for Terragrunt estates, the nearest `account.hcl`), so nothing is duplicated.

**Zero config is strict:**
- Plan and output run anywhere, from any surface.
- Apply and destroy need a human everywhere, so the agent can do neither without a person's approval.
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
- **The human gate — Agreed (2026-11-03, decision log 20); where the code comes from is open.** Where a tier says `human`, the run waits until a person approves it. The agent can plan anything and start any apply, but it can't approve one. The plan decides how much approval it needs:

  | Level | When | How a person approves |
  |---|---|---|
  | None | tiers that allow it | — |
  | Approval | a human tier | Yes on Claude Code's permission prompt for `terrace approve <code>`, or `terrace approve` run by the person, or the approve key in `terrace watch` |
  | Approval, then the delete sign-in | in a human tier, a plan that deletes or replaces anything; any destroy | the approval, plus a code checked somewhere the agent can't reach |

  Every line a person reads says "needs your approval", or "needs your approval, then your delete sign-in"; `--json` keeps `click` and `click_and_signin` as wire values (decision log 86).

  - Words in chat never approve. The prompt comes from Claude Code, because the command matches an `ask` rule in the repo's `.claude/settings.json`, and the agent can't answer it.
  - An explicit ask rule prompts in auto and bypass modes too, and it beats any allow rule. In dontAsk mode and in headless `-p` runs, the command is refused.
  - Fail closed: a dismissed or unfinished prompt runs nothing. The run keeps waiting until it's approved, its plan expires, or it's cancelled.
    - Claude Code keeps a permission prompt open until it's answered, including when the prompt is forwarded to Remote Control.
    - A Yes given after the plan expires approves nothing. terrace plans again and asks again.
  - The hook answers "ask" for `terrace approve` with terrace's one-line summary of the run. Claude Code shows that reason inside the prompt, so the person approves terrace's words, not the agent's. The summary ends on what Yes does: "Yes applies 39 changes across 23 units; 3 resources will be destroyed; then your delete sign-in, in terrace watch k7f2" (decision log 86).
- **The hook — Agreed.** A PreToolUse hook reads each command the agent runs in full. It refuses:
  - raw `terragrunt`, `tofu` and `terraform` applies, destroys and state commands
  - `terrace approve` in forms the ask rule doesn't match, such as `sh -c`, `mise exec` and full paths
  - `terrace approve` on a run that can't be approved, since its tiers named no delete sign-in that was set up: it names `terrace accounts`, which shows how to set one up, and the command that plans the run again, so the person is never asked a Yes that can't succeed (decision log 86, 87)

  `terrace hook` is Claude Code's alone, so it's hidden from help (decision log 86).
- **What a local gate can't do.** It stops the agent's mistakes and misreadings. It can't stop an agent that deliberately gets round it while its shell holds credentials that can write. Only credentials the agent doesn't hold can stop that.
- **The code and the agent's credentials — Agreed in shape (decision log 21).**
  - The code is the cloud's own sign-in. For AWS, terrace starts an Identity Center sign-in as a user whose permission set can delete. The person approves it in a browser with their organisation's MFA, and terrace holds the credentials in memory for that one round's apply. Each round that deletes asks for a delete sign-in of its own.
  - The delete sign-in's link and code appear only in terrace's own views in the person's terminal (`watch`, or `approve` run by the person), never in anything returned to the agent. Otherwise the agent could hand over a device sign-in of its own, and the person would sign the agent in as the delete user (decision log 36).
  - terrace's part:
    - per-tier plan and apply profiles, and the delete sign-in, all named in `terrace.hcl`
    - `terrace claude`, which writes the ask rules and the hook, including an ask rule on edits to `terrace.hcl`, and the agent's guide as a skill; `terrace setup` prints the guide an agent follows to set terrace up for an estate, and `terrace agent` the guide it reads before running terrace (decision log 84)
    - a warning whenever the agent's own session can write
  - The identities and permission sets belong to the user. terrace's docs recommend:
    - an everyday user with read-only, plus an apply set that can't delete in production
    - a second user, with MFA at every sign-in, for deletes
    - exceptions granted by switching the agent's session to a write set
- **Login status.** The surfaces show, per account, whether it's logged in or logged out, with the command to log in. It costs one call per account.

## 7. What an approval binds to — Agreed (2026-11-03, decision log 12)

**The question:** when a human approves an apply, does terrace apply exactly the plan behind what they reviewed, or plan again at apply time?

**History.** The predecessor applied saved plans and never planned again, which worked for single units but broke for folders on Terragrunt 0.67 (§2). On 1 October the proposal was saved plans for single units and `run --all apply` for folders. On 2 October Lee's requirement that a unit and a folder behave the same led to dropping saved plans entirely. The same afternoon, Terragrunt 1.1.6 fixed per-unit plan files for folder runs, and two 11-unit folders were applied from saved per-unit plans without a problem. That reopened the question.

**Decision:**
- **Tiers that need a human apply from saved plans.** terrace plans every unit with `-out`, builds the summary from those plan files, and after approval applies exactly those files.
- **A plan keeps its plan files too.** In a terminal, a plan with changes ends by asking whether to apply them, under the tier's approval. Its `q not now` leaves them for later: "k7f2's plan can still be applied until 15:02" (decision log 34, 86).
- **Units whose saved plan is wrong wait for another round.** That's a unit planned against mock outputs, or one whose dependency's apply in the same run changes an output it reads. terrace detects both: Terragrunt's log flags mock-output plans, and each plan's JSON lists output changes. terrace applies the rest, re-plans the waiting units against real outputs, and asks again. A routine change is one round; building from nothing is roughly one round per layer of the dependency graph.
- **A stale plan never applies.** OpenTofu refuses it. terrace plans again and asks again.
- **Plans expire.** One hour by default, configurable per tier.
- **Tiers that don't need a human** run `run --all apply` and plan as they go.
- **A destroy plans for review, then runs Terragrunt's own destroy** (decision log 49). Terragrunt 1.1.6 can't apply saved destroy plans in a destroy's order, so after approval terrace runs `run --all destroy`, which plans again as it goes. While it waits for approval the destroy holds its units, so no terrace run changes them in between.
- **Plan files** stay in the run record with restricted permissions and are deleted after the apply.

**Why a saved plan rather than a fresh one (discussed 2026-10-15).** Lee's view: they won't read raw plans anyway, so what matters is that what's applied matches the summary they approved, and that nothing has changed since the plan. Against that, here is what OpenTofu checks when applying a saved plan:

| Change after the plan | Saved plan | Fresh plan at apply time |
|---|---|---|
| The state changed (another apply, an import, a `state mv`) | OpenTofu refuses: "Saved plan is stale" | Picked up silently |
| Code merged, a module or provider released, a new AMI or add-on version published | Can't reach it: the plan file carries its own copy of the configuration, the provider lock and every data source result | Picked up silently |
| Real resources changed in the cloud (a console edit, another tool) | Not detected: the apply makes its planned calls, so it fails partway or overwrites the change | Picked up silently |

A fresh plan picks up all three without showing the human, so it would need terrace to re-plan, compare with what was approved, and stop on any difference. A saved plan needs none of that, and its one gap (the third row) is what the expiry covers.

The decisive point: **with a saved plan, the summary the human approves and the apply come from the same file.**

Lee agreed on 3 November 2026. Tiers that don't need a human never ask.

## 8. Presenting impact — Agreed (2026-11-16)

The human approving a change will not read plan output, especially for large estates. They want, for any plan or apply:

- what will be added, changed and removed
- what to look out for: red flags, anything that would cause hesitation
- deletions called out unless they are expected

This is where the agent's reasoning earns its place. The split:
- **terrace flags the mechanical risks** from the plan JSON.
- **The agent judges** whether each one is expected, given what the change set out to do, and says so in plain language.

**Agreed (2026-11-16, decision log 22).** The layout below is content, not visual design, which happens in Paper.

**Where the summary appears:**
- `terrace watch`, with the approve action when the run needs one
- the chat, where the agent pastes terrace's compact text summary unchanged and adds its own read, labelled as its own
- the approval prompt, as terrace's one-line summary
- `terrace show <code> --json`; `terrace show <code>` prints the run as its view settled it, the round's plan in OpenTofu's words in the summary's place (decision 72)

**What it shows, top to bottom** (as drawn in Paper, round one, frame 2):
1. **Header:** run code, verb, target, tier, when it was planned, when it expires, and the approval it needs.
2. **Flags,** most serious first.
3. **Totals:** add, change, replace, destroy and import. Replacements have their own count, because they delete first.
4. **Destroyed or replaced:** every resource the apply deletes, in a block of its own.
5. **Units with changes,** one line each: the counts, then the resources with the attributes that change named. Unchanged units fold into a count, so a plan of 100+ units stays readable.
6. **The agent's note,** when it attached one.
7. **The question,** when the run waits for approval: approve or reject. The round's plan is printed above it whole, with no details key and no drill-down (decisions 70 and 72).

```
terrace ─ apply acme-prod/production                       eu-west-1 · k7f2
planned 14:02 · expires 15:02, in 52m · tier production · needs your click and sign-in

✖ replaces aws_db_instance.main                                 api/database
    engine_version 15.4 → 16.1 forces replacement · it holds data
▲ drift: aws_security_group.db changed outside terrace          api/database
    this apply puts it back
· imports aws_s3_bucket.logs cleanly                             data/bucket

+2 add   ~3 change   ±1 replace   -0 destroy   ←1 import

destroyed or replaced  1
± aws_db_instance.main                   api/database   engine_version forces replacement

units  3 change
api/database   +1 ~1 ±1   ± aws_db_instance.main engine_version, parameter_group_name
api/service    +1 ~2      ~ aws_ecs_service.api desired_count  +2 more
data/bucket    ←1         ← aws_s3_bucket.logs
8 units unchanged

Apply k7f2 to acme-prod/production?
a approve, then sign in   r reject
```

The sketch is round one's, kept as drawn. Its words have changed since: the summary now reads "needs your approval, then your delete sign-in", the drift flag "▲ reverts aws_security_group.db, changed outside OpenTofu", the import "imports aws_s3_bucket.logs, with no change to it", the question "3 resources will be destroyed. Apply 39 changes across 23 units?", and its key "a approve, then your delete sign-in" (decision log 86, 87). The build's frames are the record of how it looks (decision log 88).

**Flag rules,** all set by terrace from the plan JSON:
- **Red:**
  - a destroy or replacement of a resource that holds data: databases, buckets, volumes, file systems, keys, secrets, DNS zones, clusters
  - an import that the same apply would replace or destroy
- **Amber:**
  - any other replacement or destroy
  - drift the apply would put back
- **Note:**
  - a clean import
  - a move
  - a resource removed from state without being destroyed
  - a unit planned against mock outputs, which waits for the next round
- **Errors:** OpenTofu's diagnostic, verbatim, under its unit.
- **Data-holding resources:** terrace ships a list per provider, AWS first, and `terrace.hcl` can add to it.
- **Sensitive values** are masked everywhere, including `--json`.

**The detail behind it** (decision 72):
- `terrace show <code>` prints the run as its view settled it: each round's plan in OpenTofu's words with its risks and outcome, the apply's rows, and the close, which gives each unit's result, how long it took, any failure verbatim, and anything left unapplied.
- `terrace show <code> <unit>` prints the unit's OpenTofu text for each round that planned it; a unit that failed as it planned prints the text OpenTofu wrote before it failed, then the diagnostic.
- `terrace show <code> <address>` prints that resource's block from its unit's OpenTofu text.
- `terrace show <code> --log` gives the tools' own output.
- `show` prints and exits: there is no full-screen drill-down. `--json` gives the run, a unit's changes, or one resource in full.

**The agent's read.** terrace's own output stays factual. The agent's judgement goes in chat. It can also attach its read to the run with `terrace note <code> "…"`, so the read shows in `terrace watch` and at approval, labelled as the agent's.

## 9. Open decisions

| Decision | Status |
|---|---|
| Run records (§4.5): location and overlapping runs agreed (decision log 41, 42); the format is the implementer's | Agreed |
| Testing without a cloud account: parsing tested on fixtures from real runs at pinned versions; real Terragrunt and OpenTofu on a local fixture estate (`terraform_data`, local state), run with the local gates (no CI, decision log 48); the cloud behind one interface with a fake; one proving run on a real multi-account estate before each release (decision log 44) | Agreed |
| Release: as Mint is. `mint` makes the release (notes, semver from `v0.1.0`, the tag); mint's `pre_tag` hook builds on the Mac before the tag, for macOS arm64 and amd64 (signed and notarised), and its `post_release` hook attaches them to the GitHub release and moves the formula in `leeovery/homebrew-tools`, as Lee's other tools now do, through his `press` tool; `go install` works too. terrace is macOS only (decision log 45, amended by 48; the details in 78) | Agreed |
| Predecessor habits: every run gets a clean environment (the tier's profile; stray credential and provider-cache variables removed and logged); tool versions are left to mise and the like, with a minimum checked and the versions recorded; terrace never logs in, apart from the delete sign-in (decision log 46) | Agreed |

## 10. Plan of work — Superseded (2026-11-17)

The build follows the milestones in the spec's §13, `.ledger/specs/built/spec.md`. The sketch below is kept as it was.

1. Settle the open decisions.
2. Design the terminal UI in Paper, using the terminal-constrained design process from Lee's other terminal tools.
3. Write the spec and milestone plan here.
4. Milestones:
   - **M1:** the engine and a plain CLI, proven on a real multi-account Terragrunt estate.
   - **M2:** the agent's guide to the CLI, and the recommended permission rule.
   - **M3:** the terminal UI.
   - **M4:** terminal UI polish.
   - **M5:** release. The estate terrace came from adopts it and deletes its predecessor.

## 11. Spikes

- **`spikes/claude-mod/`** (2 October 2026): a Claude Code mod with a `/infra` sidebar (run, targets and accounts tabs), live Terragrunt plans of real units, real SSO status, and a simulated production approval after a real plan. An "ask Claude" button hands a run to the agent. Its paths are placeholders, set before use.
- **`spikes/stacks-probe/`** (3 October 2026): a two-unit Terragrunt stack on local state and `terraform_data`, used to establish the findings in §4.4.
