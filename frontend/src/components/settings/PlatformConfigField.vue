<script setup lang="ts">
import { computed, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import AppPasswordInput from '@/components/ui/AppPasswordInput.vue'
import AppSelect from '@/components/ui/AppSelect.vue'
import AppTextInput from '@/components/ui/AppTextInput.vue'
import ToggleSwitch from '@/components/ui/ToggleSwitch.vue'
import type { MessagePlatformField } from '@/types/settings'

const props = defineProps<{
  platform: string
  field: MessagePlatformField
  stored: boolean
  clearing: boolean
}>()
const value = defineModel<string | boolean>({ required: true })
const emit = defineEmits<{ toggleClear: [] }>()
const { t, te, locale } = useI18n()
const id = useId()
const helpId = id + '-help'
const textValue = computed(() => typeof value.value === 'string' ? value.value : '')

function localizedFieldText(kind: 'field' | 'help', fallback: string) {
  const group = kind === 'field' ? 'platformField' : 'platformHelp'
  const specific = `platformGateway.${group}.${props.platform}.${props.field.key}`
  const common = `platformGateway.${kind}.${props.field.key}`
  if (te(specific, locale.value)) return t(specific)
  if (te(common, locale.value)) return t(common)
  return fallback
}

const label = computed(() => localizedFieldText('field', props.field.label))
const help = computed(() => localizedFieldText('help', props.field.help || ''))
const placeholder = computed(() => props.stored && !props.clearing ? t('platformGateway.keepSecret') : props.field.placeholder)
const options = computed(() => props.field.options?.map(option => {
  const key = `platformGateway.option.${option.value}`
  return { value: option.value, label: te(key, locale.value) ? t(key) : option.label }
}) || [])
</script>

<template>
  <div class="config-field">
    <div class="field-label-row">
      <label :id="id + '-label'" class="settings-dialog-label" :for="field.type === 'select' ? undefined : id">
        {{ label }}<span v-if="field.required" aria-hidden="true"> *</span>
      </label>
      <button
        v-if="field.secret && stored && !field.required && !textValue"
        type="button"
        class="secret-clear cursor-pointer"
        :aria-pressed="clearing"
        @click="emit('toggleClear')"
      >
        {{ t(clearing ? 'platformGateway.undoClear' : 'platformGateway.clearSecret') }}
      </button>
      <ToggleSwitch
        v-if="field.type === 'boolean'"
        :id="id"
        :model-value="value === true"
        role="switch"
        :aria-checked="value === true"
        :aria-labelledby="id + '-label'"
        :aria-describedby="help ? helpId : undefined"
        @update:model-value="value = $event"
      />
    </div>
    <AppSelect
      v-if="field.type === 'select'"
      :model-value="textValue"
      :options="options"
      :aria-label="label"
      block
      @update:model-value="value = $event"
    />
    <textarea
      v-else-if="field.type === 'textarea'"
      :id="id"
      class="config-textarea"
      :value="textValue"
      :placeholder="placeholder"
      :aria-required="field.required"
      :aria-describedby="help || clearing ? helpId : undefined"
      :autocomplete="field.secret ? 'off' : undefined"
      :spellcheck="!field.secret"
      rows="3"
      @input="value = ($event.target as HTMLTextAreaElement).value"
    />
    <AppPasswordInput
      v-else-if="field.type === 'password' || (field.secret && field.type === 'text')"
      :id="id"
      :model-value="textValue"
      :placeholder="placeholder"
      :aria-required="field.required"
      :aria-describedby="help || clearing ? helpId : undefined"
      autocomplete="new-password"
      @update:model-value="value = $event"
    />
    <AppTextInput
      v-else-if="field.type !== 'boolean'"
      :id="id"
      :model-value="textValue"
      :placeholder="placeholder"
      :aria-required="field.required"
      :aria-describedby="help ? helpId : undefined"
      :inputmode="field.type === 'number' ? 'numeric' : undefined"
      @update:model-value="value = $event"
    />
    <slot name="after-input" />
    <p v-if="help || clearing" :id="helpId" class="settings-item-sub">
      {{ clearing ? t('platformGateway.pendingClear') : help }}
    </p>
  </div>
</template>

<style scoped>
.config-field { display: flex; flex-direction: column; gap: 6px; min-width: 0; }
.field-label-row { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.secret-clear { color: var(--color-danger); font-size: 12px; }
.secret-clear:hover { text-decoration: underline; }
.config-textarea {
  min-height: 68px;
  width: 100%;
  resize: vertical;
  padding: 9px 13px;
  border: 1px solid var(--input-border);
  border-radius: 12px;
  background: var(--input-bg);
  color: var(--text-primary);
  font-size: 13px;
}
.config-textarea:focus { border-color: var(--sb-brand); box-shadow: var(--focus-ring-shadow); outline: none; }
.config-textarea::placeholder { color: var(--text-muted); }
</style>
