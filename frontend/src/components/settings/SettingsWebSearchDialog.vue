<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import AppDialog from '@/components/ui/AppDialog.vue'
import AppPasswordInput from '@/components/ui/AppPasswordInput.vue'
import AppSelect, { type SelectOption } from '@/components/ui/AppSelect.vue'
import type { WebSearchBackend, WebSearchMode, WebSearchProvider, WebSearchStatus } from '@/types/settings'

const props = defineProps<{ saving: boolean; status?: WebSearchStatus }>()
const visible = defineModel<boolean>('visible', { required: true })
const mode = defineModel<WebSearchMode>('mode', { required: true })
const provider = defineModel<WebSearchProvider>('provider', { required: true })
const apiKeys = defineModel<Record<WebSearchBackend, string>>('apiKeys', { required: true })
const emit = defineEmits<{ save: [] }>()

const { t } = useI18n()
const modes: WebSearchMode[] = ['auto', 'tool_only', 'off']
const backends: WebSearchBackend[] = ['tavily', 'deepseek', 'zhipu', 'kimi']
const providerOptions = computed<SelectOption[]>(() => [
  { value: 'auto', label: t('webSearchProvider_auto') },
  ...backends.map(backend => ({ value: backend, label: t(`webSearchProvider_${backend}`) })),
])

const backendRows = computed(() => backends.map((backend) => {
  const saved = props.status?.availableProviders.find(item => item.provider === backend)
  const dedicated = (apiKeys.value[backend] ?? '').trim() !== ''
  const modelKey = saved?.hasModelKey ?? false
  const placeholder = backend === 'tavily'
    ? 'tvly-…'
    : modelKey
      ? t('webSearchReuseModelPlaceholder')
      : t('webSearchKeyPlaceholder', { backend: t(`webSearchProvider_${backend}`) })
  return {
    backend,
    dedicated,
    modelKey,
    ready: dedicated || modelKey,
    placeholder,
  }
}))

function updateProvider(value: string) {
  provider.value = value as WebSearchProvider
}

function updateKey(backend: WebSearchBackend, value: string) {
  apiKeys.value[backend] = value
}
</script>

<template>
  <AppDialog
    v-model:visible="visible"
    :title="t('webSearchSetting')"
    :confirm-loading="saving"
    :close-on-mask="!saving"
    :close-on-esc="!saving"
    width="500px"
    @confirm="emit('save')"
  >
    <div class="web-search-settings">
      <fieldset class="web-search-modes" :disabled="saving">
        <legend class="web-search-label">{{ t('webSearchMode') }}</legend>
        <label v-for="option in modes" :key="option" class="web-search-mode" :class="{ selected: mode === option }">
          <input v-model="mode" type="radio" name="web-search-mode" :value="option">
          <span>
            <span class="web-search-mode-title">{{ t(`webSearchMode_${option}`) }}</span>
            <span class="web-search-help">{{ t(`webSearchModeHint_${option}`) }}</span>
          </span>
        </label>
      </fieldset>

      <div class="web-search-field">
        <span class="web-search-label">{{ t('webSearchFallbackProvider') }}</span>
        <AppSelect
          :model-value="provider"
          :options="providerOptions"
          :disabled="saving"
          :aria-label="t('webSearchFallbackProvider')"
          size="md"
          block
          @update:model-value="updateProvider"
        />
        <p class="web-search-help">{{ t('webSearchKeyAutoHint') }}</p>
      </div>

      <div class="web-search-field">
        <span class="web-search-label">{{ t('webSearchDedicatedKeys') }}</span>
        <div class="web-search-key-list" :aria-label="t('webSearchBackendStatus')">
          <div
            v-for="row in backendRows"
            :key="row.backend"
            class="web-search-key-row"
            :class="{ active: provider === row.backend }"
          >
            <div class="web-search-key-header">
              <label :for="`settings-web-search-key-${row.backend}`" class="web-search-key-name">
                {{ t(`webSearchProvider_${row.backend}`) }}
              </label>
              <span class="web-search-key-badge" :class="{ ready: row.ready }">
                <span class="web-search-status-dot" aria-hidden="true" />
                <span class="control-label">{{ t(row.dedicated ? 'webSearchKeyDedicated' : row.modelKey ? 'webSearchKeyReused' : 'webSearchKeyMissing') }}</span>
              </span>
            </div>
            <AppPasswordInput
              :id="`settings-web-search-key-${row.backend}`"
              :model-value="apiKeys[row.backend] ?? ''"
              :placeholder="row.placeholder"
              :disabled="saving"
              @update:model-value="updateKey(row.backend, $event)"
            />
          </div>
        </div>
      </div>
    </div>
  </AppDialog>
</template>

<style scoped>
.web-search-settings {
  display: grid;
  gap: 16px;
}

.web-search-modes,
.web-search-field {
  min-width: 0;
  display: grid;
  gap: 7px;
}

.web-search-modes {
  border: 0;
  padding: 0;
  margin: 0;
}

.web-search-modes legend { margin-bottom: 7px; }

.web-search-label,
.web-search-mode-title {
  color: var(--text-primary);
  font-size: 13px;
  font-weight: 600;
}

.web-search-mode {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  align-items: start;
  gap: 9px;
  padding: 8px 10px;
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
  cursor: pointer;
}

.web-search-mode:hover { background: var(--bg-hover); }

.web-search-mode.selected {
  border-color: var(--primary-alpha-35, var(--primary-alpha-20));
  background: var(--primary-alpha-08);
}

.web-search-mode:focus-within {
  outline: 2px solid var(--focus-ring);
  outline-offset: 2px;
}

.web-search-mode input { margin-top: 3px; accent-color: var(--sb-brand); }
.web-search-mode-title, .web-search-help { display: block; }

.web-search-help {
  color: var(--text-secondary);
  font-size: 12px;
  line-height: 1.45;
  text-wrap: pretty;
}

.web-search-key-list {
  display: grid;
  gap: 8px;
}

.web-search-key-row {
  display: grid;
  gap: 6px;
  padding: 8px 10px;
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
  background: var(--bg-subtle);
}

.web-search-key-row.active {
  border-color: var(--primary-alpha-35, var(--primary-alpha-20));
}

.web-search-key-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.web-search-key-name {
  color: var(--text-primary);
  font-size: 12px;
  font-weight: 600;
}

.web-search-key-badge {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 7px;
  border: 1px solid var(--border-subtle);
  border-radius: 999px;
  color: var(--text-secondary);
  font-size: 11px;
  line-height: 1.25;
}

.web-search-key-badge.ready {
  background: var(--primary-alpha-08);
  color: var(--text-primary);
}

.web-search-status-dot {
  width: 5px;
  height: 5px;
  border-radius: 999px;
  background: var(--text-muted);
}

.web-search-key-badge.ready .web-search-status-dot { background: var(--sb-brand); }
</style>
