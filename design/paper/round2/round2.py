#!/usr/bin/env python3
"""terrace, round 2: the accent.

    python3 round2.py [page id] [file id]

Draws round one's picks (1B, 2 at 108 columns, 3A, 4A) as terrace draws now:
the terminal's own colours, no ground painted, and one accent of terrace's own.
Each of three candidate accents is drawn twice, its dark shade on Nordfox and
its light shade on Dayfox, a row each. Writes, beside this script, frames/
(.txt and .ansi), paper/ (the chunks Paper takes) and preview.html; with a page
and file id, jobs/ to draw them into Paper, with a drawing brief per
background. Then it reads each .ansi back and holds it to its canvas, runs the
width checks, and checks every accent's contrast.

The screens come from round1.py's drawing functions, dressed in this round's
styles (wear), with the rows this round changes drawn again over them.
"""
import math
import os
import sys
from typing import NamedTuple

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(HERE, '..'))
sys.path.insert(0, os.path.join(HERE, '..', 'round1'))
import termgrid as tg  # noqa: E402
import round1 as r1  # noqa: E402

# ---------------------------------------------------------------- the backgrounds

# Lee's Ghostty theme, and its light sibling, as Ghostty ships them.
NORDFOX = tg.NORDFOX
DAYFOX = tg.Theme('Dayfox', '#F6F2EE', '#3D2B5A', [
    '#352C24', '#A5222F', '#396847', '#AC5402', '#2848A9', '#6E33CE', '#287980', '#BFB6AE',
    '#534C45', '#B3434E', '#577F63', '#B86E28', '#4863B6', '#8452D5', '#488D93', '#F4ECE6'],
    selection='#E7D2BE')

# Each shade is checked against the common backgrounds of its kind.
DARK = {'Nordfox': '#2E3440', 'Tokyo Night': '#1A1B26', 'Catppuccin Mocha': '#1E1E2E',
        'Solarized Dark': '#002B36', 'black': '#000000'}
LIGHT = {'Dayfox': '#F6F2EE', 'white': '#FFFFFF', 'Solarized Light': '#FDF6E3',
         'Catppuccin Latte': '#EFF1F5'}
FLOOR = 4.5  # text on its ground

# ---------------------------------------------------------------- the candidates


class Accent(NamedTuple):
    name: str
    dark: str   # for dark backgrounds
    light: str  # for light backgrounds


# Each pair shares one OKLCH hue and chroma, so the two read as one colour; the
# lightness of each is set to clear 4.5:1 on every background of its kind, with
# a little to spare (Nordfox is the lightest dark one, Catppuccin Latte the
# darkest light one). Terracotta is hue 34, between the statuses' red and
# yellow; blue 256; rose 0, warm of pink and well clear of violet (agntc's,
# hue 294).
ACCENTS = [
    Accent('terracotta', '#F58065', '#B6462E'),
    Accent('blue', '#62A3FB', '#296BBD'),
    Accent('rose', '#F778A4', '#B63E6D'),
]

# The cursor row's band: the accent mixed into the terminal's background, as
# agntc's is, this much of it the background.
BAND_BACKGROUND_SHARE = 0.78

# ---------------------------------------------------------------- colour maths


def _linear(v):
    v /= 255
    return v / 12.92 if v <= 0.04045 else ((v + 0.055) / 1.055) ** 2.4


def luminance(c):
    r, g, b = (_linear(v) for v in tg.hx(c))
    return 0.2126 * r + 0.7152 * g + 0.0722 * b


def contrast(a, b):
    hi, lo = sorted((luminance(a), luminance(b)), reverse=True)
    return (hi + 0.05) / (lo + 0.05)


def oklch(c):
    """A colour's OKLCH lightness, chroma and hue."""
    r, g, b = (_linear(v) for v in tg.hx(c))
    l = (0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b) ** (1 / 3)
    m = (0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b) ** (1 / 3)
    s = (0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b) ** (1 / 3)
    L = 0.2104542553 * l + 0.7936177850 * m - 0.0040720468 * s
    A = 1.9779984951 * l - 2.4285922050 * m + 0.4505937099 * s
    B = 0.0259040371 * l + 0.7827717662 * m - 0.8086757660 * s
    return L, math.hypot(A, B), math.degrees(math.atan2(B, A)) % 360


def nearest256(c):
    """The xterm-256 colour nearest c, from the cube and the grey ramp, never
    the first sixteen: agntc's nearest256, so terrace falls back as agntc does."""
    rgb = tg.hx(c)
    steps = [0 if v < 48 else 1 if v < 115 else (v - 35) // 40 for v in rgb]
    cube = [0 if s == 0 else 55 + 40 * s for s in steps]
    grey_step = min(23, max(0, round((sum(rgb) / 3 - 8) / 10)))
    grey = 8 + 10 * grey_step
    far = lambda a, b: sum((p - q) ** 2 for p, q in zip(a, b))  # noqa: E731
    if far(rgb, cube) <= far(rgb, [grey] * 3):
        return 16 + 36 * steps[0] + 6 * steps[1] + steps[2]
    return 232 + grey_step


def hex256(n):
    return DAYFOX.hex(f'256:{n}')


def band(accent, theme):
    return tg.mix(accent, theme.background, BAND_BACKGROUND_SHARE)


# ---------------------------------------------------------------- the look


def styles(accent):
    """Round one's styles, by name, in this round's look. The accent keeps what
    round one gave its accent and its keys; the statuses take the terminal's
    green, yellow and red; notes and commands to copy its cyan; names are bold
    and everything quieter is faint. No style paints a ground."""
    plain, bold, faint = tg.pen(), tg.pen(bold=True), tg.pen(faint=True)
    return {
        'canvas': plain,
        'text': plain,
        'bold': bold,
        'dim': faint,           # metadata: times, counts, reasons
        'subtle': faint,        # what's still to come, or unchanged
        'faint': faint,         # separators and tree guides
        'tool': plain,          # the tools' own words
        'sel': bold,            # the name on the cursor row, over the band
        'accent': tg.pen(accent),
        'accent.bold': tg.pen(accent, bold=True),
        'key': tg.pen(accent, bold=True),
        'note': tg.pen('cyan'),
        'cmd': tg.pen('cyan'),
        'warn': tg.pen('yellow'),
        'warn.bold': tg.pen('yellow', bold=True),
        'good': tg.pen('green'),
        'bad': tg.pen('red'),
        'bad.bold': tg.pen('red', bold=True),
        'rule': faint,          # rules, boxes, gutters
        'crumb': bold,          # the breadcrumb you're on
        'crumb.dim': faint,     # the ones above it
        'field': bold,
        'cursor': tg.pen(reverse=True),
    }


def wear(accent, theme):
    """Dress round one's drawing functions in this round's look. They draw in
    round1.STYLES and paint three grounds, read as each frame is drawn: the
    cursor row's becomes the band, and the other two, attention and an open
    folder's, go, as terrace paints no ground of its own."""
    r1.STYLES = styles(accent)
    r1.SELECTION = band(accent, theme)
    r1.ATTENTION = r1.SUBTLE = 'default'


# The other run in the browser counts as the run header does: units done of
# the units it acts on.
r1.OTHER = r1.OTHER[:3] + ('agent · 4 of 6 planned',) + r1.OTHER[4:]

# ---------------------------------------------------------------- the screens


def progress(c, y):
    """The run's count: units applied of the units it applies, a bar, what's
    running, queued and waiting, its time and the estimate."""
    applied, total = len(r1.APPLIED), len(r1.PLAN)
    assert applied + len(r1.RUNNING) + len(r1.QUEUED) + len(r1.ROUND2) == total
    x = c.run(1, y, [(f'{applied} of {total}', 'bold'), (' applied', None), ('  ', None)])
    r1.rule_bar(c, x, y, 20, applied / total)
    c.run(x + 22, y, [(f'{len(r1.RUNNING)} running', None), (' · ', 'faint'), (f'{len(r1.QUEUED)} queued', None),
                      (' · ', 'faint'), (f'{len(r1.ROUND2)} for round 2', None)])
    c.right(c.width - 1, y, [(r1.ELAPSED, None), (' · ', 'faint'), (r1.ESTIMATE, 'dim')])


def block():
    """1B: round one's live block, its count drawn again."""
    c = r1.block()
    y = next(y for y in range(c.height) if c.text(y).startswith(' applying '))
    c.put(0, y, ' ' * c.width)
    progress(c, y)
    return c


def stack():
    """4A: round one's stack, its breadcrumbs parted by › where round one
    parted them by their grounds."""
    c = r1.stack()
    y = c.height - 2
    x = 1
    for crumb in (f' {r1.CODE} ', ' api/database '):
        x += len(crumb)
        assert c.cell(x, y)[0] == ' '
        c.put(x, y, '›', 'faint')
        x += 1
    return c


SCREENS = [  # (key, function, label, title)
    ('1b', block, '1B · the live block', f'terrace watch {r1.CODE}'),
    ('2', lambda: r1.digest(108), '2 · the approval summary', f'terrace apply {r1.TARGET}'),
    ('3a', r1.miller, '3A · Miller columns', 'terrace'),
    ('4a', stack, '4A · the drill-down stack', f'terrace show {r1.CODE} api/database'),
]

# ---------------------------------------------------------------- the READ ME


def ratio_parts(c, bg, at):
    """c's ratio on bg, right-aligned in at cells, and marked where it's
    under the floor."""
    r = contrast(c, bg)
    return [(f'{r:.2f}'.rjust(at), None)] if r >= FLOOR else [(f'{r:.2f}'.rjust(at), 'bad'), (' ✗', 'bad')]


def readme(w=108):
    """The round's READ ME, drawn on Nordfox: what it tests, the candidates with
    their ratios, what to compare, and the marks."""
    st = styles('default')
    for a in ACCENTS:
        st[a.name] = tg.pen(a.dark, bold=True)
    c = tg.Canvas(w, 46, st)
    y = 1

    def say(*lines, style=None):
        nonlocal y
        for line in lines:
            c.put(2, y, line, style)
            y += 1

    say('terrace · terminal look · round 2 · the accent', style='bold')
    y += 1
    say("Round one's picks, 1B, 2, 3A and 4A, drawn as terrace now draws: the terminal's own colours, no",
        'ground painted, and one accent of its own. Three candidates, each with a shade for dark backgrounds,',
        'drawn on Nordfox, and one for light, drawn on Dayfox. A row is a candidate on a background, a column',
        'a screen. Each pair shares a hue and chroma; its lightness clears 4.5:1 on the common backgrounds.')
    y += 1
    for title, shade, bgs, cols in (('Dark shades', 'dark', DARK, ['Nordfox', 'Tokyo Night', 'Mocha', 'Sol. Dark',
                                                                     'black']),
                                    ('Light shades', 'light', LIGHT, ['Dayfox', 'white', 'Sol. Light', 'Latte'])):
        c.put(2, y, title, 'bold')
        x = 22
        for name in cols:
            c.right(x + 13, y, [(name, 'dim')])
            x += 13
        c.put(x + 3, y, 'nearest 256', 'dim')
        y += 1
        for a in ACCENTS:
            hexa = getattr(a, shade)
            c.put(2, y, a.name, a.name)
            c.put(14, y, hexa, None)
            x = 22
            for bg in bgs.values():
                c.run(x, y, ratio_parts(hexa, bg, 13))
                x += 13
            n = nearest256(hexa)
            worst = min(contrast(hex256(n), bg) for bg in bgs.values())
            c.run(x + 3, y, [(f'{n:<4}', None), (hex256(n), 'dim'), ('  ', None)]
                  + (ratio_parts(hex256(n), min(bgs.values(), key=lambda bg: contrast(hex256(n), bg)), 4)))
            y += 1
        y += 1
    say("Each ratio is the shade as text on that background. Mocha and Latte are Catppuccin's, Sol. Solarized.",
        'The nearest 256 colour is shown with its lowest ratio on the backgrounds of its kind. Light terracotta',
        "and light rose fall under 4.5 there (✗); the nearest that clear it are 160 #D70000 or 124 #AF0000 for",
        'terracotta, both plain red, and 125 #AF005F for rose.', style='dim')
    y += 1
    c.put(2, y, 'What to compare', 'bold')
    y += 1
    c.run(2, y, [('terracotta', 'terracotta'), (' sits between the statuses\' red and yellow. On Dayfox its light shade is '
                                                'all but', None)])
    y += 1
    say("Dayfox's own yellow (#AC5402), so ▲ and ? read like terrace's keys; on Tokyo Night and Catppuccin",
        'Mocha its dark shade is close to their red.')
    c.run(2, y, [('blue', 'blue'), (' meets no status colour. It is near the terminal\'s own blue, which terrace '
                                    'leaves unused.', None)])
    y += 1
    c.run(2, y, [('rose', 'rose'), (' is close to the red of Tokyo Night and Catppuccin Mocha, whose reds are rose; '
                                    'on Nordfox', None)])
    y += 1
    say("and Dayfox it stands apart from red. It's well clear of violet.")
    y += 1
    c.put(2, y, 'The accent', 'bold')
    y += 1
    say("terrace's name, the spinner ⠋, new output ◆, keys, the cursor ▌ and its row's band (the accent mixed",
        "22% into the background), the progress bar, the open folder's › in 3A and the stack's title in 4A.",
        'The rest is the terminal\'s: green, yellow and red for statuses; cyan for notes, imports, round 2 and',
        'commands to copy; bold for names; faint for metadata, rules and separators. No ground is painted.',
        'The run counts units applied of units to apply: 10 of 24 applied.')
    y += 1
    c.put(2, y, 'Marks', 'bold')
    y += 1
    legend = [
        [('○', 'dim'), (' queued   ', None), ('⠋', None), (' applying   ', None), ('✓', 'good'), (' applied   ', None),
         ('✗', 'bad'), (' failed   ', None), ('↻', 'note'), (' round 2   ', None), ('?', 'warn.bold'), (' waits for you   ', None), ('◆', None),
         (' new output   ', None), ('◇', 'warn'), (' quiet', None)],
        [('+', 'good'), (' add   ', None), ('~', None), (' change   ', None), ('±', 'bad'), (' replace   ', None),
         ('-', 'bad'), (' destroy   ', None), ('←', 'note'), (' import      ', None), ('✖', 'bad'), (' red   ', None),
         ('▲', 'warn'), (' amber   ', None), ('·', 'note'), (' note   ', None), ('┃', 'dim'),
         (" the tools' own words", None)],
    ]
    for parts in legend:
        c.run(2, y, parts)
        y += 1
    return _crop(c, y + 1)


def _crop(c, h):
    out = tg.Canvas(c.width, h, c.styles)
    out.rows = [list(r) for r in c.rows[:h]]
    return out


# ---------------------------------------------------------------- writing it out


class Frame(NamedTuple):
    row: int
    key: str
    canvas: tg.Canvas
    name: str
    title: str
    theme: tg.Theme


GAP = 100  # px between artboards
STRIPES = '┃'


def bar_theme(theme):
    """The theme the title bar is drawn in. termgrid takes the bar from ANSI
    black, a dark bar on a light theme; a light theme's bar is its background
    a shade towards its ink."""
    if luminance(theme.background) < 0.5:
        return theme
    return tg.Theme(theme.name, theme.background, theme.foreground,
                    [tg.mix(theme.background, theme.foreground, .08)] + theme.colours[1:])


def write(frames, page=None, file=None):
    """termgrid's Round.write for frames on two backgrounds: each frame's title
    bar and chunks in its own theme, its artboard on its theme's background,
    and the jobs in pairs from one row, with a brief for each background."""
    for d in ('frames', 'paper'):
        os.makedirs(os.path.join(HERE, d), exist_ok=True)
    tops, top = {}, 0
    for row in sorted({f.row for f in frames}):
        tops[row] = top
        top += max(tg.artboard_size(f.canvas)[1] for f in frames if f.row == row) + GAP
    lefts = dict.fromkeys(tops, 0)
    jobs, boards = [], []
    for f in frames:
        c = f.canvas
        with open(os.path.join(HERE, 'frames', f.key + '.txt'), 'w') as out:
            out.write(c.txt())
        with open(os.path.join(HERE, 'frames', f.key + '.ansi'), 'w') as out:
            out.write(c.ansi())
        d = os.path.join(HERE, 'paper', f.key)
        os.makedirs(d, exist_ok=True)
        for old in os.listdir(d):
            os.remove(os.path.join(d, old))
        bar = tg.titlebar(f.title, bar_theme(f.theme))
        with open(os.path.join(d, 'titlebar.html'), 'w') as out:
            out.write(bar)
        chunks = tg.paper_chunks(c, f.theme, STRIPES)
        for i, h in enumerate(chunks, 1):
            with open(os.path.join(d, f'{i:02d}.html'), 'w') as out:
                out.write(h)
        structure = '\n'.join(f'  chunk {i}: {tg.row_structure(h)}' for i, h in enumerate(chunks, 1))
        with open(os.path.join(d, 'rows.txt'), 'w') as out:
            out.write(f'{f.key}\n{structure}\n')
        w, h = tg.artboard_size(c)
        jobs.append((f, f'{d} | {f.name} | {w} | {h} | {lefts[f.row]} | {tops[f.row]} | {len(chunks)} '
                        f'| page {page} | file {file}', f'{f.key}\n{structure}'))
        lefts[f.row] += w + GAP
        terminal = '<div layer-name="Terminal" style="display:flex;flex-direction:column;padding:16px 24px 20px"></div>'
        boards.append(f'<div style="width:{w}px;min-height:{h}px;display:flex;flex-direction:column;'
                      f'background:{f.theme.background};flex-shrink:0">{bar.replace(terminal, "")}'
                      f'<div style="display:flex;flex-direction:column;padding:16px 24px 20px">{"".join(chunks)}</div>'
                      f'</div>')
        print(f'{f.key}: {c.width}×{c.height}, {len(chunks)} chunks · {f.name}')
    with open(os.path.join(HERE, 'preview.html'), 'w') as out:
        out.write('<!doctype html><html><head><meta charset="utf-8"><title>round 2</title>'
                  '<link href="https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;700&display=block" '
                  'rel="stylesheet"><style>body{margin:0;padding:40px;background:#1C1F26;display:grid;'
                  'grid-template-columns:repeat(4,max-content);gap:60px;align-items:start}'
                  '.readme{grid-column:1/-1}</style></head><body>'
                  + boards[0].replace('<div style=', '<div class="readme" style=', 1) + ''.join(boards[1:])
                  + '</body></html>')
    if page and file:
        write_jobs(jobs, page, file)


def write_jobs(jobs, page, file):
    d = os.path.join(HERE, 'jobs')
    os.makedirs(d, exist_ok=True)
    for old in os.listdir(d):
        os.remove(os.path.join(d, old))
    groups = []
    for f, line, exp in jobs:
        last = groups[-1] if groups else None
        if last and len(last) < 2 and last[0][0].row == f.row:
            last.append((f, line, exp))
        else:
            groups.append([(f, line, exp)])
    for n, part in enumerate(groups):
        g = chr(ord('a') + n)
        with open(os.path.join(d, f'job_{g}.txt'), 'w') as out:
            out.write('\n'.join(line for _, line, _ in part) + '\n')
        with open(os.path.join(d, f'expected_{g}.txt'), 'w') as out:
            out.write('\n'.join(exp for _, _, exp in part) + '\n')
        print(f'job {g}: {part[0][0].theme.name} · ' + ', '.join(f.name for f, _, _ in part))
    for theme in {f.theme.name: f.theme for f, _, _ in jobs}.values():
        with open(os.path.join(d, f'BRIEF-{theme.name.lower()}.md'), 'w') as out:
            out.write(tg.DRAW_BRIEF.format(dir=HERE, page=page, file=file, background=theme.background,
                                           foreground=theme.foreground))


# ---------------------------------------------------------------- the round


def frames():
    out = [Frame(0, 'readme', readme(), 'READ ME', 'READ ME', NORDFOX)]
    row = 0
    for a in ACCENTS:
        for shade, theme in (('dark', NORDFOX), ('light', DAYFOX)):
            row += 1
            wear(getattr(a, shade), theme)
            for key, fn, label, title in SCREENS:
                c = fn()
                out.append(Frame(row, f'{key}-{a.name}-{shade}', c, f'{a.name} {shade} · {label}',
                                 f'{title} — {c.width}×{c.height}', theme))
    return out


def check(drawn):
    """Every frame read back from its .ansi, the width checks, and the
    contrast every accent and band needs."""
    bad = 0
    names = r1.UNITS + [ch[1] for chs in r1.PLAN.values() for ch in chs]
    for f in drawn:
        with open(os.path.join(HERE, 'frames', f.key + '.ansi')) as src:
            back = tg.read_ansi(src.read(), width=f.canvas.width, height=f.canvas.height, scrollback=False)
        diffs = tg.compare(f.canvas, back)
        if diffs:
            bad += 1
            print(tg.describe(f.key, diffs))
        if f.key != 'readme':
            breaks = tg.sweep(f.canvas, names)
            if breaks:
                print(f'{f.key} width checks: ' + '; '.join(f'{rule}, {shown}' for rule, shown in breaks))
    for a in ACCENTS:
        for shade, theme, bgs in (('dark', NORDFOX, DARK), ('light', DAYFOX, LIGHT)):
            hexa = getattr(a, shade)
            L, C, H = oklch(hexa)
            low = min(contrast(hexa, bg) for bg in bgs.values())
            b = band(hexa, theme)
            n = nearest256(hexa)
            print(f'{a.name} {shade} {hexa}: OKLCH {L:.3f} {C:.3f} {H:.0f}; ' +
                  ', '.join(f'{name} {contrast(hexa, bg):.2f}' for name, bg in bgs.items()) +
                  f'; 256 {n} {hex256(n)} at {min(contrast(hex256(n), bg) for bg in bgs.values()):.2f}; '
                  f'band {b}, {contrast(b, theme.background):.2f} on the ground, '
                  f'text {contrast(theme.foreground, b):.2f} on it')
            if low < FLOOR:
                bad += 1
                print(f'  {a.name} {shade} is under {FLOOR} on a background of its kind')
            if contrast(b, theme.background) < 1.1 or contrast(theme.foreground, b) < FLOOR:
                bad += 1
                print(f'  {a.name} {shade}: the band fails its floors')
    return bad


def main(argv):
    drawn = frames()
    write(drawn, *argv[:2])
    return 1 if check(drawn) else 0


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
