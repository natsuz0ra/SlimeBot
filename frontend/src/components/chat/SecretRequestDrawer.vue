<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { mdiEyeOffOutline, mdiEyeOutline, mdiLockOutline } from '@mdi/js'
import AppDialog from '@/components/ui/AppDialog.vue'
import MdiIcon from '@/components/ui/MdiIcon.vue'
import { invalidSecretFieldIndex, type SecretRequest, type SecretValues } from '../../../../shared/chat-protocol/secretRequest.js'

const props = defineProps<{
  request: SecretRequest
  toolCallId: string
  submit: (id: string, values: SecretValues | null) => boolean
}>()

const { t } = useI18n()
const form = ref<HTMLFormElement | null>(null)
const values = shallowRef<SecretValues>(Object.create(null))
const revealed = ref<string[]>([])
const failed = ref(false)
const valid = computed(() => invalidSecretFieldIndex(props.request.fields, values.value) === -1 && Object.values(values.value).some(Boolean))
const allOptional = computed(() => props.request.fields.every(field => !field.required))

function update(name: string, event: Event) {
  const input = event.target as HTMLInputElement
  const next = Object.assign(Object.create(null) as SecretValues, values.value)
  next[name] = input.value
  values.value = next
  failed.value = false
}

function toggle(name: string) {
  revealed.value = revealed.value.includes(name)
    ? revealed.value.filter((entry) => entry !== name)
    : [...revealed.value, name]
}

function clear() {
  for (const input of form.value?.querySelectorAll('input') ?? []) input.value = ''
  values.value = Object.create(null)
  revealed.value = []
}

function send(approved: boolean) {
  if (approved && !valid.value) return
  const previous = values.value
  clear()
  if (!props.submit(props.toolCallId, approved ? previous : null)) {
    values.value = previous
    // Restore inputs even if clear/restore is batched into the same render.
    form.value?.querySelectorAll('input').forEach((input) => { input.value = previous[input.name] ?? '' })
    failed.value = true
    return
  }
  for (const name of Object.keys(previous)) delete previous[name]
}

onBeforeUnmount(clear)
</script>

<template>
  <AppDialog
    :visible="true" :title="t('toolRequestSecret')" width="460px"
    hide-footer :show-close="false" :close-on-mask="false" @cancel="send(false)"
  >
    <form ref="form" class="secret-form" autocomplete="off" @submit.prevent="send(true)">
      <h3 class="secret-heading">
        <MdiIcon :path="mdiLockOutline" :size="19" />
        {{ request.label }}
      </h3>
      <p class="secret-reason">{{ request.reason }}</p>
      <label v-for="(field, index) in request.fields" :key="field.name" class="secret-field">
        <span>{{ field.label }}<span v-if="!field.required" class="secret-optional">{{ t('secretOptional') }}</span></span>
        <span class="secret-input-row">
          <input
            :name="field.name" :value="values[field.name] ?? ''" :placeholder="field.placeholder"
            :type="field.sensitive && !revealed.includes(field.name) ? 'password' : 'text'"
            :autofocus="index === 0" autocomplete="off" autocapitalize="off" spellcheck="false"
            :required="field.required" maxlength="16384" @input="update(field.name, $event)"
          />
          <button
            v-if="field.sensitive" type="button" class="secret-reveal"
            :aria-label="t(revealed.includes(field.name) ? 'secretHide' : 'secretShow', { label: field.label })"
            :aria-pressed="revealed.includes(field.name)" @click="toggle(field.name)"
          >
            <MdiIcon :path="revealed.includes(field.name) ? mdiEyeOffOutline : mdiEyeOutline" :size="18" />
          </button>
        </span>
      </label>
      <a v-if="request.url" :href="request.url" target="_blank" rel="noopener noreferrer">{{ request.url }}</a>
      <p class="secret-note">{{ t('secretPrivacy') }}</p>
      <p v-if="failed" class="secret-error" role="alert">{{ t('secretSendFailed') }}</p>
      <div class="secret-actions">
        <button type="button" class="secret-decline" @click="send(false)">{{ t(allOptional ? 'secretSkip' : 'secretDecline') }}</button>
        <button type="submit" class="btn-primary" :disabled="!valid"><span class="control-label">{{ t('secretSave') }}</span></button>
      </div>
    </form>
  </AppDialog>
</template>

<style scoped>
.secret-optional { margin-inline-start: 6px; color: var(--text-muted); font-size: 12px; font-weight: 400; }
.secret-form { display: grid; gap: 12px; color: var(--text-primary); font-size: 13px; }
.secret-heading { display: flex; align-items: center; gap: 8px; font-size: 16px; font-weight: 600; }
.secret-heading :deep(svg) { flex-shrink: 0; color: var(--sb-brand); }
.secret-reason, .secret-note { color: var(--text-secondary); white-space: pre-wrap; overflow-wrap: anywhere; }
.secret-form a { color: var(--sb-brand); text-decoration: underline; overflow-wrap: anywhere; }
.secret-field { display: grid; gap: 5px; }
.secret-input-row { display: flex; position: relative; }
.secret-input-row input { width: 100%; min-width: 0; padding: 8px 38px 8px 10px; border: 1px solid var(--border-default); border-radius: 8px; background: var(--bg-subtle); color: var(--text-primary); }
.secret-input-row input:focus { border-color: var(--sb-brand); outline: 1px solid var(--sb-brand); }
.secret-reveal { position: absolute; inset: 1px 1px 1px auto; width: 36px; display: grid; place-items: center; color: var(--text-secondary); cursor: pointer; }
.secret-actions { display: flex; justify-content: flex-end; gap: 8px; }
.secret-actions button { padding: 7px 13px; border-radius: 7px; }
.secret-actions button:disabled { opacity: .45; cursor: default; }
.secret-decline { border: 1px solid var(--border-default); color: var(--text-secondary); }
.secret-decline:hover { background: var(--bg-hover); color: var(--text-primary); }
.secret-error { color: var(--color-danger); }
</style>
