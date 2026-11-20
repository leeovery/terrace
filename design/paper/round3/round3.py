#!/usr/bin/env python3
"""terrace, round 3: every screen at every width, in the chosen look.

    python3 round3.py [page id] [file id]

Draws every screen in design/terminal-ui.md in the look Lee picked in round one
(1B, 2, 3A with 3B's search, 4A, 5) and the accent he picked in round two
(blue): the views that print in the flow at 52, 73, 108 and 138 columns, the
full-screen views at 52x30, 73x36, 108x24, 138x15 and 173x53, the text terrace
hands Claude Code at four widths, and three frames on a light terminal. Writes,
beside this script, frames/ (.txt and .ansi), paper/ (the chunks Paper takes)
and preview.html; with a page and file id, jobs/ to draw them into Paper. Then
it reads each .ansi back and holds it to its canvas, and runs the width checks.

The world is round one's: three acme accounts, and k7f2 applying
acme-prod/production, with the runs around it.
"""
import os
import sys
from typing import NamedTuple

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(HERE, '..'))
sys.path.insert(0, os.path.join(HERE, '..', 'round1'))
sys.path.insert(0, os.path.join(HERE, '..', 'round2'))
import termgrid as tg  # noqa: E402
import round1 as r1  # noqa: E402
import round2 as r2  # noqa: E402

# ---------------------------------------------------------------- the look

BLUE = next(a for a in r2.ACCENTS if a.name == 'blue')
NORDFOX, DAYFOX = tg.NORDFOX, r2.DAYFOX


def wear(light=False):
    """Round two's look in blue: its dark shade on Nordfox, or its light shade
    on Dayfox, with the cursor's band mixed from that background."""
    if light:
        r2.wear(BLUE.light, DAYFOX)
    else:
        r2.wear(BLUE.dark, NORDFOX)


# The two kinds of change round one didn't draw, both notes: a move, and a
# resource removed from state without being destroyed.
r1.KIND.update({'→': 'note', '⊖': 'note'})
r1.KIND_ORDER += '→⊖'
r1.COUNT_ORDER += '→⊖'
KIND_NAME = {'+': 'add', '~': 'change', '±': 'replace', '-': 'destroy', '←': 'import', '→': 'move',
             '⊖': 'removed'}
TOTALS = '+~±-←'  # always in the totals; a move and a removal only when there are any

EXCLUDED = ('◌', 'dim')  # a unit under the target that its exclude block leaves out
RUN_MARK = {'running': ('⠋', 'accent'), 'waiting': ('?', 'warn.bold'), 'expired': ('◷', 'dim'),
            'cancelled': ('■', 'dim'), 'done': ('✓', 'good'), 'failed': ('✗', 'bad')}

# ---------------------------------------------------------------- the layout

CAP = 120      # the views that print in the flow are never wider than this
NARROW = 70    # below it, a unit's detail moves to the line under its name
SHORT = 90     # below it, the provider's prefix goes and the summary's header takes two lines
X_COUNT, X_ITEMS = 22, 32  # a unit line's counts and its changes, as 1B has them

W = r1.width
SEP = (' · ', 'faint')

# ---------------------------------------------------------------- the world, past round one's

TARGET, CODE, REGION, PLAN = r1.TARGET, r1.CODE, r1.REGION, r1.PLAN
APPROVED = '14:11'  # the click at 14:10, the sign-in a minute later; the apply starts then

# k7f2's plan, at 1m 22s: the units planned so far, in the order they finished.
PLAN_DONE = [
    ('ops/sns', '4.1s'), ('platform/vpc', '4.4s'), ('platform/ecr', '5.3s'), ('platform/kms', '5.6s'),
    ('ops/budgets', '3.2s'), ('auth/secrets', '3.9s'), ('platform/logs', '6.0s'), ('platform/dns', '6.8s'),
    ('auth/pool', '6.1s'), ('data/bucket', '7.2s'), ('web/certs', '4.6s'), ('api/secrets', '3.8s'),
    ('auth/dns', '5.0s'), ('web/waf', '8.3s'), ('ops/iam', '8.8s'), ('platform/cluster', '12.4s'),
    ('platform/endpoints', '9.7s'), ('api/bucket', '4.2s'), ('web/bucket', '5.5s'), ('api/queue', '6.3s'),
    ('data/database', '11.0s'), ('auth/lambda', '7.9s'), ('api/cache', '9.1s'), ('data/stream', '10.6s'),
    ('platform/nodes', '14.8s'), ('api/database', '18.2s'), ('data/catalog', '5.1s'), ('auth/alarms', '4.0s'),
    ('api/alb', '8.4s'), ('data/backups', '6.6s'), ('data/etl', '9.8s'),
]
# In the order they started, as the apply's running units are.
PLANNING = [
    ('web/cdn', '41.6s', 'aws_cloudfront_distribution.main: Refreshing state... [id=E2Q4M8ZK1XW7PL]',
     'quiet 38s'),
    ('data/warehouse', '9.1s', 'aws_redshift_cluster.main: Refreshing state... [id=acme-prod-warehouse]', 'new'),
    ('api/service', '7.4s', 'data.aws_iam_policy_document.task_execution: Reading...', None),
]
PLAN_QUEUED = list(r1.WAVES[4])
PLAN_ELAPSED, PLAN_ESTIMATE = '1m 22s', 'about 25s left'
assert sorted([u for u, _ in PLAN_DONE] + [p[0] for p in PLANNING] + PLAN_QUEUED) == sorted(r1.UNITS)

# k7f2's apply, after round 1's last unit: every unit in the order it finished.
DONE = r1.APPLIED + r1.LATER + [('api/database', '9m 52s'), ('api/service', '1m 05s'), ('ops/alarms', '2.9s')]
assert sorted(u for u, _ in DONE) == sorted(set(PLAN) - set(r1.ROUND2))
ROUND1_TIME, RUN_TIME = '13m 26s', '15m 02s'
ETL_TIME = '41.7s'

# OpenTofu's error, with the database's identifier as the resource view shows it.
TOFU_ERROR = [line.replace('acme-prod-api-pg16', 'acme-prod-api') for line in r1.TOFU_ERROR]

# The sign-in a delete needs: AWS's device sign-in, as the delete user.
SIGNIN_USER = 'acme-prod-delete'
SIGNIN_LINK = 'https://device.sso.eu-west-1.amazonaws.com/'
SIGNIN_CODE = 'QRVM-XKTB'
SIGNIN_LEFT = '9m 40s'


class Run(NamedTuple):
    """A run's summary, as §8 lays it out."""
    code: str
    verb: str
    target: str
    tier: str
    planned: str
    expires: str
    left: str
    need: str                # 'click' or 'click and sign-in'
    flags: list              # (level, what, unit, detail), most serious first
    plan: dict               # unit: [(kind, address, attributes that change)]
    unchanged: list
    excluded: list           # (unit, why)
    gone_why: dict           # address: why it's replaced
    note: tuple              # (time, the agent's read), or None
    keys: list


K7F2 = Run(CODE, 'apply', TARGET, 'production', '14:02', '15:02', '52m', 'click and sign-in', r1.FLAGS, PLAN,
           r1.UNCHANGED, [], {'aws_db_instance.main': 'engine_version forces replacement'},
           ('14:04', r1.AGENT_NOTE), [('a', 'approve, then sign in'), ('r', 'reject'), ('d', 'details')])

# The run that needs only the click: the agent's apply of acme-shared/shared
# this morning, which moves a resource, removes one from state and leaves out
# an excluded unit. Nobody approved it, and it expired at 12:21.
H3W8 = Run('h3w8', 'apply', 'acme-shared/shared', 'shared', '11:21', '12:21', '58m', 'click', [
    ('note', 'moves aws_ssoadmin_permission_set.readonly to read_only', 'iam/sso', ''),
    ('note', 'removes aws_s3_bucket.cloudtrail_2019 from state', 'logs/archive',
     'the bucket stays in AWS; OpenTofu stops managing it'),
], {
    'ecr/repos': [('+', 'aws_ecr_repository.etl', ''), ('~', 'aws_ecr_lifecycle_policy.default', 'policy')],
    'iam/sso': [('→', 'aws_ssoadmin_permission_set.readonly', 'to read_only'),
                ('~', 'aws_ssoadmin_permission_set_inline_policy.read_only', 'inline_policy')],
    'logs/archive': [('⊖', 'aws_s3_bucket.cloudtrail_2019', '')],
}, ['dns/zones'], [('network/transit', 'its exclude block leaves it out')], {}, None,
    [('a', 'approve'), ('r', 'reject'), ('d', 'details')])
assert {u.split('/')[0] for u in list(H3W8.plan) + H3W8.unchanged + [x for x, _ in H3W8.excluded]} \
    == set(r1.SHARED)

# k7f2's second round: data/etl planned again against data/stream's real outputs.
ROUND2_RUN = H3W8._replace(code=CODE, target=TARGET, tier='production', planned='14:24', expires='15:24',
                           left='59m', flags=[], plan={'data/etl': PLAN['data/etl']}, unchanged=[], excluded=[])

# `terrace runs` at 14:11, just after Lee's click on k7f2: (state, code, verb,
# target, what, by, started, changes).
RUNS = [
    ('waiting', CODE, 'apply', TARGET, 'waits for your sign-in', 'agent', '14:00', '+17 ~20 ±1 -2 ←1'),
    ('running', 'm3q9', 'plan', 'acme-staging/staging/api', 'planning · 5 of 6 planned', 'agent', '14:08', ''),
    ('done', 'f9t1', 'apply', 'acme-prod/production/api/service', 'done 13:09', 'you', '13:07', '~2'),
    ('done', 'u3k9', 'apply', 'acme-prod/production', 'done 12:14 · 2 units affected', 'agent', '12:06', '~2'),
    ('expired', 'h3w8', 'apply', 'acme-shared/shared', 'expired 12:21 · not approved', 'agent', '11:20',
     '+1 ~2 →1 ⊖1'),
    ('cancelled', 'w2j5', 'destroy', 'acme-staging/staging/web/cdn', 'cancelled 10:42 by you', 'agent', '10:39',
     '-3'),
    ('failed', 'd8x3', 'apply', 'acme-staging/staging/data', 'failed 09:58 · data/etl failed', 'agent', '09:51',
     '+4 ~1'),
]

# `terrace accounts` at 14:11: (account, id, units, signed in, how it stands).
ACCOUNT_ROWS = [
    ('acme-prod', '111122223333', 40, True, 'signed in · 6h 49m left'),
    ('acme-staging', '444455556666', 18, True, 'signed in · 6h 49m left'),
    ('acme-shared', '777788889999', 5, False, 'signed out · expired 13:02'),
]

# aws_db_instance.main in full, before and after: (kind, attribute, before,
# after, why). '~' changes, '?' is known only after apply, ' ' doesn't change.
DB_MAIN = [
    ('~', 'engine_version', '"15.4"', '"16.1"', 'forces replacement'),
    ('~', 'parameter_group_name', '"acme-prod-api-pg15"', '"acme-prod-api-pg16"', ''),
    ('?', 'address', '"acme-prod-api.c9x2k4mzt1qa.eu-west-1.rds.amazonaws.com"', None, ''),
    ('?', 'arn', '"arn:aws:rds:eu-west-1:111122223333:db:acme-prod-api"', None, ''),
    ('?', 'endpoint', '"acme-prod-api.c9x2k4mzt1qa.eu-west-1.rds.amazonaws.com:5432"', None, ''),
    ('?', 'id', '"db-4KQ7ZJ2XN5RVTM3YHB6WCPDLE"', None, ''),
    ('?', 'resource_id', '"db-4KQ7ZJ2XN5RVTM3YHB6WCPDLE"', None, ''),
    ('?', 'status', '"available"', None, ''),
    (' ', 'allocated_storage', '200', None, ''),
    (' ', 'backup_retention_period', '14', None, ''),
    (' ', 'backup_window', '"02:00-03:00"', None, ''),
    (' ', 'db_name', '"api"', None, ''),
    (' ', 'db_subnet_group_name', '"acme-prod-api"', None, ''),
    (' ', 'deletion_protection', 'false', None, ''),
    (' ', 'engine', '"postgres"', None, ''),
    (' ', 'identifier', '"acme-prod-api"', None, ''),
    (' ', 'instance_class', '"db.r6g.xlarge"', None, ''),
    (' ', 'kms_key_id', '"arn:aws:kms:eu-west-1:111122223333:key/7d1f3c2a-9b4e-4f6a-8c5d-2e1b0a9f8d7c"', None, ''),
    (' ', 'maintenance_window', '"sun:03:00-sun:04:00"', None, ''),
    (' ', 'multi_az', 'true', None, ''),
    (' ', 'password', '(sensitive)', None, ''),
    (' ', 'port', '5432', None, ''),
    (' ', 'publicly_accessible', 'false', None, ''),
    (' ', 'storage_encrypted', 'true', None, ''),
    (' ', 'storage_type', '"gp3"', None, ''),
    (' ', 'tags', '{ team = "api", tier = "production" }', None, ''),
    (' ', 'username', '"api"', None, ''),
    (' ', 'vpc_security_group_ids', '["sg-0a4f9c2e71b3d5806"]', None, ''),
]
assert sum(k == '?' for k, *_ in DB_MAIN) == 6  # "6 more known only after apply", as the unit view says

# The names the width checks look for cut short.
NAMES = (r1.UNITS + [a for chs in PLAN.values() for _, a, _ in chs]
         + [f'{p}/{u}' for p, us in r1.STAGING.items() for u in us]
         + [f'{p}/{u}' for p, us in r1.SHARED.items() for u in us]
         + [a for chs in H3W8.plan.values() for _, a, _ in chs]
         + [a for a, *_ in r1.ACCOUNTS] + [f'{a}/{e}' for a, e, _ in r1.ACCOUNTS] + [r[3] for r in RUNS])

# ---------------------------------------------------------------- helpers


def joined(groups, sep=SEP):
    out = []
    for g in groups:
        if out:
            out.append(sep)
        out += g
    return out


def groups_at(c, x, y, groups, e, sep=SEP, indent=None, first_e=None):
    """Groups of parts parted by sep, from column x, a group that won't fit
    before e starting the next line at indent. A group too long for any line
    wraps at its spaces. Returns the row after."""
    indent = x if indent is None else indent
    items = []  # (parts, what parts it from the one before)
    for g in groups:
        if W(g) > e - indent and len(g) == 1 and ' ' in g[0][0]:
            text, style = g[0]
            words = text.split(' ')
            items.append(([(words[0], style)], [sep]))
            items += [([(w_, style)], [(' ', None)]) for w_ in words[1:]]
        else:
            items.append((g, [sep]))
    line, at, first = [], x, True
    for parts, before in items:
        more = line + (before if line else []) + parts
        if line and at + W(more) > (first_e if first and first_e is not None else e):
            c.run(at, y, line)
            y, at, line, first = y + 1, indent, list(parts), False
        else:
            line = more
    if line:
        c.run(at, y, cut_to(line, (first_e if first and first_e is not None else e) - at))
        y += 1
    return y


def cut_to(parts, n):
    return parts if W(parts) <= n else r1.cut_parts(parts, n)


def wrap_hard(text, n, hang=0):
    """Verbatim text in lines of n cells, every character kept; lines after
    the first indented by hang."""
    first, rest = text, []
    lines = r1.hard_wrap(first, n)
    if len(lines) > 1 and hang:
        lines = [lines[0]] + r1.hard_wrap(' '.join(lines[1:]) if ' ' in text else ''.join(lines[1:]), n - hang)
    return lines


def keyline(c, y, pairs, drop=(), x=1):
    """The keys that work here, each bold in the accent with what it does
    dim. Short of room, the hints named in drop go first, in that order, then
    from the right; the last always stays."""
    pairs = list(pairs)

    def parts(ps):
        out = []
        for k, what in ps:
            if out:
                out.append(('   ', None))
            out += [(k, 'key'), (' ', None), (what, 'dim')]
        return out

    order = [p for d in drop for p in pairs if p[0] == d] + list(reversed(pairs[:-1]))
    while W(parts(pairs)) > c.width - 1 - x:
        pairs.remove(next(p for p in order if p in pairs))
    c.run(x, y, parts(pairs))


def head(c, left, rights, e=None, y=0):
    """A view's first row: terrace's name and what it's doing; on the right,
    the first of rights that fits. Returns the index of the one drawn."""
    e = c.width - 1 if e is None else e
    lead = [(' ', None), ('terrace', 'accent.bold'), (' ', None), ('─', 'faint'), (' ', None)] + left
    c.run(0, y, lead)
    for i, r in enumerate(rights):
        if W(lead) + 2 + W(r) <= e:
            c.right(e, y, r)
            return i
    return len(rights)


def crop(c, h, w=None):
    """The canvas's first h rows, as wide as w."""
    out = r1.Screen(w or c.width, h)
    for y in range(h):
        out.rows[y][:c.width] = c.rows[y]
    return out


class Flow:
    """A view that prints in the flow: as wide as the terminal up to CAP,
    drawn down from the top, then cropped to what it wrote."""

    def __init__(self, w):
        self.w, self.L = w, min(w, CAP)
        self.c = r1.Screen(self.L, 400)
        self.e = self.L - 1
        self.y = 0
        self.narrow = self.L < NARROW
        self.short = self.L < SHORT
        self.xc, self.xi = X_COUNT, X_ITEMS  # a unit line's counts and changes: the run's longest name sets them

    def gap(self, n=1):
        self.y += n

    def groups(self, groups, x=1, sep=SEP, indent=None):
        self.y = groups_at(self.c, x, self.y, groups, self.e, sep, indent)

    def frame(self, trailing=0):
        return crop(self.c, self.y + trailing, self.w)


def run_head(f, verb, target, code):
    """A run's header; returns the groups that didn't fit on it, for the line under it."""
    i = head(f.c, [(verb, 'bold'), (' ', None), (target, None)],
             [[(f'{REGION} · ', 'dim'), (code, 'bold')], [(code, 'bold')]], f.e, f.y)
    return [] if i == 0 else [[(REGION, 'dim')]]


def items(changes, room, short=False):
    """Round one's items: a unit's changes in room cells, most serious first.
    An address cut from its start keeps whole words: …lifecycle_configuration.assets."""
    out = []
    for text, style in r1.items(changes, room, short=short):
        tail = text[1:]
        if text.startswith('…') and '_' in tail:
            full = next(a for _, a, _ in changes if a.endswith(tail))
            if tail.startswith('_'):
                tail = tail[1:]
            elif full[-len(tail) - 1] != '_':
                tail = tail.split('_', 1)[1]
            text = '…' + tail
        out.append((text, style))
    return out


def cut_address(addr, n):
    """An address in n cells: whole where it fits, else cut from its start
    at a word, keeping its end: …encryption_configuration.raw."""
    if len(addr) <= n:
        return addr
    for i in range(1, len(addr)):
        if addr[i - 1] in '_.' and len(addr) - i + 1 <= n:
            return '…' + addr[i:]
    return tg.cut_left(addr, n)


def changes_of(changes):
    return lambda room, short: items(changes, room, short=short)


def unit_line(f, mark, unit, counts, detail, tail=None, name='bold'):
    """A unit settled in the scrollback: its mark, name, counts, what changed
    or why, and its time. Below NARROW the detail moves under the name."""
    c, y, e = f.c, f.y, f.e
    c.put(1, y, *mark)
    c.put(3, y, unit, name)
    c.run(f.xc, y, counts)
    if tail:
        c.right(e, y, tail)
    if callable(detail):
        if f.narrow:
            y += 1
            c.run(5, y, detail(e - 5, True))
        else:
            c.run(f.xi, y, detail(e - f.xi - (W(tail) + 2 if tail else 0), f.short))
        f.y = y + 1
    elif f.narrow:  # groups of parts: what happened, wrapping under itself
        f.y = groups_at(c, 5, y + 1, detail, e)
    else:
        f.y = groups_at(c, f.xi, y, detail, e, first_e=e - (W(tail) + 2 if tail else 0))


def live_unit(f, unit, t, log, act):
    """A unit working: spinner, name, how its output stands, OpenTofu's last
    line behind its gutter, and its time."""
    if not f.narrow:
        r1.live_line(f.c, f.y, 1, 3, f.xc - 2, unit, t, log, act)
        f.y += 1
        return
    c, y, e = f.c, f.y, f.e
    c.put(1, y, '⠋', 'accent')
    c.put(3, y, unit, 'bold')
    if act == 'new':
        c.put(f.xc - 2, y, '◆', 'accent')
    elif act:
        c.put(f.xc - 2, y, '◇', 'warn')
    c.right(e, y, [(act, 'warn')] if act and act != 'new' else [(t, 'dim')])
    if log is None:  # a short terminal: the output line gives way
        f.y = y + 1
        return
    c.put(3, y + 1, '┃', 'rule')
    c.put(5, y + 1, tg.cut(log, e - 5), 'tool' if act == 'new' else 'dim')
    f.y = y + 2


def names_after(names, x, e):
    """Names parted by dots from column x, as many as fit before e, then how many more."""
    parts = []
    for i, n in enumerate(names):
        sep = [(' · ', 'faint')] if parts else []
        left = len(names) - i - 1
        tail = len(f' · +{left} more') if left else 0
        if x + W(parts + sep) + len(n) + tail > e:
            return parts + [(' · ', 'faint'), (f'+{len(names) - i} more', 'dim')]
        parts += sep + [(n, 'subtle')]
    return parts


def rollup(f, mark, label, names):
    """Units folded to a count, then their names: queued, or with no changes.
    No names: a short terminal gave them way."""
    c, y, e = f.c, f.y, f.e
    c.put(1, y, *mark)
    c.put(3, y, label, 'subtle')
    if names is None:
        f.y = y + 1
        return
    x = f.xc + 2
    if f.narrow:
        y, x = y + 1, 5
    c.run(x, y, names_after(names, x, e))
    f.y = y + 1


def round2_unit(f, unit, source, counts=None, tail=None):
    """A unit planned against mock outputs, which waits for the next round."""
    c, e = f.c, f.e
    c.put(1, f.y, '↻', 'note')
    c.put(3, f.y, unit, 'bold')
    if counts:
        c.run(f.xc, f.y, counts)
    if tail:
        c.right(e, f.y, tail)
    why = [[('waits for round 2', None)], [(f'planned against mock outputs from {source}', 'dim')]]
    if f.narrow:
        f.y += 1
        f.groups(why, x=5)
    else:
        x = f.xi if counts else f.xc + 2
        if x + W(joined(why)) <= e - (W(tail) + 2 if tail else 0):
            c.run(x, f.y, joined(why))
            f.gap()
        else:  # the reason takes the next line
            c.run(x, f.y, why[0])
            f.gap()
            indent = f.xc if counts else x
            c.run(indent, f.y, cut_to(why[1], e - indent))
            f.gap()


def progress(f, done, total, verb, middle, elapsed, estimate):
    """The run's count, a bar, what's working and waiting, its time and the
    estimate. Short of room, the bar shortens and the middle takes a line."""
    c, y, e = f.c, f.y, f.e
    lead = [(f'{done} of {total}', 'bold'), (f' {verb}', None), ('  ', None)]
    tail = [(elapsed, None), (' · ', 'faint'), (estimate, 'dim')]
    mid = joined([[m] for m in middle])
    x = c.run(1, y, lead)
    if x + 22 + W(mid) + 2 + W(tail) <= e:
        r1.rule_bar(c, x, y, 20, done / total)
        c.run(x + 22, y, mid)
        c.right(e, y, tail)
        f.y = y + 1
        return
    bar = min(20, e - x - 2 - W(tail))
    r1.rule_bar(c, x, y, bar, done / total)
    c.right(e, y, tail)
    f.y = y + 1
    f.groups([[m] for m in middle])


def totals_of(plan):
    n = dict.fromkeys(r1.COUNT_ORDER, 0)
    for chs in plan.values():
        for k, v in r1.counts(chs).items():
            n[k] += v
    return n


def count_text(n):
    return ' '.join(f'{k}{n[k]}' for k in r1.COUNT_ORDER if n[k])


def count_run(n):
    parts = []
    for k in r1.COUNT_ORDER:
        if n[k]:
            if parts:
                parts.append((' ', None))
            parts.append((f'{k}{n[k]}', r1.KIND[k]))
    return parts


def plural(n, one, many=None):
    return f'{n} {one if n == 1 else (many or one + "s")}'


# ---------------------------------------------------------------- a plan running (screen 2)


def plan_running(w):
    """k7f2 planning, 1m 22s in, as 1B draws a run: units with changes print
    above as they're planned; the live block holds the units planning, the
    count of units with no changes, and the queue."""
    f = Flow(w)
    rest = run_head(f, 'apply', TARGET, CODE)
    f.gap(2)
    f.groups([[('started 14:00 by the agent', None)], [('tier production', None)], [('40 units', None)]] + rest)
    f.gap()
    changed = [(u, t) for u, t in PLAN_DONE if u in PLAN]
    for u, t in changed:
        if u in r1.ROUND2:
            round2_unit(f, u, r1.ROUND2[u], r1.count_parts(PLAN[u]), [(t, 'dim')])
        else:
            unit_line(f, r1.MARK['planned'], u, r1.count_parts(PLAN[u]), changes_of(PLAN[u]), [(t, 'dim')])
    f.gap()
    none = [u for u, _ in PLAN_DONE if u not in PLAN]
    progress(f, len(PLAN_DONE), len(r1.UNITS), 'planned',
             [(f'{len(PLANNING)} planning', None), (f'{len(PLAN_QUEUED)} queued', None),
              (f'{len(none)} no changes', None)], PLAN_ELAPSED, PLAN_ESTIMATE)
    for p in PLANNING:
        live_unit(f, *p)
    rollup(f, ('=', 'subtle'), f'{len(none)} no changes', none)
    rollup(f, ('○', 'subtle'), f'{len(PLAN_QUEUED)} queued', PLAN_QUEUED)
    f.gap()
    keyline(f.c, f.y, [('ctrl-c', 'detach or cancel'), ('l', 'log'), ('s', 'show')])
    f.gap()
    return f.frame()


# ---------------------------------------------------------------- the summary (screens 3 and 4)


def summary_body(f, run, title=None, meta=True):
    """The summary, §8 and round one's 2: the header (or, inside a run, the
    round's title), flags, totals, what goes away, a line per unit, the
    agent's note. Without meta, from the flags on: the drill-down's box."""
    c = f.c
    if meta:
        if title is None:
            rest = run_head(f, run.verb, run.target, run.code)
            f.gap()
        else:
            rest = []
            f.groups(title)
        need = [[(f'needs your {run.need}', 'warn.bold')]]
        meta = [[(f'planned {run.planned}', None)], [(f'expires {run.expires}, in {run.left}', None)],
                [(f'tier {run.tier}', None)]] + rest
        if f.short:  # what it needs takes a line of its own
            f.groups(meta)
            f.groups(need)
        else:
            f.groups(meta + need)
        f.gap()
    e = f.e
    for level, what, unit, detail in run.flags:
        m, st = r1.FLAG[level]
        c.put(1, f.y, m, st)
        style = 'bold' if level == 'red' else None
        if f.narrow:
            for line in r1.wrap(what, e - 3):
                c.put(3, f.y, line, style)
                f.gap()
            for line in r1.wrap(f'{unit} · {detail}' if detail else unit, e - 5):
                c.put(5, f.y, line, 'dim')
                f.gap()
            continue
        c.put(3, f.y, tg.cut(what, e - 3 - len(unit) - 2), style)
        c.right(e, f.y, [(unit, 'dim')])
        f.gap()
        for line in r1.wrap(detail, e - 5) if detail else []:
            c.put(5, f.y, line, 'dim')
            f.gap()
    if run.flags:
        f.gap()
    # the totals
    n = totals_of(run.plan)
    kinds = [k for k in r1.COUNT_ORDER if k in TOTALS or n[k]]
    parts = [[(f'{k}{n[k]}', r1.KIND[k] if n[k] else 'dim'), (' ', None), (KIND_NAME[k], 'dim')] for k in kinds]
    y0 = f.y
    f.groups(parts, sep=('   ', None))
    side = [(plural(len(run.plan), 'unit') + ' change', None), SEP, (f'{len(run.unchanged)} unchanged', 'dim')]
    if run.unchanged and not f.short and f.y == y0 + 1 and 1 + W(joined(parts, ('   ', None))) + 2 + W(side) <= e:
        c.right(e, y0, side)
    f.gap()
    # what the apply deletes
    gone = [(u, ch) for u in sorted(run.plan) for ch in run.plan[u] if ch[0] in '±-']
    gone.sort(key=lambda g: r1.KIND_ORDER.index(g[1][0]))
    c.run(1, f.y, [('destroyed or replaced', 'bold'), ('  ', None), (str(len(gone)) if gone else 'none', 'dim')])
    f.gap()
    if gone:
        addr_w = max(len(ch[1]) for _, ch in gone)
        unit_w = max(len(u) for u, _ in gone)
        aligned = 3 + addr_w + 3 + unit_w <= e
        for u, (k, addr, _) in gone:
            c.put(1, f.y, k, r1.KIND[k])
            c.put(3, f.y, addr if aligned else cut_address(addr, e - 3 - len(u) - 2), None)
            if aligned:
                x = 3 + addr_w + 3
                c.put(x, f.y, u, 'dim')
                why = run.gone_why.get(addr)
                if why and not f.short and x + unit_w + 3 + len(why) <= e:
                    c.put(x + unit_w + 3, f.y, why, 'dim')
            else:
                c.right(e, f.y, [(u, 'dim')])
            f.gap()
    f.gap()
    # a line per unit
    c.run(1, f.y, [('units', 'bold'), ('  ', None), (f'{len(run.plan)} change', 'dim')])
    f.gap()
    name_w = max(len(u) for u in run.plan) + (1 if f.short else 2)
    count_w = 9 if f.short else 10
    for u in sorted(run.plan):
        c.put(1, f.y, u, None)
        c.run(1 + name_w, f.y, r1.count_parts(run.plan[u]))
        if f.narrow:
            f.gap()
            c.run(3, f.y, items(run.plan[u], e - 3, short=True))
        else:
            x = 1 + name_w + count_w
            c.run(x, f.y, items(run.plan[u], e - x, short=f.short))
        f.gap()
    if run.unchanged:
        c.put(1, f.y, plural(len(run.unchanged), 'unit') + ' unchanged', 'dim')
        f.gap()
    for unit, why in run.excluded:
        c.put(1, f.y, *EXCLUDED)
        f.groups([[(unit, None), ('  ', None), ('excluded', None)], [(why, 'dim')]], x=3, indent=5)
    if run.note:
        f.gap()
        at, text = run.note
        c.run(1, f.y, [("the agent's note", 'bold'), ('  ', None), (at, 'dim')])
        f.gap()
        for line in r1.wrap(text, e - 4):
            c.put(1, f.y, '│', 'rule')
            c.put(3, f.y, line, None)
            f.gap()
    f.gap()


def question(run, rnd=None):
    what = f'Apply {"round 2 of " if rnd else ""}{run.code} to {run.target}?'
    return what


def summary(w, run=K7F2):
    """A plan done and waiting: the summary, then the question."""
    f = Flow(w)
    summary_body(f, run)
    f.c.put(1, f.y, question(run), 'bold')
    keyline(f.c, f.y + 1, run.keys)
    f.gap(2)
    return f.frame(trailing=1)


def answered(f, q, ans):
    """A question answered: it stays, with its answer beside it, or under it where there's no room."""
    c = f.c
    if 1 + len(q) + 2 + W(ans) <= f.e:
        c.run(1, f.y, [(q, 'bold'), ('  ', None)] + ans)
    else:
        c.put(1, f.y, q, 'bold')
        f.gap()
        c.run(1, f.y, ans)
    f.gap()


def signin(w, state='waiting'):
    """After a: the question answered, and the sign-in a delete needs. The
    link and its code each sit alone on a line; where the link with the code
    in it won't fit, the link without it. Under the code, the line that says
    to enter only a code shown here (decision 36). state 'done' settles it
    as signed in; 'expired' has its code run out unused."""
    f = Flow(w)
    summary_body(f, K7F2)
    answered(f, question(K7F2), [('approved 14:10', 'dim')])
    f.gap()
    signin_block(f, state)
    return f.frame()


def signin_block(f, state='waiting'):
    c, e = f.c, f.e
    if state == 'done':
        signed_in(f)
        return
    if state == 'expired':
        c.put(1, f.y, '?', 'warn.bold')
        c.put(3, f.y, 'waiting for your sign-in', 'warn.bold')
        c.right(e, f.y, [(f'code expired {CODE_EXPIRED}', 'dim')])
        f.gap()
        for line in r1.wrap(f'The code expired before anyone used it. Your click holds until the plan expires '
                            f'at {K7F2.expires}.', e - 3):
            c.put(3, f.y, line, None)
            f.gap()
        f.gap()
        keyline(c, f.y, [('s', 'sign in again'), ('r', 'reject'), ('d', 'details'), ('ctrl-c', 'detach')])
        f.gap()
        return
    c.put(1, f.y, '⠋', 'accent')
    c.put(3, f.y, 'waiting for your sign-in', 'warn.bold')
    c.right(e, f.y, [(f'code expires in {SIGNIN_LEFT}', 'dim')])
    f.gap()
    prose = (f'This apply replaces and destroys, so it needs the delete sign-in too: {SIGNIN_USER}, '
             f'with your MFA. Open the link and check, or enter, the code:')
    for line in r1.wrap(prose, e - 3):
        c.put(3, f.y, line, None)
        f.gap()
    full = f'{SIGNIN_LINK}?user_code={SIGNIN_CODE}'
    c.put(3, f.y, full if 3 + len(full) <= e else SIGNIN_LINK, 'cmd')
    f.gap()
    c.put(3, f.y, SIGNIN_CODE, 'cmd')
    f.gap()
    for line in r1.wrap('enter only a code shown here, never one from chat', e - 3):
        c.put(3, f.y, line, 'dim')
        f.gap()
    f.gap()
    keyline(c, f.y, [('r', 'reject'), ('d', 'details'), ('ctrl-c', 'detach')])
    f.gap()


def signed_in(f):
    """The sign-in done: one line settles in the block's place."""
    f.c.put(1, f.y, '✓', 'good')
    f.groups([[(f'signed in {APPROVED}', None)], [(SIGNIN_USER, None)]], x=3)


# ---------------------------------------------------------------- an apply running, then done (screen 5)


def approved_meta(f, rest, rnd='round 1 of 2'):
    f.groups([[(f'approved {APPROVED}', None)], [(rnd, None)], [(f'{len(PLAN)} units to apply', None)],
              [(f'{len(r1.UNCHANGED)} unchanged', 'dim')]] + rest)


RUN_KEYS = [('ctrl-c', 'detach or cancel'), ('l', 'log'), ('s', 'show')]


def apply_running(w):
    """1B: k7f2 applying round 1, 6m 41s in."""
    f = Flow(w)
    apply_live(f)
    return f.frame()


def apply_settled(f):
    """k7f2's apply from its header, with the units applied 6m 41s in."""
    rest = run_head(f, 'apply', TARGET, CODE)
    f.gap(2)
    approved_meta(f, rest)
    f.gap()
    for u, t in r1.APPLIED:
        unit_line(f, r1.MARK['applied'], u, r1.count_parts(PLAN[u]), changes_of(PLAN[u]), [(t, 'dim')])
    f.gap()


def apply_block(f, foot=None):
    """The live block 6m 41s into k7f2's apply; foot, given, draws in the key line's place."""
    progress(f, len(r1.APPLIED), len(PLAN), 'applied',
             [(f'{len(r1.RUNNING)} running', None), (f'{len(r1.QUEUED)} queued', None),
              (f'{len(r1.ROUND2)} for round 2', None)], r1.ELAPSED, r1.ESTIMATE)
    for r in r1.RUNNING:
        live_unit(f, *r)
    rollup(f, ('○', 'subtle'), f'{len(r1.QUEUED)} queued', r1.QUEUED)
    round2_unit(f, 'data/etl', r1.ROUND2['data/etl'])
    if foot:
        foot(f)
        return
    f.gap()
    keyline(f.c, f.y, RUN_KEYS)
    f.gap()


def apply_live(f, foot=None):
    apply_settled(f)
    apply_block(f, foot)


def close_rows(f, rows, x_label=3, x_value=16):
    """A run's close: a label and what it says, the value wrapping under itself."""
    for label, groups in rows:
        f.c.put(x_label, f.y, label, 'dim')
        f.groups(groups, x=x_value)


def next_steps(f, steps):
    f.c.put(1, f.y, 'next', 'bold')
    f.gap()
    for lead, cmd in steps:
        for line in r1.wrap(lead, f.e - 3):
            f.c.put(3, f.y, line, None)
            f.gap()
        f.c.put(5, f.y, cmd, 'cmd')
        f.gap()


def apply_done(w):
    """k7f2 done: round 1's units settled, round 2 asked and applied, and the close."""
    f = Flow(w)
    apply_round1(f)
    apply_round2(f)
    return f.frame()


def apply_round1(f):
    """k7f2's apply from its header to round 1's end."""
    c, e = f.c, f.e
    rest = run_head(f, 'apply', TARGET, CODE)
    f.gap(2)
    approved_meta(f, rest)
    f.gap()
    for u, t in DONE:
        unit_line(f, r1.MARK['applied'], u, r1.count_parts(PLAN[u]), changes_of(PLAN[u]), [(t, 'dim')])
    round2_unit(f, 'data/etl', r1.ROUND2['data/etl'])
    f.gap()
    r1_plan = {u: PLAN[u] for u, _ in DONE}
    c.put(1, f.y, '✓', 'good')
    c.right(e, f.y, [(ROUND1_TIME, 'dim')])
    f.groups([[('round 1 of 2 done', 'bold')], [(f'{len(DONE)} units applied', None), ('  ', None)]
              + count_run(totals_of(r1_plan))], x=3)
    f.gap()


def apply_round2(f):
    """Round 2, asked and applied, then the run's close."""
    c, e = f.c, f.e
    # round 2: data/etl planned again, its summary, the question answered
    summary_body(f, ROUND2_RUN, title=[[('round 2 of 2', 'bold')],
                                       [('data/etl planned again', None)],
                                       [('against real outputs from data/stream', None)]])
    answered(f, question(ROUND2_RUN, rnd=2), [('approved 14:25', 'dim')])
    f.gap()
    unit_line(f, r1.MARK['applied'], 'data/etl', r1.count_parts(PLAN['data/etl']), changes_of(PLAN['data/etl']),
              [(ETL_TIME, 'dim')])
    f.gap()
    # the close
    c.put(1, f.y, '✓', 'good')
    c.right(e, f.y, [(RUN_TIME, 'dim')])
    f.groups([[(f'{CODE} done', 'bold')], [('2 rounds', None)]], x=3)
    close_rows(f, [
        ('applied', [[(f'{len(PLAN)} units', None), ('  ', None)] + count_run(totals_of(PLAN))]),
        ('unchanged', [[(f'{len(r1.UNCHANGED)} units', 'dim')]]),
    ])
    f.gap()
    next_steps(f, [('every unit, its changes and its log', f'terrace show {CODE}')])


# ---------------------------------------------------------------- a failure (screen 6)


def failure(w):
    """5: api/database fails; its error stays in the scrollback, verbatim
    behind its gutter; what needs it doesn't run; the close says what
    applied and what didn't."""
    f = Flow(w)
    c, e = f.c, f.e
    rest = run_head(f, 'apply', TARGET, CODE)
    f.gap(2)
    approved_meta(f, rest)
    f.gap()
    for u, t in r1.APPLIED + r1.LATER[:1]:
        unit_line(f, r1.MARK['applied'], u, r1.count_parts(PLAN[u]), changes_of(PLAN[u]), [(t, 'dim')])
    why = [[('failed', 'bad')], [('3 of 4 changes applied', None)], [('aws_db_instance.main not replaced', None)]]
    unit_line(f, r1.MARK['failed'], r1.FAILED, r1.count_parts(PLAN[r1.FAILED]), why, [('6m 12s', 'dim')],
              name='bad.bold')
    for line in TOFU_ERROR:
        hang = 2 if line.startswith('│ ') else 0
        for i, part in enumerate(r1.hard_wrap(line, e - 5 - hang)):
            c.put(3, f.y, '┃', 'bad')
            c.put(5 + (hang if i else 0), f.y, part, 'tool')
            f.gap()
    for u in r1.DEPENDENTS:
        unit_line(f, r1.MARK['skipped'], u, r1.count_parts(PLAN[u], dim=True),
                  [[("didn't run", 'bad')], [(f'needs {r1.FAILED}, which failed', 'dim')]])
    for u, t in r1.LATER[1:]:
        unit_line(f, r1.MARK['applied'], u, r1.count_parts(PLAN[u]), changes_of(PLAN[u]), [(t, 'dim')])
    f.gap()
    c.put(1, f.y, '✗', 'bad.bold')
    c.right(e, f.y, [('11m 04s', 'dim')])
    f.groups([[(f'{CODE} failed', 'bad.bold')], [('round 1 of 2', None)]], x=3)
    full = [u for u, _ in r1.APPLIED + r1.LATER]
    n = totals_of({u: PLAN[u] for u in full})
    for k, v in r1.counts([ch for ch in PLAN[r1.FAILED] if ch[0] != '±']).items():
        n[k] += v
    applied = [(f'{len(full)} units', None), (' in full, ', 'dim'), (r1.FAILED, None), (' in part', 'dim'), ('  ', None)]
    applied = ([applied + count_run(n)] if 16 + W(applied + count_run(n)) <= e else
               [[(f'{len(full)} units', None), (' in full', 'dim')], [(r1.FAILED, None), (' in part', 'dim')],
                count_run(n)])
    close_rows(f, [
        ('applied', applied),
        ('failed', [[(r1.FAILED, 'bad')], [('aws_db_instance.main not replaced; the old one is in place', None)]]),
        ("didn't run", [[(', '.join(r1.DEPENDENTS), None)], [(f'each needs {r1.FAILED}', 'dim')]]),
        ('not reached', [[('data/etl', None)], [('round 2 starts only after a clean round 1', 'dim')]]),
        ('unchanged', [[(f'{len(r1.UNCHANGED)} units', 'dim')]]),
    ])
    f.gap()
    next_steps(f, [('the whole log', f'terrace show {CODE} --log'),
                   ("once it's fixed, plan what's left and ask again", f'terrace apply {TARGET}')])
    return f.frame()


# ---------------------------------------------------------------- watch, with nothing running (screen 8)


def idle(w):
    """terrace watch with no run going: it waits for the next one in the repo."""
    f = Flow(w)
    c, e = f.c, f.e
    head(c, [('watch', 'bold')], [[('~/infra', 'dim')]], e)
    f.gap(2)
    c.put(1, f.y, '⠋', 'accent')
    c.put(3, f.y, 'waiting for the next run in ~/infra', None)
    c.right(e, f.y, [('4m 12s', 'dim')])
    f.gap()
    f.groups([[('last run', 'dim'), (' ', None), (CODE, 'bold')], [(f'apply {TARGET}', None)],
              [('✓ ', 'good'), ('done 14:26', None)]], x=3)
    f.gap()
    keyline(c, f.y, [('ctrl-c', 'stop')])
    f.gap()
    return f.frame()


# ---------------------------------------------------------------- runs and accounts (screen 9)


def runs(w):
    """terrace runs: today's runs, newest first, each with its state. Short
    of room the changes go, then each run takes two lines, then three."""
    f = Flow(w)
    c, e = f.c, f.e
    head(c, [('runs', 'bold')], [[('~/infra · today', 'dim')], [('today', 'dim')]], e)
    f.gap(2)
    cols, form = run_form(RUNS, e, f.narrow)
    for row in RUNS:
        f.y = run_row(c, f.y, e, row, cols, form)
    f.gap()
    c.put(1, f.y, f'{len(RUNS)} runs today', 'dim')
    f.gap()
    return f.frame()


def count_run_text(text):
    parts = []
    for tok in text.split():
        if parts:
            parts.append((' ', None))
        parts.append((tok, r1.KIND[tok[0]]))
    return parts


# The delete sign-in for each account, read from the AWS config: (its user, set up).
DELETE_SIGNIN = {'acme-prod': ('acme-prod-delete', True), 'acme-staging': ('acme-staging-delete', True),
                 'acme-shared': ('acme-shared-delete', False)}
# What terrace found asking AWS whether the everyday credentials may delete, for
# each account in a tier where a human approves: True, or None where it isn't
# allowed to ask.
CAN_DELETE = [('acme-prod', True), ('acme-shared', None)]


def write_warnings(f):
    """Above the accounts (decisions 30 and 39): a ▲ line for each account in
    a tier where a human approves whose everyday credentials can delete, with
    what fixes it in that tier; a faint line for each terrace couldn't check."""
    c, e = f.c, f.e
    for acct, can in CAN_DELETE:
        if can:
            c.put(1, f.y, '▲', 'warn')
            f.groups([[(f'{acct}:', 'bold')]] + [[(wd, None)] for wd in
                     'your everyday credentials can delete here, so the agent could delete without your sign-in'
                     .split(' ')], x=3, sep=(' ', None))
            for line in r1.wrap("give them read-only and an apply role that can't delete in production", e - 5):
                c.put(5, f.y, line, 'dim')
                f.gap()
        else:  # a note: terrace wasn't allowed to ask
            c.put(1, f.y, '·', 'note')
            for line in r1.wrap(f"{acct}: can't check whether your everyday credentials can delete", e - 3):
                c.put(3, f.y, line, 'dim')
                f.gap()
    f.gap()


def delete_signin(f, acct):
    """An account's delete sign-in, under it: set up, or not, with what to add to the AWS config."""
    c = f.c
    user, ok = DELETE_SIGNIN[acct]
    aid = next(a[1] for a in ACCOUNT_ROWS if a[0] == acct)
    f.groups([[('delete sign-in', 'dim')], [(user, None)], [('set up', 'dim') if ok else ('not set up', 'warn')]],
             x=3, sep=('  ', None))
    if ok:
        return
    c.put(3, f.y, 'to set it up, add to ~/.aws/config:', 'dim')
    f.gap()
    for line in (f'[profile {user}]', 'sso_session = acme', f'sso_account_id = {aid}', 'sso_role_name = DeleteAccess'):
        c.put(5, f.y, line, 'cmd')
        f.gap()


def accounts(w, delete=False):
    """terrace accounts: each account's sign-in, its environment and units,
    and the command for one that's signed out, alone on its line. delete adds
    decision 30: the write warnings above, and each account's delete sign-in."""
    f = Flow(w)
    c, e = f.c, f.e
    head(c, [('accounts', 'bold')], [[('~/infra · 3 accounts', 'dim')], [('3 accounts', 'dim')]], e)
    f.gap(2)
    if delete:
        write_warnings(f)
    envs = {a: env for a, env, _ in r1.ACCOUNTS}
    name_w = max(len(a) for a, *_ in ACCOUNT_ROWS)
    id_x = 3 + name_w + 3
    state_x = id_x + 12 + 3
    env_x = state_x + max(len(r[4]) for r in ACCOUNT_ROWS) + 3
    wide = env_x + len('production · 40 units') <= e
    for acct, aid, units, ok, state in ACCOUNT_ROWS:
        c.put(1, f.y, '✓' if ok else '✗', 'good' if ok else 'bad')
        c.put(3, f.y, acct, 'bold')
        if not f.narrow:
            c.put(id_x, f.y, aid, 'dim')
            c.put(state_x, f.y, state, None if ok else 'bad')
            if wide:
                c.run(env_x, f.y, [(envs[acct], None), SEP, (f'{units} units', 'dim')])
            f.gap()
        else:
            c.right(e, f.y, [(aid, 'dim')])
            f.gap()
            f.groups([[(state, None if ok else 'bad')], [(envs[acct], None)], [(f'{units} units', 'dim')]], x=3)
        if not ok:
            c.put(3, f.y, 'to sign in:', 'dim')
            f.gap()
            c.put(5, f.y, f'aws sso login --profile {acct}', 'cmd')
            f.gap()
        if delete:
            delete_signin(f, acct)
    return f.frame()


# ---------------------------------------------------------------- the browser (screen 1, and its search)

HOME_KEYS = [('↑↓', 'move'), ('←→', 'out, in'), ('⏎', 'open'), ('/', 'find'), ('s', 'show'), ('w', 'watch'),
             ('p', 'plan'), ('a', 'apply'), ('q', 'quit')]
HOME_DROP = ('p', 'a', 'w', 's', '←→')

# The unit under the cursor, as every column view and the search show it.
PREVIEW = [  # (label, parts, more parts that fold onto the line where there's room)
    ('tier', [('production', None)], [('apply and destroy need you', 'dim')]),
    ('applied', [('3d ago', None), (' by ', 'dim'), ('n4p8', None), (' ✓', 'good')], None),
    ('drift', [('▲ ', 'warn'), ('aws_security_group.db', None)], [('found by k7f2 at 14:02', 'dim')]),
    ('in k7f2', [('+1', 'good'), (' ', None), ('~2', None), (' ', None), ('±1', 'bad'), ('  ', None),
                 ('waits for you', 'warn')], None),
    ('needs', [('platform/kms', None), (', ', 'faint'), ('platform/vpc', None)], None),
    ('needed by', [('api/service', None), (', ', 'faint'), ('ops/alarms', None)], None),
]


def preview_lines(x, e, rows, short=False, lines_of=None, changes=None):
    """The unit under the cursor's lines, in rows rows: what folds onto its
    line where there's room, else under it where there are rows, else goes;
    its changes in a run that holds it listed where there are rows left."""
    lines_of = PREVIEW if lines_of is None else lines_of
    changes = PLAN['api/database'] if changes is None else changes
    label_w = 11
    need = len(lines_of)
    lines = []
    for label, parts, more in lines_of:
        if more and x + label_w + W(parts) + 3 + W(more) <= e:
            lines.append((label, parts + [SEP] + more))
        elif more and need < rows:
            lines.append((label, parts))
            lines.append(('', more))
            need += 1
        else:
            lines.append((label, parts))
    left = rows - len(lines)
    chs = sorted(changes, key=lambda ch: r1.KIND_ORDER.index(ch[0]))
    if chs and left >= len(chs):
        at = next(i for i, (lb, _) in enumerate(lines) if lb.startswith('in ')) + 1
        for ch in reversed(chs):
            lines.insert(at, ('', items([ch], e - x - label_w, short=short)))
    return lines[:rows]


def preview(c, x, y, e, rows, short=False, lines_of=None, changes=None):
    """The unit under the cursor, from row y in rows rows (preview_lines)."""
    for label, parts in preview_lines(x, e, rows, short, lines_of, changes):
        c.put(x, y, label, 'dim')
        c.run(x + 11, y, cut_to(parts, e - x - 11))
        y += 1
    return y


GOING = [  # the runs going or waiting at 14:10: (mark, code, verb and target, state, time)
    (('?', 'warn.bold'), CODE, [('apply', None), (' ', None), (TARGET, None)],
     [('waits for your click and sign-in', 'warn'), SEP, ('✖1', 'bad'), (' ', None), ('▲3', 'warn')],
     [('expires in 52m', 'dim')]),
    (('⠋', 'accent'), 'm3q9', [('plan', None), (' ', None), ('acme-staging/staging/api', None)],
     [('agent · 4 of 6 planned', 'dim')], [('1m 12s', 'dim')]),
]


def runs_block(c, y, e, two_rows, rows=None):
    """The runs going or waiting, at the top of the browser."""
    rows = GOING if rows is None else rows
    for mark, code, what, state, t in rows:
        c.put(1, y, *mark)
        c.put(3, y, code, 'bold')
        c.run(9, y, what)
        c.right(e, y, t)
        if two_rows:
            y += 1
            c.run(9, y, state)
        else:
            c.run(42, y, state)
        y += 1
    return y


LOGINS = [('acme-prod', True, False), ('acme-staging', True, False), ('acme-shared', False, False)]


def login_rows(accts):
    return 1 if all(ok for _, ok, _ in accts) else 2


def logins(c, y, e, rows=2, accts=None):
    """The account logins: who's signed out, and the command to sign in,
    alone on its line. An account whose everyday credentials can delete in
    production carries ▲. With every account signed in, the command line goes."""
    accts = LOGINS if accts is None else accts
    full, ins = [], [a for a in accts if a[1]]
    for acct, ok, warn in accts:
        if full:
            full.append(('   ', None))
        full += [('✓', 'good') if ok else ('✗', 'bad'), (f' {acct}', None)]
        if warn:
            full += [(' ', None), ('▲', 'warn')]
        if not ok:
            full.append((' signed out; to sign in:', 'dim'))
    out = [a for a in accts if not a[1]]
    short = [('✓', 'good'), (f' {len(ins)} signed in', None)]
    if any(w for _, _, w in accts):
        short += [(' ', None), ('▲', 'warn')]
    for acct, _, _ in out:
        short += [('   ', None), ('✗', 'bad'), (f' {acct}', None), (' signed out:', 'dim')]
    c.run(1, y, full if 1 + W(full) <= e else short)
    for acct, _, _ in out[:1]:
        c.put(3, y + 1, f'aws sso login --profile {acct}', 'cmd')


def home_head(c, e):
    head(c, [('~/infra', None)], [[('3 accounts · 63 units', 'dim')], [('63 units', 'dim')]], e)


API = sorted([u for u in r1.UNITS if u.startswith('api/')], key=lambda u: (u != 'api/database', u))


UNITS_W = 35  # the units column, from its cursor mark to its drift mark


def unit_rows(c, x, y, rows, units):
    """The open folder's units, the cursor on the first, in rows rows: as
    many as fit, then how many more. Each is (name, last applied, drift)."""
    shown = units if len(units) <= rows else units[:rows - 1]
    for i, (name, last, drift) in enumerate(shown):
        cur = i == 0
        if cur:
            c.put(x - 1, y, '▌', 'key')
        c.put(x + 2, y, name, 'sel' if cur else None)
        c.put(x + 13, y, 'production', 'dim')
        c.put(x + 25, y, last, 'dim')
        if drift:
            c.put(x + 34, y, '▲', 'warn')
        if cur:
            c.band(y, r1.SELECTION, x - 1, x + UNITS_W)
        y += 1
    if len(shown) < len(units):
        c.put(x + 2, y, f'▼ {len(units) - len(shown)} more', 'dim')


def unit_headings(c, x, y):
    c.put(x + 2, y, 'unit', 'dim')
    c.put(x + 13, y, 'tier', 'dim')
    c.put(x + 25, y, 'applied', 'dim')


def project_rows(c, x, y, rows, folders):
    """The open account's folders, api open: (name, units, drift, still being searched)."""
    for i, (p, n, drift, finding) in enumerate(folders[:rows]):
        open_ = p == 'api'
        c.put(x + 2, y + i, p, 'bold' if open_ else None)
        c.put(x + 11, y + i, f'{n} units', 'dim')
        if finding:
            c.put(x + 11 + len(f'{n} units') + 1, y + i, '⠋', 'accent')
        if drift:
            c.put(x + 20, y + i, f'▲{drift}', 'warn')
        if open_:
            c.put(x + 24, y + i, '›', 'accent.bold')


def estate_rows(c, x, y, estate):
    """The accounts, the first open, each with its mark: a run waiting or going, or signed out."""
    for i, (acct, mark) in enumerate(estate):
        open_ = i == 0
        c.put(x + 2, y + i, acct, 'bold' if open_ else None)
        if mark:
            c.put(x + 23, y + i, *mark)
        if open_:
            c.put(x + 25, y + i, '›', 'accent.bold')


def titles(c, x, y, one_row, title, meta, e):
    """A column's title and its rollup, on two rows, or one where rows are short."""
    if one_row:  # the rollup only where it fits whole: the column before says it too
        c.run(x, y, title + [SEP] + meta if x + W(title + [SEP] + meta) <= e else cut_to(title, e - x))
        return
    c.run(x, y, cut_to(title, e - x))
    c.run(x, y + 1, cut_to(meta, e - x))


class Rows:
    """How a full-screen view gives way on a short terminal: each step frees a
    row, in order, until the view fits; what's still short, its list scrolls."""

    STEPS = ('gap_keys', 'gap_logins', 'title_rows', 'headings', 'gap_query')

    def __init__(self, h, need, steps=STEPS[:4]):
        self.gap_keys = self.gap_logins = self.gap_query = 1
        self.title_rows = 2
        self.headings = 1
        self.spare = h - need
        for step in steps:
            if self.spare >= 0:
                break
            setattr(self, step, getattr(self, step) - 1)
            self.spare += 1


# Runs before today, newest first, for home's recent runs: (state, code, verb,
# target, what, by, started, changes). Their codes are the runs that last
# applied acme-prod/production's units (round one's LAST).
EARLIER = [
    ('done', 'n4p8', 'apply', 'acme-prod/production/api', 'done · 3 units affected', 'agent', '3d ago', '~3'),
    ('done', 'c6y0', 'apply', 'acme-prod/production/web', 'done · 2 units affected', 'you', '4d ago', '~2'),
    ('done', 'g2l8', 'apply', 'acme-prod/production/auth', 'done · 4 units affected', 'agent', '6d ago', '+1 ~3'),
    ('done', 'e5b3', 'apply', 'acme-prod/production/ops', 'done · 3 units affected', 'agent', '1w ago', '+2 ~1'),
    ('done', 'j4s7', 'apply', 'acme-prod/production/data', 'done · 4 units affected', 'you', '9d ago', '+3 ~2'),
    ('done', 'x2w6', 'apply', 'acme-prod/production/api/queue', 'done', 'agent', '12d ago', '+2'),
]


class HomeWorld(NamedTuple):
    """What home shows: the header's right side, the runs going or waiting,
    the columns' rows and rollups, the unit under the cursor, the logins and
    the recent runs."""
    right: list         # the header's right side, its forms widest first
    going: list         # the runs going or waiting, as GOING
    estate: list        # (account, mark) for the accounts column
    estate_meta: list   # the accounts column's rollup
    acct_meta: list     # the folders column's rollup
    folders: list       # (name, units, drift, still being searched)
    unit_meta: list     # the units column's rollup
    units: list         # (name, last applied, drift), the cursor's first
    preview: list       # the unit under the cursor, as PREVIEW
    changes: list       # its changes in a run that holds it
    logins: list        # (account, signed in, everyday credentials can delete)
    recent: list        # recent runs, newest first, as RUNS has them
    longest: int        # the longest list in the whole tree, which the columns take


HOME = HomeWorld(
    right=[[('3 accounts · 63 units', 'dim')], [('63 units', 'dim')]],
    going=GOING,
    estate=[('acme-prod/production', ('?', 'warn.bold')), ('acme-staging/staging', ('⠋', 'accent')),
            ('acme-shared/shared', ('✗', 'bad'))],
    estate_meta=[('3 accounts', 'dim')],
    acct_meta=[('40 units', 'dim'), SEP, ('? ', 'warn'), (CODE, 'dim')],
    folders=[(p, sum(u.startswith(p + '/') for u in r1.UNITS),
              sum(u in r1.DRIFT for u in r1.UNITS if u.startswith(p + '/')), False) for p in r1.PROJECTS],
    unit_meta=[('8 units', 'dim'), SEP, ('▲1 drift', 'warn')],
    units=[(u.split('/')[1], r1.unit_last(u), u in r1.DRIFT) for u in API],
    preview=PREVIEW, changes=PLAN['api/database'], logins=LOGINS,
    recent=[r for r in RUNS if r[0] not in ('waiting', 'running')] + EARLIER,
    longest=max([len(r1.ACCOUNTS), len(r1.PROJECTS)] + [sum(u.startswith(p + '/') for u in r1.UNITS)
                                                         for p in r1.PROJECTS]))


def run_form(rows, e, narrow):
    """Where terrace runs' columns go for these rows, and the first form that fits."""
    state_x = 17 + max(len(r[3]) for r in rows) + 2
    at_x = state_x + max(len(r[4]) for r in rows) + 2
    by_x = at_x + max(len(r[6]) for r in rows) + 2
    ch_x = by_x + max(len(r[5]) for r in rows) + 2
    who = max(len(r[5]) for r in rows)
    form = 'all' if ch_x + max(len(r[7]) for r in rows) <= e else 'line' if by_x + who <= e else (
        'two' if not narrow else 'three')
    return (state_x, at_x, by_x, ch_x), form


def run_row(c, y, e, row, cols, form):
    """One run as terrace runs prints it, in the form given; returns the row after it."""
    state, code, verb, target, what, by, at, ch = row
    state_x, at_x, by_x, ch_x = cols
    m, st = RUN_MARK[state]
    what_style = {'waiting': 'warn', 'failed': 'bad', 'expired': 'dim', 'cancelled': 'dim'}.get(state)
    c.put(1, y, m, st)
    c.put(3, y, code, 'bold')
    c.put(9, y, verb, None)
    if form in ('all', 'line'):
        c.put(17, y, target, None)
        c.put(state_x, y, what, what_style)
        c.put(at_x, y, at, 'dim')
        c.put(by_x, y, by, 'dim')
        if form == 'all':
            c.run(ch_x, y, count_run_text(ch))
        return y + 1
    c.right(e, y, [(at, 'dim')])
    if form == 'two':
        c.put(17, y, target, None)
    y += 1
    if form == 'three':
        c.put(3, y, target, None)
        y += 1
    return groups_at(c, 17 if form == 'two' else 3, y, [[(what, what_style)], [(by, 'dim')]]
                     + ([count_run_text(ch)] if ch else []), e)


def recent_fit(rows, room, e, narrow):
    """How many recent runs fit in room rows, at least two, with a row to say
    how many more where they don't all fit: (k, cols, form), or None."""
    for k in range(len(rows), 1, -1):
        cols, form = run_form(rows[:k], e, narrow)
        scratch = r1.Screen(e + 1, 400)
        need = 0
        for row in rows[:k]:
            need = run_row(scratch, need, e, row, cols, form)
        if need + (k < len(rows)) <= room:
            return k, cols, form
    return None


def recent_runs(c, y, e, rows, fit):
    """Recent runs from row y: the title, then the runs that fit, then how many more."""
    k, cols, form = fit
    c.put(1, y, 'recent runs', 'bold')
    y += 1
    for row in rows[:k]:
        y = run_row(c, y, e, row, cols, form)
    if k < len(rows):
        c.put(3, y, f'▼ {len(rows) - k} more', 'dim')


def home(w, h, world=None):
    """3A: Miller columns. Four columns from 160 columns (the accounts, the
    folders, the units, the unit under the cursor), three from 100, two from
    70 with the unit under the cursor beneath them, one below that. Recent
    runs under them where there's room for a blank row, the title and two
    runs (decisions 29 and 31)."""
    world = HOME if world is None else world
    c = r1.Screen(w, h)
    e = w - 1
    head(c, [('~/infra', None)], world.right, e)
    top = runs_block(c, 2, e, w < SHORT, world.going) + 1 if world.going else 2
    ncols = 4 if w >= 160 else 3 if w >= 100 else 2 if w >= NARROW else 1
    below = ncols < 3
    prev_rows = 1 + len(world.preview)  # under the columns: its title, and its lines folded
    n_logins = login_rows(world.logins)
    # the columns: titles, headings, the list; the preview; the logins; the keys
    r = Rows(h, top + 2 + 1 + world.longest + (1 + prev_rows if below else 0) + 1 + n_logins + 1 + 1)
    keys_y = h - 1
    logins_y = keys_y - r.gap_keys - n_logins
    end = logins_y - r.gap_logins  # the row after the columns, and the preview under them
    extra = max(r.spare, 0)
    grow = min(extra, len(world.changes)) if below else 0  # rows to spare go to the preview's changes first
    list_end = end - (1 + prev_rows + grow if below else 0)
    xs = {4: [1, 31, 59, 97], 3: [1, 29, 67], 2: [1, 29], 1: [1]}[ncols]
    names = {4: ['estate', 'projects', 'units', 'preview'], 3: ['projects', 'units', 'preview'],
             2: ['projects', 'units'], 1: ['units']}[ncols]
    col = dict(zip(names, xs))
    edge = {n: (xs[i + 1] - 3 if i + 1 < len(xs) else e) for i, n in enumerate(names)}
    list_top = top + r.title_rows + r.headings
    # recent runs: the columns take the rows the longest list needs, or the
    # unit under the cursor with its changes where it's beside them
    fit = None
    if world.recent:
        if below:
            foot = list_top + world.longest
            n_prev = len(preview_lines(1, e, 99, w < SHORT, world.preview, world.changes))
            recent_y = foot + 1 + 1 + n_prev + 1
        else:
            foot = list_top + max(world.longest, len(preview_lines(col['preview'], e, 99, False, world.preview,
                                                                   world.changes)))
            recent_y = foot + 1
        fit = recent_fit(world.recent, end - recent_y - 1, e, w < NARROW)
        if fit:
            list_end = foot
    for x in xs[1:]:
        c.vline(x - 2, top, list_end - top, 'rule')
    one = r.title_rows == 1
    if 'estate' in col:
        titles(c, col['estate'], top, one, [('~/infra', 'bold')], world.estate_meta, edge['estate'])
    if 'projects' in col:
        titles(c, col['projects'], top, one, [('acme-prod/production', 'bold')], world.acct_meta, edge['projects'])
    unit_title = [('api', 'bold'), SEP, (REGION, 'dim')]
    if ncols == 1:
        unit_title = [('acme-prod/production', 'dim'), (' › ', 'faint')] + unit_title
    titles(c, col['units'], top, one, unit_title, world.unit_meta, edge['units'])
    if 'preview' in col:
        titles(c, col['preview'], top, one, [('api/database', 'bold')],
               [('acme-prod/production/api/eu-west-1', 'dim')], e)
    if r.headings:
        unit_headings(c, col['units'], top + r.title_rows)
    rows = list_end - list_top
    if 'estate' in col:
        estate_rows(c, col['estate'], list_top, world.estate)
    if 'projects' in col:
        project_rows(c, col['projects'], list_top, rows, world.folders)
    unit_rows(c, col['units'], list_top, rows, world.units)
    if 'preview' in col:
        preview(c, col['preview'], list_top, e, rows, lines_of=world.preview, changes=world.changes)
    if below:
        py = list_end + 1
        c.run(1, py, cut_to([('api/database', 'bold'), ('  ', None),
                             ('acme-prod/production/api/eu-west-1', 'dim')], e - 1))
        preview(c, 1, py + 1, e, (n_prev if fit else end - py - 1), short=w < SHORT, lines_of=world.preview,
                changes=world.changes)
    if fit:
        recent_runs(c, recent_y, e, world.recent, fit)
    logins(c, logins_y, e, accts=world.logins)
    keyline(c, keys_y, HOME_KEYS, HOME_DROP)
    return c


# ---------------------------------------------------------------- the search behind / (3B's tree)

QUERY = 'datab'
TREE_LEAST = 10  # the rows the tree keeps before anything else gives way; past them it scrolls


def tree_rows():
    """The estate trimmed to what matches the search, as round one's 3B: each
    row (kind, cells), kind 'account', 'project', 'unit' or 'more'."""
    estates = [
        ('acme-prod/production', 'production', {p: [u.split('/')[1] for u in r1.UNITS if u.startswith(p + '/')]
                                                for p in r1.PROJECTS}),
        ('acme-staging/staging', 'staging', r1.STAGING),
        ('acme-shared/shared', 'shared', r1.SHARED),
    ]
    out, matched = [], 0
    for acct, tier, projects in estates:
        hits = {}
        for p, units in projects.items():
            for u in units:
                m = r1.fuzzy(QUERY, f'{p}/{u}')
                if m is not None:
                    hits.setdefault(p, []).append((u, m))
        n_hits = sum(map(len, hits.values()))
        matched += n_hits
        out.append(('account', dict(acct=acct, tier=tier, units=sum(map(len, projects.values())), hits=n_hits)))
        names = [p for p in projects if p in hits]
        rest = len(projects) - len(names)
        for i, p in enumerate(names):
            last_p = i == len(names) - 1 and not rest
            m_p = set()
            for _, m in hits[p]:
                m_p |= {k for k in m if k < len(p)}
            out.append(('project', dict(acct=acct, p=p, last=last_p, match=m_p, units=len(projects[p]))))
            stem = '   ' if last_p else '│  '
            left = len(projects[p]) - len(hits[p])
            for j, (u, m) in enumerate(hits[p]):
                last_u = j == len(hits[p]) - 1 and not left
                out.append(('unit', dict(acct=acct, tier=tier, p=p, u=u, m=m, guide=stem + ('└─' if last_u else '├─'))))
            if left:
                out.append(('more', dict(guide=stem + '└─', text=f'{left} more')))
        if rest and hits:
            out.append(('more', dict(guide='└─', text=f'{rest} more {"folders" if rest > 1 else "folder"}')))
    return out, matched


def tree_row(c, y, kind, d, cols, e):
    """One row of the trimmed tree, its columns as cols has them (None where
    a column is left out at this width)."""
    x_tier, x_last, x_flag = cols['tier'], cols['last'], cols['flag']
    if kind == 'account':
        c.put(3, y, d['acct'], 'bold')
        if x_tier is not None:
            c.put(x_tier, y, d['tier'], 'dim')
        roll = [[(f'{d["units"]} units', 'dim')]] if cols['counts'] else []
        roll.append([(f'{d["hits"]} match', None)] if d['hits'] else [('no match', 'dim')])
        if d['acct'] == TARGET:
            roll += [[('▲1', 'warn')], [('? ', 'warn.bold'), (CODE, None)]]
        if d['acct'].startswith('acme-staging'):
            roll += [[('⠋ ', 'accent'), (r1.OTHER[0], None)]]
        c.run(cols['roll'], y, cut_to(joined(roll), e - cols['roll']))
    elif kind == 'project':
        c.put(3, y, '└─' if d['last'] else '├─', 'faint')
        for k, ch in enumerate(d['p']):
            c.put(6 + k, y, ch, 'accent.bold' if k in d['match'] else None)
        c.run(6 + len(d['p']), y, [(' · ', 'faint'), (REGION, 'dim')])
        pr = [[(f'{d["units"]} units', 'dim')]]
        if d['acct'] == TARGET and d['p'] == 'api':
            pr.append([('▲1', 'warn')])
        if d['acct'].startswith('acme-staging') and d['p'] == 'api':
            pr.append([('⠋ ', 'accent'), (r1.OTHER[0], None)])
        c.run(cols['roll'], y, joined(pr))
    elif kind == 'unit':
        c.put(3, y, d['guide'], 'faint')
        off = len(d['p']) + 1
        for k, ch in enumerate(d['u']):
            c.put(9 + k, y, ch, 'accent.bold' if (k + off) in d['m'] else None)
        full = f'{d["p"]}/{d["u"]}'
        if x_tier is not None:
            c.put(x_tier, y, d['tier'], 'dim')
        if d['acct'] == TARGET:
            if x_last is not None:
                c.put(x_last, y, r1.unit_last(full), 'dim')
                if cols['by'] is not None:
                    c.put(cols['by'], y, r1.LAST[full][1], 'dim')
            if full in r1.DRIFT:
                c.run(x_flag, y, [('▲ drift', 'warn')])
            if full in PLAN:
                c.run(x_flag + 9, y, [('? ', 'warn'), (CODE, None), (' ', None)] + r1.count_parts(PLAN[full]))
        elif d['acct'].startswith('acme-staging') and d['p'] == 'api':
            c.run(x_last if x_last is not None else x_flag, y, [('⠋ ', 'accent'), (f'planning in {r1.OTHER[0]}', None)])
        elif x_last is not None:
            c.put(x_last, y, '2d ago', 'dim')
        if d['acct'] == TARGET and full == 'api/database':
            c.put(0, y, '▌', 'key')
            c.band(y, r1.SELECTION, 0, cols['band'])
    else:
        c.put(3, y, d['guide'], 'faint')
        c.put(9 if len(d['guide']) > 2 else 6, y, d['text'], 'dim')


def search(w, h):
    """/ on the browser: 3B's tree, trimmed to what matches, the search at its
    foot. From 160 columns the unit under the cursor shows beside it."""
    c = r1.Screen(w, h)
    e = w - 1
    home_head(c, e)
    two_rows = w < SHORT
    y = runs_block(c, 2, e, two_rows) + 1
    side = w >= 160
    te = 108 if side else e  # the tree's right edge
    if w >= 100:
        cols = dict(tier=50, last=64, by=73, flag=82, roll=64, counts=True)
    elif w >= NARROW:
        cols = dict(tier=None, last=30, by=None, flag=40, roll=30, counts=True)
    else:
        cols = dict(tier=None, last=None, by=None, flag=26, roll=26, counts=False)
    cols['band'] = te + 1 if side else w
    rows, matched = tree_rows()
    # the headings, the tree; a gap, the query; a gap, the logins; a gap, the keys
    r = Rows(h, y + 1 + min(len(rows), TREE_LEAST) + 1 + 1 + 1 + 2 + 1 + 1,
             steps=('gap_keys', 'gap_logins', 'headings', 'gap_query'))
    keys_y = h - 1
    logins_y = keys_y - r.gap_keys - 2
    query_y = logins_y - r.gap_logins - 1
    tree_end = query_y - r.gap_query  # the row after the tree
    if r.headings:
        c.put(3, y, 'target', 'dim')
        if cols['tier'] is not None:
            c.put(cols['tier'], y, 'tier', 'dim')
        if cols['last'] is not None:
            c.put(cols['last'], y, 'applied', 'dim')
        y += 1
    room = tree_end - y
    shown = rows if len(rows) <= room else rows[:room - 1]
    for i, (kind, d) in enumerate(shown):
        tree_row(c, y + i, kind, d, cols, te)
    if len(shown) < len(rows):
        c.put(3, y + len(shown), f'▼ {len(rows) - len(shown)} more below', 'dim')
    if side:
        x = te + 3
        c.vline(te + 1, 2 + 3, tree_end - 5, 'rule')
        c.run(x, y - 1 if r.headings else y, cut_to([('api/database', 'bold'), ('  ', None),
                                                      ('acme-prod/production/api/eu-west-1', 'dim')], e - x))
        preview(c, x, y + 1, e, tree_end - y - 1)
    c.put(1, query_y, '/', 'key')
    c.put(3, query_y, QUERY, 'field')
    c.put(3 + len(QUERY), query_y, ' ', 'cursor')
    tail = [(f'{matched} of {r1.TOTAL_UNITS} units match', None), SEP, ('esc', 'key'), (' clears', 'dim')]
    if 4 + len(QUERY) + 2 + W(tail) > e:
        tail = [(f'{matched} match', None), SEP, ('esc', 'key'), (' clears', 'dim')]
    c.right(e, query_y, tail)
    logins(c, logins_y, e)
    keyline(c, keys_y, HOME_KEYS, HOME_DROP)
    return c


# ---------------------------------------------------------------- the drill-down (screen 7)


def show_head(c, e, what, fold):
    """The drill-down's header: what's open, and the run it's in. Where rows
    are short and there's room, the run folds onto the first line."""
    run = [('apply', None), (' ', None), (TARGET, None), SEP, ('waits for your click and sign-in', 'warn'), SEP,
           ('expires in 52m', 'dim')]
    left = [('show', 'bold'), (' ', None), (f'{CODE} {what}' if what else CODE, None)]
    rights = [[(f'{REGION} · ', 'dim'), (CODE, 'bold')], [(CODE, 'bold')]]
    if fold and 1 + 7 + 3 + W(left) + 3 + W(run) + 2 + W(rights[-1]) <= e:
        head(c, left + [SEP] + run, rights, e)
        return 1
    head(c, left, rights, e)
    groups = [run[:3], run[4:5], run[6:7]]
    return groups_at(c, 1, 1, groups, e)


def change_rows(res, right, narrow):
    """One resource's changes in the unit view, as rows of (x, parts): its
    address and what happens to it, then each attribute that changes, old to
    new. Where an attribute's line doesn't fit, old and new stack under it."""
    k, addr, verb, flag, attrs, after = res
    x = 2
    rows = [[(x, [(k, r1.KIND[k]), (' ', None), (addr, 'bold'), ('  ', None), (verb, r1.KIND[k])]
              + ([SEP] + flag if flag else []))]]
    nx = x + (2 if narrow else 4)   # an attribute's name
    ax = x + 4 + 22                 # its value, where the line has room
    sx = x + (4 if narrow else 6)   # a value stacked under its name
    whys_fit = all(not why or ax + 32 + len(why) <= right for name, old, new, why in attrs if new is None)
    for name, old, new, why in attrs:
        if name == 'policy':
            rows.append([(nx, [(name, None)]), (ax if not narrow else nx + len(name) + 2,
                                                 [('JSON', 'dim'), SEP, ('3 lines change', 'dim')])])
            for sign, text in r1.POLICY:
                st = {'-': 'bad', '+': 'good', ' ': 'dim'}[sign]
                for i, part in enumerate(r1.hard_wrap(text, right - sx - 2 - (2 if narrow else 0))):
                    rows.append([(sx, [(sign if i == 0 else ' ', st)]), (sx + 2 + (2 if i else 0), [(part, st)])])
            continue
        if new is None:  # a set's members, added or removed
            sign = old[0]
            line = [(nx, [(name, None)])] if name else []
            if not narrow and whys_fit:
                line.append((ax, [(old, 'bad' if sign == '-' else 'dim')]))
                if why:
                    line.append((ax + 32, [(why, 'warn' if sign == '-' else 'dim')]))
                rows.append(line)
                continue
            if name:
                rows.append(line)
            members = [o for n_, o, nw, _ in attrs if nw is None and o]
            wx = sx + max(len(o) for o in members) + 3
            if why and wx + max(len(wy) for *_, wy in attrs if wy) <= right:
                rows.append([(sx, [(old, 'bad' if sign == '-' else 'dim')]),
                             (wx, [(why, 'warn' if sign == '-' else 'dim')])])
            else:
                rows.append([(sx, [(old, 'bad' if sign == '-' else 'dim')])])
                if why:
                    rows.append([(sx + 4, [(why, 'warn' if sign == '-' else 'dim')])])
            continue
        if old is None:
            if ax + len(new) <= right and not narrow:
                rows.append([(nx, [(name, None)]), (ax, [(new, 'good')])])
            else:
                vx = nx + max(len(a[0]) for a in attrs) + 2
                rows.append([(nx, [(name, None)]), (vx, [(new, 'good')])])
            continue
        parts = [(old, 'bad'), (' → ', 'dim'), (new, 'good')]
        if not narrow and ax + W(parts) + (3 + len(why) if why else 0) <= right:
            line = [(nx, [(name, None)]), (ax, parts)]
            if why:
                line.append((ax + W(parts) + 3, [(why, 'bad')]))
            rows.append(line)
        else:
            line = [(nx, [(name, None)])]
            if why:
                line.append((nx + len(name) + 2, [(why, 'bad')]))
            rows.append(line)
            rows.append([(sx, [('- ', 'bad'), (old, 'bad')])])
            rows.append([(sx, [('+ ', 'good'), (new, 'good')])])
    if after:
        rows.append([(nx, [(f'· {after}', 'dim')])])
    return rows


def boxed(c, top, bottom, rows, title, w):
    """A box from row top to row bottom with its title on its edge, holding
    rows (each [(x, parts)]) from its first inside row; what's below it says
    how many more."""
    c.box(0, top, w, bottom - top + 1, 'rule')
    c.run((w - W(title)) // 2, top, title)
    room = bottom - top - 1
    shown = rows[:room]
    for i, row in enumerate(shown):
        for x, parts in row:
            c.run(x, top + 1 + i, parts)
    if len(rows) > room:
        more = f' ▼ {len(rows) - room} more '
        c.put(w - 2 - len(more), bottom, more, 'dim')


def crumbs(c, y, e, trail, rights):
    parts = []
    for i, t in enumerate(trail):
        if i:
            parts += [(' ', None), ('›', 'faint'), (' ', None)]
        parts.append((t, 'crumb' if i == len(trail) - 1 else 'crumb.dim'))
    c.run(2, y, parts)
    for r in rights:
        if 2 + W(parts) + 2 + W(r) <= e:
            c.right(e, y, r)
            break


def unit_view(w, h):
    """4A: api/database's changes in k7f2, one view at a time, the
    breadcrumbs at the foot. The box fills the screen; what's below it
    scrolls."""
    c = r1.Screen(w, h)
    e = w - 1
    short = h < 20
    y = show_head(c, e, 'api/database', short)
    top = y if short else y + 1
    bottom = h - 3
    narrow = w < NARROW
    rows = [] if short else [[]]
    for res in r1.DB:
        rows += change_rows(res, w - 2, narrow) + [[]]
    title = [(' changes', 'accent.bold'), SEP, ('api/database', 'bold'), (' [4 resources] ', 'dim')]
    boxed(c, top, bottom, rows, title, w)
    n = sorted(PLAN).index('api/database') + 1
    crumbs(c, h - 2, e, [CODE, 'api/database', 'changes'],
           [[(f'unit {n} of {len(PLAN)} in ', 'dim'), (CODE, 'dim')], [(f'{n} of {len(PLAN)}', 'dim')]])
    keyline(c, h - 1, [('↑↓', 'scroll'), ('⏎', 'resource'), ('esc', 'back'), ('l', 'log'), ('n', 'next unit'),
                       ('a', 'approve'), ('q', 'quit')], drop=('l', 'n', '↑↓', '⏎'))
    return c


def wrap_value(text, n):
    """A value in lines of n cells, every character kept, broken after a
    space, a dot, a colon, a slash or a dash where one falls near the end."""
    out = []
    while tg.width_of(text) > n:
        cut = max(text.rfind(ch, 0, n) for ch in ' .:/-') + 1
        if cut < n * 2 // 3:
            cut = n
        out.append(text[:cut].rstrip(' '))
        text = text[cut:].lstrip(' ')
    return out + [text]


AFTER_W = 26  # the after column's need: a new value and why it forces a replacement


def attr_rows(right, wide):
    """aws_db_instance.main in full: what changes, before and after; what's
    known only after apply; then what doesn't change, once. Side by side where
    the before column has 30 cells or more, else each value under its name."""
    x, nx = 2, 4
    rows = []
    what = [('±', 'bad'), (' ', None), ('replace', 'bad'), SEP, ('✖ ', 'bad'), ('holds data', 'bad')]
    counts = [('2 change', None), (', ', 'dim'), ('6 known only after apply', 'dim'), (', ', 'dim'),
              ('20 unchanged', 'dim')]
    if x + W(what + [SEP] + counts) <= right:
        rows.append([(x, what + [SEP] + counts)])
    else:
        rows += [[(x, what)], [(x, counts)]]
    rows.append([])
    name_w = max(len(a[1]) for a in DB_MAIN) + 2
    bx = nx + name_w
    changing = [a for a in DB_MAIN if a[0] != ' ']
    if wide:
        col = min(max(len(a[2]) for a in changing), right - bx - 3 - AFTER_W)
        ax = bx + col + 3
        rows.append([(nx, [('attribute', 'dim')]), (bx, [('before', 'dim')]), (ax, [('after', 'dim')])])
    for kind, name, before, after, why in changing:
        mark = (x, [('~', None if kind == '~' else 'dim')])
        a_parts = [(after, 'good')] if after else [('known after apply', 'dim')]
        if why:
            a_parts = a_parts + [('  ', None), (why, 'bad')]
        if wide:
            bl = wrap_value(before, col)
            for i, part in enumerate(bl):
                row = [mark, (nx, [(name, None)]), (ax, a_parts)] if i == 0 else []
                rows.append(row + [(bx, [(part, 'bad')])])
        elif after:
            rows.append([mark, (nx, [(name, None)])] + ([(nx + len(name) + 2, [(why, 'bad')])] if why else []))
            for sign, value, st in (('- ', before, 'bad'), ('+ ', after, 'good')):
                for i, part in enumerate(wrap_value(value, right - nx - 4)):
                    rows.append([(nx + 2, [(sign if i == 0 else '  ', st), (part, st)])])
        else:  # known only after apply: said on its name's line, the value it had under it
            rows.append([mark, (nx, [(name, None)]), (nx + len(name) + 2, [('known after apply', 'dim')])])
            for i, part in enumerate(wrap_value(before, right - nx - 4)):
                rows.append([(nx + 2, [('- ' if i == 0 else '  ', 'bad'), (part, 'bad')])])
    rows.append([])
    rows.append([(nx, [('20 unchanged', 'dim')])])
    for kind, name, before, after, why in DB_MAIN:
        if kind != ' ':
            continue
        style = 'dim' if before != '(sensitive)' else 'warn'
        if bx + len(before) <= right:
            rows.append([(nx, [(name, None)]), (bx, [(before, style)])])
        elif wide:
            for i, part in enumerate(wrap_value(before, right - bx)):
                rows.append(([(nx, [(name, None)])] if i == 0 else []) + [(bx, [(part, style)])])
        else:
            rows.append([(nx, [(name, None)])])
            for part in wrap_value(before, right - nx - 2):
                rows.append([(nx + 2, [(part, style)])])
    return rows


def resource_view(w, h):
    """One resource in full, before and after: Enter on it in the unit view,
    or terrace show k7f2 aws_db_instance.main."""
    c = r1.Screen(w, h)
    e = w - 1
    short = h < 20
    y = show_head(c, e, 'aws_db_instance.main', short)
    top = y if short else y + 1
    bottom = h - 3
    rows = ([] if short else [[]]) + attr_rows(w - 2, w - 2 - 4 - 25 - 3 - AFTER_W >= 30)
    title = [(' aws_db_instance.main', 'accent.bold'), SEP, ('api/database', 'bold'), (' [28 attributes] ', 'dim')]
    if W(title) > w - 4:
        title = [(' aws_db_instance.main ', 'accent.bold')]
    boxed(c, top, bottom, rows, title, w)
    crumbs(c, h - 2, e, [CODE, 'api/database', 'aws_db_instance.main'],
           [[('resource 1 of 4 in api/database', 'dim')], [('1 of 4', 'dim')]])
    keyline(c, h - 1, [('↑↓', 'scroll'), ('esc', 'back'), ('n', 'next resource'), ('l', 'log'), ('a', 'approve'),
                       ('q', 'quit')], drop=('l', 'n', '↑↓'))
    return c


# ---------------------------------------------------------------- text outside the terminal (screen 10)

CHAT_SUMMARY = [  # terrace's compact summary, as the agent pastes it: (mark, mark style, text)
    ('', None, f'terrace {CODE} · apply {TARGET} · tier production'),
    ('', None, 'planned 14:02 · expires 15:02 · needs your click and sign-in'),
    ('', None, ''),
    ('✖', 'bad', 'replaces aws_db_instance.main (api/database): engine_version 15.4 → 16.1 forces replacement; '
                 'it holds data'),
    ('▲', 'warn', 'destroys aws_lb_listener_rule.legacy_redirect (api/alb)'),
    ('▲', 'warn', 'destroys aws_route53_record.old_api (api/dns)'),
    ('▲', 'warn', 'drift: aws_security_group.db changed outside terrace (api/database); this apply puts it back'),
    ('·', 'note', 'imports aws_s3_bucket.logs cleanly (data/bucket)'),
    ('·', 'note', 'data/etl waits for round 2: planned against mock outputs from data/stream'),
    ('', None, ''),
    ('', None, '+17 add · ~20 change · ±1 replace · -2 destroy · ←1 import'),
    ('', None, '24 units change, 16 unchanged'),
    ('', None, ''),
    ('', None, 'to see it in full, and approve it there:'),
    ('', 'cmd', f'terrace watch {CODE}'),
]
PROMPT_LINE = (f'terrace {CODE}: apply {TARGET} (tier production) · +17 ~20 ±1 -2 ←1 · ✖ replaces '
               f'aws_db_instance.main, which holds data · ▲ 2 destroys, 1 drift · then the delete sign-in')


def chat(w):
    """The agent's message in Claude Code: terrace's compact summary, pasted
    unchanged, then the agent's own read, labelled as its own. Claude Code
    wraps each line at the width, two cells in."""
    f = Flow(w)
    f.L, f.e = w, w - 1
    f.c = r1.Screen(w, 200)
    c = f.c
    c.put(0, f.y, '●', None)
    lead = 'The apply is planned and waiting for you. terrace\'s summary:'
    for line in r1.wrap(lead, w - 3):
        c.put(2, f.y, line, None)
        f.gap()
    f.gap()
    for mark, st, text in CHAT_SUMMARY:
        if not mark and not text:
            f.gap()
            continue
        full = f'{mark} {text}' if mark else text
        for i, line in enumerate(r1.wrap(full, w - 3)):
            if i == 0 and mark:
                c.put(2, f.y, mark, st)
                c.put(4, f.y, line[2:], None)
            else:
                c.put(2, f.y, line, st)
            f.gap()
    f.gap()
    for i, line in enumerate(r1.wrap('My read, as the agent: ' + r1.AGENT_NOTE, w - 3)):
        if i == 0:
            c.run(2, f.y, [('My read, as the agent:', 'bold'), (line[len('My read, as the agent:'):], None)])
        else:
            c.put(2, f.y, line, None)
        f.gap()
    return f.frame()


def prompt(w):
    """Claude Code's permission prompt for terrace approve, with terrace's
    one-line summary as the reason. Approximate: Claude Code draws the
    prompt; terrace writes the reason."""
    f = Flow(w)
    f.L, f.e = w, w - 1
    f.c = r1.Screen(w, 60)
    c = f.c
    inner = w - 4
    body = [('Bash command', 'bold'), None, ('  terrace approve k7f2', None), ('  Approve the apply, as you asked', 'dim'),
            None]
    lines = []
    for item in body:
        lines.append(item)
    for line in r1.wrap(PROMPT_LINE, inner):
        lines.append((line, None))
    lines += [None, ('Do you want to proceed?', None), ('❯ 1. Yes', 'bold'),
              ('  2. No, and tell Claude what to do differently', 'dim')]
    lines = [l if l is None or W([l]) <= inner else (tg.cut(l[0], inner), l[1]) for l in lines]
    c.box(0, 0, w, len(lines) + 2, 'rule', kind='round')
    for i, item in enumerate(lines, 1):
        if item:
            c.put(2, i, item[0], item[1])
    f.y = len(lines) + 2
    return f.frame()


# ---------------------------------------------------------------- round 4: the screens round three didn't draw

# The world past 14:11. k7f2 planned every unit by 1m 52s, the last nine in
# PLAN_REST's order. After k7f2 is done at 14:26: p2g7, Lee's apply of
# staging's api at 14:36, in a tier that needs no approval; b6m3, Lee's plan
# of acme-prod/production at 14:45, which finds nothing left to change; r6d9,
# the agent's destroy of staging's data at 15:05. The plan's offer, the
# rejection, the cancel, the detach and the sign-in's states are k7f2 going
# other ways, as round three's failure is; u3k9 is the morning's click-only
# apply.
PLAN_REST = [('api/service', '9.3s'), ('data/warehouse', '12.8s'), ('web/cdn', '44.0s'), ('api/dns', '5.6s'),
             ('web/dns', '4.9s'), ('data/alarms', '3.8s'), ('ops/alarms', '4.4s'), ('ops/dashboards', '3.1s'),
             ('web/service', '7.1s')]
PLAN_ALL = PLAN_DONE + PLAN_REST
assert sorted(u for u, _ in PLAN_ALL) == sorted(r1.UNITS)
CODE_EXPIRED = '14:20'  # the sign-in's code, ten minutes after the click
CANCELLED = '14:17'     # Ctrl-C, then c, 6m 41s into the apply
FINISHING = [('data/warehouse', '2m 31s'), ('ops/iam', '2m 06s'), ('web/cdn', '4m 47s'), ('api/database', '9m 52s')]
assert sorted(u for u, _ in FINISHING) == sorted(r[0] for r in r1.RUNNING)


def close_head(f, mark, groups, t=None):
    """A run's close: its mark, its code and how it ended, and the run's time at the right edge."""
    c, e = f.c, f.e
    c.put(1, f.y, *mark)
    if t:
        c.right(e, f.y, [(t, 'dim')])
    f.y = groups_at(c, 3, f.y, groups, e, first_e=e - (len(t) + 2 if t else 0))


def units_counted(f, n, plan, word='units'):
    """A close row's value: how many units, then their totals, on one line where they fit."""
    one = [(f'{n} {word}', None), ('  ', None)] + count_run(totals_of(plan))
    return [one] if 16 + W(one) <= f.e else [[(f'{n} {word}', None)], count_run(totals_of(plan))]


def plan_lines(f):
    """k7f2's plan as it settled above the block: each unit with changes, in the order it was planned."""
    for u, t in PLAN_ALL:
        if u not in PLAN:
            continue
        if u in r1.ROUND2:
            round2_unit(f, u, r1.ROUND2[u], r1.count_parts(PLAN[u]), [(t, 'dim')])
        else:
            unit_line(f, r1.MARK['planned'], u, r1.count_parts(PLAN[u]), changes_of(PLAN[u]), [(t, 'dim')])


# ---- 1. a plan's close (decision 34)

K7F2_PLAN = K7F2._replace(verb='plan', note=None, keys=[('a', 'apply, then sign in'), ('q', 'done')])
OFFER = f"Apply {CODE}'s plan to {TARGET}?"


def plan_offer(w):
    """terrace plan, done with changes: its summary, then the offer to apply
    its own saved plan. This plan replaces and destroys, so a goes on to the
    sign-in, as the approval question's a does."""
    f = Flow(w)
    summary_body(f, K7F2_PLAN)
    f.c.put(1, f.y, OFFER, 'bold')
    keyline(f.c, f.y + 1, K7F2_PLAN.keys)
    f.gap(2)
    return f.frame(trailing=1)


def plan_withdrawn(w):
    """The offer an hour on: the plan expired at 15:02, so the offer is
    withdrawn, the run closes, and next says to plan again."""
    f = Flow(w)
    summary_body(f, K7F2_PLAN)
    answered(f, OFFER, [(f'expired {K7F2.expires}', 'dim')])
    f.gap()
    close_head(f, ('◷', 'dim'), [[(f'{CODE} expired {K7F2.expires}', 'bold')]])
    close_rows(f, [('not applied', units_counted(f, len(PLAN), PLAN)),
                   ('unchanged', [[(f'{len(r1.UNCHANGED)} units', 'dim')]])])
    f.gap()
    next_steps(f, [('plan again to apply it', f'terrace plan {TARGET}')])
    return f.frame()


def plan_none(w):
    """b6m3: Lee plans acme-prod/production once k7f2 is done, and nothing is
    left to change. No summary and no question: the close."""
    f = Flow(w)
    rest = run_head(f, 'plan', TARGET, 'b6m3')
    f.gap(2)
    f.groups([[('started 14:45 by you', None)], [('tier production', None)], [('40 units', None)]] + rest)
    f.gap()
    close_head(f, ('✓', 'good'), [[('b6m3 planned', 'bold')], [('no changes', None)]], '1m 47s')
    close_rows(f, [('unchanged', [[('40 units', 'dim')]])])
    return f.frame()


# ---- 2. a destroy (decision 35)

DESTROY_TARGET = 'acme-staging/staging/data'
R6D9_PLAN = {  # staging's data folder: its units, named from the target (decision 32), and what each destroys
    'bucket': ['aws_s3_bucket.raw', 'aws_s3_bucket_policy.raw', 'aws_s3_bucket_versioning.raw',
               'aws_s3_bucket_server_side_encryption_configuration.raw', 'aws_s3_bucket_public_access_block.raw',
               'aws_s3_bucket_lifecycle_configuration.raw', 'aws_s3_bucket_notification.raw'],
    'database': ['aws_db_instance.main', 'aws_kms_key.db', 'aws_secretsmanager_secret.db_password',
                 'aws_db_subnet_group.main', 'aws_db_parameter_group.pg16', 'aws_security_group.db',
                 'aws_vpc_security_group_ingress_rule.db_from_app', 'aws_kms_alias.db',
                 'aws_secretsmanager_secret_version.db_password', 'aws_iam_role.rds_monitoring',
                 'aws_iam_role_policy_attachment.rds_monitoring'],
    'stream': ['aws_kinesis_stream.events', 'aws_kinesis_firehose_delivery_stream.events', 'aws_iam_role.firehose',
               'aws_iam_role_policy.firehose', 'aws_cloudwatch_log_group.firehose'],
    'etl': ['aws_glue_job.events', 'aws_glue_trigger.hourly', 'aws_iam_role.glue', 'aws_iam_role_policy.glue',
            'aws_s3_object.etl_script'],
}
R6D9_PLAN = {u: [('-', a, '') for a in addrs] for u, addrs in R6D9_PLAN.items()}
HOLDS_DATA = {'aws_s3_bucket.raw', 'aws_db_instance.main', 'aws_kms_key.db', 'aws_secretsmanager_secret.db_password'}
_red = [('red', f'destroys {a}', u, 'it holds data') for u in sorted(R6D9_PLAN) for _, a, _ in R6D9_PLAN[u]
        if a in HOLDS_DATA]
_amber = sum(len(chs) for chs in R6D9_PLAN.values()) - len(_red)
R6D9 = Run('r6d9', 'destroy', DESTROY_TARGET, 'staging', '15:06', '16:06', '59m', 'click and sign-in',
           _red + [('amber', f'{_amber} resources destroyed', '', '')], R6D9_PLAN, [], [], {}, None,
           [('a', 'approve, then sign in'), ('r', 'reject'), ('d', 'details')])


def destroy(w):
    """The agent's destroy of staging's data, planned and waiting: the red
    flags one by one, the amber destroys folded into one line, and destroyed
    or replaced listing every resource. The units are named from the target."""
    f = Flow(w)
    f.xc = 3 + max(len(u) for u in R6D9_PLAN) + 1
    f.xi = f.xc + 10
    summary_body(f, R6D9)
    f.c.put(1, f.y, f'Destroy {DESTROY_TARGET} with {R6D9.code}?', 'bold')
    keyline(f.c, f.y + 1, R6D9.keys)
    f.gap(2)
    return f.frame(trailing=1)


# ---- 3. an apply in a tier that needs no approval

FREE_TARGET = 'acme-staging/staging/api'
FREE_UNITS = ['platform/vpc', 'platform/cluster', 'api/cache', 'api/queue', 'api/alb', 'api/database', 'api/service']
FREE_PLAN = {'api/database': [('~', 'aws_db_instance.main', 'instance_class')],
             'api/service': [('±', 'aws_ecs_task_definition.api', 'container_definitions'),
                             ('~', 'aws_ecs_service.api', 'task_definition')]}


def apply_free(w):
    """p2g7: Lee's apply of staging's api, of the units his branch changed and
    what they need, from his local modules. Staging's tier lets an apply run
    without approval, so Terragrunt plans as it applies and nothing asks. The
    dependencies sit outside the target, so the units are named from the
    folder every unit shares."""
    f = Flow(w)
    f.xc = 3 + max(len(u) for u in FREE_UNITS) + 1
    f.xi = f.xc + 10
    rest = run_head(f, 'apply', FREE_TARGET, 'p2g7')
    f.gap(2)
    f.groups([[('started 14:36 by you', None)], [('tier staging', None)], [('--with-deps', None)],
              [('--local', None)], [('--affected', None)], [(f'{len(FREE_UNITS)} units', None)]] + rest)
    f.gap()
    unit_line(f, r1.MARK['applied'], 'api/database', r1.count_parts(FREE_PLAN['api/database']),
              changes_of(FREE_PLAN['api/database']), [('4m 12s', 'dim')])
    f.gap()
    none = [u for u in FREE_UNITS if u not in FREE_PLAN]
    progress(f, len(FREE_UNITS) - 1, len(FREE_UNITS), 'applied',
             [('1 running', None), (f'{len(none)} no changes', None)], '4m 31s', 'about 20s left')
    live_unit(f, 'api/service', '19.0s',
              'aws_ecs_service.api: Modifying... [id=arn:aws:ecs:eu-west-1:444455556666:service/acme-staging/api]',
              'new')
    rollup(f, ('=', 'subtle'), f'{len(none)} no changes', none)
    f.gap()
    keyline(f.c, f.y, RUN_KEYS)
    f.gap()
    return f.frame()


# ---- 4. the sign-in: signin(w, state, warn) above


# ---- 5. how runs end, and Ctrl-C

def run_expired(w):
    """h3w8, which only needed the click, waited an hour and nobody gave it:
    the question is withdrawn and the run closes."""
    f = Flow(w)
    summary_body(f, H3W8)
    answered(f, question(H3W8), [(f'expired {H3W8.expires}', 'dim')])
    f.gap()
    close_head(f, ('◷', 'dim'), [[(f'{H3W8.code} expired {H3W8.expires}', 'bold')], [('not approved', None)]])
    close_rows(f, [('not applied', units_counted(f, len(H3W8.plan), H3W8.plan)),
                   ('unchanged', [[(plural(len(H3W8.unchanged), 'unit'), 'dim')]])])
    f.gap()
    next_steps(f, [('plan again and ask again', f'terrace apply {H3W8.target}')])
    return f.frame()


def run_rejected(w):
    """k7f2 rejected at the question: ■, with its own words (decision 37)."""
    f = Flow(w)
    summary_body(f, K7F2)
    answered(f, question(K7F2), [('rejected 14:10', 'dim')])
    f.gap()
    close_head(f, ('■', 'dim'), [[(f'{CODE} rejected 14:10 by you', 'bold')]])
    close_rows(f, [('not applied', units_counted(f, len(PLAN), PLAN)),
                   ('unchanged', [[(f'{len(r1.UNCHANGED)} units', 'dim')]])])
    f.gap()
    next_steps(f, [("once it's changed, plan and ask again", f'terrace apply {TARGET}')])
    return f.frame()


DETACH_Q = f'Detach from {CODE}, or cancel it?'


def ctrlc_foot(f):
    """Ctrl-C in a run's view: the question takes the key line's place in the block."""
    c = f.c
    f.gap()
    c.put(1, f.y, DETACH_Q, 'bold')
    f.gap()
    for line in r1.wrap(f'detach leaves it running; cancel lets the {len(r1.RUNNING)} running units finish, '
                        f'and starts no more', f.e - 1):
        c.put(1, f.y, line, 'dim')
        f.gap()
    keyline(c, f.y, [('d', 'detach'), ('c', 'cancel'), ('esc', 'back')])
    f.gap()


def ctrlc(w):
    """Ctrl-C 6m 41s into k7f2's apply: detach, or cancel (decision 19)."""
    f = Flow(w)
    apply_live(f, foot=ctrlc_foot)
    return f.frame()


def cancel_close(f):
    applied = [u for u, _ in r1.APPLIED + FINISHING]
    close_head(f, ('■', 'dim'), [[(f'{CODE} cancelled {CANCELLED} by you', 'bold')], [('round 1 of 2', None)]],
               '9m 52s')
    close_rows(f, [
        ('applied', units_counted(f, len(applied), {u: PLAN[u] for u in applied})),
        ("didn't run", [[(f'{len(r1.QUEUED)} units', None)], [('cancelled before they started', 'dim')]]),
        ('not reached', [[('data/etl', None)], [('cancelled before round 2', 'dim')]]),
        ('unchanged', [[(f'{len(r1.UNCHANGED)} units', 'dim')]]),
    ])
    f.gap()
    next_steps(f, [('what applied, and its log', f'terrace show {CODE}'),
                   ("plan what's left and ask again", f'terrace apply {TARGET}')])


def cancelled(w):
    """c at the question: the answer settles, the running units finish what
    they started, nothing more starts, and the run closes with ■."""
    f = Flow(w)
    apply_settled(f)
    answered(f, DETACH_Q, [(f'cancelled {CANCELLED}', 'dim')])
    f.gap()
    for u, t in FINISHING:
        unit_line(f, r1.MARK['applied'], u, r1.count_parts(PLAN[u]), changes_of(PLAN[u]), [(t, 'dim')])
    f.gap()
    cancel_close(f)
    return f.frame()


DETACHED = '14:17'  # Ctrl-C, then d, 6m 41s into the apply, as CANCELLED is for c


def detached(w):
    """d at the question: the run goes on, and the live block clears to one
    line saying so, then next, as a run with no terminal ends (decision 39)."""
    f = Flow(w)
    apply_settled(f)
    f.groups([[(f'{CODE} still running', 'dim')], [(f'detached {DETACHED}', 'dim')]])
    f.gap()
    next_steps(f, [('follow the apply', f'terrace watch {CODE}')])
    return f.frame()


DETACHED_WAITING = '14:05'  # Ctrl-C, then d, at the approval question, before the click at 14:10


def detached_waiting(w):
    """d at the approval question: the run waits for the person rather than
    running, so the line says what it waits for, as plain output does, and
    next says where to approve it (decision 40). The question stays,
    answered by nothing."""
    f = Flow(w)
    summary_body(f, K7F2)
    f.c.put(1, f.y, question(K7F2), 'bold')
    f.gap(2)
    f.groups([[(f'{CODE} waits for your {K7F2.need}', 'dim')], [(f'expires {K7F2.expires}', 'dim')],
              [(f'detached {DETACHED_WAITING}', 'dim')]])
    f.gap()
    next_steps(f, [('to see it in full, and approve it there', f'terrace watch {CODE}')])
    return f.frame()


# ---- 6. round 2 planning, a run with one round, a short terminal

def round2_planning(w):
    """Round 1 done, and data/etl planned again against data/stream's real
    outputs, live; its summary prints when it's planned."""
    f = Flow(w)
    apply_round1(f)
    progress(f, 0, 1, 'planned', [('1 planning', None)], '13m 41s', 'about 30s left')
    live_unit(f, 'data/etl', '9.2s', 'data.aws_iam_policy_document.glue_assume: Reading...', 'new')
    f.gap()
    keyline(f.c, f.y, RUN_KEYS)
    f.gap()
    return f.frame()


U3K9_PLAN = {'data/bucket': [('~', 'aws_s3_bucket_lifecycle_configuration.raw', 'rule')],
             'web/service': [('~', 'aws_ecs_service.web', 'desired_count')]}
U3K9 = Run('u3k9', 'apply', TARGET, 'production', '12:08', '13:08', '56m', 'click', [], U3K9_PLAN,
           [u for u in r1.UNITS if u not in U3K9_PLAN], [], {}, None, [('a', 'approve'), ('r', 'reject'),
                                                                     ('d', 'details')])


def one_round(w):
    """u3k9, the agent's apply this morning: one round, so the round goes
    from its approved line and its close."""
    f = Flow(w)
    rest = run_head(f, 'apply', TARGET, 'u3k9')
    f.gap(2)
    f.groups([[('approved 12:12', None)], [(f'{len(U3K9_PLAN)} units to apply', None)],
              [(f'{len(U3K9.unchanged)} unchanged', 'dim')]] + rest)
    f.gap()
    for u, t in [('data/bucket', '9.6s'), ('web/service', '1m 41s')]:
        unit_line(f, r1.MARK['applied'], u, r1.count_parts(U3K9_PLAN[u]), changes_of(U3K9_PLAN[u]), [(t, 'dim')])
    f.gap()
    close_head(f, ('✓', 'good'), [[('u3k9 done', 'bold')]], '1m 41s')
    close_rows(f, [('applied', units_counted(f, len(U3K9_PLAN), U3K9_PLAN)),
                   ('unchanged', [[(f'{len(U3K9.unchanged)} units', 'dim')]])])
    f.gap()
    next_steps(f, [('every unit, its changes and its log', 'terrace show u3k9')])
    return f.frame()


def short_block(w, h):
    """k7f2's apply block on a terminal h rows tall. The block is never taller
    than the terminal less one row, and gives way in order: 1, the blank row
    above the keys; 2, below 70 columns, each running unit's output line and
    each rollup's names; 3, the running units past the room, folded into one
    line; 4, the queued and round-2 lines, joined. The frame is the screen:
    the settled lines above the block, the block, the cursor's row below."""
    cap = h - 1

    def draw(steps, keep):
        f = Flow(w)
        apply_settled(f)
        top = f.y
        dropped = 2 in steps
        progress(f, len(r1.APPLIED), len(PLAN), 'applied',
                 [(f'{len(r1.RUNNING)} running', None), (f'{len(r1.QUEUED)} queued', None),
                  (f'{len(r1.ROUND2)} for round 2', None)], r1.ELAPSED, r1.ESTIMATE)
        for unit, t, log, act in r1.RUNNING[:keep]:
            live_unit(f, unit, t, None if dropped else log, act)
        folded = [r[0] for r in r1.RUNNING[keep:]]
        if folded:
            rollup(f, ('⠋', 'accent'), f'{len(folded)} more running' if keep else f'{len(folded)} running',
                   None if dropped else folded)
        if 4 in steps:
            f.c.run(1, f.y, [('○', 'subtle'), (f' {len(r1.QUEUED)} queued', 'subtle'), SEP, ('↻', 'note'),
                             (f' {len(r1.ROUND2)} for round 2', None)])
            f.gap()
        else:
            rollup(f, ('○', 'subtle'), f'{len(r1.QUEUED)} queued', None if dropped else r1.QUEUED)
            round2_unit(f, 'data/etl', r1.ROUND2['data/etl'])
        if 1 not in steps:
            f.gap()
        keyline(f.c, f.y, RUN_KEYS)
        f.gap()
        return f, f.y - top

    steps, keep = set(), len(r1.RUNNING)
    f, n = draw(steps, keep)
    for step in (1, 2, 3, 4):
        if n <= cap:
            break
        if step == 2 and not f.narrow:
            continue
        steps.add(step)
        if step == 3:
            while n > cap and keep:
                keep -= 1
                f, n = draw(steps, keep)
        else:
            f, n = draw(steps, keep)
    assert n <= cap, (w, h, n)
    full = f.frame(trailing=1)
    out = r1.Screen(w, h)
    out.rows = full.rows[-h:]
    return out


# ---- 7. watch: joining mid-apply, and one run from plan to close

def whole_run(w, upto='close'):
    """k7f2 in one view from its header on, as watch replays it: the plan, the
    summary and its question, the sign-in, then the apply. Each phase opens
    on the run's header, as the signed-off frames draw them; round 2 opens on
    its title. upto 'join' stops 6m 41s into round 1, live, where watch k7f2
    joins; 'close' runs to the end."""
    f = Flow(w)
    rest = run_head(f, 'apply', TARGET, CODE)
    f.gap(2)
    f.groups([[('started 14:00 by the agent', None)], [('tier production', None)], [('40 units', None)]] + rest)
    f.gap()
    plan_lines(f)
    f.gap()
    summary_body(f, K7F2)
    answered(f, question(K7F2), [('approved 14:10', 'dim')])
    f.gap()
    signed_in(f)
    f.gap()
    if upto == 'join':
        apply_live(f)
    else:
        apply_round1(f)
        apply_round2(f)
    return f.frame()


# ---- 8. home: no run going, finding the units, every account signed in

API_LATER = {'database': '10m ago', 'service': '9m ago', 'dns': '11m ago', 'alb': '12m ago', 'cache': '13m ago',
             'queue': '18m ago'}  # at 14:31, the api units k7f2 applied
HOME_IDLE = HOME._replace(  # 14:31: k7f2 done, m3q9 planned, nothing going
    going=[],
    estate=[('acme-prod/production', None), ('acme-staging/staging', None), ('acme-shared/shared', ('✗', 'bad'))],
    acct_meta=[('40 units', 'dim')],
    folders=[(p, n, 0, False) for p, n, _, _ in HOME.folders],
    unit_meta=[('8 units', 'dim')],
    units=[(name, API_LATER.get(name, last), False) for name, last, _ in HOME.units],
    preview=[PREVIEW[0], ('applied', [(API_LATER['database'], None), (' by ', 'dim'), (CODE, None), (' ✓', 'good')],
                          None)] + PREVIEW[4:],
    changes=[],
    recent=[('done', CODE, 'apply', TARGET, 'done 14:26 · 2 rounds', 'agent', '14:00', '+17 ~20 ±1 -2 ←1'),
            ('done', 'm3q9', 'plan', 'acme-staging/staging/api', 'planned 14:12', 'agent', '14:08', '+1 ~3')]
    + HOME.recent)
HOME_FINDING = HOME._replace(  # 14:10, the first time home opens in ~/infra: 41 units found so far
    right=[[('⠋ ', 'accent'), ('finding units · 41 so far', 'dim')], [('⠋ ', 'accent'), ('41 so far', 'dim')]],
    estate=HOME.estate[:2],
    estate_meta=[('2 accounts so far', 'dim')],
    acct_meta=[('25 units so far', 'dim'), SEP, ('? ', 'warn'), (CODE, 'dim')],
    folders=[('platform', 8, 0, False), ('api', 8, 1, False), ('web', 6, 0, False), ('data', 3, 0, True)])
assert sum(n for _, n, _, _ in HOME_FINDING.folders) == 25
HOME_SIGNED = HOME._replace(  # every account signed in, and acme-prod's everyday credentials can delete
    estate=[(a, None if a.startswith('acme-shared') else m) for a, m in HOME.estate],
    logins=[('acme-prod', True, True), ('acme-staging', True, False), ('acme-shared', True, False)])


# ---- 10. show: the summary level, and the log

def blit(src, y0, y1, dx):
    """Rows y0 to y1 of a canvas, as rows of (x, parts) for a box, moved dx columns right."""
    out = []
    for y in range(y0, y1):
        parts = [(g, p) for g, p in src.rows[y] if g != '']
        out.append([(dx, parts)])
    return out


def inner_flow(w):
    """A flow as wide as the drill-down's box inside: the full width, no cap."""
    f = Flow(w)
    f.L, f.e, f.c = w, w - 1, r1.Screen(w, 400)
    f.narrow, f.short = w < NARROW, w < SHORT
    return f


def show_summary(w, h):
    """terrace show k7f2: the drill-down at the summary, the flags first, the
    cursor on the first; Enter opens the resource a flag or a destroyed row
    names, or the unit a units row names."""
    c = r1.Screen(w, h)
    e = w - 1
    short = h < 20
    y = show_head(c, e, None, short)
    top = y if short else y + 1
    bottom = h - 3
    f = inner_flow(w - 2)
    summary_body(f, K7F2, meta=False)
    lead = [] if short else [[]]
    title = [(' summary', 'accent.bold'), SEP, (CODE, 'bold'), (f' [{len(PLAN)} units] ', 'dim')]
    boxed(c, top, bottom, lead + blit(f.c, 0, f.y, 1), title, w)
    cur = top + 1 + len(lead)
    c.put(1, cur, '▌', 'key')
    c.band(cur, r1.SELECTION, 1, w - 1)
    crumbs(c, h - 2, e, [CODE, 'summary'], [])
    keyline(c, h - 1, [('↑↓', 'move'), ('⏎', 'open'), ('l', 'log'), ('a', 'approve'), ('q', 'quit')],
            drop=('l', '↑↓', '⏎'))
    return c


LOG = [  # k7f2's log from its start, a unit at a time in the order they started: (unit, started, its lines)
    ('platform/vpc', '14:00:03', [
        'data.aws_availability_zones.available: Reading...',
        'aws_vpc.main: Refreshing state... [id=vpc-0c9e4b7a2d1f38e56]',
        'data.aws_availability_zones.available: Read complete after 0s [id=eu-west-1]',
        'aws_internet_gateway.main: Refreshing state... [id=igw-07d3b1e9a4c2f6058]',
        'aws_subnet.private[0]: Refreshing state... [id=subnet-0a1b2c3d4e5f60718]',
        'aws_subnet.private[1]: Refreshing state... [id=subnet-0b2c3d4e5f6071829]',
        'aws_subnet.private[2]: Refreshing state... [id=subnet-0c3d4e5f607182930]',
        'aws_nat_gateway.main: Refreshing state... [id=nat-0f1e2d3c4b5a69788]',
        'aws_route_table.private: Refreshing state... [id=rtb-0e5f6a7b8c9d0e1f2]',
        '',
        'No changes. Your infrastructure matches the configuration.',
        '',
        'OpenTofu has compared your real infrastructure against your configuration and found no differences, '
        'so no changes are needed.',
    ]),
    ('platform/kms', '14:00:03', [
        'aws_kms_key.main: Refreshing state... [id=7d1f3c2a-9b4e-4f6a-8c5d-2e1b0a9f8d7c]',
        'aws_kms_alias.main: Refreshing state... [id=alias/acme-prod-main]',
        '',
        'No changes. Your infrastructure matches the configuration.',
        '',
        'OpenTofu has compared your real infrastructure against your configuration and found no differences, '
        'so no changes are needed.',
    ]),
    ('platform/logs', '14:00:03', [
        'aws_cloudwatch_log_group.vpc_flow: Refreshing state... [id=/aws/vpc/acme-prod/flow]',
        'aws_s3_bucket.logs_archive: Refreshing state... [id=acme-prod-logs-archive]',
        '',
        'No changes. Your infrastructure matches the configuration.',
    ]),
]


def log_rows(right):
    rows = []
    for unit, at, lines in LOG:
        rows.append([(2, [(unit, 'bold')]), (right - len(at), [(at, 'dim')])])
        for line in lines:
            for part in r1.hard_wrap(line, right - 5) if line else ['']:
                rows.append([(3, [('┃', 'rule')]), (5, [(part, 'tool')])])
        rows.append([])
    return rows


def show_log(w, h):
    """terrace show k7f2 --log: the tools' own words, verbatim, a unit at a
    time behind the gutter, each unit's name and when it started above them."""
    c = r1.Screen(w, h)
    e = w - 1
    short = h < 20
    y = show_head(c, e, 'log', short)
    top = y if short else y + 1
    bottom = h - 3
    title = [(' log', 'accent.bold'), SEP, (CODE, 'bold'), (' [40 units] ', 'dim')]
    boxed(c, top, bottom, ([] if short else [[]]) + log_rows(w - 2), title, w)
    crumbs(c, h - 2, e, [CODE, 'log'], [[('unit 1 of 40', 'dim')], [('1 of 40', 'dim')]])
    keyline(c, h - 1, [('↑↓', 'scroll'), ('n', 'next unit'), ('esc', 'back'), ('q', 'quit')], drop=('n', '↑↓'))
    return c


# ---- 11. the lists: ls, output, cancel, note

def ls(w):
    """terrace ls: the folder tree, as search draws it with no query, every
    folder open: accounts, folders and units, with tier, last apply and flags."""
    f = Flow(w)
    c, e = f.c, f.e
    head(c, [('ls', 'bold')], [[('~/infra · 63 units', 'dim')], [('63 units', 'dim')]], e)
    f.gap(2)
    if w >= 100:
        cols = dict(tier=50, last=64, by=73, flag=82, roll=64, counts=True)
    elif w >= NARROW:
        cols = dict(tier=None, last=30, by=None, flag=40, roll=30, counts=True)
    else:
        cols = dict(tier=None, last=None, by=None, flag=26, roll=26, counts=False)
    c.put(3, f.y, 'target', 'dim')
    if cols['tier'] is not None:
        c.put(cols['tier'], f.y, 'tier', 'dim')
    if cols['last'] is not None:
        c.put(cols['last'], f.y, 'applied', 'dim')
    f.gap()
    estates = [
        ('acme-prod/production', 'production', {p: [u.split('/')[1] for u in r1.UNITS if u.startswith(p + '/')]
                                                for p in r1.PROJECTS}),
        ('acme-staging/staging', 'staging', r1.STAGING),
        ('acme-shared/shared', 'shared', r1.SHARED),
    ]
    # the rollups' column, past the longest folder's name and region where the width's own is too close
    cols['roll'] = max(cols['roll'], max(6 + len(p) + 3 + len(REGION) for _, _, fs in estates for p in fs) + 2)
    for acct, tier, folders in estates:
        y = f.y
        c.put(3, y, acct, 'bold')
        if cols['tier'] is not None:
            c.put(cols['tier'], y, tier, 'dim')
        roll = [[(f'{sum(map(len, folders.values()))} units', 'dim')]] if cols['counts'] else []
        if acct == TARGET:
            roll += [[('▲1', 'warn')], [('? ', 'warn.bold'), (CODE, None)]]
        if acct.startswith('acme-staging'):
            roll += [[('⠋ ', 'accent'), (r1.OTHER[0], None)]]
        if roll:
            c.run(cols['roll'], y, joined(roll))
        f.gap()
        names = list(folders)
        for i, p in enumerate(names):
            last_p = i == len(names) - 1
            y = f.y
            c.put(3, y, '└─' if last_p else '├─', 'faint')
            c.run(6, y, [(p, None), (' · ', 'faint'), (REGION, 'dim')])
            pr = [[(plural(len(folders[p]), 'unit'), 'dim')]]
            if acct == TARGET and p == 'api':
                pr.append([('▲1', 'warn')])
            if acct.startswith('acme-staging') and p == 'api':
                pr.append([('⠋ ', 'accent'), (r1.OTHER[0], None)])
            c.run(cols['roll'], y, joined(pr))
            f.gap()
            stem = '   ' if last_p else '│  '
            for j, u in enumerate(folders[p]):
                y = f.y
                c.put(3, y, stem + ('└─' if j == len(folders[p]) - 1 else '├─'), 'faint')
                c.put(9, y, u, None)
                full = f'{p}/{u}'
                if cols['tier'] is not None:
                    c.put(cols['tier'], y, tier, 'dim')
                if acct == TARGET:
                    if cols['last'] is not None:
                        c.put(cols['last'], y, r1.unit_last(full), 'dim')
                        if cols['by'] is not None:
                            c.put(cols['by'], y, r1.LAST[full][1], 'dim')
                    if full in r1.DRIFT:
                        c.run(cols['flag'], y, [('▲ drift', 'warn')])
                    if full in PLAN:
                        c.run(cols['flag'] + 9, y, [('? ', 'warn'), (CODE, None), (' ', None)]
                              + r1.count_parts(PLAN[full]))
                elif acct.startswith('acme-staging') and p == 'api':
                    c.run(cols['last'] if cols['last'] is not None else cols['flag'], y,
                          [('⠋ ', 'accent'), (f'planning in {r1.OTHER[0]}', None)])
                else:
                    if cols['last'] is not None:
                        c.put(cols['last'], y, '2d ago', 'dim')
                    if full == 'network/transit':
                        c.run(cols['flag'], y, [EXCLUDED, (' excluded', 'dim')])
                f.gap()
    return f.frame()


OUTPUTS = [  # acme-prod/production/api's outputs: a unit at a time, named from the target (decision 32)
    ('alb', [('arn', '"arn:aws:elasticloadbalancing:eu-west-1:111122223333:loadbalancer/app/acme-prod-api/'
                     '4f2a9c1e7b3d5a60"'),
             ('dns_name', '"acme-prod-api-1846203917.eu-west-1.elb.amazonaws.com"'),
             ('zone_id', '"Z32O12XQLNTSW2"')]),
    ('bucket', [('arn', '"arn:aws:s3:::acme-prod-api-uploads"'), ('name', '"acme-prod-api-uploads"')]),
    ('cache', [('auth_token', '(sensitive)'), ('port', '6379'),
               ('primary_endpoint', '"master.acme-prod-api.x7k2pq.euw1.cache.amazonaws.com"')]),
    ('database', [('address', '"acme-prod-api.c9x2k4mzt1qa.eu-west-1.rds.amazonaws.com"'),
                  ('password', '(sensitive)'), ('port', '5432'),
                  ('security_group_id', '"sg-0a4f9c2e71b3d5806"')]),
    ('dns', [('fqdn', '"api.acme.example"'), ('zone_id', '"Z04812733KQ1V9F5XHC2R"')]),
    ('queue', [('dlq_url', '"https://sqs.eu-west-1.amazonaws.com/111122223333/acme-prod-jobs-dlq"'),
               ('url', '"https://sqs.eu-west-1.amazonaws.com/111122223333/acme-prod-jobs"')]),
    ('secrets', [('db_password_arn', '"arn:aws:secretsmanager:eu-west-1:111122223333:secret:acme-prod-api-db-3fK9xQ"')]),
    ('service', [('cluster', '"acme-prod"'), ('name', '"api"'),
                 ('task_role_arn', '"arn:aws:iam::111122223333:role/acme-prod-api-task"')]),
]


def output(w):
    """terrace output acme-prod/production/api: a unit at a time, its name
    bold, then each output's name and its value faint, a masked value
    (sensitive) in yellow. A long value wraps in its column; below 70 columns
    it goes under its name."""
    f = Flow(w)
    c, e = f.c, f.e
    head(c, [('output', 'bold'), (' ', None), (f'{TARGET}/api', None)], [[(REGION, 'dim')], []], e)
    f.gap(2)
    vx = 3 + max(len(n) for _, outs in OUTPUTS for n, _ in outs) + 2
    for i, (unit, outs) in enumerate(OUTPUTS):
        if i:
            f.gap()
        c.put(1, f.y, unit, 'bold')
        f.gap()
        for name, value in outs:
            style = 'warn' if value == '(sensitive)' else 'dim'
            c.put(3, f.y, name, None)
            if f.narrow:
                f.gap()
                for part in wrap_value(value, e - 5):
                    c.put(5, f.y, part, style)
                    f.gap()
                continue
            for part in wrap_value(value, e - vx):
                c.put(vx, f.y, part, style)
                f.gap()
    return f.frame()


def cancel_cmd(w):
    """terrace cancel k7f2 from another terminal: it waits while the running
    units finish what they started, then prints the run's close."""
    f = Flow(w)
    head(f.c, [('cancel', 'bold'), (' ', None), (CODE, None)], [[(f'apply {TARGET}', 'dim')], []], f.e)
    f.gap(2)
    cancel_close(f)
    return f.frame()


def note(w):
    """terrace note k7f2 "…", the agent's: one line saying the note is attached."""
    f = Flow(w)
    f.c.put(1, f.y, '✓', 'good')
    f.groups([[('note attached to ', None), (CODE, 'bold'), (' at 14:04', None)],
              [('it shows in watch and at approval', 'dim')]], x=3)
    return f.frame()


# ---- 12. approve, by Lee in a terminal, and what the agent gets back

def approve(w):
    """terrace approve u3k9, run by Lee in his own pane: the run's summary and
    the question; a click-only run is approved, and next says how to follow it."""
    f = Flow(w)
    summary_body(f, U3K9)
    answered(f, question(U3K9), [('approved 12:12', 'dim')])
    f.gap()
    next_steps(f, [('follow the apply', 'terrace watch u3k9')])
    return f.frame()


APPROVED_TEXT = {  # what terrace approve returns to the agent after a Yes on Claude Code's prompt
    'u3k9': 'approved; u3k9 is applying: terrace watch u3k9',
    CODE: f"approved; waiting for the delete sign-in in the user's terminal: terrace watch {CODE}",
}


def approve_text(w, code):
    """The agent's Bash call in Claude Code and what it returned, drawn as
    Claude Code draws a tool's result. Never the sign-in's link or code
    (decision 36)."""
    f = Flow(w)
    f.L, f.e, f.c = w, w - 1, r1.Screen(w, 40)
    c = f.c
    c.put(0, f.y, '●', None)
    c.run(2, f.y, [('Bash', 'bold'), (f'(terrace approve {code})', None)])
    f.gap()
    for i, line in enumerate(r1.wrap(APPROVED_TEXT[code], w - 6)):
        if i == 0:
            c.put(2, f.y, '⎿', 'dim')
        c.put(5, f.y, line, None)
        f.gap()
    return f.frame()


# ---- 13. runs, with none today

def runs_empty(w):
    """terrace runs the morning after: no runs today, and the last one."""
    f = Flow(w)
    c, e = f.c, f.e
    head(c, [('runs', 'bold')], [[('~/infra · today', 'dim')], [('today', 'dim')]], e)
    f.gap(2)
    c.put(1, f.y, 'no runs today', 'dim')
    f.gap()
    f.groups([[('last run', 'dim'), (' ', None), (CODE, 'bold')], [(f'apply {TARGET}', None)],
              [('✓ ', 'good'), ('done 19h ago', None)]], x=3)
    return f.frame()


# ---------------------------------------------------------------- the READ ME


def readme(w=108):
    c = r1.Screen(w, 80)
    y = 1

    def say(*lines, style=None, x=2):
        nonlocal y
        for line in lines:
            c.put(x, y, line, style)
            y += 1

    def legend(label, parts):
        nonlocal y
        c.put(2, y, label, 'dim')
        x = 13
        for i, (mark, st, what) in enumerate(parts):
            item = [(mark, st), (' ' + what, None)]
            if i and x + 3 + W(item) > w - 2:
                y, x = y + 1, 13
            elif i:
                x += 3
            x = c.run(x, y, item)
        y += 1

    def para(text, style=None):
        say(*r1.wrap(text, w - 4), style=style)

    say('terrace · terminal look · round 3 · every screen at every width', style='bold')
    y += 1
    para("Lee's picks as one look: 1B's live block, 2's summary, 3A's Miller columns with 3B's tree behind /, "
         "4A's stack and 5's failure, in round two's blue: #62A3FB on Nordfox, and #296BBD on Dayfox in the last "
         "row. No ground is painted; the cursor's band is the accent mixed 22% into the background. Each frame is "
         'named by its screen and size, so the signed-off ones become the golden frames the build is held to.')
    y += 1
    c.put(2, y, 'The rows', 'bold')
    y += 1
    rows = ['home', 'search behind /', 'a plan running', 'the summary, click only', 'the summary, click and sign-in',
            'the sign-in', 'an apply running', 'the apply done', 'a failure', 'drill-down, a unit',
            'drill-down, one resource', 'watch, nothing running', 'runs', 'accounts', 'the chat summary',
            'the approval prompt', 'on a light terminal']
    for i in range(0, len(rows), 3):
        x = 2
        for j, name in enumerate(rows[i:i + 3]):
            c.run(x, y, [(f'{i + j + 1:>2}', 'dim'), (' ' + name, None)])
            x += 35
        y += 1
    y += 1
    c.put(2, y, 'Widths', 'bold')
    y += 1
    para('Runs, the summary, a failure and the lists print in the flow, as tall as what they print, at 52, 73, '
         "108 and 138 columns. They take the terminal's width up to 120 columns and no more: at 138 they draw as "
         'at 120, so a record reads the same in any wide pane. Below 90 an address loses its provider\'s prefix '
         "and the summary's header takes two lines; below 70 a unit's detail moves to the line under its name.")
    y += 1
    para('Home, its search and the drill-down take the whole terminal, at 52×30, 73×36, 108×24, 138×15 and '
         '173×53, and fill it. From 160 columns the browser adds the accounts as a fourth column, and the search '
         'shows the unit under the cursor beside the tree. Below 100 that unit moves under the columns; below 70 '
         "one column is left. The drill-down's box spans the width, and a resource's before and after sit side "
         'by side where the before column gets 30 cells. Short of rows they give way in order: the blank row above the keys, '
         'the one above the logins, column titles to one row, column headings; then the list scrolls and says '
         'how many more (▼).')
    y += 1
    c.put(2, y, 'The world', 'bold')
    y += 1
    para("k7f2 is the agent's apply of acme-prod/production: planned 14:02, Lee's click at 14:10 and sign-in at "
         '14:11, round 1 applied by 14:24, data/etl planned again and approved at 14:25, done at 14:26. The '
         "failure is round 1 going the other way. h3w8 is the agent's apply of acme-shared/shared at 11:20: it "
         'needs only the click, nobody gave it, and it expired at 12:21. runs and accounts are at 14:11; watch '
         'with nothing running is at 14:31.')
    y += 1
    c.put(2, y, 'Marks', 'bold')
    y += 1
    legend('a unit', [('○', 'subtle', 'queued'), ('⠋', 'accent', 'planning or applying'), ('=', 'subtle', 'no changes'),
                      ('●', None, 'planned'), ('↻', 'note', 'waits for round 2'), ('✓', 'good', 'applied'),
                      ('✗', 'bad', 'failed'), ('⊘', 'bad', "didn't run"), ('◌', 'dim', 'excluded')])
    legend('a run', [('⠋', 'accent', 'running'), ('?', 'warn.bold', 'waits for your click or sign-in'),
                     ('◷', 'dim', 'expired'), ('■', 'dim', 'cancelled'), ('✓', 'good', 'done'), ('✗', 'bad', 'failed')])
    legend('a change', [('+', 'good', 'add'), ('~', None, 'change'), ('±', 'bad', 'replace'), ('-', 'bad', 'destroy'),
                        ('←', 'note', 'import'), ('→', 'note', 'move'), ('⊖', 'note', 'removed from state')])
    legend('a flag', [('✖', 'bad', 'red'), ('▲', 'warn', 'amber'), ('·', 'note', 'note')])
    c.put(2, y, 'approval', 'dim')
    c.run(13, y, [('in words, on the run: ', None), ('needs your click', 'warn.bold'), (' or ', None),
                  ('needs your click and sign-in', 'warn.bold'), ('; none says nothing', None)])
    y += 1
    legend('a sign-in', [('✓', 'good', 'signed in'), ('✗', 'bad', 'signed out')])
    c.put(2, y, 'to copy', 'dim')
    c.run(13, y, [('aws sso login --profile acme-shared', 'cmd'), (": a command, link or code, alone on its line", None)])
    y += 1
    legend('live', [('◆', 'accent', 'new output'), ('◇', 'warn', 'quiet'), ('┃', 'rule', "the tools' own words"),
                    ('━', 'accent', 'done, of the bar')])
    legend('browsing', [('▌', 'key', 'the cursor'), ('›', 'accent.bold', 'the open folder'),
                        ('▼', 'dim', 'more below'), ('a', 'key', 'a key')])
    return crop(c, y + 1)


def readme4(w=108):
    """Round 4's READ ME: what's new, a row a screen with the decisions each
    shows, and what the sign-off settled."""
    c = r1.Screen(w, 90)
    y = 1

    def say(*lines, style=None, x=2):
        nonlocal y
        for line in lines:
            c.put(x, y, line, style)
            y += 1

    def para(text, style=None, x=2):
        say(*r1.wrap(text, w - x - 2), style=style, x=x)

    say('terrace · terminal look · the remaining screens · signed off 2026-11-17', style='bold')
    y += 1
    para("Every screen the spec describes that round three didn't draw, in the signed-off look, from round3.py, the "
         "generator of record. Signed off by Lee on 17 November 2026 (decision 39); round three's frames are on the "
         'FINAL page before this one. A row a screen, widths left to right: in the flow at 52, 73 and 108 columns, '
         'and 138 where its 120-column form differs; full screen at 52×30, 73×36, 108×24 and 138×15, and home at '
         f"173×53 too. {['No', 'One', 'Two', 'Three', 'Four'][len(CHANGED4)]} rows are round three's frames, drawn "
         'again because they changed: they replace the versions that were on that page, now removed from it.')
    y += 1
    c.run(2, y, [('The rows', 'bold'), (' ' * 52, None), ('decisions', 'dim')])
    y += 1
    rows = []
    for key, name, _, _, _, _, dec in SCREENS4:
        rows.append((name, dec))
        rows += [(what, dec) for after, _, what, dec in CHANGED4 if after == key]
    for i, (name, dec) in enumerate(rows, 1):
        c.run(2, y, [(f'{i:>2}', 'dim'), (' ' + name, None)])
        c.put(64, y, dec, 'dim')
        y += 1
    y += 1
    c.put(2, y, 'Settled here, and signed off with the round', 'bold')
    y += 1
    row_of = {name: i for i, (name, _) in enumerate(rows, 1)}
    warn_row, approve_row, detach_row = (row_of[n] for n in (
        'accounts, the delete sign-in', "approve's answer to the agent, with the sign-in", 'Ctrl-C, then detach'))
    for text in [
        "Each phase of a run opens on the run's header: the plan, the summary and its question, the apply (rows 16 "
        "and 17). Every signed-off frame already draws its phase so; round 2 opens on its title.",
        "A plan whose apply replaces or destroys offers a apply, then sign in, as the question's a does (row 1).",
        'A plan with no changes prints no summary, only its close (row 2).',
        "A run's close says what didn't apply under not applied, and leaves its time out where nothing ran "
        '(rows 3, 9, 10).',
        "The sign-in's code running out keeps the click until the plan expires, and s starts a new sign-in (row 8).",
        'Cancel lets the running units finish what they started, and starts no more (rows 11, 12, 28).',
        'Home shows runs before today in recent runs, their start as an age; below the one-line form, the rows '
        'take runs\' two-line and three-line forms (rows 18, 21).',
        'The write-access warning covers every tier where a human approves, so acme-shared carries it too '
        f'(row {warn_row}).',
        "approve tells the agent the run waits for the delete sign-in in the user's terminal, since terrace knows "
        f'no names (row {approve_row}).',
        'Detaching at Ctrl-C clears the live block to one faint line, then next with terrace watch '
        f'(row {detach_row}).',
    ]:
        c.put(2, y, '·', 'dim')
        lines = r1.wrap(text, w - 8)
        for line in lines:
            c.put(4, y, line, None)
            y += 1
    y += 1
    c.put(2, y, 'The world', 'bold')
    y += 1
    para("Round three's, carried on: k7f2 is done at 14:26. Then p2g7, Lee's apply of staging's api at 14:36, in a "
         "tier that needs no approval; b6m3, Lee's plan of acme-prod/production at 14:45, with nothing left to "
         "change; r6d9, the agent's destroy of staging's data at 15:05. The plan's offer, the rejection, the cancel, "
         "the detach and the sign-in's states are k7f2 going other ways, as round three's failure is; u3k9 is the "
         "morning's click-only apply, and h3w8 the run that expired.")
    return crop(c, y + 1)


NAMES += ([a for chs in R6D9_PLAN.values() for _, a, _ in chs] + list(R6D9_PLAN) + FREE_UNITS
          + [a for chs in FREE_PLAN.values() for _, a, _ in chs] + [a for chs in U3K9_PLAN.values() for _, a, _ in chs]
          + [u for u, _ in OUTPUTS] + [n for _, outs in OUTPUTS for n, _ in outs])


# ---------------------------------------------------------------- the round

FULL = [(52, 30), (73, 36), (108, 24), (138, 15), (173, 53)]
FLOW = [52, 73, 108, 138]
WATCH = f'terrace watch {CODE}'

SCREENS = [  # (key, name, title, draw, sizes)
    ('home', 'home', 'terrace', home, FULL),
    ('search', 'search', 'terrace, then / datab', search, FULL),
    ('plan', 'a plan running', WATCH, plan_running, FLOW),
    ('summary-click', 'the summary, click only', 'terrace watch h3w8', lambda w: summary(w, H3W8), FLOW),
    ('summary', 'the summary, click and sign-in', WATCH, summary, FLOW),
    ('signin', 'the sign-in', WATCH, signin, FLOW),
    ('apply', 'an apply running', WATCH, apply_running, FLOW),
    ('done', 'the apply done', WATCH, apply_done, FLOW),
    ('failure', 'a failure', WATCH, failure, FLOW),
    ('unit', 'drill-down, a unit', f'terrace show {CODE} api/database', unit_view, FULL),
    ('resource', 'drill-down, one resource', f'terrace show {CODE} aws_db_instance.main', resource_view, FULL),
    ('idle', 'watch, nothing running', 'terrace watch', idle, FLOW),
    ('runs', 'runs', 'terrace runs', runs, FLOW),
    ('accounts', 'accounts', 'terrace accounts', accounts, FLOW),
    ('chat', 'the chat summary', 'Claude Code, the agent\'s message', chat, FLOW),
    ('prompt', 'the approval prompt', 'Claude Code, the permission prompt', prompt, FLOW),
]
LIGHT = ['home', 'summary', 'apply']  # drawn again on Dayfox at 108 columns

# Round 4: every screen the spec describes that round three didn't draw. In the
# flow at 52, 73 and 108 columns, and at 138 where its 120-column form differs
# from 108's; full screen at 52×30, 73×36, 108×24 and 138×15, home at 173×53
# too. The short terminal's sizes are each a step of the block giving way.
FLOW4 = [52, 73, 108]
FULL4 = [(52, 30), (73, 36), (108, 24), (138, 15)]
SHORT_SIZES = [(138, 15), (73, 11), (73, 10), (52, 14), (52, 10)]
PLAN_CMD = f'terrace plan {TARGET}'
SCREENS4 = [  # (key, name, title, draw, sizes, kind, decisions): kind 'flow', 'full', or 'screen' (the flow on a short terminal)
    ('plan-offer', "a plan's close, the offer", PLAN_CMD, plan_offer, FLOW4, 'flow', '34'),
    ('plan-none', 'a plan with no changes', PLAN_CMD, plan_none, FLOW4, 'flow', '34'),
    ('plan-withdrawn', 'the offer withdrawn', PLAN_CMD, plan_withdrawn, FLOW4, 'flow', '34'),
    ('destroy', 'a destroy', 'terrace watch r6d9', destroy, FLOW4, 'flow', '35'),
    ('apply-free', 'an apply that needs no approval', f'terrace apply {FREE_TARGET} --with-deps --local --affected',
     apply_free, FLOW4, 'flow', '19, 32'),
    ('signin-done', 'signed in', WATCH, lambda w: signin(w, 'done'), FLOW4, 'flow', '21'),
    ('signin-expired', "the sign-in's code expired", WATCH, lambda w: signin(w, 'expired'), FLOW4, 'flow', '39'),
    ('expired', 'a run expired', 'terrace watch h3w8', run_expired, FLOW4, 'flow', '20'),
    ('rejected', 'a run rejected', WATCH, run_rejected, FLOW4, 'flow', '37'),
    ('ctrlc', 'Ctrl-C, detach or cancel', WATCH, ctrlc, FLOW4, 'flow', '19, 38'),
    ('cancelled', 'a run cancelled', WATCH, cancelled, FLOW4, 'flow', '19'),
    ('round2-plan', 'round 2 planning', WATCH, round2_planning, FLOW4, 'flow', '12, 28'),
    ('one-round', 'a run with one round', 'terrace watch u3k9', one_round, FLOW4, 'flow', '28'),
    ('short', 'the live block, short of rows', WATCH, short_block, SHORT_SIZES, 'screen', '23'),
    ('watch-join', 'watch joining mid-apply', WATCH, lambda w: whole_run(w, 'join'), FLOW4, 'flow', '19, 23'),
    ('run', 'one run, plan to close', WATCH, whole_run, FLOW4, 'flow', '39'),
    ('home-idle', 'home, no run going', 'terrace', lambda w, h: home(w, h, HOME_IDLE), FULL, 'full', '29, 31'),
    ('home-finding', 'home, finding units', 'terrace', lambda w, h: home(w, h, HOME_FINDING), FULL, 'full', 'spec'),
    ('home-signed', 'home, every account signed in', 'terrace', lambda w, h: home(w, h, HOME_SIGNED), FULL, 'full',
     '30'),
    ('accounts-delete', 'accounts, the delete sign-in', 'terrace accounts', lambda w: accounts(w, True), FLOW4, 'flow',
     '30'),
    ('show-summary', 'drill-down, the summary', f'terrace show {CODE}', show_summary, FULL4, 'full', '22'),
    ('show-log', 'drill-down, the log', f'terrace show {CODE} --log', show_log, FULL4, 'full', '22'),
    ('ls', 'ls', 'terrace ls', ls, FLOW4, 'flow', '19'),
    ('output', 'output', f'terrace output {TARGET}/api', output, FLOW4, 'flow', '19'),
    ('cancel', 'cancel', f'terrace cancel {CODE}', cancel_cmd, FLOW4, 'flow', '19'),
    ('note', 'note', f'terrace note {CODE} "…"', note, FLOW4, 'flow', '22'),
    ('approve', 'approve, in a terminal', 'terrace approve u3k9', approve, FLOW4, 'flow', '20'),
    ('approved-click', "approve's answer to the agent, click only", "Claude Code, the agent's Bash call",
     lambda w: approve_text(w, 'u3k9'), FLOW4, 'text', '20'),
    ('approved-signin', "approve's answer to the agent, with the sign-in", "Claude Code, the agent's Bash call",
     lambda w: approve_text(w, CODE), FLOW4, 'text', '36'),
    ('runs-empty', 'runs, none today', 'terrace runs', runs_empty, FLOW4, 'flow', 'spec'),
    ('detached', 'Ctrl-C, then detach', WATCH, detached, FLOW4, 'flow', '19, 39'),
    ('detached-waiting', 'Ctrl-C at the question, then detach', WATCH, detached_waiting, FLOW4, 'flow', '40'),
]
# Round three's frames that change, drawn again on round 4's page after its own
# rows' screens: (after which screen, the frames, what changed, decisions).
CHANGED4 = [('apply-free', ['signin-52', 'signin-73', 'signin-108', 'signin-138'],
             'the sign-in, only a code shown here', '36'),
            ('home-signed', ['home-173x53'], 'home 173×53, with recent runs', '29, 31'),
            ('home-signed', ['search-52x30', 'search-73x36', 'search-108x24', 'search-173x53'],
             'search, folding into folders', '32')]
LOG_DRAWS = {'show-log': lambda rows: any('┃' in r for r in rows)}


class Frame(NamedTuple):
    key: str
    canvas: tg.Canvas
    name: str
    title: str
    row: int
    theme: tg.Theme
    full: bool  # a full-screen view
    draws: object = None  # what a view of six rows or more must draw, where it isn't a unit's name


def size_of(size):
    return (size, None) if isinstance(size, int) else size


def crop_width(c, w):
    """A flow view past its most width, as the width checks judge it: at that width."""
    out = r1.Screen(w, c.height)
    out.rows = [row[:w] for row in c.rows]
    return out


def same_form(a, b):
    """Two views in the flow that differ only in where their right edge sits."""
    def norm(c):
        return [' '.join(c.text(y).split()) for y in range(c.height)]
    return norm(a) == norm(b)


def frames():
    wear()
    out = [Frame('readme', readme(), 'READ ME', 'READ ME', 0, NORDFOX, False)]
    for row, (key, name, title, draw, sizes) in enumerate(SCREENS, 1):
        for size in sizes:
            w, h = size_of(size)
            c = draw(w, h) if h else draw(w)
            label = f'{w}×{h}' if h else f'{w}'
            out.append(Frame(f'{key}-{w}x{h}' if h else f'{key}-{w}', c, f'{name} · {label}',
                             f'{title} — {c.width}×{c.height}', row, NORDFOX, bool(h)))
    wear(light=True)
    row = len(SCREENS) + 1
    for key, name, title, draw, sizes in SCREENS:
        if key not in LIGHT:
            continue
        w, h = size_of(next(s for s in sizes if size_of(s)[0] == 108))
        c = draw(w, h) if h else draw(w)
        label = f'{w}×{h}' if h else f'{w}'
        out.append(Frame(f'{key}-{w}x{h}-dayfox' if h else f'{key}-{w}-dayfox', c, f'{name} · {label} · Dayfox',
                         f'{title} — {c.width}×{c.height}', row, DAYFOX, bool(h)))
    wear()
    for row, (key, name, title, draw, sizes, kind, _) in enumerate(SCREENS4, len(SCREENS) + 2):
        drawn = []
        for size in sizes:
            w, h = size_of(size)
            drawn.append((w, h, draw(w, h) if h else draw(w)))
        if kind == 'text':  # a view in the flow draws at 138 as at 120; text that isn't capped may differ
            wide = draw(138)
            if not same_form(wide, drawn[-1][2]):
                drawn.append((138, None, wide))
        for w, h, c in drawn:
            label = f'{w}×{h}' if h else f'{w}'
            out.append(Frame(f'{key}-{w}x{h}' if h else f'{key}-{w}', c, f'{name} · {label}',
                             f'{title} — {c.width}×{c.height}', row, NORDFOX, kind == 'full', LOG_DRAWS.get(key)))
    return out


def round4(drawn):
    """Round 4's page: its READ ME, a row a new screen, and round three's
    frames that changed, each in a row after the screen named."""
    by_key = {f.key: f for f in drawn}
    out = [Frame('readme4', readme4(), 'READ ME', 'READ ME', 0, NORDFOX, False)]
    row = 0
    for key, *_ in SCREENS4:
        row += 1
        out += [f._replace(row=row) for f in drawn if f.key.rsplit('-', 1)[0] == key]
        for after, keys, _, _ in CHANGED4:
            if after == key:
                row += 1
                out += [by_key[k]._replace(row=row) for k in keys]
    return out


# What the frames draw on purpose that a width check would call a break: (frame, rule): why.
ON_PURPOSE = {
    ('note-108', 'a wasted third'): "note prints one line, at its natural width",
    ('approved-click-108', 'a wasted third'): "the agent's one line from approve, at its natural width",
}


def check(drawn):
    """Every frame read back from its .ansi and held to its canvas, and the
    width checks on every frame, a view in the flow judged at 120 columns."""
    bad = broken = 0
    for f in drawn:
        with open(os.path.join(HERE, 'frames', f.key + '.ansi')) as src:
            back = tg.read_ansi(src.read(), width=f.canvas.width, height=f.canvas.height, scrollback=False)
        diffs = tg.compare(f.canvas, back)
        if diffs:
            bad += 1
            print(tg.describe(f.key, diffs))
        if f.key == 'readme':
            continue
        draws = f.draws or ((lambda rows: any('database' in r for r in rows)) if f.full else None)
        judged = f.canvas if f.full or f.canvas.width <= CAP else crop_width(f.canvas, CAP)
        breaks = tg.sweep(judged, NAMES, out_of_view=r'▼ \d+ more' if f.full else None, draws=draws,
                          most=None if f.full else CAP)
        listed = [rule for k, rule in ON_PURPOSE if k == f.key]
        for rule in listed:
            if rule not in [b[0] for b in breaks]:
                print(f'{f.key}: listed as drawing {rule!r} on purpose, and no longer does')
                broken += 1
        breaks = [b for b in breaks if b[0] not in listed]
        for rule, shown in breaks:
            print(f'{f.key} width check: {rule}, {shown}')
        broken += len(breaks)
    print(f'{len(drawn)} frames read back from their .ansi, {bad} differ; {len(drawn) - 1} swept, '
          f'{broken} width checks broken')
    return bad


ROUND4 = os.path.join(HERE, '..', 'round4')  # round 4's page: its frames, chunks, preview and jobs


def main(argv):
    """python3 round3.py [page file] draws every frame and, with ids, the jobs
    for the FINAL page; python3 round3.py --round4 [page file] the jobs for
    round 4's page instead. Both write every frame to frames/ and round 4's to
    ../round4/."""
    four = argv[:1] == ['--round4']
    ids = argv[1:3] if four else argv[:2]
    drawn = frames()
    r = tg.Round(HERE, area='terrace', theme=NORDFOX, stripes='┃')
    for f in drawn:
        r.add(f.key, f.canvas, '', title=f.title, name=f.name, row=f.row, theme=f.theme)
    r.write([] if four else ids)
    if len(ids) >= 2 and not four:
        number_jobs(HERE, drawn)
    page4 = round4(drawn)
    r4 = tg.Round(ROUND4, area='terrace', theme=NORDFOX, stripes='┃')
    for f in page4:
        r4.add(f.key, f.canvas, '', title=f.title, name=f.name, row=f.row, theme=f.theme)
    r4.write(ids if four else [])
    if len(ids) >= 2 and four:
        number_jobs(ROUND4, page4)
    return 1 if check(drawn) else 0


def number_jobs(out, drawn):
    """termgrid letters its jobs a to z, then aa, ab and on: name them by
    number instead, and say which brief each takes."""
    d = os.path.join(out, 'jobs')
    theme_of = {f.key: f.theme.name.lower() for f in drawn}
    themes = set(theme_of.values())
    index = []

    def letters(n):
        return chr(ord('a') + n) if n < 26 else letters(n // 26 - 1) + chr(ord('a') + n % 26)

    n = 0
    while os.path.exists(os.path.join(d, f'job_{letters(n)}.txt')):
        for kind in ('job', 'expected'):
            os.rename(os.path.join(d, f'{kind}_{letters(n)}.txt'), os.path.join(d, f'{kind}_{n + 1:02d}.txt'))
        with open(os.path.join(d, f'job_{n + 1:02d}.txt')) as f:
            keys = [os.path.basename(line.split(' | ')[0]) for line in f if line.strip()]
        brief = f'BRIEF-{theme_of[keys[0]]}.md' if len(themes) > 1 else 'BRIEF.md'
        index.append(f'{n + 1:02d} {brief} ' + ' '.join(keys))
        n += 1
    with open(os.path.join(d, 'INDEX.txt'), 'w') as f:
        f.write('\n'.join(index) + '\n')


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
