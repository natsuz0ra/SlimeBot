import { formatVoiceShortcut } from './voiceInput'

export { detectMacPlatform } from './platform'

export interface ShortcutEventLike {
  key: string
  code?: string
  metaKey?: boolean
  ctrlKey?: boolean
  altKey?: boolean
  shiftKey?: boolean
  isComposing?: boolean
  keyCode?: number
}

export interface ShortcutContext {
  isMac: boolean
  isDesktop: boolean
  hasModalOpen: boolean
  searchVisible: boolean
  hasChatSession?: boolean
  sessionSearchVisible?: boolean
  settingsVisible: boolean
  shortcutsHelpVisible: boolean
  hasPopoverOrMenuOpen: boolean
  editingMessage: boolean
  pendingPlanConfirmation: boolean
  isTasksWorkspace: boolean
  isStreaming: boolean
  stopDisabled: boolean
  isMessagePlatformSession: boolean
  inComposerTextarea: boolean
  inEditableElement: boolean
  inTerminal?: boolean
}

export type ShortcutAction =
  | 'open-search'
  | 'toggle-search'
  | 'find-in-session'
  | 'close-session-search'
  | 'new-session'
  | 'toggle-sidebar'
  | 'toggle-terminal'
  | 'toggle-settings'
  | 'toggle-plan-mode'
  | 'stop-stream'
  | 'toggle-shortcuts-help'
  | null

export type CustomizableShortcutAction =
  | 'toggle-terminal'
  | 'find-in-session'
  | 'toggle-search'
  | 'new-session'
  | 'toggle-sidebar'
  | 'toggle-settings'
  | 'toggle-plan-mode'
  | 'stop-stream'
  | 'toggle-shortcuts-help'

export type ShortcutCategory = 'navigation' | 'chat'

export type KeyboardShortcutOverrides = Partial<Record<CustomizableShortcutAction, string>>

export interface ShortcutDefinition {
  action: CustomizableShortcutAction
  category: ShortcutCategory
  labelKey: string
  descriptionKey: string
  defaultChord: string
  webDefaultChord?: string
  allowSingleKey?: boolean
}

export const CUSTOMIZABLE_SHORTCUTS: ShortcutDefinition[] = [
  {
    action: 'toggle-search',
    category: 'navigation',
    labelKey: 'shortcutSearch',
    descriptionKey: 'shortcutDescSearch',
    defaultChord: 'mod+k',
  },
  {
    action: 'find-in-session',
    category: 'navigation',
    labelKey: 'sessionFind',
    descriptionKey: 'shortcutDescFindInSession',
    defaultChord: 'mod+f',
  },
  {
    action: 'new-session',
    category: 'navigation',
    labelKey: 'shortcutNewChat',
    descriptionKey: 'shortcutDescNewChat',
    defaultChord: 'mod+n',
    webDefaultChord: 'mod+shift+o',
  },
  {
    action: 'toggle-sidebar',
    category: 'navigation',
    labelKey: 'shortcutToggleSidebar',
    descriptionKey: 'shortcutDescToggleSidebar',
    defaultChord: 'mod+b',
  },
  {
    action: 'toggle-terminal',
    category: 'navigation',
    labelKey: 'terminalTitle',
    descriptionKey: 'shortcutDescTerminal',
    defaultChord: 'mod+backquote',
  },
  {
    action: 'toggle-settings',
    category: 'navigation',
    labelKey: 'shortcutOpenSettings',
    descriptionKey: 'shortcutDescSettings',
    defaultChord: 'mod+,',
  },
  {
    action: 'toggle-plan-mode',
    category: 'chat',
    labelKey: 'shortcutTogglePlanMode',
    descriptionKey: 'shortcutDescPlanMode',
    defaultChord: 'shift+tab',
    allowSingleKey: true,
  },
  {
    action: 'stop-stream',
    category: 'chat',
    labelKey: 'shortcutStopStream',
    descriptionKey: 'shortcutDescStopStream',
    defaultChord: 'escape',
    allowSingleKey: true,
  },
  {
    action: 'toggle-shortcuts-help',
    category: 'chat',
    labelKey: 'shortcutHelp',
    descriptionKey: 'shortcutDescHelp',
    defaultChord: 'mod+/',
  },
]

const PUNCTUATION_BY_CODE: Record<string, string> = {
  Backquote: 'backquote',
  Comma: ',',
  Period: '.',
  Slash: '/',
  Semicolon: ';',
  Quote: "'",
  BracketLeft: '[',
  BracketRight: ']',
  Backslash: '\\',
  Minus: '-',
  Equal: '=',
}

const CODE_BY_KEY: Record<string, string> = {
  backquote: 'Backquote',
  '`': 'Backquote',
  ',': 'Comma',
  '.': 'Period',
  '/': 'Slash',
  ';': 'Semicolon',
  "'": 'Quote',
  '[': 'BracketLeft',
  ']': 'BracketRight',
  '\\': 'Backslash',
  '-': 'Minus',
  '=': 'Equal',
}

const MODIFIER_KEYS = new Set(['control', 'meta', 'alt', 'shift', 'os'])

export function normalizeShortcutChord(chord: string): string {
  const parts = chord
    .toLowerCase()
    .split('+')
    .map(part => part.trim())
    .filter(Boolean)
  if (parts.length === 0) return ''
  let mod = false
  let ctrl = false
  let alt = false
  let shift = false
  let mainKey = ''
  for (const part of parts) {
    if (part === 'mod' || part === 'cmd' || part === 'meta') mod = true
    else if (part === 'ctrl' || part === 'control') ctrl = true
    else if (part === 'alt' || part === 'option') alt = true
    else if (part === 'shift') shift = true
    else if (part === '`' || part === 'backquote') mainKey = 'backquote'
    else if (part === 'esc' || part === 'escape') mainKey = 'escape'
    else if (part === ' ') mainKey = 'space'
    else mainKey = part
  }
  if (!mainKey) return ''
  const ordered: string[] = []
  if (mod) ordered.push('mod')
  if (ctrl) ordered.push('ctrl')
  if (alt) ordered.push('alt')
  if (shift) ordered.push('shift')
  ordered.push(mainKey)
  return ordered.join('+')
}

export function defaultShortcutForAction(action: CustomizableShortcutAction, isDesktop: boolean): string {
  const def = CUSTOMIZABLE_SHORTCUTS.find(item => item.action === action)
  if (!def) return ''
  if (!isDesktop && def.webDefaultChord) return def.webDefaultChord
  return def.defaultChord
}

export function effectiveShortcutForAction(
  action: CustomizableShortcutAction,
  isDesktop: boolean,
  overrides?: KeyboardShortcutOverrides,
): string {
  if (overrides && Object.prototype.hasOwnProperty.call(overrides, action)) {
    const value = overrides[action]
    if (value === '') return ''
    if (typeof value === 'string') return normalizeShortcutChord(value)
  }
  return defaultShortcutForAction(action, isDesktop)
}

export function isShortcutCustomized(
  action: CustomizableShortcutAction,
  isDesktop: boolean,
  overrides?: KeyboardShortcutOverrides,
): boolean {
  if (!overrides || !Object.prototype.hasOwnProperty.call(overrides, action)) return false
  return effectiveShortcutForAction(action, isDesktop, overrides) !== defaultShortcutForAction(action, isDesktop)
}

export function shortcutFromKeyboardEvent(event: ShortcutEventLike, isMac: boolean): string | null {
  if (event.isComposing || event.keyCode === 229) return null
  const rawKey = (event.key || '').toLowerCase()
  if (!rawKey || MODIFIER_KEYS.has(rawKey)) return null

  const primaryMod = isMac ? Boolean(event.metaKey) : Boolean(event.ctrlKey)
  const secondaryCtrl = isMac ? Boolean(event.ctrlKey) : false
  const alt = Boolean(event.altKey)
  const shift = Boolean(event.shiftKey)

  let mainKey = ''
  if (event.code && PUNCTUATION_BY_CODE[event.code]) {
    mainKey = PUNCTUATION_BY_CODE[event.code]!
  } else if (event.code && /^Key([A-Z])$/.test(event.code)) {
    mainKey = event.code.slice(3).toLowerCase()
  } else if (event.code && /^Digit([0-9])$/.test(event.code)) {
    mainKey = event.code.slice(5)
  } else if (rawKey === ' ') {
    mainKey = 'space'
  } else if (rawKey === 'esc') {
    mainKey = 'escape'
  } else if (rawKey.length === 1 || ['tab', 'escape', 'enter', 'backspace', 'delete', 'arrowup', 'arrowdown', 'arrowleft', 'arrowright'].includes(rawKey) || /^f([1-9]|1[0-2])$/.test(rawKey)) {
    mainKey = rawKey
  }

  if (!mainKey) return null

  // Require at least one modifier unless it's Escape, Tab+Shift, or an F-key.
  const hasAnyModifier = primaryMod || secondaryCtrl || alt || shift
  const isFunctionKey = /^f([1-9]|1[0-2])$/.test(mainKey)
  if (!hasAnyModifier && mainKey !== 'escape' && !isFunctionKey) return null
  if (shift && !primaryMod && !secondaryCtrl && !alt && mainKey !== 'tab' && !isFunctionKey) return null

  const parts: string[] = []
  if (primaryMod) parts.push('mod')
  if (secondaryCtrl) parts.push('ctrl')
  if (alt) parts.push('alt')
  if (shift) parts.push('shift')
  parts.push(mainKey)
  return parts.join('+')
}

export function matchesShortcutChord(chord: string, event: ShortcutEventLike, isMac: boolean): boolean {
  const normalized = normalizeShortcutChord(chord)
  if (!normalized) return false
  const parts = normalized.split('+')
  const mainKey = parts[parts.length - 1]!
  const wantMod = parts.includes('mod')
  const wantCtrl = parts.includes('ctrl')
  const wantAlt = parts.includes('alt')
  const wantShift = parts.includes('shift')

  const hasMeta = Boolean(event.metaKey)
  const hasCtrl = Boolean(event.ctrlKey)
  const hasAlt = Boolean(event.altKey)
  const hasShift = Boolean(event.shiftKey)

  if (isMac) {
    if (hasMeta !== wantMod) return false
    if (hasCtrl !== wantCtrl) return false
  } else {
    if (hasCtrl !== (wantMod || wantCtrl)) return false
    if (hasMeta) return false
  }
  if (hasAlt !== wantAlt || hasShift !== wantShift) return false

  const expectedCode = CODE_BY_KEY[mainKey]
  if (expectedCode && event.code) {
    if (event.code === expectedCode) return true
  }
  const eventKey = (event.key || '').toLowerCase()
  if (mainKey === 'backquote') return event.code === 'Backquote' || eventKey === '`'
  if (mainKey === 'space') return eventKey === ' ' || event.code === 'Space'
  if (mainKey === 'escape') return eventKey === 'escape' || eventKey === 'esc'
  if (eventKey === mainKey) return true
  if (mainKey.length === 1 && /^[a-z]$/.test(mainKey) && event.code === `Key${mainKey.toUpperCase()}`) return true
  if (mainKey.length === 1 && /^[0-9]$/.test(mainKey) && event.code === `Digit${mainKey}`) return true
  return false
}

export function formatShortcutChordParts(chord: string, isMac: boolean): string[] {
  const normalized = normalizeShortcutChord(chord)
  if (!normalized) return []
  const parts = normalized.split('+')
  return parts.map((part) => {
    switch (part) {
      case 'mod': return isMac ? '⌘' : 'Ctrl'
      case 'ctrl': return isMac ? '⌃' : 'Ctrl'
      case 'alt': return isMac ? '⌥' : 'Alt'
      case 'shift': return isMac ? '⇧' : 'Shift'
      case 'backquote': return '`'
      case 'escape': return 'Esc'
      case 'tab': return 'Tab'
      case 'enter': return isMac ? '↩' : 'Enter'
      case 'space': return 'Space'
      case 'arrowup': return '↑'
      case 'arrowdown': return '↓'
      case 'arrowleft': return '←'
      case 'arrowright': return '→'
      default: return part.length === 1 ? part.toUpperCase() : part[0]!.toUpperCase() + part.slice(1)
    }
  })
}

export function formatShortcutChord(chord: string, isMac: boolean): string {
  const parts = formatShortcutChordParts(chord, isMac)
  if (parts.length === 0) return ''
  // On macOS, keep compact symbol chords like "⌘K" unless special key names like Shift+Tab / Esc are involved.
  if (isMac && parts.every(p => p.length === 1)) {
    return parts.join('')
  }
  return parts.join('+')
}

export function findShortcutConflict(
  overrides: KeyboardShortcutOverrides | undefined,
  action: CustomizableShortcutAction,
  candidateChord: string,
  isDesktop: boolean,
): CustomizableShortcutAction | null {
  const normalized = normalizeShortcutChord(candidateChord)
  if (!normalized) return null
  for (const def of CUSTOMIZABLE_SHORTCUTS) {
    if (def.action === action) continue
    if (effectiveShortcutForAction(def.action, isDesktop, overrides) === normalized) {
      return def.action
    }
  }
  return null
}

export function formatShortcutKeys(isMac: boolean, keys: { mac: string; other: string }): string {
  return isMac ? keys.mac : keys.other
}

export function searchShortcutKeys(isMac: boolean, overrides?: KeyboardShortcutOverrides, isDesktop = true): string {
  if (overrides && Object.prototype.hasOwnProperty.call(overrides, 'toggle-search')) {
    const custom = effectiveShortcutForAction('toggle-search', isDesktop, overrides)
    return custom ? formatShortcutChord(custom, isMac) : ''
  }
  return formatShortcutKeys(isMac, { mac: '⌘K / ⌘⇧F', other: 'Ctrl+K / Ctrl+Shift+F' })
}

export function formatActionShortcut(
  action: CustomizableShortcutAction,
  isMac: boolean,
  isDesktop: boolean,
  overrides?: KeyboardShortcutOverrides,
): string {
  if (action === 'toggle-search') {
    return searchShortcutKeys(isMac, overrides, isDesktop)
  }
  const chord = effectiveShortcutForAction(action, isDesktop, overrides)
  return chord ? formatShortcutChord(chord, isMac) : ''
}

export function formatTooltipWithShortcut(label: string, shortcut: string): string {
  return shortcut ? `${label} (${shortcut})` : label
}

export interface ShortcutHelpItem {
  action: Exclude<ShortcutAction, null> | 'voice-dictation'
  labelKey: string
  keys: string
}

export function getShortcutHelpItems(
  isMac: boolean,
  isDesktop: boolean,
  voiceShortcut?: string,
  overrides?: KeyboardShortcutOverrides,
): ShortcutHelpItem[] {
  const hasOverride = (action: CustomizableShortcutAction) =>
    Boolean(overrides && Object.prototype.hasOwnProperty.call(overrides, action))

  const labelFor = (action: CustomizableShortcutAction, defaultFormatted: string): string => {
    if (!hasOverride(action)) return defaultFormatted
    const chord = effectiveShortcutForAction(action, isDesktop, overrides)
    return chord ? formatShortcutChord(chord, isMac) : '—'
  }

  const newChatDefault = isDesktop
    ? formatShortcutKeys(isMac, { mac: '⌘N / ⌘⇧O', other: 'Ctrl+N / Ctrl+Shift+O' })
    : formatShortcutKeys(isMac, { mac: '⌘⇧O', other: 'Ctrl+Shift+O' })

  const items: ShortcutHelpItem[] = [
    { action: 'toggle-terminal', labelKey: 'terminalTitle', keys: labelFor('toggle-terminal', formatShortcutKeys(isMac, { mac: '⌘`', other: 'Ctrl+`' })) },
    { action: 'find-in-session', labelKey: 'sessionFind', keys: labelFor('find-in-session', formatShortcutKeys(isMac, { mac: '⌘F', other: 'Ctrl+F' })) },
    { action: 'toggle-search', labelKey: 'shortcutSearch', keys: labelFor('toggle-search', searchShortcutKeys(isMac)) },
    { action: 'new-session', labelKey: 'shortcutNewChat', keys: labelFor('new-session', newChatDefault) },
    { action: 'toggle-sidebar', labelKey: 'shortcutToggleSidebar', keys: labelFor('toggle-sidebar', formatShortcutKeys(isMac, { mac: '⌘B', other: 'Ctrl+B' })) },
    { action: 'toggle-settings', labelKey: 'shortcutOpenSettings', keys: labelFor('toggle-settings', formatShortcutKeys(isMac, { mac: '⌘,', other: 'Ctrl+,' })) },
    { action: 'toggle-plan-mode', labelKey: 'shortcutTogglePlanMode', keys: labelFor('toggle-plan-mode', 'Shift+Tab') },
    { action: 'stop-stream', labelKey: 'shortcutStopStream', keys: labelFor('stop-stream', 'Esc') },
    { action: 'toggle-shortcuts-help', labelKey: 'shortcutHelp', keys: labelFor('toggle-shortcuts-help', formatShortcutKeys(isMac, { mac: '⌘/', other: 'Ctrl+/' })) },
  ]
  if (voiceShortcut) items.push({ action: 'voice-dictation', labelKey: 'voiceStartRecording', keys: formatVoiceShortcut(voiceShortcut, isMac) })
  return items
}

export function resolveHomeShortcut(
  event: ShortcutEventLike,
  context: ShortcutContext,
  overrides?: KeyboardShortcutOverrides,
): ShortcutAction {
  if (event.isComposing || event.keyCode === 229) {
    return null
  }

  const key = (event.key || '').toLowerCase()
  const hasOverride = (action: CustomizableShortcutAction) =>
    Boolean(overrides && Object.prototype.hasOwnProperty.call(overrides, action))

  const matchesAction = (action: CustomizableShortcutAction): boolean => {
    const chord = effectiveShortcutForAction(action, context.isDesktop, overrides)
    if (!chord) return false
    if (matchesShortcutChord(chord, event, context.isMac)) return true
    // Preserve built-in secondary aliases when not explicitly overridden by user.
    if (!hasOverride(action)) {
      if (action === 'toggle-search' && matchesShortcutChord('mod+shift+f', event, context.isMac)) return true
      if (action === 'new-session' && context.isDesktop && matchesShortcutChord('mod+shift+o', event, context.isMac)) return true
    }
    return false
  }

  const terminalKey = matchesAction('toggle-terminal')
  if (context.inTerminal) return terminalKey && !context.hasModalOpen && !context.isTasksWorkspace ? 'toggle-terminal' : null

  const isSearchKey = matchesAction('toggle-search')
  const isFindKey = matchesAction('find-in-session')
  const isSettingsKey = matchesAction('toggle-settings')
  const isHelpKey = matchesAction('toggle-shortcuts-help')

  if (context.searchVisible) {
    if (isFindKey) return 'open-search'
    return isSearchKey ? 'toggle-search' : null
  }
  if (context.settingsVisible) {
    return isSettingsKey ? 'toggle-settings' : null
  }
  if (context.shortcutsHelpVisible) {
    return isHelpKey ? 'toggle-shortcuts-help' : null
  }
  if (context.hasModalOpen) {
    return null
  }
  if (terminalKey && !context.isTasksWorkspace) return 'toggle-terminal'

  if (isFindKey) return context.hasChatSession ? 'find-in-session' : 'open-search'
  if (key === 'escape' && context.sessionSearchVisible) return 'close-session-search'
  if (isSearchKey) return 'toggle-search'
  if (isSettingsKey) return 'toggle-settings'
  if (isHelpKey) return 'toggle-shortcuts-help'

  if (matchesAction('toggle-sidebar')) {
    return 'toggle-sidebar'
  }
  if (matchesAction('new-session')) {
    return 'new-session'
  }

  if (matchesAction('toggle-plan-mode')) {
    if (
      context.inComposerTextarea
      && !context.isTasksWorkspace
      && !context.isMessagePlatformSession
      && !context.hasPopoverOrMenuOpen
      && !context.pendingPlanConfirmation
    ) {
      return 'toggle-plan-mode'
    }
    return null
  }

  if (matchesAction('stop-stream')) {
    if (
      context.isStreaming
      && !context.stopDisabled
      && !context.isTasksWorkspace
      && !context.hasPopoverOrMenuOpen
      && !context.editingMessage
      && !context.pendingPlanConfirmation
    ) {
      return 'stop-stream'
    }
    return null
  }

  return null
}
