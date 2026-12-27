import type { ToolCallItem } from '@/api/chat'
import type { ReplyTimelineEntry } from '@/types/chat'
import { getToolCallCommandLabel, getToolCallLabel, getToolCallStatusLabel } from '../composables/chat/useToolCallDisplay'
import { findAgentTeamPendingTool, type EmbeddedTimelineEntry } from './agentTeam'
import { buildLightweightToolDisplay, type LightweightToolDisplay } from './toolDisplay'
import type { HtmlRender } from './htmlRender'
import type { ReplyCompactionEntry } from './contextCompactionTimeline'

type HtmlRenderEntry = { kind: 'html_render'; id: string; render: HtmlRender }
type TimelineEntry = EmbeddedTimelineEntry<ReplyTimelineEntry | ReplyCompactionEntry> | HtmlRenderEntry
type DisplayEntry = Exclude<TimelineEntry, { kind: 'tool_result' }>
type ReplyThinkingStep = { kind: 'thinking'; id: string; entry: Extract<TimelineEntry, { kind: 'thinking' }> }
type ReplyActivityStep = ReplyThinkingStep | { kind: 'tool'; id: string; toolCallId: string }

export type ReplyToolSegmentStep = ReplyThinkingStep | { kind: 'tool'; id: string; item: ToolCallItem }

export type ReplyActivityRow =
  | { kind: 'tools'; id: string; toolCallIds: string[]; steps: ReplyActivityStep[] }
  | { kind: 'entry'; id: string; entry: Exclude<TimelineEntry, { kind: 'tool_start' | 'tool_result' }> }

export type ReplyRenderedRow = ReplyActivityRow & {
  activity: boolean
  alwaysVisible: boolean
  visible: boolean
}

export type ReplyCollapseBarRow = {
  kind: 'collapse_bar'
  id: string
  groupId: string
  useTotalElapsed: boolean
  durationMs?: number
  expanded: boolean
  activity: false
  alwaysVisible: true
  visible: true
}

export type ReplyDisplayRow = ReplyCollapseBarRow | (ReplyRenderedRow & { groupId?: string })

export function isCollapsibleActivityRow(row: ReplyActivityRow): boolean {
  return row.kind === 'tools' || ['thinking', 'text', 'agent_team'].includes(row.entry.kind)
}

export function isTodoUpdateTool(tool: Pick<ToolCallItem, 'toolName' | 'command'>): boolean {
  return tool.toolName === 'todo' && tool.command === 'update'
}

export function omitTodoUpdateTimeline(timeline: ReplyTimelineEntry[], tools: ToolCallItem[]): ReplyTimelineEntry[] {
  const hiddenIds = new Set(tools.filter(isTodoUpdateTool).map(tool => tool.toolCallId))
  if (!hiddenIds.size) return timeline
  return timeline.filter(entry => !('toolCallId' in entry) || !hiddenIds.has(entry.toolCallId))
}

function isReplyOutput(entry: TimelineEntry): entry is Extract<TimelineEntry, { kind: 'text' | 'plan' | 'notice' | 'html_render' | 'context_compaction' }> {
  return entry.kind === 'text' || entry.kind === 'plan' || entry.kind === 'notice' || entry.kind === 'html_render' || entry.kind === 'context_compaction'
}

export function splitReplyActivity(
  timeline: EmbeddedTimelineEntry<ReplyTimelineEntry | ReplyCompactionEntry>[],
  renders: ReadonlyMap<string, HtmlRender> = new Map(),
  nativeSearchIds?: ReadonlySet<string>,
) {
  const remaining = new Map(renders)
  const entries: DisplayEntry[] = []
  function addRender(render: HtmlRender) {
    entries.push({ kind: 'html_render', id: `html-render:${render.id}`, render })
  }
  for (const entry of timeline) {
    if (entry.kind === 'tool_result') {
      const render = remaining.get(entry.toolCallId)
      if (render) {
        remaining.delete(entry.toolCallId)
        addRender(render)
      }
    } else if (entry.kind !== 'text' || entry.content.trim() !== '') {
      entries.push(entry)
    }
  }
  for (const render of remaining.values()) addRender(render)
  // Providers can finish delivering native search metadata after the answer text.
  // Place those search activities before the answer in the rendered reply.
  let nativeStart = entries.length
  while (nativeStart > 0) {
    const entry = entries[nativeStart - 1]
    if (entry?.kind !== 'tool_start' || !nativeSearchIds?.has(entry.toolCallId)) break
    nativeStart--
  }
  if (nativeStart < entries.length) {
    let answerStart = nativeStart
    while (answerStart > 0 && isReplyOutput(entries[answerStart - 1]!)) answerStart--
    if (answerStart < nativeStart) {
      const searches = entries.splice(nativeStart)
      entries.splice(answerStart, 0, ...searches)
    }
  }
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

export function getReplyRows(
  sections: ReturnType<typeof splitReplyActivity>,
  { isExpanded, toolSegments, tools }: {
    isExpanded: boolean
    toolSegments: ReadonlyMap<string, { items: ToolCallItem[]; needsApproval: boolean }>
    tools: ToolCallItem[]
  },
) {
  function staysVisible(row: ReplyActivityRow) {
    if (row.kind === 'tools') return toolSegments.get(row.id)?.needsApproval ?? false
    const entry = row.entry
    if ((isReplyOutput(entry) && entry.kind !== 'text') || entry.kind === 'steering') return true
    return entry.kind === 'agent_team' && entry.team.members.some(member => findAgentTeamPendingTool(member, tools))
  }

  const activity = sections.activity
    .filter(row => row.kind !== 'tools' || toolSegments.get(row.id)?.items.length)
    .map(row => {
      const alwaysVisible = staysVisible(row)
      return { ...row, activity: true, alwaysVisible, visible: isExpanded || alwaysVisible }
    })
  const output = sections.output.map(row => ({ ...row, activity: false, alwaysVisible: true, visible: true }))
  return [...activity, ...output]
}

function estimateGroupDurationMs(
  rows: readonly ReplyRenderedRow[],
  toolSegments: ReadonlyMap<string, { items: ToolCallItem[]; needsApproval: boolean }>,
  startMs: number | undefined,
  endMs: number | undefined,
): number | undefined {
  if (typeof startMs === 'number' && typeof endMs === 'number' && Number.isFinite(startMs) && Number.isFinite(endMs) && endMs >= startMs) {
    return Math.max(0, endMs - startMs)
  }
  const starts: number[] = []
  const finishes: number[] = []
  let thinkingTotal = 0
  let hasThinkingDuration = false
  for (const row of rows) {
    if (row.kind === 'tools') {
      for (const item of toolSegments.get(row.id)?.items ?? []) {
        if (typeof item.startedAt === 'number' && Number.isFinite(item.startedAt)) starts.push(item.startedAt)
        if (typeof item.finishedAt === 'number' && Number.isFinite(item.finishedAt)) finishes.push(item.finishedAt)
      }
      for (const step of row.steps) {
        if (step.kind !== 'thinking') continue
        if (typeof step.entry.startedAt === 'number' && Number.isFinite(step.entry.startedAt)) {
          starts.push(step.entry.startedAt)
          if (typeof step.entry.durationMs === 'number' && Number.isFinite(step.entry.durationMs)) {
            finishes.push(step.entry.startedAt + Math.max(0, step.entry.durationMs))
          }
        }
        if (typeof step.entry.durationMs === 'number' && Number.isFinite(step.entry.durationMs)) {
          thinkingTotal += Math.max(0, step.entry.durationMs)
          hasThinkingDuration = true
        }
      }
    } else if (row.entry.kind === 'thinking') {
      if (typeof row.entry.startedAt === 'number' && Number.isFinite(row.entry.startedAt)) {
        starts.push(row.entry.startedAt)
        if (typeof row.entry.durationMs === 'number' && Number.isFinite(row.entry.durationMs)) {
          finishes.push(row.entry.startedAt + Math.max(0, row.entry.durationMs))
        }
      }
      if (typeof row.entry.durationMs === 'number' && Number.isFinite(row.entry.durationMs)) {
        thinkingTotal += Math.max(0, row.entry.durationMs)
        hasThinkingDuration = true
      }
    }
  }
  if (starts.length > 0 && finishes.length > 0) {
    const minStart = Math.min(...starts)
    const maxFinish = Math.max(...finishes)
    if (maxFinish >= minStart) return Math.max(0, maxFinish - minStart)
  }
  return hasThinkingDuration ? thinkingTotal : undefined
}

export function buildReplyDisplayRows(
  sections: ReturnType<typeof splitReplyActivity>,
  { isExpanded, isGroupExpanded, toolSegments, tools, turnStartedAt, turnFinishedAt, getSteeringTimestamp }: {
    isExpanded: boolean
    isGroupExpanded?: (groupId: string) => boolean
    toolSegments: ReadonlyMap<string, { items: ToolCallItem[]; needsApproval: boolean }>
    tools: ToolCallItem[]
    turnStartedAt?: number
    turnFinishedAt?: number
    getSteeringTimestamp?: (messageId: string) => number | undefined
  },
): ReplyDisplayRow[] {
  const rows = getReplyRows(sections, { isExpanded, toolSegments, tools })
  const activityRows = rows.filter(row => row.activity)
  const outputRows = rows.filter(row => !row.activity)

  type Segment =
    | { kind: 'steering'; row: ReplyRenderedRow; timestamp?: number }
    | { kind: 'group'; rows: ReplyRenderedRow[]; firstCollapsibleId?: string }

  const segments: Segment[] = []
  let current: ReplyRenderedRow[] = []

  function flushGroup() {
    if (!current.length) return
    const firstCollapsible = current.find(isCollapsibleActivityRow)
    segments.push({ kind: 'group', rows: current, firstCollapsibleId: firstCollapsible?.id })
    current = []
  }

  for (const row of activityRows) {
    if (row.kind === 'entry' && row.entry.kind === 'steering') {
      flushGroup()
      segments.push({ kind: 'steering', row, timestamp: getSteeringTimestamp?.(row.entry.messageId) })
    } else {
      current.push(row)
    }
  }
  flushGroup()

  const collapsibleCount = segments.filter(seg => seg.kind === 'group' && Boolean(seg.firstCollapsibleId)).length
  const display: ReplyDisplayRow[] = []

  for (let index = 0; index < segments.length; index++) {
    const seg = segments[index]!
    if (seg.kind === 'steering') {
      display.push(seg.row)
      continue
    }
    if (!seg.firstCollapsibleId) {
      display.push(...seg.rows)
      continue
    }
    const useTotalElapsed = collapsibleCount === 1
    const groupId = useTotalElapsed ? 'default' : `group:${seg.firstCollapsibleId}`
    const expanded = isGroupExpanded ? isGroupExpanded(groupId) : isExpanded
    let durationMs: number | undefined
    if (!useTotalElapsed) {
      let prevTimestamp: number | undefined
      for (let prev = index - 1; prev >= 0; prev--) {
        const candidate = segments[prev]!
        if (candidate.kind === 'steering') {
          prevTimestamp = candidate.timestamp
          break
        }
      }
      let nextTimestamp: number | undefined
      for (let next = index + 1; next < segments.length; next++) {
        const candidate = segments[next]!
        if (candidate.kind === 'steering') {
          nextTimestamp = candidate.timestamp
          break
        }
      }
      durationMs = estimateGroupDurationMs(
        seg.rows,
        toolSegments,
        prevTimestamp ?? turnStartedAt,
        nextTimestamp ?? turnFinishedAt,
      )
    }
    display.push({
      kind: 'collapse_bar',
      id: `collapse-bar:${groupId}`,
      groupId,
      useTotalElapsed,
      durationMs,
      expanded,
      activity: false,
      alwaysVisible: true,
      visible: true,
    })
    for (const row of seg.rows) {
      display.push({
        ...row,
        groupId,
        visible: expanded || row.alwaysVisible,
      })
    }
  }

  display.push(...outputRows)
  return display
}

export function getReplyTimestampVisibility(
  rows: readonly { alwaysVisible: boolean }[],
  { showCollapseBar, hasMessageTime, isEmptyPlaceholder, showBottomActions = false }: {
    showCollapseBar: boolean
    hasMessageTime: boolean
    isEmptyPlaceholder: boolean
    isStreaming?: boolean
    showBottomActions?: boolean
  },
) {
  const hasPersistentRows = rows.some(row => row.alwaysVisible)
  const showCollapseBarTimestamp = showCollapseBar && !hasPersistentRows && !showBottomActions && hasMessageTime
  const showBottomTimestamp = !showCollapseBarTimestamp && hasMessageTime && !isEmptyPlaceholder
  return { showCollapseBarTimestamp, showBottomTimestamp }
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
