export interface PromptSuggestionVisibility {
  suggestion?: string
  modelValue: string
  isStreaming: boolean
  planConfirmationVisible?: boolean
  pendingFileCount: number
  composing: boolean
}

export function normalizePromptSuggestion(value?: string): string {
  return value?.replace(/\s+/g, ' ').trim() ?? ''
}

export function shouldShowPromptSuggestion(state: PromptSuggestionVisibility): boolean {
  return Boolean(normalizePromptSuggestion(state.suggestion))
    && state.modelValue === ''
    && !state.isStreaming
    && !state.planConfirmationVisible
    && state.pendingFileCount === 0
    && !state.composing
}
