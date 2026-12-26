import { computed, reactive, ref } from 'vue'
import { settingAPI } from '@/api/settings'
import type { AppSettings, WebSearchBackend, WebSearchMode, WebSearchProvider, WebSearchStatus } from '@/types/settings'

type ToastLike = {
  error(message: string): void
  success(message: string): void
}

type Translate = (key: string, values?: Record<string, string | number>) => string

const emptyKeys = (): Record<WebSearchBackend, string> => ({
  tavily: '',
  deepseek: '',
  zhipu: '',
  kimi: '',
})

function normalizeKeys(settings: AppSettings): Record<WebSearchBackend, string> {
  const fromMap = settings.webSearchApiKeys ?? {}
  return {
    tavily: (fromMap.tavily ?? settings.webSearchKey ?? '').trim(),
    deepseek: (fromMap.deepseek ?? '').trim(),
    zhipu: (fromMap.zhipu ?? '').trim(),
    kimi: (fromMap.kimi ?? '').trim(),
  }
}

export function useSettingsWebSearch({ toast, t }: { toast: ToastLike; t: Translate }) {
  const webSearchDialogVisible = ref(false)
  const savingWebSearch = ref(false)
  const saved = reactive({
    mode: 'auto' as WebSearchMode,
    provider: 'auto' as WebSearchProvider,
    keys: emptyKeys(),
    status: undefined as WebSearchStatus | undefined,
  })
  const webSearchDraft = reactive({
    mode: saved.mode,
    provider: saved.provider,
    keys: emptyKeys(),
  })
  const webSearchStatus = computed(() => saved.status)
  const webSearchSummary = computed(() => {
    if (saved.mode === 'off') return t('webSearchStatusOff')
    const backend = saved.status?.resolvedProvider
      ? t(`webSearchProvider_${saved.status.resolvedProvider}`)
      : t('webSearchUnavailable')
    return t(saved.mode === 'tool_only' ? 'webSearchStatusToolOnly' : 'webSearchStatusAuto', { backend })
  })

  function loadWebSearch(settings: AppSettings) {
    saved.mode = settings.webSearchMode ?? 'auto'
    saved.provider = settings.webSearchProvider ?? 'auto'
    Object.assign(saved.keys, normalizeKeys(settings))
    saved.status = settings.webSearchStatus
  }

  function openWebSearchDialog() {
    webSearchDraft.mode = saved.mode
    webSearchDraft.provider = saved.provider
    Object.assign(webSearchDraft.keys, saved.keys)
    webSearchDialogVisible.value = true
    void settingAPI.get().then((settings) => {
      if (!savingWebSearch.value && webSearchDialogVisible.value) {
        saved.status = settings.webSearchStatus
      }
    }).catch(() => {})
  }

  async function saveWebSearch() {
    if (savingWebSearch.value) return
    const { mode, provider } = webSearchDraft
    const keys: Record<WebSearchBackend, string> = {
      tavily: webSearchDraft.keys.tavily.trim(),
      deepseek: webSearchDraft.keys.deepseek.trim(),
      zhipu: webSearchDraft.keys.zhipu.trim(),
      kimi: webSearchDraft.keys.kimi.trim(),
    }
    savingWebSearch.value = true
    try {
      await settingAPI.update({
        webSearchKey: keys.tavily,
        webSearchApiKeys: keys,
        webSearchMode: mode,
        webSearchProvider: provider,
      })
      saved.mode = mode
      saved.provider = provider
      Object.assign(saved.keys, keys)
      saved.status = undefined
      webSearchDialogVisible.value = false
      toast.success(t('saveSuccess'))
      const settings = await settingAPI.get().catch(() => null)
      if (settings) loadWebSearch(settings)
    } catch (err: unknown) {
      const response = err as { response?: { data?: { error?: string } } }
      toast.error(response.response?.data?.error || t('webSearchSaveFailed'))
    } finally {
      savingWebSearch.value = false
    }
  }

  return {
    webSearchDialogVisible,
    webSearchDraft,
    webSearchStatus,
    webSearchSummary,
    savingWebSearch,
    loadWebSearch,
    openWebSearchDialog,
    saveWebSearch,
  }
}
