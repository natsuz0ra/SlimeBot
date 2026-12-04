import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { computeCenteredHorizontalScrollLeft, cooperativeError, cooperativeReport, cooperativeStatus, latestAgentTurns, latestCooperativeRootId, measureHorizontalScrollEdges, orderedAgentTree, partitionRailAgents } from '../src/utils/cooperative'
import type { CooperativeAgent, CooperativeSnapshot, CooperativeTurn } from '../src/api/cooperative'

const turn = (id: string, agentId: string, createdAt: string, revision = 1): CooperativeTurn => ({ id, agentId, createdAt, revision, requestId: 'request', status: 'running', inputTokens: 0, outputTokens: 0 })
const agent = (id: string, parentId: string): CooperativeAgent => ({ id, parentId, rootId: 'root', title: id, task: '', profile: 'worker', mode: 'continuable', contextMode: 'isolated', modelId: 'model', workspace: '', depth: 1, createdAt: '', requestId: '' })
const time = (minute: string) => `2026-10-04T10:${minute}:00Z`
const root = (id: string, status: string, createdAt?: string) => ({ id, status, createdAt, consumed: 0, reserved: 0, budget: 0 })
const railAgent = (id: string, requestId: string, minute: string) => ({ ...agent(id, 'root'), requestId, createdAt: time(minute), task: `Task: ${id}` })
const railTurn = (id: string, agentId: string, requestId: string, status: string, minute: string) => ({ ...turn(id, agentId, time(minute)), requestId, status })
const snapshot = (data: Partial<CooperativeSnapshot>): CooperativeSnapshot => ({ agents: [], turns: [], tasks: [], artifacts: [], approvals: [], events: [], ...data })

test('the latest turn wins even when snapshots arrive out of order', () => {
  const current = turn('new', 'agent', '2026-10-04T10:00:00Z', 2)
  const result = latestAgentTurns([current, turn('old', 'agent', '2026-10-04T09:00:00Z'), { ...current, revision: 1 }])
  assert.equal(result.get('agent')?.revision, 2)
})

test('root selection prefers the first running or waiting root and otherwise uses timestamps', () => {
  const completed = root('completed', 'completed', time('20'))
  const waiting = root('waiting', 'waiting', time('10'))
  const running = root('running', 'running', time('15'))
  assert.equal(latestCooperativeRootId([completed, waiting, running]), waiting.id)
  assert.equal(latestCooperativeRootId([completed, running]), running.id)
  assert.equal(latestCooperativeRootId([root('older', 'failed', time('01')), completed]), completed.id)
  assert.equal(latestCooperativeRootId([completed, root('tie', 'completed', time('20'))]), completed.id)
  assert.equal(latestCooperativeRootId([root('first', 'completed'), root('second', 'failed')]), 'first')
  assert.equal(latestCooperativeRootId([root('first', 'completed'), completed]), 'first')
  assert.equal(latestCooperativeRootId([]), '')
  assert.equal(latestCooperativeRootId(), '')
})

test('finished agents follow their latest request while still-running agents remain visible across turns', () => {
  const running = railAgent('running', 'first', '01')
  const persistent = railAgent('persistent', 'first', '02')
  const first = root('first', 'completed', time('00'))
  const second = root('second', 'running', time('10'))
  const turns = [railTurn('live', running.id, 'first', 'running', '03'), railTurn('finished', persistent.id, 'first', 'succeeded', '04')]
  const data = snapshot({ roots: [first], agents: [persistent, running], turns })
  const activityFor = (id: string) => id === running.id ? 'Reading files' : ''

  assert.deepEqual(partitionRailAgents(data, activityFor), {
    current: [
      { id: running.id, title: running.title, status: 'running', activity: 'Reading files', active: true },
      { id: persistent.id, title: persistent.title, status: 'succeeded', activity: persistent.task, active: false },
    ],
    historical: [], active: 1, approvals: 0,
  })
  const next = { ...data, roots: [second, first] }
  const result = partitionRailAgents(next, activityFor)
  assert.deepEqual(result.current.map(item => item.id), [running.id])
  assert.deepEqual(result.historical.map(item => item.id), [persistent.id])

  for (const status of ['running', 'succeeded']) {
    const resumed = { ...next, turns: [...turns, railTurn('resumed', persistent.id, 'second', status, '11')] }
    const result = partitionRailAgents(resumed, activityFor)
    assert.equal(result.current.find(item => item.id === persistent.id)?.status, status)
    assert.deepEqual(result.historical, [])
  }
})

test('the rail keeps all agents and sorts live and historical rows by their most recent timestamps', () => {
  const data = snapshot({
    roots: [root('current', 'running', time('10'))],
    agents: [
      railAgent('oldest', 'old', '00'), railAgent('finished', 'current', '19'),
      railAgent('old-live', 'old', '01'), railAgent('recent-history', 'old', '02'),
      railAgent('new-live', 'current', '15'), railAgent('pending', 'current', '12'),
    ],
    turns: [
      railTurn('finished-turn', 'finished', 'current', 'completed', '18'),
      railTurn('old-live-turn', 'old-live', 'old', 'waiting', '04'),
      railTurn('recent-turn', 'recent-history', 'old', 'failed', '08'),
      railTurn('new-live-turn', 'new-live', 'current', 'stopping', '05'),
      railTurn('oldest-turn', 'oldest', 'old', 'succeeded', '03'),
    ],
    approvals: ['pending', 'approved'].map(status => ({ id: status, status, agentId: 'old-live', toolCallId: '', payload: '' })),
  })
  const result = partitionRailAgents(data, () => '')
  assert.deepEqual(result.current.map(item => item.id), ['new-live', 'old-live', 'finished', 'pending'])
  assert.deepEqual(result.historical.map(item => item.id), ['recent-history', 'oldest'])
  assert.equal(result.active, 2)
  assert.equal(result.approvals, 1)
})

test('empty or absent roots keep only live agents visible', () => {
  const agents = [railAgent('done', 'old', '01'), railAgent('live', 'old', '02'), agent('pending', 'root')]
  const turns = [railTurn('done-turn', 'done', 'old', 'succeeded', '03'), railTurn('live-turn', 'live', 'old', 'running', '04')]
  for (const roots of [undefined, []]) {
    const result = partitionRailAgents(snapshot({ roots, agents, turns }), () => '')
    assert.deepEqual(result.current.map(item => item.id), ['live'])
    assert.deepEqual(result.historical.map(item => item.id), ['done', 'pending'])
  }
})
test('the tree keeps descendants with their parent and preserves orphaned history', () => {
  assert.deepEqual(orderedAgentTree([agent('child', 'parent'), agent('orphan', 'missing'), agent('parent', 'root')], 'root').map(a => a.id), ['parent', 'child', 'orphan'])
})
test('a malformed cycle cannot cause an infinite tree traversal', () => {
  assert.deepEqual(orderedAgentTree([agent('a', 'b'), agent('b', 'a')], 'a').map(a => a.id), ['b', 'a'])
})
test('routing metadata does not show a stale artifact state in a report', () => {
  const report = '已创建文件。'
  assert.equal(cooperativeReport(`${report}\n\nArtifact: 30fbcfe4-2587-4ec2-a8a8-798cc0dc34be (ready); requires integration before the write task is complete.`), report)
  assert.equal(cooperativeReport('Artifact: explained by the agent'), 'Artifact: explained by the agent')
})
test('task and artifact states have clear Chinese and English labels', () => {
  assert.equal(cooperativeStatus('awaiting_integration'), '等待集成')
  assert.equal(cooperativeStatus('validation_failed', true), 'Validation failed')
  assert.equal(cooperativeStatus('custom'), 'custom')
})

test('action errors preserve server details and explain recovery', () => {
  assert.equal(cooperativeError({ response: { data: { error: 'artifact must pass validation before integration' } }, message: 'Request failed with status code 409' }), '成果尚未通过验证，请先运行验证。')
  assert.equal(cooperativeError({ response: { data: { error: 'specific conflict details' } } }), 'specific conflict details')
  assert.equal(cooperativeError(new Error('Network Error'), true), 'Connection unavailable. Please retry shortly.')
})

test('the selected pill is centered within the available horizontal range', () => {
  assert.equal(computeCenteredHorizontalScrollLeft(140, 61, 180, 420), 80.5)
  assert.equal(computeCenteredHorizontalScrollLeft(4, 60, 180, 420), 0)
  assert.equal(computeCenteredHorizontalScrollLeft(354, 60, 180, 420), 240)
  assert.equal(computeCenteredHorizontalScrollLeft(80, 60, 180, 150), 0)
})

test('pill scroll edges allow two pixels of tolerance on either side', () => {
  assert.deepEqual(measureHorizontalScrollEdges(0, 180, 180), { canScrollLeft: false, canScrollRight: false })
  assert.deepEqual(measureHorizontalScrollEdges(0, 180, 182), { canScrollLeft: false, canScrollRight: false })
  assert.deepEqual(measureHorizontalScrollEdges(2, 180, 420), { canScrollLeft: false, canScrollRight: true })
  assert.deepEqual(measureHorizontalScrollEdges(2.5, 180, 420), { canScrollLeft: true, canScrollRight: true })
  assert.deepEqual(measureHorizontalScrollEdges(237.5, 180, 420), { canScrollLeft: true, canScrollRight: true })
  assert.deepEqual(measureHorizontalScrollEdges(238, 180, 420), { canScrollLeft: true, canScrollRight: false })
})

const panelSource = readFileSync(new URL('../src/components/chat/CooperativePanel.vue', import.meta.url), 'utf8')

test('only the modal shows collaboration subtabs and inline mode keeps its stop action', () => {
  assert.match(panelSource, /<div v-if="!inline" class="coop-subbar">/)
  assert.match(panelSource, /<template v-if="inline \|\| tab === 'agents'">/)
  assert.match(panelSource, /<div v-if="inline && \(tree\.length \|\| rootRunning\)" class="coop-agent-bar">/)
  assert.match(panelSource, /<button\s+v-if="inline && rootRunning"[^>]*class="coop-stop coop-stop--compact"[^>]*v-tooltip=/)
})

test('the inline pill bar wires wheel scrolling and both overflow buttons', () => {
  assert.match(panelSource, /<nav\s+ref="agentPillsRef"[^>]*class="coop-agent-pills"[^>]*@scroll\.passive="updatePillScrollEdges"[^>]*@wheel="onAgentPillsWheel"/)
  assert.match(panelSource, /event\.preventDefault\(\)\s+container\.scrollLeft \+= event\.deltaY/)
  assert.match(panelSource, /new ResizeObserver\(updatePillScrollEdges\)/)
  assert.match(panelSource, /v-if="pillScrollEdges\.canScrollLeft"[^>]*v-tooltip=[^>]*@click="scrollAgentPills\(-1\)"\s*>\s*<ChevronLeft\b/)
  assert.match(panelSource, /v-if="pillScrollEdges\.canScrollRight"[^>]*v-tooltip=[^>]*@click="scrollAgentPills\(1\)"\s*>\s*<ChevronRight\b/)
  assert.doesNotMatch(panelSource, /\s(?:v-bind:|:)?title\s*=/)
})

test('the inline bar watches selection and centers the selected pill within its own viewport', () => {
  assert.match(panelSource, /class="coop-agent-pill"[^>]*:data-agent-id="item\.id"[^>]*v-tooltip=/)
  assert.match(panelSource, /watch\(\[selected, displayed, \(\) => tree\.value\.length\]/)
  assert.match(panelSource, /container\.querySelector<HTMLButtonElement>\(`\[data-agent-id=/)
  assert.match(panelSource, /container\.scrollTo\(\{\s*left: computeCenteredHorizontalScrollLeft\(/)
  assert.match(panelSource, /matchMedia\('\(prefers-reduced-motion: reduce\)'\)/)
  assert.doesNotMatch(panelSource, /\.scrollIntoView\(/)
})
