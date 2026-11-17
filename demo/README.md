# The demo world

`world.sh` builds a world that reaches nothing real: a home of its own, with an estate at `~/infra`
that real, pinned Terragrunt and OpenTofu plan and apply on local state, with `terraform_data`
resources, so every run is offline. The README's tapes record terrace in it, and terrace's
end-to-end tests run against it, so the tests and the tapes share one world.

```bash
demo/world.sh fresh          # the estate with nothing applied
demo/world.sh applied        # everything applied, then a change staged
source demo/profile.sh       # a shell in the world, as a tape has it
demo/check.sh                # check the world runs as the tapes and tests need
demo/record.sh               # every tape: record it, then make its art
demo/review.sh               # every review tape's screenshots, in demo/out/review/
```

## The world

- **Where:** `/tmp/terrace-demo`, named by its physical path (macOS keeps `/tmp` at
  `/private/tmp`), so every path the tools print is the same on every machine. `DEMO_WORLD` moves
  it, so two checkouts can build at once, but the paths in a recording then name that directory:
  record the art at the default. `world.sh` empties the world before it builds, so it refuses a
  `DEMO_WORLD` that holds anything but a world, which it knows by its `.terrace-demo-world` file.
- **Home and git:** `HOME` is the world's `home/`. Git reads only the world's `gitconfig`
  (`GIT_CONFIG_GLOBAL`, with `GIT_CONFIG_NOSYSTEM=1`), and every commit is dated, so every hash is
  the same on every build.
- **Tools:** `bin/` holds the Terragrunt and OpenTofu that the repository's `mise.toml` pins, and
  terrace, built from the checkout with `-tags demo` at version 0.1.0. Terragrunt runs OpenTofu
  (`TG_TF_PATH=tofu`). `DEMO_SKIP_BUILD=1` builds the world without terrace.
- **The cloud:** `home/.aws/config` holds an `acme` SSO session and the profiles the tiers name, one
  for plans, applies and the delete sign-in in each account. Nothing in the world reaches AWS.
- **The environment:** `env.sh` sets the world's `HOME`, `PATH` and git, and unsets what the user's
  shell carries that could change a run: every `AWS_*`, `GIT_*`, `TF_*`, `TG_*`, `TERRAGRUNT_*` and
  `TERRACE_*` variable. `world.sh` builds in it; `profile.sh` adds `TZ=UTC`,
  `COLORTERM=truecolor`, no `NO_COLOR`, a bare `❯ ` prompt, `cd ~/infra` and `clear`.
- **The switches,** each read as a run starts, so nothing in git changes:
  - `TERRACE_DEMO_FAIL=1` fails acme-prod's api/database wherever an apply creates or replaces it,
    through a `local-exec` provisioner that exits 1 with an RDS-like error, in a fresh world and an
    applied one. It changes no plan.
  - `TERRACE_DEMO_OUTPUT_CHANGE=1` takes api/database's `endpoint` output from its instance
    (`get_env` in its `terragrunt.hcl`), so in an applied world, where the change replaces the
    instance, the plan changes the output that api/service reads, and api/service and ops/alarms
    wait for round 2 with data/etl (spec 4.S7).

## The estate

`demo/estate/` is copied to `~/infra` and committed in four dated commits. A unit's path is
account, environment, folder, region, unit, so terrace names `acme-prod/production/api/eu-west-1/database`
`api/database`, with `eu-west-1` once in its header.

```
infra/
├── root.hcl              every unit's local backend, its state under .state/, ignored
├── terrace.hcl           the tiers, the account guard, terraform_data as data-holding
├── acme-prod/            111122223333
│   ├── account.hcl
│   └── production/
│       ├── platform/eu-west-1/vpc
│       ├── api/eu-west-1/database    ← vpc       the replacement, both switches
│       ├── api/eu-west-1/service     ← database  round 1, or 2 with the output-change switch
│       ├── api/eu-west-1/alb         ← vpc       the destroy
│       ├── ops/eu-west-1/alarms      ← database
│       ├── web/eu-west-1/cdn         ← alb       no changes
│       ├── data/eu-west-1/stream                 new in the change
│       └── data/eu-west-1/etl        ← stream    new, planned against stream's mock outputs
├── acme-staging/         444455556666
│   ├── account.hcl
│   └── staging/
│       ├── platform/eu-west-1/vpc
│       ├── api/eu-west-1/database    ← vpc
│       ├── api/eu-west-1/service     ← database  an apply that needs no approval
│       ├── data/eu-west-1/bucket                 with etl, a destroy
│       └── data/eu-west-1/etl        ← bucket
└── acme-shared/          777788889999
    ├── account.hcl
    └── shared/
        ├── dns/eu-west-1/zones                   no changes
        ├── ecr/eu-west-1/repos       ← sso       an add and a change
        ├── iam/eu-west-1/sso                     the move
        ├── logs/eu-west-1/archive                the removal from state
        └── network/eu-west-1/transit ← zones     left out by its exclude block
```

Each unit's `main.tf` holds its `terraform_data` resources, named for what they stand in for. A
dependency's mock outputs are allowed for `validate` and `plan` only, so an apply never takes one.
Terragrunt logs a warning for each unit planned against them.

| Tier | Matches | apply | destroy | Profiles |
|---|---|---|---|---|
| production | `*/production/**` | human | never | `{account}`, `{account}-apply`, `{account}-delete` |
| staging | `*/staging/**` | allow | human | the same |
| shared | `*/shared/**` | human | human | the same |

**`applied`** applies everything (network/transit, excluded, never runs), then copies
`demo/change/` over the estate and stages it:
- acme-prod: api/database's engine goes from 15.4 to 16.1, which replaces its instance, adds a
  parameter group and changes its security group, its outputs unchanged; api/alb destroys its
  legacy redirect; api/service and ops/alarms change; data/stream is new, and the new data/etl
  reads its outputs, so it plans against mocks and alone waits for round 2, as k7f2 does.
- acme-shared: iam/sso moves `readonly` to `read_only` and changes its policy; logs/archive forgets
  `cloudtrail_2019` without destroying it; ecr/repos adds a repository and changes its lifecycle.
- acme-staging: api/service changes.

**What it can't show.**
- Amber flags: every resource is a `terraform_data`, which `terrace.hcl` makes data-holding, so
  every destroy and replacement is red. The golden frames hold the amber look.
- Drift: it needs a remote object that changes outside OpenTofu.
- A clean import: it needs a resource whose imported state matches its config, which a
  `terraform_data` with an `input` never does.

## Checking the world

`check.sh` builds the worlds it needs, without terrace, and checks them with the real tools, as CI
does (`.github/workflows/demo-world.yml`) on Linux and macOS:
- **fresh:** the estate plans, its dependents against mock outputs.
- **applied:** acme-prod/production's plan replaces api/database, destroys the redirect, creates
  data/stream and plans data/etl against mocks; acme-shared/shared's moves, forgets and excludes;
  once data/stream applies, data/etl plans against its real outputs; the change applies, and a plan
  after it has no changes.
- **output-change:** in acme-prod/production's plan JSON, only data/stream's new output changes;
  with `TERRACE_DEMO_OUTPUT_CHANGE=1`, api/database's `endpoint` changes too.
- **failure:** `TERRACE_DEMO_FAIL=1` fails an apply of acme-prod/production, applied and fresh.
- **determinism:** two worlds, at two paths, make the same commits and stage the same tree.

## The look

Lee's Ghostty: JetBrains Mono, Nordfox as Ghostty ships it, `LetterSpacing 0`, `LineHeight 1`, no
blinking cursor, the cursor the background's colour, 30 frames a second, typing at 45 ms, and `❯`
as the `WaitPattern`. `look.tape` holds it, and every tape sources it first.

- **Art** is recorded at 108 columns in 25px type, cells of 15 × 34 px: with `finalize.sh`'s 30 px
  margin a frame is 1680 px wide, twice the README's 840. A ruler of 108 columns on 24 rows fits
  without a wrap.
- **Tapes compared with the frames** take Paper's cell, 9 × 20 px at 15px, as `look.tape` says.

## The tapes

None yet: terrace draws nothing until M2. `design/terminal-ui.md`, "Pictures", names them: `tour`,
`home`, `signin`, `failure`, `show`, `runs` and `accounts`. A tape builds its world out of sight,
then shows the run:

```
Hide
Type 'demo/world.sh applied && source demo/profile.sh' Enter
Wait
Show
```

A tape whose first line is `# art: still` makes a still; the rest make clips. Each sets the height
its run needs at its tallest, and ends on a `Wait+Screen` for a line only its run's real path prints,
so terrace failing early fails the recording rather than leaving a still that looks right.

`demo/review/` holds the review tapes: a tape per command a change touches, a `Screenshot` at every
state it passes through, into `demo/out/review/<tape>/`.

## How a tape becomes art

`record.sh` deletes the tape's old frames, runs it through vhs, and hands its frames to
`finalize.sh`, which makes, from the frames themselves rather than a video, an animated WebP and an
MP4 for a clip, or a lossless WebP of the last frame for a still, cropped to what it drew, each in a
margin of the theme's background. The art goes to `art/` at the repository's root and is committed
with the change it shows. `demo/out/`, the frames and review screenshots, is never committed.

## Setting up

```bash
mise install                 # the pinned Terragrunt and OpenTofu
brew install jq              # check.sh reads plan JSON with it
brew install vhs ffmpeg webp # vhs 0.12 or later
ls ~/Library/Fonts /Library/Fonts | grep JetBrainsMono-Regular
```

## Gotchas

- **The sandbox.** vhs drives a headless browser that connects to ttyd over loopback, which an
  agent's sandbox can refuse (`could not open ttyd: ... ERR_CONNECTION_REFUSED`): run `record.sh`
  and `review.sh` with the sandbox off then.
- **Settings come first.** A `Set` after any other command is ignored, and `LetterSpacing` takes no
  negative value.
- **Quoted paths.** A path with a `/` in a tape must be quoted, or the tape doesn't parse.
- **Silent failures.** vhs can run a tape, report nothing wrong, and write nothing. `record.sh` and
  `review.sh` delete a tape's output before they record; `finalize.sh` stops when there are no
  frames, `review.sh` when there are no screenshots.
- **`TMPDIR` on another volume.** vhs records under `$TMPDIR`, then moves the frames to the tape's
  `Output`; across volumes the move fails without a word. `record.sh` and `review.sh` give vhs a
  `TMPDIR` in `demo/out`.
- **A screenshot is the next frame.** On a tall screen the capture lags the terminal: wait a second
  after each `Screenshot`.
- **`Wait+Screen` reads the top.** It matches the first screenful of output, so a tape that waits on
  the screen is tall enough for its whole run.
- **`no frames`.** A tape that shows nothing fails so: `Show` before a `Screenshot`, with a sleep
  either side.
