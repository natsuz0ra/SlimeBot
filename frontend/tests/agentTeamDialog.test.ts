import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import test from 'node:test'

const projectRoot = resolve(import.meta.dirname, '..')

test('Team 摘要优先切到右侧子代理栏并保留弹窗回退', () => {
  const source = readFileSync(resolve(projectRoot, 'src/components/chat/AgentTeamBlock.vue'), 'utf8')
  const bodySource = readFileSync(resolve(projectRoot, 'src/components/chat/AssistantMessageBody.vue'), 'utf8')

  assert.match(source, /openAgentDetails/)
  assert.match(source, /openDetails/)
  assert.match(source, /AgentTeamDetailDialog/)
  assert.match(source, /\.agent-team\s*\{[^}]*width:\s*100%;/)
  assert.match(source, /\.agent-team-summary\s*\{[^}]*min-height:\s*26px;/)
  assert.match(source, /\.agent-team\s*\{[^}]*border:\s*1px solid var\(--tool-card-border, rgba\(100, 116, 139, 0\.15\)\);[^}]*border-radius:\s*8px;[^}]*linear-gradient\(90deg, var\(--tool-section-bg, rgba\(99, 102, 241, 0\.04\)\), transparent\),\s*var\(--glass-card\);[^}]*box-shadow:\s*var\(--glass-rim\);/)
  assert.match(source, /\.agent-team:hover\s*\{[^}]*border-color:\s*var\(--tool-card-border-hover, rgba\(100, 116, 139, 0\.3\)\);[^}]*box-shadow:\s*var\(--tool-card-shadow-hover, none\);/)
  assert.doesNotMatch(source, /mdiChevronRight/)
  assert.doesNotMatch(source, /agent-team-chevron/)
  assert.doesNotMatch(source, /<ToolCallInline/)
  assert.doesNotMatch(source, /agent-team-detail-hint/)
  assert.match(bodySource, /embedAgentTeamsInTimeline/)
  assert.match(bodySource, /v-else-if="row\.entry\.kind === 'agent_team'"/)
})

test('Team 详情弹窗只在待审批时复用工具审批组件', () => {
  const path = resolve(projectRoot, 'src/components/chat/AgentTeamDetailDialog.vue')
  assert.ok(existsSync(path), 'AgentTeamDetailDialog.vue should exist')
  const source = readFileSync(path, 'utf8')

  assert.match(source, /pendingTool/)
  assert.match(source, /<ToolCallInline/)
  assert.match(source, /buildAgentTeamResultPreview/)
  assert.doesNotMatch(source, /nested-tools=/)
})

test('Team 详情弹窗挂载为可见状态时立即初始化选中成员', () => {
  const source = readFileSync(resolve(projectRoot, 'src/components/chat/AgentTeamDetailDialog.vue'), 'utf8')

  assert.match(
    source,
    /watch\(\(\) => props\.visible, \(visible\) => \{[\s\S]*?if \(visible\) chooseInitialMember\(true\)[\s\S]*?\}, \{ immediate: true \}\)/,
  )
})

test('Team 详情弹窗在深色主题下使用语义正文颜色', () => {
  const source = readFileSync(resolve(projectRoot, 'src/components/chat/AgentTeamDetailDialog.vue'), 'utf8')

  assert.match(
    source,
    /\.agent-team-detail-dialog\s*\{[^}]*color:\s*var\(--text-primary\)/,
  )
})

test('AppDialog 管理焦点锁定和关闭后的焦点归还', () => {
  const source = readFileSync(resolve(projectRoot, 'src/components/ui/AppDialog.vue'), 'utf8')

  assert.match(source, /previouslyFocused/)
  assert.match(source, /focusableElements/)
  assert.match(source, /e\.key === 'Tab'/)
  assert.match(source, /panelRef/)
})
