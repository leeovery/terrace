#!/usr/bin/env python3
"""terrace, round 1: alternatives for each job, in one visual language.

    python3 round1.py [page id] [file id]

Draws every frame of round 1 with termgrid and writes, beside this script:
frames/ (.txt and .ansi), paper/ (the chunks Paper takes) and preview.html;
with a page and file id, jobs/ to draw them into Paper. Then it reads each
.ansi back and holds it to its canvas, and runs the width checks.

The jobs, each a row of the page:
  1  watching a live run: A a rail, B a live block, C dependency waves
  2  the approval digest, at 108 and 73 columns
  3  browsing the estate: A Miller columns, B a trimmed tree, C a table
  4  drilling into a unit: A a stack, B a list beside its detail
  5  a failure, in 1B's style

The world is made up: a generic estate of three accounts (acme-prod,
acme-staging, acme-shared), and one run, k7f2, applying acme-prod/production.
"""
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(HERE, '..'))
import termgrid as tg  # noqa: E402

# ---------------------------------------------------------------- the look

# The default dark theme, Nord: the 19 base tokens of the theme format terrace
# shares with Portal, Switchboard and Stitch, copied from Switchboard's
# internal/theme/builtin/nord.theme so this script redraws from this repo alone.
NORD = {
    'text.primary': '#ECEFF4', 'text.secondary': '#E5E9F0', 'text.tertiary': '#D8DEE9',
    'text.muted': '#939EB2', 'text.subtle': '#73819B', 'text.faint': '#4C566A',
    'text.on-selection': '#FFFFFF',
    'accent.primary': '#B48EAD', 'accent.key': '#81A1C1', 'accent.mode': '#88C0D0',
    'accent.attention': '#EBCB8B',
    'state.positive': '#A7C492', 'state.destructive': '#DD8188',
    'canvas': '#2E3440', 'bg.selection': '#434C5E', 'bg.attention': '#3D4046', 'bg.subtle': '#3B4252',
    'border': '#4C566A', 'text.on-attention': '#ECEFF4',
}
THEME = tg.Theme('nord', NORD['canvas'], NORD['text.secondary'], tg.NORD.colours, selection=NORD['bg.selection'])


def tok(fg, bold=False, bg='canvas'):
    """A pen from tokens: every cell carries a ground, the canvas where it has
    no other."""
    return tg.pen(NORD[fg], NORD[bg], bold=bold)


# Each style the frames draw in, named by what it is, and the token it takes.
STYLES = {
    'canvas': tok('text.secondary'),
    'text': tok('text.secondary'),           # what terrace says
    'bold': tok('text.primary', True),       # names
    'dim': tok('text.muted'),                # metadata: times, counts, reasons, addresses in lists
    'subtle': tok('text.subtle'),            # what's still to come, or unchanged
    'faint': tok('text.faint'),              # separators and tree guides
    'tool': tok('text.tertiary'),            # the tools' own words
    'sel': tok('text.on-selection', True, 'bg.selection'),  # the name on the cursor row
    'accent': tok('accent.primary'),         # terrace's own mark and the live node
    'accent.bold': tok('accent.primary', True),
    'key': tok('accent.key', True),          # keys
    'note': tok('accent.mode'),              # notes, imports, round 2
    'cmd': tok('accent.mode'),               # a command to copy
    'warn': tok('accent.attention'),         # amber flags, warnings, what waits for you
    'warn.bold': tok('accent.attention', True),
    'good': tok('state.positive'),
    'bad': tok('state.destructive'),         # red flags, failures, destroys
    'bad.bold': tok('state.destructive', True),
    'rule': tok('border'),                   # rules, boxes, gutters
    'crumb': tok('text.on-selection', True, 'bg.selection'),
    'crumb.dim': tok('text.muted', False, 'bg.subtle'),
    'field': tok('text.primary', True, 'bg.subtle'),
    'cursor': tok('canvas', False, 'text.primary'),  # a text cursor, a block
}
SELECTION, ATTENTION, SUBTLE = NORD['bg.selection'], NORD['bg.attention'], NORD['bg.subtle']


def Screen(w, h):
    """A frame with the canvas painted on every cell; plain text in text.secondary."""
    return tg.Canvas(w, h, STYLES, ground='text')


# A unit's state: its mark and the mark's style.
MARK = {
    'queued': ('○', 'subtle'),
    'running': ('⠋', 'accent'),
    'unchanged': ('=', 'subtle'),
    'planned': ('●', 'text'),
    'round2': ('↻', 'note'),
    'applied': ('✓', 'good'),
    'failed': ('✗', 'bad'),
    'skipped': ('⊘', 'bad'),
}
# A change's kind, as its mark: add, change, replace, destroy, import.
KIND = {'+': 'good', '~': 'tool', '±': 'bad', '-': 'bad', '←': 'note'}
KIND_ORDER = '±-~+←'  # most serious first, for listing
COUNT_ORDER = '+~±-←'  # as the totals read
FLAG = {'red': ('✖', 'bad'), 'amber': ('▲', 'warn'), 'note': ('·', 'note')}

# ---------------------------------------------------------------- the world

TARGET = 'acme-prod/production'
CODE = 'k7f2'
REGION = 'eu-west-1'

# acme-prod/production's 40 units, by the layer of the dependency graph each
# sits in: a unit's dependencies are all in layers above it.
WAVES = [
    ['platform/vpc', 'platform/kms', 'platform/logs', 'platform/dns', 'platform/ecr',
     'ops/budgets', 'ops/sns', 'auth/secrets'],
    ['platform/endpoints', 'platform/cluster', 'api/secrets', 'web/certs', 'web/waf',
     'data/bucket', 'auth/pool', 'auth/dns', 'ops/iam'],
    ['platform/nodes', 'api/database', 'api/cache', 'api/queue', 'data/stream',
     'data/database', 'web/bucket', 'auth/lambda', 'api/bucket'],
    ['api/service', 'api/alb', 'data/warehouse', 'data/etl', 'web/cdn', 'data/catalog',
     'data/backups', 'auth/alarms'],
    ['api/dns', 'web/service', 'web/dns', 'data/alarms', 'ops/alarms', 'ops/dashboards'],
]
UNITS = [u for w in WAVES for u in w]
assert len(UNITS) == 40 and len(set(UNITS)) == 40

# k7f2's plan: each unit with changes, and its changes as (kind, address, the
# attributes that change).
PLAN = {
    'platform/endpoints': [('+', 'aws_vpc_endpoint.ssm', ''), ('+', 'aws_vpc_endpoint.ssmmessages', '')],
    'platform/cluster': [('~', 'aws_eks_cluster.main', 'enabled_cluster_log_types')],
    'platform/nodes': [('~', 'aws_eks_node_group.general', 'scaling_config'),
                       ('~', 'aws_eks_node_group.spot', 'scaling_config')],
    'platform/ecr': [('+', 'aws_ecr_repository.worker', '')],
    'api/database': [('±', 'aws_db_instance.main', 'engine_version, parameter_group_name'),
                     ('~', 'aws_security_group.db', 'ingress'),
                     ('~', 'aws_iam_role_policy.snapshot_export', 'policy'),
                     ('+', 'aws_db_parameter_group.pg16', '')],
    'api/cache': [('~', 'aws_elasticache_replication_group.main', 'engine_version')],
    'api/queue': [('+', 'aws_sqs_queue.jobs', ''), ('+', 'aws_sqs_queue.jobs_dlq', '')],
    'api/service': [('~', 'aws_ecs_service.api', 'desired_count'),
                    ('~', 'aws_appautoscaling_policy.cpu', 'target_value')],
    'api/alb': [('-', 'aws_lb_listener_rule.legacy_redirect', ''), ('~', 'aws_lb_listener.https', 'ssl_policy')],
    'api/dns': [('-', 'aws_route53_record.old_api', ''), ('+', 'aws_route53_record.api_v2', '')],
    'web/bucket': [('~', 'aws_s3_bucket_lifecycle_configuration.assets', 'rule')],
    'web/cdn': [('~', 'aws_cloudfront_distribution.main', 'default_cache_behavior, price_class')],
    'web/service': [('~', 'aws_ecs_service.web', 'task_definition')],
    'web/dns': [('~', 'aws_route53_record.www', 'alias')],
    'data/stream': [('+', 'aws_kinesis_stream.events', ''), ('+', 'aws_iam_role.firehose', ''),
                    ('+', 'aws_kinesis_firehose_delivery_stream.events', '')],
    'data/etl': [('+', 'aws_glue_job.events', ''), ('+', 'aws_glue_trigger.hourly', '')],
    'data/warehouse': [('~', 'aws_redshift_cluster.main', 'number_of_nodes')],
    'data/bucket': [('~', 'aws_s3_bucket_policy.raw', 'policy'), ('←', 'aws_s3_bucket.logs', '')],
    'data/alarms': [('+', 'aws_cloudwatch_metric_alarm.stream_lag', ''),
                    ('+', 'aws_cloudwatch_metric_alarm.etl_failures', ''),
                    ('+', 'aws_cloudwatch_metric_alarm.warehouse_cpu', ''),
                    ('+', 'aws_cloudwatch_metric_alarm.warehouse_disk', '')],
    'auth/pool': [('~', 'aws_cognito_user_pool.main', 'password_policy')],
    'auth/lambda': [('~', 'aws_lambda_function.pre_signup', 'runtime, source_code_hash')],
    'ops/iam': [('~', 'aws_iam_role.deploy', 'max_session_duration'), ('~', 'aws_iam_role_policy.deploy', 'policy')],
    'ops/sns': [('+', 'aws_sns_topic.oncall', '')],
    'ops/alarms': [('~', 'aws_cloudwatch_metric_alarm.api_5xx', 'threshold')],
}
assert set(PLAN) <= set(UNITS)
UNCHANGED = [u for u in UNITS if u not in PLAN]

# k7f2's flags, most serious first: (level, what, unit, detail).
FLAGS = [
    ('red', 'replaces aws_db_instance.main', 'api/database',
     'engine_version 15.4 → 16.1 forces replacement · it holds data'),
    ('amber', 'destroys aws_lb_listener_rule.legacy_redirect', 'api/alb', ''),
    ('amber', 'destroys aws_route53_record.old_api', 'api/dns', ''),
    ('amber', 'drift: aws_security_group.db changed outside terrace', 'api/database', 'this apply puts it back'),
    ('note', 'imports aws_s3_bucket.logs cleanly', 'data/bucket', ''),
    ('note', 'waits for round 2', 'data/etl', 'planned against mock outputs from data/stream'),
]

AGENT_NOTE = ('The Postgres 16 upgrade is what this change is for, so replacing api/database is expected; '
              'a snapshot was taken at 13:58. The drifted rule opened port 5432 to 0.0.0.0/0 and '
              'should go.')

# Job 1: k7f2 applying round 1, at 6m 41s. Units applied, in the order they
# finished, with their times.
APPLIED = [('ops/sns', '4.8s'), ('platform/ecr', '6.2s'), ('data/bucket', '3.9s'), ('auth/pool', '5.1s'),
           ('web/bucket', '2.2s'), ('platform/cluster', '41.0s'), ('data/stream', '48.3s'),
           ('platform/nodes', '34.6s'), ('platform/endpoints', '1m 38s'), ('api/queue', '2.7s')]
# Units applying: their time, OpenTofu's last line, and how their output
# stands (new in the last few seconds, or quiet for a while).
RUNNING = [
    ('api/database', '4m 50s', 'aws_db_instance.main: Still creating... [4m30s elapsed]', None),
    ('web/cdn', '3m 02s', 'aws_cloudfront_distribution.main: Still modifying... [id=E2Q4M8ZK1XW7PL, 2m50s elapsed]', None),
    ('data/warehouse', '2m 14s', 'aws_redshift_cluster.main: Modifications complete after 2m3s [id=acme-prod-warehouse]', 'new'),
    ('ops/iam', '1m 52s', 'Acquiring state lock. This may take a few moments...', 'quiet 1m 40s'),
]
ROUND2 = {'data/etl': 'data/stream'}
_busy = {u for u, _ in APPLIED} | {r[0] for r in RUNNING} | set(ROUND2)
QUEUED = [u for u in UNITS if u in PLAN and u not in _busy]
assert len(APPLIED) + len(RUNNING) + len(QUEUED) + len(ROUND2) == len(PLAN)
ELAPSED, ESTIMATE = '6m 41s', 'about 5m left'

# Job 5: the same run, where api/database fails. What finished after it.
FAILED = 'api/database'
DEPENDENTS = ['api/service', 'ops/alarms']  # they need api/database
LATER = [('data/warehouse', '2m 31s'), ('web/cdn', '4m 47s'), ('ops/iam', '2m 06s'), ('api/cache', '3m 12s'),
         ('auth/lambda', '11.4s'), ('api/alb', '4.0s'), ('web/service', '1m 21s'), ('api/dns', '38.9s'),
         ('web/dns', '36.2s'), ('data/alarms', '3.3s')]
TOFU_ERROR = [
    '╷',
    '│ Error: creating RDS DB Instance (acme-prod-api-pg16): operation error RDS: CreateDBInstance, https '
    'response error StatusCode: 400, RequestID: 6c1d0b8e-2f4a-4e7b-9c35-8a1f0d7e2b64, api error '
    'InvalidParameterCombination: Cannot find version 16.1 for postgres',
    '│ ',
    '│   with aws_db_instance.main,',
    '│   on main.tf line 14, in resource "aws_db_instance" "main":',
    '│   14: resource "aws_db_instance" "main" {',
    '│ ',
    '╵',
]

# The estate, for the browser: account/environment, then project/region, then
# units. Each unit: its tier, when it was last applied and by which run, and
# whether drift was found.
LAST = {  # acme-prod/production: last applied, the run
    'platform/vpc': ('9w', 'b81c'), 'platform/kms': ('9w', 'b81c'), 'platform/logs': ('6w', 'q0d3'),
    'platform/dns': ('9w', 'b81c'), 'platform/ecr': ('3w', 'h5n2'), 'platform/endpoints': ('9w', 'b81c'),
    'platform/cluster': ('2w', 'v7e4'), 'platform/nodes': ('2w', 'v7e4'),
    'api/database': ('3d', 'n4p8'), 'api/cache': ('3d', 'n4p8'), 'api/queue': ('12d', 'x2w6'),
    'api/service': ('1h', 'f9t1'), 'api/alb': ('3d', 'n4p8'), 'api/dns': ('5w', 'm1r5'),
    'api/bucket': ('5w', 'm1r5'), 'api/secrets': ('2w', 'v7e4'),
    'web/bucket': ('4d', 'c6y0'), 'web/cdn': ('4d', 'c6y0'), 'web/service': ('2h', 'u3k9'),
    'web/dns': ('5w', 'm1r5'), 'web/waf': ('7w', 'z8a2'), 'web/certs': ('7w', 'z8a2'),
    'data/bucket': ('2h', 'u3k9'), 'data/database': ('9d', 'j4s7'), 'data/stream': ('—', ''),
    'data/etl': ('—', ''), 'data/warehouse': ('9d', 'j4s7'), 'data/catalog': ('9d', 'j4s7'),
    'data/backups': ('5w', 'm1r5'), 'data/alarms': ('9d', 'j4s7'),
    'auth/pool': ('6d', 'g2l8'), 'auth/lambda': ('6d', 'g2l8'), 'auth/secrets': ('6d', 'g2l8'),
    'auth/dns': ('5w', 'm1r5'), 'auth/alarms': ('6d', 'g2l8'),
    'ops/iam': ('1w', 'e5b3'), 'ops/sns': ('—', ''), 'ops/alarms': ('1w', 'e5b3'),
    'ops/budgets': ('8w', 'w9c1'), 'ops/dashboards': ('1w', 'e5b3'),
}
assert set(LAST) == set(UNITS)
DRIFT = {'api/database'}
PROJECTS = ['platform', 'api', 'web', 'data', 'auth', 'ops']
STAGING = {
    'platform': ['vpc', 'cluster', 'nodes', 'ecr'],
    'api': ['database', 'cache', 'queue', 'service', 'alb', 'dns'],
    'web': ['bucket', 'cdn', 'service', 'dns'],
    'data': ['bucket', 'database', 'stream', 'etl'],
}
SHARED = {'dns': ['zones'], 'ecr': ['repos'], 'iam': ['sso'], 'network': ['transit'], 'logs': ['archive']}
TOTAL_UNITS = 40 + sum(map(len, STAGING.values())) + sum(map(len, SHARED.values()))
ACCOUNTS = [('acme-prod', 'production', 'production'), ('acme-staging', 'staging', 'staging'),
            ('acme-shared', 'shared', 'shared')]
# The other run: the agent planning acme-staging/staging/api.
OTHER = ('m3q9', 'plan', 'acme-staging/staging/api', 'agent · 4 of 6 units', '1m 12s')

# ---------------------------------------------------------------- helpers


def width(parts):
    return sum(tg.width_of(t) for t, _ in parts)


def cut_parts(parts, n):
    """parts in at most n cells, the last cut to an ellipsis where they don't fit."""
    if width(parts) <= n:
        return list(parts)
    out, used = [], 0
    for t, s in parts:
        w = tg.width_of(t)
        if used + w <= n - 1:
            out.append((t, s))
            used += w
        else:
            if n - used >= 1:
                out.append((tg.cut(t, n - used), s))
            break
    return out


def wrap(text, n):
    lines, cur = [], ''
    for w in text.split(' '):
        if cur and tg.width_of(cur) + 1 + tg.width_of(w) > n:
            lines.append(cur)
            cur = w
        else:
            cur = f'{cur} {w}' if cur else w
    if cur:
        lines.append(cur)
    return lines


def hard_wrap(text, n):
    """text in lines of n cells, every character kept: verbatim output."""
    out = []
    while tg.width_of(text) > n:
        cut = text.rfind(' ', 0, n + 1)
        if cut <= 0:
            cut = n
        out.append(text[:cut])
        text = text[cut:].lstrip(' ') if text[cut] == ' ' else text[cut:]
    out.append(text)
    return out


def counts(changes):
    n = dict.fromkeys(COUNT_ORDER, 0)
    for k, _, _ in changes:
        n[k] += 1
    return n


def count_parts(changes, dim=False):
    n, parts = counts(changes), []
    for k in COUNT_ORDER:
        if n[k]:
            if parts:
                parts.append((' ', None))
            parts.append((f'{k}{n[k]}', 'subtle' if dim else KIND[k]))
    return parts


def totals(units):
    n = dict.fromkeys(COUNT_ORDER, 0)
    for u in units:
        for k, v in counts(PLAN[u]).items():
            n[k] += v
    return n


def item_parts(ch, dim=False, short=False, props=None):
    k, addr, pr = ch
    if short and addr.startswith('aws_'):
        addr = addr[4:]  # the provider's prefix goes where room is short
    pr = pr if props is None else props
    p = [(k, 'subtle' if dim else KIND[k]), (' ', None), (addr, 'subtle' if dim else 'dim')]
    if pr:
        p += [(' ', None), (pr, 'subtle' if dim else None)]
    return p


def items(changes, room, dim=False, short=False):
    """As many of a unit's changes as fit in room cells, most serious first,
    then how many more. Short of room, the provider's prefix goes, then the
    first change's attributes from the end, whole, then its address from the
    start."""
    chs = sorted(changes, key=lambda c: KIND_ORDER.index(c[0]))
    more = (lambda n: f'+{n}') if short else (lambda n: f'+{n} more')
    out = []
    for i, ch in enumerate(chs):
        p = item_parts(ch, dim, short)
        sep = [('  ', None)] if out else []
        left = len(chs) - i - 1
        tail = [('  ', None), (more(left), 'dim')] if left else []
        if width(out) + width(sep + p) + width(tail) <= room:
            out += sep + p
            continue
        if out:
            return out + [('  ', None), (more(len(chs) - i), 'dim')]
        props = [x.strip() for x in ch[2].split(',')] if ch[2] else []
        while props:
            props = props[:-1]
            p = item_parts(ch, dim, short, props=', '.join(props + ['…']) if props else '')
            if width(p) + width(tail) <= room:
                return p + tail
        k, addr = p[0], p[2]
        return [k, (' ', None), (tg.cut_left(addr[0], room - width(tail) - 2), addr[1])] + tail
    return out


def rule_bar(c, x, y, n, fraction):
    """A bar n cells long: done in the accent, the rest a dim track."""
    full = round(n * fraction)
    c.put(x, y, '━' * full, 'accent')
    c.put(x + full, y, '─' * (n - full), 'faint')


def keys(c, y, pairs, x=1):
    """A key line: each key bold in the accent, what it does dim after it."""
    parts = []
    for k, what in pairs:
        if parts:
            parts.append(('   ', None))
        parts += [(k, 'key'), (' ', None), (what, 'dim')]
    room = c.width - 1 - x
    while width(parts) > room:  # short of room, whole hints go from the right
        parts = parts[:-4]
    c.run(x, y, parts)


def run_header(c, verb='apply', target=TARGET):
    c.line(0, f' {{accent.bold|terrace}} {{faint|─}} {{bold|{verb}}} {target}»{{dim|{REGION} · }}{{bold|{CODE}}}',
           right=c.width - 1)


def home_header(c, where='~/infra'):
    c.line(0, f' {{accent.bold|terrace}} {{faint|─}} {where}»{{dim|3 accounts · {TOTAL_UNITS} units}}',
           right=c.width - 1)


def progress(c, y, done, total, running, queued, round2, x=1):
    """The run's counts, a bar, its time and the estimate."""
    e = c.width - 1
    x = c.run(x, y, [('applying', 'bold'), (' ', None), (f'{done} of {total}', None), ('  ', None)])
    rule_bar(c, x, y, 20, done / total)
    x += 22
    c.run(x, y, [(f'{running} running', None), (' · ', 'faint'), (f'{queued} queued', None), (' · ', 'faint'),
                 (f'{round2} for round 2', None)])
    c.right(e, y, [(ELAPSED, None), (' · ', 'faint'), (ESTIMATE, 'dim')])


def live_line(c, y, x_mark, x_name, x_act, unit, t, log, act):
    """A unit applying: spinner, name, how its output stands, OpenTofu's last
    line behind its gutter, and its time."""
    e = c.width - 1
    c.put(x_mark, y, '⠋', 'accent')
    c.put(x_name, y, unit, 'bold')
    if act == 'new':
        c.put(x_act, y, '◆', 'accent')
    elif act:
        c.put(x_act, y, '◇', 'warn')
    c.put(x_act + 2, y, '┃', 'rule')
    tail = [(act, 'warn')] if act and act != 'new' else [(t, 'dim')]
    room = e - width(tail) - 2 - (x_act + 4)
    c.put(x_act + 4, y, tg.cut(log, room), 'tool' if act == 'new' else 'dim')
    c.right(e, y, tail)


def queued_line(c, y, x_mark, x_name, x_list, names):
    e = c.width - 1
    c.put(x_mark, y, '○', 'subtle')
    c.put(x_name, y, f'{len(names)} queued', 'subtle')
    parts, shown = [], 0
    for i, n in enumerate(names):
        sep = [(' · ', 'faint')] if parts else []
        left = len(names) - i - 1
        tail = len(f' · +{left} more') if left else 0
        if x_list + width(parts + sep) + len(n) + tail > e:
            parts += [(' · ', 'faint'), (f'+{len(names) - i} more', 'dim')]
            break
        parts += sep + [(n, 'subtle')]
        shown += 1
    c.run(x_list, y, parts)


def round2_line(c, y, x_mark, x_name, x_text, unit):
    c.put(x_mark, y, '↻', 'note')
    c.put(x_name, y, unit, 'bold')
    c.run(x_text, y, [('waits for round 2', None), (' · ', 'faint'),
                      (f'planned against mock outputs from {ROUND2[unit]}', 'dim')])


def approved_line(c, y, x=1):
    c.run(x, y, [('approved 14:09', None), (' · ', 'faint'), ('round 1 of 2', None), (' · ', 'faint'),
                 (f'{len(PLAN)} units to apply', None), (' · ', 'faint'), (f'{len(UNCHANGED)} unchanged', 'dim')])


def run_keys(c, y):
    keys(c, y, [('ctrl-c', 'detach or cancel'), ('l', 'log'), ('s', 'show')])


def settled_line(c, y, unit, mark, time, x_name=3, x_count=22, x_items=32, x_mark=1):
    """A unit settled into the scrollback: mark, name, counts, what changed, time."""
    e = c.width - 1
    m, st = MARK[mark]
    c.put(x_mark, y, m, st)
    c.put(x_name, y, unit, 'bold')
    c.run(x_count, y, count_parts(PLAN[unit]))
    room = e - x_items - (len(time) + 2 if time else 0)
    c.run(x_items, y, items(PLAN[unit], room))
    if time:
        c.right(e, y, [(time, 'dim')])


def done_count():
    return len(APPLIED) + len(UNCHANGED)


# ---------------------------------------------------------------- job 1: watching a live run


def rail(w=108):
    """1A: Mint's rail, every unit a node, in the order the layers run."""
    h = 4 + len(UNITS) + 4
    c = Screen(w, h)
    e = w - 1
    run_header(c)
    c.put(1, 2, '■', 'accent')
    c.put(4, 2, CODE, 'bold')
    approved_line(c, 2, x=23)
    c.put(1, 3, '│', 'accent')
    applied = dict(APPLIED)
    running = {r[0]: r for r in RUNNING}
    y = 4
    for u in UNITS:
        if u in UNCHANGED:
            c.put(1, y, '=', 'subtle')
            c.put(4, y, u, 'subtle')
            c.put(23, y, 'no changes', 'subtle')
        elif u in applied:
            settled_line(c, y, u, 'applied', applied[u], x_name=4, x_count=23, x_items=33)
        elif u in running:
            live_line(c, y, 1, 4, 23, *running[u])
        elif u in ROUND2:
            round2_line(c, y, 1, 4, 27, u)
        else:
            c.put(1, y, '○', 'subtle')
            c.put(4, y, u, 'subtle')
            c.run(23, y, count_parts(PLAN[u], dim=True))
            c.run(33, y, items(PLAN[u], e - 33, dim=True))
        y += 1
    c.put(1, y, '┆', 'faint')
    c.put(1, y + 1, '□', 'subtle')
    c.put(4, y + 1, 'production', 'subtle')
    c.run(23, y + 1, [(f'round 1 of 2 · {done_count()} of 40 · {ESTIMATE}', 'dim')])
    c.right(e, y + 1, [(ELAPSED, 'dim')])
    run_keys(c, y + 3)
    return c


def block(w=108):
    """1B: Bazel's and buildx's block. Finished units print above it and stay;
    only the units applying are live, each with OpenTofu's last line."""
    c = Screen(w, 24)
    run_header(c)
    approved_line(c, 2)
    y = 4
    for u, t in APPLIED:
        settled_line(c, y, u, 'applied', t)
        y += 1
    y += 1
    progress(c, y, done_count(), 40, len(RUNNING), len(QUEUED), len(ROUND2))
    y += 1
    for r in RUNNING:
        live_line(c, y, 1, 3, 20, *r)
        y += 1
    queued_line(c, y, 1, 3, 24, QUEUED)
    round2_line(c, y + 1, 1, 3, 24, 'data/etl')
    run_keys(c, y + 3)
    return c


def waves(w=108):
    """1C: the units grouped by the layer of the dependency graph they sit in.
    A layer that's done settles to one line."""
    rows = []  # drawn after counting
    c = Screen(w, 40)
    e = w - 1
    run_header(c)
    approved_line(c, 2)
    progress(c, 4, done_count(), 40, len(RUNNING), len(QUEUED), len(ROUND2))
    applied = dict(APPLIED)
    running = {r[0]: r for r in RUNNING}
    y = 6
    cell_w, per_row = 26, 4
    for n, wave in enumerate(WAVES, 1):
        done = [u for u in wave if u in applied or u in UNCHANGED]
        live = [u for u in wave if u in running]
        waiting = [u for u in wave if u in ROUND2]
        queued = [u for u in wave if u in QUEUED]
        if len(done) == len(wave):
            mark = MARK['applied']
        elif live or done:
            mark = MARK['running']
        else:
            mark = MARK['queued']
        c.put(1, y, *mark)
        x = c.run(3, y, [(f'layer {n}', 'bold'), ('  ', None), (f'{len(done)} of {len(wave)}', None), ('  ', None)])
        rule_bar(c, x, y, 10, len(done) / len(wave))
        x += 12
        if len(done) == len(wave):
            ap = [u for u in wave if u in applied]
            parts = [(f'{len(ap)} applied', None), (': ', 'faint')]
            for i, u in enumerate(ap):
                if i:
                    parts.append((', ', 'faint'))
                parts += [(u, None), (' ', None)] + count_parts(PLAN[u])
            parts += [(' · ', 'faint'), (f'{len(done) - len(ap)} unchanged', 'dim')]
            c.run(x, y, parts)
            y += 2
            continue
        y += 1
        for u in live:
            live_line(c, y, 3, 5, 24, *running[u])
            y += 1
        for u in waiting:
            round2_line(c, y, 3, 5, 28, u)
            y += 1
        cells = ([(u, 'applied') for u in done if u in applied] + [(u, 'unchanged') for u in done if u not in applied]
                 + [(u, 'queued') for u in queued])
        for i in range(0, len(cells), per_row):
            for j, (u, state) in enumerate(cells[i:i + per_row]):
                x = 3 + j * cell_w
                m, st = MARK[state]
                faint = state in ('queued', 'unchanged')
                c.put(x, y, m, st)
                c.put(x + 2, y, u, 'subtle' if faint else None)
                if u in PLAN:
                    c.run(x + 3 + len(u), y, count_parts(PLAN[u], dim=faint))
            y += 1
        y += 1
    run_keys(c, y)
    return crop(c, y + 1)


def crop(c, h):
    """The canvas's first h rows."""
    out = Screen(c.width, h)
    out.rows = [list(r) for r in c.rows[:h]]
    return out


# ---------------------------------------------------------------- job 2: the approval digest


def digest(w):
    """2: the summary at the end of the plan, and the question. Flags first,
    then the totals, what goes away on its own, a line per unit, the agent's
    read, and approve, reject or details."""
    c = Screen(w, 80)
    e = w - 1
    narrow = w < 90
    run_header(c)
    meta = [('planned 14:02', None), (' · ', 'faint'), ('expires 15:02, in 52m', None), (' · ', 'faint'),
            ('tier production', None)]
    need = [('needs your click and sign-in', 'warn.bold')]
    if narrow:
        c.run(1, 1, meta)
        c.run(1, 2, need)
        y = 4
    else:
        c.run(1, 1, meta + [(' · ', 'faint')] + need)
        y = 3
    for level, what, unit, detail in FLAGS:
        m, st = FLAG[level]
        c.put(1, y, m, st)
        c.put(3, y, tg.cut(what, e - 3 - len(unit) - 2), 'bold' if level == 'red' else None)
        c.right(e, y, [(unit, 'dim')])
        y += 1
        if detail:
            for line in wrap(detail, e - 5):
                c.put(5, y, line, 'dim')
                y += 1
    y += 1
    t = totals(PLAN)
    names = {'+': 'add', '~': 'change', '±': 'replace', '-': 'destroy', '←': 'import'}
    parts = []
    for k in COUNT_ORDER:
        if parts:
            parts.append(('   ', None))
        parts += [(f'{k}{t[k]}', KIND[k] if t[k] else 'dim'), (' ', None), (names[k], 'dim')]
    c.run(1, y, parts)
    if not narrow:
        c.right(e, y, [(f'{len(PLAN)} units change', None), (' · ', 'faint'), (f'{len(UNCHANGED)} unchanged', 'dim')])
    y += 2
    gone = [(u, ch) for u in sorted(PLAN) for ch in PLAN[u] if ch[0] in '±-']
    gone.sort(key=lambda g: KIND_ORDER.index(g[1][0]))
    c.run(1, y, [('destroyed or replaced', 'bold'), ('  ', None), (str(len(gone)), 'dim')])
    y += 1
    addr_w = max(len(ch[1]) for _, ch in gone)
    for u, (k, addr, props) in gone:
        c.put(1, y, k, KIND[k])
        c.put(3, y, addr, None)
        x = 3 + addr_w + 3
        c.put(x, y, u, 'dim')
        if k == '±' and not narrow:
            c.put(x + 15, y, 'engine_version forces replacement', 'dim')
        y += 1
    y += 1
    c.run(1, y, [('units', 'bold'), ('  ', None), (f'{len(PLAN)} change', 'dim')])
    y += 1
    name_w = max(len(u) for u in PLAN) + (1 if narrow else 2)
    count_w = 9 if narrow else 10
    for u in sorted(PLAN):
        c.put(1, y, u, None)
        c.run(1 + name_w, y, count_parts(PLAN[u]))
        x = 1 + name_w + count_w
        c.run(x, y, items(PLAN[u], e - x, short=narrow))
        y += 1
    c.put(1, y, f'{len(UNCHANGED)} units unchanged', 'dim')
    y += 2
    c.run(1, y, [("the agent's note", 'bold'), ('  ', None), ('14:04', 'dim')])
    y += 1
    for line in wrap(AGENT_NOTE, e - 4):
        c.put(1, y, '│', 'rule')
        c.put(3, y, line, None)
        y += 1
    y += 1
    c.put(1, y, f'Apply {CODE} to {TARGET}?', 'bold')
    keys(c, y + 1, [('a', 'approve, then sign in'), ('r', 'reject'), ('d', 'details')])
    for r in (y - 1, y, y + 1, y + 2):
        c.band(r, ATTENTION)
    return crop(c, y + 3)


# ---------------------------------------------------------------- job 3: browsing the estate


def runs_block(c, y, x=1):
    """The runs going or waiting, at the top of every home look."""
    e = c.width - 1
    narrow = c.width < 90
    c.put(x, y, '?', 'warn.bold')
    c.put(x + 2, y, CODE, 'bold')
    c.run(x + 8, y, [('apply', None), (' ', None), (TARGET, None)])
    st = [('waits for your click and sign-in', 'warn'), (' · ', 'faint'), ('✖1', 'bad'), (' ', None), ('▲3', 'warn')]
    c.run(x + 41, y, st)
    c.right(e, y, [('expires in 52m', 'dim')])
    c.band(y, ATTENTION)
    code, verb, target, what, t = OTHER
    c.put(x, y + 1, '⠋', 'accent')
    c.put(x + 2, y + 1, code, 'bold')
    c.run(x + 8, y + 1, [(verb, None), (' ', None), (target, None)])
    c.put(x + 41, y + 1, what, 'dim')
    c.right(e, y + 1, [(t, 'dim')])


def logins(c, y):
    c.run(1, y, [('✓', 'good'), (' acme-prod', None), ('   ', None), ('✓', 'good'), (' acme-staging', None),
                 ('   ', None), ('✗', 'bad'), (' acme-shared', None), (' signed out; to sign in:', 'dim')])
    c.put(3, y + 1, 'aws sso login --profile acme-shared', 'cmd')


def home_keys(c, y, extra=()):
    keys(c, y, [('↑↓', 'move'), ('←→', 'out, in'), ('⏎', 'open'), ('/', 'find'), *extra, ('w', 'watch'),
                ('p', 'plan'), ('a', 'apply'), ('q', 'quit')])


def unit_last(u):
    age, run = LAST[u]
    return 'never' if age == '—' else f'{age} ago'


def miller(w=108):
    """3A: Miller columns. Projects with their rollups, then the open
    project's units, then the unit under the cursor."""
    c = Screen(w, 26)
    e = w - 1
    home_header(c)
    runs_block(c, 2)
    top = 5
    x1, x2, x3 = 1, 29, 67  # the columns
    for x in (x2 - 2, x3 - 2):
        c.vline(x, top, 11, 'rule')
    # column 1: acme-prod/production's projects
    c.put(x1, top, 'acme-prod/production', 'bold')
    c.run(x1, top + 1, [('40 units', 'dim'), (' · ', 'faint'), ('? ', 'warn'), (CODE, 'dim')])
    for i, p in enumerate(PROJECTS):
        y = top + 3 + i
        units = [u for u in UNITS if u.startswith(p + '/')]
        drift = sum(u in DRIFT for u in units)
        open_ = p == 'api'
        c.put(x1 + 2, y, p, 'bold' if open_ else None)
        c.put(x1 + 11, y, f'{len(units)} units', 'dim')
        if drift:
            c.put(x1 + 20, y, f'▲{drift}', 'warn')
        if open_:
            c.put(x1 + 24, y, '›', 'accent.bold')
            c.band(y, SUBTLE, x1 - 1, x2 - 3)
    # column 2: api's units
    c.run(x2, top, [('api', 'bold'), (' · ', 'faint'), (REGION, 'dim')])
    c.run(x2, top + 1, [('8 units', 'dim'), (' · ', 'faint'), ('▲1 drift', 'warn')])
    c.run(x2 + 2, top + 2, [('unit', 'dim')])
    c.put(x2 + 13, top + 2, 'tier', 'dim')
    c.put(x2 + 25, top + 2, 'applied', 'dim')
    api = [u for u in UNITS if u.startswith('api/')]
    api.sort(key=lambda u: (u != 'api/database', u))
    for i, u in enumerate(api):
        y = top + 3 + i
        name = u.split('/')[1]
        cur = u == 'api/database'
        if cur:
            c.put(x2 - 1, y, '▌', 'key')
        c.put(x2 + 2, y, name, 'sel' if cur else None)
        c.put(x2 + 13, y, 'production', 'dim')
        c.put(x2 + 25, y, unit_last(u), 'dim')
        if u in DRIFT:
            c.put(x2 + 34, y, '▲', 'warn')
        if cur:
            c.band(y, SELECTION, x2 - 1, x3 - 3)
    # column 3: the unit under the cursor
    c.put(x3, top, 'api/database', 'bold')
    c.put(x3, top + 1, 'acme-prod/production/api/eu-west-1', 'dim')
    rows = [
        ('tier', [('production', None)]),
        ('', [('apply and destroy need you', 'dim')]),
        ('applied', [('3d ago', None), (' by ', 'dim'), ('n4p8', None), (' ✓', 'good')]),
        ('drift', [('▲ ', 'warn'), ('aws_security_group.db', None)]),
        ('', [('found by k7f2 at 14:02', 'dim')]),
        ('in k7f2', [('+1', 'good'), (' ', None), ('~2', 'warn'), (' ', None), ('±1', 'bad'), ('  ', None),
                     ('waits for you', 'warn')]),
        ('needs', [('platform/kms', None), (', ', 'faint'), ('platform/vpc', None)]),
        ('needed by', [('api/service', None), (', ', 'faint'), ('ops/alarms', None)]),
    ]
    for i, (label, parts) in enumerate(rows):
        y = top + 3 + i
        c.put(x3, y, label, 'dim')
        c.run(x3 + 11, y, cut_parts(parts, e - x3 - 11))
    logins(c, top + 12)
    home_keys(c, top + 15, extra=[('s', 'show')])
    return crop(c, top + 16)


def fuzzy(query, text):
    """The positions in text that match query, or None: the query whole where
    it appears, else its letters in order."""
    i = text.find(query)
    if i >= 0:
        return set(range(i, i + len(query)))
    pos, j = set(), 0
    for k, ch in enumerate(text):
        if j < len(query) and ch == query[j]:
            pos.add(k)
            j += 1
    return pos if j == len(query) else None


def tree(w=108):
    """3B: one tree, trimmed to what matches the search, each match in its
    path, folders with their rollups."""
    query = 'datab'
    c = Screen(w, 40)
    e = w - 1
    home_header(c)
    runs_block(c, 2)
    x_tier, x_last, x_flag = 50, 64, 82
    y = 5
    c.put(3, y, 'target', 'dim')
    c.put(x_tier, y, 'tier', 'dim')
    c.put(x_last, y, 'applied', 'dim')
    y += 1
    estates = [
        ('acme-prod/production', 'production', {p: [u.split('/')[1] for u in UNITS if u.startswith(p + '/')]
                                                for p in PROJECTS}),
        ('acme-staging/staging', 'staging', STAGING),
        ('acme-shared/shared', 'shared', SHARED),
    ]
    matched = 0
    for acct, tier, projects in estates:
        n_units = sum(map(len, projects.values()))
        hits = {}
        for p, units in projects.items():
            for u in units:
                m = fuzzy(query, f'{p}/{u}')
                if m is not None:
                    hits.setdefault(p, []).append((u, m))
        matched += sum(map(len, hits.values()))
        c.put(3, y, acct, 'bold')
        c.put(x_tier, y, tier, 'dim')
        roll = [(f'{n_units} units', 'dim')]
        if hits:
            roll += [(' · ', 'faint'), (f'{sum(map(len, hits.values()))} match', None)]
        else:
            roll += [(' · ', 'faint'), ('no match', 'dim')]
        if acct == TARGET:
            roll += [(' · ', 'faint'), ('▲1', 'warn'), (' · ', 'faint'), ('? ', 'warn.bold'), (CODE, None)]
        if acct.startswith('acme-staging'):
            roll += [(' · ', 'faint'), ('⠋ ', 'accent'), (OTHER[0], None)]
        c.run(x_last, y, roll)
        y += 1
        names = [p for p in projects if p in hits]
        rest = len(projects) - len(names)
        for i, p in enumerate(names):
            last_p = i == len(names) - 1 and not rest
            c.put(3, y, '└─' if last_p else '├─', 'faint')
            m_p = set()
            for u, m in hits[p]:
                m_p |= {k for k in m if k < len(p)}
            for k, ch in enumerate(p):
                c.put(6 + k, y, ch, 'accent.bold' if k in m_p else None)
            c.run(6 + len(p), y, [(' · ', 'faint'), (REGION, 'dim')])
            units = projects[p]
            pr = [(f'{len(units)} units', 'dim')]
            if acct == TARGET and p == 'api':
                pr += [(' · ', 'faint'), ('▲1', 'warn')]
            if acct.startswith('acme-staging') and p == 'api':
                pr += [(' · ', 'faint'), ('⠋ ', 'accent'), (OTHER[0], None)]
            c.run(x_last, y, pr)
            y += 1
            stem = '   ' if last_p else '│  '
            left = len(units) - len(hits[p])
            for j, (u, m) in enumerate(hits[p]):
                last_u = j == len(hits[p]) - 1 and not left
                c.put(3, y, stem + ('└─' if last_u else '├─'), 'faint')
                off = len(p) + 1
                for k, ch in enumerate(u):
                    c.put(9 + k, y, ch, 'accent.bold' if (k + off) in m else None)
                full = f'{p}/{u}'
                cur = acct == TARGET and full == 'api/database'
                c.put(x_tier, y, tier, 'dim')
                if acct == TARGET:
                    c.put(x_last, y, unit_last(full), 'dim')
                    c.put(x_last + 9, y, LAST[full][1], 'dim')
                    if full in DRIFT:
                        c.run(x_flag, y, [('▲ drift', 'warn')])
                    if full in PLAN:
                        c.run(x_flag + 9, y, [('? ', 'warn'), (CODE, None), (' ', None)] + count_parts(PLAN[full]))
                elif acct.startswith('acme-staging') and p == 'api':
                    c.run(x_last, y, [('⠋ ', 'accent'), (f'planning in {OTHER[0]}', None)])
                else:
                    c.put(x_last, y, '2d ago', 'dim')
                if cur:
                    c.put(0, y, '▌', 'key')
                    c.band(y, SELECTION, 0, w)
                y += 1
            if left:
                c.put(3, y, stem + '└─', 'faint')
                c.put(9, y, f'{left} more', 'dim')
                y += 1
        if rest and hits:
            c.put(3, y, '└─', 'faint')
            c.put(6, y, f'{rest} more {"projects" if rest > 1 else "project"}', 'dim')
            y += 1
    y += 1
    c.put(1, y, '/', 'key')
    c.put(3, y, query, 'field')
    c.put(3 + len(query), y, ' ', 'cursor')
    c.band(y, SUBTLE, 2, 30)
    c.right(e, y, [(f'{matched} of {TOTAL_UNITS} units match', None), (' · ', 'faint'), ('esc', 'key'),
                   (' clears', 'dim')])
    y += 2
    logins(c, y)
    home_keys(c, y + 3)
    return crop(c, y + 4)


def table(w=108):
    """3C: k9s's table. One level at a time, titled with its scope and count;
    a drill stack and its breadcrumbs."""
    show = 17
    c = Screen(w, 40)
    e = w - 1
    home_header(c)
    runs_block(c, 2)
    top = 5
    rows = sorted(UNITS)
    h = show + 3
    c.box(0, top, w, h, 'rule')
    title = f' units · {TARGET} [40] '
    tx = (w - len(title)) // 2
    c.run(tx, top, [(' units', 'accent.bold'), (' · ', 'faint'), (TARGET, 'bold'), (' [40] ', 'dim')])
    cols = [(2, 'UNIT'), (22, 'TIER'), (35, 'APPLY'), (44, 'APPLIED'), (58, 'BY'), (66, 'DRIFT'), (76, f'IN A RUN')]
    for x, name in cols:
        c.put(x, top + 1, name, 'bold')
    c.put(6, top + 1, '↑', 'accent')
    for i, u in enumerate(rows[:show]):
        y = top + 2 + i
        cur = u == 'api/database'
        if cur:
            c.put(1, y, '▌', 'key')
        c.put(2, y, u, 'sel' if cur else None)
        c.put(22, y, 'production', 'dim')
        c.put(35, y, 'human', 'dim')
        c.put(44, y, unit_last(u), 'dim')
        c.put(58, y, LAST[u][1] or '—', 'dim')
        if u in DRIFT:
            c.put(66, y, '▲ drift', 'warn')
        if u in PLAN:
            c.run(76, y, [('? ', 'warn'), (CODE, None), ('  ', None)] + count_parts(PLAN[u]))
        if cur:
            c.band(y, SELECTION, 1, w - 1)
    more = len(rows) - show
    c.run(w - 18, top + h - 1, [(f' ▼ {more} more ', 'dim')])
    y = top + h
    c.run(1, y, [(' acme-prod ', 'crumb.dim'), (' ', None), (' production ', 'crumb.dim'), (' ', None),
                 (' units ', 'crumb')])
    logins(c, y + 2)
    keys(c, y + 5, [('↑↓', 'move'), ('⏎', 'open'), ('esc', 'back'), (':', 'jump'), ('/', 'filter'),
                    ('w', 'watch'), ('p', 'plan'), ('a', 'apply'), ('q', 'quit')])
    return crop(c, y + 6)


# ---------------------------------------------------------------- job 4: drilling into a unit

DB = [  # api/database's changes in k7f2, as the drill-down shows them
    ('±', 'aws_db_instance.main', 'replace', [('✖ ', 'bad'), ('holds data', 'bad')], [
        ('engine_version', '"15.4"', '"16.1"', 'forces replacement'),
        ('parameter_group_name', '"acme-prod-api-pg15"', '"acme-prod-api-pg16"', ''),
    ], '6 more known only after apply'),
    ('~', 'aws_security_group.db', 'change', [('▲ ', 'warn'), ('drift', 'warn')], [
        ('ingress', '- tcp 5432 from 0.0.0.0/0', None, 'added outside terrace'),
        ('', '  tcp 5432 from 10.20.0.0/16', None, 'unchanged'),
    ], ''),
    ('~', 'aws_iam_role_policy.snapshot_export', 'change', [], [('policy', None, None, '')], ''),
    ('+', 'aws_db_parameter_group.pg16', 'add', [], [
        ('family', None, '"postgres16"', ''),
        ('name', None, '"acme-prod-api-pg16"', ''),
        ('parameter', None, '2 blocks', ''),
    ], ''),
]
POLICY = [  # (' ', '-' or '+', the line)
    (' ', '{'),
    (' ', '  "Version": "2012-10-17",'),
    (' ', '  "Statement": ['),
    (' ', '    {'),
    (' ', '      "Sid": "ExportSnapshots",'),
    (' ', '      "Effect": "Allow",'),
    (' ', '      "Action": ['),
    (' ', '        "s3:PutObject",'),
    ('-', '        "s3:GetObject"'),
    ('+', '        "s3:GetObject",'),
    ('+', '        "s3:DeleteObject"'),
    (' ', '      ],'),
    ('-', '      "Resource": "arn:aws:s3:::acme-prod-db-exports/*"'),
    ('+', '      "Resource": "arn:aws:s3:::acme-prod-db-exports/pg16/*"'),
    (' ', '    }'),
    (' ', '  ]'),
    (' ', '}'),
]


def policy_lines(c, y, x):
    for sign, text in POLICY:
        st = {'-': 'bad', '+': 'good', ' ': 'dim'}[sign]
        c.put(x, y, sign, st)
        c.put(x + 2, y, text, st)
        y += 1
    return y


def resource_detail(c, y, x, e, res, attr_w=22):
    """One resource's changes: its address, then each attribute old to new."""
    k, addr, verb, flag, attrs, after = res
    c.put(x, y, k, KIND[k])
    c.put(x + 2, y, addr, 'bold')
    c.run(x + 2 + len(addr) + 2, y, [(verb, KIND[k])] + ([(' · ', 'faint')] + flag if flag else []))
    y += 1
    for name, old, new, why in attrs:
        c.put(x + 4, y, name, None)
        ax = x + 4 + attr_w
        if name == 'policy':
            c.run(ax, y, [('JSON', 'dim'), (' · ', 'faint'), ('3 lines change', 'dim')])
            y = policy_lines(c, y + 1, x + 6)
            continue
        if new is None:  # a set's members, added or removed
            sign = old[0]
            c.put(ax, y, old, 'bad' if sign == '-' else 'dim')
            if why:
                c.put(ax + 32, y, why, 'warn' if sign == '-' else 'dim')
        elif old is None:
            c.put(ax, y, new, 'good')
        else:
            parts = [(old, 'bad'), (' → ', 'dim'), (new, 'good')]
            c.run(ax, y, parts)
            if why:
                c.put(ax + width(parts) + 3, y, why, 'bad')
        y += 1
    if after:
        c.put(x + 4, y, f'· {after}', 'dim')
        y += 1
    return y


def show_header(c, unit='api/database'):
    run_header(c, verb='show', target=f'{CODE} {unit}')
    c.run(1, 1, [('apply', None), (' ', None), (TARGET, None), (' · ', 'faint'),
                 ('waits for your click and sign-in', 'warn'), (' · ', 'faint'), ('expires in 52m', 'dim')])


def stack(w=108):
    """4A: k9s's stack. One view at a time, drilled into from the run, with
    breadcrumbs at the foot."""
    c = Screen(w, 60)
    e = w - 1
    show_header(c)
    top = 3
    y = top + 2
    for res in DB:
        y = resource_detail(c, y, 2, e - 1, res) + 1
    h = y - top + 0
    c.box(0, top, w, h, 'rule')
    c.run((w - 40) // 2, top, [(' changes', 'accent.bold'), (' · ', 'faint'), ('api/database', 'bold'),
                                (' [4 resources] ', 'dim')])
    y = top + h
    c.run(1, y, [(f' {CODE} ', 'crumb.dim'), (' ', None), (' api/database ', 'crumb.dim'), (' ', None),
                 (' changes ', 'crumb')])
    n = sorted(PLAN).index('api/database') + 1
    c.right(e, y, [(f'unit {n} of {len(PLAN)} in ', 'dim'), (CODE, 'dim')])
    keys(c, y + 1, [('↑↓', 'scroll'), ('⏎', 'resource'), ('esc', 'back'), ('l', 'log'), ('n', 'next unit'),
                    ('a', 'approve'), ('q', 'quit')])
    return crop(c, y + 2)


def panes(w=108):
    """4B: lazygit's panes. The run's units and the open unit's resources
    stacked on the left, the resource under the cursor in full on the right."""
    H = 30
    c = Screen(w, H)
    e = w - 1
    show_header(c)
    lw = 40  # the left column, borders and all
    top = 3
    # [1] units
    uh = 12
    c.box(0, top, lw, uh, 'rule', kind='round')
    c.run(2, top, [('[1]', 'dim'), (' units ', 'bold'), (f'{len(PLAN)} ', 'dim')])
    units = sorted(PLAN)
    i0 = units.index('api/database') - 1
    for i, u in enumerate(units[i0:i0 + uh - 2]):
        y = top + 1 + i
        cur = u == 'api/database'
        c.put(2, y, u, 'bold' if cur else None)
        c.right(lw - 2, y, count_parts(PLAN[u]))
        if cur:
            c.band(y, SUBTLE, 1, lw - 1)
    n = units.index('api/database') + 1
    c.run(lw - 16, top + uh - 1, [(f' {n} of {len(PLAN)} ', 'dim')])
    # [2] resources
    rt = top + uh
    rh = H - 1 - rt
    c.box(0, rt, lw, rh, 'key', kind='round')
    c.run(2, rt, [('[2]', 'key'), (' api/database ', 'bold'), ('4 ', 'dim')])
    y = rt + 1
    for res in DB:
        k, addr, verb, flag, attrs, after = res
        cur = addr == 'aws_iam_role_policy.snapshot_export'
        c.put(2, y, k, KIND[k])
        c.put(4, y, tg.cut(addr, lw - 5), 'sel' if cur else None)
        what = {'aws_db_instance.main': [('engine_version forces replacement', 'bad')],
                'aws_security_group.db': [('ingress', None), (' · ', 'faint'), ('▲ drift', 'warn')],
                'aws_iam_role_policy.snapshot_export': [('policy', None), (' · ', 'faint'), ('JSON', 'dim')],
                'aws_db_parameter_group.pg16': [('new', 'dim')]}[addr]
        c.run(4, y + 1, cut_parts(what, lw - 6))
        if cur:
            c.put(1, y, '▌', 'key')
            c.put(1, y + 1, '▌', 'key')
            c.band(y, SELECTION, 1, lw - 1)
            c.band(y + 1, SELECTION, 1, lw - 1)
        y += 3
    # [3] the resource
    rx = lw
    rw = w - lw
    c.box(rx, top, rw, H - 1 - top, 'rule', kind='round')
    c.run(rx + 2, top, [('[3]', 'dim'), (' aws_iam_role_policy.snapshot_export ', 'bold')])
    y = top + 2
    c.run(rx + 2, y, [('~', 'warn'), (' ', None), ('change', 'warn'), (' · ', 'faint'), ('policy', None),
                      (' · ', 'faint'), ('3 lines change', 'dim')])
    y = policy_lines(c, y + 2, rx + 2)
    y += 1
    c.run(rx + 2, y, [('role', 'dim'), ('  ', None), ('acme-prod-api-snapshot-export', None),
                      ('  unchanged', 'dim')])
    keys(c, H - 1, [('tab', 'pane'), ('↑↓', 'move'), ('⏎', 'focus'), ('esc', 'back'), ('l', 'log'),
                    ('a', 'approve'), ('q', 'quit')])
    return c


# ---------------------------------------------------------------- job 5: a failure


def failure(w=108):
    """5: in 1B's style. api/database fails; its error stays in the
    scrollback, verbatim behind its gutter; what needs it doesn't run; the
    close says what applied and what didn't."""
    c = Screen(w, 80)
    e = w - 1
    run_header(c)
    approved_line(c, 2)
    y = 4
    for u, t in APPLIED + LATER[:1]:
        settled_line(c, y, u, 'applied', t)
        y += 1
    # the failure
    c.put(1, y, '✗', 'bad')
    c.put(3, y, FAILED, 'bad.bold')
    c.run(22, y, count_parts(PLAN[FAILED]))
    c.run(32, y, [('failed', 'bad'), (' · ', 'faint'), ('3 of 4 changes applied', None), (' · ', 'faint'),
                  ('aws_db_instance.main not replaced', None)])
    c.right(e, y, [('6m 12s', 'dim')])
    y += 1
    for line in TOFU_ERROR:
        hang = 2 if line.startswith('│ ') else 0
        for i, part in enumerate(hard_wrap(line, e - 5 - hang)):
            c.put(3, y, '┃', 'bad')
            c.put(5 + (hang if i else 0), y, part, 'tool')
            y += 1
    for u in DEPENDENTS:
        c.put(1, y, '⊘', 'bad')
        c.put(3, y, u, 'bold')
        c.run(22, y, count_parts(PLAN[u], dim=True))
        c.run(32, y, [("didn't run", 'bad'), (' · ', 'faint'), (f'needs {FAILED}, which failed', 'dim')])
        y += 1
    for u, t in LATER[1:]:
        settled_line(c, y, u, 'applied', t)
        y += 1
    y += 1
    # the close
    c.put(1, y, '✗', 'bad.bold')
    c.run(3, y, [(f'{CODE} failed', 'bad.bold'), (' · ', 'faint'), ('round 1 of 2', None)])
    c.right(e, y, [('11m 04s', 'dim')])
    y += 1
    full = [u for u, _ in APPLIED + LATER]
    n = totals(full)
    db = counts([ch for ch in PLAN[FAILED] if ch[0] != '±'])
    for k in n:
        n[k] += db[k]
    tparts = []
    for k in COUNT_ORDER:
        if n[k]:
            if tparts:
                tparts.append((' ', None))
            tparts.append((f'{k}{n[k]}', KIND[k]))
    close = [
        ('applied', [(f'{len(full)} units', None), (' in full, ', 'dim'), (FAILED, None), (' in part', 'dim'),
                     ('  ', None)] + tparts),
        ('failed', [(FAILED, 'bad'), (' · ', 'faint'), ('aws_db_instance.main not replaced; the old one is in place',
                                                      None)]),
        ("didn't run", [(', '.join(DEPENDENTS), None), (' · ', 'faint'), (f'each needs {FAILED}', 'dim')]),
        ('not reached', [('data/etl', None), (' · ', 'faint'), ('round 2 starts only after a clean round 1', 'dim')]),
        ('unchanged', [(f'{len(UNCHANGED)} units', 'dim')]),
    ]
    for label, parts in close:
        c.put(3, y, label, 'dim')
        c.run(16, y, parts)
        y += 1
    y += 1
    c.put(1, y, 'next', 'bold')
    y += 1
    for lead, cmd in [('the whole log', f'terrace show {CODE} --log'),
                      ("once it's fixed, plan what's left and ask again", f'terrace apply {TARGET}')]:
        c.put(3, y, lead, None)
        c.put(5, y + 1, cmd, 'cmd')
        y += 2
    return crop(c, y)


# ---------------------------------------------------------------- the round


def readme(w=108):
    text = [
        ('bold', 'terrace · terminal look · round 1'),
        (None, ''),
        (None, 'Alternatives for each job, in one visual language: the same marks, colours, header and keys'),
        (None, 'everywhere, so a look can be picked per job. Say "1B, 2, 3A, 4A".'),
        (None, ''),
        ('bold', 'The world'),
        (None, 'One run, k7f2, applying acme-prod/production: 40 units in eu-west-1, 24 with changes.'),
        (None, 'Unit paths are relative to the target; a region every unit shares moves to the header.'),
        (None, ''),
        ('bold', 'The rows'),
        (None, '1  watching the run, mid-way: 26 of 40 done, 4 applying, 9 queued, 1 waiting for round 2.'),
        (None, '   data/warehouse has new output (◆); ops/iam has been quiet 1m 40s on a state lock (◇).'),
        (None, '   A  a rail, every unit a node. 48 rows, past a 44-row pane; its live region runs from ops/iam,'),
        (None, '      still in layer 2, to the end: 26 rows, past a 24-row pane.'),
        (None, '   B  a block: finished units print above it and stay; only what is applying is live.'),
        (None, '   C  layers of the dependency graph; a layer that is done settles to one line.'),
        (None, '2  the approval digest, at 108 and 73 columns. A replacement and destroys need the sign-in'),
        (None, '   as well as the click, so this apply needs both.'),
        (None, '3  browsing the estate, full screen. A Miller columns, B a tree trimmed to a search,'),
        (None, '   C a table with a drill stack and breadcrumbs.'),
        (None, '4  drilling into api/database in k7f2. A a stack, one view at a time; B lists beside detail.'),
        (None, '5  a failure in 1B\'s style: the error verbatim, what needed it, and the close.'),
        (None, ''),
        ('bold', 'Marks'),
        (None, '○ queued   ⠋ applying   = no changes   ✓ applied   ✗ failed   ⊘ didn\'t run   ↻ round 2'),
        (None, '+ add   ~ change   ± replace   - destroy   ← import      ✖ red   ▲ amber   · note'),
        (None, '? waits for you   ◆ new output   ◇ quiet   ┃ the tools\' own words'),
        (None, ''),
        ('bold', 'Colour'),
        (None, 'Nord, the default dark theme of the token format terrace shares with Portal, Switchboard'),
        (None, 'and Stitch. Every colour is one of its 19 base tokens, and the canvas is painted on every cell.'),
    ]
    c = Screen(w, len(text) + 2)
    c.put(1, 0, ' ')
    for i, (st, t) in enumerate(text, 1):
        c.put(2, i, t, st)
    # the marks, in their colours
    return c


FRAMES = [  # (row, key, function, label, title)
    (1, '1a-rail-108', rail, '1A · watching a run · a rail, every unit a node', f'terrace watch {CODE}'),
    (1, '1b-block-108', block, '1B · watching a run · a live block, finished units above', f'terrace watch {CODE}'),
    (1, '1c-waves-108', waves, '1C · watching a run · dependency layers', f'terrace watch {CODE}'),
    (2, '2-digest-108', lambda: digest(108), '2 · the approval digest · 108 columns', f'terrace apply {TARGET}'),
    (2, '2-digest-73', lambda: digest(73), '2 · the approval digest · 73 columns', f'terrace apply {TARGET}'),
    (3, '3a-miller-108', miller, '3A · browsing · Miller columns', 'terrace'),
    (3, '3b-tree-108', tree, '3B · browsing · a tree trimmed to a search', 'terrace'),
    (3, '3c-table-108', table, '3C · browsing · a table, drill stack and breadcrumbs', 'terrace'),
    (4, '4a-stack-108', stack, '4A · drilling into a unit · a stack', f'terrace show {CODE} api/database'),
    (4, '4b-panes-108', panes, '4B · drilling into a unit · list beside detail', f'terrace show {CODE} api/database'),
    (5, '5-failure-108', failure, '5 · a failure, in 1B\'s style', f'terrace watch {CODE}'),
]

def main(argv):
    r = tg.Round(HERE, area='terrace', theme=THEME, stripes='┃')
    r.add('readme', readme(), '', title='READ ME', name='READ ME', row=0)
    drawn = []
    for row, key, fn, label, title in FRAMES:
        c = fn()
        drawn.append((key, c))
        r.add(key, c, '', title=f'{title} — {c.width}×{c.height}', name=label, row=row)
    r.write(argv[:2])
    bad = 0
    for key, c in drawn:
        with open(os.path.join(HERE, 'frames', key + '.ansi')) as f:
            back = tg.read_ansi(f.read())
        diffs = tg.compare(c, back)
        if diffs:
            bad += 1
            print(tg.describe(key, diffs))
        names = UNITS + [ch[1] for chs in PLAN.values() for ch in chs]
        breaks = tg.sweep(c, names)
        if breaks:
            print(f'{key} width checks: ' + '; '.join(f'{rule}, {shown}' for rule, shown in breaks))
    return 1 if bad else 0


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
