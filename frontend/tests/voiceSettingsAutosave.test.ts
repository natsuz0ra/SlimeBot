import assert from 'node:assert/strict'
import test from 'node:test'
import { queueVoiceSettingsSave, voiceSettingsChanges, waitForVoiceSettingsSaves, type VoiceSettingsSnapshot } from '../src/utils/voiceSettingsAutosave'

test('voice settings save only changed fields and can clear the current project dictionary', () => {
  const previous: VoiceSettingsSnapshot = {
    enabled: true, model: 'small', language: 'auto',
    options: {
      microphoneId: '', microphonePriority: [], gesture: 'both', shortcut: 'mod+shift+d',
      filterSilence: true, preview: true, translate: false, removeFillers: false, vocabulary: [], prompt: '',
      acceleration: 'auto', idle: '5min', cleanupEnabled: false, cleanupModel: '', cleanupInstructions: '', correctionCue: '',
    },
    projectVocabulary: [{ term: 'SlimeBot' }],
  }
  const next = { ...previous, enabled: false, projectVocabulary: [] }
  assert.deepEqual(voiceSettingsChanges(previous, next), { enabled: false, projectVocabulary: [] })
  assert.deepEqual(voiceSettingsChanges(next, next), {})
})

test('a pending save finishes before the next write or settings reload, including after a failure', async () => {
  const writes: string[] = []
  let rejectFirst!: (error: Error) => void
  const first = queueVoiceSettingsSave(() => {
    writes.push('project A')
    return new Promise<void>((_, reject) => { rejectFirst = reject })
  })
  const second = queueVoiceSettingsSave(async () => { writes.push('project B') })
  const loaded = waitForVoiceSettingsSaves().then(() => { writes.push('reload') })

  await Promise.resolve()
  assert.deepEqual(writes, ['project A'])
  rejectFirst(new Error('save failed'))
  await assert.rejects(first, /save failed/)
  await second
  await loaded
  assert.deepEqual(writes, ['project A', 'project B', 'reload'])
})
