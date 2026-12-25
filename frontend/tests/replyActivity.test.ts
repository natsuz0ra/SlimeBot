import assert from 'node:assert/strict'
import test from 'node:test'
import type { ToolCallItem } from '../src/api/chat'
import { i18n } from '../src/i18n'
import type { ReplyTimelineEntry } from '../src/types/chat'
import type { EmbeddedTimelineEntry } from '../src/utils/agentTeam'
import { buildReplyDisplayRows, getReplyRows, getReplyTimestampVisibility, getReplyToolSegmentActivity, omitTodoUpdateTimeline, splitReplyActivity, summarizeReplyTools, type ReplyToolSegmentStep } from '../src/utils/replyActivity'
import { shouldAutoExpandToolCall } from '../src/utils/toolApprovalExpansion'

const tool = (toolCallId: string, toolName: string, command = 'read', status: ToolCallItem['status'] = 'completed'): ToolCallItem =>
  ({ toolCallId, toolName, command, status, params: {}, requiresApproval: false })

test('leading, interleaved, and trailing thinking stays in one tool segment with a stable ID', () => {
  const leading = { kind: 'thinking', id: 'leading', content: 'Checking the request', done: true } as const
  const middle = { kind: 'thinking', id: 'middle', content: 'Checking results', done: true } as const
  const trailing = { kind: 'thinking', id: 'trailing', content: 'Preparing the answer', done: true } as const
  const entries: ReplyTimelineEntry[] = [
    leading,
    { kind: 'tool_start', id: 'one', toolCallId: 'a' },
    { kind: 'tool_result', id: 'one-end', toolCallId: 'a' },
    middle,
    { kind: 'tool_start', id: 'two', toolCallId: 'b' },
    trailing,
    { kind: 'text', id: 'answer-part-1', content: 'Summary.' },
    { kind: 'text', id: 'answer-part-2', content: 'Details.' },
    { kind: 'tool_result', id: 'two-end', toolCallId: 'b' },
  ]

  for (let length = 2; length <= entries.length; length++) {
    assert.deepEqual(splitReplyActivity(entries.slice(0, length)).activity.map(row => row.id), ['tool-segment:a'])
  }
  const { activity, output } = splitReplyActivity(entries)
  assert.deepEqual(activity, [{
    kind: 'tools', id: 'tool-segment:a', toolCallIds: ['a', 'b'], steps: [
      { kind: 'thinking', id: leading.id, entry: leading },
      { kind: 'tool', id: 'one', toolCallId: 'a' },
      { kind: 'thinking', id: middle.id, entry: middle },
      { kind: 'tool', id: 'two', toolCallId: 'b' },
      { kind: 'thinking', id: trailing.id, entry: trailing },
    ],
  }])
  assert.deepEqual(output.map(row => row.id), ['answer-part-1', 'answer-part-2'])
})

test('interim prose, applied guidance, plans, notices, and agent teams split work runs', () => {
  const boundaries: EmbeddedTimelineEntry<ReplyTimelineEntry>[] = [
    { kind: 'text', id: 'preamble', content: 'I will inspect the files.' },
    { kind: 'steering', id: 'steering:change', messageId: 'change' },
    { kind: 'plan', id: 'plan', content: 'Check the files.' },
    { kind: 'notice', id: 'notice', content: 'Context updated.' },
    {
      kind: 'agent_team', id: 'agent-team:team', team: {
        id: 'team', sessionId: 'session', requestId: 'request', status: 'succeeded', maxMembers: 1,
        maxParallel: 1, startedAt: '', createdAt: '', updatedAt: '', members: [],
      },
    },
  ]
  for (const boundary of boundaries) {
    const { activity, output } = splitReplyActivity([
      { kind: 'tool_start', id: 'one', toolCallId: 'a' },
      { kind: 'thinking', id: 'before', content: 'Reviewing', done: true },
      boundary,
      { kind: 'thinking', id: 'after', content: 'Continuing', done: true },
      { kind: 'tool_start', id: 'two', toolCallId: 'b' },
      { kind: 'text', id: 'answer', content: 'Ready.' },
      { kind: 'plan', id: 'final-plan', content: 'Check the results.' },
      { kind: 'notice', id: 'final-notice', content: 'Complete.' },
    ])
    assert.deepEqual(activity.map(row => row.kind === 'tools' ? row.steps.map(step => step.id) : row.entry.kind), [
      ['one', 'before'], boundary.kind, ['after', 'two'],
    ])
    assert.deepEqual(output.map(row => row.id), ['answer', 'final-plan', 'final-notice'])
  }
})

test('thinking-only runs stay standalone during streaming and before a final answer', () => {
  const first = { kind: 'thinking', id: 'first', content: 'Reasoning', done: true } as const
  const streaming = { kind: 'thinking', id: 'second', content: 'Still reasoning', done: false } as const
  const final = { ...streaming, done: true }
  const answer = { kind: 'text', id: 'answer', content: 'Ready.' } as const

  assert.deepEqual(splitReplyActivity([first, streaming]), {
    activity: [first, streaming].map(entry => ({ kind: 'entry', id: entry.id, entry })),
    output: [],
  })
  assert.deepEqual(splitReplyActivity([first, final, answer]), {
    activity: [first, final].map(entry => ({ kind: 'entry', id: entry.id, entry })),
    output: [{ kind: 'entry', id: answer.id, entry: answer }],
  })
})

test('timestamps follow persistent reply rows when collapsed, expanded, or streaming', () => {
  type Timeline = EmbeddedTimelineEntry<ReplyTimelineEntry>[]
  const thinking = { kind: 'thinking', id: 'thinking', content: 'Reviewing', done: false } as const
  const process: Timeline = [
    { kind: 'text', id: 'preamble', content: 'I will inspect the files.' },
    { kind: 'tool_start', id: 'read', toolCallId: 'read' },
    thinking,
  ]
  const answer = { kind: 'text', id: 'answer', content: 'Ready.' } as const
  const plan = { kind: 'plan', id: 'plan', content: 'Check the files.' } as const
  const notice = { kind: 'notice', id: 'notice', content: 'Context updated.' } as const
  const steering = { kind: 'steering', id: 'steering', messageId: 'change' } as const
  const member = {
    id: 'member', teamRunId: 'team', toolCallId: 'member-tool', title: 'Review', task: 'Inspect',
    status: 'succeeded', createdAt: '', updatedAt: '',
  } as const
  const completedTeam = {
    kind: 'agent_team', id: 'agent-team:team', team: {
      id: 'team', sessionId: 'session', requestId: 'request', status: 'succeeded', maxMembers: 1,
      maxParallel: 1, startedAt: '', createdAt: '', updatedAt: '', members: [member],
    },
  } satisfies Timeline[number]
  const waitingTeam = {
    ...completedTeam,
    team: { ...completedTeam.team, status: 'running', members: [{ ...member, status: 'running' }] },
  } satisfies Timeline[number]
  const completedTool = tool('read', 'file_read')
  const pendingTool = { ...completedTool, status: 'pending', requiresApproval: true } as const
  const pendingTeamTool = { ...pendingTool, toolCallId: 'approval', parentToolCallId: 'member-tool' }

  const cases: { name: string; timeline: Timeline; persistentIds: string[]; tools?: ToolCallItem[] }[] = [
    { name: 'streaming thinking', timeline: [thinking], persistentIds: [] },
    { name: 'collapsible activity only', timeline: [...process, completedTeam], persistentIds: [] },
    { name: 'trailing text', timeline: [...process, answer], persistentIds: ['answer'] },
    { name: 'trailing plan', timeline: [...process, plan], persistentIds: ['plan'] },
    { name: 'trailing notice', timeline: [...process, notice], persistentIds: ['notice'] },
    { name: 'activity steering', timeline: [steering, ...process], persistentIds: ['steering'] },
    { name: 'activity plan', timeline: [plan, ...process], persistentIds: ['plan'] },
    { name: 'activity notice', timeline: [notice, ...process], persistentIds: ['notice'] },
    { name: 'tool awaiting approval', timeline: process, persistentIds: ['tool-segment:read'], tools: [pendingTool] },
    { name: 'team awaiting approval', timeline: [waitingTeam], persistentIds: [waitingTeam.id], tools: [pendingTeamTool] },
  ]

  for (const { name, timeline, persistentIds, tools = [completedTool] } of cases) {
    const sections = splitReplyActivity(timeline)
    const items = tools.filter(item => item.toolCallId === 'read')
    const toolSegments = new Map([['tool-segment:read', {
      items,
      needsApproval: items.some(item => shouldAutoExpandToolCall(item, [])),
    }]])
    for (const isExpanded of [false, true]) {
      const rows = getReplyRows(sections, { isExpanded, toolSegments, tools })
      const state = `${name}, ${isExpanded ? 'expanded' : 'collapsed'}`
      assert.deepEqual(rows.filter(row => row.alwaysVisible).map(row => row.id), persistentIds, state)
      assert.deepEqual(rows.filter(row => row.visible).map(row => row.id),
        isExpanded ? rows.map(row => row.id) : persistentIds, state)
      assert.deepEqual(getReplyTimestampVisibility(rows, {
        showCollapseBar: true, hasMessageTime: true, isEmptyPlaceholder: false,
      }), {
        showCollapseBarTimestamp: persistentIds.length === 0,
        showBottomTimestamp: persistentIds.length > 0,
      }, state)
      assert.deepEqual(getReplyTimestampVisibility(rows, {
        showCollapseBar: true, hasMessageTime: true, isEmptyPlaceholder: false, isStreaming: true,
      }), {
        showCollapseBarTimestamp: persistentIds.length === 0,
        showBottomTimestamp: persistentIds.length > 0,
      }, state)
    }
  }
})

test('plain replies show a bottom timestamp and empty placeholders omit it', () => {
  const options = { isExpanded: true, toolSegments: new Map(), tools: [] }
  const plain = getReplyRows(splitReplyActivity([{ kind: 'text', id: 'answer', content: 'Ready.' }]), options)
  const placeholder = getReplyRows(splitReplyActivity([]), options)
  const display = { showCollapseBar: false, hasMessageTime: true, isEmptyPlaceholder: false }
  assert.deepEqual(getReplyTimestampVisibility(plain, display), {
    showCollapseBarTimestamp: false, showBottomTimestamp: true,
  })
  assert.deepEqual(getReplyTimestampVisibility(placeholder, { ...display, isEmptyPlaceholder: true }), {
    showCollapseBarTimestamp: false, showBottomTimestamp: false,
  })
  assert.deepEqual(getReplyTimestampVisibility(placeholder, { ...display, showCollapseBar: true, hasMessageTime: false }), {
    showCollapseBarTimestamp: false, showBottomTimestamp: false,
  })
})

test('todo updates stay out of the tool groups and do not displace the final answer', () => {
  const entries: ReplyTimelineEntry[] = [
    { kind: 'tool_start', id: 'cmd', toolCallId: 'cmd' },
    { kind: 'thinking', id: 'before-todo', content: 'Reviewing progress', done: true },
    { kind: 'tool_start', id: 'todo', toolCallId: 'todo' },
    { kind: 'tool_result', id: 'todo-result', toolCallId: 'todo' },
    { kind: 'thinking', id: 'after-todo', content: 'Wrapping up', done: true },
    { kind: 'text', id: 'answer', content: 'Ready.' },
    { kind: 'tool_start', id: 'todo-final', toolCallId: 'todo-final' },
    { kind: 'tool_result', id: 'todo-final-result', toolCallId: 'todo-final' },
  ]
  const visible = omitTodoUpdateTimeline(entries, [
    tool('cmd', 'exec', 'run'), tool('todo', 'todo', 'update'), tool('todo-final', 'todo', 'update'),
  ])
  const result = splitReplyActivity(visible)
  assert.deepEqual(result.activity.map(row => row.kind === 'tools' ? row.steps.map(step => step.id) : row.id), [
    ['cmd', 'before-todo', 'after-todo'],
  ])
  assert.deepEqual(result.output.map(row => row.id), ['answer'])
  assert.equal(entries.length, 8)
})

test('tool summaries count run commands and successful edits without double counting other tools', () => {
  const result = summarizeReplyTools([
    tool('exec-1', 'exec', 'run'), tool('exec-2', 'exec', 'list'),
    tool('edit', 'file_edit', 'edit'), tool('failed-write', 'file_write', 'write', 'error'),
    tool('denied-exec', 'exec', 'run', 'rejected'), tool('search', 'grep', 'search'),
  ])
  assert.equal(result.commands, 1)
  assert.equal(result.edits, 1)
  assert.equal(result.other, 3)
  assert.equal(result.lightweight.length, 1)
})

const toolStep = (item: ToolCallItem): ReplyToolSegmentStep => ({ kind: 'tool', id: item.toolCallId, item })

for (const locale of ['zh-CN', 'en-US'] as const) {
  const activity = (steps: ReplyToolSegmentStep[]) => getReplyToolSegmentActivity(steps, key => i18n.global.t(key, {}, { locale }))
  const zh = locale === 'zh-CN'

  test(`active reply tools use concise labels in ${locale}`, () => {
    const cases = [
      ['file_read', 'read', '读取文件', 'Read File'],
      ['file_edit', 'edit', '编辑文件', 'Edit File'],
      ['file_write', 'write', '写入文件', 'Write File'],
      ['exec', 'run', '执行命令', 'Running command'],
      ['grep', 'search', '内容搜索', 'Grep'],
      ['glob', 'search', '文件匹配', 'Glob'],
      ['web_search', 'search', '网络搜索', 'Web Search'],
      ['web_extract', 'extract', '网页提取', 'Web Extract'],
      ['run_subagent', 'run', '子代理', 'Sub-agent'],
      ['wait_agents', 'wait_agents', '等待子代理', 'Wait for Agents'],
      ['computer', 'screenshot', '电脑操作 · screenshot', 'Computer Use · screenshot'],
      ['memory', 'add', '记忆 · add', 'Memory · add'],
      ['schedule', 'create', '定时任务', 'Schedule'],
      ['github', 'search_repositories', 'github · search_repositories', 'github · search_repositories'],
      ['custom_tool', 'custom_tool', 'custom_tool', 'custom_tool'],
      ['custom_tool', '', 'custom_tool', 'custom_tool'],
    ] as const

    for (const [name, command, chinese, english] of cases) {
      assert.deepEqual(activity([toolStep(tool(name, name, command, 'executing'))]), {
        activeHint: zh ? chinese : english,
        hasActiveTool: true,
      }, name)
    }

    assert.equal(activity([toolStep(tool('review', 'file_edit', 'edit', 'reviewing'))]).activeHint,
      zh ? '自动审批中 · 编辑文件' : 'Auto-approval in progress · Edit File')
  })

  test(`the latest active tool takes priority over thinking in ${locale}`, () => {
    const thinking = { kind: 'thinking', id: 'thinking', content: 'Reasoning', done: false } as const
    const thinkingStep = { kind: 'thinking', id: thinking.id, entry: thinking } as const
    const first = toolStep(tool('first', 'exec', 'run', 'executing'))
    const second = toolStep(tool('second', 'file_read', 'read', 'pending'))
    const completed = toolStep(tool('completed', 'file_write', 'write'))

    assert.deepEqual(activity([completed, thinkingStep]), {
      activeHint: zh ? '思考中...' : 'Thinking...',
      hasActiveTool: false,
    })
    assert.deepEqual(activity([first, second, completed, thinkingStep]), {
      activeHint: zh ? '读取文件' : 'Read File',
      hasActiveTool: true,
    })
    assert.deepEqual(activity([completed, { ...thinkingStep, entry: { ...thinking, done: true } }]), {
      activeHint: '',
      hasActiveTool: false,
    })
  })
}

test('buildReplyDisplayRows keeps collapsed process bars ordered around steering messages', () => {
  const firstTool = tool('a', 'exec', 'run')
  const secondTool = tool('b', 'file_read', 'read')
  const sections = splitReplyActivity([
    { kind: 'thinking', id: 'think-1', content: 'Inspecting archive', done: true },
    { kind: 'tool_start', id: 'call-1', toolCallId: 'a' },
    { kind: 'tool_result', id: 'call-1-end', toolCallId: 'a' },
    { kind: 'text', id: 'preamble', content: 'Checking password.' },
    { kind: 'steering', id: 'steering:pwd', messageId: 'pwd' },
    { kind: 'thinking', id: 'think-2', content: 'Using password', done: true },
    { kind: 'tool_start', id: 'call-2', toolCallId: 'b' },
    { kind: 'tool_result', id: 'call-2-end', toolCallId: 'b' },
    { kind: 'text', id: 'answer', content: 'Upload started.' },
  ])
  const toolSegments = new Map([
    ['tool-segment:a', { items: [firstTool], needsApproval: false }],
    ['tool-segment:b', { items: [secondTool], needsApproval: false }],
  ])

  const collapsed = buildReplyDisplayRows(sections, {
    isExpanded: false,
    toolSegments,
    tools: [firstTool, secondTool],
    turnStartedAt: 10_000,
    turnFinishedAt: 35_000,
    getSteeringTimestamp: id => id === 'pwd' ? 22_500 : undefined,
  })
  assert.deepEqual(collapsed.filter(row => row.visible).map(row => row.id), [
    'collapse-bar:group:tool-segment:a',
    'steering:pwd',
    'collapse-bar:group:tool-segment:b',
    'answer',
  ])
  assert.deepEqual(
    collapsed.filter(row => row.kind === 'collapse_bar').map(row => ({
      groupId: row.groupId,
      useTotalElapsed: row.useTotalElapsed,
      durationMs: row.durationMs,
      expanded: row.expanded,
    })),
    [
      { groupId: 'group:tool-segment:a', useTotalElapsed: false, durationMs: 12_500, expanded: false },
      { groupId: 'group:tool-segment:b', useTotalElapsed: false, durationMs: 12_500, expanded: false },
    ],
  )

  const secondExpanded = buildReplyDisplayRows(sections, {
    isExpanded: false,
    isGroupExpanded: groupId => groupId === 'group:tool-segment:b',
    toolSegments,
    tools: [firstTool, secondTool],
  })
  assert.deepEqual(secondExpanded.filter(row => row.visible).map(row => row.id), [
    'collapse-bar:group:tool-segment:a',
    'steering:pwd',
    'collapse-bar:group:tool-segment:b',
    'tool-segment:b',
    'answer',
  ])
})

test('buildReplyDisplayRows keeps a single total-elapsed collapse bar in chronological position', () => {
  const onlyTool = tool('a', 'exec', 'run')
  const toolSegments = new Map([['tool-segment:a', { items: [onlyTool], needsApproval: false }]])

  const normal = buildReplyDisplayRows(splitReplyActivity([
    { kind: 'tool_start', id: 'call-1', toolCallId: 'a' },
    { kind: 'text', id: 'answer', content: 'Done.' },
  ]), { isExpanded: false, toolSegments, tools: [onlyTool] })
  assert.deepEqual(normal.filter(row => row.visible).map(row => row.id), ['collapse-bar:default', 'answer'])
  assert.equal(normal[0]?.kind === 'collapse_bar' && normal[0].useTotalElapsed, true)

  const steeringFirst = buildReplyDisplayRows(splitReplyActivity([
    { kind: 'steering', id: 'steering:early', messageId: 'early' },
    { kind: 'tool_start', id: 'call-1', toolCallId: 'a' },
    { kind: 'text', id: 'answer', content: 'Done.' },
  ]), { isExpanded: false, toolSegments, tools: [onlyTool] })
  assert.deepEqual(steeringFirst.filter(row => row.visible).map(row => row.id), [
    'steering:early',
    'collapse-bar:default',
    'answer',
  ])
})
