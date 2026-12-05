<script setup lang="ts">
import { computed } from 'vue'
import { mdiFileOutline } from '@mdi/js'
import MdiIcon from '@/components/ui/MdiIcon.vue'
import { splitMessageFileReferences } from '@/utils/messageFileReferences'

const props = defineProps<{ content: string; openFile?: (path: string) => void }>()
const segments = computed(() => splitMessageFileReferences(props.content))

function tooltip(path: string, name: string): string {
  return path === name ? name : `${name}\n${path}`
}
</script>

<template>
  <template v-for="(segment, index) in segments" :key="index">
    <component
      v-if="segment.kind === 'reference'"
      :is="openFile ? 'button' : 'span'"
      :type="openFile ? 'button' : undefined"
      class="message-file-token"
      :data-sb-tooltip="tooltip(segment.path, segment.name)"
      @click="openFile?.(segment.path)"
    >
      <MdiIcon class="message-file-token-icon" :path="mdiFileOutline" :size="13" aria-hidden="true" />
      <span class="message-file-token-link">{{ segment.name }}</span>
    </component>
    <span v-else>{{ segment.text }}</span>
  </template>
</template>

<style scoped>
.message-file-token {
  display: inline-flex;
  align-items: baseline;
  gap: 3px;
  max-width: 100%;
  margin: 0 1px;
  padding: 0 2px;
  border-radius: 4px;
  vertical-align: baseline;
  cursor: default;
  transition: background-color 140ms ease;
}

button.message-file-token {
  cursor: pointer;
}

button.message-file-token:hover {
  background: var(--primary-alpha-10);
}

button.message-file-token:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 1px;
}

.message-file-token-icon {
  width: 13px;
  height: 13px;
  flex: 0 0 13px;
  align-self: center;
  color: var(--text-secondary);
}

.message-file-token-link {
  max-width: min(260px, 55vw);
  overflow: hidden;
  color: var(--sb-brand);
  text-decoration: underline;
  text-decoration-thickness: 1px;
  text-underline-offset: 2px;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
