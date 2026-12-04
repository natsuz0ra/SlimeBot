<script setup lang="ts">
import {
  mdiAlert,
  mdiChevronDown,
  mdiChevronUp,
  mdiClose,
  mdiContentCopy,
  mdiFile,
  mdiFileCodeOutline,
  mdiFileDocumentOutline,
  mdiFileExcelOutline,
  mdiFileImageOutline,
  mdiMusic,
  mdiFolderZipOutline,
  mdiPencilOutline,
  mdiSend,
} from '@mdi/js'
import { computed, nextTick, ref, unref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { MessageItem } from '@/api/chat'
import MdiIcon from '@/components/ui/MdiIcon.vue'
import TruncationTooltip from '@/components/ui/TruncationTooltip.vue'
import AssistantMessageBody from '@/components/chat/AssistantMessageBody.vue'
import { formatSize } from '@/utils/format'
import { formatMessageTime } from '@/utils/messageTime'
import { useChatContext } from '@/composables/chat/useChatContext'
import { useToast } from '@/composables/useToast'
import { openImageLightbox } from '@/composables/useImageLightbox'
import { copyTextToClipboard } from '@/utils/clipboard'
import {
  isLikelyLongUserMessage,
  shouldCollapseUserMessageHeight,
  USER_MESSAGE_COLLAPSED_MAX_HEIGHT_PX,
  USER_MESSAGE_VISIBILITY_CHANGE_EVENT,
} from '@/utils/userMessageCollapse'

const props = withDefaults(defineProps<{
  item: MessageItem
  animate?: boolean
  focused?: boolean
}>(), {
  animate: true,
})
defineSlots<{ steering?: (props: { messageId: string }) => unknown }>()

const ctx = useChatContext()
const { t } = useI18n()
const toast = useToast()
type BubbleMode = 'view' | 'edit'
type BubbleTransitionStage = 'idle' | 'fade-out' | 'morph' | 'fade-in'
const bubbleContentFadeMs = 140

const bubbleMode = ref<BubbleMode>('view')
const bubbleTransitionStage = ref<BubbleTransitionStage>('idle')
const draftContent = ref('')
const messageItemRef = ref<HTMLElement | null>(null)
const bubbleRef = ref<HTMLElement | null>(null)
const textareaRef = ref<HTMLTextAreaElement | null>(null)
const userMessageContentRef = ref<HTMLElement | null>(null)
const userMessageContentId = useId()
const measuredCollapsible = ref<boolean | null>(null)
const isExpanded = ref(false)

const isEditing = computed(() => bubbleMode.value === 'edit')
const isBubbleAnimating = computed(() => bubbleTransitionStage.value !== 'idle')
const isBubbleContentHidden = computed(
  () => bubbleTransitionStage.value === 'fade-out' || bubbleTransitionStage.value === 'morph',
)
const canEdit = computed(() => props.item.role === 'user' && props.item.id === unref(ctx.latestEditableUserMessageId))
const canSendEdit = computed(() => draftContent.value.trim() !== '' && !unref(ctx.waiting) && !isBubbleAnimating.value)
const isCollapsible = computed(() =>
  props.item.role === 'user' && !isEditing.value && props.item.content !== ''
  && (measuredCollapsible.value ?? isLikelyLongUserMessage(props.item.content)),
)
const isCollapsed = computed(() => isCollapsible.value && !isExpanded.value)
const messageTime = computed(() => formatMessageTime(props.item.createdAt))

function measureUserMessage() {
  const content = userMessageContentRef.value
  // During the edit morph, the bubble interpolates through temporary widths.
  if (content?.clientWidth && !bubbleRef.value?.style.width) {
    measuredCollapsible.value = shouldCollapseUserMessageHeight(content.scrollHeight)
  }
}

watch(() => props.item.id, () => {
  isExpanded.value = false
  measuredCollapsible.value = null
})

watch(userMessageContentRef, (content, _, onCleanup) => {
  if (!content) {
    measuredCollapsible.value = null
    return
  }
  measureUserMessage()
  if (typeof ResizeObserver === 'undefined') return
  const observer = new ResizeObserver(measureUserMessage)
  observer.observe(content)
  onCleanup(() => observer.disconnect())
}, { flush: 'post' })

watch([() => props.item.id, () => props.item.content], measureUserMessage, { flush: 'post' })

async function toggleUserMessage() {
  if (!isCollapsible.value || isBubbleAnimating.value) return

  const item = messageItemRef.value
  const scroller = item?.closest<HTMLElement>('.messages-section, .coop-agent-conversation')
  const restoreTop = isExpanded.value && item && scroller
    && item.getBoundingClientRect().top < scroller.getBoundingClientRect().top
  isExpanded.value = !isExpanded.value
  if (!item || !scroller) return

  await nextTick()
  if (!item.isConnected) return
  if (restoreTop) {
    const offset = item.getBoundingClientRect().top - scroller.getBoundingClientRect().top
    if (offset < 0) scroller.scrollTop += offset - 24
  }
  scroller.dispatchEvent(new Event(USER_MESSAGE_VISIBILITY_CHANGE_EVENT))
}

function wait(ms: number) {
  return new Promise<void>(resolve => window.setTimeout(resolve, ms))
}

function nextFrame() {
  return new Promise<void>(resolve => window.requestAnimationFrame(() => resolve()))
}

function waitForSizeTransition(el: HTMLElement) {
  return new Promise<void>(resolve => {
    let done = false
    const finish = () => {
      if (done) return
      done = true
      el.removeEventListener('transitionend', onEnd)
      resolve()
    }
    const onEnd = (event: TransitionEvent) => {
      if (event.target === el && (event.propertyName === 'width' || event.propertyName === 'height')) {
        finish()
      }
    }
    el.addEventListener('transitionend', onEnd)
    window.setTimeout(finish, 430)
  })
}

function clearSizeTransitionStyles(el: HTMLElement) {
  el.style.transition = ''
  el.style.width = ''
  el.style.height = ''
  el.style.overflow = ''
  el.style.willChange = ''
}

async function switchBubbleMode(nextMode: BubbleMode, options: { clearDraftAfter?: boolean; focusAfter?: boolean } = {}) {
  if (isBubbleAnimating.value || bubbleMode.value === nextMode) return false

  const bubble = bubbleRef.value
  const messageItem = messageItemRef.value
  bubbleTransitionStage.value = 'fade-out'
  await wait(bubbleContentFadeMs)

  const fromItemRect = messageItem?.getBoundingClientRect()
  const fromRect = bubble?.getBoundingClientRect()
  bubbleMode.value = nextMode
  await nextTick()
  const toItemRect = messageItem?.getBoundingClientRect()
  const toRect = bubble?.getBoundingClientRect()

  bubbleTransitionStage.value = 'morph'
  const canAnimateBubble = bubble && fromRect && toRect && toRect.width > 0 && toRect.height > 0
  const canAnimateItem = messageItem && fromItemRect && toItemRect && toItemRect.height > 0
  if (canAnimateBubble || canAnimateItem) {
    if (messageItem && fromItemRect && toItemRect) {
      messageItem.style.transition = 'none'
      messageItem.style.height = `${fromItemRect.height}px`
      messageItem.style.overflow = 'hidden'
      messageItem.style.willChange = 'height'
    }
    if (bubble && fromRect && toRect) {
      bubble.style.transition = 'none'
      bubble.style.width = `${fromRect.width}px`
      bubble.style.height = `${fromRect.height}px`
      bubble.style.willChange = 'width, height'
    }
    await nextFrame()
    const sizeTransition = '360ms cubic-bezier(0.22, 1, 0.36, 1)'
    const transitions: Promise<void>[] = []
    if (messageItem && toItemRect) {
      messageItem.style.transition = `height ${sizeTransition}`
      messageItem.style.height = `${toItemRect.height}px`
      transitions.push(waitForSizeTransition(messageItem))
    }
    if (bubble && toRect) {
      bubble.style.transition = `width ${sizeTransition}, height ${sizeTransition}`
      bubble.style.width = `${toRect.width}px`
      bubble.style.height = `${toRect.height}px`
      transitions.push(waitForSizeTransition(bubble))
    }
    await Promise.all(transitions)
    if (messageItem) clearSizeTransitionStyles(messageItem)
    if (bubble) clearSizeTransitionStyles(bubble)
    measureUserMessage()
  } else {
    await wait(360)
  }

  bubbleTransitionStage.value = 'fade-in'
  await wait(bubbleContentFadeMs)
  bubbleTransitionStage.value = 'idle'

  if (options.clearDraftAfter) {
    draftContent.value = ''
  }
  if (options.focusAfter) {
    await nextTick()
    textareaRef.value?.focus()
  }
  return true
}

function attachmentIcon(iconType?: string, category?: string) {
  if (iconType === 'audio' || category === 'audio') {
    return mdiMusic
  }
  switch (iconType) {
    case 'image':
      return mdiFileImageOutline
    case 'pdf':
      return mdiFileDocumentOutline
    case 'word':
      return mdiFileDocumentOutline
    case 'excel':
      return mdiFileExcelOutline
    case 'archive':
      return mdiFolderZipOutline
    case 'code':
      return mdiFileCodeOutline
    default:
      if (category === 'document') {
        return mdiFileDocumentOutline
      }
      return mdiFile
  }
}

async function copyMessage() {
  const copied = await copyTextToClipboard(props.item.content)
  if (copied) {
    toast.success(t('messageCopySuccess'))
  } else {
    toast.error(t('messageCopyFailed'))
  }
}

async function startEdit() {
  if (!canEdit.value || isBubbleAnimating.value) return
  draftContent.value = props.item.content
  await switchBubbleMode('edit', { focusAfter: true })
}

async function cancelEdit() {
  if (isBubbleAnimating.value) return
  await switchBubbleMode('view', { clearDraftAfter: true })
}

async function submitEdit() {
  if (isBubbleAnimating.value) return
  if (!canSendEdit.value) {
    toast.warning(t('messageEditEmpty'))
    return
  }
  const sent = await ctx.sendEditedMessage(props.item.id, draftContent.value)
  if (sent) {
    await switchBubbleMode('view', { clearDraftAfter: true })
    return
  }
  toast.error(t('messageEditFailed'))
}

function handleEditKeydown(event: KeyboardEvent) {
  if (event.isComposing) return
  if (event.key === 'Escape') {
    event.preventDefault()
    void cancelEdit()
    return
  }
  if (event.key !== 'Enter' || event.shiftKey) return
  event.preventDefault()
  void submitEdit()
}
</script>

<template>
  <div
    ref="messageItemRef"
    class="flex min-w-0"
    :class="[
      animate ? 'message-animate' : '',
      item.role === 'user' ? 'user-message-item flex-row-reverse gap-3' : 'flex-row',
      item.role === 'user' && ctx.isFailedUserMessage(item.id)
        ? 'items-end'
        : 'items-start',
    ]"
  >
    <div
      v-if="item.role === 'user' && ctx.isFailedUserMessage(item.id)"
      class="failed-user-icon flex-shrink-0"
      :title="unref(ctx.sendBlockedOfflineText)"
    >
      <MdiIcon :path="mdiAlert" :size="15" />
    </div>

    <div
      class="min-w-0 flex flex-col text-sm leading-relaxed"
      :class="[
        item.role === 'user'
          ? ['user-message-shell items-end max-w-[calc(100%-52px)]', isEditing ? 'user-message-shell--editing' : 'user-message-shell--actions']
          : 'w-full',
        { 'assistant-message-shell': item.role === 'assistant' },
      ]"
    >
      <div
        ref="bubbleRef"
        class="min-w-0"
        :class="[
          item.role === 'user'
            ? [
                'user-bubble rounded-2xl rounded-tr-sm',
                focused ? 'user-bubble--focused' : '',
                isEditing ? 'user-bubble--editing w-full' : 'w-full',
                isBubbleAnimating ? 'user-bubble--animating' : '',
                isEditing
                  ? 'px-4 py-[12.8px]'
                  : [
                      'px-4',
                      item.attachments && item.attachments.length > 0 ? 'py-2.5' : 'py-2',
                    ],
              ]
            : 'w-full',
          item.role === 'assistant' && ctx.isAssistantErrorMessage(item.id)
            ? 'error-bubble rounded-xl px-4 py-3'
            : '',
        ]"
      >
        <AssistantMessageBody v-if="item.role === 'assistant'" :item="item">
          <template #steering="guidance"><slot name="steering" v-bind="guidance" /></template>
        </AssistantMessageBody>
        <template v-else>
          <div
            class="user-bubble-content"
            :class="isBubbleContentHidden ? 'user-bubble-content--hidden' : ''"
          >
            <div
              v-if="item.attachments && item.attachments.length > 0"
              class="user-attachments-row"
              :class="item.content === '' && !isEditing ? 'user-attachments-row--solo' : ''"
            >
              <template
                v-for="(file, idx) in item.attachments"
                :key="`${file.name}-${idx}`"
              >
                <button
                  v-if="file.previewUrl"
                  type="button"
                  class="user-attachment-image-btn"
                  :title="file.name"
                  :aria-label="file.name"
                  @click="openImageLightbox({ src: file.previewUrl, alt: file.name })"
                >
                  <img :src="file.previewUrl" :alt="file.name" class="user-attachment-image" loading="lazy" />
                </button>
                <div
                  v-else
                  class="user-attachment-card"
                >
                  <div class="group/tip flex min-w-0 items-center gap-2 mb-1">
                    <MdiIcon class="flex-shrink-0" :path="attachmentIcon(file.iconType, file.category)" :size="16" />
                    <TruncationTooltip
                      inherit-group
                      :text="file.name"
                      wrapper-class="min-w-0 flex-1"
                      content-class="user-attachment-name text-xs font-medium"
                    />
                  </div>
                  <div class="text-[11px] opacity-80">
                    {{ file.ext }} · {{ formatSize(file.sizeBytes) }}
                  </div>
                </div>
              </template>
            </div>
            <div v-if="isEditing" class="message-edit-box">
              <textarea
                ref="textareaRef"
                v-model="draftContent"
                class="message-edit-input"
                rows="4"
                @keydown="handleEditKeydown"
              />
              <div class="message-edit-actions">
                <button type="button" class="message-action-btn message-action-btn--text" :title="t('cancel')" @click="cancelEdit">
                  <MdiIcon :path="mdiClose" :size="14" />
                  <span>{{ t('cancel') }}</span>
                </button>
                <button type="button" class="message-action-btn message-action-btn--primary" :disabled="!canSendEdit" :title="t('send')" @click="submitEdit">
                  <MdiIcon :path="mdiSend" :size="14" />
                  <span>{{ t('send') }}</span>
                </button>
              </div>
            </div>
            <template v-else-if="item.content !== ''">
              <div
                :id="userMessageContentId"
                class="user-message-body"
                :class="{ 'user-message-body--collapsed': isCollapsed }"
                :style="isCollapsed ? { maxHeight: `${USER_MESSAGE_COLLAPSED_MAX_HEIGHT_PX}px` } : undefined"
              >
                <div ref="userMessageContentRef" class="user-message-content">{{ item.content }}</div>
              </div>
              <button
                v-if="isCollapsible"
                type="button"
                class="user-message-toggle"
                :aria-expanded="isExpanded"
                :aria-controls="userMessageContentId"
                :disabled="isBubbleAnimating"
                @click="toggleUserMessage"
              >
                <span>{{ t(isExpanded ? 'collapseMessage' : 'expandMessage') }}</span>
                <MdiIcon :path="isExpanded ? mdiChevronUp : mdiChevronDown" :size="16" />
              </button>
            </template>
            <div v-else class="user-message-content user-message-content--empty" />
          </div>
        </template>
      </div>
      <div
        v-if="item.role === 'user' && !isEditing"
        class="user-message-actions"
        :class="isBubbleContentHidden ? 'user-message-actions--hidden' : ''"
      >
        <time v-if="messageTime" class="message-timestamp" :datetime="item.createdAt" :title="messageTime.full">{{ messageTime.label }}</time>
        <div class="user-message-action-buttons">
          <button type="button" class="message-action-icon" :title="t('copyMessage')" @click="copyMessage">
            <MdiIcon :path="mdiContentCopy" :size="14" />
          </button>
          <button v-if="canEdit" type="button" class="message-action-icon" :disabled="isBubbleAnimating" :title="t('editMessage')" @click="startEdit">
            <MdiIcon :path="mdiPencilOutline" :size="14" />
          </button>
        </div>
      </div>
      <div v-else-if="item.role === 'assistant' && messageTime && !ctx.isEmptyPlaceholder(item.id)" class="assistant-message-meta">
        <time class="message-timestamp" :datetime="item.createdAt" :title="messageTime.full">{{ messageTime.label }}</time>
      </div>
    </div>
  </div>
</template>

<style scoped>
.user-message-item {
  margin-block: 2px 8px;
}

.user-message-shell,
.assistant-message-shell {
  position: relative;
}

.user-bubble {
  position: relative;
  overflow: hidden;
  transform-origin: top right;
  border: 1px solid var(--user-bubble-border);
  transition:
    color 0.25s cubic-bezier(0.22, 1, 0.36, 1),
    border-color 0.25s cubic-bezier(0.22, 1, 0.36, 1),
    box-shadow 0.25s cubic-bezier(0.22, 1, 0.36, 1);
}

.user-bubble::before {
  content: '';
  position: absolute;
  inset: 0;
  z-index: 0;
  pointer-events: none;
  background: var(--bg-main);
  opacity: 0;
  transition: opacity 0.25s cubic-bezier(0.22, 1, 0.36, 1);
}

.user-bubble--editing::before {
  opacity: 1;
}

.user-bubble--animating {
  overflow: hidden;
}

.user-bubble-content {
  position: relative;
  z-index: 1;
  opacity: 1;
  transition: opacity 0.14s ease;
}

.user-bubble-content--hidden {
  opacity: 0;
  pointer-events: none;
}

.user-message-body--collapsed {
  position: relative;
  overflow: hidden;
}

.user-message-body--collapsed::after {
  content: '';
  position: absolute;
  inset: auto 0 0;
  height: 2rem;
  background: linear-gradient(to bottom, transparent, var(--user-bubble-bg));
  pointer-events: none;
}

.user-message-toggle {
  display: flex;
  align-items: center;
  gap: 4px;
  min-height: 26px;
  margin-top: 4px;
  padding: 0 6px;
  border-radius: 6px;
  color: var(--text-secondary);
  font-size: 12px;
  cursor: pointer;
}

.user-message-toggle:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.user-message-toggle:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 1px;
}

.user-message-toggle:disabled {
  cursor: default;
}

.user-message-shell--editing {
  width: 100%;
}

.user-message-shell--actions {
  padding-bottom: 0;
}

.user-message-shell--actions::after {
  content: '';
  position: absolute;
  top: 100%;
  right: 0;
  width: min(100%, 180px);
  height: 26px;
  pointer-events: auto;
}

.user-message-actions {
  position: absolute;
  top: calc(100% + 5px);
  right: 2px;
  z-index: 1;
  display: flex;
  align-items: center;
  gap: 8px;
  width: max-content;
  height: 16px;
  opacity: 0;
  pointer-events: none;
  transition: opacity 0.22s ease;
}

.user-message-action-buttons {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 16px;
}

.message-timestamp {
  font-size: 11px;
  line-height: 16px;
  color: var(--text-muted);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  user-select: none;
  letter-spacing: 0.01em;
}

.user-message-actions .message-timestamp {
  display: inline-flex;
  align-items: center;
  height: 16px;
  line-height: 1;
}

.assistant-message-meta {
  position: absolute;
  top: calc(100% + 4px);
  left: 0;
  pointer-events: none;
  opacity: 0;
  transition: opacity 0.2s ease;
}

.assistant-message-shell:hover .assistant-message-meta,
.assistant-message-shell:focus-within .assistant-message-meta {
  opacity: 1;
}

.assistant-message-meta .message-timestamp {
  /* Extend the hover target across the gap so the native title stays reachable. */
  display: block;
  margin-top: -4px;
  padding-top: 4px;
}

.assistant-message-shell:hover .message-timestamp,
.assistant-message-shell:focus-within .message-timestamp {
  pointer-events: auto;
}

.user-message-shell:hover .user-message-actions,
.user-message-shell:focus-within .user-message-actions {
  opacity: 1;
  pointer-events: auto;
}

.user-message-actions--hidden,
.user-message-shell:hover .user-message-actions--hidden,
.user-message-shell:focus-within .user-message-actions--hidden {
  opacity: 0;
  pointer-events: none;
}

@media (hover: none), (pointer: coarse) {
  .user-message-actions {
    opacity: 1;
    pointer-events: auto;
  }

  .user-message-actions--hidden {
    opacity: 0;
    pointer-events: none;
  }

  .assistant-message-meta {
    opacity: 0.72;
  }
}

.message-action-icon,
.message-action-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 0;
  background: color-mix(in srgb, var(--bg-main) 88%, transparent);
  color: var(--text-secondary);
  transition: all 0.15s ease;
  cursor: pointer;
}

.message-action-icon {
  width: 16px;
  height: 16px;
  line-height: 0;
  padding: 0;
  border-radius: 0;
  background: transparent;
}

.message-action-icon :deep(svg) {
  display: block;
}

.message-action-icon:hover {
  color: var(--color-primary);
  background: transparent;
}

.message-action-btn:hover:not(:disabled) {
  color: var(--color-primary);
  background: color-mix(in srgb, var(--color-primary) 8%, var(--bg-main));
}

.message-edit-box {
  display: flex;
  flex-direction: column;
  width: 100%;
  min-height: 50px;
}

.user-bubble--editing {
  color: var(--text-primary);
  border-color: var(--sb-brand);
  box-shadow: var(--focus-ring-shadow);
}

.user-bubble--focused {
  border-color: var(--sb-brand);
  box-shadow: 0 0 0 1px var(--sb-brand), 0 0 0 4px var(--primary-alpha-12);
}

:global(.dark) .user-bubble--focused {
  box-shadow: 0 0 0 1px var(--sb-brand), 0 0 0 4px var(--primary-alpha-18);
}

.message-edit-input {
  width: 100%;
  min-height: 50px;
  resize: none;
  border: 0;
  border-radius: 0;
  background: transparent;
  color: inherit;
  padding: 0;
  outline: none;
  line-height: 1.6;
  display: block;
  flex: 1 1 auto;
}

.message-edit-input:focus {
  box-shadow: none;
}

.message-edit-actions {
  display: flex;
  justify-content: flex-end;
  gap: 6px;
  margin-top: 8px;
}

.message-action-btn {
  gap: 4px;
  min-height: 26px;
  border-radius: 6px;
  padding: 0 9px;
  font-size: 12px;
}

.message-action-btn--primary {
  background: var(--color-primary);
  color: #fff;
}

.user-bubble--editing .message-action-btn {
  background: var(--bg-subtle);
  color: var(--text-secondary);
  border: 1px solid var(--border-default);
}

.user-bubble--editing .message-action-btn:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.user-bubble--editing .message-action-btn--primary {
  background: var(--color-primary);
  color: #fff;
  border-color: transparent;
}

.user-bubble--editing .message-action-btn--primary:hover:not(:disabled) {
  background: var(--color-primary-hover);
  color: #fff;
}

.message-action-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

:global(.dark) .user-bubble--editing {
  color: var(--text-primary);
  border-color: var(--sb-brand);
  box-shadow: var(--focus-ring-shadow);
}

:global(.dark) .user-bubble::before {
  background: var(--bg-elevated);
}

:global(.dark) .user-bubble--editing .message-action-btn {
  background: var(--bg-subtle);
  color: var(--text-secondary);
  border-color: var(--border-default);
}

:global(.dark) .user-bubble--editing .message-action-btn:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

:global(.dark) .user-bubble--editing .message-action-btn--primary {
  background: var(--color-primary);
  color: #fff;
  border-color: transparent;
}

:global(.dark) .user-bubble--editing .message-action-btn--primary:hover:not(:disabled) {
  background: var(--color-primary-hover);
  color: #fff;
}

@media (prefers-reduced-motion: reduce) {
  .user-bubble,
  .user-message-actions,
  .assistant-message-meta {
    transition: none;
  }
}
</style>
