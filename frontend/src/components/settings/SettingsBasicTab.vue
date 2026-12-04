<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useTheme, type ThemePreference } from '@/composables/useTheme'
import LanguageSwitcher from '@/components/ui/LanguageSwitcher.vue'
import AppSelect from '@/components/ui/AppSelect.vue'
import ToggleSwitch from '@/components/ui/ToggleSwitch.vue'
import AppTextInput from '@/components/ui/AppTextInput.vue'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import { CircleAlert, CircleCheck, Globe, Mic } from 'lucide-vue-next'
import type { SelectOption } from '@/components/ui/AppSelect.vue'
import type { LanguageCode } from '@/composables/useLanguagePreference'
import type { ProxyTestResult, SandboxMode } from '@/types/settings'
import { getTerminalStatus, updateTerminalSettings, type TerminalStatus } from '@/api/terminal'
import { voiceAPI, voiceSettingsChanged, type UpdateVoiceSettingsPayload, type VoiceProvider, type VoiceStatus } from '@/api/voice'
import { resolveBrowserVoice } from '@/composables/chat/useVoiceInput'
import { VOICE_INPUT_ENABLED } from '@/utils/voiceInput'
import { useTerminalStore } from '@/stores/terminal'
import { useToast } from '@/composables/useToast'

const props = defineProps<{
  language: LanguageCode
  languageSelectOptions: { value: LanguageCode; label: string }[]
  savingLanguage: boolean
  sandboxMode: SandboxMode
  sandboxModeOptions: SelectOption[]
  sandboxNetworkEnabled: boolean
  proxyUrl: string
  proxyDirty: boolean
  proxyEnabled: boolean
  savingProxy: boolean
  testingProxy: boolean
  proxyTestResult: ProxyTestResult | null
  proxyTestError: string
}>()

const emit = defineEmits<{
  openWebSearch: []
  languageChange: [value: LanguageCode]
  sandboxModeChange: [value: SandboxMode]
  sandboxNetworkChange: [value: boolean]
  proxyUrlChange: [value: string]
  saveProxy: []
  testProxy: []
}>()

const { t } = useI18n()
const { themePreference, setThemePreference } = useTheme()
const themeOptions = computed<SelectOption[]>(() => [
  { value: 'system', label: t('themeSystem') },
  { value: 'light', label: t('themeLight') },
  { value: 'dark', label: t('themeDark') },
])
function onThemePreferenceChange(value: string) {
  if (value === 'system' || value === 'light' || value === 'dark') {
    setThemePreference(value as ThemePreference)
  }
}
const terminal = useTerminalStore()
const toast = useToast()
const terminalSettings = ref<TerminalStatus>()
const shellDraft = ref('')
const savingTerminal = ref(false)
const isDesktop = typeof window !== 'undefined' && Boolean(window.slimebotDesktop?.getCloseBehavior)
const desktopPlatform = typeof window !== 'undefined' ? window.slimebotDesktop?.platform : undefined
const isWindows = desktopPlatform ? desktopPlatform === 'win32' : typeof navigator !== 'undefined' &&
  (/^win/i.test(navigator.platform) || /\bWindows\b/i.test(navigator.userAgent))
const closeBehavior = ref<'ask' | 'tray' | 'quit'>('ask')
const savingCloseBehavior = ref(false)
const closeBehaviorOptions = computed<SelectOption[]>(() => [
  { value: 'ask', label: t('desktopCloseAsk') },
  { value: 'tray', label: t('desktopCloseToTray') },
  { value: 'quit', label: t('desktopCloseQuit') },
])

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

const voice = ref<VoiceStatus>()
const voiceDraft = reactive({ provider: 'auto' as VoiceProvider, baseUrl: '', apiKey: '', model: '', language: 'auto' })
const savingVoice = ref(false)
const voiceLoadFailed = ref(false)
const voiceProviders = computed<SelectOption[]>(() => [
  { value: 'auto', label: t('voiceProviderAuto') },
  { value: 'openai', label: t('voiceProviderOpenAI') },
  { value: 'browser', label: t('voiceProviderBrowser') },
])
const voiceLanguages = computed<SelectOption[]>(() => {
  const browserMode = voiceDraft.provider === 'browser' ||
    (voiceDraft.provider === 'auto' && voice.value?.provider === 'auto' && resolveBrowserVoice(voice.value))
  const options = [
    { value: 'auto', label: t(browserMode ? 'voiceLanguageBrowserDefault' : 'voiceLanguageAuto') },
    { value: 'zh', label: t('voiceLanguageChinese') },
    { value: 'en', label: t('voiceLanguageEnglish') },
    { value: 'ja', label: t('voiceLanguageJapanese') },
  ]
  if (!options.some(option => option.value === voiceDraft.language)) {
    options.push({ value: voiceDraft.language, label: voiceDraft.language })
  }
  return options
})
const voiceReady = computed(() => Boolean(voice.value?.enabled && (
  voice.value.effectiveProvider === 'openai' || resolveBrowserVoice(voice.value)
)))
const voiceBadge = computed(() => {
  const status = voice.value
  if (!status?.enabled) return t('voiceDisabled')
  if (status.effectiveProvider === 'openai') return t('voiceReadyModel', { model: status.effectiveModel })
  if (resolveBrowserVoice(status)) return t('voiceReadyBrowser')
  return t(status.provider === 'browser' ? 'voiceSpeechUnavailable' : 'voiceUnconfigured')
})
const voiceChanges = computed<UpdateVoiceSettingsPayload>(() => {
  const status = voice.value
  if (!status) return {}
  const data: UpdateVoiceSettingsPayload = {}
  if (voiceDraft.provider !== status.provider) data.provider = voiceDraft.provider
  if (voiceDraft.language !== status.language) data.language = voiceDraft.language
  if (voiceDraft.provider !== 'browser') {
    if (voiceDraft.baseUrl.trim() !== status.baseUrl) data.baseUrl = voiceDraft.baseUrl.trim()
    if (voiceDraft.model.trim() !== status.model) data.model = voiceDraft.model.trim()
    if (voiceDraft.apiKey.trim()) data.apiKey = voiceDraft.apiKey.trim()
  }
  return data
})

function syncVoiceDraft(status: VoiceStatus) {
  const { provider, baseUrl, model, language } = status
  Object.assign(voiceDraft, { provider, baseUrl, model, language, apiKey: '' })
}

async function loadVoice() {
  voiceLoadFailed.value = false
  try {
    voice.value = await voiceAPI.status()
    syncVoiceDraft(voice.value)
  } catch {
    voiceLoadFailed.value = true
  }
}

async function saveVoice(settings: UpdateVoiceSettingsPayload, syncDraft = false) {
  if (savingVoice.value) return
  savingVoice.value = true
  try {
    voice.value = await voiceAPI.updateSettings(settings)
    if (syncDraft) syncVoiceDraft(voice.value)
    if (settings.clearApiKey) voiceDraft.apiKey = ''
    window.dispatchEvent(new Event(voiceSettingsChanged))
  } catch {
    toast.error(t('voiceSettingsSaveFailed'))
  } finally {
    savingVoice.value = false
  }
}

onMounted(() => {
  void loadTerminal().catch(() => toast.error(t('terminalError')))
  void loadCloseBehavior()
  if (VOICE_INPUT_ENABLED) void loadVoice()
})
</script>

<template>
  <div>
    <div class="settings-card flex items-center justify-between gap-3 px-4 py-3.5 rounded-xl mb-2">
      <span class="settings-field-label">{{ t('themeSetting') }}</span>
      <AppSelect
        :model-value="themePreference"
        :options="themeOptions"
        :aria-label="t('themeSetting')"
        @update:model-value="onThemePreferenceChange"
      />
    </div>
    <div class="settings-card flex items-center justify-between px-4 py-3.5 rounded-xl">
      <span class="settings-field-label">{{ t('language') }}</span>
      <LanguageSwitcher
        :model-value="language"
        :options="languageSelectOptions"
        :disabled="savingLanguage"
        shadow-mode="none"
        :aria-label="t('selectLanguage')"
        @update:model-value="emit('languageChange', $event as LanguageCode)"
      />
    </div>
    <div v-if="isDesktop" class="settings-card flex items-center justify-between gap-3 px-4 py-3.5 rounded-xl mt-2">
      <div class="min-w-0">
        <div class="settings-field-label">{{ t('desktopCloseSetting') }}</div>
        <p class="proxy-help settings-item-sub mt-0.5">{{ t('desktopCloseSettingHint') }}</p>
      </div>
      <AppSelect
        :model-value="closeBehavior"
        :options="closeBehaviorOptions"
        :disabled="savingCloseBehavior"
        :aria-label="t('desktopCloseSetting')"
        @update:model-value="onCloseBehaviorChange"
      />
    </div>
    <div class="settings-card px-4 py-4 rounded-xl mt-2">
      <div class="flex items-start justify-between gap-3">
        <div class="flex items-start gap-3 min-w-0">
          <span class="settings-icon-tile size-[34px]"><Globe :size="18" :stroke-width="1.75" aria-hidden="true" /></span>
          <div>
            <div class="settings-field-label">{{ t('proxySetting') }}</div>
            <p class="proxy-help settings-item-sub mt-0.5">{{ t('proxyDescription') }}</p>
          </div>
        </div>
        <span class="proxy-status flex-shrink-0" :class="proxyEnabled ? 'proxy-status-on' : ''">{{ t(proxyEnabled ? 'proxyEnabled' : 'proxyDisabled') }}</span>
      </div>
      <div class="mt-4">
        <label for="settings-proxy-url" class="proxy-help settings-dialog-label block mb-1.5">{{ t('proxyAddress') }}</label>
        <div class="flex flex-wrap sm:flex-nowrap gap-2">
          <AppTextInput
            id="settings-proxy-url"
            :model-value="proxyUrl"
            placeholder="http://127.0.0.1:7890"
            autocomplete="off"
            spellcheck="false"
            aria-describedby="settings-proxy-hint settings-proxy-test-hint"
            class="min-w-0 flex-1"
            @update:model-value="emit('proxyUrlChange', $event)"
            @keydown.enter="proxyDirty && !savingProxy && emit('saveProxy')"
          />
          <button type="button" class="proxy-save min-w-[72px] flex-shrink-0 px-4 rounded-xl cursor-pointer transition-colors duration-200" :disabled="!proxyDirty || savingProxy" @click="emit('saveProxy')">
            {{ t(savingProxy ? 'saving' : 'save') }}
          </button>
        </div>
        <p id="settings-proxy-hint" class="proxy-help settings-item-sub mt-2">{{ t('proxyHint') }}</p>
        <div class="flex items-center justify-between gap-3 mt-3">
          <p id="settings-proxy-test-hint" class="proxy-help settings-item-sub min-w-0">{{ t('proxyTestHint') }}</p>
          <button
            type="button"
            class="proxy-test flex-shrink-0 flex items-center justify-center gap-2 px-3 py-2 rounded-lg cursor-pointer account-edit-btn settings-action-text"
            :disabled="testingProxy"
            :aria-busy="testingProxy"
            @click="emit('testProxy')"
          >
            <LoadingSpinner v-if="testingProxy" size-class="w-3.5 h-3.5" aria-hidden="true" />
            {{ t(testingProxy ? 'proxyTesting' : 'proxyTestConnection') }}
          </button>
        </div>
        <div role="status" aria-live="polite" aria-atomic="true">
          <div v-if="proxyTestResult || proxyTestError" class="proxy-result rounded-lg px-3 py-3 mt-3" :class="{ 'proxy-result-error': proxyTestError || !proxyTestResult?.success }">
            <div class="flex items-start gap-2.5">
              <component :is="proxyTestResult?.success ? CircleCheck : CircleAlert" :size="18" :stroke-width="1.75" class="proxy-result-icon flex-shrink-0 mt-0.5" aria-hidden="true" />
              <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
                  <span class="settings-field-label">{{ t(proxyTestResult?.success ? 'proxyTestSuccess' : 'proxyTestFailure') }}</span>
                  <span v-if="proxyTestResult" class="proxy-help settings-item-sub tabular-nums">{{ proxyTestResult.latencyMs }} ms<span v-if="proxyTestResult.statusCode"> · HTTP {{ proxyTestResult.statusCode }}</span></span>
                </div>
                <p v-if="proxyTestError" class="proxy-help settings-item-sub mt-1">{{ t(proxyTestError) }}</p>
                <template v-else-if="proxyTestResult">
                  <p class="proxy-help settings-item-sub mt-1">{{ t(`proxyTestRoute_${proxyTestResult.route}`) }}</p>
                  <p v-if="proxyTestResult.errorCode" class="proxy-help settings-item-sub mt-1">{{ t(`proxyTestError_${proxyTestResult.errorCode}`) }}</p>
                  <p class="proxy-help settings-item-sub mt-1 break-all">{{ t('proxyTestTarget', { target: proxyTestResult.targetUrl }) }}</p>
                </template>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
    <div class="settings-card px-4 py-3.5 rounded-xl mt-2">
      <div class="flex items-center justify-between gap-3">
        <span class="settings-field-label">{{ t('sandboxMode') }}</span>
        <AppSelect
          :model-value="sandboxMode"
          :options="sandboxModeOptions"
          @update:model-value="emit('sandboxModeChange', $event as SandboxMode)"
        />
      </div>
      <div class="mt-3 flex items-center justify-between gap-3 settings-field-label">
        <span>{{ t('sandboxNetwork') }}</span>
        <ToggleSwitch :model-value="sandboxNetworkEnabled" @update:model-value="emit('sandboxNetworkChange', $event)" />
      </div>
      <p v-if="isWindows" class="settings-item-sub mt-2">{{ t('sandboxWindowsHint') }}</p>
    </div>
    <section v-if="terminalSettings" class="settings-card px-4 py-3.5 rounded-xl mt-2">
      <div class="flex items-center justify-between gap-3">
        <label id="settings-terminal-enabled" class="settings-field-label">{{ t('terminalEnable') }}</label>
        <ToggleSwitch
          :model-value="terminalSettings.enabled" :disabled="terminalSettings.lockedByEnv || savingTerminal"
          aria-labelledby="settings-terminal-enabled" role="switch" :aria-checked="terminalSettings.enabled"
          @update:model-value="saveTerminal"
        />
      </div>
      <p v-if="terminalSettings.lockedByEnv" class="settings-item-sub mt-1"><code>SLIMEBOT_TERMINAL_ENABLED=false</code></p>
      <label for="settings-terminal-shell" class="settings-dialog-label block mt-3 mb-1.5">{{ t('terminalDefaultShell') }}</label>
      <div class="flex gap-2">
        <AppTextInput
          id="settings-terminal-shell" v-model="shellDraft" class="min-w-0 flex-1"
          :placeholder="terminalSettings.detectedShell || t('terminalSystemShell')" spellcheck="false"
          @keydown.enter="saveTerminal()"
        />
        <button type="button" class="proxy-save min-w-[72px] flex-shrink-0 px-4 rounded-xl cursor-pointer transition-colors duration-200" :disabled="savingTerminal || shellDraft === terminalSettings.defaultShell" @click="saveTerminal()">{{ t('save') }}</button>
      </div>
    </section>
    <section v-if="VOICE_INPUT_ENABLED" class="settings-card px-4 py-3.5 rounded-xl mt-2" aria-labelledby="settings-voice-title">
      <div class="flex items-start justify-between gap-3">
        <div class="flex items-start gap-3 min-w-0">
          <span class="settings-icon-tile size-[34px]"><Mic :size="18" :stroke-width="1.75" aria-hidden="true" /></span>
          <div class="min-w-0">
            <h3 id="settings-voice-title" class="settings-field-label">{{ t('voiceSetting') }}</h3>
            <p class="settings-item-sub mt-0.5">{{ t('voiceSettingsHint') }}</p>
          </div>
        </div>
        <ToggleSwitch
          v-if="voice"
          :model-value="voice.enabled"
          :aria-label="t('voiceEnable')"
          role="switch"
          :aria-checked="voice.enabled"
          :disabled="savingVoice"
          @update:model-value="saveVoice({ enabled: $event })"
        />
      </div>
      <form v-if="voice" class="mt-4" @submit.prevent="saveVoice(voiceChanges, true)">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span id="settings-voice-provider" class="settings-dialog-label">{{ t('voiceProvider') }}</span>
          <div class="flex min-w-0 flex-wrap items-center gap-2">
            <span class="proxy-status max-w-full break-all" :class="{ 'proxy-status-on': voiceReady }" role="status">{{ voiceBadge }}</span>
            <AppSelect
              v-model="voiceDraft.provider"
              :options="voiceProviders"
              :disabled="savingVoice"
              aria-labelledby="settings-voice-provider"
            />
          </div>
        </div>
        <template v-if="voiceDraft.provider !== 'browser'">
          <div class="mt-3">
            <label for="settings-voice-url" class="settings-dialog-label block mb-1.5">{{ t('voiceBaseUrl') }}</label>
            <AppTextInput id="settings-voice-url" v-model="voiceDraft.baseUrl" :disabled="savingVoice" placeholder="https://api.openai.com/v1" autocomplete="off" spellcheck="false" maxlength="2048" />
          </div>
          <div class="mt-3">
            <div class="mb-1.5 flex items-center justify-between gap-2">
              <label for="settings-voice-key" class="settings-dialog-label">{{ t('voiceApiKey') }}</label>
              <button
                v-if="voice.hasApiKey"
                type="button"
                class="settings-action-text account-edit-btn rounded-md px-2 py-0.5 cursor-pointer"
                :disabled="savingVoice"
                @click="saveVoice({ clearApiKey: true })"
              >{{ t('voiceClearApiKey') }}</button>
            </div>
            <AppTextInput
              id="settings-voice-key" v-model="voiceDraft.apiKey" type="password" autocomplete="new-password"
              :disabled="savingVoice" :placeholder="voice.apiKeyPreview || t(voiceDraft.baseUrl.trim() ? 'voiceOptionalApiKey' : 'voiceReuseApiKey')"
              maxlength="2048"
            />
          </div>
          <div class="mt-3">
            <label for="settings-voice-model" class="settings-dialog-label block mb-1.5">{{ t('voiceModel') }}</label>
            <AppTextInput id="settings-voice-model" v-model="voiceDraft.model" :disabled="savingVoice" placeholder="whisper-1" autocomplete="off" spellcheck="false" maxlength="128" />
          </div>
        </template>
        <div class="mt-3 flex flex-wrap items-center justify-between gap-2">
          <span id="settings-voice-language" class="settings-dialog-label">{{ t('voiceLanguage') }}</span>
          <AppSelect v-model="voiceDraft.language" :options="voiceLanguages" :disabled="savingVoice" aria-labelledby="settings-voice-language" />
        </div>
        <div class="mt-3 flex justify-end">
          <button type="submit" class="proxy-save min-w-[72px] px-4 rounded-xl cursor-pointer transition-colors duration-200" :disabled="savingVoice || !Object.keys(voiceChanges).length">
            {{ t(savingVoice ? 'saving' : 'save') }}
          </button>
        </div>
      </form>
      <div v-else-if="voiceLoadFailed" class="mt-3 flex flex-wrap items-center justify-between gap-2">
        <p class="settings-item-sub" role="status">{{ t('voiceStatusFailed') }}</p>
        <button type="button" class="account-edit-btn settings-action-text rounded-lg px-3 py-1.5 cursor-pointer" @click="loadVoice">{{ t('voiceRetry') }}</button>
      </div>
    </section>
    <div class="settings-card px-4 py-3.5 rounded-xl mt-2">
      <div class="flex items-center justify-between gap-3">
        <span class="settings-field-label">{{ t('webSearchSetting') }}</span>
        <button
          type="button"
          class="px-3 py-1.5 rounded-lg cursor-pointer account-edit-btn settings-action-text"
          @click="emit('openWebSearch')"
        >
          {{ t('settingsEditAction') }}
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.desktop-theme-switch { position: relative; width: 34px; height: 19px; border-radius: 12px; background: var(--border-strong); transition: background 150ms ease; }
.desktop-theme-switch[aria-checked="true"] { background: var(--color-primary); }
.desktop-theme-switch::after { content: ''; position: absolute; left: 2px; top: 2px; width: 15px; height: 15px; border-radius: 50%; background: #fff; box-shadow: 0 1px 3px #0003; transition: transform 170ms var(--ease-out-expo); }
.desktop-theme-switch[aria-checked="true"]::after { transform: translateX(15px); }
.proxy-status { padding: 4px 9px; border-radius: 999px; color: var(--text-secondary); background: var(--bg-subtle); font-size: 11px; font-weight: 600; }
.proxy-status-on { color: var(--sb-brand); background: var(--primary-alpha-12); }
.proxy-help { color: var(--text-secondary); }
.proxy-save { min-height: 40px; color: white; background: var(--sb-brand); font-size: 13px; font-weight: 600; }
.proxy-save:hover:not(:disabled) { filter: brightness(1.08); }
.proxy-save:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: 2px; }
.proxy-save:disabled { cursor: not-allowed; opacity: .45; }
.proxy-test { min-height: 40px; transition: background-color 0.2s ease; }
.proxy-test:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: 2px; }
.proxy-test:disabled { cursor: wait; opacity: .65; }
.proxy-result { border: 1px solid var(--primary-alpha-20); background: var(--primary-alpha-05); }
.proxy-result-icon { color: var(--sb-brand); }
.proxy-result-error { border-color: var(--danger-alpha-20); background: var(--danger-alpha-04); }
.proxy-result-error .proxy-result-icon { color: var(--color-danger); }
</style>
