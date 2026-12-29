<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { CircleAlert, CircleCheck, CircleMinus, CircleX, Copy, Download, ExternalLink, LoaderCircle, RefreshCw, Stethoscope, Trash2, TriangleAlert, X } from 'lucide-vue-next'

import { computerUseAPI } from '@/api/computerUse'
import AppDialog from '@/components/ui/AppDialog.vue'
import ToggleSwitch from '@/components/ui/ToggleSwitch.vue'
import { useToast } from '@/composables/useToast'
import type { ComputerDoctorReport, ComputerUseConfig, ComputerUseStatus } from '@/types/computerUse'
import { copyTextToClipboard } from '@/utils/clipboard'
import { computerDoctorSummary, computerHeroState, computerProgress, formatComputerBytes } from '@/utils/computerUse'

const { t, te } = useI18n()
const toast = useToast()
const status = ref<ComputerUseStatus>()
const report = ref<ComputerDoctorReport>()
const requestError = ref('')
const loading = ref(true)
const working = ref(false)
const diagnosing = ref(false)
const saving = ref(false)
const confirmUninstall = ref(false)
const lifetime = new AbortController()
let statusRequest: AbortController | undefined
let pollTimer: ReturnType<typeof setTimeout> | undefined

const install = computed(() => status.value?.install)
const error = computed(() => requestError.value || install.value?.error || status.value?.update?.error || '')
const hero = computed(() => computerHeroState(status.value, error.value))
const version = computed(() => status.value?.version ? `v${status.value.version}` : '')
const latest = computed(() => status.value?.update?.version ? `v${status.value.update.version}` : '')
const attemptVersion = computed(() => install.value?.version ? `v${install.value.version}` : latest.value || 'cua-driver')
const headline = computed(() => {
  if (install.value?.active) {
    const key = install.value.operation === 'update' ? 'headlineUpdating' : 'headlineInstalling'
    return t(`computerUse.${key}`, { version: attemptVersion.value })
  }
  if (loading.value) return 'cua-driver'
  if (!status.value?.installed) return t('computerUse.headlineMissing')
  if (status.value.update?.available && version.value) return `${version.value} → ${latest.value}`
  return version.value || 'cua-driver'
})
const description = computed(() => {
  if (install.value?.active) return t('computerUse.descriptionWorking')
  if (!status.value?.installed) return t('computerUse.descriptionMissing')
  return t(status.value.update?.available ? 'computerUse.descriptionAvailable' : 'computerUse.descriptionReady')
})
const statusIcons = { info: RefreshCw, success: CircleCheck, neutral: CircleMinus, danger: CircleAlert }
const actionIcons = { install: Download, update: Download, refresh: RefreshCw, cancel: X }
const checkIcons = { pass: CircleCheck, warn: TriangleAlert, fail: CircleX, skip: CircleMinus }
const progress = computed(() => install.value ? computerProgress(install.value) : undefined)
const summary = computed(() => computerDoctorSummary(report.value?.checks ?? []))
const summaryLabel = computed(() => t(summary.value.actionNeeded ? 'computerUse.doctorAttention' : 'computerUse.doctorPassed', summary.value))

function errorText(err: unknown) {
  const response = err as { response?: { data?: { error?: string } } }
  return response.response?.data?.error || t('computerUse.requestFailed')
}

function stopPolling() {
  clearTimeout(pollTimer)
  pollTimer = undefined
}

function pollWhenActive() {
  stopPolling()
  if (!lifetime.signal.aborted && !working.value && status.value?.install.active) {
    pollTimer = setTimeout(() => void loadStatus(), 1500)
  }
}

async function loadStatus(refresh = false) {
  statusRequest?.abort()
  const request = new AbortController()
  statusRequest = request
  try {
    const next = await computerUseAPI.status(refresh, request.signal)
    if (status.value?.executable !== next.executable || status.value?.version !== next.version) report.value = undefined
    status.value = next
    requestError.value = ''
  } catch (err) {
    if (!request.signal.aborted) requestError.value = errorText(err)
  } finally {
    if (!request.signal.aborted) {
      loading.value = false
      pollWhenActive()
    }
  }
}

async function primaryAction() {
  const action = hero.value.action
  working.value = true
  requestError.value = ''
  stopPolling()
  statusRequest?.abort()
  try {
    if (action === 'refresh') await loadStatus(true)
    else {
      const next = await computerUseAPI[action]()
      if (status.value) status.value.install = next
      if (!lifetime.signal.aborted && (!status.value || !next.active)) await loadStatus()
    }
  } catch (err) {
    requestError.value = errorText(err)
  } finally {
    working.value = false
    pollWhenActive()
  }
}

async function runDoctor() {
  diagnosing.value = true
  requestError.value = ''
  try {
    report.value = await computerUseAPI.doctor()
    if (!lifetime.signal.aborted) await loadStatus()
  } catch (err) {
    requestError.value = errorText(err)
  } finally {
    diagnosing.value = false
  }
}

async function uninstall() {
  working.value = true
  requestError.value = ''
  try {
    await computerUseAPI.uninstall()
    confirmUninstall.value = false
    report.value = undefined
    if (!lifetime.signal.aborted) await loadStatus()
  } catch (err) {
    confirmUninstall.value = false
    requestError.value = errorText(err)
  } finally {
    working.value = false
    pollWhenActive()
  }
}

async function saveConfig(patch: Partial<ComputerUseConfig>) {
  if (!status.value) return
  saving.value = true
  const previous = status.value.config
  status.value.config = { ...previous, ...patch }
  try {
    status.value.config = await computerUseAPI.config(status.value.config)
    report.value = undefined
    if (!lifetime.signal.aborted) await loadStatus()
  } catch (err) {
    status.value.config = previous
    toast.error(errorText(err))
  } finally {
    saving.value = false
  }
}

async function copyExecutable() {
  const path = status.value?.executable
  if (!path) return
  if (await copyTextToClipboard(path)) toast.success(t('computerUse.copied'))
  else toast.error(t('computerUse.copyFailed'))
}

function checkName(name: string) {
  const key = `computerUse.checks.${name}`
  return te(key) ? t(key) : name
}

onMounted(() => void loadStatus())
onUnmounted(() => {
  lifetime.abort()
  statusRequest?.abort()
  stopPolling()
})
</script>

<template>
  <div class="computer-settings">
    <p class="settings-item-sub computer-intro">{{ t('computerUse.intro') }}</p>
    <section class="update-hero-card" :aria-busy="loading || working">
      <div class="computer-hero-main">
        <div class="computer-hero-copy">
          <div class="computer-eyebrow">CUA-DRIVER · TRYCUA/CUA</div>
          <h3>{{ headline }}</h3>
          <p>{{ description }}</p>
        </div>
        <span class="computer-pill computer-status" :data-tone="hero.tone">
          <component :is="statusIcons[hero.tone]" :size="15" aria-hidden="true" />
          <span class="control-label">{{ t(`computerUse.labels.${hero.label}`) }}</span>
        </span>
      </div>

      <div v-if="install?.active" class="computer-progress">
        <progress :value="progress" :max="100" :aria-label="t(`computerUse.stages.${install.stage}`)" />
        <div class="computer-progress-details">
          <span aria-live="polite">{{ t(`computerUse.stages.${install.stage}`) }}</span>
          <span v-if="install.downloadedBytes">
            {{ formatComputerBytes(install.downloadedBytes) }}<template v-if="install.totalBytes"> / {{ formatComputerBytes(install.totalBytes) }} · {{ progress }}%</template>
          </span>
        </div>
      </div>
      <p v-if="error" class="computer-error" role="alert"><CircleAlert :size="16" aria-hidden="true" />{{ error }}</p>
      <p v-else-if="install?.stage === 'canceled'" class="settings-item-sub" role="status">{{ t('computerUse.stages.canceled') }}</p>
      <p v-if="!install?.active && install?.permissionSetupError && !report?.ok" class="settings-item-sub" role="status" v-tooltip="install.permissionSetupError">
        {{ t('computerUse.permissionSetupFailed') }}
      </p>

      <div class="computer-actions">
        <div class="computer-action-group">
          <button type="button" class="computer-button computer-primary" :disabled="loading || working || diagnosing" @click="primaryAction">
            <LoaderCircle v-if="working" :size="15" class="animate-spin" aria-hidden="true" />
            <component :is="actionIcons[hero.action]" v-else :size="15" aria-hidden="true" />
            <span class="control-label">{{ t(`computerUse.action.${hero.action}`, { version: latest }) }}</span>
          </button>
          <button
            v-if="status?.installed && !install?.active" type="button" class="computer-button" :disabled="working || diagnosing"
            @click="runDoctor"
          >
            <LoaderCircle v-if="diagnosing" :size="15" class="animate-spin" aria-hidden="true" />
            <Stethoscope v-else :size="15" aria-hidden="true" />
            <span class="control-label">{{ t(diagnosing ? 'computerUse.diagnosing' : 'computerUse.runDoctor') }}</span>
          </button>
          <button
            v-if="status?.installed && status.source === 'managed' && !install?.active"
            type="button" class="computer-button computer-danger" :disabled="working || diagnosing" @click="confirmUninstall = true"
          >
            <Trash2 :size="15" aria-hidden="true" /><span class="control-label">{{ t('computerUse.uninstall') }}</span>
          </button>
        </div>
      </div>
    </section>

    <div class="computer-metadata">
      <dl class="computer-metadata-grid">
        <div><dt>{{ t('computerUse.currentVersion') }}</dt><dd>{{ version || '—' }}</dd></div>
        <div><dt>{{ t('computerUse.source') }}</dt><dd>{{ status?.source ? t(`computerUse.sources.${status.source}`) : '—' }}</dd></div>
        <div><dt>{{ t('computerUse.runtime') }}</dt><dd>{{ t(status?.running ? 'computerUse.running' : 'computerUse.idle') }}</dd></div>
      </dl>
      <div v-if="status?.executable || status?.update?.releaseURL" class="computer-path">
        <template v-if="status?.executable">
          <code v-tooltip.truncate="status.executable" :aria-label="t('computerUse.executable')">{{ status.executable }}</code>
          <button type="button" class="computer-icon-button" v-tooltip="t('computerUse.copyPath')" :aria-label="t('computerUse.copyPath')" @click="copyExecutable">
            <Copy :size="15" aria-hidden="true" />
          </button>
        </template>
        <a v-if="status?.update?.releaseURL" class="computer-button" :href="status.update.releaseURL" target="_blank" rel="noopener noreferrer">
          <span class="control-label">{{ t('computerUse.release') }}</span><ExternalLink :size="13" aria-hidden="true" />
        </a>
      </div>
    </div>

    <section class="computer-card settings-card">
      <header class="computer-card-header">
        <h3 class="settings-section-title">{{ t('computerUse.doctor') }}</h3>
        <span v-if="report" class="computer-pill" :data-tone="summary.actionNeeded ? 'warning' : 'success'" role="status"><span class="control-label">{{ summaryLabel }}</span></span>
      </header>
      <ul v-if="report" class="computer-checks">
        <li v-for="check in report.checks" :key="check.name">
          <component :is="checkIcons[check.status]" :size="17" class="computer-check-icon" :data-status="check.status" aria-hidden="true" />
          <div class="computer-check-main">
            <div class="computer-check-title">
              <strong>{{ checkName(check.name) }}</strong>
              <code class="computer-check-tag" :data-status="check.status">{{ check.status }}</code>
            </div>
            <p v-if="check.detail" class="settings-item-sub">{{ check.detail }}</p>
            <p v-if="check.hint" class="computer-hint">{{ check.hint }}</p>
          </div>
        </li>
      </ul>
      <div v-else class="computer-empty settings-item-sub">
        <Stethoscope :size="17" aria-hidden="true" />
        {{ t(status?.installed ? 'computerUse.doctorEmpty' : 'computerUse.doctorMissing') }}
      </div>
    </section>

    <section class="computer-card settings-card">
      <h3 class="settings-section-title">{{ t('computerUse.runtimeOptions') }}</h3>
      <fieldset class="computer-options" :disabled="!status || saving">
        <div class="computer-option">
          <span><strong>{{ t('computerUse.noOverlay') }}</strong><small class="settings-item-sub">{{ t('computerUse.noOverlayHint') }}</small></span>
          <ToggleSwitch :model-value="status?.config.noOverlay ?? true" role="switch" :aria-checked="status?.config.noOverlay ?? true" :aria-label="t('computerUse.noOverlay')" @update:model-value="saveConfig({ noOverlay: $event })" />
        </div>
        <div class="computer-option">
          <span><strong>{{ t('computerUse.telemetry') }}</strong><small class="settings-item-sub">{{ t('computerUse.telemetryHint') }}</small></span>
          <ToggleSwitch :model-value="status?.config.telemetry ?? false" role="switch" :aria-checked="status?.config.telemetry ?? false" :aria-label="t('computerUse.telemetry')" @update:model-value="saveConfig({ telemetry: $event })" />
        </div>
      </fieldset>
    </section>

    <i18n-t keypath="computerUse.securityNote" tag="p" class="settings-item-sub">
      <template #env><code>SLIMEBOT_CUA_DRIVER_CMD</code></template>
    </i18n-t>
    <AppDialog
      v-model:visible="confirmUninstall" :title="t('computerUse.uninstall')" :confirm-text="t('computerUse.uninstall')"
      :confirm-loading="working" confirm-danger width="380px" @confirm="uninstall"
    >
      <p class="settings-item-sub">{{ t('computerUse.uninstallText') }}</p>
    </AppDialog>
  </div>
</template>

<style scoped>
.computer-settings {
  display: grid;
  gap: 14px;
}
.computer-intro { margin-top: -5px; }
.update-hero-card {
  display: grid;
  gap: 14px;
  padding: 16px;
  border: 1px solid var(--primary-alpha-15);
  border-radius: 12px;
  background: linear-gradient(135deg, var(--card-bg), var(--primary-alpha-04) 58%, var(--primary-alpha-08));
}
.computer-hero-main, .computer-actions, .computer-card-header, .computer-progress-details {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}
.computer-hero-main { align-items: flex-start; }
.computer-hero-copy {
  min-width: 0;
  display: grid;
  gap: 5px;
}
.computer-eyebrow {
  font-size: 10px;
  font-weight: 700;
  letter-spacing: .09em;
  color: var(--text-muted);
}
.computer-hero-copy h3 {
  color: var(--text-primary);
  font-size: 22px;
  font-weight: 750;
  line-height: 1.25;
  overflow-wrap: anywhere;
}
.computer-hero-copy p {
  color: var(--text-secondary);
  font-size: 13px;
}
.computer-pill, .computer-check-tag {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 5px 8px;
  border: 1px solid var(--card-border);
  border-radius: 999px;
  background: var(--bg-hover);
  color: var(--text-secondary);
  font-size: 12px;
  line-height: 1.25;
}
.computer-pill[data-tone="info"] {
  color: var(--sb-brand);
  background: var(--primary-alpha-08);
  border-color: var(--primary-alpha-15);
}
.computer-status {
  box-sizing: border-box;
  height: 32px;
  min-height: 32px;
  padding: 0 11px 0 5px;
  gap: 7px;
  font-weight: 600;
  line-height: 1;
  box-shadow: 0 1px 2px rgb(15 23 42 / 6%);
  transition: color 160ms ease, background-color 160ms ease, border-color 160ms ease;
}
.computer-status > svg {
  box-sizing: content-box;
  flex-shrink: 0;
  padding: 4px;
  border-radius: 999px;
  background: color-mix(in srgb, currentColor 12%, transparent);
}
.computer-status[data-tone="success"] {
  color: var(--color-success);
  background: color-mix(in srgb, var(--color-success) 9%, var(--card-bg));
  border-color: color-mix(in srgb, var(--color-success) 30%, transparent);
}
.computer-status[data-tone="danger"] {
  color: var(--color-danger);
  background: color-mix(in srgb, var(--color-danger) 9%, var(--card-bg));
  border-color: color-mix(in srgb, var(--color-danger) 30%, transparent);
}
.computer-status[data-tone="warning"] {
  color: var(--color-warning);
  background: color-mix(in srgb, var(--color-warning) 9%, var(--card-bg));
  border-color: color-mix(in srgb, var(--color-warning) 30%, transparent);
}
.computer-pill:not(.computer-status)[data-tone="success"], [data-status="pass"] { color: var(--color-success); }
.computer-pill:not(.computer-status)[data-tone="danger"], [data-status="fail"] { color: var(--color-danger); }
.computer-pill:not(.computer-status)[data-tone="warning"], [data-status="warn"] { color: var(--color-warning); }
[data-status="skip"] { color: var(--text-muted); }
.computer-progress {
  display: grid;
  gap: 5px;
}
.computer-progress progress {
  width: 100%;
  height: 7px;
  border: 0;
  border-radius: 999px;
  overflow: hidden;
  accent-color: var(--sb-brand);
}
.computer-progress progress::-webkit-progress-bar {
  background: var(--primary-alpha-15);
  border-radius: 999px;
}
.computer-progress progress::-webkit-progress-value {
  background: var(--sb-brand);
  border-radius: 999px;
  transition: width .2s ease;
}
.computer-progress-details {
  color: var(--text-secondary);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.computer-action-group, .computer-path {
  display: flex;
  align-items: center;
  gap: 7px;
}
.computer-action-group { flex-wrap: wrap; }
.computer-button, .computer-icon-button {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  justify-content: center;
  min-height: 32px;
  padding: 0 9px;
  border: 1px solid var(--card-border);
  border-radius: 8px;
  background: var(--card-bg);
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 600;
  text-decoration: none;
  white-space: nowrap;
  transition: color 150ms ease, background-color 150ms ease, border-color 150ms ease, opacity 150ms ease;
}
.computer-button:hover:not(:disabled), .computer-icon-button:hover { background: var(--bg-hover); }
.computer-button:disabled {
  opacity: .55;
  cursor: default;
}
.computer-primary, .computer-primary:hover:not(:disabled) {
  border-color: transparent;
  background: var(--sb-brand);
  color: white;
}
.computer-danger {
  border-color: color-mix(in srgb, var(--color-danger) 30%, var(--card-border));
  background: color-mix(in srgb, var(--color-danger) 7%, var(--card-bg));
  color: var(--color-danger);
}
.computer-danger:hover:not(:disabled) {
  border-color: color-mix(in srgb, var(--color-danger) 48%, var(--card-border));
  background: color-mix(in srgb, var(--color-danger) 13%, var(--card-bg));
}
.computer-error, .computer-hint {
  padding: 8px 10px;
  border-radius: 8px;
  font-size: 12px;
  overflow-wrap: anywhere;
}
.computer-error {
  display: flex;
  gap: 7px;
  align-items: flex-start;
  background: rgba(239, 68, 68, .09);
  color: var(--color-danger);
}
.computer-error svg { flex-shrink: 0; }
.computer-metadata {
  display: grid;
  gap: 8px;
}
.computer-metadata-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
}
.computer-metadata-grid div, .computer-path {
  min-width: 0;
  padding: 9px 10px;
  border: 1px solid var(--card-border);
  border-radius: 9px;
  background: var(--bg-hover);
}
.computer-metadata-grid dt {
  color: var(--text-muted);
  font-size: 12px;
}
.computer-metadata-grid dd {
  margin-top: 4px;
  color: var(--text-primary);
  font-size: 13px;
  font-weight: 600;
  overflow-wrap: anywhere;
}
.computer-path code {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--text-secondary);
  font-size: 12px;
}
.computer-path .computer-button, .computer-path .computer-icon-button { min-height: 26px; }
.computer-card {
  display: grid;
  gap: 10px;
  padding: 13px 15px;
  border-radius: 12px;
}
.computer-checks li, .computer-option {
  display: flex;
  align-items: flex-start;
  gap: 9px;
  padding: 9px 0;
  border-top: 1px solid var(--card-border);
}
.computer-check-icon {
  flex-shrink: 0;
  margin-top: 3px;
}
.computer-check-main {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}
.computer-check-title {
  display: flex;
  gap: 7px;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 3px;
}
.computer-check-title strong, .computer-option strong {
  color: var(--text-primary);
  font-size: 13px;
  font-weight: 600;
}
.computer-check-tag {
  padding: 2px 6px;
  font-size: 10px;
  text-transform: uppercase;
}
.computer-hint {
  margin-top: 6px;
  background: rgba(234, 179, 8, .1);
  color: var(--text-primary);
}
.computer-empty {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 12px;
  border: 1px dashed var(--card-border);
  border-radius: 8px;
}
.computer-empty svg { flex-shrink: 0; }
.computer-options { min-width: 0; }
.computer-option {
  justify-content: space-between;
  align-items: center;
}
.computer-option:last-child { padding-bottom: 0; }
.computer-option small {
  display: block;
  margin-top: 2px;
}
.computer-options:disabled { opacity: .65; }
@media (max-width: 640px) {
  .computer-metadata-grid { grid-template-columns: 1fr; }
}
@media (prefers-reduced-motion: reduce) {
  .computer-button, .computer-icon-button, .computer-status { transition: none; }
}
</style>
