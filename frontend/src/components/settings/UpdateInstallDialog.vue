<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { CircleAlert, Download } from 'lucide-vue-next'
import { updateAPI } from '@/api/update'
import AppDialog from '@/components/ui/AppDialog.vue'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import { useUpdateNotice } from '@/composables/useUpdateNotice'
import { useChatStore } from '@/stores/chat'

const props = defineProps<{
  visible: boolean
  current: string
  latest: string
}>()
const emit = defineEmits<{
  'update:visible': [value: boolean]
}>()

const { t } = useI18n()
const store = useChatStore()
const { updateJob, setUpdateJob } = useUpdateNotice()
const isWindows = window.slimebotDesktop?.platform === 'win32'
const applying = ref(false)
const submitting = computed(() => applying.value || store.appClosing)
const errorMessage = ref('')
let awaitingRestart = false

watch(() => props.visible, open => {
  if (open) errorMessage.value = ''
})

watch(() => store.appClosing, closing => {
  if (!closing && awaitingRestart) {
    awaitingRestart = false
    errorMessage.value = t('updateApplyFailed')
  }
})

async function installUpdate() {
  if (!props.latest || submitting.value) return
  applying.value = true
  errorMessage.value = ''
  store.setAppClosing(true)
  const readyJob = updateJob.value
  if (readyJob.phase === 'ready') setUpdateJob({ ...readyJob, phase: 'installing', error: '' })
  try {
    const job = await updateAPI.apply(props.latest, true)
    setUpdateJob(job)
    if ((job.phase === 'installing' || job.phase === 'restarting') && store.appClosing) {
      awaitingRestart = true
      return
    }
    errorMessage.value = job.error || t('updateApplyFailed')
    store.setAppClosing(false)
  } catch {
    if (readyJob.phase === 'ready' && updateJob.value.phase === 'installing') setUpdateJob(readyJob)
    errorMessage.value = t('updateApplyFailed')
    store.setAppClosing(false)
  } finally {
    applying.value = false
  }
}
</script>

<template>
  <AppDialog
    :visible="visible"
    :title="t('updateConfirmTitle')"
    variant="glass"
    width="420px"
    :show-close="true"
    :close-disabled="submitting"
    :close-on-mask="!submitting"
    :close-on-esc="!submitting"
    @update:visible="emit('update:visible', $event)"
  >
    <div class="install-dialog-body">
      <div class="install-version-card">
        <div class="install-version-header">
          <span class="install-icon">
            <Download :size="17" aria-hidden="true" />
          </span>
          <strong class="install-versions">{{ current }} → {{ latest }}</strong>
          <span class="install-ready"><span class="control-label">{{ t('updateConfirmReady') }}</span></span>
        </div>
        <p>{{ t('updateConfirmDesc') }}</p>
      </div>
      <div class="install-impact">
        <CircleAlert :size="16" aria-hidden="true" />
        <p>{{ t(isWindows ? 'updateConfirmImpactWindows' : 'updateConfirmImpact') }}</p>
      </div>
      <p v-if="errorMessage" class="install-error" role="alert">{{ errorMessage }}</p>
    </div>
    <template #footer>
      <button
        type="button"
        class="install-btn"
        :disabled="submitting"
        @click="emit('update:visible', false)"
      >
        <span class="control-label">{{ t('updateInstallLater') }}</span>
      </button>
      <button
        type="button"
        class="install-btn install-primary"
        :disabled="submitting"
        :aria-busy="submitting"
        @click="installUpdate"
      >
        <LoadingSpinner v-if="submitting" size-class="w-3.5 h-3.5" tone="current" />
        <span class="control-label">{{ t(submitting ? 'updateStartingInstaller' : 'updateConfirmInstall') }}</span>
      </button>
    </template>
  </AppDialog>
</template>

<style scoped>
.install-dialog-body {
  display: grid;
  gap: 12px;
  color: var(--text-secondary);
  font-size: 13px;
  line-height: 1.55;
}

.install-dialog-body p {
  margin: 0;
}

.install-version-card {
  display: grid;
  gap: 10px;
  padding: 12px;
  border: 1px solid var(--primary-alpha-15);
  border-radius: 12px;
  background: linear-gradient(135deg, var(--card-bg) 0%, var(--primary-alpha-04) 58%, var(--primary-alpha-08) 100%);
}

.install-version-header {
  display: flex;
  align-items: center;
  gap: 9px;
}

.install-icon {
  display: grid;
  flex: 0 0 32px;
  height: 32px;
  place-items: center;
  border-radius: 8px;
  background: var(--primary-alpha-08);
  color: var(--sb-brand);
}

.install-versions {
  flex: 1;
  color: var(--text-primary);
  font-family: var(--font-mono);
  font-size: 14px;
  overflow-wrap: anywhere;
}

.install-ready {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border: 1px solid rgba(34, 197, 94, 0.18);
  border-radius: 999px;
  background: rgba(34, 197, 94, 0.1);
  color: var(--color-success);
  font-size: 12px;
  white-space: nowrap;
}

.install-impact {
  display: flex;
  gap: 8px;
  padding: 10px;
  border: 1px solid var(--border-default);
  border-radius: 10px;
  background: var(--bg-hover);
}

.install-impact svg {
  flex: 0 0 auto;
  margin-top: 2px;
}

.install-error {
  color: var(--color-danger);
}

.install-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 7px 12px;
  border: 1px solid var(--border-default);
  border-radius: 8px;
  background: transparent;
  color: var(--text-secondary);
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
}

.install-btn:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.install-btn:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 2px;
}

.install-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.install-primary {
  border-color: transparent;
  background: var(--color-primary);
  color: #fff;
}

.install-primary:hover:not(:disabled) {
  background: var(--color-primary-hover);
  color: #fff;
}
</style>
