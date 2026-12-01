/// <reference types="vite/client" />

declare const __APP_VERSION__: string

interface Window {
  slimebotDesktop?: {
    platform: string
    setTitleBarTheme: (theme: 'dark' | 'light') => Promise<void>
    openPath: (directory: string) => Promise<void>
    openInEditor: (directory: string) => Promise<void>
    updateCheck: () => Promise<import('@/types/update').UpdateCheckResult>
    updateJob: () => Promise<import('@/types/update').UpdateJobStatus>
    updateApply: () => Promise<import('@/types/update').UpdateJobStatus>
    chooseWorkingDirectory: (currentPath?: string) => Promise<string>
    notify?: (body: string) => Promise<boolean>
  }
}
