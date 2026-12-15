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
      data-file-menu="true"
      :data-file-path="segment.path"
      :data-file-name="segment.name"
      :data-sb-tooltip="tooltip(segment.path, segment.name)"
      :data-sb-tooltip-truncate="segment.path === segment.name ? '' : undefined"
      @click="openFile?.(segment.path)"
    >
      <MdiIcon class="message-file-token-icon" :path="mdiFileOutline" :size="13" aria-hidden="true" />
      <span class="message-file-token-link">{{ segment.name }}</span>
    </component>
    <span v-else>{{ segment.text }}</span>
  </template>
</template>
