import type { ToolCallItem } from '@/api/chat'
import type { ReplyTimelineEntry } from '@/types/chat'
import type { EmbeddedTimelineEntry } from './agentTeam'
import { buildLightweightToolDisplay, type LightweightToolDisplay } from './toolDisplay'

type TimelineEntry = EmbeddedTimelineEntry<ReplyTimelineEntry>
type DisplayEntry = Exclude<TimelineEntry, { kind: 'tool_result' }>

export type ReplyActivityRow =
  | { kind: 'tools'; id: string; toolCallIds: string[] }
  | { kind: 'entry'; id: string; entry: Exclude<TimelineEntry, { kind: 'tool_start' | 'tool_result' }> }

export function isTodoUpdateTool(tool: Pick<ToolCallItem, 'toolName' | 'command'>): boolean {
  return tool.toolName === 'todo_update' || (tool.toolName === 'todo' && tool.command === 'update')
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
  for (const entry of entries.slice(0, outputStart)) {
    if (entry.kind === 'tool_start') {
      const last = activity[activity.length - 1]
      if (last?.kind === 'tools') last.toolCallIds.push(entry.toolCallId)
      else activity.push({ kind: 'tools', id: `tool-segment:${entry.toolCallId}`, toolCallIds: [entry.toolCallId] })
    } else {
      activity.push({ kind: 'entry', id: entry.id, entry })
    }
  }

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
