import assert from 'node:assert/strict'
import test from 'node:test'
import { nextTick, ref } from 'vue'
import {
  NEW_SESSION_DRAFT_ID,
  SESSION_DRAFTS_STORAGE_KEY,
  isDraftContent,
  useSessionDrafts,
} from '../src/composables/home/useSessionDrafts'
import { buildSidebarSessionGroups, sortDraftsFirst } from '../src/utils/sessionGroups'

function memoryStorage() {
  const values = new Map<string, string>()
  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => { values.set(key, value) },
    removeItem: (key: string) => { values.delete(key) },
    values,
  }
}

function setup() {
  const storage = memoryStorage()
  ;(globalThis as { localStorage?: unknown }).localStorage = storage
  const inputValue = ref('')
  const pendingFiles = ref<File[]>([])
  const drafts = useSessionDrafts({ inputValue, pendingFiles })
  return { storage, inputValue, pendingFiles, drafts }
}

test('switching sessions keeps unsent text with its session and restores it on return', async () => {
  const { inputValue, drafts } = setup()
  drafts.switchTo('a')
  inputValue.value = 'half written question'
  await nextTick()
  assert.deepEqual(drafts.draftSessionIds.value, [], 'no marker while the user is still in the session')

  drafts.switchTo('b')
  assert.equal(inputValue.value, '')
  assert.deepEqual(drafts.draftSessionIds.value, ['a'], 'leaving the session raises the marker')

  drafts.switchTo('a')
  assert.equal(inputValue.value, 'half written question')
  assert.deepEqual(drafts.draftSessionIds.value, [], 'returning to the session clears its marker')
})

test('attachments alone count as a draft and travel with their session', async () => {
  const { inputValue, pendingFiles, drafts } = setup()
  drafts.switchTo('a')
  const file = { name: 'shot.png' } as File
  pendingFiles.value = [file]
  await nextTick()

  drafts.switchTo('b')
  assert.deepEqual(pendingFiles.value, [])
  drafts.switchTo('a')
  assert.deepEqual(pendingFiles.value, [file])
  assert.equal(inputValue.value, '')
})

test('a completed upload consumes the sent files while keeping files and references added during the upload', () => {
  const { inputValue, pendingFiles, drafts } = setup()
  const sent = new File(['one'], 'sent.png')
  const remaining = new File(['two'], 'next.png')
  drafts.switchTo('a')
  inputValue.value = '@docs/next.md'
  pendingFiles.value = [sent, remaining]
  drafts.consumeSentDraft('a', 'already submitted', [sent], null)
  assert.equal(inputValue.value, '@docs/next.md')
  assert.deepEqual(pendingFiles.value, [remaining])

  drafts.switchTo('b')
  drafts.consumeSentDraft('a', '@docs/next.md', [], null)
  drafts.switchTo('a')
  assert.equal(inputValue.value, '')
  assert.deepEqual(pendingFiles.value, [remaining])
})

test('deleting the text or sending clears the draft marker', async () => {
  const { inputValue, drafts } = setup()
  drafts.switchTo('a')
  inputValue.value = 'draft'
  await nextTick()
  assert.equal(drafts.hasDraft('a'), true)
  assert.deepEqual(drafts.draftSessionIds.value, [])

  inputValue.value = '   '
  await nextTick()
  assert.equal(drafts.hasDraft('a'), false)
  assert.deepEqual(drafts.draftSessionIds.value, [])

  inputValue.value = 'again'
  await nextTick()
  drafts.switchTo('b')
  assert.deepEqual(drafts.draftSessionIds.value, ['a'])
  drafts.clear('a')
  assert.equal(drafts.hasDraft('a'), false)
  assert.deepEqual(drafts.draftSessionIds.value, [])
})

test('drafts persist their text, prune deleted sessions and never expose the new-chat bucket', async () => {
  const { storage, inputValue, drafts } = setup()
  drafts.switchTo('a')
  inputValue.value = 'keep me'
  await nextTick()
  drafts.switchTo(NEW_SESSION_DRAFT_ID)
  inputValue.value = 'new chat text'
  await nextTick()

  const stored = JSON.parse(storage.getItem(SESSION_DRAFTS_STORAGE_KEY) || '{}')
  assert.deepEqual(stored, { a: 'keep me', [NEW_SESSION_DRAFT_ID]: 'new chat text' })
  assert.deepEqual(drafts.draftSessionIds.value, ['a'])

  drafts.prune(['b'])
  assert.equal(drafts.hasDraft('a'), false)
  assert.equal(drafts.hasDraft(NEW_SESSION_DRAFT_ID), true)
  assert.deepEqual(JSON.parse(storage.getItem(SESSION_DRAFTS_STORAGE_KEY) || '{}'), { [NEW_SESSION_DRAFT_ID]: 'new chat text' })
})

test('reply and quote references follow their session and stay out of local storage', () => {
  const { storage, drafts } = setup()
  const reply = { kind: 'reply', messageId: 'first', content: 'Full answer', preview: 'Full answer' } as const
  const quote = { kind: 'quote', messageId: 'second', content: 'Selected words', preview: 'Selected words' } as const
  drafts.switchTo('a')
  drafts.setReplyReference(reply)
  drafts.switchTo('b')
  assert.equal(drafts.replyReference.value, null)
  assert.deepEqual(drafts.draftSessionIds.value, ['a'])
  drafts.setReplyReference(quote)
  drafts.switchTo('a')
  assert.deepEqual(drafts.replyReference.value, reply)
  assert.deepEqual(drafts.draftSessionIds.value, ['b'])
  assert.equal(storage.getItem(SESSION_DRAFTS_STORAGE_KEY), '{}')
  drafts.clear('a')
  assert.equal(drafts.replyReference.value, null)
  drafts.prune(['a'])
  drafts.switchTo('b')
  assert.equal(drafts.replyReference.value, null)
})

test('stored text drafts are restored on the next page load without a marker until the session is left', () => {
  const storage = memoryStorage()
  storage.setItem(SESSION_DRAFTS_STORAGE_KEY, JSON.stringify({ a: 'from last time', b: '   ', c: 7 }))
  ;(globalThis as { localStorage?: unknown }).localStorage = storage
  const drafts = useSessionDrafts({ inputValue: ref(''), pendingFiles: ref<File[]>([]) })
  assert.deepEqual(drafts.draftSessionIds.value, [])
  assert.equal(drafts.hasDraft('a'), true)
  assert.equal(drafts.hasDraft('b'), false)
  assert.equal(drafts.hasDraft('c'), false)
})

test('draft content ignores whitespace-only text', () => {
  assert.equal(isDraftContent('', []), false)
  assert.equal(isDraftContent(' \n\t ', []), false)
  assert.equal(isDraftContent('x', []), true)
  assert.equal(isDraftContent('', [{} as File]), true)
})

test('sidebar groups float draft sessions to the top of their project without reordering the rest', () => {
  const sessions = [
    { id: 'a', name: 'a', updatedAt: '2026-12-05', workingDirectory: '/one' },
    { id: 'b', name: 'b', updatedAt: '2026-12-04', workingDirectory: '/one' },
    { id: 'c', name: 'c', updatedAt: '2026-12-03', workingDirectory: '/one' },
    { id: 'd', name: 'd', updatedAt: '2026-12-02', workingDirectory: '/two' },
    { id: 'p', name: 'p', updatedAt: '2026-12-01', workingDirectory: '/one', isPinned: true, pinnedAt: '2026-12-01' },
  ]
  const hasDraft = (id: string) => id === 'c' || id === 'd'
  const groups = buildSidebarSessionGroups(sessions, 'Other', undefined, hasDraft)
  assert.deepEqual(groups.directoryGroups.map(group => group.sessions.map(session => session.id)), [['c', 'a', 'b'], ['d']])
  assert.deepEqual(groups.pinnedSessions.map(session => session.id), ['p'])
  assert.deepEqual(groups.directories.map(group => group.sessions.map(session => session.id)), [['a', 'b', 'c', 'p'], ['d']])
  assert.deepEqual(sortDraftsFirst(sessions, hasDraft).map(session => session.id), ['c', 'd', 'a', 'b', 'p'])
  assert.deepEqual(sortDraftsFirst(sessions).map(session => session.id), ['a', 'b', 'c', 'd', 'p'])
})
