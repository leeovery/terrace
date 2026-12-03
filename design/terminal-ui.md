# terrace terminal UI

terrace draws in three ways (decision 23). A run prints into the terminal's normal flow and redraws only a live region at its foot. Home takes the whole screen. The lists and `show` print and exit. The look is signed off (decisions 28 and 39) and drawn in the Paper file "terrace · terminal look" (`01M7JK4QYZ5RHAEYQ5N69YTJ1B`), on two pages: "FINAL · terminal look · signed off 2026-11-17" and "FINAL · terminal look · remaining screens · signed off 2026-11-17". Its idea: a run is a small live block of its units' status rows, with each round's plan printed once above it into the scrollback in OpenTofu's own words (decision 70); `show` prints a run as its view settled it (decision 72); browsing is Miller columns, with a tree trimmed by a search behind `/`; and a failure reads in the run's own style (decision 25). The colour is one blue accent over the terminal's own colours (decisions 26 and 27). This doc settles that look and how it's built.

**The frames are the truth.** `design/paper/round3/round3.py` is the generator of record, and its `frames/` hold every screen as a `.txt` and an `.ansi`. They settle layout, marks, wording and widths; where this doc and a frame differ, the frame is right and this doc is wrong. Round three's screens are on the first FINAL page. The screens it didn't draw are in `round3.py` too, signed off with round four (decision 39) and drawn on the second FINAL page, with the round-three frames that changed since: `home-173x53` with recent runs (decision 29), the four `search-*` frames whose fold says folders (decision 32), and the four `signin-*` frames with decision 36's line. Each frame has one version in Paper, and every frame `round3.py` draws for terrace's own output is a golden frame. A change to the look starts in `round3.py`: change it, regenerate, redraw in Paper, check the rows, then change this doc.

**A run's view is the exception** (decision 70). Its look was signed off on a replay of real runs, not in Paper, and its frames come from the build: `internal/flow/testdata/frames`, written by the frames test, and checked by eye as tapes at Lee's sizes. `round3.py`'s frames of a run's view are retired; this doc and the build's frames settle it. `show` is the same exception (decision 72): it prints a run as its view settled it, its frames come from `internal/flow/testdata/show`, and `round3.py`'s drill-down frames, `unit-*`, `resource-*`, `show-summary-*` and `show-log-*`, are retired.

**Frame names.** A frame's stem names its screen and size. A view in the flow is drawn at 52, 73, 108 and 138 columns (`plan-108`). A full-screen view is drawn at 52×30, 73×36, 108×24, 138×15 and 173×53 (`home-108x24`). `home-108x24-dayfox`, `question-108-dayfox` and `apply-108-dayfox` are the same screens on a light terminal. `readme` is the legend of marks. Round four's views in the flow are drawn at 52, 73 and 108, since at 138 they draw as at 120, and the short terminal at the sizes its steps need (`short-73x10`). Below, `plan-*` means all of a screen's sizes.

## Scope

**What this covers.** Everything terrace writes to a terminal: the runs (`plan`, `apply`, `destroy`, `watch`), home and its search, `show`, and the lists (`runs`, `accounts`, `ls`, `output`). It also covers the two texts terrace writes for Claude Code: the compact summary the agent pastes into chat, and the one-line summary in the approval prompt.

**Plain output.** When stdout isn't a terminal, terrace prints plain text:
- The same lines a terminal gets once they've settled, in the same words and marks, drawn at 120 columns, the widest form.
- No colour and no escape codes of any kind.
- No live region. A run prints each line once, as it settles: the run's title and its line as it starts, since no block shows them, then each round's plan once, at its question, the answers, each round's rows as its apply ends, the close and next. Spinners and running units aren't printed (decision 70), nor is a command's working line: the page prints once it's ready (decision 85).
- No questions. A question needs stdin and stdout to be terminals. A run that waits for approval prints its round's plan, then `k7f2 waits for your click and sign-in · expires 15:02`, then a `next` item with `terrace watch k7f2`, and the command ends. The run keeps waiting, because runs are detached.
- `show` prints the same lines it prints in a terminal, as a run's plain output does, and the log verbatim. Bare `terrace` prints home's runs going or waiting and the account logins.

**Machine output.** `--json` returns the summary and the run's code, never the log (`docs/design.md` §4.6). It never asks and never draws, whether stdout is a terminal or not. Its shape belongs to the CLI's own spec and doesn't change with the look: no field holds a colour, a style or a width. The summary in it carries the compact summary as one text field, which the agent pastes unchanged. Sensitive values are masked, as everywhere.

**What doesn't change with the mode.** The run itself, its record, its exit status and its words. A run started from any surface is the same run, and every view of it reads the same record.

## The frame

**The margin.** Every line has a one-space margin on the left and leaves the last column of its layout blank. Columns count from 0: column 0 is the margin, and a line's text starts at column 1.

**The header.** Every view but a run's opens on one header line: ` terrace ─ ` with `terrace` bold in the accent and `─` faint, then what the view is:
- home: the repo root, shortened to `~/…` (`~/infra`)
- a list or watch: its name bold (`runs`, `accounts`, `watch`)

On the right, faint, is where it stands: `~/infra · today` for runs, `~/infra · 3 accounts` for accounts, `3 accounts · 63 units` for home, `~/infra` for watch. Short of room, the right side gives way to its last part (`today`, `3 accounts`, `63 units`).

**A run's title** (decision 70). A run's view opens on its title, once: ` terrace  apply acme-prod/production`, `terrace` bold in the accent, two spaces, the verb bold and the target, cut from its start where it doesn't fit, and the code bold at the right edge. Under it, faint, a line in words: `tier production · eu-west-1 · started 14:00` while it plans, then `round 1 of 2 · eu-west-1 · planned 14:02 · expires 15:02` over the round's plan, the round only where there's more than one. The title is part of the live block until it settles: with the round's plan, with the block at the close or a detach, or, where no block shows it, as the run starts. It never comes again. `run-*` draws one run from its plan to its close.

**Width.** Views in the flow take the terminal's width up to 120 columns and no more (decision 28): at 138 they draw as at 120, and what's set on the right ends at column 118. Their least width is 52. Full-screen views fill the terminal. Plain output draws at 120. The forms each view takes at each width are under Width.

## The marks

Every state has a mark of its own, so a frame read as `.txt` says all a coloured one does.

| Mark | Colour | Meaning |
|---|---|---|
| `⠋` | accent | a unit starting OpenTofu, planning or applying; a run applying; watch waiting; the sign-in waiting. A braille spinner |
| `·` | faint | in a run's view, a unit queued, waiting for a later round or not run; and the fold of the rows short of room, `· 14 more · 4 applied` (decision 70) |
| `–` | faint | in a run's view, the units with no changes, on one line: `– no changes  platform/vpc, …` (decision 70) |
| `◆` | accent | in a run's view, a unit planned with changes (decision 70) |
| `✓` | green | a unit applied; a round or a run done; an account signed in; after a run code, that run succeeded (`by n4p8 ✓`) |
| `✗` | red | a unit failed; a run failed; an account signed out |
| `◌` | faint | a unit its exclude block leaves out |
| `?` | yellow bold | a run waiting for your click or your sign-in; yellow before a code in a rollup or a tree row (`? k7f2`) |
| `◷` | faint | a run whose plan expired before anyone approved it |
| `■` | yellow | a run a person stopped: `cancelled 10:42 by you`, or `rejected 14:10 by you` (decision 37). The record and `--json` keep rejected and cancelled apart |
| `+` | green | add; in a diff, a line or value added |
| `~` | normal ink | change; faint at the head of an attribute known only after apply |
| `±` | red | replace: delete, then create |
| `-` | red | destroy; in a diff, a line or value removed |
| `←` | cyan | import |
| `→` | cyan | a move. Faint between an old value and its new one: `"15.4" → "16.1"` |
| `⊖` | cyan | removed from state without being destroyed |
| `✖` | red | a red flag; `✖1` counts them |
| `▲` | yellow | an amber flag; drift on a unit; `▲3` counts them |
| `·` | cyan | a note flag, in a flag's place at column 1. Faint everywhere else, parting the items of a line |
| `─` | faint | the header's rule |
| `▌` | accent bold | the cursor's row, with the band behind it |
| `›` | accent bold | the open folder in a column. Faint between breadcrumbs, and in a one-column title |
| `▼` | faint | rows out of view below: `▼ 3 more`, `▼ 10 more below` |
| `│` | faint | parts the columns; the gutter of the agent's note |
| `├─` `└─` `│` | faint | the search tree's guides |
| `…` | as its text | text cut short |
| `↑↓` `←→` `⏎` `/` `esc` `a` | accent bold | keys, in a key line or beside a field |
| `(sensitive)` | yellow | a masked value |
| `╷` `│` `╵` | normal ink | OpenTofu's own diagnostic box, shown verbatim |
| `╭` `╮` `╰` `╯` `❯` | Claude Code's | Claude Code's permission prompt (`prompt-*`), with its `─` and `│`, which terrace doesn't draw |

**Words that carry a state.** The approval a run needs is in words: in a run's view its question's keys say it (`a approve, then sign in`), and a run that waits says what for (`k7f2 waits for your click and sign-in`). A run that needs none says nothing. A run's question is yellow bold. The sign-in waiting is `waiting for your sign-in`, yellow bold. Commands, links and codes to copy are cyan.

## Rows

**A unit's row in a run** is its status row, under Progress (decision 70). The rows below are those of terrace's own summary, which no view draws since decision 72.

**A unit's changes.** Most serious first (`±`, `-`, `~`, `+`, `←`, `→`, `⊖`): each change's mark in its kind's colour, its address faint, then the attributes that change in the normal ink (`~ aws_iam_role.deploy max_session_duration`). Two spaces part the changes. What doesn't fit ends in `+3 more`, faint; below 90 columns it's `+3`. Short of room, a change gives way in this order:
1. Below 90 columns, the provider's prefix goes from the address (`aws_`).
2. The first change's attributes go from the end, whole, leaving `, …` (`runtime, …`), then all of them.
3. Its address is cut from the start at a word, keeping the end: `…lifecycle_configuration.assets`.

Below 70 columns, the changes go to the line under the name, at column 3.

**Rollups.** In the summary, `= 15 no changes` is faint. After it, from the counts column plus 2, its units' names, faint, parted by ` · `, as many as fit, then `+10 more`. Below 70 the names go to the line under, at column 5. A run's view has no rollups: its units with no changes share one line (see What's live), and a queued unit has its own row (decision 70).

**A unit waiting for round 2.** In the summary, `↻ data/etl`, then `waits for round 2` in the normal ink and `planned against mock outputs from data/stream` faint, parted by ` · `. Its counts sit in the counts column and the words start at the changes column. Where the words don't fit on the line, the second part goes to the next line, at the counts column. Below 70 columns, the words go under the name at column 5. In a run's view it has its status row, `· data/etl  waits for round 2 · needs data/stream applied first`, and no row in round 1's apply (decision 70; see Progress).

**Unit names** (decision 32). Names come from the folder tree alone, since terrace assumes no layout. A unit is named by its path from the run's target, less any segment every unit in the run shares at the same depth, which the line under the run's title names once instead: in a run whose units all sit under `eu-west-1`, `api/database`, and `tier production · eu-west-1 · started 14:00` under the title (decision 70). A run across two regions keeps the region in each name. In the columns, a chain of folders that each hold one folder shows as one row: `api · eu-west-1`.

## The live region

**What's live** (decision 70). In a run's view, a small block at the foot redraws in place, and everything above it is settled and never changes. While units plan or apply, the block holds, top to bottom (`plan-108`, `apply-108`):
1. the run's title and its line, until they settle (see The frame)
2. a status row for each unit of the phase, in the run's order (see Progress)
3. the units with no changes on one faint line, cut at the edge: `– no changes  platform/vpc, platform/kms, …`, in a plan and in an apply with no approval alike
4. in an apply, what it applies: `⠋ applying across 23 units…`, counting the units the round applies alone, or `⠋ applying data/etl…` for one unit
5. a blank row, then the key line: `ctrl-c detach or cancel`. No key is offered that does nothing.

The question, the sign-in and the detach-or-cancel question are live too, each in the block's place.

**What settles.**
- At a question, the round's plan prints once into the scrollback (see The summary), and the question goes live under it.
- After the answer, the apply's rows are a new live block. When a round's apply ends, its rows settle as they stand, then `✓ round 1 applied · 39 changes · 13m 26s`, and the next round plans in a block of its own.
- When the run ends, the block's rows settle as they stand, their spinners stopped, then the close (see The close).
- A plan with nothing to change, and an apply in a tier that needs no approval, settle nothing until the close, but where no block shows the run's title (see Narrow, short or dumb terminals).
- What settles is never cut: a unit's row too long for the line wraps its name and status under the status's column, the line of units with no changes wraps under its first name, and the close and a round's line wrap as whole facts.

**The redraw.** A frame is drawn only when it changes: one that would write what's already there writes nothing. A frame moves the cursor up the block's height (CSI n A), writes each line over the one there, then erases the rest of that line (CSI K). It never erases first, so no line is ever seen blank. What's left of the last block below the new one is erased after (CSI J). The whole frame is one synchronized update (`CSI ? 2026 h` … `CSI ? 2026 l`), which a terminal paints whole. That's the only movement up. There's no alternate screen and no clearing of the screen. A row that fills its line to the terminal's last column erases nothing after it, since a terminal waiting there to wrap would erase that column. The width is read again at each redraw. The block redraws on every event and every spinner frame. The cursor is hidden while a block is live and shown again on every exit.

**Its height.** The block is never taller than the terminal less one row (24 rows when the terminal gives none), because the cursor can't go back into lines scrolled away. Each of its rows is cut a cell short of the terminal's edge, so none wraps and its height is its line count. Short of rows, it gives way in this order; the title, what the apply does and the key line stay:
1. the blank row above the keys
2. the blank row under the title
3. the rows that say least, folded into one faint line that counts them by where they stand: `· 13 more · 4 applied · 9 queued`. A failed unit keeps its row longest, then the busy ones.

`short-*` draws the steps.

**Nothing else writes to the terminal.** A run is detached. Its Terragrunt and OpenTofu processes have no terminal, so nothing they do can write under the block, and the view only reads the run's record.

**Narrow, short or dumb terminals.** Below 52 columns or 10 rows, in the terminal's background, or where `TERM` is `dumb`, there's no block. Lines settle as they do in plain output, but in colour: the run's title and its line settle once, as the run starts, or as the block goes where the terminal loses its room first, and a question prints once with its keys and is answered below them.

**Signals.** Ctrl-C asks whether to detach or cancel (decision 19; see Questions). A hangup or a terminate signal detaches, never cancels. Every exit shows the cursor and leaves the terminal as it was.

## The working line

**Never a blank screen** (decision 85). A command a person watches shows something within the spinner's first frame, 80 ms, however long its work takes before its page is ready: its header, with what's known, and under it, after a blank row, a line saying what it's doing. Work done within that first frame draws nothing, so a quick command doesn't flash. The header and the line are a live block, redrawn in place at every spinner frame as the live region's block is (see The redraw). Once the work is done, the page settles in the block's place: its header whole, with the counts it couldn't know before, where there are any to know (`accounts` without the account guard keeps the repo alone, `accounts-unguarded-*`), then the rest. Nothing prints twice, and nothing of the working line stays in the scrollback. For `plan`, `apply` and `destroy`, the run's view takes the block over instead, once the run is made.

**The line** (`working-*`). The spinner at column 1, in the accent. The verb at column 3, in the normal ink: `checking`, `finding units`. Then each part of the work still under way, faint, after a faint ` · `, in the order they come; a part drops out as it lands, and with every part landed the line reads the verb alone. From a second on, the time the work has taken, faint, at the right edge, as a unit's time reads: `4s`, `1m 05s`. Short of room, a part's count gives way first (`logins for 7 accounts` becomes `logins`), then the parts from the end, counted: `⠋ checking · Terragrunt · units · and 2 more`. A verb too wide for the line is cut.

**Its words.** Plain everyday phrases, a part named for what's checked:

| Command | The header | The line |
|---|---|---|
| `accounts` | ` terrace ─ accounts`, the repo on the right | `⠋ checking · units · logins · write access`; once the units land, `logins for 7 accounts`, or without the account guard, where each row is an everyday profile's, `logins for 3 profiles` |
| `ls [path]` | ` terrace ─ ls`, the path, the repo on the right | `⠋ finding units` |
| `output <target>` | ` terrace ─ output acme-prod/production` | `⠋ checking · units · logins · the config`, then `⠋ reading outputs · 12 units` |
| `plan`, `apply`, `destroy` | the run's title with no code, ` terrace  plan acme-prod/production`: the run has its code once it's made | `⠋ checking · Terragrunt · units · logins · the config` |
| `cancel <code>` | ` terrace ─ cancel k7f2`, the run's verb and target on the right, as its close has it | `⠋ waiting while 2 units finish`, counting down, `waiting while 1 unit finishes`; with no unit known to be running, `waiting for the run to close` |

**Where it doesn't show.** Where no person watches, nothing of it is drawn, and the page prints once it's ready: under `--json`, where stdout isn't a terminal, where `TERM` is `dumb`, in home's plain output, and for `wait`, `hook` and the agent's `approve`, which draw nothing as they wait. Below 52 columns or 10 rows, or in the terminal's background, there's no block, as for the live region (see Narrow, short or dumb terminals); the line is drawn once the terminal has the room.

**Keys and signals.** The cursor is hidden while the block shows, and shown on every exit: the page settling, a refusal, an interrupt, Ctrl-Z and a panic alike. Ctrl-Z erases the block and shows the cursor before the process stops, and the block is drawn again once it's continued. A list reads no keys, so Ctrl-C stays an interrupt; it takes Ctrl-Z while it works, and hands it back once its page prints. While it works, the terminal echoes nothing typed at it and holds nothing for a line, so an Enter can't move the cursor under the block and leave a frame behind; Ctrl-C still interrupts, and Ctrl-\ ends the list as a terminate signal does, the terminal put back, so a list that hangs can be ended. The terminal is put back as the process stops for Ctrl-Z, and on every exit; it's left alone while the list is in the terminal's background, started there with `&` or continued there with `bg`, and set again within a spinner frame of the list's being back in the foreground. What was typed meanwhile reaches the shell once the page prints, as it would after any command. A hangup or a terminate signal ends a list's work as an interrupt does, the terminal put back. `plan`, `apply` and `destroy` read the keys from their start, as the run's view goes on to: Ctrl-C as the start checks stops it, no run made, and the command exits 130, as a hangup or a terminate signal then does, with no run yet to detach from.

**Credentials that ask.** Where the environment's credentials come from a `credential_process`, a program of the person's that may ask them something on the terminal, such as an MFA code, `accounts`, `output`, `plan`, `apply` and `destroy` ask for them before the block shows or the keys are read, and home before it opens, with the terminal as the person left it: the program's question and its answer are the person's own, above where the block then draws. Its answer stands for the command, credentials or a failure, so the program isn't run again with the terminal taken. They're asked first only where the command may use them, a tier of the repo naming no profile for a phase the command runs (for `accounts` and home, any phase but the delete sign-in), and only where it draws on a terminal, never under `--json`. Otherwise they're asked for as the work goes, as before.

**Faster accounts.** The cloud is asked a few questions at a time, four at once, clear of Identity Center's rate limit on credentials: each login once, then each account's write access, each in the order of the accounts, each failure kept with its account. A start's logins are asked the same way. The write-access check takes the identity the login check found, where it's the credentials' own.

## Progress

**A unit's status row** (decision 70). ` ⠋ api/database        applying  aws_db_instance.main: Still creating... [4m30s elapsed]     4m 50s`:
- the mark at column 1: the spinner while it plans or applies, `◆` planned with changes, `✓` applied, `✗` failed, `·` for the rest
- the name bold from column 3, in a column as wide as the longest name among the rows, but no wider than a third of the line, and never narrower than 16 cells
- its status in words, two columns after the name column:
  - `starting OpenTofu`, faint, until Terragrunt starts its first unit; from then, a unit not yet started reads `queued`. As a round's apply begins, each unit it applies reads `queued` again until it starts; a unit waiting for a later round has no row in it.
  - `planning`, `applying`
  - `planned · 1 to add, 2 to change`, the counts as OpenTofu words them, each in its kind's colour, kinds with none left out; `planned · changes its outputs` where only its outputs change
  - `waits for round 2 · needs data/stream applied first`, cyan, or `· reads data/stream's new outputs`
  - `applied`, green; `failed`, red bold, with `3 of 4 changes applied · aws_db_instance.main not replaced` where an apply failed part way
  - `not run · needs api/database`, `not run · cancelled before it started`, `not reached · its round never ran`, `may have applied`
- while it's busy, faint, two columns after: OpenTofu's latest line that says anything of its progress, such as its refresh, create and modify lines, with the id it names a resource by left off. The plan's own text, the lines that sum a plan or an apply up (`Plan:`, `No changes.`, `Apply complete!`, `Destroy complete!`), which its status says a moment later, and OpenTofu's hints never show there.
- its clock, faint, at the right edge: how long its step has run while it's busy, how long the step took once it settled, and none while it waits or where it never ran

Short of room, a live row's latest line gives way first, then the name, cut from its start (`…/api-gateway`). A row that settles is never cut: its name and status wrap under the status's column, its clock at the right of its first line.

**The spinner.** Braille `⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏`, 80 ms a frame, in the accent. Every spinner on screen shows the same frame. The frames draw `⠋`.

**Times.**
- A unit's clock, a round's time and a run's time read in whole seconds under a minute (`4s`), and `1m 22s` from a minute, the seconds in two digits (`1m 05s`) (decision 70). Other durations read `4.1s` under a minute, to a tenth.
- Countdowns read `code expires in 9m 40s` and `6h 49m left`. A run's view says when its plan expires as a clock time, `expires 15:02`, never a countdown, since it prints once into the scrollback (decision 70).
- Ages read in minutes under an hour, hours under a day, days under two weeks, then weeks: `40m ago`, `2h ago`, `3d ago`, `12d ago`, `5w ago`. A week to the day reads `1w ago`, as the frames draw it. A unit never applied reads `never`.
- Clock times are the local 24-hour clock: `14:02`.

## The summary

In a run's view, the summary is the round's plan in OpenTofu's own words (decision 70). `show` prints it as the run's view did (decision 72). terrace's own summary, `docs/design.md` §8, is the agent's compact and one-line texts (see Text outside the terminal).

**When it prints.** Once, at the round's question, into the scrollback, and never again (`question-*`, `question-click-*`). A round with nothing to change and nothing to ask prints none.

**Its title and line.** The run's title, where it hasn't settled yet (see The frame). Under it, faint, the round's line: `round 1 of 2 · eu-west-1 · planned 14:02 · expires 15:02`. The round shows only where there's more than one, and the region is the segment the units' names leave out (decision 32). Where the title has settled already, the round's line prints alone after a blank row, without the region its line said: `round 2 of 2 · planned 14:24 · expires 15:24`. Then a blank row.

**Each unit.** Each unit of the round, in the run's order, with its status row as it settled (see Progress). Under each with changes, from column 3, OpenTofu's own text of its plan, whole, as OpenTofu wrote it in the run's log, bounded by its own section markers: what it found changed outside OpenTofu, from `Note: Objects have changed outside of OpenTofu`; its actions, from the line after `OpenTofu will perform the following actions:`, or, where it met a problem part way, `OpenTofu planned the following actions, but then encountered a problem:`; or, where no resource changes, from `Changes to Outputs:`; each to the rule that ends it. Every line inside is kept as written, runs of blank lines closed up to one. The refresh lines, the legend of symbols, the saved plan and how to apply it lie outside them and are left out. A unit Terragrunt retried prints its last attempt's text alone. A unit that failed as it planned prints the failure's diagnostic with the round's risks, not its text; `show <code> <unit>` prints the text OpenTofu wrote before it failed (decision 74). A unit waiting for its round has no text here: its row says it waits, and its round prints it. A unit with changes whose text can't be read whole, none or none with its `Plan:` line, has one faint line under its row instead: `OpenTofu's plan text couldn't be read · terrace show k7f2 --log`. Its marks take OpenTofu's colours: `+` green, `~` yellow, `-` red, `-/+` red and green, `<=` cyan. A section's first line, a resource's heading and the `Plan:` line are bold, and `# forces replacement` is red. A blank row follows each. The text is left for the terminal to wrap, as OpenTofu's own output is.

**The rest.** The units with no changes, on one faint line wrapped under its first name: `– no changes  platform/vpc, platform/kms, …`. Each excluded unit: `◌` faint, its name, `excluded`, then its reason faint after ` · `, wrapping to column 5. Then a blank row.

**Risks.** Only where there are any: decision 22's flags, folded as decision 35 folds a destroy's, most serious first, one line each. The mark at column 1, then from column 3 what it says, its unit in brackets, and its detail after ` · `, wrapping under itself fact by fact with every character kept, each ` · `-parted fact whole where it fits a line and the ` · ` left off where it breaks (decision 74): `✖ replaces aws_db_instance.main (api/database) · engine_version 15.4 → 16.1 forces replacement · it holds data`. A red flag is red, an amber one yellow, a note plain. A unit waiting for the next round isn't flagged again, since its row says so, and what it changes is raised with the round that applies it; a unit outside the round's applies keeps its mocked and error flags. A unit that failed to plan has the tools' diagnostic here, verbatim, and not again under the close. A blank row follows them. The wording:
- `✖ replaces aws_db_instance.main`, then `engine_version 15.4 → 16.1 forces replacement · it holds data`
- `▲ destroys aws_lb_listener_rule.legacy_redirect`
- `▲ drift: aws_security_group.db changed outside terrace`, then `this apply puts it back`
- `· imports aws_s3_bucket.logs cleanly`
- `· moves aws_ssoadmin_permission_set.readonly to read_only`
- `· removes aws_s3_bucket.cloudtrail_2019 from state`, then `the bucket stays in AWS; OpenTofu stops managing it`. The cloud and the engine are named as the run has them.

**Nothing that says nothing** (decision 70). No totals, no zero counts, no `none` headings, no list of what's destroyed or replaced and no list of units: the plan's text says it.

**The agent's note.** After a blank row: `the agent's note` bold, two spaces, the time faint. Then the note, wrapped within the right edge, each line behind a faint `│` at column 1 with its text at column 3. A note attached before the plan prints with it; one attached later prints as a block of its own where it lands.

**The question.** After a blank row, the question and its keys (see Questions).

**Round 2.** A second round asks again in the same run, with a plan of that round alone (decision 28, `done-*`). It plans under round 1's line, `✓ round 1 applied · 39 changes · 13m 26s`, in a block of its own (`round2-plan-*`), then prints its line, `round 2 of 2 · planned 14:24 · expires 15:24`, its units and their plans, and its question: `Nothing is destroyed. Apply 2 changes to data/etl?`.

## Questions

**The question** (decision 70). One plain sentence, yellow bold at column 1, then three spaces and its keys on the same line where they fit, on the line under where they don't. The sentence says what's destroyed, then what's applied, and where:
- `Nothing is destroyed. Apply 2 changes to data/etl?`, or `3 destroyed. Apply 39 changes across 23 units?`, counting the destroys and the replacements, and counting the changes and units the round applies alone, a change for each resource, as OpenTofu's `Plan:` line counts a resource moved and changed, and as its apply's block, its round's line and its close do: a unit waiting for a later round, or planned against mock outputs, isn't counted
- `Nothing is destroyed. Apply the output changes to data/etl?` where only outputs change

Too long for its line, the sentence wraps at its parts, each kept whole where it fits a line: what's destroyed, what's applied, and where, so `across 3 units?` never splits (decision 74).
- a destroy: `Destroy 24 resources across 6 units?`
- with no plan to word it: `Apply k7f2 to acme-prod/production?`

The keys: each key bold in the accent, what it does faint, three spaces between. One keypress answers. Keys typed before the question is drawn are thrown away. There's no default, so Enter answers nothing (decision 38).
- `a approve`, or `a approve, then sign in` when the run needs the sign-in
- `r reject`
- Ctrl-C asks whether to detach or cancel

**What an answer leaves** (decision 70). The keys go. An approval settles the question's line with `approved 14:10` faint two spaces after it, then the sign-in where one's needed, then the apply's live block (`signin-done-*`). Where that doesn't fit, the answer goes on the line below. A rejection or an expiry settles no question: the close's line takes its place (`rejected-*`, `expired-*`). An approval given elsewhere (Claude Code's prompt, `terrace approve`, another `watch`) answers the question the same way.

**Detach or cancel** (decision 19, `ctrlc-*`). Ctrl-C in a run's view puts a question in the key line's place, in the live block: `Detach from k7f2, or cancel it?` bold; under it, faint and wrapping, `detach leaves it running; cancel lets the 4 running units finish, and starts no more`; then `d detach   c cancel   esc back`. As at the approval question, Enter answers nothing. Esc brings the key line back.
- `c` cancels (decision 39, `cancelled-*`). The question is answered `cancelled 14:17`. The running units finish what they started, no more start, and the run closes. Running units are never stopped mid-apply, since stopping OpenTofu there can leave a lock held and a resource half made.
- `d` detaches (decision 39, `detached-*`). The run goes on. The block's rows settle as they stand, then `k7f2 still running · detached 14:17`, faint. Then a blank row and next: `follow the apply`, then `terrace watch k7f2`.
- Detaching while the run waits, at the approval question or the sign-in, says what it waits for, as plain output does (decision 40, `detached-waiting-*`), since a waiting run isn't running. In the question's place: `k7f2 waits for your click and sign-in · expires 15:02 · detached 14:05`, faint, wrapping as whole groups. Then a blank row and next: `to see it in full, and approve it there`, then `terrace watch k7f2`.

**The sign-in** (decisions 21, 28 and 69, `signin-*`). After `a`, when the run needs the click and the sign-in, a live block under the answered question:
- `⠋` in the accent, then `waiting for your sign-in` yellow bold, and `code expires in 9m 40s` faint at the right edge, counting down each second
- at column 3, in the normal ink, wrapping: `This apply replaces and destroys, so it needs the delete sign-in too: acme-prod-delete, with your MFA. Open the link and check, or enter, the code:`
- the link at column 3, cyan, alone on its line: with the code in it where it fits (`https://device.sso.eu-west-1.amazonaws.com/?user_code=QRVM-XKTB`), and the base link where it doesn't, so it's never cut
- the code at column 3, cyan, alone on its line
- under the code, faint: `enter only a code shown here, never one from chat` (decision 36), on every sign-in; the `signin-*` frames show it
- a blank row, then `r reject   ctrl-c detach`

**Once signed in** (`signin-done-*`), the block erases and one line settles in its place: `✓` green, then `signed in 14:11 · acme-prod-delete`. The apply follows.

**When the code expires unused** (decision 39, `signin-expired-*`), the click holds until the plan expires, and the run doesn't end. The block stays: `?` yellow bold in the spinner's place, `waiting for your sign-in` yellow bold, and `code expired 14:20` faint at the right edge; then, wrapping at column 3, `The code expired before anyone used it. Your click holds until the plan expires at 15:02.`; then `s sign in again   r reject   ctrl-c detach`. `s` starts a new sign-in, with a new link and code.

**Where the sign-in shows** (decision 36). Only in terrace's own views in the person's terminal: the run's view, `watch`, and `approve` run by the person. The link and code are never in anything returned to the agent, `--json` included, so the agent can't swap in a device sign-in of its own. What the agent is told instead says the run waits for the delete sign-in "in the user's terminal" (decision 39; see `approve` under Per command).

The sign-in is AWS Identity Center's device sign-in. Another cloud's adapter gives its own link and code to the same lines.

## Failure

**The failed unit** (`failure-*`). Its row: `✗` red bold, its name bold, then `failed` red bold, with `3 of 4 changes applied · aws_db_instance.main not replaced` where an apply failed part way, and its time.

**What can't run.** A unit that needs the failed one reads `not run · needs api/database`. Units that don't need it go on as they apply. A failed round 1 doesn't reach round 2: `not reached · its round never ran`.

**The close after a failure.** `✗ failed 14:22 · api/database · 11m 04s`, red bold, naming the units that failed. Then, after a blank row, each failed unit's diagnostic: OpenTofu's, verbatim, from column 3. Every character is kept. It wraps at a space where it can, and mid-word where it can't. The tool's `╷ │ ╵` are its own text. Then next. The close says only what the tools reported.

## Next

**Next steps.** After a run's close, each command its end gives, cyan, at column 3, alone on its line: `terrace show k7f2` after a run done; `terrace show k7f2 --log`, then `terrace apply acme-prod/production` after a failure. A command is never cut, never wrapped and never boxed, so a triple-click copies it clean. Commands carry the run's own target and flags.

Where the run goes on, after a detach, a detach while it waits, or a click-only approval from `approve`, a blank row and `next`, bold, at column 1. Then a lead line at column 3 in the normal ink, wrapping, and its command at column 5, cyan, alone on its line:
- after a detach: `follow the apply`, then `terrace watch k7f2` (`detached-*`)
- after a detach while the run waits: `to see it in full, and approve it there`, then `terrace watch k7f2` (`detached-waiting-*`)

## The close

**A round's end.** Its rows settle as they stand, then `✓ round 1 applied · 39 changes · 13m 26s`, the mark green, the round's time last. The question before it counted the same changes: those of the units the round applies, and no others (decision 70).

**A run's end** (`done-*`, `one-round-*`). After a blank row, one line: `✓ applied 14:26 · 41 changes · 15m 02s`, or `✓ destroyed …` for a destroy; with nothing to change, `✓ applied 14:46 · no changes · 1m 47s`, never a zero count, and where only outputs changed, `✓ applied 14:46 · output changes · 1m 47s`, as a plan's close and a round's line say it (decision 74); then next. The close says only what the tools reported. Too long for the line, it wraps as whole facts. Where a unit's apply failed, the tools' diagnostic follows it; a plan's failure has its diagnostic with its round's risks alone.

**The other endings.** Each is one line, then next.
- **A plan with no changes** (`plan-none-*`) prints no plan and asks nothing. Its rows settle, the units with no changes on one line, then `✓ planned 14:46 · no changes · 1m 47s`. There's no next.
- **A plan with changes** ends on its plan and the offer (decision 34, `plan-offer-*`): its question, with `a apply   q done`, or `a apply, then sign in   q done` where the plan deletes or replaces. `q` leaves the offer standing, and says so in the question's place: `k7f2's offer to apply its plan stands · expires 15:02`, then next: `to see it in full, and apply it there`, then `terrace watch k7f2`.
- **The offer withdrawn** (`plan-withdrawn-*`): `◷ expired 15:02 · nothing applied · 1h 02m`, the mark faint, then `terrace plan acme-prod/production`.
- **A run that expired unapproved** (`expired-*`): `◷ expired 12:21 · nothing applied · 1h 01m`, then `terrace apply acme-shared/shared`.
- **A run rejected** (decision 37, `rejected-*`): `■ rejected 14:10 by you · nothing applied · 10m 00s`, the mark yellow, then `terrace apply acme-prod/production`.
- **A run cancelled** (`cancelled-*`; `cancel-*` from `terrace cancel`): the apply's rows settle as they stand, a unit never started reading `not run · cancelled before it started`; then `■ cancelled 14:17 by you · 24 changes applied · 9m 52s`, then `terrace show k7f2` and `terrace apply acme-prod/production`.

## The full-screen views

**What they share.** Home uses the terminal's alternate screen, fills it, and leaves the terminal as it was on exit. The library that draws it is the implementer's call. It draws from the same elements as the flow (marks, counts, change items), so a unit reads the same in both.
- **The key line** is the last row: keys bold in the accent, what each does faint, three spaces between. Short of room, the hints each view names go first, in its order, then hints from the right. The last, `q quit`, always stays.
- **The cursor's row** has `▌` in the accent and a band behind it, with the name bold.
- **What's out of view** is said: `▼ 3 more`, `▼ 15 more below`.
- **Short of rows**, a view gives way in its stated order, then its list scrolls.

**Home (`terrace`; `home-*`).** Top to bottom:
1. The header: ` terrace ─ ~/infra`, with `3 accounts · 63 units` on the right.
2. From row 2, the runs going or waiting, a row each: the run's mark; its code bold at column 3; its verb and target from column 9; its state, lined up after the longest verb and target (`waits for your click and sign-in` yellow, then ` · ` and its flags counted by level, `✖1 ▲3`; or `agent · 4 of 6 planned` faint); and at the right edge, faint, `expires in 52m` or the time it's run. Below 90 columns, the state goes under the target. With no run going or waiting, this block is left out, and the columns start on row 2 (`home-idle-*`).
3. A blank row, then the columns.
4. Recent runs, where there's room.
5. The logins, then a blank row and the key line.

**The columns** are Miller columns over the folders, each parted from the one before by a faint `│` two columns to its left:
- From 160 columns, four: the accounts, the open account's folders, the open folder's units, and the unit under the cursor.
- From 100, three: the folders, the units, and the unit under the cursor.
- From 70, two: the folders and the units, with the unit under the cursor below them.
- Below 70, one: the units, titled by a breadcrumb, `acme-prod/production › api · eu-west-1`, the `›` faint. The unit under the cursor goes below.

Each column has a title, bold, and its rollup under it, faint, with its marks in their colours: `40 units · ? k7f2`, `8 units · ▲1 drift`. Rows of a column:
- an account: its name, its state mark (`?` yellow bold, `⠋` accent, `✗` red), and `›` on the open one
- a folder: its name (bold when open), `8 units` faint, its drift count `▲1` yellow, and `›` in the accent, bold, on the open one. A folder whose only child is a folder shows as one row: `api · eu-west-1`.
- a unit, under faint headings `unit`, `tier`, `applied`: its name, its tier faint, its last apply faint, and `▲` in yellow for drift

A column is as wide as its rows need, at least its least (27 for accounts, 25 for folders, 35 for units), and at most its share of the room, as its least is of the columns' together; room a column doesn't need goes to those that need more. Beside the columns, the unit under the cursor keeps 32 cells at least, what three columns leave it at 100. A name wider than its column is cut with `…` (decision 76): a unit's from its start (`…res-database`), so its end shows, and an account's or a folder's at its end (`shared-pla…`).

**The unit under the cursor.** Its name bold and its folder faint as a title (on two rows in a column, on one line below the columns). Then lines with faint labels in an 11-cell column:
- `tier`: `production`, then `apply and destroy need you` faint, or each verb's own level where they differ, `apply needs you, destroy never runs here`
- `applied`: `3d ago by n4p8 ✓`, the run that last applied it and how that run ended
- `drift`: `▲ aws_security_group.db`, then `found by k7f2 at 14:02` faint
- `in k7f2`: the unit's counts in a run that holds it, and `waits for you` yellow; then its changes, as change items, where rows allow
- `needs` and `needed by`: units, parted by faint commas

A line's second part joins it where there's room, goes under it, wrapped under itself, where there are rows for it whole, and goes where there are neither (decision 76).

**While it finds the units** (`home-finding-*`, decision 76), home shows the units the last discovery in its checkout found, as it kept them in terrace's state folder, until a fresh discovery replaces them; a worktree on another branch keeps its own. The header's right side reads `⠋ finding units`, or `⠋` alone short of room, the spinner in the accent, turning at 80 ms a frame (decision 85, amending 76's turning with the clock), and the words faint. While a spinner shows, home is drawn again at every spinner frame; once none does, it's drawn as keys come and once a second. A first home, with nothing kept, shows the spinner over empty columns. Terragrunt's discovery returns its units whole, never as it goes, so home counts nothing "so far": the frames' `41 so far`, `25 units so far` and `data 3 units ⠋` are held as disagreements. A run never takes its units from what home kept (spec 2.6.7). One discovery serves the units and the logins; each minute home asks the clouds about the logins again, with no discovery for it.

**Recent runs** (decision 29). Where rows are spare under the columns (and under the unit under the cursor, where it sits below them), home shows recent runs: a blank row, `recent runs` bold, then the rows `terrace runs` prints, newest first, in the form `runs` takes at that width (the one-line form at 108 and 173, the two-line form at 73, `home-idle-*`). The list reaches past today, so its rows aren't empty the morning after, while `terrace runs` keeps to today (decision 39). Runs from before today follow today's: their start reads as an age (`3d ago`) and their state leaves out its clock time (`done · 3 units affected`), as `home-173x53` draws them. Runs going or waiting are in the block at the top and aren't repeated. The list is cut to the room it has, its last row saying `▼ 4 more`. It's left out where there's less room than a blank row, the title and two runs (decision 31). The columns take the rows their longest list in the whole tree needs, or the rows the unit under the cursor takes beside them with up to four of its changes, whichever is more, so recent runs don't move as the cursor does. Where they show, the column rules stop at the columns' foot.

**The logins.** An account in a tier where a human approves, whose everyday credentials can delete, carries `▲` yellow after its name here, as `accounts` explains (decisions 30 and 39). `✓ acme-prod   ✓ acme-staging   ✗ acme-shared signed out; to sign in:`, `signed out; to sign in:` faint. Then the account's login command at column 3, cyan, alone on its line: `aws sso login --profile acme-shared`. Short of room the line reads `✓ 2 signed in   ✗ acme-shared signed out:`: `▲` after the count where an account signed in can delete, and after each account named where its own login can. With every account signed in, the line lists them and the command line goes (`home-signed-*`). Without the account guard, a login the estate's own config chooses is left out, as `accounts` leaves it out; where it's the only one, the line reads `· accounts unknown: add an account_guard to terrace.hcl`, faint (decision 83). Until the logins first answer, the row reads `⠋ checking logins`, the spinner in the accent and the words faint (decision 85, `home-checking-*`); once they have, it reads as above, and a first answer that fails leaves the row blank until the next.

**Home's keys.** `↑↓ move   ←→ out, in   ⏎ open   / find   s show   w watch   p plan   a apply   q quit`. `q`, Esc and Ctrl-C leave home at once (decision 75). `s` leaves home and prints `show` for the run under the cursor (decision 72): the first run holding a unit under it, or for a unit, the run that last applied it. `w` watches the first run going or waiting that holds it. `p` and `a` plan or apply the unit, folder or account under the cursor. Short of room, `p`, `a`, `w`, `s` and `←→` go first, in that order.

`s`, `w`, `p` and `a` act only on a row the person can see (decision 76, after decision 38): never where the cursor's row isn't drawn, as on a terminal too short for it; never in a burst, as a paste's keys come; and never from a key read before the frame that showed what it would act on was on the screen, its write returned, whether typed ahead of home's first frame, before the frame after a move, or before the frame after the cursor jumped to the first unit a discovery found. They act on what that frame showed: the row, and the run `s` would show and `w` would watch there, never on what the world says once the key is taken; where a frame since shows the row otherwise, a key read before it acts on nothing. Every key, whatever it is, read before the frame that took the screen was on it is thrown away: as home opens, as it comes back after Ctrl-Z, in the foreground or once brought there after `bg`, and as the terminal is resized; so is one read while the screen is the shell's.

**Home short of rows.** It gives way in this order (`home-138x15`): the blank row above the keys, the blank row above the logins, the column titles to one row each (a rollup only where it fits whole), the column headings. Then the lists scroll.

**Search (`/`; `search-*`).** `/` turns the columns into a tree of the units whose `folder/unit` matches the search, as a fuzzy match. The letters that match are bold in the accent. Rows:
- an account: its name bold, its tier faint, and its rollup: `40 units · 4 match · ▲1 · ? k7f2`, or `no match` faint
- a folder with a match: `├─ api · eu-west-1`, then `8 units · ▲1`
- a matching unit: `│  ├─ database`, then its tier, its last apply, the run that applied it, `▲ drift` yellow, and `? k7f2 +1 ~2 ±1` for a run that holds it
- `└─ 7 more` for a folder's other units, and `└─ 4 more folders` for an account's other folders

The guides are faint. From 100 columns the tree shows tier, applied, by and flags. From 70, applied and flags. Below 70, flags alone, and the rollup leaves out the unit count. From 160, the tree keeps the form it has at 108 columns, and the unit under the cursor shows beside it. Under the tree, the search: `/` bold in the accent, the text bold, the cursor a reversed cell, and on the right `7 of 63 units match · esc clears` (`esc` bold in the accent), or `7 match · esc clears`. A search wider than its line is cut from its start, so its end and the cursor stay in sight. Short of rows, search gives way in this order, each only as far as the tree needs to keep 10 rows: the blank row above the keys, the blank row above the logins, the headings, the blank row above the search. Past that, the tree scrolls with `▼ 15 more below`.

**The search's keys** (decision 76). In the search, letters type into it, `q`, `s`, `w`, `p` and `a` among them. Its key line names only the keys that work there: `↑↓ move   ⏎ open   esc back   ctrl-c quit`. `⏎` or `→` opens the unit under the cursor in the columns; Esc clears the search and goes back to the columns; Ctrl-C leaves home. The `search-*` frames, which offer home's keys, are held as disagreements for that line.

**`show` has no full-screen view** (decision 72). It prints a run as its view settled it, into the flow; see Per command.

## The lists

**Runs (`runs-*`).** Today's runs, newest first. A row each: the run's mark; its code bold at column 3; its verb at 9; its target at 17; its state, lined up after the longest target (yellow when waiting, red when failed, faint when expired or cancelled); the time it started, faint; who started it, faint (`agent`, `you`); and its changes, coloured by kind. It takes the first form that fits:
1. All on one line (`runs-138`).
2. All but the changes on one line (`runs-108`).
3. From 70 columns, two lines: the mark, code, verb and target, with the start time at the right edge; then `state · who · changes` under the target (`runs-73`).
4. Below 70, three lines: the mark, code and verb, with the start time at the right edge; the target at column 3; then `state · who · changes` at column 3 (`runs-52`).

A blank row, then `7 runs today`, faint. With none today (`runs-empty-*`): `no runs today`, faint, then at column 3 `last run k7f2 · apply acme-prod/production · ✓ done 19h ago`, the code bold and `last run` faint, wrapping as whole groups.

**Accounts (`accounts-*`).** A row per account: `✓` green or `✗` red; the account bold at column 3; its id faint; `signed in · 6h 49m left` in the normal ink, or `signed out · expired 13:02` red; then its environment and, faint, `40 units`, where they fit. Under a signed-out account: `to sign in:` faint at column 3, then its login command at column 5, cyan, alone on its line. Below 70 columns, the id goes to the right edge of the account's row, and `state · environment · units` goes under it at column 3.

**Without the account guard** (decision 83). terrace names accounts only through the guard. Where an estate has none and the environment names no credentials, its own config chooses them, and terrace has no account to show (`accounts-unguarded-*`). The header's right side reads `~/infra`, with no count, and in place of the rows: `terrace doesn't know this estate's accounts yet` behind a cyan `·`, then, faint at column 3 and wrapping at its spaces, `name them with an account_guard block in terrace.hcl, and this lists each account, its login and its delete sign-in:`, then on a line of its own `see docs/config.md at github.com/leeovery/terrace`. Where the environment names a profile or keys, or the tiers name profiles, each keeps its row, named by its profile (`accounts-unguarded-profile-*`), and under the rows, after a blank row, the same faint pointer: `name the estate's accounts with an account_guard block in terrace.hcl`, then the same line to `docs/config.md`. Each wraps at its spaces, so the repo's address stays whole for terminals that find links in it. A delete sign-in a tier names still shows where no row shows it, as under an account, its set-up lines and all, each once: after a blank row under the message (`accounts-unguarded-delete-*`); or beside rows, after a blank row under them, below `accounts terrace doesn't know` behind a cyan `·`, the words in the normal ink, so they don't read as the last row's own, and before the pointer (`accounts-unguarded-mixed-*`). `--json` lists the accounts as it did.

**The delete sign-in and write access** (decision 30, `accounts-delete-*`). Under each account, at column 3, a row for its delete sign-in: `delete sign-in` faint, `acme-prod-delete`, then `set up` faint, or `not set up` yellow. Under one not set up, what sets it up, faint at column 3, then the profile's lines at column 5, cyan, a line each. Where the AWS config has no such profile: `to set it up, add to ~/.aws/config:`, then `[profile acme-shared-delete]`, `sso_session = acme`, `sso_account_id = 777788889999`, `sso_role_name = DeleteAccess`. Where it has the profile, but not as an Identity Center sign-in of its own, adding it again wouldn't help, so the lead reads `to set it up, make [profile acme-shared-delete] in ~/.aws/config read:`, and the lines below it leave out `[profile …]`. Where the profile assumes a role, on top of a sign-in or chained from another profile's, `it assumes a role, which a delete sign-in can't` comes first, and the lead ends `read, with no role_arn or source_profile:`. Each wraps at its spaces. It's read from the AWS config and never starts a sign-in. The write-access check covers every account in a tier where a human approves, not only production, since that's where the gate holds (decision 39, widening 30). Above the accounts, for each such account whose everyday credentials can delete, a `▲` yellow line: `acme-prod: your everyday credentials can delete here, so the agent could delete without your sign-in`, then, faint, the fix, naming the account's tier: `give them read-only and an apply role that can't delete in production`. terrace checks by asking AWS whether the everyday role is allowed a few delete actions: read-only, at most once a day, the answer kept until then. Where it isn't allowed to ask, the line reads `acme-shared: can't check whether your everyday credentials can delete`, faint, behind a cyan `·`. The warning informs and never blocks a run.

## Text outside the terminal

**The compact summary** (`chat-*`). What the agent pastes into chat unchanged (decision 22), as plain text (decision 28): a line per item, no colour, no width of its own, since the chat wraps it. Its lines:
1. `terrace k7f2 · apply acme-prod/production · tier production`
2. `planned 14:02 · expires 15:02 · needs your click and sign-in`, with clock times only, since it's read later
3. a blank line, then a line per flag: its mark, what it says, its unit in brackets, and its detail after a colon or a semicolon (`✖ replaces aws_db_instance.main (api/database): engine_version 15.4 → 16.1 forces replacement; it holds data`)
4. a blank line, then the totals parted by ` · ` (`+17 add · ~20 change · ±1 replace · -2 destroy · ←1 import`), then `24 units change, 16 unchanged`
5. a blank line, then `to see it in full, and approve it there:`, then `terrace watch k7f2` alone

The agent's read follows it in chat, labelled as its own (`My read, as the agent:`). Those are the agent's words, not terrace's. The `chat-*` frames picture it in Claude Code at four widths. Claude Code draws them, so they aren't golden frames of terrace's output.

**The one-line summary** (`prompt-*`). What the hook gives Claude Code as the reason inside the permission prompt for `terrace approve` (decision 20). One plain line: `terrace k7f2: apply acme-prod/production (tier production) · +17 ~20 ±1 -2 ←1 · ✖ replaces aws_db_instance.main, which holds data · ▲ 2 destroys, 1 drift · then the delete sign-in`. It holds the code, verb, target and tier, the counts, each red flag by name, the amber flags counted by kind, and what the approval leads to. Claude Code draws the prompt around it; the `prompt-*` frames show it as near as known.

## Colour

**The model.** One accent of terrace's own over the terminal's own colours, in every view (decision 26). terrace never paints a background, apart from the cursor's band.
- **Statuses** use the terminal's green, yellow and red, so the user's theme decides how they look on its own background.
- **Cyan** is for notes, imports, moves, removals, and the commands, links and codes to copy.
- **Names are bold.** Metadata is faint (SGR 2): times, counts, reasons, ages, ids. Rules, borders, guides and separators are faint too. A line that says what happened is in the normal ink.
- **The search cursor** is a reversed cell.

**The accent** (decision 27) is blue: `#62A3FB` on a dark background, `#296BBD` on a light one. It's in 24-bit where `COLORTERM` is `truecolor` or `24bit`, as xterm-256 colours 75 and 25 where `TERM` says 256, and as the terminal's blue otherwise. It marks `terrace` in the header, spinners, the bar's done part, `◆`, keys, the cursor's `▌`, the open folder's `›`, and the letters a search matches. It never carries a meaning alone: every state has its mark.

**Dark or light.** Before it draws, terrace asks the terminal its background (OSC 11), followed by a device-attributes query (DA1) that every terminal answers, with the terminal in raw mode for up to 150 ms. Answers that come late are read and dropped. With no answer it reads `COLORFGBG`, and with neither it takes the dark shade. It never asks when output isn't a terminal or the process is in the background.

**The band.** The cursor's band is the accent mixed into the terminal's background, 22% accent (`#394C69` on Nordfox, `#C9D4E3` on Dayfox). It's drawn only where the terminal answered OSC 11 and has 256 colours or more; at 256 it's the nearest 256-colour. Otherwise there's no band, and `▌` marks the row alone.

**`NO_COLOR`** removes colour, bold, faint and reversed cells, and the marks carry the meaning. The live region and the full-screen views still move the cursor. `FORCE_COLOR` turns colour on where output isn't a terminal, still with no live region.

**The frames** draw on Nordfox, Lee's Ghostty theme, and on Dayfox for its light sibling. Each of the four accent values clears 4.5 : 1 on the common backgrounds of its kind (decision 27).

## Width

**The forms.**

| Width | Views in the flow | Full-screen views |
|---|---|---|
| 120 and up | drawn at 120 | home: four columns from 160; search: the unit under the cursor beside the tree from 160 |
| 90 to 119 | the full form | home: three columns from 100; search: tier, applied, by and flags from 100 |
| 70 to 89 | a run's view as in full | home: two columns, the unit under the cursor below; search: applied and flags |
| 52 to 69 | a run's view as in full, its rows' detail giving way as under Progress; the accounts' and runs' rows take more lines | home: one column, titled by a breadcrumb; search: flags alone |
| below 52 | drawn at 52, with no live region | drawn as at 52 |

**What wraps.** Flag details and a run's risks, the agent's note, the sign-in's words, meta lines and the close (as whole ` · `-parted groups), a settled unit row's name and status (under its status's column), the line of units with no changes once it settles (under its first name), and the tools' own output (every character kept). A run's plan text is OpenTofu's, printed whole into the scrollback, and left for the terminal to wrap, as OpenTofu's own output is (decision 70).

**What's cut.** Every row of a run's live block, a cell short of the terminal's edge. Of what a run settles into the scrollback, its title alone, its target cut from the start; every other settled line wraps, each fact whole where it fits a line, a word wider than the line broken as a value is (decision 70). A running unit's latest line, from the end. The live line of a run's units with no changes, at the edge. Change items, as under Rows. Titles that don't fit. A name is cut only where its row has no room left, with `…`; a path is cut from the start, keeping its last folders (`…/web/cdn`).

**What's never cut or wrapped.** Commands, links and codes, each alone on its line. A link too wide for the line gives way to its base form.

**Text shown verbatim** (the tools' output, the agent's note, values and names) can't move the cursor: a tab goes to the next 8-column stop, a carriage return before a line break is dropped, an escape sequence is removed, and any other control character shows as its Unicode picture (`␛`, `␍`). This is for display only; the log keeps the bytes.

## Per command

Every command in `docs/design.md` §4.7, and the frames that draw it.

| Command | How it draws | Frames | `--json` |
|---|---|---|---|
| `terrace` | full screen: home, and search behind `/` | `home-*`, `home-idle-*`, `home-finding-*`, `home-checking-*`, `home-signed-*`, `search-*` | — |
| `plan <target>` | in the flow: its start's checks, then the run live, then its plan and the offer, or the close | `working-plan-*` as its start checks; `plan-*` for its live block; `plan-offer-*`, `plan-none-*`, `plan-withdrawn-*` | starts the run, returns its code |
| `apply <target>` | in the flow: its start's checks, plan live, the round's plan, question, sign-in, apply live, rounds, close | `working-plan-*`, `plan-*`, `question-*`, `question-click-*`, `signin-*`, `signin-done-*`, `signin-expired-*`, `apply-*`, `round2-plan-*`, `done-*`, `one-round-*`, `failure-*`, `expired-*`, `rejected-*`, `ctrlc-*`, `cancelled-*`, `detached-*`, `detached-waiting-*`, `short-*`, `run-*`; with no approval, `apply-free-*` | starts the run, returns its code; the run waits for approval |
| `destroy <target>` | in the flow, as apply | `destroy-*`, then as apply | as apply |
| `output <target>` | a list, its working line as it reads | `working-output-*`, `output-*` | the outputs |
| `watch [code]` | in the flow: the run as `apply` draws it; with none going, it waits | as apply, `watch-join-*`, and `idle-*` | — |
| `wait <code>` | the agent's; draws nothing | — | blocks until the run ends or needs approval |
| `show <code> [unit \| address] [--log]` | prints the run as its view settled it, a unit's plans, one resource's block, or the log | `show-*` in `internal/flow/testdata/show` | the run, one unit's changes, or one resource in full |
| `runs` | a list | `runs-*`, `runs-empty-*` | the same runs |
| `note <code> "…"` | the agent's; one line | `note-*` | — |
| `approve <code>` | a question, in the flow | `approve-*`; to the agent, `approved-click-*`, `approved-signin-*` | blocked |
| `cancel <code>` | its working line as it waits, then the run's close | `working-cancel-*`, `cancel-*` | the same |
| `accounts` | a list, its working line as it checks | `working-accounts-*`, `accounts-*`, `accounts-delete-*`, `accounts-unguarded-*`, `accounts-unguarded-profile-*`, `accounts-unguarded-delete-*`, `accounts-unguarded-mixed-*` | the same accounts |
| `ls [path]` | a list, its working line as it finds the units | `working-ls-*`, `ls-*` | the same units |

**`terrace`.** Home, full screen (see The full-screen views). `⏎` and `→` open, `←` goes out, `/` searches. `s` leaves home and prints `show` for the run that holds what's under the cursor (decision 72), `w` follows it, and `p` and `a` start a plan or an apply of what's under the cursor, which then draws in the flow.

**`plan <target>`.** The title and its line, `tier production · eu-west-1 · started 14:00`, and the live block as `plan-*` draws it. When planning ends with changes, the plan prints (see The summary). In a terminal it then offers to apply its own saved plan (decision 34): its question, such as `3 destroyed. Apply 39 changes across 23 units?`, with `a apply` and `q done`, no default. The approval is the tier's, as for `apply`: pressing `a` is the click, and a plan that deletes or replaces goes on to the sign-in, its key reading `a apply, then sign in`. It applies the plan files the plan came from, with no second plan. The offer lasts until the plan expires; after that it's withdrawn, and next says to plan again. A plan with no changes asks nothing, prints no plan, and closes with `✓ planned 14:46 · no changes · 1m 47s`. A plan started with `--json` never asks; `watch` on it shows the offer, since the person watching is who'd approve it. The closes are under The close (`plan-offer-*`, `plan-none-*`, `plan-withdrawn-*`).

**`apply <target>`** in a tier that needs a human: the plan as above, then its question, the sign-in where the plan deletes or replaces, then the apply's live block, as `apply-*` draws it. Rounds after the first plan and ask again in the same flow (`done-*`). The close follows: `done-*` or `failure-*`. In a tier that allows it, there's no plan phase and no question: Terragrunt plans as it applies (`docs/design.md` §7), and the block shows the apply from the start (`apply-free-*`), its rows settling with the close.

**`destroy <target>`.** As apply, with the verb `destroy`, and its risks' amber destroys folded into one line (decision 35, `destroy-*`). Any destroy in a human tier needs the click and the sign-in (decision 20). The question reads `Destroy 24 resources across 6 units?`.

**`output <target>`** (`output-*`). A list that prints and exits, its header naming the target with the region on the right: a unit at a time, its name bold, then each output's name in the normal ink at column 3 and its value faint, lined up after the longest name and wrapping under itself after a `.`, `:` or `/`. Below 70 columns the value goes under its name at column 5. A masked value reads `(sensitive)`, yellow.

**`watch [code]`.** Follows a run as its starter's terminal draws it, from its header on, with every line settled so far. With no code (decision 33), it follows the run waiting for approval, else the newest running; when that run ends, or with none going, it waits for the next run in the repo, until Ctrl-C: `⠋ waiting for the next run in ~/infra`, the waiting time faint at the right edge, then `last run k7f2 · apply acme-prod/production · ✓ done 14:26` at column 3, and the key line `ctrl-c stop` (`idle-*`). Its keys answer the run's questions as `apply`'s do. Joining a run mid-apply (`watch-join-*`), it prints every line settled so far, under the run's title (see The frame), then the live block.

**`wait <code>`.** The agent's. With `--json` it returns the run's state and summary when the run ends or needs approval. It draws nothing.

**`show <code>`** (`show-*`, decision 72). Prints the run as its view settled it, and exits: the title and its line, each round's plan in OpenTofu's words with its risks and its outcome, the apply's rows, and the close, the same lines `watch` prints of it with no live block. The only difference between a terminal and plain output is colour. A run still going prints what has settled and its live rows as they stand, then `k7f2 still running` and next: `follow the plan` with `terrace watch k7f2` while its round plans, `follow the apply` once its question is approved and its sign-in done. One waiting on a person ends on what it waits for, as watch's plain output does. `show <code> <unit>` prints the unit's row and OpenTofu's text of its plan for each round that planned it, under `round 1 of 2` where the run has more than one; a unit that failed as it planned prints, under its failed row, the text OpenTofu wrote before it failed, then the tools' diagnostic; a unit with no changes, or one left out, prints as its round's plan draws it, on the line of units with no changes or its excluded row. `show <code> <address>` prints the unit's row in the round the address was found in, and each block of that plan's text headed `  # <address> …`: from the heading to the next resource's heading, or to a line OpenTofu writes at the section's margin, a letter at column 0, such as the Plan line. A deposed object's and a drift's blocks are the address's too, and a move's is its destination's, never its source's. Where no heading names it, the unit's whole text prints, under one faint line, `no block of its own for <address> · its unit's whole plan`. `show <code> --log` prints the tools' own output, verbatim.

**`runs`** and **`accounts`.** As under The lists.

**`note <code> "…"`** (`note-*`). The agent's. It prints one line saying the note is attached: `✓ note attached to k7f2 at 14:04 · it shows in watch and at approval`, the second part faint, wrapping as a whole. The note shows in `watch` and at approval, labelled as the agent's.

**`approve <code>`** (`approve-*`). Run by a person in a terminal, it prints the round's plan under the run's title and asks the question, then follows to the sign-in where one is needed. After a click-only approval it ends on next: `follow the apply`, then `terrace watch u3k9`. Run by the agent, it's refused unless Claude Code's prompt passed it (decision 20). After a Yes on that prompt, it returns to the agent `approved; u3k9 is applying: terrace watch u3k9` for a click-only run (`approved-click-*`), and `approved; waiting for the delete sign-in in the user's terminal: terrace watch k7f2` for a run that needs the sign-in (`approved-signin-*`), never the link or code (decision 36). It names the person as "the user", the agent's own word for them, since terrace knows no names (decision 39). The `approved-*` frames picture the agent's Bash call in Claude Code, which draws it, so they aren't golden frames.

**`cancel <code>`** (`cancel-*`). Its header reads `cancel k7f2`, with the run's verb and target on the right. It waits while the running units finish what they started (decision 39), its header shown at once and its working line counting them (`working-cancel-*`, decision 85), then prints the run's close as its view settles it: the apply's rows as they stand, then the line with `■`, as under The close.

**`ls [path]`** (`ls-*`). A list that prints and exits, `~/infra · 63 units` on the header's right: the folder tree under the path, as search draws it with no query, every folder open. Under faint headings `target`, `tier` and `applied`: each account bold with its tier and rollup; each folder with its count and drift; each unit with its tier, its last apply and the run that applied it, faint, then `▲ drift`, a run that holds it (`? k7f2 +1 ~2 ±1`, `⠋ planning in m3q9`) and `◌ excluded`. It takes search's forms at each width.

**The flags** `--with-deps`, `--local` and `--affected` aren't named in a run's view since decision 70; `runs` and `--json` name them. With `--with-deps`, a unit outside the target is named from the folder the run's units share, as every unit then is: `platform/vpc` in a run of `acme-staging/staging/api`.

## The output seam

**Three parts.** The engine and the drawing meet at:
1. **A run's events,** which the engine writes to the run record (`docs/design.md` §4.5). Every view of a run reads them, so `terrace apply` in one pane and `terrace watch` in another draw the same.
2. **Queries** for the full-screen views and the lists: the folder tree with units, tiers, last applies and drift; runs; accounts and their sign-ins; a run's summary; a unit's changes; one resource in full; a run's log.
3. **Answers** back to the run: approve, reject, cancel.

**Facts, not sentences.** Events carry facts as fields: counts, addresses, units, times, kinds and levels. The renderer owns every word. That's how the terminal, plain output, the compact summary and the one-line summary say the same thing.

**The events.**

| Event | What it carries |
|---|---|
| `RunStarted` | the code, verb and target; the flags; who started it and when; the tier, strictest across the units, and what each verb needs there; the units in run order, named as views show them, with the region named once; how many units it plans or applies |
| `UnitStarted` | the unit, plan or apply, the round, the time |
| `UnitOutput` | the unit, one line of the tools' own output verbatim, the time |
| `UnitPlanned` | the unit; its changes (kind, address, the attributes that change); its counts; its time; whether it was planned against mock outputs, and from which unit |
| `UnitApplied` | the unit, the changes it applied, its time |
| `UnitFailed` | the unit; how many changes applied of how many; which didn't, and what stands; the diagnostic lines verbatim; its time |
| `UnitSkipped` | the unit, and the failed unit it needs |
| `UnitExcluded` | the unit, and why |
| `Progress` | done of total and its verb; running, queued, no changes and waiting for the next round; the estimate |
| `Summary` | the round, n of m; when it was planned and when it expires; the approval it needs (none, click, or click and sign-in); the flags (level, kind, address, unit, the facts of the detail); the totals by kind; what's destroyed or replaced (kind, address, unit, why); the units with changes; the unchanged and excluded units |
| `NoteAttached` | the agent's text and the time |
| `ApprovalWaiting` | the round, the need, the expiry; where it asks for the delete sign-in, the sign-in's profile (`signin`), or that none is set up (`signin_missing`) |
| `Answered` | approved, rejected or expired; when; by whom; from where (a terminal, `approve`, Claude Code's prompt) |
| `SignInStarted` | the sign-in's user, what the plan deletes or replaces, and when the code expires. The link and code never enter the record: the sign-in view in the person's terminal gets them from the device sign-in it starts itself (decisions 36, 47) |
| `SignedIn` | the time |
| `RoundFinished` | the round, the units applied and their totals, its time, and the units that wait for the next round with the units they read from |
| `RunFinished` | how it ended (done, failed, cancelled, rejected or expired); its rounds and time; what applied in full and in part with the totals; what failed and what stands; what didn't run and what each needs; what wasn't reached and why; what's unchanged; the next steps as lead and command |

**Fixed inputs.** The renderer takes the clock, the spinner's frame, the terminal's size, its colour depth and its background as inputs, so a frame draws the same every time.

**Who draws.** One renderer for the flow, with three outputs: a terminal with the live region, a terminal without one (narrow, short or dumb), and plain. `--json` is built from the same payloads without the renderer, except its compact summary, which is the renderer's plain words. The full-screen views draw from the queries with the flow's elements, in a library the implementer chooses.

## Testing

**Golden frames.** `round3.py`'s frames are copied into the renderer's `testdata/frames/` and held cell for cell: glyph, foreground, background, bold, faint and reverse. A failing test lists the first 20 differing cells, and `-update` writes the frames again from what the tests draw. A frame that changes when nothing meant it to is a regression to fix, never a frame to rewrite.
- **Flow frames** are whole runs: fixed events driven through a virtual terminal at the frame's width, its scrollback and screen compared. The virtual terminal applies CR, LF, CSI A, C, J and K, SGR, the cursor hidden and shown (`CSI ? 25 l`, `h`), the synchronized update begun and ended (`CSI ? 2026 h`, `l`), and wrapping, and fails on anything else.
- **Working frames** (decision 85) are each command run against faked work in a bubble of fake time, drawn to a virtual terminal at 52, 73 and 108 columns, and captured partway: `working-*` in `internal/cli/testdata/frames`.
- **Full-screen frames** come from a capture tool beside the program. It builds the real views with every seam faked, from fixtures named after their frames: a world, a size, and the keys pressed to reach the frame. The program's own binary never imports the fakes.
- **The Dayfox frames** are drawn with the light shade, and with Dayfox's background given as the terminal's answer.
- **Not goldens:** `readme` and `readme4` (legends), and `chat-*`, `prompt-*` and `approved-*` (Claude Code draws them).

**Text goldens.** The compact summary and the one-line summary, for k7f2 and h3w8, as text. Plain output of each flow frame's run, at 120 columns, with no escape anywhere.

**The width sweep.** Every view, in the flow and full screen, drawn at Lee's sizes (73×61, 73×36, 138×30, 138×15, 108×44, 108×24, 173×53, 109×53) and at 52 (52×30 for a full-screen view), and checked four ways:
1. a known name cut short on a row with room to spare
2. a part folded or out of view while 3 or more rows are blank at the view's foot
3. a view of 6 rows or more that draws none of what it's for
4. content that reaches less than two thirds of the width

A flow view wider than 120 is judged at 120. What the design draws on purpose that a check would call a break goes on a list, each entry with its reason, and the test fails on an entry no longer drawn. The list starts empty: `round3.py`'s check passes every frame.

**The live region's writes.** By their exact bytes: each frame one synchronized update, the cursor-up count, each line written over the last with its rest erased after, never before, and nothing written for a frame that stands still; the cursor hidden while live and shown on exit; the height cap and the order the block gives way in; a resize between redraws; and a frame whose write failed part way, its synchronized update ended as the view closes. A run's view has no drill-down to erase and redraw around (decision 70).

**Colour.** Each element's escape codes at 24-bit, 256 and 16 colours; the dark or light shade from an OSC 11 answer, from `COLORFGBG`, and from neither; nothing at all under `NO_COLOR`.

**Keys.** Keys typed before a question is drawn are thrown away; Enter answers nothing; each view's hints drop in their order.

## Pictures

**The demo world.** `demo/world.sh` builds, out of sight at the start of each tape, a world that reaches nothing real: a small estate on local state with `terraform_data` resources, so plans, applies, a replacement, a round 2 and a failure all run offline.
- **Where:** `/tmp/terrace-demo`, named by its physical path, with `DEMO_WORLD` to move it. It refuses a `DEMO_WORLD` that holds anything but a world, since it empties it first.
- **Home:** its own `HOME`, with the estate at `~/infra`, and git of its own: `GIT_CONFIG_GLOBAL` names the world's gitconfig, `GIT_CONFIG_NOSYSTEM=1`, and every commit is dated, so every hash is the same in every recording.
- **The estate:** the frames' three accounts, `acme-prod/production`, `acme-staging/staging` and `acme-shared/shared`, each with a few folders of units that depend on one another. A `terrace.hcl` sets the tiers and the account guard, from an `account.hcl` per account, and adds `terraform_data` to the data-holding types, so a replacement raises a red flag.
- **The tools:** pinned Terragrunt and OpenTofu, run for real. `terrace` is built from the checkout with a pinned version.
- **The cloud:** the account check and the delete sign-in reach a local stand-in, never AWS. It answers the device sign-in a few seconds after it starts, so a tape shows the wait. How terrace reaches it is the implementer's call.
- **Switches,** each read as a run starts:
  - `TERRACE_DEMO_FAIL=1` makes one unit's apply fail (a `local-exec` provisioner that exits 1).
  - `TERRACE_DEMO_OUTPUT_CHANGE=1` makes api/database's replacement change an output api/service reads, so api/service and ops/alarms, the units that depend on api/database, wait for round 2 with data/etl.
  - `TERRACE_DEMO_HOLD=<file>` holds every unit's plan, apply and destroy while the file exists, so a test decides when a running unit stops. `TERRACE_DEMO_SLOW=<seconds>` makes each take that much longer, so a tape shows units running.

  Drift needs a real remote object, so the world doesn't show it; the frames hold it. Every resource is data-holding, so the world's flags are red only; the frames hold amber.
- **Modes,** one per starting state: `world.sh fresh` (nothing applied yet), and `world.sh applied` (everything applied, with a change staged that replaces, destroys and moves, and adds an output that a new unit reads, so the apply needs a second round).
- **`profile.sh`,** which a tape sources: the world's `HOME`, `PATH` and git, `TZ=UTC`, `COLORTERM=truecolor`, `NO_COLOR` unset, a bare `❯ ` prompt, `cd ~/infra`, `clear`.

**The look of a recording.** Every tape sources `demo/look.tape` first: JetBrains Mono, the Nordfox theme as Ghostty ships it, `LetterSpacing 0`, `LineHeight 1`, `CursorBlink false`, the cursor the background's colour, 30 frames a second, typing at 45 ms, and `❯` as the `WaitPattern`. Tapes compared with the frames use a 15 px font (a 9 × 20 px cell, as in Paper). Art is recorded at 108 columns, its font sized so the art comes out 1680 px wide, twice the README's 840 px, and checked with a ruler tape that nothing wraps. Each tape ends on a `Wait+Screen` for a line only its real path prints.

**The tapes.**
- `tour`, a clip that leads the README: `terrace apply acme-prod/production` from the plan through its question, `a`, the apply and round 2, to the close
- `home`, a still: `terrace` at 108 × 24
- `signin`, a clip: an apply that replaces, through `a` to the sign-in and the apply
- `failure`, a still: the failure switch on, in an apply of api/database alone, so its command and title fit the still
- `show`, a still: `show` of a click-only apply of one unit, acme-shared's ecr/repos, at 108. The tour's apply runs to some 230 rows, too tall for a still that opens on its command.
- `runs` and `accounts`, stills: `runs` with the agent's plan among yours, `accounts` with a write-access warning and a login command

A clip taller than its window, `tour` and `signin`, ends on a match of its run's title, since vhs's screen match reads only the buffer's first rows, which a plan runs past.

**Review tapes.** Each build slice records review tapes into `demo/out/review/<tape>/` at the sizes it changes (52, 73, 108 and 138 for the flow; 52×30 to 173×53 for full screen), looks at every frame, fixes what reads wrong, and shows Lee the screenshots before review. `demo/out/` is never committed. Art goes to `art/` and is committed with the change it shows.

**The Paper pages.** The Paper file "terrace · terminal look" (`01M7JK4QYZ5RHAEYQ5N69YTJ1B`) opens on its two FINAL pages, then the superseded rounds. Each frame is on one page only, in its latest version.
- "FINAL · terminal look · signed off 2026-11-17" holds round three's frames (decision 28): 62 of them, with its READ ME.
- "FINAL · terminal look · remaining screens · signed off 2026-11-17" holds round four's 106 frames, `detached-*` and `detached-waiting-*` among them, and the nine round-three frames that changed after sign-off, `home-173x53`, four `search-*` and four `signin-*` (decision 39).

PNG exports of the frames are made when the build needs them, not ahead.

## Out of scope

An ASCII fallback for terminals without Unicode. Themes and colour settings (decision 26). A `--no-color` flag, as `NO_COLOR` covers it. The mouse. Claude Code's permission prompt, of which terrace writes only the reason. A Claude Code mod or a Mac app (decision 18).

## Known limits

- **A terminal narrowed mid-run** rewraps the rows that settled before, as a terminal does. The block keeps to the new width from the next redraw, and goes while the terminal is under 52 columns or 10 rows.
- **Below 52 columns** the flow draws at 52, so lines wider than the terminal wrap on it.
- **Times in settled lines** are clock times (`expires 15:02`): a relative time would be stale once it printed. The run's view and the compact summary leave relative times out for that reason (decision 70).
- **Glyph widths.** Emoji joined into one glyph count as two cells, as the Unicode width tables say. A terminal that draws them wider overflows a line of tool output that holds them.
- **No background answer.** A light terminal that answers neither OSC 11 nor `COLORFGBG` gets the dark shade, which reads less well on it, and no band.
- **Ctrl-Z, then `fg`.** Ctrl-Z erases the block and puts the terminal back before terrace stops, and `fg` draws the block again from where the shell left the cursor. Continued in the background (`bg`), terrace draws rows alone and reads no keys: Ctrl-C there is an interrupt, which detaches. Brought back to the foreground (`fg`), it reads the keys again within a spinner frame, and draws what it asks from nothing, as after Ctrl-Z, so a key typed before can't answer it. Where nothing could continue it, as where terrace is a tmux pane's or an ssh session's first process, Ctrl-Z does nothing, as the system has it.
- **Claude Code's wrapping.** Claude Code wraps the compact summary and the one-line summary at its own width, and draws its prompt its own way, which can change.

## Build

The slices go in order as a stack of PRs, at spec level; the milestone plan comes later. Each slice is reviewed as it's ready, with its golden frames passing, the width sweep run, and its tapes recorded and checked by eye at Lee's sizes. The whole stack gets a stepped-up review before it's marked ready.

1. **The seam.** The run's events and their payloads, the queries, and the answers, written to and read from the run record. `--json` is built from them; its compact summary joins it in slice 4. A fake run plays the k7f2 and h3w8 worlds as fixed events, which every later slice draws from.
2. **The demo world and tapes,** beside slice 1: `world.sh`, `profile.sh`, `look.tape`, the record, finalize and review scripts, and the tapes, recording whatever terrace draws so far.
3. **The in-flow renderer and its live region:** colour depths, the accent's shades and the background query; the width forms; every flow element (header, rows, change items, rollups, progress, running units, the failure and its error, the close and next); the live region writer; plain output; the virtual terminal and the golden-frame harness. Its frames: `plan-*`, `apply-*`, `apply-free-*`, `round2-plan-*`, `short-*`, `ctrlc-*`, `detached-*`, `failure-*`, `idle-*`, `watch-join-*`.
4. **The summary and questions:** the summary, the question and its keys, answers, the sign-in, round 2, `approve`, and the compact and one-line summaries. Its frames: `question-*`, `question-click-*` (decision 70), `destroy-*`, `plan-offer-*`, `plan-none-*`, `plan-withdrawn-*`, `signin-*`, `signin-done-*`, `signin-expired-*`, `done-*`, `one-round-*`, `expired-*`, `rejected-*`, `cancelled-*`, `detached-waiting-*`, `run-*`, `approve-*`, and the text goldens with `approved-*`.
5. **The full-screen views:** home with its recent runs, search, the band, and the capture tool with its fixtures. Its frames: `home-*`, `home-idle-*`, `home-finding-*`, `home-signed-*`, `search-*`. `show` has no full-screen view (decision 72): the drill-down built for it is dropped.
6. **The lists:** `runs`, `accounts`, `ls` and `output`, with `cancel`'s and `note`'s lines. Its frames: `runs-*`, `runs-empty-*`, `accounts-*`, `accounts-delete-*`, `ls-*`, `output-*`, `cancel-*`, `note-*`.

Slices 1 and 2 run in parallel. Slice 3 needs 1. Slices 4, 5 and 6 run in parallel once 3 lands. Home's recent runs take their rows from slice 6, so that part of slice 5 lands after 6. The last slice puts the art in the README.

## Open for Lee

Nothing is open.
