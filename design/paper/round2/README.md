# Round 2 · the accent

Paper: "terrace · terminal look" (file `01M7JK4QYZ5RHAEYQ5N69YTJ1B`), page "round 2 · the accent" (`p-2-0`), placed before "round 1".
`python3 round2.py p-2-0 01M7JK4QYZ5RHAEYQ5N69YTJ1B` draws every frame and writes the drawing jobs, with a brief for each background (`jobs/BRIEF-nordfox.md`, `jobs/BRIEF-dayfox.md`).

Round one's picks, drawn as terrace draws under decision 26: the terminal's own colours, no ground painted, and one accent with a shade for dark backgrounds and one for light. The round chooses the accent from three candidates.

| Row | Frames | Accent shade | Background |
|---|---|---|---|
| 0 | READ ME | | Nordfox |
| 1 | 1B, 2, 3A, 4A | terracotta, dark | Nordfox |
| 2 | 1B, 2, 3A, 4A | terracotta, light | Dayfox |
| 3 | 1B, 2, 3A, 4A | blue, dark | Nordfox |
| 4 | 1B, 2, 3A, 4A | blue, light | Dayfox |
| 5 | 1B, 2, 3A, 4A | rose, dark | Nordfox |
| 6 | 1B, 2, 3A, 4A | rose, light | Dayfox |

Every frame is 108 columns: 1B 108×24, 2 108×54, 3A 108×21, 4A 108×41. Artboards are named `<accent> <shade> · <frame> · <what>`, as in "blue light · 3A · Miller columns".

## The candidates

Each pair shares one OKLCH hue and chroma; the lightness of each shade clears 4.5:1 on every background of its kind. Nordfox is the lightest of the dark backgrounds and Catppuccin Latte the darkest of the light ones, so they set the limits.

| Accent | Shade | Hex | OKLCH | Contrast | Nearest 256 |
|---|---|---|---|---|---|
| terracotta | dark | `#F58065` | 0.726 0.149 34 | Nordfox 4.85, Tokyo Night 6.64, Catppuccin Mocha 6.37, Solarized Dark 5.83, black 8.16 | 209 `#FF875F`, 5.28 |
| terracotta | light | `#B6462E` | 0.542 0.151 34 | Dayfox 4.83, white 5.38, Solarized Light 4.99, Catppuccin Latte 4.76 | 130 `#AF5F00`, 4.16: under 4.5 |
| blue | dark | `#62A3FB` | 0.711 0.146 256 | Nordfox 4.85, Tokyo Night 6.63, Catppuccin Mocha 6.37, Solarized Dark 5.83, black 8.15 | 75 `#5FAFFF`, 5.39 |
| blue | light | `#296BBD` | 0.530 0.145 256 | Dayfox 4.79, white 5.34, Solarized Light 4.95, Catppuccin Latte 4.72 | 25 `#005FAF`, 5.70 |
| rose | dark | `#F778A4` | 0.732 0.161 0 | Nordfox 4.86, Tokyo Night 6.66, Catppuccin Mocha 6.39, Solarized Dark 5.85, black 8.18 | 211 `#FF87AF`, 5.55 |
| rose | light | `#B63E6D` | 0.546 0.160 0 | Dayfox 4.84, white 5.39, Solarized Light 4.99, Catppuccin Latte 4.76 | 131 `#AF5F5F`, 4.02: under 4.5 |

The nearest 256 colour is agntc's `nearest256`, with its lowest ratio on the backgrounds of its kind. Where it falls under 4.5, the nearest that clear it are 160 `#D70000` or 124 `#AF0000` for light terracotta, both plain red, and 125 `#AF005F` for light rose.

The cursor row's band is the shade mixed into the background, 78% background, as agntc's is. Every band clears the floors (1.1:1 against the background, 4.5:1 for text on it):

| Accent | Nordfox band | Dayfox band |
|---|---|---|
| terracotta | `#5A4548`: 1.42, text 5.60 | `#E8CCC4`: 1.36, text 8.20 |
| blue | `#394C69`: 1.43, text 5.53 | `#C9D4E3`: 1.35, text 8.28 |
| rose | `#5A4356`: 1.41, text 5.62 | `#E8CAD2`: 1.37, text 8.16 |

## What each candidate meets

Measured as OKLab distance from each theme's own ANSI colours. As a rough guide, small text in two colours under 0.05 apart is hard to tell apart, and over 0.15 apart they're plainly different.
- **Terracotta** sits between red and yellow. Light themes darken their yellow towards orange to make it readable, and Dayfox's yellow is `#AC5402`, 0.049 from light terracotta (its red is 0.077 away), so on Dayfox the accent reads as the yellow status and the yellow marks (`▲`, `◇`, `?`) read as terrace's own. On Tokyo Night and Catppuccin Mocha the dark shade is 0.065 and 0.083 from their red. Drawn, its keys read as one more warm status colour beside the red counts on both backgrounds. In 256 colours the light shade has nowhere to go: its nearest is an orange-brown under 4.5, and what clears 4.5 is red.
- **Blue** is at least 0.22 from every red and yellow. Its nearest colour is the terminal's own blue, which terrace leaves unused, and it stays 0.11 or more from the cyan terrace uses for notes and commands.
- **Rose** is 0.03 to 0.04 from Tokyo Night's and Catppuccin Mocha's red, which are rose themselves. On Nordfox and Dayfox it stands 0.09 to 0.14 from red. It's 0.17 or more from violet (agntc's `#A78BFA`), and 0.06 from Solarized Light's magenta, which terrace leaves unused.

## The look, mapped from round one

Round one drew in Nord's theme tokens. Round two keeps each style's role:

| Round one | Round two |
|---|---|
| `accent.primary`: terrace's name, the spinner, new output (`◆`), the progress bar, the open folder's `›` in 3A, the stack's title in 4A | the accent |
| `accent.key`: keys and the cursor's `▌` | the accent, bold |
| `bg.selection`: the cursor row | the band |
| `state.positive`, `accent.attention`, `state.destructive` | the terminal's green, yellow and red |
| `accent.mode`: notes, imports, round 2, commands to copy | the terminal's cyan |
| `text.primary` bold: names | bold |
| `text.secondary`, `text.tertiary` (the tools' own words) | the terminal's foreground |
| `text.muted`, `text.subtle`, `text.faint`, `border` | faint (SGR 2) |
| `bg.attention` behind the approval question and the waiting run; `bg.subtle` behind the open folder | nothing: terrace paints no ground of its own |
| breadcrumbs on `bg.subtle` and `bg.selection` | faint crumbs, the current one bold, parted by a faint `›` |

## Changes from round one

- The run counts units applied of the units it applies: "10 of 24 applied", where round one had "applying 26 of 40". The running, queued and round-two counts after it now add up to 24.
- The other run in the browser reads "4 of 6 planned", in the same shape.

## How it draws

`round2.py` imports `round1.py` and draws its frames with round one's functions. `wear` sets `round1.STYLES` and its three ground colours before each row; 1B's count row and 4A's breadcrumbs are drawn again over round one's frames. `round1.py` is unchanged, and its frames come out byte for byte as before.

termgrid's `Round` draws every frame in one theme, so `round2.py` writes its own frames, chunks, jobs and preview with termgrid's functions, each frame in its own theme. It draws a light theme's title bar from its background, as termgrid takes the bar from ANSI black, which is dark on a light theme.

Every frame was drawn into Paper by the jobs, checked row by row against `rows.txt` and by screenshot. No accent is picked yet.

Not drawn this round: 2 at 73 columns, 3B's search and 5, the failure. They take the same look.

Chosen by Lee, 16 November 2026: blue.
