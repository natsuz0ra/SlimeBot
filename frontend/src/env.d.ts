/// <reference types="vite/client" />

declare const __APP_VERSION__: string

type DesktopCloseBehavior = 'ask' | 'tray' | 'quit'

type DesktopFocusSession = { sessionId: string; kind: 'approval' | 'completion' }
type DesktopNotification = { title?: string; body?: string; sessionId?: string; kind?: DesktopFocusSession['kind'] }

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
    notify?: (payload: string | DesktopNotification) => Promise<boolean>
    onFocusSession?: (callback: (target: DesktopFocusSession) => void) => () => void
    writeClipboard?: (text: string) => Promise<void>
    paste?: () => Promise<void>
    browser?: import('@/types/desktopBrowser').DesktopBrowser
    speech?: import('@/types/desktopSpeech').DesktopSpeech
    getPanelWidth?: (key: string) => Promise<number | null>
    setPanelWidth?: (key: string, width: number | null) => Promise<void>
    getCollapsedSidebarGroups?: () => Promise<string[]>
    setCollapsedSidebarGroups?: (groups: string[]) => Promise<void>
    getCloseBehavior?: () => Promise<DesktopCloseBehavior>
    setCloseBehavior?: (behavior: DesktopCloseBehavior) => Promise<DesktopCloseBehavior>
    respondClose?: (payload: { action: 'tray' | 'quit'; remember: boolean }) => Promise<void>
    onCloseRequested?: (callback: () => void) => () => void
    onAppClosing?: (callback: () => void) => () => void
    onAppClosingCancelled?: (callback: (error: string) => void) => () => void
  }
}
