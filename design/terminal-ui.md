# terrace terminal UI

terrace draws in three ways (decision 23). A run prints into the terminal's normal flow and redraws only a live region at its foot. Home and the drill-down take the whole screen. The lists print and exit. The look is signed off (decisions 28 and 39) and drawn in the Paper file "terrace · terminal look" (`01M7JK4QYZ5RHAEYQ5N69YTJ1B`), on two pages: "FINAL · terminal look · signed off 2026-11-17" and "FINAL · terminal look · remaining screens · signed off 2026-11-17". Its idea: a run is a live block of the units working now, with each finished unit printed above it into the scrollback; the summary puts the flags before the totals; browsing is Miller columns, with a tree trimmed by a search behind `/`; drilling in is a stack of full-width views with breadcrumbs; and a failure reads in the run's own style (decision 25). The colour is one blue accent over the terminal's own colours (decisions 26 and 27). This doc settles that look and how it's built.

**The frames are the truth.** `design/paper/round3/round3.py` is the generator of record, and its `frames/` hold every screen as a `.txt` and an `.ansi`. They settle layout, marks, wording and widths; where this doc and a frame differ, the frame is right and this doc is wrong. Round three's screens are on the first FINAL page. The screens it didn't draw are in `round3.py` too, signed off with round four (decision 39) and drawn on the second FINAL page, with the round-three frames that changed since: `home-173x53` with recent runs (decision 29), the four `search-*` frames whose fold says folders (decision 32), and the four `signin-*` frames with decision 36's line. Each frame has one version in Paper, and every frame `round3.py` draws for terrace's own output is a golden frame. A change to the look starts in `round3.py`: change it, regenerate, redraw in Paper, check the rows, then change this doc.

**Frame names.** A frame's stem names its screen and size. A view in the flow is drawn at 52, 73, 108 and 138 columns (`plan-108`). A full-screen view is drawn at 52×30, 73×36, 108×24, 138×15 and 173×53 (`home-108x24`). `home-108x24-dayfox`, `summary-108-dayfox` and `apply-108-dayfox` are the same screens on a light terminal. `readme` is the legend of marks. Round four's views in the flow are drawn at 52, 73 and 108, since at 138 they draw as at 120, and the short terminal at the sizes its steps need (`short-73x10`). Below, `plan-*` means all of a screen's sizes.

## Scope

**What this covers.** Everything terrace writes to a terminal: the runs (`plan`, `apply`, `destroy`, `watch`), home and its search, `show`'s drill-down, and the lists (`runs`, `accounts`, `ls`, `output`). It also covers the two texts terrace writes for Claude Code: the compact summary the agent pastes into chat, and the one-line summary in the approval prompt.

**Plain output.** When stdout isn't a terminal, terrace prints plain text:
- The same lines a terminal gets once they've settled, in the same words and marks, drawn at 120 columns, the widest form.
- No colour and no escape codes of any kind.
- No live region. A run prints each line once, as it settles: units as they finish, the summary, the answers, the close and next. Progress, spinners and running units aren't printed.
- No questions. A question needs stdin and stdout to be terminals. A run that waits for approval prints its summary, then `k7f2 waits for your click and sign-in · expires 15:02`, then a `next` item with `terrace watch k7f2`, and the command ends. The run keeps waiting, because runs are detached.
- `show` prints the level asked for as lines: the summary, a unit's changes, one resource, or the log verbatim. Bare `terrace` prints home's runs going or waiting and the account logins.

**Machine output.** `--json` returns the summary and the run's code, never the log (`docs/design.md` §4.6). It never asks and never draws, whether stdout is a terminal or not. Its shape belongs to the CLI's own spec and doesn't change with the look: no field holds a colour, a style or a width. The summary in it carries the compact summary as one text field, which the agent pastes unchanged. Sensitive values are masked, as everywhere.

**What doesn't change with the mode.** The run itself, its record, its exit status and its words. A run started from any surface is the same run, and every view of it reads the same record.

## The frame

**The margin.** Every line has a one-space margin on the left and leaves the last column of its layout blank. Columns count from 0: column 0 is the margin, and a line's text starts at column 1. The drill-down's box is the one exception and runs from column 0 to the last column.

**The header.** Every view opens on one header line: ` terrace ─ ` with `terrace` bold in the accent and `─` faint, then what the view is:
- a run: its verb bold and its target (`apply acme-prod/production`)
- home: the repo root, shortened to `~/…` (`~/infra`)
- the drill-down: `show` bold, then the code and what's open (`show k7f2 api/database`)
- a list or watch: its name bold (`runs`, `accounts`, `watch`)

On the right, faint, is where it stands: a run's region and its code bold (`eu-west-1 · k7f2`), `~/infra · today` for runs, `~/infra · 3 accounts` for accounts, `3 accounts · 63 units` for home, `~/infra` for watch. Short of room, the right side gives way to its last part (`k7f2`, `today`, `3 accounts`, `63 units`), and a run's region moves to the line under the header (`summary-52`, `plan-52`).

**A run's phases** (decision 39). In a run's flow, each phase opens on the run's header: the plan, the summary and its question, and the apply. A phase scrolled back to reads whole. Round 2 opens on its own title instead (see The summary). `run-*` draws one run from its plan to its close.

**Width.** Views in the flow take the terminal's width up to 120 columns and no more (decision 28): at 138 they draw as at 120, and what's set on the right ends at column 118. Their least width is 52. Full-screen views fill the terminal. Plain output draws at 120. The forms each view takes at each width are under Width.

## The marks

Every state has a mark of its own, so a frame read as `.txt` says all a coloured one does.

| Mark | Colour | Meaning |
|---|---|---|
| `○` | faint | a unit queued; `○ 6 queued` folds the queued units into one line |
| `⠋` | accent | a unit planning or applying; a run running; watch waiting; the sign-in waiting. A braille spinner |
| `=` | faint | units planned with no changes, folded into one line: `= 15 no changes` |
| `●` | normal ink | a unit planned with changes |
| `↻` | cyan | a unit planned against mock outputs, which waits for the next round |
| `✓` | green | a unit applied; a round or a run done; an account signed in; after a run code, that run succeeded (`by n4p8 ✓`) |
| `✗` | red | a unit failed, its name red bold too; a run failed; an account signed out |
| `⊘` | red | a unit that didn't run because a unit it needs failed |
| `◌` | faint | a unit its exclude block leaves out |
| `?` | yellow bold | a run waiting for your click or your sign-in; yellow before a code in a rollup or a tree row (`? k7f2`) |
| `◷` | faint | a run whose plan expired before anyone approved it |
| `■` | faint | a run a person stopped: `cancelled 10:42 by you`, or `rejected 14:10 by you` (decision 37). The record and `--json` keep rejected and cancelled apart |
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
| `◆` | accent | a running unit wrote a line in the last 2 seconds |
| `◇` | yellow | a running unit has written nothing for 30 seconds; `quiet 38s`, yellow, takes its time's place |
| `┃` | faint | the gutter before the tools' own words; red under a failed unit |
| `━` | accent | the done part of a progress bar |
| `─` | faint | a progress bar's track; the header's rule; the drill-down box's edges |
| `▌` | accent bold | the cursor's row, with the band behind it |
| `›` | accent bold | the open folder in a column. Faint between breadcrumbs, and in a one-column title |
| `▼` | faint | rows out of view below: `▼ 3 more`, `▼ 10 more below` |
| `│` | faint | parts the columns; the gutter of the agent's note; the drill-down box's sides |
| `├─` `└─` `│` | faint | the search tree's guides |
| `┌` `┐` `└` `┘` | faint | the drill-down box's corners |
| `…` | as its text | text cut short |
| `↑↓` `←→` `⏎` `/` `esc` `a` | accent bold | keys, in a key line or beside a field |
| `(sensitive)` | yellow | a masked value |
| `╷` `│` `╵` | normal ink | OpenTofu's own diagnostic box, shown verbatim behind the `┃` gutter |
| `╭` `╮` `╰` `╯` `❯` | Claude Code's | Claude Code's permission prompt (`prompt-*`), with its `─` and `│`, which terrace doesn't draw |

**Words that carry a state.** The approval a run needs is in words, yellow bold, on its summary: `needs your click`, or `needs your click and sign-in`. A run that needs none says nothing. The sign-in waiting is `waiting for your sign-in`, yellow bold. Commands, links and codes to copy are cyan.

## Rows

**A unit's row in a run.** ` ● ops/sns            +1        + aws_sns_topic.oncall`, its time at the right edge:
- the mark at column 1
- the unit's name, bold, from column 3, in a column as wide as the run's longest name plus one, and never narrower than 16 cells, so a short name never reaches a running unit's mark. The column is set when the run starts, from every unit it holds, so rows streamed in one at a time line up. In the frames the longest is `platform/endpoints`, so the counts start at column 22.
- the counts, in a 10-cell column: `+1 ~2 ±1 -1 ←1 →1 ⊖1`, each in its kind's colour, in that order, zero counts left out, a space between
- the changes, from the counts column plus 10 (column 32 in the frames)
- the time, faint, ending at the right edge

**A unit's changes.** Most serious first (`±`, `-`, `~`, `+`, `←`, `→`, `⊖`): each change's mark in its kind's colour, its address faint, then the attributes that change in the normal ink (`~ aws_iam_role.deploy max_session_duration`). Two spaces part the changes. What doesn't fit ends in `+3 more`, faint; below 90 columns it's `+3`. Short of room, a change gives way in this order:
1. Below 90 columns, the provider's prefix goes from the address (`aws_`).
2. The first change's attributes go from the end, whole, leaving `, …` (`runtime, …`), then all of them.
3. Its address is cut from the start at a word, keeping the end: `…lifecycle_configuration.assets`.

Below 70 columns, the changes go to the line under the name: at column 5 in a run, column 3 in the summary.

**Rollups.** `= 15 no changes` and `○ 6 queued` are faint. After them, from the counts column plus 2, their units' names, faint, parted by ` · `, as many as fit, then `+10 more`. Below 70 the names go to the line under, at column 5.

**A unit waiting for round 2.** `↻ data/etl`, then `waits for round 2` in the normal ink and `planned against mock outputs from data/stream` faint, parted by ` · `. Where it has counts (a plan's settled row) they sit in the counts column and the words start at the changes column; without counts (in an apply), the words start at the counts column plus 2. Where the words don't fit on the line, the second part goes to the next line: at the counts column where there are counts, under the first part where there aren't (`plan-73`, `apply-73`). Below 70 columns, the words go under the name at column 5.

**Unit names** (decision 32). Names come from the folder tree alone, since terrace assumes no layout. A unit is named by its path from the run's target, less any segment every unit in the run shares at the same depth, which the header names once instead: in a run whose units all sit under `eu-west-1`, `api/database` and `eu-west-1 · k7f2`. A run across two regions keeps the region in each name. In the columns, a chain of folders that each hold one folder shows as one row: `api · eu-west-1`.

## The live region

**What's live.** In a run's view, a block at the foot redraws in place, and everything above it is settled and never changes. The block holds, top to bottom (`plan-108`, `apply-108`):
1. the progress line
2. a line per running unit, in the order they started
3. in a plan, the no-changes rollup, then the queued rollup; in an apply, the queued rollup, then the units waiting for round 2
4. a blank row, then the key line: `ctrl-c detach or cancel   l log   s show`

A question with its key line, and the sign-in with its keys, are live too.

**What settles.** A unit settles above the block when it finishes:
- In a plan, a unit with changes settles as `●` with its counts, changes and time, and a unit planned against mock outputs as `↻`. A unit with no changes only adds to the `=` count.
- In an apply, every unit settles as `✓` when it applies, `✗` with its error when it fails, or `⊘` when it can't run.

When planning ends, the block erases and the summary prints. When a round of an apply ends, its `↻` units settle, then the round's line. Rows settle in the order units finish.

**The redraw.** Move the cursor up the block's height (CSI n A), erase below (CSI J), and draw the block again. This is the only movement up. There's no alternate screen and no clearing of the screen. The block's height is always its line count, because every line fits: the renderer wraps what wraps and cuts a live line. The width is read again at each redraw. The block redraws on every event and every spinner frame. The cursor is hidden while a block is live and shown again on every exit.

**Its height.** The block is never taller than the terminal less one row (24 rows when the terminal gives none), because the cursor can't go back into lines scrolled away. Short of rows, it gives way in this order; the progress line and the key line stay:
1. the blank row above the keys
2. below 70 columns, each running unit's output line, and each rollup's names
3. the running units past the room, folded into one line, `⠋ 4 more running`, with their names as a rollup has them
4. the queued, no-changes and round-2 lines, joined into one line

`short-*` draws the steps: the whole block at 138×15, the blank row gone at 73×11, the output lines and names gone at 52×14, and the running units folded at 73×10 and 52×10. With the frames' runs, the first three steps are enough down to 10 rows, so no frame reaches the fourth.

**Nothing else writes to the terminal.** A run is detached. Its Terragrunt and OpenTofu processes have no terminal, so nothing they do can write under the block, and the view only reads the run's record. When a view opens the drill-down or the log (`d`, `s`, `l`), the block is erased, the full-screen view takes the alternate screen, and the block is drawn again on return.

**Narrow, short or dumb terminals.** Below 52 columns or 10 rows, or where `TERM` is `dumb`, there's no block. Lines settle as they do in plain output, but in colour, and a question prints once with its keys and is answered below them.

**Signals.** Ctrl-C asks whether to detach or cancel (decision 19; see Questions). A hangup or a terminate signal detaches, never cancels. Every exit shows the cursor and leaves the terminal as it was.

## Progress

**The spinner.** Braille `⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏`, 80 ms a frame, in the accent. Every spinner on screen shows the same frame. The frames draw `⠋`.

**The progress line.** ` 31 of 40 planned  ━━━━━━━━━━━━━━━━────  3 planning · 6 queued · 15 no changes      1m 22s · about 25s left`:
- the count bold and its verb, `planned` or `applied`. An apply counts the units its round applies, not every unit: `10 of 24 applied`.
- a 20-cell bar: `━` in the accent for what's done, `─` faint for the rest
- what's working and waiting: `4 running · 9 queued · 1 for round 2`
- on the right, the elapsed time in the normal ink and the estimate faint, parted by ` · `

Where the line doesn't fit, what's working and waiting goes to the line below, and the bar shortens to the room left (`plan-73`, `plan-52`).

**A running unit.** ` ⠋ data/warehouse   ◆ ┃ aws_redshift_cluster.main: Refreshing state... [id=acme-prod-warehouse]`, its time at the right edge:
- the spinner, then the name bold in the name column
- `◆` or `◇` two columns before the gutter. A name that would reach it is cut from the start, keeping its end (`…/endpoints`).
- the gutter `┃`, faint, at the counts column
- the unit's last line of the tools' own output, verbatim, two columns after the gutter: in the normal ink after `◆`, faint otherwise. It's cut with `…` to leave room for the time.
- the time, faint, on the right; `quiet 38s` in yellow in its place when the unit is quiet

Below 70 columns, the output line goes under the name, the gutter at column 3 and the text at column 5.

**Times.**
- Durations read `4.1s` under a minute, to a tenth, and `1m 22s` from a minute, the seconds in two digits (`1m 05s`). A running unit's time counts the same way.
- Countdowns read `expires in 52m`, `code expires in 9m 40s`, `6h 49m left`.
- Ages read in minutes under an hour, hours under a day, days under two weeks, then weeks: `40m ago`, `2h ago`, `3d ago`, `12d ago`, `5w ago`. A week to the day reads `1w ago`, as the frames draw it. A unit never applied reads `never`.
- Clock times are the local 24-hour clock: `14:02`.
- The estimate is the engine's: `about 25s left`.

## The summary

The summary is `docs/design.md` §8 as the frames draw it (`summary-*`, `summary-click-*`). It prints when planning ends, in the flow, and it's settled: only the question under it is live.

**The header and its line.** The header (see The frame), then on the next line, with no blank row between: `planned 14:02 · expires 15:02, in 52m · tier production · needs your click and sign-in`, the need yellow bold. Below 90 columns, the need takes a line of its own. Where the header has no room for the region, the region joins this line (`tier production · eu-west-1`, `summary-52`). Then a blank row.

**Flags.** Most serious first: red, then amber, then notes. Each is its mark at column 1, what it says from column 3 (bold for a red flag), and its unit faint at the right edge. A detail goes under it at column 5, faint, wrapping. Below 70 columns, what it says wraps at column 3, and `unit · detail` goes under it at column 5, faint. The wording:
- `✖ replaces aws_db_instance.main`, then `engine_version 15.4 → 16.1 forces replacement · it holds data`
- `▲ destroys aws_lb_listener_rule.legacy_redirect`
- `▲ drift: aws_security_group.db changed outside terrace`, then `this apply puts it back`
- `· imports aws_s3_bucket.logs cleanly`
- `· waits for round 2` at the unit `data/etl`, then `planned against mock outputs from data/stream`
- `· moves aws_ssoadmin_permission_set.readonly to read_only`
- `· removes aws_s3_bucket.cloudtrail_2019 from state`, then `the bucket stays in AWS; OpenTofu stops managing it`. The cloud and the engine are named as the run has them.

A destroy run (decision 35, `destroy-*`) lists its red flags one by one, but folds its amber destroys into one flag line, `▲ 24 resources destroyed`, so the data-holding resources stand out. Destroyed or replaced still lists every resource; an address too long for its line there is cut from the start at a `_` or `.`.

A blank row follows the flags, where there are any.

**Totals.** `+17 add   ~20 change   ±1 replace   -2 destroy   ←1 import`. Each count is in its kind's colour, or faint when it's 0, and each name is faint, with three spaces between. Moves (`→1 move`) and removals (`⊖1 removed`) join only when there are any (decision 28). The totals wrap as whole groups. From 90 columns, where they take one line, there are unchanged units, and there's room after them, `24 units change · 16 unchanged` sits at the right edge, the unchanged part faint (`summary-108`; `summary-click-108` has no room for it). A blank row follows.

**Destroyed or replaced.** `destroyed or replaced` bold, then two spaces and the count faint, or `none` faint when there are none (decision 28), so the check is visible. A row per resource, replacements first, then destroys: the kind's mark at column 1, the address in the normal ink at column 3, and the unit faint, lined up with three spaces after the longest address, or at the right edge where that column doesn't fit. From 90 columns, the reason follows, faint, three spaces after the longest unit (`engine_version forces replacement`), where it fits. Addresses here keep the provider's prefix at every width. A blank row follows.

**Units.** `units` bold, then `24 change` faint. A row per unit with changes, sorted by name: the name in the normal ink, in a column as wide as the longest name plus two (plus one below 90); the counts, in a 10-cell column (9 below 90); then the changes, as in a run's row. Below 70, the changes go under the name at column 3. Then `16 units unchanged`, faint. Then each excluded unit: `◌` faint, then `network/transit  excluded`, then its reason faint after ` · `, wrapping to column 5.

**The agent's note.** After a blank row: `the agent's note` bold, two spaces, the time faint. Then the note, wrapped within the right edge, each line behind a faint `│` at column 1 with its text at column 3. A note attached later prints as a block of its own under the last.

**The question.** After a blank row, the question and its keys (see Questions).

**Round 2.** A second round asks again in the same run, with a summary of that round alone (decision 28, `done-*`). Its title, `round 2 of 2` bold · `data/etl planned again` · `against real outputs from data/stream`, takes the header's place; its line, totals, destroyed or replaced and units follow, and its flags where there are any. Its units column fits its own units. The question reads `Apply round 2 of k7f2 to acme-prod/production?`. Round 2 plans in the same flow, under round 1's line, with a live block of its own (`round2-plan-*`).

## Questions

**The question.** Bold at column 1: `Apply k7f2 to acme-prod/production?`. The key line under it: each key bold in the accent, what it does faint, three spaces between. One keypress answers. Keys typed before the question is drawn are thrown away. There's no default, so Enter answers nothing (decision 38).
- `a approve`, or `a approve, then sign in` when the run needs the sign-in
- `r reject`
- `d details` opens the drill-down at the summary, and Esc there comes back to the question
- Ctrl-C asks whether to detach or cancel

**What an answer leaves.** The key line erases. The question stays, with the answer faint two spaces after it: `Apply k7f2 to acme-prod/production?  approved 14:10`. Where that doesn't fit, the answer goes on the line below (`signin-52`). An approval given elsewhere (Claude Code's prompt, `terrace approve`, another `watch`) answers the question the same way.

**Detach or cancel** (decision 19, `ctrlc-*`). Ctrl-C in a run's view puts a question in the key line's place, in the live block: `Detach from k7f2, or cancel it?` bold; under it, faint and wrapping, `detach leaves it running; cancel lets the 4 running units finish, and starts no more`; then `d detach   c cancel   esc back`. As at the approval question, Enter answers nothing. Esc brings the key line back.
- `c` cancels (decision 39, `cancelled-*`). The question is answered `cancelled 14:17`. The running units finish what they started and settle as they do, no more start, and the run closes. Running units are never stopped mid-apply, since stopping OpenTofu there can leave a lock held and a resource half made.
- `d` detaches (decision 39, `detached-*`). The run goes on, and the live block clears to one line, `k7f2 still running · detached 14:17`, faint. Then a blank row and next: `follow the apply`, then `terrace watch k7f2`.
- Detaching while the run waits, at the approval question or the sign-in, says what it waits for, as plain output does (decision 40, `detached-waiting-*`), since a waiting run isn't running. The line is `k7f2 waits for your click and sign-in · expires 15:02 · detached 14:05`, faint, wrapping as whole groups. At the approval question, the question stays with no answer beside it, then a blank row and the line. Then a blank row and next: `to see it in full, and approve it there`, then `terrace watch k7f2`.

**The sign-in** (decisions 21 and 28, `signin-*`). After `a`, when the run needs the click and the sign-in, a live block under the answered question:
- `⠋` in the accent, then `waiting for your sign-in` yellow bold, and `code expires in 9m 40s` faint at the right edge, counting down each second
- at column 3, in the normal ink, wrapping: `This apply replaces and destroys, so it needs the delete sign-in too: acme-prod-delete, with your MFA. Open the link and check, or enter, the code:`
- the link at column 3, cyan, alone on its line: with the code in it where it fits (`https://device.sso.eu-west-1.amazonaws.com/?user_code=QRVM-XKTB`), and the base link where it doesn't, so it's never cut
- the code at column 3, cyan, alone on its line
- under the code, faint: `enter only a code shown here, never one from chat` (decision 36), on every sign-in; the `signin-*` frames show it
- a blank row, then `r reject   d details   ctrl-c detach`

**Once signed in** (`signin-done-*`), the block erases and one line settles in its place: `✓` green, then `signed in 14:11 · acme-prod-delete`. The apply follows.

**When the code expires unused** (decision 39, `signin-expired-*`), the click holds until the plan expires, and the run doesn't end. The block stays: `?` yellow bold in the spinner's place, `waiting for your sign-in` yellow bold, and `code expired 14:20` faint at the right edge; then, wrapping at column 3, `The code expired before anyone used it. Your click holds until the plan expires at 15:02.`; then `s sign in again   r reject   d details   ctrl-c detach`. `s` starts a new sign-in, with a new link and code.

**Where the sign-in shows** (decision 36). Only in terrace's own views in the person's terminal: the run's view, `watch`, and `approve` run by the person. The link and code are never in anything returned to the agent, `--json` included, so the agent can't swap in a device sign-in of its own. What the agent is told instead says the run waits for the delete sign-in "in the user's terminal" (decision 39; see `approve` under Per command).

The sign-in is AWS Identity Center's device sign-in. Another cloud's adapter gives its own link and code to the same lines.

## Failure

**The failed unit** (`failure-*`). `✗` red, the name red bold, its counts, then `failed` red, `3 of 4 changes applied` and `aws_db_instance.main not replaced` in the normal ink, parted by ` · `, and its time. Below 70 columns these go under the name at column 5.

**The error.** OpenTofu's diagnostic, verbatim, under the failed unit: a red `┃` at column 3, the text from column 5 in the normal ink. Every character is kept. It wraps at a space where it can, and mid-word where it can't. A line that starts with the tool's own `│ ` hangs its wrapped part two columns further in. The tool's `╷ │ ╵` are its own text.

**What can't run.** A unit that needs the failed one settles as `⊘`, red, its name bold, its counts faint, then `didn't run` red and `needs api/database, which failed` faint. Units that don't need it go on settling as they apply. A failed round 1 doesn't reach round 2.

**The close after a failure.** `✗` red bold at column 1, then `k7f2 failed` red bold and `round 1 of 2`, and the run's time faint at the right edge. Then the rows, each a faint label at column 3 and its value from column 16, wrapping under itself:
- `applied`: `20 units in full, api/database in part` and the totals of what applied
- `failed`: `api/database · aws_db_instance.main not replaced; the old one is in place`
- `didn't run`: `api/service, ops/alarms · each needs api/database`
- `not reached`: `data/etl · round 2 starts only after a clean round 1`
- `unchanged`: `16 units`, faint

The close says only what the tools reported.

## Next

**Next steps.** After the close, a blank row and `next`, bold, at column 1. Each item is a lead line at column 3 in the normal ink, wrapping, then its command at column 5, cyan, alone on its line. A command is never cut, never wrapped and never boxed, so a triple-click copies it clean. Commands carry the run's own target and flags.
- after a run done: `every unit, its changes and its log`, then `terrace show k7f2`
- after a failure: `the whole log`, then `terrace show k7f2 --log`; and `once it's fixed, plan what's left and ask again`, then `terrace apply acme-prod/production`
- after a detach: `follow the apply`, then `terrace watch k7f2` (`detached-*`)
- after a detach while the run waits: `to see it in full, and approve it there`, then `terrace watch k7f2` (`detached-waiting-*`)

## The close

**A round's end.** `✓ round 1 of 2 done · 23 units applied  +15 ~20 ±1 -2 ←1`, with the round's time faint at the right edge, then a blank row.

**A run's end** (`done-*`). `✓` green at column 1, then `k7f2 done` bold and `2 rounds`, and the run's time faint at the right edge. Then the rows, as after a failure: `applied` with `24 units` and its totals, and `unchanged` with `16 units`, faint. Then next.

**A run with one round** leaves the round out: `✓ u3k9 done`, then its rows (`one-round-*`).

**The other endings.** Each is a close, then next. A close where nothing ran has no time at the right edge.
- **A plan with no changes** (`plan-none-*`) prints no summary and asks nothing: `✓ b6m3 planned · no changes`, its time faint at the right edge, then `unchanged` with `40 units`. There's no next.
- **A plan with changes** ends on its summary and the offer (decision 34, `plan-offer-*`): `Apply k7f2's plan to acme-prod/production?`, then `a apply   q done`, or `a apply, then sign in   q done` where the plan deletes or replaces.
- **The offer withdrawn** (`plan-withdrawn-*`): the question answered `expired 15:02`, then `◷ k7f2 expired 15:02`, faint; `not applied` with `24 units` and its totals; `unchanged`. Next: `plan again to apply it`, then `terrace plan acme-prod/production`.
- **A run that expired unapproved** (`expired-*`): the question answered `expired 12:21`, then `◷ h3w8 expired 12:21 · not approved`; `not applied`; `unchanged`. Next: `plan again and ask again`, then `terrace apply acme-shared/shared`.
- **A run rejected** (decision 37, `rejected-*`): the question answered `rejected 14:10`, then `■ k7f2 rejected 14:10 by you`; `not applied`; `unchanged`. Next: `once it's changed, plan and ask again`, then `terrace apply acme-prod/production`.
- **A run cancelled** (`cancelled-*`; `cancel-*` from `terrace cancel`): `■ k7f2 cancelled 14:17 by you · round 1 of 2`, its time at the right edge; `applied` with `14 units` and its totals; `didn't run` with `9 units · cancelled before they started`; `not reached` with `data/etl · cancelled before round 2`; `unchanged`. Next: `what applied, and its log`, then `terrace show k7f2`; and `plan what's left and ask again`, then `terrace apply acme-prod/production`.

## The full-screen views

**What they share.** Home and the drill-down use the terminal's alternate screen, fill it, and leave the terminal as it was on exit. The library that draws them is the implementer's call. They draw from the same elements as the flow (marks, counts, change items), so a unit reads the same in both.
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

**The unit under the cursor.** Its name bold and its folder faint as a title (on two rows in a column, on one line below the columns). Then lines with faint labels in an 11-cell column:
- `tier`: `production`, then `apply and destroy need you` faint
- `applied`: `3d ago by n4p8 ✓`, the run that last applied it and how that run ended
- `drift`: `▲ aws_security_group.db`, then `found by k7f2 at 14:02` faint
- `in k7f2`: the unit's counts in a run that holds it, and `waits for you` yellow; then its changes, as change items, where rows allow
- `needs` and `needed by`: units, parted by faint commas

A line's second part joins it where there's room, goes under it where there are rows, and goes where there are neither.

**While it finds the units** (`home-finding-*`), home shows what discovery has found so far. The header's right side reads `⠋ finding units · 41 so far`, or `⠋ 41 so far` short of room, the spinner in the accent and the words faint. A rollup still growing says so (`2 accounts so far`, `25 units so far`), and a folder still being read has `⠋` after its count (`data 3 units ⠋`).

**Recent runs** (decision 29). Where rows are spare under the columns (and under the unit under the cursor, where it sits below them), home shows recent runs: a blank row, `recent runs` bold, then the rows `terrace runs` prints, newest first, in the form `runs` takes at that width (the one-line form at 108 and 173, the two-line form at 73, `home-idle-*`). The list reaches past today, so its rows aren't empty the morning after, while `terrace runs` keeps to today (decision 39). Runs from before today follow today's: their start reads as an age (`3d ago`) and their state leaves out its clock time (`done · 3 units affected`), as `home-173x53` draws them. Runs going or waiting are in the block at the top and aren't repeated. The list is cut to the room it has, its last row saying `▼ 4 more`. It's left out where there's less room than a blank row, the title and two runs (decision 31). The columns take the rows their longest list in the whole tree needs, or the rows the unit under the cursor takes beside them with up to four of its changes, whichever is more, so recent runs don't move as the cursor does. Where they show, the column rules stop at the columns' foot.

**The logins.** An account in a tier where a human approves, whose everyday credentials can delete, carries `▲` yellow after its name here, as `accounts` explains (decisions 30 and 39). `✓ acme-prod   ✓ acme-staging   ✗ acme-shared signed out; to sign in:`, `signed out; to sign in:` faint. Then the account's login command at column 3, cyan, alone on its line: `aws sso login --profile acme-shared`. Short of room the line reads `✓ 2 signed in   ✗ acme-shared signed out:`. With every account signed in, the line lists them and the command line goes (`home-signed-*`).

**Home's keys.** `↑↓ move   ←→ out, in   ⏎ open   / find   s show   w watch   p plan   a apply   q quit`. Short of room, `p`, `a`, `w`, `s` and `←→` go first, in that order.

**Home short of rows.** It gives way in this order (`home-138x15`): the blank row above the keys, the blank row above the logins, the column titles to one row each (a rollup only where it fits whole), the column headings. Then the lists scroll.

**Search (`/`; `search-*`).** `/` turns the columns into a tree of the units whose `folder/unit` matches the search, as a fuzzy match. The letters that match are bold in the accent. Rows:
- an account: its name bold, its tier faint, and its rollup: `40 units · 4 match · ▲1 · ? k7f2`, or `no match` faint
- a folder with a match: `├─ api · eu-west-1`, then `8 units · ▲1`
- a matching unit: `│  ├─ database`, then its tier, its last apply, the run that applied it, `▲ drift` yellow, and `? k7f2 +1 ~2 ±1` for a run that holds it
- `└─ 7 more` for a folder's other units, and `└─ 4 more folders` for an account's other folders

The guides are faint. From 100 columns the tree shows tier, applied, by and flags. From 70, applied and flags. Below 70, flags alone, and the rollup leaves out the unit count. From 160, the tree keeps the form it has at 108 columns, and the unit under the cursor shows beside it. Under the tree, the search: `/` bold in the accent, the text bold, the cursor a reversed cell, and on the right `7 of 63 units match · esc clears` (`esc` bold in the accent), or `7 match · esc clears`. Short of rows, search gives way in this order, each only as far as the tree needs to keep 10 rows: the blank row above the keys, the blank row above the logins, the headings, the blank row above the search. Past that, the tree scrolls with `▼ 15 more below`. Esc clears the search and goes back to the columns.

**The drill-down (`show`; `unit-*`, `resource-*`).** Three levels: a run's summary, a unit's changes, one resource. Enter goes down, Esc goes back, and Esc at the top leaves: to the question or the live block when it was opened from a run, else to the shell.
- **The header**: ` terrace ─ show k7f2 api/database`, with `eu-west-1 · k7f2` on the right. On the next line: `apply acme-prod/production · waits for your click and sign-in · expires in 52m`, the state yellow and the expiry faint, wrapping as whole groups. On a terminal under 20 rows, that line joins the header where it fits (`unit-138x15`).
- **The box**: faint, the full width, from the row after a blank row (straight under the header when short) to the row above the breadcrumbs. Its title is centred on its top edge: ` changes · api/database [4 resources] `, the level's name bold in the accent, the unit bold, the count faint. A blank row opens the inside, except when short. What's below the box's foot is said at the right of its bottom edge, faint: ` ▼ 18 more ─┘`.
- **The breadcrumbs**, at column 2 on the row under the box: `k7f2 › api/database › changes`, the last bold, the rest faint, `›` faint. On the right, faint: `unit 3 of 24 in k7f2`, or `3 of 24`, or nothing.
- **The key line** on the last row.

**A unit's changes.** Each resource opens on `± aws_db_instance.main  replace · ✖ holds data`: the mark and the verb in the kind's colour, the address bold, a flag after ` · `. Then each attribute that changes, its name at column 6 and its value from column 28:
- old to new: `"15.4" → "16.1"`, the old red, the arrow faint, the new green, and why three spaces on, red (`forces replacement`)
- a set's members: one removed is red with why in yellow (`added outside terrace`); one kept is faint with `unchanged`
- a JSON value: `policy`, then `JSON · 3 lines change` faint, then the document from column 10, each removed line red with `-` at column 8, each added line green with `+`, the rest faint
- `· 6 more known only after apply`, faint

Below 70 columns, each old and new value stacks under its attribute's name: `- "15.4"` red and `+ "16.1"` green, with why beside the name. Keys: `↑↓ scroll   ⏎ resource   esc back   l log   n next unit   a approve   q quit`. Short of room, `l`, `n`, `↑↓` and `⏎` go first.

**One resource.** Titled ` aws_db_instance.main · api/database [28 attributes] `, or ` aws_db_instance.main ` where that doesn't fit. It opens on `± replace · ✖ holds data · 2 change, 6 known only after apply, 20 unchanged`, on two lines where it doesn't fit on one. Then:
- **From 90 columns,** where the before column gets 30 cells: faint headings `attribute`, `before`, `after`, then each attribute that changes: `~`, its name, the before value red, the after value green or `known after apply` faint, and why red. A long before value wraps in its column after a space, `.`, `:`, `/` or `-`.
- **Below 90,** each attribute's name, with why or `known after apply` beside it, then `- before` red and `+ after` green stacked under it.
- Then `20 unchanged` faint, and each attribute that doesn't change with its value faint. A masked value reads `(sensitive)`, yellow.

Keys: `↑↓ scroll   esc back   n next resource   l log   a approve   q quit`. Short of room, `l`, `n` and `↑↓` go first. The breadcrumb's right side reads `resource 1 of 4 in api/database`, or `1 of 4`, or nothing. Short of room, the header's right side keeps only the code (`resource-138x15`).

**The summary** (`show-summary-*`). The level `show <code>` opens at. The box, titled ` summary · k7f2 [24 units] `, holds the run's summary as the flow prints it, from the flags down; the view's header carries what the summary's header and line say. The cursor moves over the rows that open something: a flag or a destroyed resource opens the resource, a unit its changes. Keys: `↑↓ move   ⏎ open   l log   a approve   q quit`. The breadcrumbs read `k7f2 › summary`.

**The log** (`show-log-*`; `show <code> --log`, or `l` at any level). The header reads `show k7f2 log`, and the box ` log · k7f2 [40 units] `. It holds each unit's log in run order: the unit's name bold, the time it started faint at the right edge, then its lines verbatim behind a faint `┃`, wrapping with every character kept. Keys: `↑↓ scroll   n next unit   esc back   q quit`. The breadcrumbs read `k7f2 › log`, with `unit 1 of 40` or `1 of 40` on the right.

**`a approve` in the drill-down** shows while the run waits for approval, and approves it as the question's `a` does.

## The lists

**Runs (`runs-*`).** Today's runs, newest first. A row each: the run's mark; its code bold at column 3; its verb at 9; its target at 17; its state, lined up after the longest target (yellow when waiting, red when failed, faint when expired or cancelled); the time it started, faint; who started it, faint (`agent`, `you`); and its changes, coloured by kind. It takes the first form that fits:
1. All on one line (`runs-138`).
2. All but the changes on one line (`runs-108`).
3. From 70 columns, two lines: the mark, code, verb and target, with the start time at the right edge; then `state · who · changes` under the target (`runs-73`).
4. Below 70, three lines: the mark, code and verb, with the start time at the right edge; the target at column 3; then `state · who · changes` at column 3 (`runs-52`).

A blank row, then `7 runs today`, faint. With none today (`runs-empty-*`): `no runs today`, faint, then at column 3 `last run k7f2 · apply acme-prod/production · ✓ done 19h ago`, the code bold and `last run` faint, wrapping as whole groups.

**Accounts (`accounts-*`).** A row per account: `✓` green or `✗` red; the account bold at column 3; its id faint; `signed in · 6h 49m left` in the normal ink, or `signed out · expired 13:02` red; then its environment and, faint, `40 units`, where they fit. Under a signed-out account: `to sign in:` faint at column 3, then its login command at column 5, cyan, alone on its line. Below 70 columns, the id goes to the right edge of the account's row, and `state · environment · units` goes under it at column 3.

**The delete sign-in and write access** (decision 30, `accounts-delete-*`). Under each account, at column 3, a row for its delete sign-in: `delete sign-in` faint, `acme-prod-delete`, then `set up` faint, or `not set up` yellow. Under one not set up, `to set it up, add to ~/.aws/config:` faint at column 3, then the profile at column 5, cyan, a line each: `[profile acme-shared-delete]`, `sso_session = acme`, `sso_account_id = 777788889999`, `sso_role_name = DeleteAccess`. It's read from the AWS config and never starts a sign-in. The write-access check covers every account in a tier where a human approves, not only production, since that's where the gate holds (decision 39, widening 30). Above the accounts, for each such account whose everyday credentials can delete, a `▲` yellow line: `acme-prod: your everyday credentials can delete here, so the agent could delete without your sign-in`, then, faint, the fix, naming the account's tier: `give them read-only and an apply role that can't delete in production`. terrace checks by asking AWS whether the everyday role is allowed a few delete actions: read-only, at most once a day, the answer kept until then. Where it isn't allowed to ask, the line reads `acme-shared: can't check whether your everyday credentials can delete`, faint, behind a cyan `·`. The warning informs and never blocks a run.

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

**The accent** (decision 27) is blue: `#62A3FB` on a dark background, `#296BBD` on a light one. It's in 24-bit where `COLORTERM` is `truecolor` or `24bit`, as xterm-256 colours 75 and 25 where `TERM` says 256, and as the terminal's blue otherwise. It marks `terrace` in the header, spinners, the bar's done part, `◆`, keys, the cursor's `▌`, the open folder's `›`, the letters a search matches, and the drill-down's level name. It never carries a meaning alone: every state has its mark.

**Dark or light.** Before it draws, terrace asks the terminal its background (OSC 11), followed by a device-attributes query (DA1) that every terminal answers, with the terminal in raw mode for up to 150 ms. Answers that come late are read and dropped. With no answer it reads `COLORFGBG`, and with neither it takes the dark shade. It never asks when output isn't a terminal or the process is in the background.

**The band.** The cursor's band is the accent mixed into the terminal's background, 22% accent (`#394C69` on Nordfox, `#C9D4E3` on Dayfox). It's drawn only where the terminal answered OSC 11 and has 256 colours or more; at 256 it's the nearest 256-colour. Otherwise there's no band, and `▌` marks the row alone.

**`NO_COLOR`** removes colour, bold, faint and reversed cells, and the marks carry the meaning. The live region and the full-screen views still move the cursor. `FORCE_COLOR` turns colour on where output isn't a terminal, still with no live region.

**The frames** draw on Nordfox, Lee's Ghostty theme, and on Dayfox for its light sibling. Each of the four accent values clears 4.5 : 1 on the common backgrounds of its kind (decision 27).

## Width

**The forms.**

| Width | Views in the flow | Full-screen views |
|---|---|---|
| 120 and up | drawn at 120 | home: four columns from 160; search: the unit under the cursor beside the tree from 160 |
| 90 to 119 | the full form | home: three columns from 100; search: tier, applied, by and flags from 100; a resource's before and after side by side |
| 70 to 89 | the provider's prefix goes from change items; `+3` for `+3 more`; the need takes its own line; the totals lose their right side; the reason leaves destroyed or replaced | home: two columns, the unit under the cursor below; search: applied and flags; a resource's values stacked |
| 52 to 69 | a unit's changes, a rollup's names, a round-2 unit's words and a running unit's output go under the name; a flag's unit goes under it; the accounts' and runs' rows take more lines | home: one column, titled by a breadcrumb; search: flags alone; a unit's values stacked |
| below 52 | drawn at 52, with no live region | drawn as at 52 |

**What wraps.** Flag details, the agent's note, the sign-in's words, meta lines (as whole ` · `-parted groups), the close's values (under themselves), and the tools' own output (every character kept). Long values in the drill-down wrap in their column.

**What's cut.** A running unit's output line, from the end. Change items, as under Rows. Titles that don't fit. A name is cut only where its row has no room left, with `…`; a path is cut from the start, keeping its last folders (`…/web/cdn`).

**What's never cut or wrapped.** Commands, links and codes, each alone on its line. A link too wide for the line gives way to its base form.

**Text shown verbatim** (the tools' output, the agent's note, values and names) can't move the cursor: a tab goes to the next 8-column stop, a carriage return before a line break is dropped, an escape sequence is removed, and any other control character shows as its Unicode picture (`␛`, `␍`). This is for display only; the log keeps the bytes.

## Per command

Every command in `docs/design.md` §4.7, and the frames that draw it.

| Command | How it draws | Frames | `--json` |
|---|---|---|---|
| `terrace` | full screen: home, and search behind `/` | `home-*`, `home-idle-*`, `home-finding-*`, `home-signed-*`, `search-*` | — |
| `plan <target>` | in the flow: the run live, then the summary and the offer, or the close | `plan-*` for its live block; `plan-offer-*`, `plan-none-*`, `plan-withdrawn-*` | starts the run, returns its code |
| `apply <target>` | in the flow: plan live, summary, question, sign-in, apply live, rounds, close | `plan-*`, `summary-*`, `summary-click-*`, `signin-*`, `signin-done-*`, `signin-expired-*`, `apply-*`, `round2-plan-*`, `done-*`, `one-round-*`, `failure-*`, `expired-*`, `rejected-*`, `ctrlc-*`, `cancelled-*`, `detached-*`, `detached-waiting-*`, `short-*`, `run-*`; with no approval, `apply-free-*` | starts the run, returns its code; the run waits for approval |
| `destroy <target>` | in the flow, as apply | `destroy-*`, then as apply | as apply |
| `output <target>` | a list | `output-*` | the outputs |
| `watch [code]` | in the flow: the run as `apply` draws it; with none going, it waits | as apply, `watch-join-*`, and `idle-*` | — |
| `wait <code>` | the agent's; draws nothing | — | blocks until the run ends or needs approval |
| `show <code> [unit \| address] [--log]` | full screen: the drill-down | `show-summary-*`, `unit-*`, `resource-*`, `show-log-*` | the summary, or one unit's changes |
| `runs` | a list | `runs-*`, `runs-empty-*` | the same runs |
| `note <code> "…"` | the agent's; one line | `note-*` | — |
| `approve <code>` | a question, in the flow | `approve-*`; to the agent, `approved-click-*`, `approved-signin-*` | blocked |
| `cancel <code>` | the run's close | `cancel-*` | the same |
| `accounts` | a list | `accounts-*`, `accounts-delete-*` | the same accounts |
| `ls [path]` | a list | `ls-*` | the same units |

**`terrace`.** Home, full screen (see The full-screen views). `⏎` and `→` open, `←` goes out, `/` searches. `s` opens `show` for the run that holds what's under the cursor, `w` follows it, and `p` and `a` start a plan or an apply of what's under the cursor, which then draws in the flow.

**`plan <target>`.** The header (`plan acme-prod/production`), a blank row, then `started 14:00 by you · tier production · 40 units`, and the live block as `plan-*` draws it, units with changes settling above. When planning ends, the summary prints. A plan with changes, in a terminal, then offers to apply its own saved plan (decision 34): `Apply k7f2's plan to acme-prod/production?` with `a apply` and `q done`, no default. The approval is the tier's, as for `apply`: pressing `a` is the click, and a plan that deletes or replaces goes on to the sign-in, its key reading `a apply, then sign in`. It applies the plan files the summary came from, with no second plan. The offer lasts until the plan expires; after that it's withdrawn, and next says to plan again. A plan with no changes asks nothing, prints no summary, and closes with `✓ b6m3 planned · no changes`. A plan started with `--json` never asks; `watch` on it shows the offer, since the person watching is who'd approve it. The closes are under The close (`plan-offer-*`, `plan-none-*`, `plan-withdrawn-*`).

**`apply <target>`** in a tier that needs a human: the plan as above, then the summary and the question, the sign-in where the plan deletes or replaces, then the apply. The apply opens on `approved 14:11 · round 1 of 2 · 24 units to apply · 16 unchanged`, the unchanged part faint, then its live block, as `apply-*` draws it. A run with one round leaves the round out. Rounds after the first ask again in the same flow (`done-*`). The close follows: `done-*` or `failure-*`. In a tier that allows it, there's no plan phase and no question: Terragrunt plans as it applies (`docs/design.md` §7), and units settle as they apply (`apply-free-*`). A unit with changes settles as `✓`; one with none folds into `= 5 no changes`, as in a plan, and counts as applied, since nothing knows it has no changes until it has run.

**`destroy <target>`.** As apply, with the verb `destroy`, and its summary's amber destroys folded into one line (decision 35, `destroy-*`). Any destroy in a human tier needs the click and the sign-in (decision 20). The question reads `Destroy acme-staging/staging/data with r6d9?`.

**`output <target>`** (`output-*`). A list that prints and exits, its header naming the target with the region on the right: a unit at a time, its name bold, then each output's name in the normal ink at column 3 and its value faint, lined up after the longest name and wrapping under itself after a `.`, `:` or `/`. Below 70 columns the value goes under its name at column 5. A masked value reads `(sensitive)`, yellow.

**`watch [code]`.** Follows a run as its starter's terminal draws it, from its header on, with every line settled so far. With no code (decision 33), it follows the run waiting for approval, else the newest running; when that run ends, or with none going, it waits for the next run in the repo, until Ctrl-C: `⠋ waiting for the next run in ~/infra`, the waiting time faint at the right edge, then `last run k7f2 · apply acme-prod/production · ✓ done 14:26` at column 3, and the key line `ctrl-c stop` (`idle-*`). Its keys answer the run's questions as `apply`'s do. Joining a run mid-apply (`watch-join-*`), it prints every line settled so far, each phase opening on the run's header (see The frame), then the live block.

**`wait <code>`.** The agent's. With `--json` it returns the run's state and summary when the run ends or needs approval. It draws nothing.

**`show <code>`.** The drill-down, opened at the summary; `show <code> <unit>` opens at the unit, `show <code> <address>` at the resource, and `show <code> --log` at the log (`show-summary-*`, `show-log-*`). After an apply it adds each unit's result, time and failure, and anything left unapplied. Not a terminal: the level as lines (see Scope).

**`runs`** and **`accounts`.** As under The lists.

**`note <code> "…"`** (`note-*`). The agent's. It prints one line saying the note is attached: `✓ note attached to k7f2 at 14:04 · it shows in watch and at approval`, the second part faint, wrapping as a whole. The note shows in `watch` and at approval, labelled as the agent's.

**`approve <code>`** (`approve-*`). Run by a person in a terminal, it prints the run's summary under the run's own header and asks the question, then follows to the sign-in where one is needed. After a click-only approval it ends on next: `follow the apply`, then `terrace watch u3k9`. Run by the agent, it's refused unless Claude Code's prompt passed it (decision 20). After a Yes on that prompt, it returns to the agent `approved; u3k9 is applying: terrace watch u3k9` for a click-only run (`approved-click-*`), and `approved; waiting for the delete sign-in in the user's terminal: terrace watch k7f2` for a run that needs the sign-in (`approved-signin-*`), never the link or code (decision 36). It names the person as "the user", the agent's own word for them, since terrace knows no names (decision 39). The `approved-*` frames picture the agent's Bash call in Claude Code, which draws it, so they aren't golden frames.

**`cancel <code>`** (`cancel-*`). Its header reads `cancel k7f2`, with the run's verb and target on the right. It waits while the running units finish what they started (decision 39), then prints the run's close with `■`, as under The close.

**`ls [path]`** (`ls-*`). A list that prints and exits, `~/infra · 63 units` on the header's right: the folder tree under the path, as search draws it with no query, every folder open. Under faint headings `target`, `tier` and `applied`: each account bold with its tier and rollup; each folder with its count and drift; each unit with its tier, its last apply and the run that applied it, faint, then `▲ drift`, a run that holds it (`? k7f2 +1 ~2 ±1`, `⠋ planning in m3q9`) and `◌ excluded`. It takes search's forms at each width.

**The flags** `--with-deps`, `--local` and `--affected` are named on the run's start line after its tier (`apply-free-*`). With `--with-deps`, a unit outside the target is named from the folder the run's units share, as every unit then is: `platform/vpc` in a run of `acme-staging/staging/api`.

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
- **Flow frames** are whole runs: fixed events driven through a virtual terminal at the frame's width, its scrollback and screen compared. The virtual terminal applies CR, LF, CSI A, C and J, SGR and wrapping, and fails on anything else.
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

**The live region's writes.** By their exact bytes: the cursor-up count, the erase and the redraw; the cursor hidden while live and shown on exit; the height cap and the order the block gives way in; the erase and redraw around the drill-down; a resize between redraws.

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
- `tour`, a clip that leads the README: `terrace apply acme-prod/production` from the plan through the summary, `a`, the apply and round 2, to the close
- `home`, a still: `terrace` at 108 × 24
- `signin`, a clip: an apply that replaces, through `a` to the sign-in and the apply
- `failure`, a still: the failure switch on
- `show`, a clip: `show k7f2`, into a unit, into a resource
- `runs` and `accounts`, stills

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
- **Relative times in settled lines** (`expires 15:02, in 52m`) are as of when they printed. The compact summary leaves them out for that reason.
- **Glyph widths.** Emoji joined into one glyph count as two cells, as the Unicode width tables say. A terminal that draws them wider overflows a line of tool output that holds them.
- **No background answer.** A light terminal that answers neither OSC 11 nor `COLORFGBG` gets the dark shade, which reads less well on it, and no band.
- **Ctrl-Z, then `fg`.** Ctrl-Z erases the block and puts the terminal back before terrace stops, and `fg` draws the block again from where the shell left the cursor. Continued in the background (`bg`), terrace draws rows alone and reads no keys, and the keys don't come back once it's in the foreground again: Ctrl-C there is an interrupt, which detaches. Where nothing could continue it, as where terrace is a tmux pane's or an ssh session's first process, Ctrl-Z does nothing, as the system has it.
- **Claude Code's wrapping.** Claude Code wraps the compact summary and the one-line summary at its own width, and draws its prompt its own way, which can change.

## Build

The slices go in order as a stack of PRs, at spec level; the milestone plan comes later. Each slice is reviewed as it's ready, with its golden frames passing, the width sweep run, and its tapes recorded and checked by eye at Lee's sizes. The whole stack gets a stepped-up review before it's marked ready.

1. **The seam.** The run's events and their payloads, the queries, and the answers, written to and read from the run record. `--json` is built from them; its compact summary joins it in slice 4. A fake run plays the k7f2 and h3w8 worlds as fixed events, which every later slice draws from.
2. **The demo world and tapes,** beside slice 1: `world.sh`, `profile.sh`, `look.tape`, the record, finalize and review scripts, and the tapes, recording whatever terrace draws so far.
3. **The in-flow renderer and its live region:** colour depths, the accent's shades and the background query; the width forms; every flow element (header, rows, change items, rollups, progress, running units, the failure and its error, the close and next); the live region writer; plain output; the virtual terminal and the golden-frame harness. Its frames: `plan-*`, `apply-*`, `apply-free-*`, `round2-plan-*`, `short-*`, `ctrlc-*`, `detached-*`, `failure-*`, `idle-*`, `watch-join-*`.
4. **The summary and questions:** the summary, the question and its keys, answers, the sign-in, round 2, `approve`, and the compact and one-line summaries. Its frames: `summary-*`, `summary-click-*`, `destroy-*`, `plan-offer-*`, `plan-none-*`, `plan-withdrawn-*`, `signin-*`, `signin-done-*`, `signin-expired-*`, `done-*`, `one-round-*`, `expired-*`, `rejected-*`, `cancelled-*`, `detached-waiting-*`, `run-*`, `approve-*`, and the text goldens with `approved-*`.
5. **The full-screen views:** home with its recent runs, search, the drill-down at all three levels and the log, the band, and the capture tool with its fixtures. Its frames: `home-*`, `home-idle-*`, `home-finding-*`, `home-signed-*`, `search-*`, `show-summary-*`, `unit-*`, `resource-*`, `show-log-*`.
6. **The lists:** `runs`, `accounts`, `ls` and `output`, with `cancel`'s and `note`'s lines. Its frames: `runs-*`, `runs-empty-*`, `accounts-*`, `accounts-delete-*`, `ls-*`, `output-*`, `cancel-*`, `note-*`.

Slices 1 and 2 run in parallel. Slice 3 needs 1. Slices 4, 5 and 6 run in parallel once 3 lands. Home's recent runs take their rows from slice 6, so that part of slice 5 lands after 6. The last slice puts the art in the README.

## Open for Lee

Nothing is open.
