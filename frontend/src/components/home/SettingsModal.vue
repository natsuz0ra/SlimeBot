<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import AppDialog from '@/components/ui/AppDialog.vue'
import SettingsPanel from '@/components/settings/SettingsPanel.vue'
import type { SettingsTabKey } from '@/types/settings'

defineProps<{
  visible: boolean
  initialTab: SettingsTabKey
  focusedSkillId?: string
  workingDirectory?: string
  hasUpdateNotice: boolean
  markUpdateNoticeRead: () => void
}>()
const emit = defineEmits<{
  'update:visible': [visible: boolean]
  refreshModelOptions: []
  openSession: [sessionId: string]
}>()
const { t } = useI18n()
</script>

<template>
  <AppDialog :visible="visible" :title="t('settings')" width="880px" variant="settings" compact hide-footer
    @update:visible="emit('update:visible', $event)">
    <SettingsPanel
      :has-update-notice="hasUpdateNotice"
      :mark-update-notice-read="markUpdateNoticeRead"
      :initial-tab="initialTab"
      :focused-skill-id="focusedSkillId"
      :working-directory="workingDirectory"
      @llm-changed="emit('refreshModelOptions')"
      @open-session="emit('openSession', $event)"
    />
  </AppDialog>
</template>
