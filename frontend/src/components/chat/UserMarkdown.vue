<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useMarkdownCodeCopy } from '@/composables/chat/useMarkdownCodeCopy'
import { renderMarkdown } from '@/utils/markdown'

const props = defineProps<{
  content: string
  sessionId?: string
  openFile?: (path: string) => void
}>()
const { handleMarkdownClick, handleMarkdownLoad, handleMarkdownError } = useMarkdownCodeCopy()
const { t } = useI18n()
const html = computed(() => renderMarkdown(props.content, {
  codeCopyButton: true,
  codeCopyLabel: t('copyMarkdownCode'),
  sessionId: props.sessionId,
  fileReferences: props.openFile ? 'clickable' : 'static',
}))

function onClick(event: MouseEvent) {
  const file = event.target instanceof Element
    ? event.target.closest<HTMLButtonElement>('button[data-message-file-path]')
    : null
  if (file?.dataset.messageFilePath) {
    props.openFile?.(file.dataset.messageFilePath)
    return
  }
  void handleMarkdownClick(event)
}
</script>

<template>
  <div class="bubble-markdown user-markdown" v-html="html" @click="onClick" @load.capture="handleMarkdownLoad" @error.capture="handleMarkdownError" />
</template>
