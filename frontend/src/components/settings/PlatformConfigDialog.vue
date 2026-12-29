<script setup lang="ts">
import { computed, nextTick, onScopeDispose, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, ChevronRight, ChevronLeft, Clipboard, ExternalLink, Search } from 'lucide-vue-next'
import AppDialog from '@/components/ui/AppDialog.vue'
import AppTextInput from '@/components/ui/AppTextInput.vue'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import PlatformIcon from '@/components/ui/PlatformIcon.vue'
import ToggleSwitch from '@/components/ui/ToggleSwitch.vue'
import PlatformConfigField from '@/components/settings/PlatformConfigField.vue'
import WeixinQRBinding from '@/components/settings/WeixinQRBinding.vue'
import { messagePlatformAPI, type MessagePlatformConfigInput } from '@/api/messagePlatform'
import type { DeliverablePlatformChat } from '@/api/schedule'
import type { MessagePlatformCategory, MessagePlatformConfig, MessagePlatformSpec, MessagePlatformTestResult } from '@/types/settings'
import { copyTextToClipboard } from '@/utils/clipboard'
import {
  createPlatformForm, getPlatformTransport, getPlatformWebhookUrl, matchesPlatformSearch, platformRequestError,
  serializePlatformForm, type MessagePlatformForm,
} from '@/utils/messagePlatformForm'

const props = defineProps<{
  catalog: MessagePlatformSpec[]
  configs: MessagePlatformConfig[]
  editing?: MessagePlatformConfig
  catalogLoading: boolean
  catalogFailed: boolean
  saving: boolean
}>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{
  retryCatalog: []
  save: [id: string | undefined, payload: MessagePlatformConfigInput & { clearSecrets: string[] }]
}>()
const { t, te, locale } = useI18n()
const id = useId()
const category = ref<MessagePlatformCategory | 'all'>('all')
const categories = ['all', 'china', 'global', 'selfhosted'] as const
const query = ref('')
const selectedId = ref('')
const selectedConfig = ref<MessagePlatformConfig>()
const spec = computed(() => props.catalog.find(item => item.id === selectedId.value))
const form = ref<MessagePlatformForm>()
const configuredSecrets = computed(() => selectedConfig.value?.configuredSecrets || [])
const recentChats = ref<DeliverablePlatformChat[]>([])
const credentialFields = computed(() => spec.value?.fields.filter(field => field.section !== 'access') || [])
const accessFields = computed(() => spec.value?.fields.filter(field => field.section === 'access') || [])
const configured = computed(() => new Map(props.configs.map(item => [item.platform, item])))
const searchInput = ref<HTMLInputElement>()
const formHeading = ref<HTMLElement>()
const clipboardStatus = ref<'copied' | 'copyFailed'>()
const validationError = ref('')
const testResult = ref<MessagePlatformTestResult>()
const testing = ref(false)
let testRequest: AbortController | undefined

function localizedSpecText(item: MessagePlatformSpec, field: 'name' | 'description', language = locale.value) {
  const key = `platformGateway.${field}.${item.id}`
  return te(key, language) ? t(key, {}, { locale: language }) : item[field]
}

const platformMatches = computed(() => props.catalog.filter(item => (
  (category.value === 'all' || item.category === category.value)
  && matchesPlatformSearch(item, query.value, ['zh-CN', 'en-US'].flatMap(language => [
    localizedSpecText(item, 'name', language), localizedSpecText(item, 'description', language),
  ]))
)))
const webhookUrl = computed(() => spec.value ? getPlatformWebhookUrl(spec.value, window.location.origin, form.value?.values.connectionMode) : '')

function clearTest() {
  testRequest?.abort()
  testRequest = undefined
  testing.value = false
  testResult.value = undefined
}

onScopeDispose(clearTest)

watch(visible, (open) => {
  clearTest()
  if (open) {
    query.value = ''
    category.value = 'all'
    selectedConfig.value = props.editing
    selectedId.value = props.editing?.platform || ''
  } else {
    selectedId.value = ''
    selectedConfig.value = undefined
    form.value = undefined
  }
})

watch(spec, (item) => {
  form.value = item ? createPlatformForm(item, localizedSpecText(item, 'name'), selectedConfig.value) : undefined
  validationError.value = ''
  clearTest()
})

watch(webhookUrl, () => { clipboardStatus.value = undefined })

watch(() => visible.value && selectedConfig.value?.id, async (configId, _, onCleanup) => {
  recentChats.value = []
  if (!configId) return
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  try {
    const chats = await messagePlatformAPI.recentChats(configId, controller.signal)
    if (!controller.signal.aborted) recentChats.value = chats
  } catch {
    // The text input remains available when recent chats cannot be loaded.
  }
})

function choosePlatform(item: MessagePlatformSpec) {
  selectedConfig.value = configured.value.get(item.id)
  selectedId.value = item.id
  void nextTick(() => formHeading.value?.focus())
}

function backToPicker() {
  selectedId.value = ''
  selectedConfig.value = undefined
  void nextTick(() => searchInput.value?.focus())
}

function updateField(key: string, value: string | boolean) {
  if (!form.value) return
  form.value.values[key] = value
  if (value) form.value.clearSecrets = form.value.clearSecrets.filter(item => item !== key)
  validationError.value = ''
  clearTest()
}

function toggleClear(key: string) {
  if (!form.value) return
  const selected = form.value.clearSecrets
  form.value.clearSecrets = selected.includes(key) ? selected.filter(item => item !== key) : [...selected, key]
  validationError.value = ''
  clearTest()
}

function applyWeixinCredentials(credentials: { accountId: string; token: string; baseUrl: string }) {
  for (const [key, value] of Object.entries(credentials)) updateField(key, value)
}

async function copyWebhook() {
  const url = webhookUrl.value
  const copied = await copyTextToClipboard(url)
  if (url === webhookUrl.value) clipboardStatus.value = copied ? 'copied' : 'copyFailed'
}

function buildPayload(requireName: boolean) {
  const item = spec.value
  if (!item || !form.value) return
  const { payload, invalidField } = serializePlatformForm(item, form.value, configuredSecrets.value)
  if (requireName && !payload.displayName) {
    validationError.value = t('platformGateway.displayNameRequired')
    return
  }
  if (invalidField) {
    const field = item.fields.find(field => field.key === invalidField)
    const specific = `platformGateway.platformField.${item.id}.${invalidField}`
    const common = `platformGateway.field.${invalidField}`
    const label = te(specific, locale.value) ? t(specific) : te(common, locale.value) ? t(common) : field?.label || invalidField
    validationError.value = t('platformGateway.invalidField', { field: label })
    return
  }
  validationError.value = ''
  return payload
}

function save() {
  if (props.saving) return
  const payload = buildPayload(true)
  if (payload) emit('save', selectedConfig.value?.id, payload)
}

async function testConnection() {
  if (testing.value || props.saving || form.value?.clearSecrets.length) return
  const payload = buildPayload(false)
  if (!payload) return
  clearTest()
  const request = new AbortController()
  testRequest = request
  testing.value = true
  try {
    const result = await messagePlatformAPI.test({
      id: selectedConfig.value?.id,
      platform: payload.platform,
      authConfigJson: payload.authConfigJson,
    }, request.signal)
    if (!request.signal.aborted) testResult.value = result
  } catch (error) {
    if (!request.signal.aborted) {
      testResult.value = { ok: false, latencyMs: 0, message: platformRequestError(error, t('platformGateway.testFailed')) }
    }
  } finally {
    if (testRequest === request) {
      testRequest = undefined
      testing.value = false
    }
  }
}
</script>

<template>
  <AppDialog
    v-model:visible="visible"
    :title="t(selectedConfig ? 'platformGateway.edit' : selectedId ? 'platformGateway.configure' : 'platformGateway.add')"
    :width="selectedId ? '580px' : '740px'"
    :hide-footer="!form"
    :close-on-mask="!saving"
    :close-on-esc="!saving"
    :show-close="!saving"
  >
    <div v-if="!selectedId" class="picker-toolbar">
      <label class="picker-search">
        <Search :size="16" :stroke-width="1.75" aria-hidden="true" />
        <input
          ref="searchInput"
          v-model="query"
          type="search"
          autofocus
          :placeholder="t('platformGateway.search')"
          :aria-label="t('platformGateway.search')"
        />
      </label>
      <div class="picker-categories" role="group" :aria-label="t('platformGateway.categories')">
        <button
          v-for="item in categories"
          :key="item"
          type="button"
          class="category-button"
          :aria-pressed="item === category"
          @click="category = item"
        ><span class="control-label">{{ t(`platformGateway.category.${item}`) }}</span></button>
      </div>
    </div>

    <div v-if="!spec && catalogLoading" class="catalog-message" role="status">
      <LoadingSpinner size-class="w-4 h-4" />{{ t('loading') }}
    </div>
    <div v-else-if="!spec && catalogFailed" class="catalog-message" role="alert">
      {{ t('platformGateway.catalogFailed') }}
      <button type="button" class="account-edit-btn rounded-lg px-3 py-1.5 cursor-pointer" @click="emit('retryCatalog')">
        <span class="control-label">{{ t('platformGateway.retry') }}</span>
      </button>
    </div>
    <template v-else-if="!selectedId">
      <p v-if="!platformMatches.length" class="catalog-message">{{ t('platformGateway.noMatches') }}</p>
      <div v-else class="platform-grid">
        <button
          v-for="item in platformMatches"
          :key="item.id"
          class="platform-card settings-card"
          type="button"
          @click="choosePlatform(item)"
        >
          <span class="settings-icon-tile platform-tile"><PlatformIcon :platform="item.id" :size="21" /></span>
          <span class="platform-card-content">
            <strong>{{ localizedSpecText(item, 'name') }}</strong>
            <span class="settings-item-sub">{{ localizedSpecText(item, 'description') }}</span>
            <span class="platform-tags">
              <span class="platform-tag"><span class="control-label">{{ t(`platformGateway.transport.${getPlatformTransport(item)}`) }}</span></span>
              <span v-if="configured.has(item.id)" class="platform-tag configured-tag"><span class="control-label">{{ t('platformGateway.configured') }}</span></span>
            </span>
          </span>
        </button>
      </div>
    </template>

    <form v-else-if="visible && spec && form" class="platform-form" novalidate @submit.prevent="save">
      <header class="config-heading">
        <button v-if="!editing" type="button" class="inline-action" :disabled="saving" @click="backToPicker">
          <ChevronLeft :size="16" aria-hidden="true" /><span class="control-label">{{ t('platformGateway.back') }}</span>
        </button>
        <div class="config-title">
          <span class="settings-icon-tile platform-tile"><PlatformIcon :platform="spec.id" :size="22" /></span>
          <h3 ref="formHeading" tabindex="-1">{{ localizedSpecText(spec, 'name') }}</h3>
          <a v-if="spec.docsUrl" :href="spec.docsUrl" target="_blank" rel="noopener noreferrer" class="inline-action docs-link">
            <span class="control-label">{{ t('platformGateway.docs') }}</span><ExternalLink :size="14" aria-hidden="true" />
          </a>
        </div>
      </header>

      <div class="identity-fields">
        <div class="display-name">
          <label :for="id + '-name'" class="settings-dialog-label">{{ t('platformGateway.displayName') }}</label>
          <AppTextInput :id="id + '-name'" v-model="form.displayName" autocomplete="off" aria-required="true" />
        </div>
        <div class="enabled-field">
          <span :id="id + '-enabled'" class="settings-dialog-label">{{ t('platformGateway.enabled') }}</span>
          <ToggleSwitch v-model="form.isEnabled" role="switch" :aria-checked="form.isEnabled" :aria-labelledby="id + '-enabled'" />
        </div>
      </div>

      <section v-if="webhookUrl" class="settings-card rounded-xl p-3.5 flex flex-col gap-2">
        <label :for="id + '-webhook'" class="settings-dialog-label">{{ t('platformGateway.webhook') }}</label>
        <div class="webhook-row">
          <input :id="id + '-webhook'" :value="webhookUrl" class="callback-input" readonly />
          <button type="button" class="account-edit-btn settings-action-text rounded-lg px-3 py-1.5 inline-flex items-center gap-2 cursor-pointer" @click="copyWebhook">
            <Clipboard :size="14" aria-hidden="true" /><span class="control-label">{{ t('platformGateway.copy') }}</span>
          </button>
        </div>
        <p v-if="clipboardStatus" role="status" class="settings-item-sub">{{ t(`platformGateway.${clipboardStatus}`) }}</p>
      </section>

      <WeixinQRBinding v-if="spec.id === 'weixin'" @confirmed="applyWeixinCredentials" />

      <PlatformConfigField
        v-for="field in credentialFields"
        :key="field.key"
        :platform="spec.id"
        :field="field"
        :model-value="form.values[field.key] ?? ''"
        :stored="configuredSecrets.includes(field.key)"
        :clearing="form.clearSecrets.includes(field.key)"
        @update:model-value="updateField(field.key, $event)"
        @toggle-clear="toggleClear(field.key)"
      />

      <details v-if="accessFields.length" :key="spec.id" class="settings-card access-panel settings-disclosure">
        <summary>
          <ChevronRight class="settings-chevron" :size="15" aria-hidden="true" />{{ t('platformGateway.access') }}
        </summary>
        <div class="access-fields">
          <PlatformConfigField
            v-for="field in accessFields"
            :key="field.key"
            :platform="spec.id"
            :field="field"
            :model-value="form.values[field.key] ?? ''"
            :stored="configuredSecrets.includes(field.key)"
            :clearing="form.clearSecrets.includes(field.key)"
            @update:model-value="updateField(field.key, $event)"
            @toggle-clear="toggleClear(field.key)"
          >
            <template v-if="field.key === 'homeChannel' && recentChats.length" #after-input>
              <div class="recent-chats" role="group" :aria-label="t('platformGateway.recentChats')">
                <button
                  v-for="chat in recentChats"
                  :key="chat.chatId"
                  type="button"
                  class="recent-chat"
                  :aria-pressed="form.values.homeChannel === chat.chatId"
                  @click="updateField('homeChannel', chat.chatId)"
                >
                  <span class="recent-chat-label">
                    <span>{{ chat.name }}</span>
                    <code>{{ chat.chatId }}</code>
                  </span>
                  <Check v-if="form.values.homeChannel === chat.chatId" :size="14" aria-hidden="true" />
                </button>
              </div>
            </template>
          </PlatformConfigField>
        </div>
      </details>
    </form>

    <template #footer>
      <div v-if="form" class="config-footer">
        <p v-if="validationError" role="alert" class="config-feedback config-error">{{ validationError }}</p>
        <p v-else-if="testResult" role="status" class="config-feedback" :class="testResult.ok ? 'config-success' : 'config-error'">
          {{ testResult.ok ? t('platformGateway.testSuccess', { ms: testResult.latencyMs }) : testResult.message }}
        </p>
        <p v-else-if="form.clearSecrets.length" class="config-feedback">{{ t('platformGateway.testPendingClear') }}</p>
        <div class="footer-actions">
          <button
            type="button"
            class="account-edit-btn settings-action-text config-button"
            :disabled="testing || saving || !!form.clearSecrets.length"
            @click="testConnection"
          >
            <LoadingSpinner v-if="testing" size-class="w-3.5 h-3.5" />
            <span class="control-label">{{ t(testing ? 'platformGateway.testing' : 'platformGateway.test') }}</span>
          </button>
          <div class="save-actions">
            <button type="button" class="account-edit-btn settings-action-text config-button" :disabled="saving" @click="visible = false">
              <span class="control-label">{{ t('cancel') }}</span>
            </button>
            <button type="button" class="btn-primary action-btn settings-action-text config-button" :disabled="saving" @click="save">
              <LoadingSpinner v-if="saving" size-class="w-3.5 h-3.5" tone="current" />
              <span class="control-label">{{ t('save') }}</span>
            </button>
          </div>
        </div>
      </div>
    </template>
  </AppDialog>
</template>

<style scoped>
.picker-toolbar {
  position: sticky;
  z-index: 1;
  top: -16px;
  display: flex;
  flex-direction: column;
  gap: 10px;
  margin: -16px -20px 12px;
  padding: 16px 20px 12px;
  border-bottom: 1px solid var(--border-subtle);
  background: var(--bg-elevated);
}
.picker-search {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 9px 12px;
  border: 1px solid var(--input-border);
  border-radius: 10px;
  background: var(--input-bg);
  color: var(--text-muted);
}
.picker-search:focus-within { border-color: var(--sb-brand); box-shadow: var(--focus-ring-shadow); }
.picker-search input { flex: 1; min-width: 0; outline: none; color: var(--text-primary); font-size: 13px; }
.picker-categories { display: flex; flex-wrap: wrap; gap: 4px; }
.category-button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border-radius: 999px;
  padding: 5px 11px;
  background: var(--bg-subtle);
  color: var(--text-secondary);
  font-size: 12px;
  cursor: pointer;
}
.category-button:hover { color: var(--text-primary); }
.category-button[aria-pressed="true"] { background: var(--primary-alpha-10); color: var(--text-primary); font-weight: 600; }
.catalog-message { display: flex; justify-content: center; align-items: center; gap: 8px; padding: 24px 0; color: var(--text-secondary); font-size: 13px; }
.platform-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px; }
.platform-card { display: flex; align-items: flex-start; gap: 10px; padding: 12px; min-width: 0; border-radius: 11px; text-align: left; cursor: pointer; }
.platform-card:hover { border-color: var(--sb-brand); background: var(--primary-alpha-05); }
.platform-card-content { display: flex; flex-direction: column; align-items: flex-start; gap: 4px; min-width: 0; }
.platform-card-content strong, .config-title h3 { color: var(--text-primary); font-size: 14px; font-weight: 600; }
.platform-card-content > span { text-wrap: pretty; overflow-wrap: anywhere; }
.platform-tile { display: grid; place-items: center; width: 36px; height: 36px; border-radius: 9px; flex: none; color: var(--text-primary); }
.platform-tags { display: flex; flex-wrap: wrap; gap: 5px; margin-top: 2px; }
.platform-tag { border-radius: 6px; padding: 2px 6px; background: var(--bg-subtle); color: var(--text-secondary); font-size: 11px; }
.configured-tag { background: var(--primary-alpha-10); color: var(--text-primary); }
.platform-form, .config-heading, .display-name, .access-fields { display: flex; flex-direction: column; gap: 12px; }
.config-title, .identity-fields, .enabled-field, .webhook-row { display: flex; align-items: center; gap: 10px; }
.config-title h3 { flex: 1; min-width: 0; font-size: 16px; overflow-wrap: anywhere; }
.display-name { flex: 1; min-width: 0; gap: 6px; }
.identity-fields { align-items: flex-end; flex-wrap: wrap; }
.enabled-field { min-height: 42px; }
.inline-action { display: inline-flex; width: fit-content; align-items: center; gap: 4px; color: var(--text-secondary); font-size: 13px; cursor: pointer; }
.inline-action:hover { color: var(--text-primary); }
.docs-link { flex-shrink: 0; }
.callback-input {
  min-width: 0;
  flex: 1;
  padding: 6px 8px;
  border: 1px solid var(--input-border);
  border-radius: 8px;
  background: var(--input-bg);
  color: var(--text-primary);
  font-size: 12px;
  font-family: var(--font-mono, monospace);
}
.access-panel { border-radius: 11px; }
.access-panel summary { display: flex; align-items: center; gap: 8px; padding: 12px; color: var(--text-primary); font-size: 13px; font-weight: 500; cursor: pointer; }
.access-fields { padding: 0 12px 12px; }
.recent-chats { display: grid; gap: 4px; max-height: 154px; overflow: auto; padding: 2px; }
.recent-chat {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-width: 0;
  padding: 5px 8px;
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
  background: var(--bg-subtle);
  color: var(--text-primary);
  font-size: 12px;
  text-align: left;
  cursor: pointer;
}
.recent-chat:hover { background: var(--primary-alpha-05); }
.recent-chat[aria-pressed="true"] { border-color: var(--sb-brand); background: var(--primary-alpha-10); }
.recent-chat:focus-visible { outline: 2px solid var(--sb-brand); }
.recent-chat-label { display: flex; flex-wrap: wrap; gap: 2px 8px; min-width: 0; overflow-wrap: anywhere; }
.recent-chat code { color: var(--text-secondary); }
.recent-chat svg { flex: none; }
.config-footer { display: flex; flex-direction: column; gap: 8px; width: 100%; }
.footer-actions, .save-actions { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px; }
.config-button { display: inline-flex; align-items: center; gap: 6px; padding: 7px 11px; border-radius: 8px; cursor: pointer; }
.config-button:disabled { cursor: default; opacity: .55; }
.config-feedback { font-size: 12px; color: var(--text-secondary); overflow-wrap: anywhere; }
.config-error { color: var(--color-danger); }
.config-success { color: var(--color-success); }
.platform-card:focus-visible, .category-button:focus-visible, .inline-action:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: 2px; }
@media (max-width: 550px) {
  .platform-grid { grid-template-columns: minmax(0, 1fr); }
}
</style>
