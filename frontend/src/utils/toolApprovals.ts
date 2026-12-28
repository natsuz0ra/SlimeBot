import type { ToolCallItem } from '@/api/chat'

export function isBatchApprovableTool(item: ToolCallItem) {
  return item.status === 'pending' && item.toolName !== 'ask_questions' && item.toolName !== 'request_secret'
}

export function getBatchApprovalToolCallIds(items: ToolCallItem[]) {
  return items.filter(isBatchApprovableTool).map((item) => item.toolCallId)
}

export function isNewManualApproval(previous: ToolCallItem | undefined, next: ToolCallItem | undefined) {
  return Boolean(next && (isBatchApprovableTool(next) || (next.status === 'pending' && next.toolName === 'ask_questions')) &&
    (!previous || previous.status === 'reviewing' || previous.status === 'executing'))
}

export function markToolApprovalDecision(items: ToolCallItem[], toolCallId: string, approved: boolean) {
  const item = items.find((tool) => tool.toolCallId === toolCallId)
  if (!item || item.status !== 'pending' || item.toolName === 'request_secret') return false
  item.status = approved ? 'executing' : 'rejected'
  return true
}

export interface SegmentApproval {
  item: ToolCallItem
  source?: string
}

export function getSegmentApprovals(roots: ToolCallItem[], children: (id: string) => ToolCallItem[]): SegmentApproval[] {
  const pending: SegmentApproval[] = []
  const seen = new Set<string>()
  function visit(item: ToolCallItem, source?: string) {
    if (seen.has(item.toolCallId)) return
    seen.add(item.toolCallId)
    if (isBatchApprovableTool(item)) pending.push({ item, source })
    if (item.toolName === 'run_subagent') {
      for (const child of children(item.toolCallId)) visit(child, item.subagentTitle || '')
    }
  }
  roots.forEach(item => visit(item))
  return pending
}
