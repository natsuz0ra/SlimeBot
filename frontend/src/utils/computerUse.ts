import type { ComputerDoctorCheck, ComputerInstallState, ComputerUseStatus } from '../types/computerUse'

export function computerHeroState(status?: ComputerUseStatus, error = '') {
  if (status?.install.active) {
    return { tone: 'info', label: 'active', action: 'cancel' } as const
  }
  const action = status?.installed ? status.update?.available ? 'update' : 'refresh' : 'install'
  if (error || status?.install.stage === 'failed') return { tone: 'danger', label: 'failed', action } as const
  if (!status?.installed) return { tone: 'neutral', label: 'missing', action } as const
  if (status.update?.available) return { tone: 'info', label: 'available', action } as const
  return { tone: 'success', label: 'installed', action } as const
}

export function computerProgress(state: ComputerInstallState): number | undefined {
  if (state.stage === 'resolving') return undefined
  if (state.stage !== 'downloading') return 100
  if (state.totalBytes <= 0) return undefined
  return Math.min(100, Math.floor(state.downloadedBytes / state.totalBytes * 100))
}

export function computerDoctorSummary(checks: ComputerDoctorCheck[]) {
  const passed = checks.filter(({ status }) => status === 'pass').length
  const actionNeeded = checks.filter(({ status }) => status === 'warn' || status === 'fail').length
  return { passed, total: passed + actionNeeded, actionNeeded }
}

export function formatComputerBytes(value: number): string {
  if (value < 1024) return `${value} B`
  if (value < 1024 ** 2) return `${(value / 1024).toFixed(1)} KiB`
  return `${(value / 1024 ** 2).toFixed(1)} MiB`
}

export function computerElementLimit(value: number): number {
  return Number.isFinite(value) ? Math.min(500, Math.max(50, Math.trunc(value))) : 200
}
