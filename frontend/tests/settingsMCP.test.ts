import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { register } from 'tsx/esm/api'
import { effectScope, ref } from 'vue'
import { mcpAPI } from '../src/api/mcp'
import type { MCPConfig, MCPToolListResponse } from '../src/types/settings'

test('opening MCP settings shows cached health and probes enabled servers with retry', async (t) => {
  const unregister = register({ tsconfig: fileURLToPath(new URL('../tsconfig.app.json', import.meta.url)) })
  t.after(unregister)
  const { useSettingsMCP } = await import('../src/composables/settings/useSettingsMCP')
  const active = ref(false)
  const configs = ref<MCPConfig[]>([])
  const server: MCPConfig = {
    id: 'docs', name: 'Documentation', config: '{}', isEnabled: true,
    runtimeStatus: { status: 'error', error: 'previous failure', checkedAt: '2026-04-29T01:02:03Z', toolCount: 0 },
  }
  const probe = Promise.withResolvers<MCPToolListResponse>()
  const success: MCPToolListResponse = {
    configId: server.id, name: server.name, status: 'loaded', isEnabled: true,
    loadedAt: '2026-04-29T01:03:03Z', error: '', toolCount: 1, tools: [],
  }
  const calls: string[] = []
  t.mock.method(mcpAPI, 'list', async () => [server, { ...server, id: 'disabled', isEnabled: false }])
  t.mock.method(mcpAPI, 'tools', (id: string) => {
    calls.push(id)
    return calls.length === 1 ? probe.promise : Promise.resolve(success)
  })
  const scope = effectScope()
  t.after(() => scope.stop())
  const settings = scope.run(() => useSettingsMCP({
    active, mcpList: configs, mcpDialogVisible: ref(false), mcpSubmitting: ref(false),
    toast: { error: assert.fail }, t: key => key,
  }))!

  active.value = true
  await setImmediate()
  assert.deepEqual(calls, ['docs'])
  const docs = configs.value[0]!
  assert.equal(docs.runtimeStatus?.error, 'previous failure')
  assert.equal(settings.expandedMCPToolsID.value, '')

  probe.reject(new Error('request failed'))
  await setImmediate()
  assert.equal(docs.runtimeStatus?.status, 'error')
  assert.equal(docs.runtimeStatus?.error, 'mcpToolsCheckFailed')

  await settings.loadMCPTools(docs, true)
  assert.deepEqual(docs.runtimeStatus, { status: 'ok', error: '', checkedAt: success.loadedAt, toolCount: 1 })
  assert.deepEqual(calls, ['docs', 'docs'])
})
