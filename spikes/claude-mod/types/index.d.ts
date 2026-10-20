export type Tier = 'open' | 'staging' | 'production'

export type Tab = 'run' | 'targets' | 'accounts'

export type UnitStatus = 'queued' | 'running' | 'done' | 'failed' | 'skipped'

export type Unit = {
  name: string
  status: UnitStatus
  add: number
  change: number
  destroy: number
  changes: string[]
  errors: string[]
}

export type Phase = 'planning' | 'awaiting-approval' | 'applying' | 'done' | 'failed' | 'cancelled'

export type Run = {
  id: string
  target: string
  tier: Tier
  wantsApproval: boolean
  phase: Phase
  units: Unit[]
  startedAt: number
  endedAt: number | null
  logPath: string
  isSimulated: boolean
}

export type Entry = { name: string; isUnit: boolean; tier: Tier }

export type AccountStatus = 'checking' | 'ok' | 'expired' | 'wrong-account' | 'error'

export type Account = { name: string; id: string; profile: string; status: AccountStatus; detail: string }

declare module 'claude-code' {
  interface PluginState {
    'infra-demo': {
      run: Run | null
      tab: Tab
      path: string
      entries: Entry[]
      page: number
      expanded: string | null
      accounts: Account[]
      isBandHidden: boolean
    }
  }
}
