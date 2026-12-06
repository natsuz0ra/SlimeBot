export interface MacCLIStatus {
  supported: boolean
  status: 'installed' | 'not_installed' | 'stale' | 'conflict' | 'relocate_required'
  binaryPath: string
  linkPath: string
  resolvedTarget: string
  inPath: boolean
  profileUpdated: boolean
  profilePath: string
  needsShellReload: boolean
  conflictPath: string
}

export interface DesktopCLI {
  status: () => Promise<MacCLIStatus>
  install: () => Promise<MacCLIStatus>
  uninstall: () => Promise<MacCLIStatus>
}
