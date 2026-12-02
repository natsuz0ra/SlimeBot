<script setup lang="ts">
import { computed, useId } from 'vue'
import { ChevronRight, LoaderCircle, Terminal, TriangleAlert, Wrench } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import type { ToolCallItem } from '@/api/chat'
import { useChatContext } from '@/composables/chat/useChatContext'
import { summarizeReplyTools } from '@/utils/replyActivity'
import { buildLightweightToolGroupSummary } from '@/utils/toolDisplay'
import ToolCallInline from '@/components/chat/ToolCallInline.vue'

const props = defineProps<{ messageId: string; items: ToolCallItem[]; expanded: boolean; needsApproval: boolean }>()
const emit = defineEmits<{ toggle: [] }>()
const ctx = useChatContext()
const { t, locale } = useI18n()
const id = useId()

const pending = computed(() => props.items.some(tool => tool.status === 'pending' || tool.status === 'reviewing' || tool.status === 'executing'))
const hasFailure = computed(() => props.items.some(tool => tool.status === 'error' || tool.status === 'rejected'))
const expanded = computed(() => props.expanded || props.needsApproval)
const counts = computed(() => summarizeReplyTools(props.items))
const summary = computed(() => {
  const { commands, edits, other, lightweight } = counts.value
  const parts: string[] = []
  if (commands) parts.push(t(pending.value ? 'replyToolCommands' : 'replyToolCommandsRan', commands))
  if (edits) parts.push(t('replyToolEdits', edits))
  if (lightweight.length) parts.push(buildLightweightToolGroupSummary(lightweight, locale.value.startsWith('zh') ? 'zh' : 'en'))
  if (other) parts.push(t('replyToolCalls', other))
  return parts.join(' · ')
})
</script>

<template>
  <section class="reply-tool-segment" :class="{ 'reply-tool-segment--expanded': expanded }">
    <button type="button" class="reply-tool-segment-summary" :id="`${id}-label`" :aria-controls="expanded ? id : undefined"
      :aria-expanded="expanded" :aria-disabled="needsApproval || undefined" @click="!needsApproval && emit('toggle')">
      <component :is="counts.commands ? Terminal : Wrench" :size="13" aria-hidden="true" />
      <span class="reply-tool-segment-title" :title="summary">{{ summary }}</span>
      <span v-if="needsApproval" class="reply-tool-state reply-tool-state--approval">{{ t('toolWaitingApproval') }}</span>
      <LoaderCircle v-else-if="pending" class="reply-tool-running" :size="13" :aria-label="t('toolCallExecuting')" />
      <TriangleAlert v-else-if="hasFailure" class="reply-tool-failed" :size="13" :aria-label="t('replyToolIssues')" />
      <ChevronRight class="reply-tool-segment-chevron" :size="13" aria-hidden="true" />
    </button>
    <div v-if="expanded" :id="id" class="reply-tool-segment-scroll sb-scrollbar" data-reply-tool-scroll role="region" :aria-labelledby="`${id}-label`" tabindex="0">
      <ToolCallInline v-for="item in items" :key="item.toolCallId" :message-id="messageId" :item="item"
        :nested-tools="ctx.getSubagentChildTools(messageId, item.toolCallId)"
        @approve="ctx.approveToolCall($event, true)" @reject="ctx.approveToolCall($event, false)" />
    </div>
  </section>
</template>

<style scoped>
.reply-tool-segment { min-width: 0; border-radius: 6px; color: var(--text-muted); }
.reply-tool-segment--expanded { background: var(--bg-subtle); }
.reply-tool-segment-summary { display: flex; align-items: center; gap: 6px; width: 100%; min-height: 24px; padding: 3px 6px; border-radius: 6px; text-align: left; font-size: 12px; line-height: 1.25; cursor: pointer; }
.reply-tool-segment-summary:hover { color: var(--text-primary); background: var(--bg-hover); }
.reply-tool-segment-summary[aria-disabled='true'] { cursor: default; }
.reply-tool-segment-summary:focus-visible, .reply-tool-segment-scroll:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: -2px; }
.reply-tool-segment-summary svg { flex-shrink: 0; }
.reply-tool-segment-title { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.reply-tool-state { flex-shrink: 0; font-size: 11px; }
.reply-tool-state--approval { color: var(--tool-pending-text); }
.reply-tool-failed { color: var(--tool-error-text); }
.reply-tool-running { color: var(--sb-brand); animation: spin 1s linear infinite; }
.reply-tool-segment-chevron { transition: transform 150ms ease; }
.reply-tool-segment--expanded .reply-tool-segment-chevron { transform: rotate(90deg); }
.reply-tool-segment-scroll { display: flex; flex-direction: column; gap: 4px; max-height: min(360px, 44dvh); overflow: auto; padding: 3px 6px 6px; scrollbar-gutter: stable; }
@media (prefers-reduced-motion: reduce) {
  .reply-tool-running { animation: none; }
  .reply-tool-segment-chevron { transition: none; }
}
</style>
