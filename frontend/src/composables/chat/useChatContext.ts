import { inject, provide, type ComputedRef, type InjectionKey } from 'vue'
import type { MessageItem, ToolCallItem } from '@/api/chat'
import type { ReplyTimelineEntry } from '@/types/chat'

export interface ToolCallLocation {
  messageId: string
  toolCallId: string
}

export interface ChatMessageContext {
  isMessagePlatformSession?: ComputedRef<boolean>
  forkingSession?: ComputedRef<boolean>
  forkFromMessage?: (messageId: string) => Promise<void>
  replyToMessage?: (message: MessageItem) => void
  quoteMessageSelection?: (messageId: string, text: string) => void
  jumpToMessageById?: (messageId: string) => void
  jumpToElement?: (target: HTMLElement) => void
  isFollowingLatest?: () => boolean
  settleToolExpansion?: () => void
  openWorkspaceDiff?: (path: string) => void
  openWorkspaceFile?: (path: string, lineStart?: number, lineEnd?: number) => void
  findWorkspaceDirectories?: (paths: string[], signal: AbortSignal) => Promise<Set<string>>
  openAgentDetails?: (id?: string, tool?: ToolCallLocation) => void
  sendToTerminal?: (code: string, language: string) => void
  waiting: ComputedRef<boolean>
  planGenerating: ComputedRef<boolean>
  canEditUserMessage: (message: MessageItem) => boolean
  rollingBackMessage: ComputedRef<boolean>
  isStreamingMessage: (messageId: string) => boolean
  getReplyToolCount: (messageId: string) => number
  getReplyToolSummary: (messageId: string) => string
  getReplyTimeline: (messageId: string) => ReplyTimelineEntry[]
  getVisibleReplyTimeline: (messageId: string) => ReplyTimelineEntry[]
  getReplyToolItem: (messageId: string, toolCallId: string) => ToolCallItem | undefined
  getSubagentChildTools: (messageId: string, parentToolCallId: string) => ToolCallItem[]
  shouldShowInlineToolCall: (messageId: string, toolCallId: string) => boolean
  isReplyToolCollapsed: (messageId: string) => boolean
  toggleReplyCollapsed: (messageId: string) => void
  getReplyElapsedMs: (messageId: string) => number | undefined
  shouldShowReplyCollapseBar: (messageId: string) => boolean
  isEmptyPlaceholder: (messageId: string) => boolean
  openToolDetail: (messageId: string) => void
  approveToolCall: (toolCallId: string, approved: boolean) => void
  approveAllPendingToolCalls: () => void
  rejectAllPendingToolCalls: () => void
  rollbackMessageForEdit: (messageId: string) => Promise<void>
  isFailedUserMessage: (messageId: string) => boolean
  isAssistantErrorMessage: (messageId: string) => boolean
  isChatAssistantAvatarAnimated: (messageId: string) => boolean
  sendBlockedOfflineText: ComputedRef<string>
  toolExecutionDetailTitle: ComputedRef<string>
}

export const CHAT_CONTEXT_KEY: InjectionKey<ChatMessageContext> = Symbol('ChatMessageContext')

export function provideChatContext(ctx: ChatMessageContext) {
  provide(CHAT_CONTEXT_KEY, ctx)
}

export function useChatContext() {
  const ctx = inject(CHAT_CONTEXT_KEY)
  if (!ctx) {
    throw new Error('useChatContext() must be used within provideChatContext()')
  }
  return ctx
}
