import assert from 'node:assert/strict'
import test from 'node:test'
import { dispatchChatSocketMessage } from '../src/api/chatSocket'
import { normalizePromptSuggestion, shouldShowPromptSuggestion } from '../src/utils/promptSuggestion'
import { workspaceDirectoryName } from '../src/utils/sessionGroups'

test('normalizePromptSuggestion collapses whitespace and trims', () => {
  assert.equal(normalizePromptSuggestion('  继续优化\n  布局  '), '继续优化 布局')
  assert.equal(normalizePromptSuggestion('   '), '')
  assert.equal(normalizePromptSuggestion(undefined), '')
})

test('shouldShowPromptSuggestion only shows for idle empty composer with a suggestion', () => {
  const base = {
    suggestion: '那把这轮改动按功能分批提交吧，别拆太细',
    modelValue: '',
    isStreaming: false,
    planConfirmationVisible: false,
    pendingFileCount: 0,
    composing: false,
  }
  assert.equal(shouldShowPromptSuggestion(base), true)
  assert.equal(shouldShowPromptSuggestion({ ...base, suggestion: '  ' }), false)
  assert.equal(shouldShowPromptSuggestion({ ...base, modelValue: 'hello' }), false)
  assert.equal(shouldShowPromptSuggestion({ ...base, isStreaming: true }), false)
  assert.equal(shouldShowPromptSuggestion({ ...base, planConfirmationVisible: true }), false)
  assert.equal(shouldShowPromptSuggestion({ ...base, pendingFileCount: 1 }), false)
  assert.equal(shouldShowPromptSuggestion({ ...base, composing: true }), false)
})

test('dispatches prompt_suggestion WebSocket frame to handler', () => {
  const received: Array<{ sessionId?: string; suggestion: string }> = []
  const ok = dispatchChatSocketMessage(JSON.stringify({
    type: 'prompt_suggestion',
    sessionId: 'session-1',
    suggestion: '帮我跑一下测试',
  }), {
    onPromptSuggestion: (suggestion, sessionId) => received.push({ sessionId, suggestion }),
  })
  assert.equal(ok, true)
  assert.deepEqual(received, [{ sessionId: 'session-1', suggestion: '帮我跑一下测试' }])
})

test('workspaceDirectoryName extracts folder display name across platforms', () => {
  assert.equal(workspaceDirectoryName('G:\\gitCode\\SlimeBot'), 'SlimeBot')
  assert.equal(workspaceDirectoryName('G:\\gitCode\\SlimeBot\\'), 'SlimeBot')
  assert.equal(workspaceDirectoryName('/Users/dev/projects/slimebot/'), 'slimebot')
  assert.equal(workspaceDirectoryName('C:\\'), 'C:')
  assert.equal(workspaceDirectoryName('/'), '/')
  assert.equal(workspaceDirectoryName('   '), '')
  assert.equal(workspaceDirectoryName(undefined), '')
})
