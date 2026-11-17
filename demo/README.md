# The demo world

`world.sh` builds a world that reaches nothing real: a home of its own, with an estate at `~/infra`
that real, pinned Terragrunt and OpenTofu plan and apply on local state, with `terraform_data`
resources, so every run is offline. The README's tapes record terrace in it, and terrace's
end-to-end tests run against it, so the tests and the tapes share one world.

```bash
demo/world.sh fresh          # the estate with nothing applied
demo/world.sh applied        # everything applied, then a change staged
demo/shell.sh                # a bash shell in the world, from any shell
source demo/profile.sh       # the same, in the bash a tape runs
demo/check.sh                # check the world runs as the tapes and tests need
demo/record.sh               # every tape: record it, then make its art
demo/review.sh               # every review tape's screenshots, in demo/out/review/
```

## The world

- **Where:** `/tmp/terrace-demo`, named by its physical path, so every path the tools print is the
  same on every machine; macOS keeps `/tmp` at `/private/tmp`, so there it prints
  `/private/tmp/terrace-demo`. `DEMO_WORLD` moves it, but the paths in a recording then name that
  folder: record the art at the default. `env.sh` owns the default and how it's resolved.
- **The guard:** `world.sh` empties a world before it builds, so it refuses a folder that holds
  anything but one:
  - `/`, the user's home, the checkout, and any folder holding either, whatever they hold
  - a folder whose `.terrace-demo-world` isn't a regular file of the user's own, not a link, naming
    the folder's own physical path
  - a folder holding anything a world doesn't make (`.terrace-demo-world`, `applied.log`, `bin`,
    `check`, `env`, `gitconfig`, `home`)

  It deletes those entries, never the folder. `<world>.lock` keeps two builds of one world apart.
  It checks Terragrunt, OpenTofu and the terrace build before deleting anything. The marker names
  the mode on its second line, and "building" until the build is done.
- **Home and git:** `HOME` is the world's `home/`. Git reads only the world's `gitconfig`
  (`GIT_CONFIG_GLOBAL`, with `GIT_CONFIG_NOSYSTEM=1`), and every commit is dated, so every hash is
  the same on every build.
- **Tools:** `bin/` holds the Terragrunt and OpenTofu that the repository's `mise.toml` pins, and
  terrace, built from the checkout with `-tags demo` at version 0.1.0. Terragrunt runs OpenTofu
  (`TG_TF_PATH=tofu`). `DEMO_SKIP_BUILD=1` builds the world without terrace.
- **The cloud:** `home/.aws/config` holds an `acme` SSO session at AWS's documentation start URL
  and the profiles the tiers name, one for plans, applies and the delete sign-in in each account.
  Nothing in the world reaches AWS, and `AWS_EC2_METADATA_DISABLED=true` keeps the SDKs off the
  instance metadata service.
- **The environment:** the world's `env` file holds its whole environment, one `KEY=VALUE` a line:
  `DEMO_WORLD`, `HOME`, `PATH` with the world's `bin/` first, the git variables, `TG_TF_PATH`,
  `TZ=UTC` and `AWS_EC2_METADATA_DISABLED`. `bin/world-exec <command>` runs a command in
  `~/infra` under it alone (`env -i`), adding only the caller's `TERM`, `LANG`, `LC_*`, `USER`,
  `LOGNAME`, `SHELL`, `TMPDIR` and `TERRACE_DEMO_*` switches. Nothing else of the caller's gets
  through: no credentials, plugin caches, tracing endpoints or `NO_COLOR`, and no
  `XDG_STATE_HOME`, so terrace keeps its run records under the world's `HOME`. Tests read `env`,
  or run `world-exec`, rather than building the environment again.
- **A shell in it:** `profile.sh`, sourced from bash, takes `world-exec`'s environment and nothing
  else, turns the switches off, and adds `COLORTERM=truecolor`, a bare `❯ ` prompt, `cd ~/infra`
  and `clear`. It refuses a world that isn't finished, and any shell but bash: zsh would keep the
  user's own environment. `shell.sh` opens a bash with it from any shell.
- **A copy:** a world copied with `cp -R` plans and applies as itself through its own
  `world-exec`, which rewrites `env`'s paths from the world's `DEMO_WORLD` to the copy's, so tests
  can build one world and copy it for each test. Its marker still names the original, so
  `world.sh` won't rebuild it in place.
- **The switches,** each read as a run starts, so nothing in git changes:
  - `TERRACE_DEMO_FAIL=1` fails acme-prod's api/database wherever an apply creates or replaces it,
    through a `local-exec` provisioner that exits 1 with the error AWS's CLI gives for an unknown
    engine version, in a fresh world and an applied one. It changes no plan.
  - `TERRACE_DEMO_OUTPUT_CHANGE=1` takes api/database's `endpoint` output from its instance
    (`get_env` in its `terragrunt.hcl`), so in an applied world, where the change replaces the
    instance, the plan changes the output that api/service reads, and api/service and ops/alarms
    wait for round 2 with data/etl (spec 4.S7).
  - `TERRACE_DEMO_HOLD=<file>` holds every unit's plan and apply, before OpenTofu starts, while
    the file exists (a `before_hook` in `root.hcl`), so a test keeps units running for as long as
    it needs, to cancel a run, close its terminal or overlap it, then deletes the file.
  - `TERRACE_DEMO_SLOW=<seconds>` makes each unit's plan and apply that much slower, so a tape
    shows units running.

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
- A unit that keeps running: every plan and apply takes well under a second unless
  `TERRACE_DEMO_HOLD` or `TERRACE_DEMO_SLOW` holds it.
- AWS's attributes: a change reads as `input`, and a replacement as `triggers_replace`.
- AWS's own failure: the failure is OpenTofu's `local-exec provisioner error`, with the command
  and the CLI's message under it.
- Stable ids: a `terraform_data` id is a random UUID, different on every build, so goldens mask
  them.

## Checking the world

`check.sh` checks the world with the real tools, as CI does (`.github/workflows/demo-world.yml`)
on Linux and macOS with the network cut off. It builds its worlds, without terrace, in a
temporary folder of its own, removed after, so two checkouts can check at once; `DEMO_WORLD`
names one instead. It reads plan JSON with jq.
- **fresh:** the estate plans, its dependents against mock outputs.
- **applied:** acme-prod/production's plan replaces api/database, destroys the redirect and
  creates data/stream, and data/etl alone plans against mocks; acme-shared/shared's moves, forgets
  and excludes; the estate's plan changes exactly the units `demo/change/` touches; once
  data/stream applies, data/etl plans against its real outputs; the change applies, and then the
  estate's plan changes nothing, no output either.
- **output-change:** in acme-prod/production's plan JSON, only data/stream's new output changes;
  with `TERRACE_DEMO_OUTPUT_CHANGE=1`, api/database's `endpoint` changes too.
- **hold:** with `TERRACE_DEMO_HOLD` naming a file, a plan waits while the file exists and
  finishes once it's gone.
- **failure:** `TERRACE_DEMO_FAIL=1` fails an apply of acme-prod/production on api/database,
  naming the `aws rds create-db-instance` call, and api/service and ops/alarms don't run, applied
  and fresh.
- **determinism:** worlds built at two paths make the commit and stage the tree whose hashes
  `check.sh` holds, so Linux and macOS build the same world. A change to `demo/estate/` or
  `demo/change/` changes them.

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
brew install mise jq         # mise, which installs the pinned tools; jq, for check.sh
mise install                 # the Terragrunt and OpenTofu mise.toml pins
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
