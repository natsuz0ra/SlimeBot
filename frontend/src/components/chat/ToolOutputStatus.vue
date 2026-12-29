<script setup lang="ts">
import { useI18n } from 'vue-i18n'

defineProps<{ failed: boolean }>()
defineEmits<{ retry: [] }>()
const { t } = useI18n()
</script>

<template>
  <div v-if="failed" role="alert">
    {{ t('toolOutputLoadFailed') }}
    <button type="button" class="ms-2 underline" @click="$emit('retry')">{{ t('toolOutputRetry') }}</button>
  </div>
  <span v-else role="status">{{ t('loading') }}</span>
</template>
