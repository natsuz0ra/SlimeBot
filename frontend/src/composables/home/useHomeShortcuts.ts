import { onMounted, onUnmounted } from 'vue'
import { detectMacPlatform, effectiveShortcutForAction, matchesShortcutChord, resolveHomeShortcut, type ShortcutAction } from '@/utils/shortcuts'
import { useShortcutSettings } from '@/composables/useShortcutSettings'

export interface UseHomeShortcutsOptions {
  hasModalOpen: () => boolean
  searchVisible: () => boolean
  hasChatSession?: () => boolean
  sessionSearchVisible?: () => boolean
  settingsVisible: () => boolean
  shortcutsHelpVisible: () => boolean
  hasPopoverOrMenuOpen: () => boolean
  editingMessage: () => boolean
  pendingPlanConfirmation: () => boolean
  isTasksWorkspace: () => boolean
  isStreaming: () => boolean
  stopDisabled: () => boolean
  isMessagePlatformSession: () => boolean
  onAction: (action: Exclude<ShortcutAction, null>) => void
}

function isEditableElement(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false
  if (target.isContentEditable) return true
  const tag = target.tagName
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true
  return Boolean(target.closest('.cm-editor'))
}

function isComposerTextarea(target: EventTarget | null): boolean {
  if (target instanceof HTMLTextAreaElement && target.dataset.chatComposerInput === 'true') return true
  return target instanceof HTMLElement && Boolean(target.closest('.ProseMirror, [data-chat-composer-input="true"]'))
}

function hasOpenDomPopoverOrMenu(): boolean {
  return Boolean(
    document.querySelector('.context-usage-panel, .composer-settings-panel, .floating-session-menu, .header-dropdown, .composer-suggestion-menu, .branch-menu, .bg-tasks-popover'),
  )
}

function hasActiveMessageEditor(): boolean {
  return Boolean(document.querySelector('.message-edit-box, [data-message-edit-input="true"], .message-edit-textarea'))
}

export function useHomeShortcuts(options: UseHomeShortcutsOptions) {
  const isMac = detectMacPlatform()
  const isDesktop = typeof window !== 'undefined' && Boolean(window.slimebotDesktop)
  const { shortcutOverrides, loadShortcutSettings } = useShortcutSettings()

  function onKeydown(event: KeyboardEvent) {
    const inTerminal = event.target instanceof Element && Boolean(event.target.closest('.xterm'))
    if (event.defaultPrevented || inTerminal) return
    const action = resolveHomeShortcut(event, {
      isMac,
      isDesktop,
      hasModalOpen: options.hasModalOpen(),
      searchVisible: options.searchVisible(),
      hasChatSession: options.hasChatSession?.(),
      sessionSearchVisible: options.sessionSearchVisible?.(),
      settingsVisible: options.settingsVisible(),
      shortcutsHelpVisible: options.shortcutsHelpVisible(),
      hasPopoverOrMenuOpen: options.hasPopoverOrMenuOpen() || hasOpenDomPopoverOrMenu(),
      editingMessage: options.editingMessage() || hasActiveMessageEditor(),
      pendingPlanConfirmation: options.pendingPlanConfirmation(),
      isTasksWorkspace: options.isTasksWorkspace(),
      isStreaming: options.isStreaming(),
      stopDisabled: options.stopDisabled(),
      isMessagePlatformSession: options.isMessagePlatformSession(),
      inComposerTextarea: isComposerTextarea(event.target),
      inEditableElement: isEditableElement(event.target),
    }, shortcutOverrides.value)
    if (!action) return
    event.preventDefault()
    event.stopPropagation()
    options.onAction(action)
  }

  function onTerminalKeydown(event: KeyboardEvent) {
    if (!(event.target instanceof Element) || !event.target.closest('.xterm')) return
    if (event.isComposing || event.keyCode === 229) return
    const chord = effectiveShortcutForAction('toggle-terminal', isDesktop, shortcutOverrides.value)
    if (!chord || !matchesShortcutChord(chord, event, isMac)) return
    if (options.hasModalOpen() || options.isTasksWorkspace()) return
    event.preventDefault()
    event.stopPropagation()
    options.onAction('toggle-terminal')
  }

  onMounted(() => {
    void loadShortcutSettings()
    window.addEventListener('keydown', onKeydown)
    window.addEventListener('keydown', onTerminalKeydown, true)
  })

  onUnmounted(() => {
    window.removeEventListener('keydown', onKeydown)
    window.removeEventListener('keydown', onTerminalKeydown, true)
  })

  return {
    isMac,
    isDesktop,
  }
}
