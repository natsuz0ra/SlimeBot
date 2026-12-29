<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { computed, nextTick, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { ChevronDown, Copy, ExternalLink, FolderOpen, Puzzle, Quote, TextSelect } from 'lucide-vue-next'
import type { HistoryNavItem, MessageItem } from '@/api/chat'
import ChatHistoryNav from '@/components/chat/ChatHistoryNav.vue'
import ChatMessageItem from '@/components/chat/ChatMessageItem.vue'
import ContextCompactionNotice from '@/components/chat/ContextCompactionNotice.vue'
import MessageSelectionPopover from '@/components/chat/MessageSelectionPopover.vue'
import AppContextMenu, { type AppContextMenuItem } from '@/components/ui/AppContextMenu.vue'
import { provideChatContext, useChatContext } from '@/composables/chat/useChatContext'
import { useToast } from '@/composables/useToast'
import { useChatStore } from '@/stores/chat'
import { openImageLightbox } from '@/composables/useImageLightbox'
import { copyTextToClipboard } from '@/utils/clipboard'
import { OLDER_HISTORY_SPINNER_GRACE_MS, shouldShowOlderHistorySpinner } from '@/utils/historyPagination'
import { getAssistantSelection, getMessageSelection, getMessageSelectionTarget, isTextEditingTarget, selectElementContents } from '@/utils/messageSelection'
import { clearSessionSearchHighlights, highlightSessionSearch, type SessionSearchTarget } from '@/utils/sessionSearchHighlight'
import { detectMacPlatform, resolveShortcutPlatform } from '@/utils/platform'
import { resolveHistoryNavHasPersistentGutter, resolveHistoryNavOffset } from '@/utils/chatLaneLayout'

const props = defineProps<{
  messages: MessageItem[]
  searchTarget?: SessionSearchTarget
  approvalFocus?: boolean
  historyNavItems?: HistoryNavItem[]
  focusedMessageId?: string
  hasNewerHistory?: boolean
  loadingNewerMessages?: boolean
  showScrollToBottom: boolean
  loadingOlderHistory: boolean
  setMessagesRef: (el: unknown) => void
}>()

const { t } = useI18n()
const store = useChatStore()
const ctx = useChatContext()
provideChatContext({ ...ctx, jumpToMessageById, jumpToElement: target => emit('jumpToMessage', target) })
const toast = useToast()
const emit = defineEmits<{
  scrollToBottom: []
  loadNewer: []
  jumpToMessage: [target: HTMLElement, smooth?: boolean, range?: Range]
  approvalLocated: []
  jumpToHistoryItem: [item: HistoryNavItem]
  openSkill: [skillId: string]
}>()

const scroller = ref<HTMLElement | null>(null)
const content = ref<HTMLElement | null>(null)
const timelineGutter = ref(0)
const historyLeftGutter = ref(48)
const historyNavPersistentGutter = computed(() => resolveHistoryNavHasPersistentGutter(historyLeftGutter.value))
const historyNavOffset = computed(() => resolveHistoryNavOffset(historyLeftGutter.value))

function updateLaneMetrics() {
  const el = scroller.value
  const body = content.value
  if (!el) return
  const nextTimelineGutter = Math.max(0, Math.round((el.offsetWidth - el.clientWidth) / 2))
  if (nextTimelineGutter !== timelineGutter.value) {
    timelineGutter.value = nextTimelineGutter
  }
  if (!body) return
  const nextLeftGutter = Math.max(0, Math.round(body.getBoundingClientRect().left - el.getBoundingClientRect().left))
  if (nextLeftGutter !== historyLeftGutter.value) {
    historyLeftGutter.value = nextLeftGutter
  }
}
function isSearchTarget(item: MessageItem) {
  const id = props.searchTarget?.messageId
  return Boolean(id && (item.id === id || item.persistedId === id))
}

function findSearchMessage(id: string) {
  return [...(content.value?.querySelectorAll<HTMLElement>('[data-message-id]') ?? [])]
    .find(el => el.dataset.messageId === id || el.dataset.persistedMessageId === id)
}

watch(() => props.searchTarget, async (target, _, onCleanup) => {
  clearSessionSearchHighlights()
  if (!target) return
  let cancelled = false
  let frame: number | undefined
  let observer: MutationObserver | undefined
  onCleanup(() => {
    cancelled = true
    if (frame !== undefined) cancelAnimationFrame(frame)
    observer?.disconnect()
    clearSessionSearchHighlights()
  })
  await nextTick()
  if (cancelled) return
  const message = findSearchMessage(target.messageId)
  if (!message) return
  const update = () => highlightSessionSearch(message, target)
  const initialActive = update()
  frame = requestAnimationFrame(() => {
    frame = undefined
    if (cancelled) return
    const active = update() ?? initialActive
    emit('jumpToMessage', message, true, active)
    observer = new MutationObserver(update)
    observer.observe(message, { childList: true, subtree: true, characterData: true })
  })
}, { flush: 'post' })

watch([() => props.approvalFocus, () => store.pendingApprovalToolCallIds, content], async ([requested, pending]) => {
  if (!requested || !pending.length) return
  await nextTick()
  if (!props.approvalFocus) return
  const row = [...(content.value?.querySelectorAll<HTMLElement>('[data-pending-tool-call-id]') ?? [])]
    .find(el => store.pendingApprovalToolCallIds.includes(el.dataset.pendingToolCallId ?? ''))
  if (!row) return
  row.querySelector<HTMLButtonElement>('button:not(:disabled)')?.focus({ preventScroll: true })
  emit('jumpToMessage', row, true)
  emit('approvalLocated')
}, { flush: 'post' })

const contextMenu = shallowRef<{ x: number; y: number; items: AppContextMenuItem[] } | null>(null)
const shortcutPrefix = detectMacPlatform() ? '⌘' : 'Ctrl+'
const canQuote = computed(() => Boolean(ctx.quoteMessageSelection && !ctx.isMessagePlatformSession?.value))

function quoteMessage(messageId: string, text: string) {
  ctx.quoteMessageSelection?.(messageId, text)
}

function resolveLocalFilePath(rawPath: string, workingDirectory?: string): string {
  const trimmed = rawPath.trim()
  if (!trimmed) return ''
  if (/^(?:[a-zA-Z]:[\\/]|\\\\|\/)/.test(trimmed)) return trimmed
  const dir = (workingDirectory || '').trim()
  if (!dir) return trimmed
  const isWin = /^[a-zA-Z]:[\\/]|^\\\\/.test(dir)
  const sep = isWin ? '\\' : '/'
  const normalizedDir = dir.replace(/[\\/]+$/, '')
  const normalizedRel = isWin ? trimmed.replace(/\//g, '\\') : trimmed
  return `${normalizedDir}${sep}${normalizedRel}`
}

function fileManagerRevealLabel(): string {
  if (detectMacPlatform()) return t('fileContextMenuRevealMac')
  const platform = resolveShortcutPlatform()
  if (platform === 'win32' || /win/i.test(platform)) return t('fileContextMenuRevealWindows')
  return t('fileContextMenuRevealLinux')
}

function extractFileMenuTarget(target: HTMLElement) {
  const rawPath = target.dataset.filePath
    || target.dataset.messageFilePath
    || target.dataset.localFilePath
    || (target.dataset.imageOriginal && !/^(?:https?:|data:)/i.test(target.dataset.imageOriginal)
      ? target.dataset.imageOriginal
      : '')
  const previewUrl = target.dataset.filePreviewUrl || target.dataset.imageSrc || ''
  if (!rawPath && !previewUrl) return null
  const fileName = target.dataset.fileName || target.dataset.imageAlt || rawPath.split(/[\\/]/).pop() || ''
  return { rawPath, fileName, previewUrl }
}

function openFileContextMenu(event: MouseEvent, target: HTMLElement): boolean {
  const info = extractFileMenuTarget(target)
  if (!info) return false
  const { rawPath, fileName, previewUrl } = info
  const workingDirectory = store.sessions.find(s => s.id === store.currentSessionId)?.workingDirectory
  const fullPath = resolveLocalFilePath(rawPath, workingDirectory)
  const desktop = window.slimebotDesktop
  const canOpenNative = Boolean(desktop?.openFile && fullPath)
  const canOpen = canOpenNative || Boolean(previewUrl)
  const canReveal = Boolean(desktop?.revealFile && fullPath)

  const items: AppContextMenuItem[] = [
    {
      id: 'open-file',
      label: t('fileContextMenuOpen'),
      icon: ExternalLink,
      disabled: !canOpen,
      action: async () => {
        if (canOpenNative && desktop?.openFile) {
          try {
            await desktop.openFile(fullPath)
          } catch {
            toast.error(t('fileContextMenuOpenFailed'))
          }
          return
        }
        if (previewUrl) openImageLightbox({ src: previewUrl, alt: fileName })
      },
    },
    {
      id: 'copy-file-path',
      label: t('fileContextMenuCopyPath'),
      icon: Copy,
      disabled: !fullPath,
      action: async () => {
        if (!fullPath) return
        if (await copyTextToClipboard(fullPath)) toast.success(t('fileContextMenuCopyPathSuccess'))
        else toast.error(t('fileContextMenuCopyPathFailed'))
      },
    },
    {
      id: 'reveal-file',
      label: fileManagerRevealLabel(),
      icon: FolderOpen,
      disabled: !canReveal,
      action: async () => {
        if (!desktop?.revealFile || !fullPath) return
        try {
          await desktop.revealFile(fullPath)
        } catch {
          toast.error(t('workspaceRevealFileFailed'))
        }
      },
    },
  ]
  contextMenu.value = { x: event.clientX, y: event.clientY, items }
  return true
}

function openMessageContextMenu(event: MouseEvent) {
  const root = scroller.value
  if (!root || isTextEditingTarget(event.target)) return
  event.preventDefault()
  const fileTarget = event.target instanceof Element
    ? event.target.closest<HTMLElement>('[data-file-menu], [data-message-file-path], [data-local-file-path], [data-image-original]')
    : null
  if (fileTarget && openFileContextMenu(event, fileTarget)) return
  const selection = document.getSelection()
  const selected = getMessageSelection(root, selection)
  const quote = canQuote.value ? getAssistantSelection(root, selection) : null
  const target = getMessageSelectionTarget(content.value ?? root, event.target)
  const items: AppContextMenuItem[] = [{
    id: 'copy', label: t('contextMenuCopy'), icon: Copy, shortcut: shortcutPrefix + 'C', disabled: !selected,
    action: async () => {
      if (selected && !await copyTextToClipboard(selected.text)) toast.error(t('messageCopyFailed'))
    },
  }]
  if (quote) {
    items.push({
      id: 'quote', label: t('quoteSelection'), icon: Quote,
      action: () => {
        selection?.removeAllRanges()
        quoteMessage(quote.messageId, quote.text)
      },
    })
  }
  items.push({
    id: 'select-all', label: t('contextMenuSelectAll'), icon: TextSelect, shortcut: shortcutPrefix + 'A',
    action: () => { if (root.contains(target)) selectElementContents(target) },
  })
  contextMenu.value = { x: event.clientX, y: event.clientY, items }
}

watch(() => store.currentSessionId, () => { contextMenu.value = null }, { flush: 'sync' })

const olderHistoryScrollTop = ref(Infinity)
const olderHistoryGraceElapsed = ref(false)
const showOlderHistorySpinner = computed(() => shouldShowOlderHistorySpinner(
  props.loadingOlderHistory, olderHistoryScrollTop.value, olderHistoryGraceElapsed.value,
))

watch([() => props.loadingOlderHistory, scroller], ([loading, el], _, onCleanup) => {
  if (!loading || !el) return
  const updateScrollTop = () => { olderHistoryScrollTop.value = el.scrollTop }
  updateScrollTop()
  el.addEventListener('scroll', updateScrollTop, { passive: true })
  const timer = window.setTimeout(() => { olderHistoryGraceElapsed.value = true }, OLDER_HISTORY_SPINNER_GRACE_MS)
  onCleanup(() => {
    window.clearTimeout(timer)
    el.removeEventListener('scroll', updateScrollTop)
    olderHistoryGraceElapsed.value = false
    olderHistoryScrollTop.value = Infinity
  })
}, { flush: 'post' })

const loadedUserMessages = computed(() => props.messages.filter(message => message.role === 'user'))
const messagesById = computed(() => new Map(props.messages.map(message => [message.id, message])))
const steeringOwners = computed(() => {
  const messageOrder = new Map(props.messages.map((message, index) => [message.id, index]))
  const owners = new Map<string, string>()
  for (const batch of store.replyBatches) {
    const reply = messagesById.value.get(batch.assistantMessageId)
    const replyIndex = messageOrder.get(batch.assistantMessageId)
    if (reply?.role !== 'assistant' || replyIndex === undefined || reply.sessionId !== batch.sessionId) continue
    for (const entry of batch.timeline) {
      if (entry.kind !== 'steering' || owners.has(entry.messageId)) continue
      const message = messagesById.value.get(entry.messageId)
      const index = messageOrder.get(entry.messageId)
      if (message?.role === 'user' && message.sessionId === reply.sessionId && index !== undefined && index < replyIndex) {
        owners.set(entry.messageId, batch.assistantMessageId)
      }
    }
  }
  return owners
})
function isPendingSteering(message: MessageItem) {
  return message.role === 'user' && !!store.activeTurnId && message.steeringTurnId === store.activeTurnId
}

const visibleMessages = computed(() => {
  const visible = props.messages.filter(message => !steeringOwners.value.has(message.id))
  if (!store.activeTurnId) return visible
  const pending = visible.filter(isPendingSteering)
  if (!pending.length) return visible
  const ordered = visible.filter(message => !isPendingSteering(message))
  const replyIndex = ordered.findIndex(message => store.isStreamingMessage(message.id))
  if (replyIndex < 0) return visible
  ordered.splice(replyIndex + 1, 0, ...pending)
  return ordered
})
const skillActivities = computed(() => {
  const activities = new Map(store.learnedSkills)
  for (const message of visibleMessages.value) {
    if (message.skillLearning) activities.set(message.id, message.skillLearning)
  }
  return activities
})
const messageRows = computed(() => {
  const rows = new Map(visibleMessages.value.map(item => [item.id, {
    item, activities: [] as typeof store.contextCompactionActivities,
  }]))
  const pendingAssistant = store.pendingAssistantMessage
  if (pendingAssistant && !rows.has(pendingAssistant.id)) {
    rows.set(pendingAssistant.id, { item: pendingAssistant, activities: [] })
  }
  const persistedRows = new Map([...rows.values()].flatMap(row => row.item.persistedId ? [[row.item.persistedId, row] as const] : []))
  const beforeMessages: typeof store.contextCompactionActivities = []
  for (const activity of store.contextCompactionActivities) {
    if (activity.replyPosition) continue
    const anchor = activity.afterMessageId
    if (!anchor) {
      if (!store.hasMoreHistory) beforeMessages.push(activity)
      continue
    }
    const row = rows.get(steeringOwners.value.get(anchor) ?? anchor) ?? persistedRows.get(anchor)
    row?.activities.push(activity)
  }
  return beforeMessages.length ? [{ item: null, activities: beforeMessages }, ...rows.values()] : [...rows.values()]
})
const history = computed<Array<HistoryNavItem | MessageItem>>(() => {
  const nav = props.historyNavItems
  if (!nav || nav.length === 0) return loadedUserMessages.value
  const seen = new Set(nav.map(item => item.id))
  const extra = loadedUserMessages.value.filter(message => !seen.has(message.id))
  return extra.length ? [...nav, ...extra] : nav
})
const activeId = ref<string | null>(null)
const highlightedMessageId = ref<string | null>(null)
const prependedMessageIds = new Set<string>()
let anchors: HTMLElement[] = []
let highlightTimeout: number | undefined
let replyJump: symbol | undefined

function clearMessageHighlight() {
  window.clearTimeout(highlightTimeout)
  highlightTimeout = undefined
  highlightedMessageId.value = null
}

function resetMessageJump() {
  replyJump = undefined
  clearMessageHighlight()
}

watch(() => store.currentSessionId, resetMessageJump, { flush: 'sync' })
onBeforeUnmount(resetMessageJump)

watch(() => props.messages, (next, prev) => {
  if (!prev || prev.length === 0 || next.length === 0 || next[0]?.sessionId !== prev[0]?.sessionId) {
    prependedMessageIds.clear()
    return
  }
  const prevFirstId = prev[0]?.id
  if (!prevFirstId || next[0]?.id === prevFirstId) return
  const prevFirstIndex = next.findIndex(item => item.id === prevFirstId)
  if (prevFirstIndex <= 0) return
  for (let i = 0; i < prevFirstIndex; i += 1) {
    prependedMessageIds.add(next[i]!.id)
  }
}, { flush: 'sync' })

function setScroller(el: unknown) {
  scroller.value = el instanceof HTMLElement ? el : null
  props.setMessagesRef(el)
}

function updateActiveMessage() {
  const el = scroller.value
  if (!el || !anchors.length) {
    activeId.value = null
    return
  }
  if (el.scrollHeight - el.clientHeight - el.scrollTop <= 2) {
    activeId.value = anchors[anchors.length - 1]?.dataset.historyMessage ?? null
    return
  }

  const readingLine = el.getBoundingClientRect().top + 36
  let first = 0
  let last = anchors.length
  while (first < last) {
    const middle = Math.floor((first + last) / 2)
    if (anchors[middle]!.getBoundingClientRect().top <= readingLine) first = middle + 1
    else last = middle
  }
  activeId.value = anchors[Math.max(0, first - 1)]?.dataset.historyMessage ?? null
}

function jumpToMessage(id: string) {
  replyJump = undefined
  const target = anchors.find(anchor => anchor.dataset.historyMessage === id)
  if (target) {
    highlightMessage(target)
    return
  }
  clearMessageHighlight()
  const navItem = props.historyNavItems?.find(item => item.id === id)
  if (navItem) emit('jumpToHistoryItem', navItem)
}

function highlightMessage(target: HTMLElement, smooth = false) {
  clearMessageHighlight()
  highlightedMessageId.value = target.dataset.messageId ?? null
  highlightTimeout = window.setTimeout(clearMessageHighlight, 2200)
  emit('jumpToMessage', target, smooth)
}

function waitForOlderHistoryIdle() {
  if (!store.loadingOlderHistory) return Promise.resolve()
  return new Promise<void>((resolve) => {
    const stop = watch(() => store.loadingOlderHistory, (loading) => {
      if (!loading) {
        stop()
        resolve()
      }
    }, { flush: 'sync' })
  })
}

async function jumpToMessageById(id: string) {
  const jump = Symbol()
  replyJump = jump
  let loadedOlder = false
  try {
    while (replyJump === jump) {
      const target = Array.from(content.value?.querySelectorAll<HTMLElement>('[data-message-id]') ?? [])
        .find(el => el.dataset.messageId === id || el.dataset.persistedMessageId === id)
      if (target) {
        if (loadedOlder) {
          await nextTick()
          await new Promise<void>(resolve => requestAnimationFrame(() => resolve()))
          if (replyJump !== jump) return
        }
        highlightMessage(target, true)
        return
      }
      if (store.loadingOlderHistory) {
        await waitForOlderHistoryIdle()
        await nextTick()
        continue
      }
      if (!store.hasMoreHistory || !await store.loadOlderMessages(50)) return
      loadedOlder = true
      await nextTick()
    }
  } catch {
    if (replyJump === jump) toast.error(t('chatSearchOpenFailed'))
  }
}

const historyAnchorKey = computed(() => {
  const keys: string[] = []
  for (const message of visibleMessages.value) {
    if (message.role === 'user') keys.push(message.id)
  }
  for (const [id, owner] of steeringOwners.value) {
    keys.push(`${id}>${owner}`)
  }
  return keys.join('|')
})

watch([scroller, content, historyAnchorKey], ([el, body], _, onCleanup) => {
  anchors = body ? Array.from(body.querySelectorAll<HTMLElement>('[data-history-message]')) : []
  updateLaneMetrics()
  updateActiveMessage()
  if (!el || !body) return
  let frame = 0
  const schedule = () => {
    if (frame) return
    frame = requestAnimationFrame(() => {
      frame = 0
      updateLaneMetrics()
      updateActiveMessage()
    })
  }
  if (anchors.length) el.addEventListener('scroll', schedule, { passive: true })
  const observer = new ResizeObserver(schedule)
  observer.observe(el)
  observer.observe(body)
  onCleanup(() => {
    el.removeEventListener('scroll', schedule)
    observer.disconnect()
    cancelAnimationFrame(frame)
  })
}, { flush: 'post' })
</script>

<template>
  <section
    :ref="setScroller"
    class="messages-section scroll-area min-w-0 flex-1 overflow-y-auto overflow-x-hidden px-4 py-6"
    :style="{ '--chat-timeline-gutter': `${timelineGutter}px` }"
    @contextmenu="openMessageContextMenu"
  >
    <div ref="content" class="chat-messages-body chat-lane-width flex min-w-0 flex-col gap-5 mx-auto">
      <div
        v-for="{ item, activities } in messageRows"
        :key="item?.id ?? 'compaction-before-messages'"
        :data-message-id="item?.id"
        :data-persisted-message-id="item?.persistedId"
        :data-history-message="item?.role === 'user' ? item.id : undefined"
        :class="{ 'search-message-focus': item && item.role !== 'user' && (item.id === focusedMessageId || item.id === highlightedMessageId) }"
        class="message-anchor min-w-0"
      >
        <ChatMessageItem
          v-if="item"
          :item="item"
          :pending-steering="isPendingSteering(item)"
          :search-active="isSearchTarget(item)"
          :animate="!prependedMessageIds.has(item.id)"
          :focused="item.id === focusedMessageId || item.id === highlightedMessageId"
        >
          <template #steering="{ messageId }">
            <div v-if="steeringOwners.get(messageId) === item.id" :data-message-id="messageId" :data-history-message="messageId" class="message-anchor steering-message min-w-0">
              <ChatMessageItem
                :item="messagesById.get(messageId)!"
                :search-active="searchTarget?.messageId === messageId"
                :animate="!prependedMessageIds.has(messageId)"
                :focused="messageId === focusedMessageId || messageId === highlightedMessageId"
              />
            </div>
          </template>
        </ChatMessageItem>
        <div v-if="item && skillActivities.has(item.id) && !store.isStreamingMessage(item.id)" class="skill-activity">
          <button type="button" class="skill-activity-button"
            @click="emit('openSkill', skillActivities.get(item.id)!.skillId)">
            <Puzzle :size="14" aria-hidden="true" />
            <span>{{ t(skillActivities.get(item.id)!.action === 'create' ? 'skillAutoCreated' : 'skillAutoUpdated',
              { name: skillActivities.get(item.id)!.skillName }) }}</span>
          </button>
        </div>
        <ContextCompactionNotice v-for="activity in activities" :key="activity.id" :state="activity.state" class="message-compaction-activity" />
      </div>
      <div v-if="hasNewerHistory" class="history-newer-bar">
        <button type="button" class="history-newer-btn" :disabled="loadingNewerMessages" @click="emit('loadNewer')">{{ t('chatSearchNewer') }}</button>
        <span class="history-newer-divider" aria-hidden="true" />
        <button type="button" class="history-newer-btn history-newer-btn--primary" :disabled="loadingNewerMessages" @click="emit('scrollToBottom')">
          <span>{{ t('chatSearchLatest') }}</span>
          <ChevronDown :size="13" :stroke-width="2" aria-hidden="true" />
        </button>
      </div>
    </div>
  </section>

  <MessageSelectionPopover :root="scroller" :disabled="!canQuote || !!contextMenu"
    :session-id="store.currentSessionId" @quote="quoteMessage" />
  <AppContextMenu v-if="contextMenu" :position="contextMenu" :items="contextMenu.items"
    :label="t('messageActions')" @close="contextMenu = null" />

  <div
    v-if="showOlderHistorySpinner"
    class="older-history-spinner pointer-events-none absolute top-3 left-1/2 -translate-x-1/2 z-20 inline-flex items-center justify-center rounded-full px-2.5 py-1.5"
    role="status"
    aria-live="polite"
  >
    <svg class="loading-spinner-accent animate-spin-icon w-4 h-4" fill="none" viewBox="0 0 24 24" aria-hidden="true">
      <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4" />
      <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8v8H4z" />
    </svg>
  </div>

  <Transition name="history-nav-fade">
    <ChatHistoryNav
      v-if="history.length > 1"
      :messages="history"
      :active-id="activeId"
      :has-persistent-gutter="historyNavPersistentGutter"
      :inset-start="historyNavOffset"
      @jump="jumpToMessage"
    />
  </Transition>

  <Transition name="scroll-bottom-fade">
    <div v-if="showScrollToBottom" class="scroll-bottom-anchor pointer-events-none absolute inset-x-0 bottom-3 z-20 flex justify-center">
      <button
        type="button"
        class="scroll-bottom-btn pointer-events-auto inline-flex items-center justify-center gap-1.5 rounded-full cursor-pointer"
        :aria-label="t('scrollToBottom')"
        @click="emit('scrollToBottom')"
      >
        <ChevronDown :size="14" :stroke-width="2" class="scroll-bottom-chevron" aria-hidden="true" />
        <span class="scroll-bottom-label">{{ t('scrollToBottom') }}</span>
      </button>
    </div>
  </Transition>
</template>

<style>
::highlight(session-search) { background: #fde68a; color: #422006; }
::highlight(session-search-active) { background: #f59e0b; color: #1c1917; }
</style>

<style scoped>
.chat-messages-body { padding-block-end: var(--chat-composer-height, 0px); }
.messages-section.is-following-bottom { overflow-anchor: none; }
.message-compaction-activity { margin-top: 16px; }
.skill-activity {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-top: 16px;
}
.skill-activity::before, .skill-activity::after {
  content: '';
  flex: 1;
  border-top: 1px solid var(--border-subtle);
}
.skill-activity-button {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  color: var(--text-secondary);
  font-size: 12px;
  text-align: center;
  overflow-wrap: anywhere;
}
.skill-activity-button { cursor: pointer; }
.skill-activity-button svg { flex-shrink: 0; }
.skill-activity-button:hover, .skill-activity-button:focus-visible { color: var(--sb-brand); }
.message-anchor {
  position: relative;
  scroll-margin-block: 24px;
}
.message-anchor::after {
  content: '';
  position: absolute;
  inset: -6px -12px;
  border-radius: 16px;
  pointer-events: none;
  background: var(--primary-alpha-04);
  box-shadow: 0 0 0 1px var(--sb-brand), 0 0 0 4px var(--primary-alpha-12);
  opacity: 0;
  transition: opacity 260ms ease;
}
.message-anchor.search-message-focus::after {
  opacity: 1;
}
.steering-message { padding-block: 4px 14px; padding-inline: 4px; }
:global(.dark) .message-anchor::after {
  box-shadow: 0 0 0 1px var(--sb-brand), 0 0 0 4px var(--primary-alpha-18);
}
.history-newer-bar {
  align-self: center;
  display: inline-flex;
  align-items: center;
  border-radius: 999px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-elevated);
  box-shadow: var(--floating-elevation-shadow);
  padding: 2px;
}
.history-newer-btn {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  height: 26px;
  padding: 1px 10px 0;
  border-radius: 999px;
  color: var(--text-secondary);
  font-size: 12px;
  line-height: 1.2;
  cursor: pointer;
  transition: background-color 140ms ease, color 140ms ease;
}
.history-newer-btn:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}
.history-newer-btn--primary {
  color: var(--sb-brand);
  font-weight: 500;
}
.history-newer-btn--primary:hover:not(:disabled) {
  background: var(--primary-alpha-10);
  color: var(--sb-brand);
}
.history-newer-btn:disabled { opacity: 0.55; cursor: not-allowed; }
.history-newer-btn:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: 2px; }
.history-newer-divider {
  width: 1px;
  height: 12px;
  background: var(--border-subtle);
  margin-inline: 1px;
}
.history-nav-fade-enter-active,
.history-nav-fade-leave-active {
  transition: opacity 160ms ease, transform 180ms var(--ease-out-smooth, ease-out);
}
.history-nav-fade-enter-from,
.history-nav-fade-leave-to {
  opacity: 0;
  transform: translateX(-4px);
}
@media (prefers-reduced-motion: reduce) {
  .history-nav-fade-enter-active,
  .history-nav-fade-leave-active { transition: none; }
}
.older-history-spinner {
  background: var(--bg-elevated);
  border: 1px solid var(--border-subtle);
  box-shadow: var(--floating-elevation-shadow);
}
</style>
