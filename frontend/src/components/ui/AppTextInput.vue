<script setup lang="ts">
import { useAttrs } from 'vue'

defineOptions({
  inheritAttrs: false,
})

withDefaults(defineProps<{
  modelValue?: string | number
  type?: string
  multiline?: boolean
  placeholder?: string
  autocomplete?: string
  disabled?: boolean
  name?: string
  id?: string
}>(), {
  modelValue: '',
  type: 'text',
  multiline: false,
  placeholder: '',
  autocomplete: undefined,
  disabled: false,
  name: undefined,
  id: undefined,
})

const emit = defineEmits<{
  'update:modelValue': [value: string]
}>()

const attrs = useAttrs()

function onInput(event: Event) {
  const target = event.target as HTMLInputElement | HTMLTextAreaElement
  emit('update:modelValue', target.value)
}
</script>

<template>
  <textarea
    v-if="multiline"
    v-bind="attrs"
    :value="modelValue"
    :placeholder="placeholder"
    :autocomplete="autocomplete"
    :disabled="disabled"
    :name="name"
    :id="id"
    class="app-input app-textarea w-full rounded-xl px-3.5 py-2.5 text-sm outline-none"
    @input="onInput"
  />
  <input
    v-else
    v-bind="attrs"
    :type="type"
    :value="modelValue"
    :placeholder="placeholder"
    :autocomplete="autocomplete"
    :disabled="disabled"
    :name="name"
    :id="id"
    class="app-input w-full rounded-xl px-3.5 py-2.5 text-sm outline-none"
    @input="onInput"
  />
</template>

<style scoped>
.app-input {
  background: var(--input-bg);
  border: 1px solid var(--input-border);
  color: var(--text-primary);
  transition: border-color 0.2s ease, box-shadow 0.2s ease, transform 0.2s ease;
}

.app-textarea {
  resize: vertical;
  line-height: 1.6;
}

.app-input:focus {
  border-color: var(--sb-brand);
  box-shadow: var(--focus-ring-shadow);
}

.app-input::placeholder {
  color: var(--text-muted);
}
</style>
