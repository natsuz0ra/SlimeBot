<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ToolCallItem } from '@/api/chat'
import type { ToolTimelineEntry } from '@/types/chat'
import ToolExecutionDetailDialog from '@/components/chat/ToolExecutionDetailDialog.vue'
import AppDialog from '@/components/ui/AppDialog.vue'
import { getShortcutHelpItems } from '@/utils/shortcuts'
import { useShortcutSettings } from '@/composables/useShortcutSettings'

const props = defineProps<{
  renameVisible: boolean
  renameValue: string
  deleteConfirmVisible: boolean
  toolDetailVisible: boolean
  toolDetailDialogWidth: string
  toolDetailItems: ToolCallItem[]
  toolDetailToolTimeline: ToolTimelineEntry[]
  shortcutsHelpVisible?: boolean
  voiceShortcut?: string
  isMac?: boolean
  isDesktop?: boolean
}>()

const emit = defineEmits<{
  'update:renameVisible': [value: boolean]
  'update:renameValue': [value: string]
  confirmRename: []
  'update:deleteConfirmVisible': [value: boolean]
  confirmDeleteSession: []
  'update:toolDetailVisible': [value: boolean]
  approveToolCall: [toolCallId: string]
  rejectToolCall: [toolCallId: string]
  'update:shortcutsHelpVisible': [value: boolean]
}>()

const { t } = useI18n()
const { shortcutOverrides } = useShortcutSettings()
const shortcutHelpItems = computed(() => getShortcutHelpItems(Boolean(props.isMac), Boolean(props.isDesktop), props.voiceShortcut, shortcutOverrides.value))

</script>

<template>
  <AppDialog
    :visible="renameVisible"
    :title="t('rename')"
    :confirm-text="t('confirm')"
    :cancel-text="t('cancel')"
    width="360px"
    @update:visible="emit('update:renameVisible', $event)"
    @confirm="emit('confirmRename')"
  >
    <input
      :value="renameValue"
      type="text"
      class="w-full px-3 py-2.5 text-sm rounded-xl outline-none transition-all duration-150 dialog-input focus-ring"
      @input="emit('update:renameValue', ($event.target as HTMLInputElement).value)"
      @keydown.enter="emit('confirmRename')"
    />
  </AppDialog>

  <AppDialog
    :visible="deleteConfirmVisible"
    :title="t('delete')"
    :confirm-text="t('confirm')"
    :cancel-text="t('cancel')"
    :confirm-danger="true"
    width="360px"
    @update:visible="emit('update:deleteConfirmVisible', $event)"
    @confirm="emit('confirmDeleteSession')"
  >
    <p class="sb-text-primary text-sm leading-relaxed">{{ t('confirmDelete') }}</p>
  </AppDialog>

  <ToolExecutionDetailDialog
    :visible="toolDetailVisible"
    :width="toolDetailDialogWidth"
    :items="toolDetailItems"
    :tool-timeline="toolDetailToolTimeline"
    @update:visible="emit('update:toolDetailVisible', $event)"
    @approve="emit('approveToolCall', $event)"
    @reject="emit('rejectToolCall', $event)"
  />

  <AppDialog
    :visible="Boolean(shortcutsHelpVisible)"
    :title="t('shortcutsTitle')"
    width="420px"
    hide-footer
    @update:visible="emit('update:shortcutsHelpVisible', $event)"
  >
    <div class="shortcuts-list">
      <div v-for="item in shortcutHelpItems" :key="item.action" class="shortcut-row">
        <span class="shortcut-label">{{ t(item.labelKey) }}</span>
        <kbd class="shortcut-kbd">{{ item.keys }}</kbd>
      </div>
    </div>
  </AppDialog>
</template>

<style scoped>
.shortcut-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 12px;
  min-block-size: 50px;
  padding: 7px 2px;
  font-size: 13px;
  line-height: 17px;
  border-bottom: 1px solid transparent;
}

.shortcut-row:not(:last-child) {
  border-bottom-color: var(--card-border);
}

.shortcut-label {
  color: var(--text-primary);
}

.shortcut-kbd {
  justify-self: end;
  padding: 3px 8px;
  border-radius: 6px;
  border: 1px solid var(--input-border);
  background: var(--primary-alpha-05);
  color: var(--text-secondary);
  font-family: inherit;
  font-size: 12px;
  font-weight: 600;
  line-height: 18px;
  white-space: nowrap;
}
</style>
