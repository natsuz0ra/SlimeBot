import type { ToolCallItem } from '@/api/chat'

export function isBatchApprovableTool(item: ToolCallItem) {
  return item.status === 'pending' && item.toolName !== 'ask_questions' && item.toolName !== 'request_secret'
}

export function getBatchApprovalToolCallIds(items: ToolCallItem[]) {
  return items.filter(isBatchApprovableTool).map((item) => item.toolCallId)
}

export function isNewManualApproval(previous: ToolCallItem | undefined, next: ToolCallItem | undefined) {
  return Boolean(next && isBatchApprovableTool(next) && !next.teamRunId &&
    (!previous || previous.status === 'reviewing' || previous.status === 'executing'))
}

export function markToolApprovalDecision(items: ToolCallItem[], toolCallId: string, approved: boolean) {
  const item = items.find((tool) => tool.toolCallId === toolCallId)
  if (!item || item.status !== 'pending' || item.toolName === 'request_secret') return false
  item.status = approved ? 'executing' : 'rejected'
  return true
}
