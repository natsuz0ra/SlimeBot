<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { ChevronDown, ChevronUp, X } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { sessionAPI, type SessionContentMatch } from '@/api/chat'

const props = withDefaults(defineProps<{
  sessionId: string
  mode?: 'rail' | 'floating'
  openMatch: (hit: SessionContentMatch, query: string, occurrence: number, isCurrent: () => boolean) => Promise<void>
}>(), {
  mode: 'floating',
})
const emit = defineEmits<{ close: []; clear: [] }>()
const { t } = useI18n()
const input = ref<HTMLInputElement>()
const query = ref('')
const matches = ref<SessionContentMatch[]>([])
const total = ref(0)
const position = ref(0)
const loading = ref(false)
const error = ref('')
let navigation = 0

function focus() {
  input.value?.focus()
  input.value?.select()
}

defineExpose({ focus })

async function move(direction: number) {
  if (!total.value) return
  position.value = (position.value + direction + total.value) % total.value
  let relative = position.value
  const hit = matches.value.find(match => {
    if (relative < match.matchCount) return true
    relative -= match.matchCount
    return false
  })
  if (!hit) return
  const version = ++navigation
  error.value = ''
  try {
    await props.openMatch(hit, query.value.trim(), relative, () => version === navigation)
  } catch {
    if (version === navigation) error.value = t('chatSearchOpenFailed')
  }
}

const hasQuery = computed(() => Boolean(query.value.trim()))
const counter = computed(() => `${total.value ? position.value + 1 : 0}/${total.value}`)

watch(query, (value, _, onCleanup) => {
  navigation++
  emit('clear')
  matches.value = []
  total.value = 0
  position.value = 0
  error.value = ''
  const needle = value.trim()
  loading.value = Boolean(needle)
  if (!needle) return
  const request = new AbortController()
  const timer = setTimeout(async () => {
    try {
      const result = await sessionAPI.findContent(props.sessionId, needle, request.signal)
      if (request.signal.aborted) return
      matches.value = result.matches
      total.value = result.total
      position.value = result.total > 0 ? result.total - 1 : 0
      void move(0)
    } catch {
      if (!request.signal.aborted) error.value = t('chatSearchFailed')
    } finally {
      if (!request.signal.aborted) loading.value = false
    }
  }, 200)
  onCleanup(() => { clearTimeout(timer); request.abort() })
}, { flush: 'sync' })

onUnmounted(() => { navigation++ })

function handleKey(event: KeyboardEvent) {
  if (event.isComposing) return
  if (event.key === 'Escape') {
    event.preventDefault()
    event.stopPropagation()
    emit('close')
  } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp' || (event.key === 'Enter' && event.target === input.value)) {
    event.preventDefault()
    const goOlder = event.key === 'ArrowUp' || (event.key === 'Enter' && !event.shiftKey)
    void move(goOlder ? -1 : 1)
  }
}
</script>

<template>
  <div
    class="session-find glass-card"
    :class="`session-find--${mode}`"
    role="search"
    :aria-label="t('sessionFind')"
    @keydown="handleKey"
  >
    <div class="session-find-row">
      <input
        ref="input"
        v-model="query"
        type="search"
        maxlength="100"
        autocomplete="off"
        :aria-label="t('sessionFind')"
        :placeholder="t('sessionFind')"
      />
      <span
        v-if="hasQuery"
        class="session-find-count"
        :class="{ 'session-find-count--empty': !loading && total === 0 }"
        aria-live="polite"
        :aria-busy="loading"
      >
        {{ counter }}
      </span>
      <button
        type="button"
        class="session-find-btn"
        :disabled="total === 0"
        :aria-label="t('sessionFindPrevious')"
        @click="move(-1)"
      >
        <ChevronUp :size="14" aria-hidden="true" />
      </button>
      <button
        type="button"
        class="session-find-btn"
        :disabled="total === 0"
        :aria-label="t('sessionFindNext')"
        @click="move(1)"
      >
        <ChevronDown :size="14" aria-hidden="true" />
      </button>
      <button
        type="button"
        class="session-find-btn"
        :aria-label="t('chatSearchClose')"
        @click="emit('close')"
      >
        <X :size="14" aria-hidden="true" />
      </button>
    </div>

    <span v-if="error" class="session-find-error" role="alert">{{ error }}</span>
  </div>
</template>

<style scoped>
.session-find {
  display: flex;
  flex-direction: column;
  gap: 4px;
  border-radius: 12px;
  color: var(--text-secondary);
  pointer-events: auto;
}

.session-find--rail {
  width: 100%;
  flex: 0 0 auto;
  padding: 5px 6px 5px 12px;
}

.session-find--floating {
  position: absolute;
  top: 12px;
  inset-inline-end: 16px;
  z-index: 20;
  width: min(260px, calc(100% - 32px));
  padding: 5px 6px 5px 12px;
  box-shadow: var(--menu-shadow, 0 8px 24px rgb(0 0 0 / 0.16));
}

.session-find-row {
  display: flex;
  align-items: center;
  gap: 2px;
  min-width: 0;
  min-height: 26px;
}

.session-find-row input {
  flex: 1;
  min-width: 0;
  padding: 2px 4px 2px 0;
  border: none;
  outline: none;
  box-shadow: none;
  background: transparent;
  color: var(--text-primary);
  font-size: 13px;
  line-height: 1.4;
  appearance: none;
  -webkit-appearance: none;
}

.session-find-row input:focus,
.session-find-row input:focus-visible {
  border: none;
  outline: none;
  box-shadow: none;
}

.session-find-row input::-webkit-search-decoration,
.session-find-row input::-webkit-search-cancel-button,
.session-find-row input::-webkit-search-results-button,
.session-find-row input::-webkit-search-results-decoration {
  display: none;
}

.session-find-row input::placeholder {
  color: var(--text-muted);
}

.session-find-count {
  max-width: 35%;
  overflow: hidden;
  text-overflow: ellipsis;
  padding-inline: 3px;
  color: var(--text-muted);
  font-family: var(--font-mono);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.session-find-count--empty {
  color: var(--tool-error-text, #ef4444);
}

.session-find-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  width: 22px;
  height: 22px;
  padding: 0;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-secondary);
  cursor: pointer;
  transition: background-color 140ms ease, color 140ms ease;
}

.session-find-btn:disabled {
  opacity: 0.35;
  cursor: default;
}

.session-find-btn:hover:not(:disabled) {
  color: var(--text-primary);
  background: var(--bg-hover);
}

.session-find-btn:focus-visible {
  outline: 2px solid var(--sb-brand);
  outline-offset: 1px;
}

.session-find-error {
  color: var(--tool-error-text);
  font-size: 11px;
}
</style>
