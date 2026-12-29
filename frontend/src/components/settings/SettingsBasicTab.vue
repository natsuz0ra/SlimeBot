<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useTheme, type ThemePreference } from '@/composables/useTheme'
import AppSelect from '@/components/ui/AppSelect.vue'
import ToggleSwitch from '@/components/ui/ToggleSwitch.vue'
import AppTextInput from '@/components/ui/AppTextInput.vue'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import { CircleAlert, CircleCheck, Globe, Monitor, Plus, Terminal, Trash2 } from 'lucide-vue-next'
import type { SelectOption } from '@/components/ui/AppSelect.vue'
import type { LanguageCode } from '@/composables/useLanguagePreference'
import type { DesktopCLI, MacCLIStatus } from '@/types/desktopCLI'
import type { ApprovalAllowRule, ProxyTestResult, SandboxMode } from '@/types/settings'
import { APPROVAL_RULE_PRESETS, appendUniqueAllowRule, formatApprovalRuleSummary } from '@/utils/approvalRules'
import { getTerminalStatus, updateTerminalSettings, type TerminalStatus } from '@/api/terminal'
import { useTerminalStore } from '@/stores/terminal'
import { useToast } from '@/composables/useToast'

const props = defineProps<{
  language: LanguageCode
  languageSelectOptions: { value: LanguageCode; label: string }[]
  savingLanguage: boolean
  sandboxMode: SandboxMode
  sandboxModeOptions: SelectOption[]
  sandboxNetworkEnabled: boolean
  approvalAllowRules: ApprovalAllowRule[]
  proxyUrl: string
  proxyDirty: boolean
  proxyEnabled: boolean
  savingProxy: boolean
  testingProxy: boolean
  proxyTestResult: ProxyTestResult | null
  proxyTestError: string
  webSearchSummary: string
}>()

const emit = defineEmits<{
  openWebSearch: []
  languageChange: [value: LanguageCode]
  sandboxModeChange: [value: SandboxMode]
  sandboxNetworkChange: [value: boolean]
  approvalAllowRulesChange: [rules: ApprovalAllowRule[]]
  proxyUrlChange: [value: string]
  saveProxy: []
  testProxy: []
}>()

const { t } = useI18n()
const { themePreference, setThemePreference } = useTheme()
const themeSelectRef = ref<InstanceType<typeof AppSelect> | null>(null)
const themeOptions = computed<SelectOption[]>(() => [
  { value: 'system', label: t('themeSystem') },
  { value: 'light', label: t('themeLight') },
  { value: 'dark', label: t('themeDark') },
])
function onThemePreferenceChange(value: string) {
  if (value === 'system' || value === 'light' || value === 'dark') {
    const originEl = themeSelectRef.value?.$el
    setThemePreference(value as ThemePreference, {
      origin: originEl instanceof HTMLElement ? originEl : undefined,
    })
  }
}
const terminal = useTerminalStore()
const toast = useToast()
const terminalSettings = ref<TerminalStatus>()
const shellDraft = ref('')
const savingTerminal = ref(false)
const isDesktop = typeof window !== 'undefined' && Boolean(window.slimebotDesktop?.getCloseBehavior)
const desktopPlatform = typeof window !== 'undefined' ? window.slimebotDesktop?.platform : undefined
const desktopCLI = desktopPlatform === 'darwin' ? window.slimebotDesktop?.cli : undefined
const isMacDesktop = desktopPlatform === 'darwin' && Boolean(desktopCLI)
const cliStatus = ref<MacCLIStatus>()
const cliAction = ref<keyof DesktopCLI>()
const cliPath = computed(() => cliStatus.value?.conflictPath || cliStatus.value?.linkPath)
const cliHint = computed(() => {
  const cli = cliStatus.value
  if (!cli) return ''
  if (!cli.supported) return t('basicCliUnavailable')
  if (cli.status === 'relocate_required') return t('basicCliRelocateHint')
  if (cli.status === 'conflict') return t('basicCliConflictHint')
  if (cli.needsShellReload) return t('basicCliShellReload', { path: cli.profilePath })
  if (cli.status === 'installed' && !cli.inPath) return t('basicCliPathHint')
  return ''
})
const isWindows = desktopPlatform ? desktopPlatform === 'win32' : typeof navigator !== 'undefined' &&
  (/^win/i.test(navigator.platform) || /\bWindows\b/i.test(navigator.userAgent))
const closeBehavior = ref<'ask' | 'tray' | 'quit'>('ask')
const savingCloseBehavior = ref(false)
const closeBehaviorOptions = computed<SelectOption[]>(() => [
  { value: 'ask', label: t('desktopCloseAsk') },
  { value: 'tray', label: t('desktopCloseToTray') },
  { value: 'quit', label: t('desktopCloseQuit') },
])

const ruleToolDraft = ref('exec')
const rulePatternDraft = ref('')
const ruleWorkspaceDraft = ref('')
const ruleToolOptions = computed<SelectOption[]>(() => [
  { value: 'exec', label: t('approvalRuleToolExec') },
  { value: 'file_edit', label: t('approvalRuleToolFileEdit') },
  { value: 'file_write', label: t('approvalRuleToolFileWrite') },
  { value: 'mcp:*', label: t('approvalRuleToolMCPAll') },
])

function addCustomAllowRule() {
  const tool = ruleToolDraft.value.trim()
  if (!tool) return
  const next = appendUniqueAllowRule(props.approvalAllowRules, {
    tool,
    pattern: rulePatternDraft.value.trim() || undefined,
    workspace: ruleWorkspaceDraft.value.trim() || undefined,
    enabled: true,
  })
  rulePatternDraft.value = ''
  ruleWorkspaceDraft.value = ''
  emit('approvalAllowRulesChange', next)
}

function addPresetAllowRule(tool: string, pattern?: string) {
  const next = appendUniqueAllowRule(props.approvalAllowRules, {
    tool,
    pattern: pattern || undefined,
    enabled: true,
  })
  emit('approvalAllowRulesChange', next)
}

function toggleAllowRule(id: string, enabled: boolean) {
  emit(
    'approvalAllowRulesChange',
    props.approvalAllowRules.map(rule => rule.id === id ? { ...rule, enabled } : rule),
  )
}

function removeAllowRule(id: string) {
  emit(
    'approvalAllowRulesChange',
    props.approvalAllowRules.filter(rule => rule.id !== id),
  )
}

async function loadCloseBehavior() {
  if (!isDesktop) return
  try {
    const value = await window.slimebotDesktop?.getCloseBehavior?.()
    if (value === 'ask' || value === 'tray' || value === 'quit') closeBehavior.value = value
  } catch {
    // Keep default fallback.
  }
}

async function onCloseBehaviorChange(value: string) {
  if (!isDesktop || savingCloseBehavior.value) return
  if (value !== 'ask' && value !== 'tray' && value !== 'quit') return
  const previous = closeBehavior.value
  closeBehavior.value = value
  savingCloseBehavior.value = true
  try {
    await window.slimebotDesktop?.setCloseBehavior?.(value)
  } catch {
    closeBehavior.value = previous
    toast.error(t('desktopCloseSaveFailed'))
  } finally {
    savingCloseBehavior.value = false
  }
}

async function loadTerminal() {
  terminalSettings.value = await getTerminalStatus()
  shellDraft.value = terminalSettings.value.defaultShell
}

async function saveTerminal(enabled?: boolean) {
  if (savingTerminal.value) return
  savingTerminal.value = true
  try {
    await updateTerminalSettings({ enabled, defaultShell: shellDraft.value })
    await Promise.all([loadTerminal(), terminal.refresh()])
  } catch {
    toast.error(t('terminalError'))
  } finally {
    savingTerminal.value = false
  }
}

async function manageCLI(action: keyof DesktopCLI) {
  if (!desktopCLI || cliAction.value) return
  cliAction.value = action
  try {
    const result = await desktopCLI[action]()
    cliStatus.value = result
    if (action === 'install') {
      if (result.status === 'installed') toast.success(t('basicCliInstallSuccess'))
      else toast.error(t('basicCliInstallFailed'))
    }
    if (action === 'uninstall') toast.success(t('basicCliUninstallSuccess'))
  } catch {
    const errorKey = {
      status: 'basicCliCheckFailed', install: 'basicCliInstallFailed', uninstall: 'basicCliUninstallFailed',
    }[action]
    toast.error(t(errorKey))
    if (action !== 'status') cliStatus.value = await desktopCLI.status().catch(() => cliStatus.value)
  } finally {
    cliAction.value = undefined
  }
}

onMounted(() => {
  void loadTerminal().catch(() => toast.error(t('terminalError')))
  void loadCloseBehavior()
  if (isMacDesktop) void manageCLI('status')
})
</script>

<template>
  <div class="basic-settings">
    <section aria-labelledby="basic-appearance-heading">
      <h3 id="basic-appearance-heading" class="basic-heading">
        <Monitor :size="17" :stroke-width="1.75" aria-hidden="true" />
        {{ t('basicAppearanceWindow') }}
      </h3>
      <div class="settings-card basic-card">
        <div class="basic-row">
          <span class="basic-label">{{ t('themeSetting') }}</span>
          <AppSelect
            ref="themeSelectRef"
            class="basic-select"
            :model-value="themePreference"
            :options="themeOptions"
            :aria-label="t('themeSetting')"
            @update:model-value="onThemePreferenceChange"
          />
        </div>
        <div class="basic-row">
          <span class="basic-label">{{ t('language') }}</span>
          <AppSelect
            class="basic-select"
            :model-value="language"
            :options="languageSelectOptions"
            :disabled="savingLanguage"
            :aria-label="t('selectLanguage')"
            @update:model-value="emit('languageChange', $event as LanguageCode)"
          />
        </div>
        <div v-if="isDesktop" class="basic-row">
          <div>
            <div class="basic-label">{{ t('desktopCloseSetting') }}</div>
            <p class="basic-description">{{ t('desktopCloseSettingHint') }}</p>
          </div>
          <AppSelect
            class="basic-select"
            :model-value="closeBehavior"
            :options="closeBehaviorOptions"
            :disabled="savingCloseBehavior"
            :aria-label="t('desktopCloseSetting')"
            @update:model-value="onCloseBehaviorChange"
          />
        </div>
      </div>
    </section>

    <section aria-labelledby="basic-connection-heading">
      <h3 id="basic-connection-heading" class="basic-heading">
        <Globe :size="17" :stroke-width="1.75" aria-hidden="true" />
        {{ t('basicNetworkSearch') }}
      </h3>
      <div class="settings-card basic-card">
        <div class="basic-block">
          <div class="basic-row-heading">
            <div>
              <h4 class="basic-label">{{ t('proxySetting') }}</h4>
              <p class="basic-description">{{ t('proxyDescription') }}</p>
            </div>
            <span class="proxy-status" :class="{ 'proxy-status-on': proxyEnabled }">
              <span class="control-label">{{ t(proxyEnabled ? 'proxyEnabled' : 'proxyDisabled') }}</span>
            </span>
          </div>
          <label for="settings-proxy-url" class="basic-input-label">{{ t('proxyAddress') }}</label>
          <div class="basic-field">
            <AppTextInput
              id="settings-proxy-url"
              :model-value="proxyUrl"
              placeholder="http://127.0.0.1:7890"
              autocomplete="off"
              spellcheck="false"
              aria-describedby="settings-proxy-hint settings-proxy-test-hint"
              @update:model-value="emit('proxyUrlChange', $event)"
              @keydown.enter="proxyDirty && !savingProxy && emit('saveProxy')"
            />
            <div class="basic-actions">
              <button
                type="button" class="account-edit-btn settings-action-text basic-button"
                :disabled="testingProxy" :aria-busy="testingProxy" @click="emit('testProxy')"
              >
                <LoadingSpinner v-if="testingProxy" size-class="w-3.5 h-3.5" aria-hidden="true" />
                <span class="control-label">{{ t(testingProxy ? 'proxyTesting' : 'proxyTestConnection') }}</span>
              </button>
              <button
                type="button" class="btn-primary basic-button"
                :disabled="!proxyDirty || savingProxy" @click="emit('saveProxy')"
              >
                <span class="control-label">{{ t(savingProxy ? 'saving' : 'save') }}</span>
              </button>
            </div>
          </div>
          <div class="basic-help">
            <p id="settings-proxy-hint">{{ t('proxyHint') }}</p>
            <p id="settings-proxy-test-hint">{{ t('proxyTestHint') }}</p>
          </div>
          <div role="status" aria-live="polite" aria-atomic="true">
            <div v-if="proxyTestResult || proxyTestError" class="proxy-result" :class="{ 'proxy-result-error': proxyTestError || !proxyTestResult?.success }">
              <component :is="proxyTestResult?.success ? CircleCheck : CircleAlert" :size="17" :stroke-width="1.75" class="proxy-result-icon" aria-hidden="true" />
              <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
                  <span class="basic-label">{{ t(proxyTestResult?.success ? 'proxyTestSuccess' : 'proxyTestFailure') }}</span>
                  <span v-if="proxyTestResult" class="basic-description tabular-nums">{{ proxyTestResult.latencyMs }} ms<span v-if="proxyTestResult.statusCode"> · HTTP {{ proxyTestResult.statusCode }}</span></span>
                </div>
                <p v-if="proxyTestError" class="basic-description">{{ t(proxyTestError) }}</p>
                <template v-else-if="proxyTestResult">
                  <p class="basic-description">{{ t(`proxyTestRoute_${proxyTestResult.route}`) }}</p>
                  <p v-if="proxyTestResult.errorCode" class="basic-description">{{ t(`proxyTestError_${proxyTestResult.errorCode}`) }}</p>
                  <p class="basic-description break-all">{{ t('proxyTestTarget', { target: proxyTestResult.targetUrl }) }}</p>
                </template>
              </div>
            </div>
          </div>
        </div>
        <div class="basic-row">
          <div>
            <div class="basic-label">{{ t('webSearchSetting') }}</div>
            <p class="basic-description">{{ webSearchSummary }}</p>
          </div>
          <button type="button" class="account-edit-btn settings-action-text basic-button" @click="emit('openWebSearch')">
            <span class="control-label">{{ t('settingsEditAction') }}</span>
          </button>
        </div>
      </div>
    </section>

    <section aria-labelledby="basic-execution-heading">
      <h3 id="basic-execution-heading" class="basic-heading">
        <Terminal :size="17" :stroke-width="1.75" aria-hidden="true" />
        {{ t('basicExecutionTerminal') }}
      </h3>
      <div class="settings-card basic-card">
        <div class="basic-row">
          <span class="basic-label">{{ t('sandboxMode') }}</span>
          <AppSelect
            class="basic-select"
            :model-value="sandboxMode"
            :options="sandboxModeOptions"
            :aria-label="t('sandboxMode')"
            @update:model-value="emit('sandboxModeChange', $event as SandboxMode)"
          />
        </div>
        <div class="basic-row">
          <div>
            <div id="settings-sandbox-network" class="basic-label">{{ t('sandboxNetwork') }}</div>
            <p v-if="isWindows" class="basic-description">{{ t('sandboxWindowsHint') }}</p>
          </div>
          <ToggleSwitch
            :model-value="sandboxNetworkEnabled" role="switch" :aria-checked="sandboxNetworkEnabled"
            aria-labelledby="settings-sandbox-network" @update:model-value="emit('sandboxNetworkChange', $event)"
          />
        </div>
        <div class="basic-block approval-rules-block">
          <div class="basic-row-heading">
            <div>
              <div class="basic-label">{{ t('approvalRulesTitle') }}</div>
              <p class="basic-description">{{ t('approvalRulesDescription') }}</p>
            </div>
            <span v-if="approvalAllowRules.length" class="approval-rules-count">
              {{ approvalAllowRules.length }}
            </span>
          </div>
          <div class="approval-rules-presets">
            <span class="approval-rules-presets-label">{{ t('approvalRulesQuickAdd') }}</span>
            <button
              v-for="preset in APPROVAL_RULE_PRESETS"
              :key="`${preset.tool}:${preset.pattern || ''}`"
              type="button"
              class="approval-rule-preset-chip"
              @click="addPresetAllowRule(preset.tool, preset.pattern)"
            >
              <Plus :size="11" aria-hidden="true" />
              <span class="control-label">{{ preset.label }}</span>
            </button>
          </div>
          <div class="approval-rule-composer">
            <div class="approval-rule-row">
              <AppSelect
                class="approval-rule-tool"
                :model-value="ruleToolDraft"
                :options="ruleToolOptions"
                :aria-label="t('approvalRuleToolLabel')"
                @update:model-value="ruleToolDraft = String($event)"
              />
              <AppTextInput
                v-model="rulePatternDraft"
                class="approval-rule-input"
                :placeholder="t('approvalRulePatternPlaceholder')"
                spellcheck="false"
                @keydown.enter="addCustomAllowRule"
              />
            </div>
            <div class="approval-rule-row approval-rule-row--submit">
              <AppTextInput
                v-model="ruleWorkspaceDraft"
                class="approval-rule-input"
                :placeholder="t('approvalRuleWorkspacePlaceholder')"
                spellcheck="false"
                @keydown.enter="addCustomAllowRule"
              />
              <button type="button" class="btn-primary basic-button approval-rule-add-btn" @click="addCustomAllowRule">
                <Plus :size="13" aria-hidden="true" />
                <span class="control-label">{{ t('approvalRuleAddAction') }}</span>
              </button>
            </div>
          </div>
          <div v-if="approvalAllowRules.length" class="approval-rule-list">
            <div v-for="rule in approvalAllowRules" :key="rule.id" class="approval-rule-item">
              <div class="approval-rule-info">
                <code class="approval-rule-summary">{{ formatApprovalRuleSummary(rule) }}</code>
                <span class="approval-rule-scope">{{ rule.workspace || t('approvalRuleScopeGlobal') }}</span>
              </div>
              <div class="approval-rule-controls">
                <ToggleSwitch
                  :model-value="rule.enabled"
                  role="switch"
                  :aria-checked="rule.enabled"
                  :aria-label="formatApprovalRuleSummary(rule)"
                  @update:model-value="toggleAllowRule(rule.id, $event)"
                />
                <button
                  type="button"
                  class="approval-rule-delete"
                  :aria-label="t('delete')"
                  @click="removeAllowRule(rule.id)"
                >
                  <Trash2 :size="14" aria-hidden="true" />
                </button>
              </div>
            </div>
          </div>
          <p v-else class="approval-rules-empty">{{ t('approvalRulesEmpty') }}</p>
        </div>
        <template v-if="terminalSettings">
          <div class="basic-row">
            <div>
              <div id="settings-terminal-enabled" class="basic-label">{{ t('terminalEnable') }}</div>
              <p v-if="terminalSettings.lockedByEnv" class="basic-description terminal-env"><code>SLIMEBOT_TERMINAL_ENABLED=false</code></p>
            </div>
            <ToggleSwitch
              :model-value="terminalSettings.enabled" :disabled="terminalSettings.lockedByEnv || savingTerminal"
              aria-labelledby="settings-terminal-enabled" role="switch" :aria-checked="terminalSettings.enabled"
              @update:model-value="saveTerminal"
            />
          </div>
          <div class="basic-row basic-shell-row">
            <label for="settings-terminal-shell" class="basic-label">{{ t('terminalDefaultShell') }}</label>
            <div class="basic-field">
              <AppTextInput
                id="settings-terminal-shell" v-model="shellDraft"
                :placeholder="terminalSettings.detectedShell || t('terminalSystemShell')" spellcheck="false"
                @keydown.enter="saveTerminal()"
              />
              <button
                type="button" class="btn-primary basic-button"
                :disabled="savingTerminal || shellDraft === terminalSettings.defaultShell" @click="saveTerminal()"
              ><span class="control-label">{{ t('save') }}</span></button>
            </div>
          </div>
        </template>
        <div v-if="isMacDesktop" class="basic-block cli-block" :aria-busy="Boolean(cliAction)">
          <div class="cli-header">
            <div class="cli-heading-copy">
              <div class="cli-title-line">
                <span class="basic-label">{{ t('basicCliTitle') }}</span>
                <span v-if="cliStatus?.supported" class="cli-status" :class="`cli-status-${cliStatus.status}`" role="status">
                  <span class="control-label">{{ t(`basicCliStatus_${cliStatus.status}`) }}</span>
                </span>
              </div>
              <p class="basic-description">{{ t('basicCliDescription') }}</p>
            </div>
            <div class="basic-actions cli-actions">
              <button
                v-if="cliStatus?.supported && ['not_installed', 'stale', 'relocate_required'].includes(cliStatus.status)"
                type="button" class="btn-primary basic-button"
                :disabled="Boolean(cliAction) || cliStatus.status === 'relocate_required'" @click="manageCLI('install')"
              >
                <LoadingSpinner v-if="cliAction === 'install'" size-class="w-3.5 h-3.5" tone="current" aria-hidden="true" />
                <span class="control-label">{{ t(cliStatus.status === 'stale' ? 'basicCliRepair' : 'basicCliInstall') }}</span>
              </button>
              <button
                v-if="cliStatus?.supported && (cliStatus.status === 'installed' || cliStatus.status === 'stale')"
                type="button" class="account-edit-btn settings-action-text basic-button"
                :disabled="Boolean(cliAction)" @click="manageCLI('uninstall')"
              >
                <LoadingSpinner v-if="cliAction === 'uninstall'" size-class="w-3.5 h-3.5" aria-hidden="true" />
                <span class="control-label">{{ t('basicCliUninstall') }}</span>
              </button>
              <button
                v-if="!cliStatus?.supported || cliStatus.status === 'relocate_required' || cliStatus.status === 'conflict'"
                type="button" class="account-edit-btn settings-action-text basic-button"
                :disabled="Boolean(cliAction)" @click="manageCLI('status')"
              >
                <LoadingSpinner v-if="cliAction === 'status'" size-class="w-3.5 h-3.5" aria-hidden="true" />
                <span class="control-label">{{ t('basicCliRecheck') }}</span>
              </button>
            </div>
          </div>
          <div v-if="cliPath || cliHint" class="basic-help cli-meta" role="status">
            <code v-if="cliPath" class="break-all font-mono">{{ cliPath }}</code>
            <p v-if="cliHint" class="break-words">{{ cliHint }}</p>
          </div>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.basic-settings {
  display: grid;
  gap: 15px;
  container-type: inline-size;
}
.basic-heading {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0 0 8px 2px;
  color: var(--text-primary);
  font-size: 15px;
  font-weight: 650;
  line-height: 22px;
}
.basic-heading svg {
  flex: none;
  color: var(--text-secondary);
}
.basic-card {
  border-radius: 12px;
}
.basic-card > * + * {
  border-top: 1px solid var(--border-subtle);
}
.basic-row,
.basic-row-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.approval-rules-block {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.approval-rules-count {
  flex: none;
  padding: 2px 7px;
  border-radius: 999px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-subtle);
  color: var(--text-secondary);
  font-size: 11px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.approval-rules-presets {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.approval-rules-presets-label {
  font-size: 12px;
  color: var(--text-muted);
}
.approval-rule-preset-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 25px;
  padding: 0 8px;
  border-radius: 6px;
  border: 1px solid var(--border-subtle);
  background: var(--input-bg);
  color: var(--text-secondary);
  font-family: var(--font-mono);
  font-size: 12px;
  cursor: pointer;
  transition: background-color 120ms ease, color 120ms ease, border-color 120ms ease;
}
.approval-rule-preset-chip:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
  border-color: var(--border-default, var(--border-subtle));
}
.approval-rule-composer {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 10px;
  border-radius: 10px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-subtle);
}
.approval-rule-row {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: 8px;
  align-items: center;
}
.approval-rule-row--submit {
  grid-template-columns: minmax(0, 1fr) auto;
}
.approval-rule-tool {
  min-width: 0;
  max-width: 220px;
}
.approval-rule-tool :deep(.select-trigger) {
  height: 34px;
  padding: 0 10px 0 11px;
  border-radius: 8px;
  font-size: 13px;
  line-height: 1.25;
}
.approval-rule-input {
  min-width: 0;
}
.approval-rule-row :deep(.app-input) {
  height: 34px;
  padding: 0 10px;
  border-radius: 8px;
  font-size: 13px;
}
.approval-rule-add-btn {
  padding: 0 12px;
  font-size: 13px;
}
@container (max-width: 500px) {
  .approval-rule-row,
  .approval-rule-row--submit {
    grid-template-columns: 1fr;
  }
  .approval-rule-tool {
    max-width: none;
    width: 100%;
  }
  .approval-rule-tool :deep(.select-trigger) {
    width: 100%;
    justify-content: space-between;
  }
}
.approval-rule-list {
  display: flex;
  flex-direction: column;
  border: 1px solid var(--border-subtle);
  border-radius: 10px;
  overflow: hidden;
  background: var(--input-bg);
}
.approval-rule-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 9px 12px;
}
.approval-rule-item + .approval-rule-item {
  border-top: 1px solid var(--border-subtle);
}
.approval-rule-info {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex-wrap: wrap;
}
.approval-rule-summary {
  font-family: var(--font-mono);
  font-size: 12px;
  color: var(--text-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.approval-rule-scope {
  padding: 1px 6px;
  border-radius: 5px;
  background: var(--bg-subtle);
  font-size: 11px;
  color: var(--text-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.approval-rules-empty {
  margin: 0;
  font-size: 12px;
  color: var(--text-muted);
}
.approval-rule-controls {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}
.approval-rule-delete {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  border-radius: 6px;
  border: 0;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
}
.approval-rule-delete:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}
.basic-row {
  min-height: 55px;
  padding: 10px 16px;
}
.basic-row > div:first-child,
.basic-row-heading > div {
  min-width: 0;
}
.basic-select {
  width: auto;
  max-width: min(260px, 54%);
  flex: none;
}
.basic-select :deep(.select-trigger) {
  height: 34px;
  padding: 0 10px 0 12px;
  border-radius: 9px;
  font-size: 13px;
  line-height: 1.25;
  color: var(--text-primary);
}
.basic-label {
  color: var(--text-primary);
  font-size: 14px;
  font-weight: 550;
  line-height: 20px;
}
.basic-description,
.basic-help {
  color: var(--text-secondary);
  font-size: 13px;
  line-height: 1.5;
}
.basic-description { margin-top: 2px; }
.basic-block { padding: 14px 16px; }
.basic-row-heading { align-items: flex-start; }
.basic-input-label {
  display: block;
  margin: 12px 0 5px;
  color: var(--text-secondary);
  font-size: 13px;
  font-weight: 500;
}
.basic-field,
.basic-actions {
  display: flex;
  gap: 8px;
  min-width: 0;
}
.basic-field {
  align-items: center;
}
.basic-field > :is(input, .basic-actions) { min-width: 0; }
.basic-field > input { flex: 1; }
.basic-actions { flex: none; }
.basic-button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  gap: 6px;
  min-height: 34px;
  padding: 0 10px;
  border-radius: 8px;
  font-size: 13px;
  font-weight: 550;
  line-height: 1.25;
  cursor: pointer;
}
.basic-button.btn-primary {
  min-width: 60px;
  color: white;
  transition: background-color 150ms ease, opacity 150ms ease;
}
.basic-button:focus-visible {
  outline: 2px solid var(--sb-brand);
  outline-offset: 2px;
}
.basic-button:disabled {
  box-shadow: none;
  opacity: .48;
  cursor: not-allowed;
}
.basic-help {
  display: grid;
  gap: 2px;
  margin-top: 7px;
}
.basic-shell-row .basic-field { width: min(320px, 66%); }
.terminal-env { overflow-wrap: anywhere; }
.proxy-status,
.cli-status {
  flex: none;
  padding: 3px 8px;
  border-radius: 6px;
  color: var(--text-secondary);
  background: var(--bg-subtle);
  font-size: 12px;
  line-height: 17px;
}
.proxy-status-on {
  color: var(--sb-brand);
  background: var(--primary-alpha-12);
}
.cli-block {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.cli-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
.cli-heading-copy {
  min-width: 0;
  flex: 1 1 220px;
}
.cli-title-line {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.cli-actions {
  margin-top: 0;
  flex-shrink: 0;
}
.cli-meta {
  display: flex;
  flex-direction: column;
  gap: 3px;
  margin-top: 0;
  padding: 8px 11px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-subtle);
  font-size: 12px;
}
.cli-meta code {
  color: var(--text-primary);
  font-size: 12px;
}
.cli-meta p {
  margin: 0;
  color: var(--text-secondary);
}
.cli-status-installed {
  color: var(--color-success);
  background: color-mix(in srgb, var(--color-success) 12%, transparent);
}
.cli-status-stale,
.cli-status-relocate_required {
  color: var(--color-warning);
  background: var(--warning-alpha-12);
}
.cli-status-conflict {
  color: var(--color-danger);
  background: var(--danger-alpha-12);
}
.proxy-result {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin-top: 10px;
  padding: 9px 10px;
  border: 1px solid var(--primary-alpha-20);
  border-radius: 8px;
  background: var(--primary-alpha-05);
}
.proxy-result-icon {
  flex: none;
  margin-top: 1px;
  color: var(--sb-brand);
}
.proxy-result-error {
  border-color: var(--danger-alpha-20);
  background: var(--danger-alpha-04);
}
.proxy-result-error .proxy-result-icon { color: var(--color-danger); }
@container (max-width: 420px) {
  .basic-block .basic-field,
  .basic-shell-row {
    align-items: stretch;
    flex-direction: column;
  }
  .basic-actions { justify-content: flex-end; }
  .basic-shell-row .basic-field { width: 100%; }
}
@container (max-width: 250px) {
  .basic-row, .basic-block { padding-inline: 10px; }
  .basic-row:has(.basic-select), .basic-row-heading {
    align-items: flex-start;
    flex-direction: column;
    gap: 6px;
  }
  .basic-select { width: 100%; }
  .basic-field, .basic-actions { flex-wrap: wrap; }
}
@media (prefers-reduced-motion: reduce) {
  .basic-button { transition: none; }
}
</style>
