import type { ToolCallItem } from '@/api/chat'
import type { ReplyTimelineEntry } from '@/types/chat'
import { getToolCallCommandLabel, getToolCallLabel, getToolCallStatusLabel } from '../composables/chat/useToolCallDisplay'
import type { EmbeddedTimelineEntry } from './agentTeam'
import { buildLightweightToolDisplay, type LightweightToolDisplay } from './toolDisplay'

type TimelineEntry = EmbeddedTimelineEntry<ReplyTimelineEntry>
type DisplayEntry = Exclude<TimelineEntry, { kind: 'tool_result' }>
type ReplyThinkingStep = { kind: 'thinking'; id: string; entry: Extract<TimelineEntry, { kind: 'thinking' }> }
type ReplyActivityStep = ReplyThinkingStep | { kind: 'tool'; id: string; toolCallId: string }

export type ReplyToolSegmentStep = ReplyThinkingStep | { kind: 'tool'; id: string; item: ToolCallItem }

export type ReplyActivityRow =
  | { kind: 'tools'; id: string; toolCallIds: string[]; steps: ReplyActivityStep[] }
  | { kind: 'entry'; id: string; entry: Exclude<TimelineEntry, { kind: 'tool_start' | 'tool_result' }> }

export function isTodoUpdateTool(tool: Pick<ToolCallItem, 'toolName' | 'command'>): boolean {
  return tool.toolName === 'todo' && tool.command === 'update'
}

export function omitTodoUpdateTimeline(timeline: ReplyTimelineEntry[], tools: ToolCallItem[]): ReplyTimelineEntry[] {
  const hiddenIds = new Set(tools.filter(isTodoUpdateTool).map(tool => tool.toolCallId))
  if (!hiddenIds.size) return timeline
  return timeline.filter(entry => !('toolCallId' in entry) || !hiddenIds.has(entry.toolCallId))
}

function isReplyOutput(entry: TimelineEntry): entry is Extract<TimelineEntry, { kind: 'text' | 'plan' | 'notice' }> {
  return entry.kind === 'text' || entry.kind === 'plan' || entry.kind === 'notice'
}

export function splitReplyActivity(timeline: TimelineEntry[]) {
  const entries = timeline.filter((entry): entry is DisplayEntry => (
    entry.kind !== 'tool_result' && (entry.kind !== 'text' || entry.content.trim() !== '')
  ))
  // Only a trailing run of visible response entries is the answer. Earlier prose
  // stays in sequence with the work that followed it.
  let outputStart = entries.length
  while (outputStart > 0 && isReplyOutput(entries[outputStart - 1]!)) outputStart--

  const activity: ReplyActivityRow[] = []
  let steps: ReplyActivityStep[] = []
  let toolCallIds: string[] = []

  function flushWork() {
    if (toolCallIds.length > 0) {
      activity.push({ kind: 'tools', id: `tool-segment:${toolCallIds[0]}`, toolCallIds, steps })
    } else {
      for (const step of steps) {
        if (step.kind === 'thinking') activity.push({ kind: 'entry', id: step.id, entry: step.entry })
      }
    }
    steps = []
    toolCallIds = []
  }

  for (const entry of entries.slice(0, outputStart)) {
    if (entry.kind === 'tool_start') {
      toolCallIds.push(entry.toolCallId)
      steps.push({ kind: 'tool', id: entry.id, toolCallId: entry.toolCallId })
    } else if (entry.kind === 'thinking') {
      steps.push({ kind: 'thinking', id: entry.id, entry })
    } else {
      flushWork()
      activity.push({ kind: 'entry', id: entry.id, entry })
    }
  }
  flushWork()

  const output: ReplyActivityRow[] = entries.slice(outputStart).filter(isReplyOutput)
    .map(entry => ({ kind: 'entry', id: entry.id, entry }))
  return { activity, output }
}

export function summarizeReplyTools(tools: ToolCallItem[]) {
  let commands = 0
  let edits = 0
  let other = 0
  const lightweight: LightweightToolDisplay[] = []
  for (const tool of tools) {
    if (tool.toolName === 'exec' && tool.command === 'run' && tool.status !== 'rejected') {
      commands++
    } else if (tool.status === 'completed' && ['file_edit', 'file_write'].includes(tool.toolName)) {
      edits++
    } else {
      const display = buildLightweightToolDisplay(tool)
      if (display) lightweight.push(display)
      else other++
    }
  }
  return { commands, edits, other, lightweight }
}

export function getReplyToolSegmentActivity(steps: readonly ReplyToolSegmentStep[], t: (key: string) => string) {
  let activeThinking = false
  for (let index = steps.length - 1; index >= 0; index--) {
    const step = steps[index]!
    if (step.kind === 'thinking') {
      activeThinking ||= !step.entry.done
      continue
    }

    const { toolName, command, status } = step.item
    if (status !== 'executing' && status !== 'reviewing' && status !== 'pending') continue

    let label = getToolCallLabel(toolName, t)
    if (toolName === 'exec' && command === 'run' && status !== 'reviewing') label = t('replyToolRunningCommand')
    if (toolName === 'computer') label = t('computerUse.title')
    if (toolName === 'memory') label = t('memorySettings')

    const review = status === 'reviewing' ? getToolCallStatusLabel(status, t) : ''
    const commandLabel = getToolCallCommandLabel(toolName, command, t)
    return { activeHint: [review, label, commandLabel].filter(Boolean).join(' · '), hasActiveTool: true }
  }

  return { activeHint: activeThinking ? t('thinkingLabel') : '', hasActiveTool: false }
}
