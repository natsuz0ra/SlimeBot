import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import test from 'node:test'
import { dispatchChatSocketMessage, type TodoUpdateData } from '../src/api/chatSocket'

function extractHandler(source: string, handlerName: string, nextHandlerName: string) {
  const pattern = new RegExp(`${handlerName}: (?:async )?\\([\\s\\S]*?\\n\\s*${nextHandlerName}:`)
  const match = source.match(pattern)
  assert.ok(match, `expected to find ${handlerName} handler`)
  return match[0]
}

test('chat socket and store wire runtime todo updates outside history', () => {
  const chatStoreSource = readFileSync(resolve(import.meta.dirname, '../src/stores/chatSessionRuntime.ts'), 'utf8')

  const items: TodoUpdateData['items'] = [{ id: 'todo', content: 'Inspect flow', status: 'in_progress' }]
  const received: Array<[string | undefined, TodoUpdateData['items']]> = []
  const handlers = { onTodoUpdate: (data: TodoUpdateData, sessionId?: string) => received.push([sessionId, data.items]) }
  assert.equal(dispatchChatSocketMessage(JSON.stringify({ type: 'todo_update', sessionId: 'session-1', items }), handlers), true)
  assert.equal(dispatchChatSocketMessage(JSON.stringify({ type: 'todo_update', sessionId: 'session-1', items: null }), handlers), true)
  assert.deepEqual(received, [['session-1', items], ['session-1', []]])

  assert.match(chatStoreSource, /const runtimeTodos = ref<RuntimeTodoItem\[]>\(\[\]\)/)
  assert.match(chatStoreSource, /function applyRuntimeTodoUpdate\(update: TodoUpdateData, sessionId\?: string\)/)
  assert.match(chatStoreSource, /if \(!sessionId \|\| sessionId !== currentSessionId\.value\) return/)
  assert.match(chatStoreSource, /todoPanelOpen\.value = runtimeTodos\.value\.length > 0/)
  assert.match(chatStoreSource, /function clearRuntimeTodos\(\)/)
})

test('HomePage mounts the runtime todo panel outside message history', () => {
  const homeSource = readFileSync(resolve(import.meta.dirname, '../src/pages/HomePage.vue'), 'utf8')
  const panelSource = readFileSync(resolve(import.meta.dirname, '../src/components/chat/TodoPanel.vue'), 'utf8')
  const railSource = readFileSync(resolve(import.meta.dirname, '../src/components/home/WorkspaceUtilityRail.vue'), 'utf8')

  assert.match(homeSource, /import TodoPanel from '@\/components\/chat\/TodoPanel\.vue'/)
  assert.match(homeSource, /<WorkspaceUtilityRail[\s\S]*<template #progress>[\s\S]*<TodoPanel :items="store\.runtimeTodos"[\s\S]*@toggle="store\.toggleTodoPanel"/)
  assert.match(railSource, /v-if="currentAgents\.length \+ historicalAgents\.length > 0"[\s\S]*desktopAgents[\s\S]*<slot name="progress"/)
  assert.match(panelSource, /:aria-expanded="open"/)
  assert.match(panelSource, /icons\[item\.status\]/)
  assert.match(panelSource, /completed.*items\.length/)
  assert.doesNotMatch(panelSource, /position:\s*absolute/)
  assert.match(panelSource, /\.todo-panel-item--completed\s+\.todo-panel-text\s*{[\s\S]*text-decoration:\s*line-through/)
})

test('runtime todo persists after a response finishes until the next turn starts', () => {
  const chatStoreSource = readFileSync(resolve(import.meta.dirname, '../src/stores/chatSessionRuntime.ts'), 'utf8')
  const onStart = extractHandler(chatStoreSource, 'onStart', 'onChunk')
  const onDone = extractHandler(chatStoreSource, 'onDone', 'onError')
  const onError = extractHandler(chatStoreSource, 'onError', 'onToolCallStart')

  assert.match(onStart, /clearRuntimeTodos\(\)/)
  assert.doesNotMatch(onDone, /clearRuntimeTodos\(\)/)
  assert.doesNotMatch(onError, /clearRuntimeTodos\(\)/)
})
