import assert from 'node:assert/strict'
import test from 'node:test'
import type { ToolCallItem } from '../src/api/chat'
import type { ReplyTimelineEntry } from '../src/types/chat'
import { omitTodoUpdateTimeline, splitReplyActivity, summarizeReplyTools } from '../src/utils/replyActivity'

const tool = (toolCallId: string, toolName: string, command = 'read', status: ToolCallItem['status'] = 'completed'): ToolCallItem =>
  ({ toolCallId, toolName, command, status, params: {}, requiresApproval: false })

test('tool groups split at interim prose, thinking, and applied user guidance', () => {
  const entries: ReplyTimelineEntry[] = [
    { kind: 'tool_start', id: 'one', toolCallId: 'a' },
    { kind: 'tool_result', id: 'one-end', toolCallId: 'a' },
    { kind: 'tool_start', id: 'two', toolCallId: 'b' },
    { kind: 'text', id: 'preamble', content: 'I will inspect the files.' },
    { kind: 'tool_start', id: 'three', toolCallId: 'c' },
    { kind: 'thinking', id: 'thought', content: 'Checking results', done: true },
    { kind: 'tool_start', id: 'four', toolCallId: 'd' },
    { kind: 'steering', id: 'steering:change', messageId: 'change' },
    { kind: 'tool_start', id: 'five', toolCallId: 'e' },
    { kind: 'text', id: 'answer-part-1', content: 'Summary.' },
    { kind: 'text', id: 'answer-part-2', content: 'Details.' },
    { kind: 'tool_result', id: 'five-end', toolCallId: 'e' },
  ]
  const { activity, output } = splitReplyActivity(entries)
  assert.deepEqual(activity.map(row => row.kind === 'tools' ? row.toolCallIds : row.entry.kind), [
    ['a', 'b'], 'text', ['c'], 'thinking', ['d'], 'steering', ['e'],
  ])
  assert.deepEqual(output.map(row => row.id), ['answer-part-1', 'answer-part-2'])
})

test('todo updates stay out of the tool groups and do not displace the final answer', () => {
  const entries: ReplyTimelineEntry[] = [
    { kind: 'tool_start', id: 'cmd', toolCallId: 'cmd' },
    { kind: 'text', id: 'answer', content: 'Ready.' },
    { kind: 'tool_start', id: 'todo', toolCallId: 'todo' },
    { kind: 'tool_result', id: 'todo-result', toolCallId: 'todo' },
  ]
  const visible = omitTodoUpdateTimeline(entries, [tool('cmd', 'exec', 'run'), tool('todo', 'todo', 'update')])
  const result = splitReplyActivity(visible)
  assert.equal(result.activity.length, 1)
  assert.deepEqual(result.output.map(row => row.id), ['answer'])
  assert.equal(entries.length, 4)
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
