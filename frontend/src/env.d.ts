/// <reference types="vite/client" />

declare const __APP_VERSION__: string

type DesktopCloseBehavior = 'ask' | 'tray' | 'quit'

interface Window {
  slimebotDesktop?: {
    platform: string
    setTitleBarTheme: (theme: 'dark' | 'light') => Promise<void>
    openPath: (directory: string) => Promise<void>
    getPathForFile: (file: File) => string
    isEditorAvailable: () => Promise<boolean>
    openInEditor: (directory: string) => Promise<void>
    openFileInEditor: (filePath: string, line?: number) => Promise<void>
    openFile?: (filePath: string) => Promise<void>
    revealFile: (filePath: string) => Promise<void>
    updateCheck: (force?: boolean) => Promise<import('@/types/update').UpdateCheckResult>
    updateJob: () => Promise<import('@/types/update').UpdateJobStatus>
    updateApply: (installTarget?: string) => Promise<import('@/types/update').UpdateJobStatus>
    cli?: import('@/types/desktopCLI').DesktopCLI
    chooseWorkingDirectory: (currentPath?: string) => Promise<string>
    openWorkspacePermissionSettings?: () => Promise<void>
    notify?: (body: string) => Promise<boolean>
    writeClipboard?: (text: string) => Promise<void>
    paste?: () => Promise<void>
    browser?: import('@/types/desktopBrowser').DesktopBrowser
    speech?: import('@/types/desktopSpeech').DesktopSpeech
    getCloseBehavior?: () => Promise<DesktopCloseBehavior>
    setCloseBehavior?: (behavior: DesktopCloseBehavior) => Promise<DesktopCloseBehavior>
    respondClose?: (payload: { action: 'tray' | 'quit'; remember: boolean }) => Promise<void>
    onCloseRequested?: (callback: () => void) => () => void
    onAppClosing?: (callback: () => void) => () => void
    onAppClosingCancelled?: (callback: (error: string) => void) => () => void
  }
}
