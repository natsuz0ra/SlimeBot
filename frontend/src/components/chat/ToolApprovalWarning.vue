<script setup lang="ts">
import { mdiAlertOutline } from '@mdi/js'
import { useI18n } from 'vue-i18n'
import type { ToolCallItem } from '@/api/chat'
import MdiIcon from '@/components/ui/MdiIcon.vue'

defineProps<{ item: ToolCallItem }>()
const { t } = useI18n()
</script>

<template>
  <aside
    v-if="item.reviewStatus === 'needs_user' && item.reviewReason?.trim()"
    role="alert"
    class="approval-warning"
    :class="{ severe: item.reviewRisk === 'high' || item.reviewRisk === 'critical' }"
  >
    <div class="warning-title">
      <MdiIcon :path="mdiAlertOutline" :size="16" />
      <strong>{{ t('toolReviewEscalated') }}</strong>
      <span v-if="item.reviewRisk" class="risk" :aria-label="t('toolReviewRisk', { risk: item.reviewRisk })">
        {{ item.reviewRisk }}
      </span>
    </div>
    <p>{{ item.reviewReason }}</p>
  </aside>
</template>

<style scoped>
.approval-warning {
  --accent: var(--tool-pending-text);
  margin-top: 8px;
  padding: 8px 10px;
  border-inline-start: 3px solid var(--accent);
  border-radius: 6px;
  background: var(--warning-alpha-12);
  font-size: 13px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}
.severe {
  --accent: var(--tool-error-text);
  background: var(--tool-error-bg);
}
.warning-title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  color: var(--accent);
}
.risk {
  border: 1px solid currentColor;
  border-radius: 999px;
  padding: 0 6px;
  font-size: 11px;
  font-weight: 600;
}
.approval-warning p {
  margin: 3px 0 0;
  white-space: pre-wrap;
}
</style>
