export interface ComputerUseConfig {
  noOverlay: boolean
  telemetry: boolean
}

export interface ComputerInstallState {
  active: boolean
  operation?: 'install' | 'update'
  version?: string
  stage: 'idle' | 'resolving' | 'downloading' | 'verifying' | 'extracting' | 'validating' | 'activating' | 'complete' | 'failed' | 'canceled'
  downloadedBytes: number
  totalBytes: number
  error?: string
  permissionSetupError?: string
}

export interface ComputerUseStatus {
  config: ComputerUseConfig
  installed: boolean
  managedInstalled: boolean
  source?: 'env_override' | 'managed' | 'system_path'
  version?: string
  executable?: string
  running: boolean
  install: ComputerInstallState
  update?: { version: string; available: boolean; releaseURL?: string; error?: string }
}

export interface ComputerDoctorCheck {
  name: string
  status: 'pass' | 'warn' | 'fail' | 'skip'
  detail?: string
  hint?: string
}

export interface ComputerDoctorReport {
  ok: boolean
  version?: string
  toolCount: number
  checks: ComputerDoctorCheck[]
}
