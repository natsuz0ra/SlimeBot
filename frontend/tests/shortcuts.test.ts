import test from 'node:test'
import assert from 'node:assert/strict'

import {
  detectMacPlatform,
  findShortcutConflict,
  formatActionShortcut,
  formatShortcutChord,
  formatShortcutChordParts,
  formatTooltipWithShortcut,
  getShortcutHelpItems,
  resolveHomeShortcut,
  shortcutFromKeyboardEvent,
  type ShortcutContext,
} from '../src/utils/shortcuts'

function baseContext(overrides: Partial<ShortcutContext> = {}): ShortcutContext {
  return {
    isMac: false,
    isDesktop: false,
    hasModalOpen: false,
    searchVisible: false,
    settingsVisible: false,
    shortcutsHelpVisible: false,
    hasPopoverOrMenuOpen: false,
    editingMessage: false,
    pendingPlanConfirmation: false,
    isTasksWorkspace: false,
    isStreaming: false,
    stopDisabled: true,
    isMessagePlatformSession: false,
    inComposerTextarea: false,
    inEditableElement: false,
    ...overrides,
  }
}

test('terminal toggle uses the physical Backquote key while other shortcuts stay in the terminal', () => {
  const terminal = baseContext({ inTerminal: true, isStreaming: true, stopDisabled: false })
  assert.equal(resolveHomeShortcut({ key: '§', code: 'Backquote', ctrlKey: true }, terminal), 'toggle-terminal')
  assert.equal(resolveHomeShortcut({ key: '`', code: 'Backquote', metaKey: true }, { ...terminal, isMac: true }), 'toggle-terminal')
  for (const key of ['c', 'b', 'k', 'Escape']) {
    assert.equal(resolveHomeShortcut({ key, ctrlKey: key !== 'Escape' }, terminal), null)
  }
  assert.equal(resolveHomeShortcut({ key: '`', code: 'Backquote', ctrlKey: true }, { ...terminal, hasModalOpen: true }), null)
})

test('resolveHomeShortcut matches platform modifiers for search, sidebar, settings, help and new chat', () => {
  assert.equal(resolveHomeShortcut({ key: 'f', ctrlKey: true }, baseContext()), 'open-search')
  assert.equal(resolveHomeShortcut({ key: 'f', metaKey: true }, baseContext({ isMac: true })), 'open-search')
  assert.equal(resolveHomeShortcut({ key: 'f', ctrlKey: true }, baseContext({ hasModalOpen: true, searchVisible: true })), 'open-search')
  assert.equal(resolveHomeShortcut({ key: 'f', ctrlKey: true }, baseContext({ hasModalOpen: true, settingsVisible: true })), null)
  assert.equal(resolveHomeShortcut({ key: 'f', ctrlKey: true }, baseContext({ hasChatSession: true })), 'find-in-session')
  assert.equal(resolveHomeShortcut({ key: 'F', ctrlKey: true, shiftKey: true }, baseContext({ hasChatSession: true })), 'toggle-search')
  assert.equal(resolveHomeShortcut({ key: 'Escape' }, baseContext({ sessionSearchVisible: true, isStreaming: true, stopDisabled: false })), 'close-session-search')
  assert.equal(resolveHomeShortcut({ key: 'k', ctrlKey: true }, baseContext()), 'toggle-search')
  assert.equal(resolveHomeShortcut({ key: 'k', metaKey: true }, baseContext({ isMac: true })), 'toggle-search')
  assert.equal(resolveHomeShortcut({ key: 'k', metaKey: true }, baseContext({ isMac: false })), null)

  assert.equal(resolveHomeShortcut({ key: 'b', ctrlKey: true }, baseContext()), 'toggle-sidebar')
  assert.equal(resolveHomeShortcut({ key: ',', ctrlKey: true }, baseContext()), 'toggle-settings')
  assert.equal(resolveHomeShortcut({ key: '/', ctrlKey: true }, baseContext()), 'toggle-shortcuts-help')

  assert.equal(resolveHomeShortcut({ key: 'O', ctrlKey: true, shiftKey: true }, baseContext()), 'new-session')
  // Browser Web ignores Ctrl+N, Desktop enables it
  assert.equal(resolveHomeShortcut({ key: 'n', ctrlKey: true }, baseContext({ isDesktop: false })), null)
  assert.equal(resolveHomeShortcut({ key: 'n', ctrlKey: true }, baseContext({ isDesktop: true })), 'new-session')
})

test('resolveHomeShortcut ignores IME composition events', () => {
  assert.equal(resolveHomeShortcut({ key: 'k', ctrlKey: true, isComposing: true }, baseContext()), null)
  assert.equal(resolveHomeShortcut({ key: 'Escape', keyCode: 229 }, baseContext({ isStreaming: true, stopDisabled: false })), null)
})

test('resolveHomeShortcut enforces modal precedence', () => {
  assert.equal(resolveHomeShortcut({ key: 'k', ctrlKey: true }, baseContext({ hasModalOpen: true, searchVisible: true })), 'toggle-search')
  assert.equal(resolveHomeShortcut({ key: 'b', ctrlKey: true }, baseContext({ hasModalOpen: true, searchVisible: true })), null)

  assert.equal(resolveHomeShortcut({ key: ',', ctrlKey: true }, baseContext({ hasModalOpen: true, settingsVisible: true })), 'toggle-settings')
  assert.equal(resolveHomeShortcut({ key: 'k', ctrlKey: true }, baseContext({ hasModalOpen: true, settingsVisible: true })), null)

  assert.equal(resolveHomeShortcut({ key: '/', ctrlKey: true }, baseContext({ hasModalOpen: true, shortcutsHelpVisible: true })), 'toggle-shortcuts-help')
  assert.equal(resolveHomeShortcut({ key: 'Escape' }, baseContext({ hasModalOpen: true, isStreaming: true, stopDisabled: false })), null)
})

test('resolveHomeShortcut scopes Shift+Tab to composer and guards Esc stop-stream', () => {
  assert.equal(resolveHomeShortcut({ key: 'Tab', shiftKey: true }, baseContext({ inComposerTextarea: false })), null)
  assert.equal(resolveHomeShortcut({ key: 'Tab', shiftKey: true }, baseContext({ inComposerTextarea: true })), 'toggle-plan-mode')
  assert.equal(resolveHomeShortcut({ key: 'Tab', shiftKey: true }, baseContext({ inComposerTextarea: true, isTasksWorkspace: true })), null)

  assert.equal(resolveHomeShortcut({ key: 'Escape' }, baseContext({ isStreaming: true, stopDisabled: false })), 'stop-stream')
  assert.equal(resolveHomeShortcut({ key: 'Escape' }, baseContext({ isStreaming: true, stopDisabled: false, hasPopoverOrMenuOpen: true })), null)
  assert.equal(resolveHomeShortcut({ key: 'Escape' }, baseContext({ isStreaming: true, stopDisabled: false, editingMessage: true })), null)
  assert.equal(resolveHomeShortcut({ key: 'Escape' }, baseContext({ isStreaming: true, stopDisabled: false, pendingPlanConfirmation: true })), null)
})

test('getShortcutHelpItems adapts labels to macOS and Desktop', () => {
  const macDesktop = getShortcutHelpItems(true, true)
  assert.equal(macDesktop.find((item) => item.action === 'toggle-search')?.keys, '⌘K / ⌘⇧F')
  assert.equal(macDesktop.find((item) => item.action === 'new-session')?.keys, '⌘N / ⌘⇧O')

  const winWeb = getShortcutHelpItems(false, false)
  assert.equal(winWeb.find((item) => item.action === 'toggle-search')?.keys, 'Ctrl+K / Ctrl+Shift+F')
  assert.equal(winWeb.find((item) => item.action === 'new-session')?.keys, 'Ctrl+Shift+O')
})

test('prefers the Electron platform and includes only configured dictation shortcuts in help', (t) => {
  const desktop = { platform: 'darwin' }
  const original = Object.getOwnPropertyDescriptor(globalThis, 'slimebotDesktop')
  Object.defineProperty(globalThis, 'slimebotDesktop', { configurable: true, value: desktop })
  t.after(() => {
    if (original) Object.defineProperty(globalThis, 'slimebotDesktop', original)
    else Reflect.deleteProperty(globalThis, 'slimebotDesktop')
  })
  assert.equal(detectMacPlatform(), true)
  assert.equal(detectMacPlatform('win32'), false)
  assert.equal(getShortcutHelpItems(true, true, 'mod+ctrl+d').find(item => item.action === 'voice-dictation')?.keys, '⌘ + ⌃ + D')
  for (const platform of ['win32', 'linux']) {
    desktop.platform = platform
    assert.equal(detectMacPlatform(), false)
    assert.equal(getShortcutHelpItems(false, true, 'mod+shift+d').find(item => item.action === 'voice-dictation')?.keys, 'Ctrl + Shift + D')
  }
  assert.equal(getShortcutHelpItems(false, true, '').some(item => item.action === 'voice-dictation'), false)
})

test('macOS Shift+Tab and Escape ignore unrelated control chords', () => {
  const context = baseContext({ isMac: true, inComposerTextarea: true, isStreaming: true, stopDisabled: false })
  assert.equal(resolveHomeShortcut({ key: 'Tab', shiftKey: true, ctrlKey: true }, context), null)
  assert.equal(resolveHomeShortcut({ key: 'Escape', ctrlKey: true }, context), null)
})

test('custom shortcut overrides rebind actions, detect conflicts, and format keycaps', () => {
  const overrides = { 'toggle-search': 'mod+shift+p', 'toggle-sidebar': '' }
  assert.equal(resolveHomeShortcut({ key: 'k', metaKey: true }, baseContext({ isMac: true }), overrides), null)
  assert.equal(resolveHomeShortcut({ key: 'P', code: 'KeyP', metaKey: true, shiftKey: true }, baseContext({ isMac: true }), overrides), 'toggle-search')
  assert.equal(resolveHomeShortcut({ key: 'b', metaKey: true }, baseContext({ isMac: true }), overrides), null)

  assert.equal(shortcutFromKeyboardEvent({ key: 'p', code: 'KeyP', metaKey: true, shiftKey: true }, true), 'mod+shift+p')
  assert.equal(shortcutFromKeyboardEvent({ key: 'a', code: 'KeyA' }, true), null)
  assert.equal(findShortcutConflict(overrides, 'toggle-settings', 'mod+shift+p', true), 'toggle-search')
  assert.deepEqual(formatShortcutChordParts('mod+shift+p', true), ['⌘', '⇧', 'P'])
  assert.equal(formatShortcutChord('mod+shift+p', false), 'Ctrl+Shift+P')

  assert.equal(formatActionShortcut('toggle-terminal', true, true), '⌘`')
  assert.equal(formatActionShortcut('toggle-terminal', true, true, { 'toggle-terminal': 'mod+j' }), '⌘J')
  assert.equal(formatActionShortcut('toggle-search', true, true), '⌘K / ⌘⇧F')
  assert.equal(formatActionShortcut('toggle-search', true, true, overrides), '⌘⇧P')
  assert.equal(formatActionShortcut('toggle-sidebar', true, true, overrides), '')
  assert.equal(formatTooltipWithShortcut('终端', formatActionShortcut('toggle-terminal', true, true, { 'toggle-terminal': 'mod+j' })), '终端 (⌘J)')
  assert.equal(formatTooltipWithShortcut('切换侧边栏', formatActionShortcut('toggle-sidebar', true, true, overrides)), '切换侧边栏')
})
