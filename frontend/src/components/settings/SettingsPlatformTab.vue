<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Plus, Trash2 } from 'lucide-vue-next'
import AppSelect from '@/components/ui/AppSelect.vue'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import PlatformIcon from '@/components/ui/PlatformIcon.vue'
import ToggleSwitch from '@/components/ui/ToggleSwitch.vue'
import type { SelectOption } from '@/components/ui/AppSelect.vue'
import type { ApprovalMode, MessagePlatformConfig, MessagePlatformSpec, MessagePlatformTestResult, ThinkingLevel } from '@/types/settings'
import { getPlatformTransport, parsePlatformAuthConfig } from '@/utils/messagePlatformForm'

const props = defineProps<{
  messagePlatformDefaultModel: string
  messagePlatformModelOptions: SelectOption[]
  messagePlatformThinkingLevel: ThinkingLevel
  messagePlatformThinkingOptions: SelectOption[]
  messagePlatformThinkingStatus: string
  messagePlatformApprovalMode: ApprovalMode
  messagePlatformApprovalOptions: SelectOption[]
  llmRowsEmpty: boolean
  platforms: MessagePlatformConfig[]
  catalog: MessagePlatformSpec[]
  loading: boolean
  failed: boolean
  mutating: boolean
  tests: Record<string, MessagePlatformTestResult | 'pending'>
}>()

const emit = defineEmits<{
  'update:messagePlatformDefaultModel': [value: string]
  'update:messagePlatformThinkingLevel': [value: ThinkingLevel]
  'update:messagePlatformApprovalMode': [value: ApprovalMode]
  add: []
  edit: [config: MessagePlatformConfig]
  toggle: [config: MessagePlatformConfig, enabled: boolean]
  test: [config: MessagePlatformConfig]
  remove: [id: string]
  retry: []
}>()

const { t, te, locale } = useI18n()
const specs = computed(() => new Map(props.catalog.map(spec => [spec.id, spec])))
const rows = computed(() => props.platforms.map(config => {
  const spec = specs.value.get(config.platform)
  const nameKey = `platformGateway.name.${config.platform}`
  const state = config.status?.state ?? (config.isEnabled ? 'stopped' : 'disabled')
  return {
    config,
    name: te(nameKey, locale.value) ? t(nameKey) : spec?.name || config.platform,
    transport: spec ? getPlatformTransport(spec, parsePlatformAuthConfig(config.authConfigJson).connectionMode) : undefined,
    state,
    test: props.tests[config.id],
  }
}))
</script>

<template>
  <div>
    <div class="settings-card flex items-center justify-between gap-3 px-4 py-3.5 rounded-xl mb-2">
      <span class="settings-field-label">{{ t('messagePlatformDefaultModel') }}</span>
      <AppSelect
        class="platform-setting-select"
        :model-value="messagePlatformDefaultModel"
        :options="messagePlatformModelOptions"
        size="md"
        hide-option-icons
        :disabled="llmRowsEmpty"
        @update:model-value="emit('update:messagePlatformDefaultModel', $event)"
      />
    </div>
    <div class="settings-card flex items-center justify-between gap-3 px-4 py-3.5 rounded-xl mb-2">
      <span class="settings-field-label">{{ t('messagePlatformThinkingLevel') }}</span>
      <AppSelect
        v-if="messagePlatformThinkingOptions.length"
        class="platform-setting-select"
        :model-value="messagePlatformThinkingLevel"
        :options="messagePlatformThinkingOptions"
        @update:model-value="emit('update:messagePlatformThinkingLevel', $event as ThinkingLevel)"
      />
      <span v-else>{{ messagePlatformThinkingStatus }}</span>
    </div>
    <div class="settings-card flex items-center justify-between gap-3 px-4 py-3.5 rounded-xl mb-2">
      <span class="settings-field-label">{{ t('messagePlatformApprovalMode') }}</span>
      <AppSelect
        class="platform-setting-select"
        :model-value="messagePlatformApprovalMode"
        :options="messagePlatformApprovalOptions"
        @update:model-value="emit('update:messagePlatformApprovalMode', $event as ApprovalMode)"
      />
    </div>
    <section class="configured-platforms">
      <header class="platform-list-header">
        <h3 class="settings-item-name">{{ t('platformGateway.configuredTitle') }}</h3>
        <button type="button" class="btn-primary action-btn platform-action" :disabled="mutating" @click="emit('add')">
          <Plus :size="15" :stroke-width="1.8" aria-hidden="true" /><span class="control-label">{{ t('platformGateway.add') }}</span>
        </button>
      </header>
      <div v-if="loading" class="settings-item-sub list-message" role="status">
        <LoadingSpinner size-class="w-4 h-4" />{{ t('loading') }}
      </div>
      <div v-else-if="failed" class="settings-item-sub list-message" role="alert">
        <span>{{ t('platformGateway.listFailed') }}</span>
        <button type="button" class="account-edit-btn platform-action" @click="emit('retry')"><span class="control-label">{{ t('platformGateway.retry') }}</span></button>
      </div>
      <p v-else-if="!rows.length" class="settings-card settings-item-sub rounded-xl p-4">{{ t('platformGateway.empty') }}</p>

      <article v-for="row in rows" :key="row.config.id" class="settings-card platform-row">
        <div class="platform-row-main">
          <span class="settings-icon-tile platform-row-icon"><PlatformIcon :platform="row.config.platform" :size="20" /></span>
          <div class="platform-row-info">
            <div class="settings-item-name platform-row-name">{{ row.config.displayName || row.name }}</div>
            <div class="platform-row-meta">
              <span v-if="row.config.displayName && row.config.displayName !== row.name" class="settings-item-sub">{{ row.name }}</span>
              <span v-if="row.transport" class="transport-badge"><span class="control-label">{{ t(`platformGateway.transport.${row.transport}`) }}</span></span>
              <span class="status-label" v-tooltip="row.config.status?.lastError">
                <span class="status-dot" :data-state="row.state" aria-hidden="true" />
                {{ t(`platformGateway.state.${row.state}`) }}
              </span>
            </div>
          </div>
        </div>
        <div class="platform-row-actions">
          <ToggleSwitch
            :model-value="row.config.isEnabled"
            role="switch"
            :aria-checked="row.config.isEnabled"
            :aria-label="t('platformGateway.enabled') + ' · ' + (row.config.displayName || row.name)"
            :disabled="mutating"
            @update:model-value="emit('toggle', row.config, $event)"
          />
          <button
            type="button"
            class="account-edit-btn platform-action"
            :disabled="row.test === 'pending' || mutating"
            @click="emit('test', row.config)"
          >
            <LoadingSpinner v-if="row.test === 'pending'" size-class="w-3.5 h-3.5" />
            <span class="control-label">{{ t(row.test === 'pending' ? 'platformGateway.testing' : 'platformGateway.test') }}</span>
          </button>
          <button type="button" class="account-edit-btn platform-action" :disabled="mutating" @click="emit('edit', row.config)">
            <span class="control-label">{{ t('editConfig') }}</span>
          </button>
          <button
            type="button"
            class="platform-action platform-delete"
            :aria-label="t('delete') + ' · ' + (row.config.displayName || row.name)"
            v-tooltip="t('delete')"
            :disabled="mutating"
            @click="emit('remove', row.config.id)"
          >
            <Trash2 :size="15" :stroke-width="1.75" aria-hidden="true" />
          </button>
        </div>
        <p v-if="row.config.status?.lastError" class="platform-row-error settings-item-sub">{{ row.config.status.lastError }}</p>
        <p v-if="row.test && row.test !== 'pending'" role="status" class="platform-row-feedback settings-item-sub" :class="row.test.ok ? 'platform-row-ok' : 'platform-row-error'">
          {{ row.test.ok ? t('platformGateway.testSuccess', { ms: row.test.latencyMs }) : row.test.message }}
        </p>
      </article>
    </section>
  </div>
</template>

<style scoped>
.platform-setting-select { flex: none; min-width: 0; max-width: min(320px, 55%); }
.configured-platforms { display: flex; flex-direction: column; gap: 8px; margin-top: 22px; }
.platform-list-header { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 3px; }
.platform-row { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px; padding: 11px 13px; border-radius: 12px; }
.platform-row-main, .platform-row-meta, .platform-row-actions, .list-message { display: flex; align-items: center; gap: 8px; }
.platform-row-main { flex: 1 1 170px; min-width: 0; gap: 10px; }
.platform-row-icon { display: grid; place-items: center; width: 34px; height: 34px; border-radius: 9px; flex: none; }
.platform-row-info { min-width: 0; }
.platform-row-name { overflow-wrap: anywhere; }
.platform-row-meta { flex-wrap: wrap; gap: 4px 8px; margin-top: 3px; }
.transport-badge, .status-label { font-size: 11px; color: var(--text-secondary); }
.transport-badge { background: var(--bg-subtle); border-radius: 5px; padding: 2px 6px; }
.status-label { display: inline-flex; align-items: center; gap: 5px; }
.status-dot { width: 7px; height: 7px; border-radius: 50%; background: var(--text-muted); }
.status-dot[data-state="connected"] { background: var(--color-success); }
.status-dot[data-state="connecting"] { background: var(--color-warning); }
.status-dot[data-state="error"] { background: var(--color-danger); }
.platform-row-actions { flex-wrap: wrap; }
.platform-action { display: inline-flex; align-items: center; justify-content: center; gap: 6px; min-height: 30px; padding: 0 10px; border-radius: 8px; font-size: 12px; font-weight: 500; line-height: 1.25; cursor: pointer; }
.platform-action:disabled { opacity: .55; cursor: default; }
.platform-delete { color: var(--text-muted); }
.platform-delete:hover:not(:disabled) { color: var(--color-danger); background: var(--bg-hover); }
.platform-row-feedback, .platform-row-error { flex-basis: 100%; overflow-wrap: anywhere; }
.platform-row-error { color: var(--color-danger); }
.platform-row-ok { color: var(--color-success); }
.list-message { padding: 4px 0; }
</style>
