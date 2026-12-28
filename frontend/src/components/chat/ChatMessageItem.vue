<script setup lang="ts">
import {
  mdiAlert,
  mdiChevronDown,
  mdiChevronUp,
  mdiContentCopy,
  mdiFile,
  mdiFileCodeOutline,
  mdiFileDocumentOutline,
  mdiFileExcelOutline,
  mdiFileImageOutline,
  mdiMusic,
  mdiFolderZipOutline,
  mdiPencilOutline,
} from '@mdi/js'
import { computed, nextTick, ref, unref, useId, watch } from 'vue'
import { Clock, CornerUpLeft, Quote } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import type { MessageAttachmentItem, MessageItem } from '@/api/chat'
import MdiIcon from '@/components/ui/MdiIcon.vue'
import TruncationTooltip from '@/components/ui/TruncationTooltip.vue'
import AssistantMessageBody from '@/components/chat/AssistantMessageBody.vue'
import FileReferenceText from '@/components/chat/FileReferenceText.vue'
import UserMarkdown from '@/components/chat/UserMarkdown.vue'
import MessageImagePreviews from '@/components/chat/MessageImagePreviews.vue'
import { formatSize } from '@/utils/format'
import { formatMessageTime } from '@/utils/messageTime'
import { getUserMessageImages } from '@/utils/messageFileReferences'
import { resolveMarkdownImageSrc } from '@/utils/markdown'
import { hasMarkdownSyntax } from '@/utils/composerMarkdown'
import { parseUserMessageReplyReference } from '@/utils/composerReply'
import { useChatContext } from '@/composables/chat/useChatContext'
import { useToast } from '@/composables/useToast'
import { openImageLightbox } from '@/composables/useImageLightbox'
import { copyTextToClipboard } from '@/utils/clipboard'
import {
  isLikelyLongUserMessage,
  shouldCollapseUserMessageHeight,
  USER_MESSAGE_COLLAPSED_MAX_HEIGHT_PX,
} from '@/utils/userMessageCollapse'

const props = withDefaults(defineProps<{
  item: MessageItem
  animate?: boolean
  focused?: boolean
  searchActive?: boolean
  pendingSteering?: boolean
}>(), {
  animate: true,
})
defineSlots<{ steering?: (props: { messageId: string }) => unknown }>()

const ctx = useChatContext()
const { t } = useI18n()
const toast = useToast()
const messageItemRef = ref<HTMLElement | null>(null)
const userMessageContentRef = ref<HTMLElement | null>(null)
const userMessageContentId = useId()
const measuredCollapsible = ref<boolean | null>(null)
const isExpanded = ref(false)
// Preview URLs whose bytes are gone (deleted or changed on disk) fall back to the placeholder card.
const failedPreviewUrls = ref(new Set<string>())

function hasPreview(file: MessageAttachmentItem): boolean {
  return !!file.previewUrl && !failedPreviewUrls.value.has(file.previewUrl)
}

function markPreviewFailed(file: MessageAttachmentItem): void {
  if (!file.previewUrl || failedPreviewUrls.value.has(file.previewUrl)) return
  failedPreviewUrls.value = new Set(failedPreviewUrls.value).add(file.previewUrl)
}

function attachmentTooltip(file: MessageAttachmentItem): string {
  return file.path ? `${file.name}\n${file.path}` : file.name
}

const canEdit = computed(() => ctx.canEditUserMessage(props.item))
function handleReferencedFileClick(path: string) {
  const image = resolveMarkdownImageSrc(path, props.item.sessionId)
  if (image?.isLocal) {
    const fileName = path.split(/[\\/]/).pop() || path
    const probe = new Image()
    probe.onload = () => openImageLightbox({ src: image.src, alt: fileName, originalSrc: image.originalSrc })
    probe.onerror = () => toast.warning(t('messageImageUnavailable', { name: fileName }))
    probe.src = image.src
    return
  }
  ctx.openWorkspaceFile?.(path)
}
const openReferencedFile = computed(() =>
  typeof props.item.seq === 'number' && !ctx.isFailedUserMessage(props.item.id) ? handleReferencedFileClick : undefined,
)
const userMessage = computed(() => props.item.role === 'user'
  ? parseUserMessageReplyReference(props.item.content) : { reference: null, body: props.item.content })
const userMarkdown = computed(() => props.item.role === 'user' && hasMarkdownSyntax(userMessage.value.body))
const userImages = computed(() => getUserMessageImages(userMessage.value.body, props.item.sessionId, userMarkdown.value))
const isCollapsible = computed(() =>
  props.item.role === 'user' && userMessage.value.body !== ''
  && (measuredCollapsible.value ?? isLikelyLongUserMessage(userMessage.value.body)),
)
const isCollapsed = computed(() => isCollapsible.value && !isExpanded.value && !props.searchActive)
const messageTime = computed(() => formatMessageTime(props.item.createdAt))

function measureUserMessage() {
  const content = userMessageContentRef.value
  if (content?.clientWidth) {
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
  if (typeof ResizeObserver === 'undefined') {
    measureUserMessage()
    return
  }
  const observer = new ResizeObserver(([entry]) => {
    if (entry?.contentRect.width) {
      measuredCollapsible.value = shouldCollapseUserMessageHeight(Math.round(entry.contentRect.height))
    }
  })
  observer.observe(content)
  onCleanup(() => observer.disconnect())
}, { flush: 'post' })

watch(() => props.item.content, () => {
  if (typeof ResizeObserver === 'undefined') measureUserMessage()
}, { flush: 'post' })

async function toggleUserMessage() {
  if (!isCollapsible.value) return

  const item = messageItemRef.value
  const scroller = item?.closest<HTMLElement>('.messages-section, .coop-agent-conversation')
  const restoreTop = isExpanded.value && item && scroller && !scroller.classList.contains('is-following-bottom')
    && item.getBoundingClientRect().top < scroller.getBoundingClientRect().top
  isExpanded.value = !isExpanded.value
  if (!item || !scroller) return

  await nextTick()
  if (!item.isConnected) return
  if (restoreTop) {
    const offset = item.getBoundingClientRect().top - scroller.getBoundingClientRect().top
    if (offset < 0) scroller.scrollTop += offset - 24
  }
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
  const copied = await copyTextToClipboard(userMessage.value.body)
  if (copied) {
    toast.success(t('messageCopySuccess'))
  } else {
    toast.error(t('messageCopyFailed'))
  }
}

function onEditMessage() {
  if (!canEdit.value || unref(ctx.rollingBackMessage)) return
  void ctx.rollbackMessageForEdit(props.item.id)
}
</script>

<template>
  <div
    ref="messageItemRef"
    class="flex min-w-0"
    :class="[
      animate ? 'message-animate' : '',
      item.role === 'user' ? 'user-message-item flex-row-reverse gap-3' : 'assistant-message-item flex-row',
      item.role === 'user' && ctx.isFailedUserMessage(item.id)
        ? 'items-end'
        : 'items-start',
    ]"
  >
    <div
      v-if="item.role === 'user' && ctx.isFailedUserMessage(item.id)"
      class="failed-user-icon flex-shrink-0"
      v-tooltip="unref(ctx.sendBlockedOfflineText)"
    >
      <MdiIcon :path="mdiAlert" :size="15" />
    </div>

    <div
      class="min-w-0 flex flex-col text-sm leading-relaxed"
      :class="[
        item.role === 'user'
          ? 'user-message-shell user-message-shell--actions items-end max-w-[calc(100%-52px)]'
          : 'w-full',
        { 'assistant-message-shell': item.role === 'assistant' },
      ]"
    >
      <div
        class="min-w-0"
        :class="[
          item.role === 'user'
            ? [
                'user-bubble rounded-2xl rounded-tr-sm',
                focused ? 'user-bubble--focused' : '',
                'w-full px-4',
                item.attachments && item.attachments.length > 0 ? 'py-2.5' : 'py-2',
              ]
            : 'w-full',
        ]"
      >
        <AssistantMessageBody :search-active="searchActive" v-if="item.role === 'assistant'" :item="item">
          <template #steering="guidance"><slot name="steering" v-bind="guidance" /></template>
        </AssistantMessageBody>
        <template v-else>
          <div class="user-bubble-content">
            <button
              v-if="userMessage.reference"
              type="button"
              class="user-reply-card"
              v-tooltip="t('jumpToReferencedMessage')"
              @click="ctx.jumpToMessageById?.(userMessage.reference.messageId)"
            >
              <component :is="userMessage.reference.kind === 'reply' ? CornerUpLeft : Quote" :size="14" class="shrink-0" aria-hidden="true" />
              <strong class="shrink-0">{{ t(userMessage.reference.kind === 'reply' ? 'userMessageRepliedTo' : 'userMessageQuoted') }}</strong>
              <span class="min-w-0 truncate">{{ userMessage.reference.preview }}</span>
            </button>
            <div
              v-if="item.attachments && item.attachments.length > 0"
              class="user-attachments-row"
              :class="userMessage.body === '' ? 'user-attachments-row--solo' : ''"
            >
              <template
                v-for="(file, idx) in item.attachments"
                :key="`${file.name}-${idx}`"
              >
                <button
                  v-if="hasPreview(file)"
                  type="button"
                  class="user-attachment-image-btn"
                  data-file-menu="true"
                  :data-file-path="file.path"
                  :data-file-name="file.name"
                  :data-file-preview-url="file.previewUrl"
                  v-tooltip="attachmentTooltip(file)"
                  :aria-label="file.name"
                  @click="openImageLightbox({ src: file.previewUrl!, alt: file.name })"
                >
                  <img :src="file.previewUrl" :alt="file.name" class="user-attachment-image" loading="lazy" @error="markPreviewFailed(file)" />
                </button>
                <div
                  v-else
                  class="user-attachment-card"
                  data-file-menu="true"
                  :data-file-path="file.path"
                  :data-file-name="file.name"
                  v-tooltip="attachmentTooltip(file)"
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
            <template v-if="userMessage.body !== ''">
              <div
                :id="userMessageContentId"
                class="user-message-body"
                :class="{ 'user-message-body--collapsed': isCollapsed }"
                :style="isCollapsed ? { maxHeight: `${USER_MESSAGE_COLLAPSED_MAX_HEIGHT_PX}px` } : undefined"
              >
                <div :key="item.id" ref="userMessageContentRef" class="user-message-content">
                  <UserMarkdown
                    v-if="userMarkdown"
                    :content="userMessage.body"
                    :session-id="item.sessionId"
                    :open-file="openReferencedFile"
                  />
                  <FileReferenceText v-else :content="userMessage.body" :open-file="openReferencedFile" />
                </div>
              </div>
              <button
                v-if="isCollapsible && !searchActive"
                type="button"
                class="user-message-toggle"
                :aria-expanded="!isCollapsed"
                :aria-controls="userMessageContentId"
                @click="toggleUserMessage"
              >
                <span>{{ t(isCollapsed ? 'expandMessage' : 'collapseMessage') }}</span>
                <MdiIcon :path="isExpanded ? mdiChevronUp : mdiChevronDown" :size="16" />
              </button>
            </template>
            <div v-else class="user-message-content user-message-content--empty" />
            <MessageImagePreviews :key="item.id" :images="userImages" />
          </div>
        </template>
      </div>
      <div v-if="item.role === 'user' && pendingSteering" class="user-message-steering-status" role="status">
        <Clock :size="12" class="shrink-0" aria-hidden="true" />
        <span>{{ t('steerPending') }}</span>
      </div>
      <div v-if="item.role === 'user'" class="user-message-actions">
        <time v-if="messageTime" class="message-timestamp" :datetime="item.createdAt" v-tooltip="messageTime.full">{{ messageTime.label }}</time>
        <div class="user-message-action-buttons">
          <button type="button" class="message-action-icon" v-tooltip="t('copyMessage')" :aria-label="t('copyMessage')" @click="copyMessage">
            <MdiIcon :path="mdiContentCopy" :size="14" />
          </button>
          <button v-if="canEdit" type="button" class="message-action-icon" :disabled="unref(ctx.rollingBackMessage)" v-tooltip="t('editMessage')" :aria-label="t('editMessage')" @click="onEditMessage">
            <MdiIcon :path="mdiPencilOutline" :size="14" />
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.user-message-item {
  margin-block: 2px 18px;
}

:global(.steering-message) .user-message-item {
  margin-bottom: 8px;
}

.assistant-message-item {
  margin-bottom: 8px;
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

.user-bubble :deep(.bubble-markdown) {
  white-space: normal;
}

.user-reply-card {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  min-width: 0;
  margin-bottom: 5px;
  padding: 4px 8px;
  border: 1px solid var(--user-bubble-border);
  border-inline-start: 2px solid var(--primary-alpha-40);
  border-radius: 6px;
  background: color-mix(in srgb, var(--bg-main) 45%, transparent);
  color: var(--text-secondary);
  font-size: 12px;
  text-align: start;
  cursor: pointer;
}

.user-reply-card:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.user-reply-card:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 1px;
}

.user-message-content {
  display: flow-root;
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

.user-message-shell--actions {
  padding-bottom: 0;
}

.user-message-shell--actions::after {
  content: '';
  position: absolute;
  top: 100%;
  right: 0;
  width: min(100%, 180px);
  height: 30px;
  pointer-events: auto;
}

.user-message-steering-status {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  margin-top: 4px;
  padding-inline: 4px;
  color: var(--text-secondary);
  font-size: 11px;
  line-height: 1;
  user-select: none;
}

.user-message-steering-status svg {
  display: block;
}

.user-message-steering-status span {
  padding-top: 1px;
}

.user-message-actions {
  position: absolute;
  top: calc(100% + 4px);
  right: 0;
  z-index: 1;
  display: flex;
  align-items: center;
  gap: 8px;
  width: max-content;
  height: 26px;
  opacity: 0;
  pointer-events: none;
  transition: opacity 0.2s ease;
}

.user-message-action-buttons {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  height: 26px;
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
  height: 26px;
  line-height: 1;
}

.user-message-shell:hover .user-message-actions,
.user-message-shell:focus-within .user-message-actions {
  opacity: 1;
  pointer-events: auto;
}

@media (hover: none), (pointer: coarse) {
  .user-message-actions {
    opacity: 1;
    pointer-events: auto;
  }
}

.message-action-icon {
  display: grid;
  place-items: center;
  width: 26px;
  height: 26px;
  line-height: 0;
  padding: 0;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--text-muted);
  transition: background-color 0.15s ease, color 0.15s ease;
  cursor: pointer;
}

.message-action-icon :deep(svg) {
  display: block;
}

.message-action-icon:not(:disabled):is(:hover, :focus-visible) {
  color: var(--text-primary);
  background: var(--bg-hover);
}

.message-action-icon:disabled {
  opacity: 0.45;
  cursor: default;
}

.user-bubble--focused {
  border-color: var(--sb-brand);
  box-shadow: 0 0 0 1px var(--sb-brand), 0 0 0 4px var(--primary-alpha-12);
}

:global(.dark) .user-bubble--focused {
  box-shadow: 0 0 0 1px var(--sb-brand), 0 0 0 4px var(--primary-alpha-18);
}

@media (prefers-reduced-motion: reduce) {
  .user-bubble,
  .user-message-actions {
    transition: none;
  }
}
</style>
