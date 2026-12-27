<script setup lang="ts">
import { Check, Loader2 } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import type { ContextCompactionState } from '@/utils/contextCompactionTimeline'

defineProps<{ state: ContextCompactionState }>()
const { t } = useI18n()
</script>

<template>
  <div class="context-compaction-activity" role="status">
    <span class="context-compaction-label">
      <Loader2 v-if="state === 'compacting'" :size="14" class="animate-spin-icon" aria-hidden="true" />
      <Check v-else :size="14" aria-hidden="true" />
      {{ t(state === 'compacting' ? 'contextCompactingActivity' : 'contextCompactedActivity') }}
    </span>
  </div>
</template>

<style scoped>
.context-compaction-activity {
  display: flex;
  align-items: center;
  gap: 12px;
}
.context-compaction-activity::before, .context-compaction-activity::after {
  content: '';
  flex: 1;
  border-top: 1px solid var(--border-subtle);
}
.context-compaction-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  color: var(--text-secondary);
  font-size: 12px;
  text-align: center;
  overflow-wrap: anywhere;
}
.context-compaction-label svg { flex-shrink: 0; }
</style>
