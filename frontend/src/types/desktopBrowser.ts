export type BrowserAction = 'navigate' | 'back' | 'forward' | 'reload' | 'stop'

export interface BrowserState {
  url: string
  loading: boolean
  error: '' | 'invalidAddress' | 'blockedAddress' | 'loadFailed'
  canGoBack: boolean
  canGoForward: boolean
}

export interface BrowserBounds {
  x: number
  y: number
  width: number
  height: number
}

export interface DesktopBrowser {
  state: (id: string) => Promise<BrowserState>
  setBounds: (id: string, bounds: BrowserBounds | null) => Promise<void>
  action: (id: string, action: BrowserAction, value?: string) => Promise<void>
  close: (id: string) => Promise<void>
  adoptDraft: (id: string) => Promise<void>
  onReveal: (callback: (id: string, size: 'standard' | 'wide') => void) => () => void
  onState: (callback: (id: string, state: BrowserState) => void) => () => void
}
