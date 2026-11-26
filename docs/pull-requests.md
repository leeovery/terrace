# Pull requests

The pull requests terrace v1 was built through, M1 to M5's build, oldest first: each one's title, the day it merged, and its description as written. They come from the repo the project lived in before its history was scrubbed (decision 80), so their numbers aren't this repo's, and the commits they name have new hashes here.

---

## 1. M1 groundwork: the module, terrace.hcl's tiers, and the repo boundary

Merged 2026-11-17.

#### Summary
- **The module, gates and CI.** `cmd/terrace` stays thin, and every concern gets a package under `internal/`. The Go skills pack is the house style, and `.golangci.yml` is its drop-in. CI runs every gate under the default, `demo` and `integration` tag sets, on Linux and macOS.
- **`terrace.hcl` and policy.** Tiers, levels and profile templates are parsed into validated types. Policy refuses in this order: `never`, then a unit with no account (`no_account`), then profile conflicts. The account guard reads `account.hcl`-style files strictly above the unit.
- **The repo and its boundary.** The search for `terrace.hcl` stops at the git top. A nested `terrace.hcl` is a config error. A run's root and every target must sit in one git work tree and under one `terrace.hcl`, compared by file identity, never by spelling. Nested worktrees, clones and submodules, dangling or looping links, and paths into `.git` are all refused. git runs with an allowlisted environment, so an inherited `GIT_DIR` and the like can't steer it. The repo identity folds to lower case and NFC.

New dependencies, all expected by CLAUDE.md, with one exception:
- `spf13/cobra` for the commands.
- `hashicorp/hcl/v2` and `zclconf/go-cty` for `terrace.hcl` and the guard files.
- The exception is `golang.org/x/text`, now direct, for Unicode normalisation (`norm`). It's raised to v0.44.0, past GO-2026-5970.
- `golang.org/x/vuln` is a `go tool` only, for govulncheck.

#### Test plan
- [x] `gofmt -l .` prints nothing.
- [x] For the default, `demo` and `integration` tag sets, all pass clean: `go vet`, `go test -race ./...`, `golangci-lint run --build-tags`, `go build`.
- [x] `go mod tidy -diff` is clean.
- [x] `go tool govulncheck ./...` finds no vulnerabilities.
- [x] Real-git integration tests cover nested worktrees, clones, submodules, `core.worktree`, bare repos, broken `.git` files, links and NFC/NFD folders.
- [x] Fuzz targets with falsifiable properties cover globs, config parsing, remotes, remote normalisation and guard IDs.
- [x] Four review rounds by two independent reviewers each; the last round found nothing serious or moderate.

---

## 2. terrace is macOS only, with no CI

Merged 2026-11-17.

#### Summary
- Removes `.github/workflows/ci.yml`. terrace is macOS only, and its gates run locally before every merge (decision 48).
- `CLAUDE.md`'s Gates section now says the local runs are the gate.
- `docs/decisions.md` gains decision 48, which amends 45. The design doc's testing and release rows follow it: macOS targets only, and the release builds through Make's tag hooks.

#### Test plan
- [x] No Go code changed; the docs and the workflow removal only.

---

## 3. Decision 48: the release runs through mint's hooks

Merged 2026-11-17.

#### Summary
- Corrects decision 48 and the design doc's release row. The release runs through mint's own hooks, not Make's; that was a transcription error.
- `pre_tag` builds, signs and notarises before the tag. `post_release` uploads the binaries and moves the Homebrew formula.

#### Test plan
- [x] Docs only.

---

## 4. M1: the demo world, an offline acme estate for tapes and end-to-end tests

Merged 2026-11-17.

#### Summary
- **The fixture.** `demo/`: 18 Terragrunt/OpenTofu units in an acme estate across three accounts, with a local backend and no cloud. Shell scripts build it into a world folder with its own `HOME`, AWS config, git config, temp folder and records.
  - `fresh` and `applied` modes.
  - A staged change that plans k7f2's two rounds, as the frames draw them.
  - Switches for failure, slow, hold and output change.
  - Deterministic: the world's git history and tree are pinned by hash.
- **Safe on the machine.** A world folder is only ever emptied when its marker names it, and only of its listed entries. Every script runs again in a clean bash with an allowlisted environment before it does anything. Links are removed, never followed. Interrupts stop the build, and Terragrunt's exit 0 after a signal isn't taken as success.
- **`demo/check.sh`** runs 12 checks: fresh, applied, output-change, hold, cancel, slow, failure, guard, env, copy, determinism, and lint (shellcheck, `tofu fmt`, `terragrunt hcl fmt`). macOS only, per decision 48. CLAUDE.md's gates now require it for any change to `demo/`.

`mise.toml` pins Terragrunt 1.1.6, OpenTofu 1.12.1 and shellcheck 0.11.0.

#### Test plan
- [x] `demo/check.sh`: all 12 checks pass under Homebrew bash 5.3 and under `PATH=/bin:$PATH` (bash 3.2).
- [x] The Go gates pass on the merged tree under the default, `demo` and `integration` tag sets: gofmt, vet, `go test -race ./...`, golangci-lint and build. `go mod tidy -diff` is clean, and govulncheck finds no vulnerabilities.
- [x] Six review rounds, each by two independent reviewers. The last found nothing serious; its moderate and minor findings are fixed here.

---

## 5. M1: the cloud interface: identity, sign-in and the write-access check

Merged 2026-11-18.

#### Summary
- **`internal/cloud`**: the contract the engine uses to answer three questions about the credentials a run holds:
  - whose they are (spec 3.4.13)
  - whether a profile is signed in, and the login command if not
  - whether the everyday credentials can delete (5.7.3)
- **The write-access check is the spec's tripwire**, not a proof.
  - **What it simulates:** `iam:SimulatePrincipalPolicy`, in two contexts (no region, and the profile's region), against:
    - each link of the chain inside the account
    - every permission set each live cached Identity Center sign-in reaches there
  - **What it answers:** yes, couldn't tell (with why), or no.
  - **No only when:** every action asked got a clean answer.
  - **What it doesn't see** is listed in the package doc: other-account hubs, trust and resource policies, NotResource and conditional Denies, escalation, other cached credentials.
- **`Daily`** keeps an answer for a day under a key that survives renewals. The key:
  - the account, the credentials and the base principal
  - the chain's links, with key IDs for long-term keys only
  - the region
  - each live sign-in's file and start URL
  - a format version
- **Errors are sorted by where they came from**, in one table:
  - terrace's own sign-in file reads and writes
  - AWS's answer, by code
  - a request that got no whole, readable answer: out of reach
  - a credential source failing: refused, with its words withheld
  - config loading: bad profile

  No secret reaches an error, log or kept answer.
- **Drivers:**
  - `awscloud`: the AWS SDK.
  - `democloud`: the demo world's offline accounts, under the `demo` tag.
  - `cloudbuild`: picks between the two.
  - `cloudtest`: shared contract tests.
  - `internal/testguard`: traps the network in every package's tests. Its source guard requires a `TestMain` in each tested package.

**New dependencies**, as CLAUDE.md expects: the AWS SDK for Go v2 (`aws-sdk-go-v2` with its `config`, `credentials`, `imds`, `iam`, `sso`, `ssooidc` and `sts` modules) and `smithy-go`, which the SDK's errors are typed in. They are used for the cloud checks and the delete sign-in.

#### Test plan
- [x] The full gates on the merged tree, under the default, `demo` and `integration` tag sets: gofmt, vet, `go test -race ./...` on the whole repo, golangci-lint (0 issues) and build. `go mod tidy -diff` is clean, and govulncheck finds no vulnerabilities.
- [x] Every test runs against a fake AWS served by `httptest`. testguard fails any test that reaches the network, and nothing reads the real `~/.aws`.
- [x] Six review rounds, each by two independent reviewers. The implementer mutation-checked each fix of the last two rounds against its test.

---

## 6. Decision 49: a destroy runs Terragrunt's own destroy; don't reinvent the tools

Merged 2026-11-18.

#### Summary
- **Decision 49:** a destroy that needs a person plans with `-destroy` for review, then runs `terragrunt run --all destroy` once approved. Terragrunt 1.1.6 can't apply saved destroy plans in a destroy's order, and keeping them would put terrace in Terragrunt's place. Applies keep their saved plans. `docs/design.md` §7 says the same.
- **CLAUDE.md** gains Lee's rule: don't reinvent Terragrunt, OpenTofu or git. Where a tool can do it, call it; where it can't, take the trade-off to Lee.
- **CLAUDE.md's Processes rule:** Terragrunt's child gets the user's environment less what spec 6.2 removes. Every other binary's adapter still builds its environment from an allowlist.

#### Test plan
- [x] Docs only. No code changes, so no gates to run.

---

## 7. M1: run records and the event seam

Merged 2026-11-18.

#### Summary
- **`internal/seam`:** the events a run records and the facts they carry, with their JSON codec. The codec writes only what it reads back. Run codes are `seam.Code`.
- **`internal/record`:** each run's record under `$XDG_STATE_HOME/terrace/<repo>/runs/<code>/`.
  - A flock'd `events.jsonl` and a `live.lock` lease. A run is made under `.making-<code>` and renamed into place, so no reader sees one half made.
  - A `state.jsonl` checkpoint (v2) that readers trust only where every line it keeps checks out.
  - The overlap check under a repo lock, and answers that name their question, the first one landing.
  - Lapsed questions are recorded expired by whoever looks.
  - Spec 4.4.7's held click (`ClickHeld`, naming the profile). Every asked round begins with `ApplyStarted`.
  - A pure `Fold` that refuses events a correct engine never records.
  - Retention of 30 days.
  - The state folder must be on a local disk that keeps ownership.
  - Errors carry kind `state` for the folder's own failures, and `version` for a record a later terrace wrote.
- **`internal/machine`:** liveness by `kern.bootsessionuuid`. A run from an earlier boot is gone.

#### Test plan
- [x] The full gates on the merged tree, under the default, `demo` and `integration` tag sets: gofmt, vet, `go test -race ./...` on the whole repo, golangci-lint (0 issues) and build. `go mod tidy -diff` is clean, and govulncheck finds no vulnerabilities.
- [x] The record tests run 8 times plain and 4 times under `-race`, all passing.
- [x] Five review rounds by two independent reviewers each. The last two found nothing serious. The implementer mutation-checked each rule of the later rounds against its test.

---

## 8. Decision 50: every unit under a target counts toward its tier policy

Merged 2026-11-18.

#### Summary
- **Decision 50:** every unit under a target counts toward the run's tier policy, whether or not its exclude block leaves it out. Exclusions come from Terragrunt's own report. This drops terrace's prediction of Terragrunt's exclude logic.

#### Test plan
- [x] Docs only. No code changes, so no gates to run.

---

## 9. Decisions 51 and 52: rounds stay; cancel is Terragrunt's own interrupt

Merged 2026-11-18.

Docs only: decision 51 (rounds stay; terrace marks units whose saved plan can't hold, and Terragrunt orders each round) and decision 52 (cancel is Terragrunt's own interrupt, amending 39).

---

## 10. Repo: lean on macOS and git for paths and work trees

Merged 2026-11-18.

#### Summary
- **Paths:** spelled as macOS names them, through `fcntl(F_GETPATH)` on a folder opened with `O_SEARCH`. This replaces a hand-built walk that resolved links, letter case and Unicode forms itself. Nothing but a folder is ever opened.
- **A target's boundary:** the root, no nested `terrace.hcl`, and the work tree `git rev-parse --show-toplevel` names. The special cases that reviews had added (bare repos, `.git` folders, `core.worktree` clones, garbled `.git` files) are gone. Anything else git can't place is a config error.
- **Size:** about 280 fewer lines of code. Decision 53 records it, as Claude's call under the rule not to reinvent the tools.

#### Test plan
- [x] The full gates on the merged tree, under the default, `demo` and `integration` tag sets: gofmt, vet, `go test -race ./...` on the whole repo, golangci-lint (0 issues) and build. `go mod tidy -diff` is clean, and govulncheck finds no vulnerabilities.
- [x] Two independent reviewers. They verified `F_GETPATH`'s spelling on cold APFS and HFS+ images, and that no link escapes the root. Their findings, a cancel race, the open mode and a few small items, are fixed here.

---

## 11. Plan: read each unit's plan into the summary's facts

Merged 2026-11-19.

#### Summary
- **`internal/plan`** reads OpenTofu's plan JSON (`tofu show -json`) into the facts the approval summary is built from:
  - each change's kind and attributes, deposed objects and drift put back;
  - the red, amber and note flags, and the approval fact (5.1.4);
  - totals that match OpenTofu's `Plan:` line, and output-only changes.
- **Refusals:** an errored plan, an unknown format and an unknown action set are each refused with kind `version`.
- **The masked copy for the record** hides exactly what OpenTofu marks sensitive, in every copy of a value the plan holds. Decision 54 records why: masking beyond the marks protected nothing the record's log doesn't already hold, and drew four rounds of findings.
- **`internal/seam`** gains `UnitChanges.Outputs`, `Change.Deposed`/`Imports`, `Flag.Deposed` and `SortFlags`. The codec now refuses an entry time outside years 0–9999.

#### Test plan
- [x] The full gates on the merged tree, under the default, `demo` and `integration` tag sets: gofmt, vet, `go test -race ./...`, golangci-lint (0 issues) and build; `go mod tidy -diff`; govulncheck (no vulnerabilities).
  - One `demo` run of `internal/record` tripped the test guard: another session refreshed its AWS sign-in at 12:33:20, mid-run. The rerun passed clean.
- [x] Real OpenTofu 1.12.1 scenarios in the integration suite, with an oracle: a planted secret that `tofu show`'s text doesn't print must be absent from the masked copy and from every attribute.
- [x] Fixtures from real providers (local, tls, github, helm) for the copies OpenTofu leaves without the schema's marks.
- [x] A test model checks every value, mark, unknown mark and path. Fuzz targets check masking against the marks, read-back and idempotence.
- [x] Ten review rounds with two independent reviewers each. The last two rounds were judged fit to merge.

---

## 12. Terragrunt: the interface the engine drives

Merged 2026-11-19.

#### Summary
- **`internal/terragrunt`** is terrace's one adapter over Terragrunt 1.1.6.
  - **Discovery:** units through `find`, nested checkouts left out by git's own lists, `--affected` against the default branch, and removed units reported.
  - **Validation and versions:** run under the run's profile.
  - **Plans:** saved through `--out-dir`.
  - **Applies and destroys:** limited to the reviewed units. A destroy is Terragrunt's own (decision 49).
  - **Reading runs:** each unit's outcome comes from Terragrunt's report and log, including its misreported destroys, interrupts and crashes (decision 56).
  - **Environment:** the user's own, less spec 6.2's list, every `TF_VAR_`, and the variables that change state or the CLI's config (decision 55).
- **`internal/runner`:**
  - streaming runs in a session of their own (`Setsid`);
  - cancel is Terragrunt's own interrupt (decision 52);
  - leftovers get SIGTERM, then SIGKILL after the grace;
  - `OnStart` hands over the process ids for the engine's crash recovery.
- **`internal/terragrunttest`:** a fake that reads runs exactly as the real client does, for the engine's tests. Small additions to `internal/git`, `internal/repo`, `internal/seam` and `internal/unit`.
- **New dependency:** `golang.org/x/mod` becomes direct, for `semver` in the minimum-version checks (spec 1.3.3–1.3.4). It checks canonical form and orders a pre-release before its release; the standard library has no semver. It was already in the build graph through hcl/v2, x/text and x/tools.

#### Test plan
- [x] The full gates on the merged tree, under the default, `demo` and `integration` tag sets: gofmt, vet, `go test -race ./...`, golangci-lint (0 issues) and build; `go mod tidy -diff`; govulncheck (no vulnerabilities).
- [x] The integration suite runs real Terragrunt 1.1.6 and OpenTofu 1.12.1 in demo worlds. Twenty-two real-run samples are read back by unit tests, covering:
  - interrupted, failed and crashed runs;
  - destroys and `plan -destroy`;
  - hooks, init and the forwarded interrupt.
- [x] Mutation runs: each rule of the reading is pinned by a test that fails without it.
- [x] Eight review rounds with two independent reviewers each, checked against real runs and against Terragrunt's source. The last confirmed that no unit that applied ever reads as not run.

---

## 13. Spec: the lines M1's slices decided

Merged 2026-11-19.

#### Summary
- Writes the calls made during M1's merged slices into `docs/spec.md` as 43 new lines: decisions 48 to 57, the boundary rules, the outcomes `unknown` and `cancelled`, the kinds `no_account` and `state`, decision 55's start order, decision 49's destroy, decision 52's cancel, decision 56's reading of runs, 6.2's removals, and the local-disk rule.
- 11.1.10 is removed and 12.1.3 now builds for macOS only (decision 48). Two unticked lines are reworded where they had gone wrong: 3.5.4 gains the guard's refusal, and 4.S14 follows decision 52's cancel.
- Adds decision 57: the write-access check stays a tripwire.

#### Test plan
- [x] The review page's build accepts the markdown (542 lines), and the change is pushed to the page as change 4.
- [x] No line Lee ticked is reworded. 11.1.10 goes, as decision 48 says.

---

## 14. Start a run: the pre-flight, the record, and a detached process

Merged 2026-11-19.

#### Summary
- **`internal/start`** takes a command's verb, target and flags to a run with its code and record (spec 4.1). It checks, in order:
  1. Terragrunt's version;
  2. the root and the config, and a first find;
  3. the tiers, with a plan's offer at the apply's level, and the plan arguments 4.3.13 refuses;
  4. the logins and the account guard;
  5. under the plan profile, validate, the tool versions and a second find, refused if the unit set changed (decision 55);
  6. then `record.Store.Start`, which makes overlap, code and record atomic.

  Every refusal is a typed error with its kind and facts; the CLI owns the words. A refused run gets no code and no record (4.1.2).
- **`internal/runner`:** `Detach` starts the run's process so it outlives its parent (4.1.5, 4.8.7). The process gets a session of its own, null stdin and stdout, a named stderr file, exactly the named environment, and the lease handed on. Every inherited file is marked close-on-exec first.
- **Fixes in other packages:**
  - **Terragrunt's environment** now removes every `TG_` and `TERRAGRUNT_` variable outside the allowlist, whatever the profile (6.2.6). With no profile, `TG_IAM_ASSUME_ROLE` used to survive, so the guard checked one identity while Terragrunt assumed another account's role.
  - **The record:** `record.Facts.Phases` records each phase's credentials and what was removed under them (6.1.3).
  - **Config:** `config.Level` gives each verb's strictest level.
  - **Refusals:** `NoUnitsError` names the units `--affected` found removed (4.1.12).

#### Test plan
- [x] The full gates on the merged tree, under the default, `demo` and `integration` tag sets: gofmt, vet, `go test -race ./...`, golangci-lint (0 issues) and build; `go mod tidy -diff`; govulncheck (no vulnerabilities).
- [x] A refusal table pins each check, its kind, its facts and the order. The overlap scenarios 4.S1–S5 and 4.S19 run through a real store.
- [x] The detach tests prove a child outlives its parent, holds the lease, and gets no inherited file. They also pass under macOS's default temp folder.
- [x] Three review rounds with two independent reviewers each. Each fix is pinned by a test that fails without it.

---

## 15. Plan and apply: Terragrunt writes to the run's log, so it outlives terrace

Merged 2026-11-19.

#### Summary
- **Plan and apply:** Terragrunt now writes its output to the run's log file, opened to append. terrace reads that file as it grows (`runner.Exec.StreamFile`, a kqueue watch with a 50ms timeout), and the reading is unchanged. Before, a pipe meant that if the run's process died, Terragrunt died of SIGPIPE at its next line, then OpenTofu mid-apply, leaving a state lock and a half-made resource. Decision 58 records why.
- **Safety rules:** a log that isn't open to append is refused (`runner.ErrUnfollowable`, which surfaces as a state error). A follow that fails never reads as a clean end: its units read unknown (`ErrFollowFailed`, `terragrunt.ErrLogReadShort`). The fakes in `runnertest` and `terragrunttest` behave as the real runner does.
- **Two flaky tests made certain:** the init-interrupt test and the failing-hook-interrupt test. Each holds its step until Terragrunt has the interrupt, through a wrapper or the hook's own line and a release file.

#### Test plan
- `TestApplyRunsToItsEndOnceTerraceHasDied`: Terragrunt and OpenTofu finish an apply after terrace's process is killed. Both reviewers confirmed it fails through a pipe, with the lock left behind and the state half-written.
- Stream tests:
  - output is read whole, including a leftover's output in its grace;
  - a writer that fails leaves the child running;
  - a failed watch falls back to polling;
  - a file that can't be followed is refused.
- The held-init test passed 20 of 20 under heavy load (the unheld version failed 11 of 20). The hook test passed 30 of 30, both at normal load and under heavy load.
- Gates on the merged tree: gofmt, plus vet, `go test -race`, golangci-lint and build under "", demo and integration. `go mod tidy -diff` and govulncheck are clean.

---

## 16. The engine: a run from its plan to its close

Merged 2026-11-20.

#### Summary
- **`internal/engine`** takes a started run through its rounds:
  - plan, then weigh it against the tiers and ask where policy asks;
  - the held click and the account guard;
  - apply, then read each unit's outcome;
  - plan again for units waiting on a dependency's outputs or a stale plan.

  It closes the run with every unit of an applied run appearing once, and the next steps. Expiry, cancel (decision 52) and the no-progress stop come from the record.
- **`internal/record`:**
  - the tools group (`ToolsStarted` and `ToolsExited`), so a run whose process died is held while Terragrunt's group lives;
  - a dead run's close: failed after a cancel, or with its own end once an answer ended it;
  - the fold refuses any close but `cancelled` after a cancel, and any but failed that carries what the run was doing.

  `seam` gains the close's shapes (`Excluded`, not-reached units' round and count, `StoppedWhile`), and `config` gains one profile-name rule. A new package, `internal/shellword`, quotes commands.
- **When the run's process is stopped,** everything after an apply's Terragrunt (settle, the round's finish, the close) is still written. The writing gets 5 seconds from the later of the stop and Terragrunt's exit, with a hard limit of the runner's grace plus 10 seconds. Decision 59 records the engine's calls.

#### Test plan
- **Unit tests** cover each rule. Every timing test runs under synctest, against `terragrunttest`'s fake, which now winds down after an interrupt and writes its log before its events.
- **Review:** eight rounds, two independent reviewers each. The last round I read myself. Each round ran about 30–60 hand mutations, all killed but the equivalent ones.
- **Gates on the merged tree:**
  - gofmt;
  - vet, `go test -race`, golangci-lint and build under "", demo and integration;
  - `go mod tidy -diff` and govulncheck clean.

---

## 17. The --json commands, and the glue from a start to its engine

Merged 2026-11-20.

#### Summary
- **Commands:** `plan`, `apply` and `destroy` start a run and detach it into a process of its own (`internal/launch`), which runs the engine to the close. `wait`, `cancel`, `show`, `runs` and `note` read and answer the run's record (`internal/runs`). `approve` refuses in M1. Every command has `--json` with spec 3.4's shapes and 3.5's exit statuses; without it, one plain line.
- **What a run shows:**
  - `notes`, `held`, `unreadable`, `stopped_said`, `unchanged` and `excluded`;
  - next steps written from the folder the command ran in;
  - a crashed run's close carries a failure's next steps;
  - the record owns "a taken offer runs again as an apply", so stored steps and `show` agree.
- **Wording:** an error the CLI knows is worded from its facts; any other prints whole. Terragrunt's and git's errors carry every fact in their own text (`runner.BesideExit`, `errjoin`). Decision 60 and its spec lines come in the docs PR that follows.

#### Test plan
- **Tests:** unit tests per package, with populated goldens for every shape. An end-to-end suite under `integration` runs the real binaries against the demo world, and compares each scenario's JSON to a golden:
  - plan, apply, reject, expiry and cancel (waiting and applying);
  - a crash;
  - a failure;
  - a plan beside a waiting run and beside an applying one;
  - rounds;
  - a run from a subfolder;
  - plan files gone and the folders' modes.
- **Review:** eight rounds, two independent reviewers each. I read the last round and the git fix myself.
- **Gates on the merged tree:**
  - gofmt;
  - vet, `go test -race`, golangci-lint and build under "", demo and integration;
  - `go mod tidy -diff` and govulncheck clean.

---

## 18. Spec and decision 60: what the CLI shows, and how a run closes

Merged 2026-11-20.

#### Summary
- **Decision 60** records the CLI's calls from the M1 build:
  - the run's new fields;
  - next steps written from the command's folder;
  - exit statuses;
  - M1's `approve`;
  - a click taking the offer;
  - a note that took;
  - a dead run's close;
  - the wording rule: known errors from their facts, any other whole.
- **15 spec lines** hold decisions 59 and 60: 2.1.8, 3.4.22–3.4.28, 3.5.8–3.5.9, 4.4.11, 4.6.7–4.6.8, 9.3.5, 10.3.6. Each is marked as Claude's call, and the review page carries them as change C5.

#### Test plan
- Docs only. The code is the tree PR #17 merged, which passed every gate.

---

## 19. M1's close: the phase review and the real-estate run's fixes

Merged 2026-11-20.

#### Summary
- **The stop and the close:** a run's process takes SIGTERM as a stop. The record closes a dead run from its own events. A cancel interrupts a Terragrunt whose terrace has gone, once, as a fact of the record. A close keeps `needs`, says `why: killed`, and lists `not_planned`.
- **Discovery and logins:** git places each unit in an ignored folder that a checkout sits between. `--affected` is Terragrunt's own `--filter-affected`. An environment with no credentials passes where the estate chooses its own. `held` carries its login command.
- **`output`, `accounts` and `ls`:**
  - `output` is one `run --all`, its log read through a private file unlinked once open, with Terragrunt's 32 KiB cuts and glued lines handled exactly, or failing safe;
  - `ls` reads exclusions and holds from the record;
  - `accounts` lists every profile, with checks it can't make as row facts.
- **The fixture estate:** it proves the remaining scenarios end to end (2.S1, 2.S5, 2.S7, 2.S8, 3.S6, 4.S5, 4.S7, 4.S8, 4.S14, 4.S18). The integration tests fail, never skip, without the pinned tools.
- **Decision 61** and 18 spec lines record each call.

Each slice was reviewed by two independent reviewers per round until clean or converged. The accepted costs are listed in decision 61.

No new dependencies.

#### Test plan
- [x] `gofmt -l .` prints nothing
- [x] Under `""`, `demo` and `integration`: `go vet`, `go test -race ./...`, `golangci-lint run`, `go build`, all clean (integration: the real Terragrunt 1.1.6 and OpenTofu 1.12.1, the e2e suite included)
- [x] `go mod tidy -diff` and `go tool govulncheck ./...` clean
- [x] `demo/check.sh` under the current bash and under bash 3.2

---

## 20. accounts: a login terrace can't tell reads unknown, not signed out

Merged 2026-11-20.

#### Summary
- **What the real run showed:** M1's second read-only run on a real estate used no profile and an environment holding no credentials. A start passed there, as decision 61 lets it (6.3.6), but `accounts` said the environment's login was `signed_in: false`.
- **The fix:** `accounts` now reads that login as unchecked with reason `environment_empty`. The rule has one owner, `start.EstateChoosesCredentials`, which the start and `accounts` share.
- **`signed_in` is null wherever a login couldn't be told:** `environment_empty` and `out_of_reach`, on profile and account rows alike. The account rule matches `can_delete`'s: false where any profile is signed out, true where all are signed in, null otherwise.
- **Docs:** spec 3.4.35 and decision 61 say so.

#### Test plan
- [x] `gofmt -l .` prints nothing
- [x] Under `""`, `demo` and `integration`: `go vet`, `go test -race ./...`, `golangci-lint run` and `go build`, all clean
- [x] `go mod tidy -diff`, `go tool govulncheck ./...`, and `demo/check.sh` under both bashes, all clean

---

## 21. Decisions 62 and 63, and the Setup 2 spike

Merged 2026-11-20.

#### Summary
- **The spike** (`spikes/setup2/`): Claude Code's sandbox, with terrace excluded, closes only the direct routes to the delete sign-in's two gaps. An excluded terrace runs Terragrunt and OpenTofu outside the sandbox, over files the agent can write.
- **Decision 63**, agreed with Lee: Setup 2 stays out of v1. terrace never sets up or recommends a sandbox, and the docs give both gaps as known limits. Spec 5.5.13 records it.
- **Decision 62**, Claude's calls: what the agent-side hook guards, and how the agent's `approve` is pinned to Claude Code's prompt. Its spec lines land with M3's code.

#### Test plan
- [x] Docs and the throwaway spike only: no Go, and nothing in `demo/`
- [x] The spike's files checked for machine paths and personal details: none

---

## 22. M2 slice 3: the in-flow renderer and its live region

Merged 2026-11-20.

#### Summary
- **The live view:** a run in a terminal now draws as `design/terminal-ui.md` signs it off. It shows the header, unit rows settling, running units with their latest output, progress, failures with the tools' own diagnostic, and the close with next steps. It's held cell for cell to 37 golden frames at Lee's four widths. Ctrl-C asks whether to detach or cancel, and `terrace watch` follows a run or waits for the next one. Plain output, with no escapes, goes wherever stdout isn't a terminal.
- **The terminal:**
  - the block steps aside below 52 columns or 10 rows, and in the background;
  - Ctrl-Z, Ctrl-\, Ctrl-S and closed windows leave the terminal as it was;
  - Ctrl-Z in an orphaned process group is dropped, as the system drops it;
  - the colour query's late answers never reach the shell.
- **Decision 64** (Lee): the name column is never narrower than 16 cells, so short unit names are never cut while they run. No drawn frame changes.

New packages: `internal/ink`, `internal/flow`, `internal/terminal`, `internal/frametest`, `internal/seam/seamtest`.

New dependency: `github.com/rivo/uniseg`, for the cell widths of the tools' output. `golang.org/x/sys` becomes direct, for terminal modes, size and the process's job-control state. Both are already common in Go terminal tools, and the standard library has neither.

#### Test plan
- [x] Every gate under the default, `demo` and `integration` tags: gofmt, vet, `go test -race ./...`, golangci-lint and build; plus `go mod tidy -diff`, govulncheck, and `demo/check.sh` under bash 5 and bash 3.2
- [x] 37 golden frames cell for cell; the width sweep at nine sizes with long-name and short-name worlds; live redraws ending identical to their replays
- [x] pty tests of the terminal's mode, the colour query, and Ctrl-Z: 400 of 400 runs without `-race`, and 200 of 200 with it
- [x] Three review rounds, each by two independent reviewers, converged

---

## 23. M2 engine: units settle as OpenTofu says they're done

Merged 2026-11-22.

#### Summary
- **Live settling:** a unit settles as OpenTofu's own last line says it's done (`Apply complete!`, `Destroy complete!`, and `No changes.` where the unit can't wait for a later round), so the live view ticks units off as they finish, not at the round's end. A plan with changes, and a failure, still settle at the round's end.
- **Terragrunt's report has the last word:** an agreeing report keeps Terragrunt's durations, a failed or excluded word replaces the live one, and with no word of its own the live word stands. A unit's later word in a round replaces its earlier one, as the seam now says.
- **Progress and the estimate:** the counts are the engine's own. The estimate is the round's own pace, shown once a unit has settled. A unit starts at its own command, not at a dependency's `init`. Decision 65 records the calls.

#### Test plan
- [x] Every gate under the default, `demo` and `integration` tags, plus tidy, govulncheck, and `demo/check.sh` under bash 5 and 3.2
- [x] Real Terragrunt 1.1.6 and OpenTofu 1.12.1 logs replayed through the real client; integration runs in the demo world settle each dependency before its dependent starts
- [x] Three review rounds by two independent reviewers; the report-word rules mutation-checked

---

## 24. M2 slice 4a: the summary, the questions and their answers

Merged 2026-11-22.

#### Summary
- **The summary and the questions in the terminal:** the plan's summary, the approval question, a plan's offer to apply, Ctrl-C's detach-or-cancel, and the plain, compact, one-line and `--json` forms of each. Every view matches its signed-off frame at Lee's widths, and the width sweep covers the new views.
- **Only a deliberate keypress answers:**
  - a read bringing more than one key's bytes answers nothing;
  - bracketed paste is on while keys are read, and anything pasted is dropped;
  - after drawing a question, terrace sends DA1 and drops every key until the terminal answers, so nothing sent before the question showed can answer it.
- **A run needing the delete sign-in where none was set up when it started** is refused in the record and said so in every view. The other calls are in decision 66: a withdrawn offer exits 0, an offer held by another run stays up with a line, and notes print in the summary.

#### Test plan
- [x] Every gate under the default, `demo` and `integration` tags, plus tidy, govulncheck, and `demo/check.sh` under bash 5 and 3.2
- [x] The fence, paste, burst and flush rules tested on a real pty, including the reviewers' reproductions (an OSC reply's tail split across a flush, a paste's last chunk, a paste holding its own end mark)
- [x] Three review rounds by two independent reviewers; the new rules mutation-checked

---

## 25. M3: the agent's side — hook, setup, guide and approve

Merged 2026-11-22.

#### Summary
- **`terrace hook`:** Claude Code's PreToolUse hook over Bash and Monitor.
  - It refuses applies, destroys and the other state writers of 5.6.3.
  - It asks before any write to `terrace.hcl` or the Claude settings files.
  - It pins the agent's `approve` to Claude Code's prompt: the prompt shows the run's one-line summary, and the command is rewritten to name the question shown.
  - It reads within bounds (decision 67): exact where it can read a command whole, failing closed elsewhere. For git it asks git itself whether a guarded file would change.
- **`terrace setup`** writes the ask rules and the hook into the repo's `.claude/settings.json`, merging into what's there. With no terminal, `approve` refuses in a repo whose settings lack them or undo them, at any precedence: managed, local, shared or user.
- **The guide** (`terrace guide` and the skill) tells the agent how to work with terrace, and names every `--json` field. **`approve` with no terminal** records the click as the user's, through the prompt, with its exits in spec 3.5.9.

Stacked on #24, the summary and questions: the hook's prompt uses that slice's one-line summary.

#### Test plan
- [x] Every gate under the default, `demo` and `integration` tags, plus tidy, govulncheck, and `demo/check.sh` under bash 5 and 3.2, on this tree with #24 beneath it
- [x] The hook's tables: about 500 lines it reads where they run and 108 git cases, including every line from six review rounds; about 45 mutants of the bounded rules, each caught
- [x] git's questions tested against a real git, and the settings check against every precedence layer
- [ ] The Claude Code session on the demo world (spec 13.4.2), done with Lee once the delete sign-in lands

---

## 26. termgrid: two stricter checks from the terminal-design skill

Merged 2026-11-22.

#### Summary
- **`compare()`:** a blank cell under reverse video is now compared whole. Reversed, a blank's ink is the ground the terminal paints, so a wrong colour on a band's blank cells used to pass.
- **`sweep()`'s "a cut name with room" check** now finds a cut name of several words ("Help desk re…"). It used to match only one word before the `…`.
- Both come from the terminal-design skill's own `termgrid.py`, which this copy now matches exactly. Drawing, the `.txt`/`.ansi` output and `read_ansi` are unchanged.

#### Test plan
- [x] `python3 -I design/paper/round3/round3.py`: 178 frames read back from their `.ansi` with 0 differing, and 177 swept with 0 width checks broken under the stricter rules
- [x] No Go, `demo/` or golden frame changes: the Go gates are main's as they stand

---

## 27. M4 slice 6: the lists — runs, accounts, ls, output, cancel and note

Merged 2026-11-23.

#### Summary
- **The lists draw as their signed-off frames show them:** `runs`, `accounts` (with the delete sign-in's rows and the write-access warning), `ls`, `output`, and the lines `cancel` and `note` print. All 26 frames match cell for cell. Plain output is the drawn rows at 120 columns with no pens; `--json` is unchanged.
- **`ls`'s tree is bounded by rules.** A row's flags are whole items, the form comes from the width alone, a row that doesn't fit wraps its items under its name, a run's code is never cut, and every cut is marked. A seeded sweep checks this over 160 trees at every width from 40 to 140, about 634,000 rows. The tree and long output values lay out in linear time.
- **The print-and-exit lists ask the terminal's background and nothing more,** so keys typed while `accounts` checks AWS stay for the shell. Decision 68 records the calls. Lee approved the words no frame drew.

#### Test plan
- [x] Every gate under the default, `demo` and `integration` tags, plus tidy, govulncheck, and `demo/check.sh` under bash 5 and 3.2
- [x] Golden frames, plain goldens and CLI goldens; the width sweep; the seeded layout sweep; allocation-ratio tests for the tree and `WrapValue`
- [x] Three review rounds by two independent reviewers; the surviving mutants each pinned by a test
- [ ] The `runs` and `accounts` tapes checked by eye by Lee, with M4's other tapes

---

## 28. M2 slice 4b: the delete sign-in, from start to finish

Merged 2026-11-23.

#### Summary
- **A round that deletes in a human tier now needs your click and a real delete sign-in.** Before this, a configured sign-in let the click alone approve. A view of the run in your terminal starts an IAM Identity Center device sign-in, shows its link and code there alone, takes the role keys, and signs the token out at once.
- **The keys pass to the run's process over a unix socket** in a 0700 folder, never on disk. The run checks the peer's uid, takes one set per round, and checks the keys with STS: the account and permission set must be exactly the delete profile's. Then it applies that round with them, in the apply profile's region, and drops them once the apply ends.
- **Lee's rulings:**
  - every round that deletes asks for a new sign-in;
  - `r` at the sign-in rejects the run.

  The words no frame drew are approved, and decision 69 records the rest. A timing test in `internal/terminal` gets slack for a loaded machine under `-race`.

#### Test plan
- [x] Every gate under the default, `demo` and `integration` tags, plus tidy, govulncheck, and `demo/check.sh` under bash 5 and 3.2. One timing flake in `internal/terminal` was fixed here, then that package passed under all three tags and 20 times in a row under `-race`.
- [x] The engine end to end over the real socket. The click alone, a hand-written `SignedIn`, wrong keys and two takes all fail closed. The link and code reach nothing the agent sees, and nothing lands on disk.
- [x] The AWS adapter against a fake endpoint; the frames and the width sweep
- [x] Three review rounds by two independent reviewers, with no way past the gate found; surviving mutants pinned by tests
- [ ] The `signin`, `tour` and `failure` tapes checked by eye by Lee

---

## 29. The run screen in OpenTofu's own words, and show to match

Merged 2026-11-23.

#### Summary
- **The run screen is rebuilt to decision 70,** after Lee ran terrace on a real estate and found the old screen hard to follow:
  - a small live block of status rows, with `starting OpenTofu` covering the silent seconds;
  - each round's plan printed once into the scrollback, in OpenTofu's own text;
  - the risks only when there are any;
  - a question in one sentence that counts exactly what the round applies;
  - one close line.

  It never redraws an unchanged frame and never erases a line before writing it.
- **`show` prints a run as its screen settled it (decision 72).** There is no full-screen drill-down. With a unit or an address, it prints that unit's OpenTofu text, or one resource's block from it.
- **The edges are settled as Claude's calls (decisions 73 and 74).** These cover:
  - the plan text bounded by OpenTofu's own section markers;
  - Terragrunt retries;
  - records from older builds;
  - changes counted per resource;
  - settled lines wrapped and never cut.

  Decision 71 records the new working rule: Claude makes the product calls and logs their source.

#### Test plan
- [x] All gates under the default, `demo` and `integration` tags, plus tidy, govulncheck, and `demo/check.sh` under bash 5 and 3.2.
- [x] The plan filter against real OpenTofu 1.12.1 captures, each compared whole to a golden: keys with spaces, deposed objects, heredocs, drift, outputs, destroys, partial plans, forgets, moves and retries.
- [x] `show` against the run's own view, byte for byte, at every prefix of every fixture.
- [x] Region bytes: no write for an unchanged frame, write-over inside a synchronized update, and the update closed after a partial write.
- [x] The gate's tests (fence, seen key, bursts, paste, DA1, Ctrl-Z, sign-in) still pass, with their bytes adapted.
- [x] Four rounds of review by two independent reviewers, the last coming back with nothing serious.
- [x] The tour, signin and failure tapes at 52/73/108/138, and show-108, checked by eye.
- [ ] Lee tries it.

---

## 30. A Claude Code session in the demo world, for M3's done-when

Merged 2026-11-24.

#### Summary
- **`demo/claude.sh` opens a real Claude Code session in the demo world's `~/infra`.** It runs with the world's home and environment, and with `terrace setup`'s ask rules, hook and skill in place. The session reaches only the world's tools: the launch sets the PATH, and the world's login-shell profiles keep path_helper from putting Homebrew first.
- **The login is a `claude setup-token` token,** kept in the login keychain under its own name. `demo/claude.sh token` takes it from the clipboard, and refuses it if it looks cut. The script passes it on a file descriptor (`CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR`), so it is in no environment, argument or file. The person's own Claude Code config and keychain items are never touched.
- **`demo/README.md` gets a runbook for spec 13.4.2's five checks:**
  - an allow-tier apply;
  - a human-tier apply on the prompt's Yes;
  - a raw `tofu apply` refused;
  - a disguised approve refused;
  - a replacement left waiting for the sign-in.

#### Test plan
- [x] `TestE2EClaudeCodeSessionRunbook` walks every runbook step against terrace with the real tools, up to the sign-in.
- [x] A `claude` check in `demo/check.sh` runs a stand-in claude and proves four things:
  - login bash, zsh and sh find only the world's tools;
  - the token arrives on the descriptor alone;
  - HOME, USER and SHELL are the world's;
  - a refused folder or a failed build stops the script with the folder unchanged.
- [x] A made-up token on the descriptor got Claude Code's 401, not "Not logged in".
- [x] All gates under the default, `demo` and `integration` tags, plus tidy, govulncheck, and `demo/check.sh` under bash 5 and 3.2.
- [x] Two reviews, then a scoped review of each fix round.
- [ ] Lee runs the session.

---

## 31. The demo session's login lives in the world, not the keychain

Merged 2026-11-24.

#### Summary
- `demo/claude.sh` no longer touches the macOS keychain or the clipboard, and no longer passes a token. The `token` step, its width check and the descriptor hand-off are gone.
- Claude Code logs in with `/login` inside the session. With the world's home there is no login keychain, so Claude Code keeps its credentials in `<world>/home/.claude/.credentials.json`, and they go with the world.
- The README's runbook says so, and `demo/check.sh`'s `claude` check now asserts the script never calls `security`, sets no `CLAUDE_CODE_OAUTH_TOKEN*` variable and passes no token.

#### Test plan
- [x] `demo/check.sh` under bash 5 and 3.2, every check passing; shellcheck clean.
- [x] No Go changed.
- [ ] Lee runs the session.

---

## 32. Home: terrace with no command, full screen, with its search

Merged 2026-11-24.

#### Summary
- **`terrace` with no command opens home** (slice 5, M4). It is the estate's accounts, folders and units in Miller columns, with recent runs, the account logins with their `▲` warning, the unit under the cursor, and a search behind `/`. It is built to the signed-off `home-*` and `search-*` frames, on the full-screen surface the dropped `show` drill-down had built (`internal/screen`). With no terminal, it prints the runs going or waiting and the logins.
- **Leaving home (decision 75).** `q`, `Esc` and `Ctrl-C` leave at once. `s`, `w`, `p` and `a` leave home first and run `show`, `watch`, `plan` or `apply` in the flow. Every exit gives the terminal and the keyboard back, a panic behind home included.
- **What home shows, and when its keys act (decision 76, amended).**
  - Home opens at once on the last discovery it kept for the checkout, while a fresh one runs. Runs never use the kept one.
  - One discovery serves both the units and the logins.
  - An action key acts only on what the frame on screen showed. It counts only if read after that frame finished writing, and after every retake of the screen.
  - Names are cut with `…` so the columns keep their room.
- **Along the way:**
  - a taken plan offer reads as done in `runs`;
  - `screen.Write` keeps a full-width row's last cell;
  - the lists' width sweep runs every width under `-race` in under two minutes, split per tree.

#### Test plan
- [x] All `home-*` and `search-*` golden frames, held disagreements named: d8x3's unit name, the "found so far" counts, and the search's key line.
- [x] The width sweep, with no row wider than the screen.
- [x] Key tables, short-of-rows, type-ahead, burst and Ctrl-Z/fg/bg/resize tests on a real surface, with slow writers.
- [x] The hand-over order, and the plain output, including `TERM=dumb`, a background job, and end to end against the real tools.
- [x] All gates under the default, `demo` and `integration` tags, plus tidy, govulncheck, and `demo/check.sh` under bash 5 and 3.2.
- [x] Two reviews, then three rounds of scoped review on the fixes, the last two finding it fit.
- [ ] Lee checks the home tapes by eye (M4's done-when).

---

## 33. The lists' review tapes keep their last screenshot

Merged 2026-11-24.

#### Summary
- vhs writes a screenshot a frame late, so a tape that ends on its `Screenshot` can exit before writing it. `lists-73`, `lists-108` and `lists-138` lost their accounts screenshot that way.
- Each lists review tape now waits a second after its last screenshot, as the other review tapes do.

#### Test plan
- [x] `demo/review.sh lists-52 lists-73 lists-108 lists-138` writes all three screenshots at every width.
- [x] `demo/check.sh` under bash 5 and 3.2.

---

## 34. M5: release tooling, the README and the docs

Merged 2026-11-24.

#### Summary
- **Release tooling** (decision 78): `.mint.toml` runs `press check` at preflight, `scripts/gated` then `press prepare` before the tag, and `press upload` after. `.press.toml` builds signed, notarised darwin arm64 and amd64. `scripts/gate` runs CLAUDE.md's whole gate list and records the tree; `scripts/gated` passes a recorded tree, or one changed since only in prose and pictures, and runs govulncheck either way. `terrace --version` prints the tag's version, from a release or a `go install`, and `devel` with nothing stamped. `docs/releasing.md` gives the release's steps in order.
- **Docs** (decisions 77, 79): a README with art from six new tapes; `docs/config.md`, `docs/credentials.md`, `docs/agents.md`, `docs/known-limits.md`, and `docs/guide.md`, held to the binary's guide by a test. Every page promises an approval the agent can't give *by mistake*, and the known-limits page states every known way round it.
- **Fixes the reviews found:** a delete sign-in is set up only where its profile signs in itself (`cloud.Profile.OwnSignIn`), and `terrace accounts` says why one isn't. `start` reports the run's state as it stands. The two load-sensitive tests are robust. golangci-lint waits for another project's run. Test fixtures and the spike carry no personal names or machine paths.

#### Test plan
- [x] `scripts/gate` on the merged tree: gofmt; vet, `test -race`, golangci-lint and build under the default, `demo` and `integration` tags; `go mod tidy -diff`; govulncheck; `demo/check.sh` under bash 5 and 3.2. Every gate passed, and the tree was recorded.
- [x] `scripts/gated` on this tree takes the fast path after govulncheck.
- [x] Two independent reviews each of the release tooling (three rounds) and the docs (four rounds), the last converging on wording.
- [x] `press build` (unsigned) built both targets, which print `terrace 0.0.0-check`, arm64 and under Rosetta.
- [x] `measure.py` passes on all five user pages.
