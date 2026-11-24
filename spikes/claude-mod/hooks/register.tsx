import { atom, read, update } from 'claude-code'
import type { Engine, Register } from 'claude-code'

import type { Account, Entry, Run, Tab, Tier, Unit } from '../types'

// Set before use: the estate's checkout, and a folder for the runs' logs.
const ROOT = '/path/to/estate'
const LOGS = '/tmp'
const PANE = 'infra'
const APPROVE = 'infra-approve'

const runAtom = atom({ plugin: 'infra-demo', key: 'run' } as const, null)
const tabAtom = atom({ plugin: 'infra-demo', key: 'tab' } as const, 'targets')
const pathAtom = atom({ plugin: 'infra-demo', key: 'path' } as const, 'aws')
const entriesAtom = atom({ plugin: 'infra-demo', key: 'entries' } as const, [])
const pageAtom = atom({ plugin: 'infra-demo', key: 'page' } as const, 0)
const expandedAtom = atom({ plugin: 'infra-demo', key: 'expanded' } as const, null)
const accountsAtom = atom({ plugin: 'infra-demo', key: 'accounts' } as const, [])
const bandHiddenAtom = atom({ plugin: 'infra-demo', key: 'isBandHidden' } as const, false)

// The engine's environment: no ambient AWS keys (SSO profiles only), no
// terragrunt provider-cache server, OpenTofu as the binary.
const CLEAN_ENV = [
  'env',
  '-u', 'TERRAGRUNT_PROVIDER_CACHE',
  '-u', 'TERRAGRUNT_PROVIDER_CACHE_DIR',
  '-u', 'TG_PROVIDER_CACHE_DIR',
  '-u', 'AWS_ACCESS_KEY_ID',
  '-u', 'AWS_SECRET_ACCESS_KEY',
  '-u', 'AWS_SESSION_TOKEN',
  '-u', 'AWS_PROFILE',
  'AWS_SHARED_CREDENTIALS_FILE=/dev/null',
  'TG_TF_PATH=tofu',
]

const ANSI = /\x1b\[[0-9;]*m/g
const LINE = /^\d\d:\d\d:\d\d\.\d+\s+(STDOUT|STDERR|INFO|WARN|ERROR|DEBUG)\s+(?:\[([^\]]+)\]\s+)?(.*)$/
const MODULE = /^- Module (.+)$/
const PLAN = /^Plan: (\d+) to add, (\d+) to change, (\d+) to destroy/
const CHANGE = /^# (\S+) (will be created|will be updated in-place|will be destroyed|must be replaced)/
const SYMBOL: Record<string, string> = {
  'will be created': '+',
  'will be updated in-place': '~',
  'will be destroyed': '−',
  'must be replaced': '±',
}

let live: Run | null = null
let isDirty = false
let log: string[] = []
const envsByAccount = new Map<string, string[]>()
let accountNames: string[] | null = null

// ── tiers ─────────────────────────────────────────────────────────────────────

const RANK: Record<Tier, number> = { open: 0, staging: 1, production: 2 }
const strictest = (tiers: Tier[]) => tiers.reduce<Tier>((a, b) => (RANK[b] > RANK[a] ? b : a), 'open')
const envTier = (env: string): Tier => (env === 'production' ? 'production' : env === 'staging' ? 'staging' : 'open')

const visibleDirs = async ($: Engine, path: string) =>
  (await $.fs.list(`${ROOT}/${path}`))
    .filter(e => e.kind === 'dir' && !e.name.startsWith('.') && !e.name.startsWith('_'))
    .map(e => e.name)
    .sort()

async function envsOf($: Engine, account: string) {
  if (!envsByAccount.has(account)) envsByAccount.set(account, await visibleDirs($, `aws/${account}`))
  return envsByAccount.get(account) ?? []
}

// `common` spans an account's environments, so it carries production's tier in
// an account that has one; a path above environment level takes the strictest
// tier beneath it.
async function tierOf($: Engine, path: string): Promise<Tier> {
  const [, account, env] = path.split('/')
  if (!account) {
    accountNames ??= await visibleDirs($, 'aws')
    return strictest(await Promise.all(accountNames.map(a => tierOf($, `aws/${a}`))))
  }
  const envs = await envsOf($, account)
  const tierIn = (e: string): Tier => (e === 'common' && envs.includes('production') ? 'production' : envTier(e))
  return env ? tierIn(env) : strictest(envs.map(tierIn))
}

const tierColor = (t: Tier) => (t === 'production' ? 'red' : t === 'staging' ? 'yellow' : 'green')

// ── targets ───────────────────────────────────────────────────────────────────

async function go($: Engine, path: string) {
  const names = await visibleDirs($, path)
  const entries: Entry[] = await Promise.all(
    names.map(async name => ({
      name,
      isUnit: await $.fs.exists(`${ROOT}/${path}/${name}/terragrunt.hcl`),
      tier: await tierOf($, `${path}/${name}`),
    })),
  )
  await update($, pathAtom, () => path)
  await update($, entriesAtom, () => entries)
  await update($, pageAtom, () => 0)
}

const parent = (path: string) => path.split('/').slice(0, -1).join('/') || 'aws'

// ── runs ──────────────────────────────────────────────────────────────────────

const totals = (units: Unit[]) =>
  units.reduce((t, u) => ({ add: t.add + u.add, change: t.change + u.change, destroy: t.destroy + u.destroy }), {
    add: 0,
    change: 0,
    destroy: 0,
  })

const counts = (units: Unit[]) => {
  const t = totals(units)
  return `+${t.add} ~${t.change} −${t.destroy}`
}

const unitCounts = (u: Unit) => (u.add + u.change + u.destroy === 0 ? 'no changes' : `+${u.add} ~${u.change} −${u.destroy}`)

const isLive = (r: Run) => r.phase === 'planning' || r.phase === 'applying'

const shortTarget = (target: string, columns: number) =>
  columns < 70 ? target.split('/').slice(-2).join('/') : target.replace(/^aws\//, '')

const unitName = (r: Run, u: Unit, columns: number) => {
  const name = u.name === '.' ? r.target.split('/').slice(-2).join('/') : u.name
  return columns < 60 ? name.split('/').pop() ?? name : name
}

function normalise(target: string, raw: string) {
  let s = raw.trim()
  const abs = `${ROOT}/${target}`
  if (s.startsWith(abs)) s = s.slice(abs.length)
  s = s.replace(/^\.\//, '').replace(/^\//, '').replace(/\/$/, '')
  return s === '' || s === '.' ? '.' : s
}

function unitFor(r: Run, name: string): Unit {
  let u = r.units.find(x => x.name === name)
  if (!u) {
    u = { name, status: 'queued', add: 0, change: 0, destroy: 0, changes: [], errors: [] }
    r.units.push(u)
  }
  return u
}

function onLine(r: Run, raw: string) {
  const text = raw.replace(ANSI, '')
  log.push(text)

  const module = text.match(MODULE)
  if (module) {
    unitFor(r, normalise(r.target, module[1]))
    isDirty = true
    return
  }

  const m = text.match(LINE)
  if (!m) return
  const [, level, prefix, msg] = m
  const name = prefix ? normalise(r.target, prefix) : '.'

  if (msg.startsWith('tofu: ')) {
    const t = msg.slice(6).trim()
    const u = unitFor(r, name)
    if (u.status === 'queued') u.status = 'running'
    const plan = t.match(PLAN)
    const change = t.match(CHANGE)
    if (plan) {
      u.add = Number(plan[1])
      u.change = Number(plan[2])
      u.destroy = Number(plan[3])
      u.status = 'done'
    } else if (t.startsWith('No changes.')) {
      u.status = 'done'
    } else if (change) {
      u.changes.push(`${SYMBOL[change[2]]} ${change[1]}`)
    } else if (t.includes('Error: ') && u.errors.length < 6) {
      u.errors.push(t.replace(/^│\s*/, ''))
    }
    isDirty = true
    return
  }

  if (level === 'ERROR') {
    const u = prefix ? unitFor(r, name) : r.units.length === 1 ? r.units[0] : null
    if (!u) return
    if (/has finished with an error|will have to return an error/.test(msg)) u.status = 'failed'
    else if (u.errors.length < 6 && !msg.startsWith('*')) u.errors.push(msg.trim())
    isDirty = true
  }
}

async function hydrate($: Engine) {
  if (!live) {
    const r = await read($, runAtom)
    live = r ? (JSON.parse(JSON.stringify(r)) as Run) : null
  }
  return live
}

async function flush($: Engine) {
  if (!live) return
  isDirty = false
  const snapshot = JSON.parse(JSON.stringify(live)) as Run
  await update($, runAtom, () => snapshot)
  if (live.phase === 'planning') {
    const finished = live.units.filter(u => u.status === 'done' || u.status === 'failed').length
    $.ui.status(`infra: plan ${finished}/${live.units.length || '?'}`)
  }
}

async function startPlan($: Engine, target: string, wantsApproval: boolean) {
  const current = await hydrate($)
  if (current && (isLive(current) || current.phase === 'awaiting-approval')) {
    $.ui.toast('A run is already in progress')
    return
  }

  const now = await $.clock.now()
  const id = String(now)
  const r: Run = {
    id,
    target,
    tier: await tierOf($, target),
    wantsApproval,
    phase: 'planning',
    units: [],
    startedAt: now,
    endedAt: null,
    logPath: `${LOGS}/infra-run-${id}.log`,
    isSimulated: false,
  }
  live = r
  log = []
  await flush($)
  await update($, tabAtom, () => 'run')
  await update($, expandedAtom, () => null)
  await update($, bandHiddenAtom, () => false)

  void (async () => {
    const argv = [
      ...CLEAN_ENV,
      'mise', 'exec', '--',
      'terragrunt', 'run', '--all',
      '--non-interactive',
      '--working-dir', `${ROOT}/${target}`,
      '--parallelism', '4',
      '--', 'plan', '-lock=false',
    ]
    const child = $.process.spawn({ argv, cwd: ROOT })
    let buffer = ''
    for await (const { text } of child) {
      buffer += text
      const parts = buffer.split('\n')
      buffer = parts.pop() ?? ''
      for (const line of parts) onLine(r, line)
    }
    if (buffer) onLine(r, buffer)
    const result = await child.result

    const isFailed = result.code !== 0 || r.units.some(u => u.status === 'failed')
    for (const u of r.units) {
      if (u.status === 'running') u.status = u.errors.length > 0 ? 'failed' : 'done'
      else if (u.status === 'queued') u.status = isFailed ? 'skipped' : 'done'
    }
    const t = totals(r.units)
    const hasChanges = t.add + t.change + t.destroy > 0
    const end = await $.clock.now()

    if (isFailed) {
      r.phase = 'failed'
      r.endedAt = end
      $.ui.status(undefined)
      $.ui.toast(`Plan of ${r.target} failed`)
    } else if (r.wantsApproval && hasChanges) {
      r.phase = 'awaiting-approval'
      $.ui.status('infra: production apply waiting for approval')
      $.ui.toast(`Production apply of ${r.target} is waiting for your approval`)
    } else {
      r.phase = 'done'
      r.endedAt = end
      $.ui.status(undefined)
      $.ui.toast(`Plan of ${r.target} finished: ${counts(r.units)}`)
    }

    await $.fs.write(r.logPath, log.join('\n'))
    await flush($)
  })()
}

async function approve($: Engine) {
  const r = await hydrate($)
  if (!r || r.phase !== 'awaiting-approval') return
  r.phase = 'applying'
  r.isSimulated = true
  for (const u of r.units) if (u.add + u.change + u.destroy > 0) u.status = 'queued'
  await flush($)
  $.ui.status('infra: applying (simulated)')
  await $.ui.close({ id: APPROVE })
}

async function cancel($: Engine) {
  const r = await hydrate($)
  if (!r || r.phase !== 'awaiting-approval') return
  r.phase = 'cancelled'
  r.endedAt = await $.clock.now()
  await flush($)
  $.ui.status(undefined)
  await $.ui.close({ id: APPROVE })
}

async function simulateApplyStep($: Engine) {
  const r = live
  if (!r || r.phase !== 'applying') return
  const running = r.units.find(u => u.status === 'running')
  const queued = r.units.find(u => u.status === 'queued')
  if (running) running.status = 'done'
  else if (queued) queued.status = 'running'
  else {
    r.phase = 'done'
    r.endedAt = await $.clock.now()
    $.ui.status(undefined)
    $.ui.toast(`Simulated apply of ${r.target} finished. Nothing was changed.`)
  }
  isDirty = true
}

async function askClaude($: Engine) {
  const r = await read($, runAtom)
  if (!r) return
  const units = r.units
    .map(u => `- ${u.name === '.' ? r.target : u.name}: ${u.status}${u.status === 'done' ? ` (${unitCounts(u)})` : ''}${u.errors[0] ? ` — ${u.errors[0]}` : ''}`)
    .join('\n')
  await $.prompt.submit({
    text: `[infra sidebar] The plan of ${r.target} (${r.tier} tier) ended as "${r.phase}", ${counts(r.units)}.\nUnits:\n${units}\nFull log: ${r.logPath}\nRead the log, summarise what this would change, and flag anything risky or unexpected.`,
  })
}

// ── accounts ──────────────────────────────────────────────────────────────────

const hclValue = (text: string, key: string) => text.match(new RegExp(`${key}\\s*=\\s*"([^"]+)"`))?.[1] ?? ''

async function checkAccounts($: Engine) {
  const names = await visibleDirs($, 'aws')
  const found: Account[] = []
  for (const name of names) {
    if (!(await $.fs.exists(`${ROOT}/aws/${name}/account.hcl`))) continue
    const text = await $.fs.read(`${ROOT}/aws/${name}/account.hcl`)
    found.push({ name, id: hclValue(text, 'account_id'), profile: hclValue(text, 'aws_profile'), status: 'checking', detail: '' })
  }
  await update($, accountsAtom, () => found)

  const checked = await Promise.all(
    found.map(async (a): Promise<Account> => {
      if (!a.profile) return { ...a, status: 'error', detail: 'account.hcl has no aws_profile' }
      const res = await $.process.run(
        [...CLEAN_ENV, 'aws', 'sts', 'get-caller-identity', '--profile', a.profile, '--output', 'json'],
        { cwd: ROOT, timeoutMs: 20000 },
      )
      if (res.exitCode === 0) {
        const actual = (JSON.parse(res.stdout) as { Account?: string }).Account ?? ''
        return actual === a.id ? { ...a, status: 'ok' } : { ...a, status: 'wrong-account', detail: `credentials are for ${actual}` }
      }
      const detail = res.stderr.split('\n').map(l => l.trim()).find(l => l.length > 0) ?? `exit ${res.exitCode}`
      return { ...a, status: /expired|token|sso session|login/i.test(detail) ? 'expired' : 'error', detail }
    }),
  )
  await update($, accountsAtom, () => checked)
}

// ── registration ──────────────────────────────────────────────────────────────

export const register: Register = on => {
  on('session.start', async ($, e, next) => {
    await $.command.register({ name: 'infra', description: 'Open the infra sidebar' })
    $.clock.every(500, () => {
      if (isDirty) void flush($)
    })
    $.clock.every(900, () => void simulateApplyStep($))
    void go($, await read($, pathAtom))
    void checkAccounts($)

    return next(e)
  })

  on('command.run', { command: 'infra' }, async $ => {
    await $.ui.open({ id: PANE, title: 'Infra' })

    return { text: 'Infra sidebar opened.' }
  })

  on('ui.render', { component: 'AbovePrompt' }, async ($, e, next) => {
    if (e.props.hasSurvey) return next(e)

    const { Box, Button, Text } = $.ui.resolve(e)
    const columns = e.viewport?.columns ?? 80
    const r = await read($, runAtom)
    const isHidden = await read($, bandHiddenAtom)
    const openPane = () => void $.ui.open({ id: PANE, title: 'Infra' })
    const view = <Button key="view" label="view" hotkey="v" onPress={openPane} />

    if (!r || isHidden) {
      const expired = (await read($, accountsAtom)).filter(a => a.status === 'expired')
      if (expired.length === 0) return next(e)
      return (
        <Box flexDirection="row" gap={1} flexWrap="wrap">
          <Text color="yellow">⚠ SSO expired: {expired.map(a => a.name).join(', ')}</Text>
          <Button
            key="accounts"
            label="accounts"
            hotkey="a"
            onPress={async () => {
              await update($, tabAtom, () => 'accounts')
              openPane()
            }}
          />
        </Box>
      )
    }

    const target = shortTarget(r.target, columns)
    const now = await $.clock.now()

    if (r.phase === 'awaiting-approval') {
      return (
        <Box flexDirection="row" gap={1} flexWrap="wrap">
          <Text color="yellow" bold>
            ⚠ production apply waiting for you
          </Text>
          <Text>
            {target} {counts(r.units)}
          </Text>
          <Button
            key="review"
            label="review"
            hotkey="r"
            variant="primary"
            onPress={() => void $.ui.open({ id: APPROVE, title: 'Approve production apply', focus: true, closeOnEscape: true })}
          />
          {view}
        </Box>
      )
    }

    const finished = r.units.filter(u => u.status === 'done' || u.status === 'failed').length
    const verb = r.phase === 'applying' ? 'apply (simulated)' : 'plan'
    const mark = isLive(r) ? '▶' : r.phase === 'done' ? '✓' : '✗'
    const color = isLive(r) ? 'cyan' : r.phase === 'done' ? 'green' : 'red'
    const progress = isLive(r)
      ? `${finished}/${r.units.length || '?'}`
      : r.phase === 'done'
        ? `${r.units.length} units · ${Math.round(((r.endedAt ?? now) - r.startedAt) / 1000)}s`
        : r.phase

    return (
      <Box flexDirection="row" gap={1} flexWrap="wrap">
        <Text color={color}>
          {mark} {verb} {target}
        </Text>
        <Text dimColor>
          · {progress} · {counts(r.units)}
        </Text>
        {view}
        {r.phase === 'failed' && <Button key="ask" label="ask claude" hotkey="k" onPress={() => void askClaude($)} />}
        {!isLive(r) && <Button key="hide" label="hide" hotkey="h" onPress={() => void update($, bandHiddenAtom, () => true)} />}
      </Box>
    )
  })

  on('ui.render', { component: 'Pane', requestId: PANE }, async ($, e) => {
    const { Box, Button, Text } = $.ui.resolve(e)
    const columns = e.viewport?.columns ?? 60
    const room = Math.max(5, (e.viewport?.rows ?? 30) - 12)
    const tab = await read($, tabAtom)
    const tabs: Tab[] = ['run', 'targets', 'accounts']

    const header = (
      <Box flexDirection="row" gap={1}>
        {tabs.map((t, i) => (
          <Button
            key={`tab:${t}`}
            label={t}
            hotkey={String(i + 1)}
            variant={t === tab ? 'primary' : 'secondary'}
            onPress={() => void update($, tabAtom, () => t)}
          />
        ))}
      </Box>
    )

    if (tab === 'run') {
      const r = await read($, runAtom)
      const expanded = await read($, expandedAtom)
      const now = await $.clock.now()
      if (!r) {
        return (
          <Box flexDirection="column">
            {header}
            <Text dimColor>No runs yet. Pick something under targets.</Text>
          </Box>
        )
      }

      const seconds = Math.round(((r.endedAt ?? now) - r.startedAt) / 1000)
      const phaseColor = isLive(r) ? 'cyan' : r.phase === 'done' ? 'green' : r.phase === 'awaiting-approval' ? 'yellow' : 'red'
      const shown = r.units.slice(0, room)

      return (
        <Box flexDirection="column">
          {header}
          <Box flexDirection="column" marginTop={1}>
            <Text bold wrap="truncate-start">
              plan {r.target.replace(/^aws\//, '')}
            </Text>
            <Text color={phaseColor}>
              {r.phase}
              {r.isSimulated ? ' (simulated apply)' : ''} · {seconds}s · {counts(r.units)}
            </Text>
          </Box>
          <Box flexDirection="column" marginTop={1}>
            {shown.map(u => {
              const icon = u.status === 'done' ? '✓' : u.status === 'running' ? '▶' : u.status === 'failed' ? '✗' : '·'
              const color = u.status === 'done' ? 'green' : u.status === 'running' ? 'cyan' : u.status === 'failed' ? 'red' : 'gray'
              const isOpen = expanded === u.name
              const hasDetail = u.changes.length > 0 || u.errors.length > 0
              return (
                <Box key={`unit:${u.name}`} flexDirection="column">
                  <Box flexDirection="row" gap={1}>
                    <Text color={color}>{icon}</Text>
                    {hasDetail ? (
                      <Button
                        key={`unit-btn:${u.name}`}
                        plain
                        label={`${isOpen ? '▾' : '▸'} ${unitName(r, u, columns)}`}
                        onPress={() => void update($, expandedAtom, x => (x === u.name ? null : u.name))}
                      />
                    ) : (
                      <Text dimColor={u.status === 'queued'}>{unitName(r, u, columns)}</Text>
                    )}
                    <Text dimColor>{u.status === 'done' ? unitCounts(u) : u.status === 'failed' ? '' : u.status}</Text>
                  </Box>
                  {isOpen &&
                    u.changes.slice(0, 15).map((c, i) => (
                      <Text key={`c:${u.name}:${i}`} dimColor wrap="truncate-start">
                        {'   '}
                        {c}
                      </Text>
                    ))}
                  {isOpen && u.changes.length > 15 && <Text dimColor>{`   … ${u.changes.length - 15} more`}</Text>}
                  {(isOpen || u.status === 'failed') &&
                    u.errors.slice(0, isOpen ? 6 : 1).map((err, i) => (
                      <Text key={`e:${u.name}:${i}`} color="red" wrap={isOpen ? 'wrap' : 'truncate-end'}>
                        {'   '}
                        {err}
                      </Text>
                    ))}
                </Box>
              )
            })}
            {r.units.length > shown.length && <Text dimColor>… {r.units.length - shown.length} more units</Text>}
          </Box>
          <Box flexDirection="row" gap={1} marginTop={1} flexWrap="wrap">
            {r.phase === 'awaiting-approval' && (
              <Button key="approve" label="Approve" hotkey="a" variant="primary" onPress={() => void approve($)} />
            )}
            {r.phase === 'awaiting-approval' && <Button key="cancel" label="Cancel" hotkey="c" onPress={() => void cancel($)} />}
            {!isLive(r) && r.phase !== 'awaiting-approval' && (
              <Button key="ask" label="ask claude" hotkey="k" onPress={() => void askClaude($)} />
            )}
          </Box>
          {r.phase === 'awaiting-approval' && <Text dimColor>Only a person can approve a production apply.</Text>}
        </Box>
      )
    }

    if (tab === 'targets') {
      const path = await read($, pathAtom)
      const entries = await read($, entriesAtom)
      const page = await read($, pageAtom)
      const tier = await tierOf($, path)
      const isUnit = await $.fs.exists(`${ROOT}/${path}/terragrunt.hcl`)
      const shown = entries.slice(page * room, (page + 1) * room)
      const pages = Math.max(1, Math.ceil(entries.length / room))

      return (
        <Box flexDirection="column">
          {header}
          <Box flexDirection="row" gap={1} marginTop={1}>
            <Text color={tierColor(tier)}>●</Text>
            <Text bold wrap="truncate-start">
              {path}
            </Text>
          </Box>
          <Text dimColor>
            {tier} tier · {isUnit ? 'unit' : `${entries.length} entries`}
            {pages > 1 ? ` · page ${page + 1}/${pages}` : ''}
          </Text>
          <Box flexDirection="row" gap={1} marginTop={1} flexWrap="wrap">
            {path !== 'aws' && <Button key="up" label="up" hotkey="u" onPress={() => void go($, parent(path))} />}
            <Button key="plan" label="plan" hotkey="p" variant="primary" onPress={() => void startPlan($, path, false)} />
            {tier === 'production' && (
              <Button key="apply" label="apply (simulated)" hotkey="s" onPress={() => void startPlan($, path, true)} />
            )}
            {page > 0 && <Button key="prev" label="prev" hotkey="b" onPress={() => void update($, pageAtom, p => p - 1)} />}
            {page + 1 < pages && <Button key="next" label="next" hotkey="n" onPress={() => void update($, pageAtom, p => p + 1)} />}
          </Box>
          <Box flexDirection="column" marginTop={1}>
            {shown.map(en => (
              <Box key={`entry:${en.name}`} flexDirection="row" gap={1}>
                <Text color={tierColor(en.tier)}>{en.isUnit ? '•' : '▸'}</Text>
                <Button key={`nav:${en.name}`} plain label={en.isUnit ? en.name : `${en.name}/`} onPress={() => void go($, `${path}/${en.name}`)} />
              </Box>
            ))}
          </Box>
        </Box>
      )
    }

    const accounts = await read($, accountsAtom)
    return (
      <Box flexDirection="column">
        {header}
        <Box flexDirection="column" marginTop={1}>
          {accounts.length === 0 && <Text dimColor>Checking accounts…</Text>}
          {accounts.map(a => {
            const icon = a.status === 'ok' ? '✓' : a.status === 'checking' ? '…' : '✗'
            const color = a.status === 'ok' ? 'green' : a.status === 'checking' ? 'gray' : a.status === 'expired' ? 'yellow' : 'red'
            return (
              <Box key={`acct:${a.name}`} flexDirection="column">
                <Box flexDirection="row" gap={1}>
                  <Text color={color}>{icon}</Text>
                  <Text>{a.name}</Text>
                  {columns >= 50 && <Text dimColor>{a.id}</Text>}
                </Box>
                {a.status === 'expired' && (
                  <Text dimColor wrap="wrap">
                    {'   '}aws sso login --profile {a.profile}
                  </Text>
                )}
                {(a.status === 'error' || a.status === 'wrong-account') && (
                  <Text color="red" wrap="truncate-end">
                    {'   '}
                    {a.detail}
                  </Text>
                )}
              </Box>
            )
          })}
        </Box>
        <Box flexDirection="row" marginTop={1}>
          <Button key="refresh" label="refresh" hotkey="f" onPress={() => void checkAccounts($)} />
        </Box>
      </Box>
    )
  })

  on('ui.render', { component: 'Pane', requestId: APPROVE }, async ($, e) => {
    const { Box, Button, Text } = $.ui.resolve(e)
    const r = await read($, runAtom)
    if (!r || r.phase !== 'awaiting-approval') return <Text dimColor>Nothing is waiting for approval.</Text>

    const changing = r.units.filter(u => u.add + u.change + u.destroy > 0)
    return (
      <Box flexDirection="column">
        <Text bold wrap="truncate-start">
          {r.target}
        </Text>
        <Text>
          {counts(r.units)} across {changing.length} of {r.units.length} units
        </Text>
        {changing.slice(0, 8).map(u => (
          <Box key={`ap:${u.name}`} flexDirection="column">
            <Text wrap="truncate-start">
              {u.name === '.' ? r.target.split('/').pop() : u.name} {unitCounts(u)}
            </Text>
            {u.changes.slice(0, 4).map((c, i) => (
              <Text key={`ap:${u.name}:${i}`} dimColor wrap="truncate-start">
                {'   '}
                {c}
              </Text>
            ))}
          </Box>
        ))}
        <Text dimColor>Only a person can approve a production apply. This spike simulates the apply.</Text>
        <Box flexDirection="row" gap={1} marginTop={1}>
          <Button key="approve" label="Approve" hotkey="a" variant="primary" onPress={() => void approve($)} />
          <Button key="cancel" label="Cancel" hotkey="c" role="dismiss" onPress={() => void cancel($)} />
        </Box>
      </Box>
    )
  })
}
