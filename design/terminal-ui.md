# terrace terminal UI

**Status: draft, before the looks.** This doc lists the screens Paper draws for each look, the rules every look keeps, and the questions Lee settles before the drawing starts. After Lee picks a look, it becomes the full spec: frame, marks, live region, questions, failure, close, colour, width, each command, testing, pictures and build.

The content comes from the design: the commands and a run's life (`docs/design.md` §4.7), approval (§6 and §7), and plan summaries (§8).

## Rules every look keeps

- **The terminal is the only human surface.** It works over mosh from an iPad as well as at a desk.
- **Every layout reflows to the current width.** Lee's panes run from 73 to 173 columns and change with device and orientation. A phone is about 52.
- **Nothing opens unasked.** A run started elsewhere shows up when someone runs `terrace watch`; it never takes over a terminal.
- **The tools' own words.** OpenTofu and Terragrunt messages appear verbatim, behind a gutter of their own, so they never read as terrace's words.
- **Meaning never rests on colour alone.** Every state and every flag has its own mark. `NO_COLOR` turns colour off.
- **A command to copy sits alone on its line.** This covers `terrace watch k7f2`, the sign-in link and its code, and a login command. They're never cut and never wrapped.
- **Unit paths are shown relative to the target.** Full paths are long (account, environment, project, region, unit), so the target is named once in the header.
- **Machine mode (`--json`) never prompts and never draws.** Its shape belongs to the spec, not to this doc.

## Two kinds of view

Agreed with Lee on 16 November 2026, to be judged on the drawings (decision log 23):

- **Runs are drawn in place.** `plan`, `apply`, `destroy` and `watch`:
  - draw in the terminal's normal flow
  - redraw only a live region at the bottom as units progress
  - settle into the summary, which stays in the scrollback
  - ask for approval, when needed, as a question at the end of the run view
- **Navigation is full screen.** `terrace` (the home browser) and `terrace show` (the drill-down) use the terminal's alternate screen, so they can scroll and move between levels. Leaving one returns the terminal as it was.
- **Lists print and exit.** `runs`, `accounts` and `ls`.

## The screens each look draws

Every look draws the same screens, so they can be compared side by side:

1. **Home (`terrace`).** Runs in progress or waiting for approval at the top. Below them, the tree of targets, with each unit's tier, and a line for account logins.
2. **A plan running.** Units queued, planning and planned, with change counts as they land, a unit planned against mock outputs, a spinner, and elapsed time.
3. **A plan done, needing the click.** The summary from §8: header, totals, flags and units, then the approval question.
4. **A plan done, needing the click and the sign-in.** The same summary, plus the sign-in link and code, with the run waiting for them.
5. **An apply running, then done.** Each unit's result and time, and a close that says what changed.
6. **A failure.** One unit fails, with OpenTofu's message verbatim. The units that depended on it don't run, and the close says what applied and what didn't.
7. **Drill-down.** A unit's resources, with only the attributes that change, old to new. Then one resource, before and after.
8. **`terrace watch` with nothing running.** It waits on a spinner for the next run in the repo.
9. **`terrace runs` and `terrace accounts`.**
10. **Text outside the terminal.**
    - The compact summary the agent pastes into chat: plain text that reads well when Claude Code renders it.
    - The one-line summary shown in the approval prompt.

Screens 2 to 6 are drawn at about 80 and 120 columns, and at 52. The rest are drawn at 80 and 120.

## States and marks each look needs

The look decides the glyphs. The states are fixed.

- **A unit:** queued, planning, applying, no changes, planned with changes, waiting for the next round (planned against mock outputs), applied, failed, didn't run (a dependency failed), excluded.
- **A run:** running, waiting for approval, waiting for the sign-in, expired, cancelled, done, failed.
- **A change:** add, change, replace, destroy, import, move, removed from state.
- **A flag:** red, amber, note (§8).
- **Approval needed:** none, click, click and sign-in.

## Colour

Agreed with Lee on 16 November 2026 (decision log 26, which replaces 24): one accent of terrace's own over the terminal's colours, as Mint does, for the full-screen views too. terrace never paints a background.

- **Statuses use the terminal's own colours** (red, yellow, green), so the user's theme decides how they look against its own background.
- **One accent** for terrace's name, the live mark, keys and the cursor. It never carries meaning on its own: every state has its mark.
- **The accent has a shade for dark backgrounds and one for light,** chosen by asking the terminal its background (OSC 11), then `COLORFGBG`, then dark. Each shade clears 4.5:1 against the common backgrounds of its kind. It's truecolor where the terminal supports it, the nearest 256-colour otherwise.
- **The cursor row's band** in the full-screen views is mixed from the terminal's background, as agntc's is.
- **Names are bold, metadata dim.** `NO_COLOR` turns colour off.
- **The accent is blue** (decision log 27): `#62A3FB` on dark backgrounds, `#296BBD` on light, one hue. The nearest 256-colours are 75 and 25. Every one of the four clears 4.5:1 on the common backgrounds of its kind.
- **Where it's used:** terrace's name, the live spinner and progress bar, keys, and the cursor marker, with the cursor row's band a 22% tint of the accent over the terminal's background. Notes, imports and commands to copy use the terminal's cyan, and flags its yellow. Metadata, rules and borders are faint.

## Width

The proposal: the layout is as wide as the terminal, between 60 and 120 columns. That's wider than a tool that prints sentences needs, because unit lists and change counts use the room. Below 70 columns, a unit's detail moves to the line under its name. The full spec settles the rest once the look is picked.

## Testing and pictures

- **Golden frames.** Every screen in every state is kept as a `.txt` and `.ansi` frame, compared cell by cell for glyph, colours and bold. They're tested at 60, 80 and 120 columns and at Lee's pane sizes.
- **VHS.** A world built for the recordings: a small Terragrunt estate on local state with `terraform_data` resources, so plans, applies, a replacement and a failure all run offline. The tapes:
  - a tour clip
  - a plan
  - an approval
  - a failure
  - the drill-down

## Round one's picks

Round one drew alternatives for each job in Paper ("terrace · terminal look", page "round 1"; `design/paper/round1/`). Lee picked on 16 November 2026 (decision log 25):
- **Watching a run: 1B, the live block.** Only running units stay live, each with its last log line; finished units print above into the scrollback with their changes; a header carries the counts, elapsed time and an estimate. Marks for new output (◆) and gone quiet (◇).
- **The approval summary: 2.** Flags first, then totals, the destroyed-or-replaced block, one line per unit with the attributes that change named, the agent's note, and the question.
- **Browsing: 3A, Miller columns,** with folder rollups, and 3B's tree trimmed to a search behind `/`.
- **Drilling into a unit: 4A, the stack,** at full width, Enter down and Esc back, with breadcrumbs.
- **A failure: 5,** in 1B's style.

For round two: the run header counts units to apply, not all units ("10 of 24 applied", not "applying 26 of 40").

## Next

Round three drew every screen at every width in blue, and Lee signed it off on 17 November 2026 (decision log 28). This file becomes the full spec next.
