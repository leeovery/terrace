# Round 3 · every screen

Kept as history: the build's goldens are the record (decision 88).

Paper: "terrace · terminal look" (file `01M7JK4QYZ5RHAEYQ5N69YTJ1B`), page "FINAL · terminal look · signed off 2026-11-17" (`p-3-0`), first in the file.
`python3 round3.py p-3-0 01M7JK4QYZ5RHAEYQ5N69YTJ1B` draws every frame, reads each `.ansi` back, runs the width checks and writes the drawing jobs: `jobs/INDEX.txt` lists them, two frames a job, with the brief each takes (`jobs/BRIEF-nordfox.md`, `jobs/BRIEF-dayfox.md`). Without the ids it draws the frames and the preview only.

Every screen in `design/terminal-ui.md`, at every width, in the picked look: 1B's live block, 2's summary with the flags first, 3A's Miller columns with 3B's trimmed tree behind `/`, 4A's stack and 5's failure, in round two's blue (`#62A3FB` on Nordfox, `#296BBD` on Dayfox), with no ground painted and the cursor's band mixed 22% into the background. These are the frames meant to become the golden frames the build is held to.

## The rows

| Row | Screen | Command | Sizes |
|---|---|---|---|
| 0 | READ ME, with the marks legend for every state | | |
| 1 | home | `terrace` | 52×30, 73×36, 108×24, 138×15, 173×53 |
| 2 | search behind `/` | `terrace`, then `/ datab` | the same |
| 3 | a plan running | `terrace watch k7f2` | 52, 73, 108, 138 |
| 4 | the summary, click only | `terrace watch h3w8` | the same |
| 5 | the summary, click and sign-in | `terrace watch k7f2` | the same |
| 6 | the sign-in | `terrace watch k7f2` | the same |
| 7 | an apply running | `terrace watch k7f2` | the same |
| 8 | the apply done, round 2 included | `terrace watch k7f2` | the same |
| 9 | a failure | `terrace watch k7f2` | the same |
| 10 | drill-down, a unit | `terrace show k7f2 api/database` | 52×30, 73×36, 108×24, 138×15, 173×53 |
| 11 | drill-down, one resource | `terrace show k7f2 aws_db_instance.main` | the same |
| 12 | watch, nothing running | `terrace watch` | 52, 73, 108, 138 |
| 13 | runs | `terrace runs` | the same |
| 14 | accounts | `terrace accounts` | the same |
| 15 | the chat summary the agent writes | Claude Code | the same |
| 16 | the one-line summary in the approval prompt | Claude Code | the same |
| 17 | on a light terminal: home, the summary, an apply running | Dayfox | 108 |

Artboards are named by screen and size, as in "home · 138×15" or "a failure · 73". Flow views are as tall as what they print; full-screen views are the terminal's size.

## Widths

- **Flow views** (runs, summaries, the failure, the lists) take the terminal's width up to 120 columns and no more: at 138 they draw as at 120, so a record reads the same in any wide pane and a line stays short enough to read. Below 90 an address loses its provider's prefix and the summary's header takes two lines; below 70 a unit's detail moves to the line under its name.
- **Full-screen views** (home, search, the drill-down) fill the terminal, because a screen with its edges in the middle reads as broken:
  - home shows four columns from 160 (the accounts join), three from 100, two from 70 with the unit under the cursor below them, and one below 70, titled by a breadcrumb.
  - search shows the unit under the cursor beside the tree from 160; below 100 it shows fewer columns, and at 52 only the flags.
  - the drill-down's box spans the width, and a resource's before and after sit side by side where the before column gets 30 cells (108 and up).
- **Short of rows**, a full-screen view gives way in order: the blank row above the keys, the one above the logins, the column titles to one row, the column headings; then the list scrolls and says how many more (`▼ 3 more`). At 138×15 home keeps five units, search five tree rows, and the drill-down's header folds to one line (the resource view drops the region).
- `round3.py`'s `check` reads every frame back from its `.ansi` and runs termgrid's sweep on each, a flow view judged at 120: no line past its edge, no name cut short, no row out of view, nothing drawn twice.

## The world

Round one's: acme-prod, acme-staging and acme-shared, and k7f2, the agent's apply of acme-prod/production.
- k7f2 is planned at 14:02, gets Lee's click at 14:10 and his sign-in at 14:11, applies round 1 by 14:24, plans data/etl again, is approved at 14:25 and is done at 14:26. The failure is round 1 going the other way.
- h3w8 is the agent's apply of acme-shared/shared at 11:20. It needs only the click; nobody gives it, and it expires at 12:21. It carries a move, a resource removed from state, and a unit its exclude block leaves out.
- runs and accounts are at 14:11, with a run of each state: waiting, planning, done, expired, cancelled and failed. acme-shared's sign-in has expired.
- watch with nothing running is at 14:31.

Account ids are AWS's documentation examples.

## States round one didn't draw

| State | Mark | Where |
|---|---|---|
| excluded unit | `◌`, faint | the click-only summary |
| expired run | `◷`, faint | runs; the click-only summary |
| cancelled run | `■`, faint | runs |
| move | `→`, cyan, a note | the click-only summary |
| removed from state | `⊖`, cyan, a note | the click-only summary |
| waiting run | `?`, yellow bold | runs, home |

A move and a removal join the totals only when there are any; the five round one drew always show.

## Changes from earlier rounds

- The approval is at 14:11, after the sign-in, where round one had 14:09 before the click at 14:10.
- The failing RDS instance is `acme-prod-api`, the identifier the resource view shows, where round one's error had `acme-prod-api-pg16`.

## Questions for Lee

Drawn one way here; each is his to settle.
1. In a plan running, units with no changes fold into one `= 15 no changes` line, and units with changes print as they settle, which repeats the summary's lines below. Keep both?
2. Round 2 asks again in the same run's flow, compactly: its own short summary, its own question, then its apply. Is that the shape?
3. Should a move and a removal from state join the totals when there are any?
4. The summary keeps its "destroyed or replaced" line when there are none, saying "none". Keep the line, or drop it?
5. The sign-in: its wording, its keys (`r` reject, `d` details, `ctrl-c` detach), and the base link in place of the full one where the full one doesn't fit.
6. Does the agent paste the chat summary as plain text or in a code fence? It's drawn plain, ending on `terrace watch k7f2` in cyan.
7. The approval prompt is Claude Code's own; it's drawn as near as known.
8. At 173×53 home's columns have about 30 empty rows under them, and the drill-down's box ten or so. Show more there, such as recent runs on home, or leave the space?
9. Should accounts show the delete sign-in, or warn when the agent's session can write?

## How it draws

`round3.py` imports `round1.py` and `round2.py` and draws with their functions: round two's `wear` sets the look, and round one's world, items and counts are reused. It adds the two kinds of change round one didn't draw, a move and a removal from state, to round one's tables at run time only. Both earlier rounds come out byte for byte as before.

termgrid's `Round` takes each frame's theme, so the Dayfox row is drawn in the same pass. termgrid letters its jobs `a` to `z` and then runs into punctuation, so `round3.py` numbers them instead and writes `jobs/INDEX.txt`.

## In Paper

All 72 artboards are drawn from the jobs: the READ ME, 68 frames on Nordfox and 3 on Dayfox, laid out one row a screen, widths left to right. Each was checked row by row against its `rows.txt` with the tree summary, and by screenshot. Every row matched as drawn; none needed replacing. Signed off by Lee on 17 November 2026, with the defaults the frames draw (decision log 28). The page is renamed "FINAL · terminal look · signed off 2026-11-17", and rounds one and two are marked superseded. `round3.py` is the generator of record: a change to the look starts there, and its `frames/` are the golden frames the build is held to.

Changed since sign-off, in `round3.py`: the search tree's fold says `4 more folders` (decision 32), in `search-52x30`, `search-73x36`, `search-108x24` and `search-173x53`, `home-173x53` shows recent runs (decisions 29 and 31), and the sign-in shows decision 36's line, `enter only a code shown here, never one from chat`, under its code, in `signin-52`, `signin-73`, `signin-108` and `signin-138`. All nine are drawn again on round 4's page, now the second FINAL page, and their round-three versions were removed from this one, which holds 63 artboards: the READ ME and 62 frames. Its READ ME still lists the sign-in's row, whose frames are all on the second page now.

## Round 4 · the remaining screens

Paper: the same file, page "FINAL · terminal look · remaining screens · signed off 2026-11-17" (`p-4-0`), after round three's FINAL page and before the superseded rounds. `python3 round3.py --round4 p-4-0 01M7JK4QYZ5RHAEYQ5N69YTJ1B` writes its jobs to `../round4/jobs/`, numbered in `INDEX.txt`, with `BRIEF.md`; without `--round4` the ids are the FINAL page's, as before. Every run writes round 4's frames, chunks and preview to `../round4/` as well as every frame to `frames/`.

Every screen `design/terminal-ui.md` describes that round three didn't draw, in the signed-off look and round three's world, drawn by `round3.py` beside the signed-off screens, which come out byte for byte as before (the nine changed frames apart). Its READ ME artboard lists the rows and the decision each shows, and what the sign-off settled.

| Row | Screen | Frames | Sizes |
|---|---|---|---|
| 1 | a plan's close, the offer | `plan-offer-*` | 52, 73, 108 |
| 2 | a plan with no changes | `plan-none-*` | the same |
| 3 | the offer withdrawn | `plan-withdrawn-*` | the same |
| 4 | a destroy | `destroy-*` | the same |
| 5 | an apply that needs no approval, with `--with-deps --local --affected` | `apply-free-*` | the same |
| 6 | the sign-in, only a code shown here: round three's, changed | `signin-*` | 52, 73, 108, 138 |
| 7 | signed in | `signin-done-*` | the same |
| 8 | the sign-in's code expired | `signin-expired-*` | the same |
| 9 | a run expired | `expired-*` | the same |
| 10 | a run rejected | `rejected-*` | the same |
| 11 | Ctrl-C, detach or cancel | `ctrlc-*` | the same |
| 12 | a run cancelled | `cancelled-*` | the same |
| 13 | round 2 planning | `round2-plan-*` | the same |
| 14 | a run with one round | `one-round-*` | the same |
| 15 | the live block, short of rows | `short-*` | 138×15, 73×11, 73×10, 52×14, 52×10 |
| 16 | watch joining mid-apply | `watch-join-*` | 52, 73, 108 |
| 17 | one run, plan to close | `run-*` | the same |
| 18 | home, no run going | `home-idle-*` | 52×30, 73×36, 108×24, 138×15, 173×53 |
| 19 | home, finding units | `home-finding-*` | the same |
| 20 | home, every account signed in | `home-signed-*` | the same |
| 21 | home 173×53, with recent runs | `home-173x53` | 173×53 |
| 22 | search, folding into folders | `search-*` | 52×30, 73×36, 108×24, 173×53 |
| 23 | accounts, the delete sign-in | `accounts-delete-*` | 52, 73, 108 |
| 24 | drill-down, the summary | `show-summary-*` | 52×30, 73×36, 108×24, 138×15 |
| 25 | drill-down, the log | `show-log-*` | the same |
| 26 | ls | `ls-*` | 52, 73, 108 |
| 27 | output | `output-*` | the same |
| 28 | cancel | `cancel-*` | the same |
| 29 | note | `note-*` | the same |
| 30 | approve, in a terminal | `approve-*` | the same |
| 31 | approve's answer to the agent, click only | `approved-click-*` | the same |
| 32 | approve's answer to the agent, with the sign-in | `approved-signin-*` | the same |
| 33 | runs, none today | `runs-empty-*` | the same |
| 34 | Ctrl-C, then detach | `detached-*` | the same |
| 35 | Ctrl-C at the question, then detach | `detached-waiting-*` | the same |

Views in the flow are drawn at 52, 73 and 108: at 138 they draw as at 120, so a 138 frame would only be a wider 120. Round three's `signin-*` keep their four widths, 138 among them, as round three drew them. The text frames for the agent aren't capped, so `round3.py` draws them at 138 too and keeps that frame only where its lines differ from 108's; none do. `note-108` and `approved-click-108` print one short line, which the sweep would call a wasted third: `ON_PURPOSE` lists them, and `check` fails if either stops drawing so.

**The world, carried on.** k7f2 is done at 14:26. p2g7 is Lee's apply of `acme-staging/staging/api` at 14:36, in staging, which applies without approval. b6m3 is Lee's plan of `acme-prod/production` at 14:45, with nothing left to change. r6d9 is the agent's destroy of `acme-staging/staging/data`, planned at 15:06, where a destroy needs the click and the sign-in. The offer, the rejection, the cancel, the detaches and the sign-in's states are k7f2 going other ways, as the failure is; the detach at the question is at 14:05, before the click. u3k9 is the morning's click-only apply, and h3w8 the run that expired. Home with no run going is at 14:31; home finding the units is at 14:10.

**The text check.** The tree summary's structure check counts rows and runs but passes a retyped character: one drawing agent wrote `15.02` for `15:02` and caught it only by eye. `../round4/check_text.py <frame> <tree.json>` holds every run of text in every row to its chunk, from `get_tree_summary` at depth 6 saved as JSON. The summary shows a Text node's first 60 characters, so a run longer than that is checked that far.

**In Paper.** All 116 artboards are drawn from the jobs: the READ ME, 106 new frames and the nine changed ones, one row a screen, widths left to right, each at its job line's place. Every frame passed the structure check and `check_text.py`, and was looked at by screenshot. One row needed replacing, the `15.02` above; every other row matched as drawn. A frame's tree summary past about 46,000 characters is cut short by the tool's output limit, so `run-52`'s last chunk was checked on its own with `get_tree_summary` on that chunk.

Signed off by Lee on 17 November 2026 (decision 39), and the page renamed "FINAL · terminal look · remaining screens · signed off 2026-11-17". Its frames are golden frames, as round three's are, and round three's versions of the nine changed frames were removed from the first FINAL page, so each frame has one version in Paper. The three `detached-*` frames, decision 39's answer for a detach, were drawn after the sign-off, in the last row. That row and the sign-off made the READ ME eight rows taller: its chunks were replaced from the generator, the artboard grew 160px, and every frame below it moved down 160px to its job line's place. The three `detached-waiting-*` frames, decision 40's answer for a detach while the run waits, were drawn after them, in a new last row. That row made the READ ME one row taller: its last four chunks were replaced and a fifth added from the generator, the artboard grew 20px, and every frame below it moved down 20px. Every artboard on the page is at its job line's place.
