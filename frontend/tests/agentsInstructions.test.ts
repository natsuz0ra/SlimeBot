import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import test from 'node:test'
import { i18n } from '../src/i18n'

test('settings payload ignores custom instructions because they use a dedicated API', () => {
  const source = readFileSync(resolve(import.meta.dirname, '../src/utils/settingsPayload.ts'), 'utf8')

  assert.doesNotMatch(source, /agentsInstructions/)
  assert.doesNotMatch(source, /agentsContent/)
})

test('settings panel exposes a dedicated custom instructions editor tab', () => {
  const source = readFileSync(resolve(import.meta.dirname, '../src/components/settings/SettingsPanel.vue'), 'utf8')

  assert.match(source, /agentsInstructionsAPI/)
  assert.match(source, /SettingsAgentsTab/)
  assert.match(source, /key: 'agents', labelKey: 'agentsSettings'/)
  assert.match(source, /saveAgentsInstructions/)
  assert.match(source, /toast\.success\(t\('agentsSaveSuccess'\)\)/)
  assert.match(source, /toast\.error\(t\('agentsSaveFailed'\)\)/)
})

test('custom instructions copy describes the global prompt and project instructions in both languages', () => {
  const source = readFileSync(resolve(import.meta.dirname, '../src/components/settings/SettingsAgentsTab.vue'), 'utf8')
  const chinese = i18n.global.getLocaleMessage('zh-CN') as Record<string, string>
  const english = i18n.global.getLocaleMessage('en-US') as Record<string, string>

  assert.match(source, /t\('agentsDescription'\)/)
  assert.match(source, /:placeholder="t\('agentsPlaceholder'\)"/)
  assert.equal(chinese.agentsSettings, '自定义指令')
  assert.equal(english.agentsSettings, 'Custom Instructions')
  assert.match(chinese.agentsDescription, /每次对话的系统提示词.*AGENTS\.md.*项目指令/)
  assert.match(english.agentsDescription, /system prompt for every conversation.*AGENTS\.md.*project instructions/)
})

test('custom instructions save button centers label optically with the shared control label', () => {
  const source = readFileSync(resolve(import.meta.dirname, '../src/components/settings/SettingsAgentsTab.vue'), 'utf8')
  assert.match(source, /<span class="control-label">/)
  const rule = source.match(/\.agents-save-btn\s*\{([^}]+)\}/)?.[1] ?? ''
  assert.match(rule, /display:\s*inline-flex/)
  assert.match(rule, /align-items:\s*center/)
  assert.match(rule, /justify-content:\s*center/)
  assert.match(rule, /min-height:\s*30px/)
  assert.match(rule, /padding:\s*0 12px/)
})
