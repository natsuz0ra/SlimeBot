import { computed, reactive, toRaw, watch, type Ref } from 'vue'
import type { ToolCallItem } from '@/api/chat'
import { fetchToolOutput } from '@/api/toolOutput'

interface OutputState {
  status: 'idle' | 'loading' | 'failed' | 'ready'
  output?: string
}

// Inline and inspector views share a request until the history record is released.
const outputs = new WeakMap<NonNullable<ToolCallItem['outputSource']>, OutputState>()

export function useToolOutput(item: () => ToolCallItem, expanded: Ref<boolean>) {
  const state = computed(() => {
    if (!expanded.value || item().output !== undefined) return
    const source = toRaw(item().outputSource)
    if (!source) return
    let entry = outputs.get(source)
    if (!entry) {
      entry = reactive<OutputState>({ status: 'idle' })
      outputs.set(source, entry)
    }
    return entry
  })

  async function loadOutput() {
    const entry = state.value
    const { outputSource, toolCallId } = item()
    if (!entry || !outputSource || entry.status === 'loading' || entry.status === 'ready') return
    entry.status = 'loading'
    try {
      entry.output = await fetchToolOutput(outputSource.sessionId, outputSource.messageId, toolCallId)
      entry.status = 'ready'
    } catch {
      entry.status = 'failed'
    }
  }

  watch(state, entry => {
    if (entry?.status === 'idle') void loadOutput()
  }, { immediate: true })

  return {
    output: computed(() => item().output ?? state.value?.output),
    outputStatus: computed(() => state.value?.status),
    loadOutput,
  }
}
