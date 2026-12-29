<script setup lang="ts">
import { onScopeDispose, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { QrCode } from 'lucide-vue-next'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import { messagePlatformAPI } from '@/api/messagePlatform'
import { platformRequestError } from '@/utils/messagePlatformForm'

const emit = defineEmits<{ confirmed: [credentials: { accountId: string; token: string; baseUrl: string }] }>()
const { t } = useI18n()
const state = ref<'idle' | 'start' | 'wait' | 'scanned' | 'confirmed' | 'expired' | 'failed'>('idle')
const image = ref('')
const error = ref('')
const statusKeys = {
  idle: '', start: 'qrStart', wait: 'qrWait', scanned: 'qrScanned',
  confirmed: 'qrConfirmed', expired: 'qrExpired', failed: 'qrFailed',
}
let timer: ReturnType<typeof setTimeout> | undefined
let request: AbortController | undefined

function cancel() {
  clearTimeout(timer)
  request?.abort()
  request = undefined
}

onScopeDispose(cancel)

function fail(cause: unknown) {
  state.value = 'failed'
  image.value = ''
  error.value = platformRequestError(cause, t('platformGateway.qrFailed'))
  cancel()
}

function schedulePoll(qrcode: string, baseUrl: string, signal: AbortSignal) {
  timer = setTimeout(() => void poll(qrcode, baseUrl, signal), 1500)
}

async function poll(qrcode: string, baseUrl: string, signal: AbortSignal) {
  try {
    const result = await messagePlatformAPI.pollWeixinQR(qrcode, baseUrl, signal)
    if (signal.aborted) return
    const nextBaseUrl = result.baseUrl || baseUrl
    if (result.status === 'confirmed' && result.accountId && result.token) {
      emit('confirmed', { accountId: result.accountId, token: result.token, baseUrl: nextBaseUrl })
      state.value = 'confirmed'
    } else if (result.status === 'wait' || result.status === 'scaned') {
      state.value = result.status === 'scaned' ? 'scanned' : 'wait'
      schedulePoll(qrcode, nextBaseUrl, signal)
      return
    } else if (result.status === 'expired') {
      state.value = 'expired'
    } else {
      fail(undefined)
      return
    }
    image.value = ''
    cancel()
  } catch (cause) {
    if (!signal.aborted) fail(cause)
  }
}

async function start() {
  cancel()
  request = new AbortController()
  const { signal } = request
  state.value = 'start'
  image.value = ''
  error.value = ''
  try {
    const [result, { default: createQRCode }] = await Promise.all([
      messagePlatformAPI.startWeixinQR(signal),
      import('qrcode-generator'),
    ])
    if (signal.aborted) return
    const code = createQRCode(0, 'M')
    code.addData(result.qrUrl)
    code.make()
    image.value = 'data:image/svg+xml,' + encodeURIComponent(code.createSvgTag({ scalable: true }))
    state.value = 'wait'
    schedulePoll(result.qrcode, result.baseUrl, signal)
  } catch (cause) {
    if (!signal.aborted) fail(cause)
  }
}
</script>

<template>
  <section class="settings-card rounded-xl p-3.5 flex flex-col items-start gap-2">
    <button
      type="button"
      class="account-edit-btn settings-action-text rounded-lg px-3 py-1.5 inline-flex items-center gap-2 cursor-pointer disabled:opacity-50"
      :disabled="state === 'start'"
      @click="start"
    >
      <LoadingSpinner v-if="state === 'start'" size-class="w-4 h-4" tone="current" />
      <QrCode v-else :size="16" :stroke-width="1.75" aria-hidden="true" />
      <span class="control-label">{{ t(state === 'idle' ? 'platformGateway.qrBind' : 'platformGateway.qrRetry') }}</span>
    </button>
    <div v-if="state !== 'idle'" class="qr-content">
      <img v-if="image" :src="image" :alt="t('platformGateway.qrAlt')" width="148" height="148" />
      <p
        class="settings-item-sub"
        :class="{ 'qr-error': state === 'failed', 'qr-success': state === 'confirmed' }"
        role="status"
      >
        {{ error || t(`platformGateway.${statusKeys[state]}`) }}
      </p>
    </div>
  </section>
</template>

<style scoped>
.qr-content { display: flex; flex-wrap: wrap; align-items: center; gap: 12px; }
.qr-content img { display: block; border-radius: 6px; background: #fff; }
.qr-error { color: var(--color-danger); }
.qr-success { color: var(--color-success); }
</style>
