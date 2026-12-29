import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { localVoiceModels } from '../src/utils/voiceModels'
import type { SpeechLocalModel } from '../src/types/desktopSpeech'

test('voice settings expose only the local model directory', () => {
  const settings = readFileSync(new URL('../src/components/settings/SettingsVoiceSection.vue', import.meta.url), 'utf8')
  assert.match(settings, /<VoiceLocalModels/)
  assert.match(settings, /model: draft\.model\.trim\(\)/)
  assert.match(settings, /queueVoiceSettingsSave\(/)
  assert.doesNotMatch(settings, /type="submit"|<select\b/)
  assert.doesNotMatch(settings, /VoiceModelPicker|voiceAPI\.models|voiceAPI\.transcribe|SpeechRecognition/)
})

test('local directory filters language and ranks recommendations, speed, accuracy and size', () => {
  const fixture = (id: string, languages: string[], size: number, recommended: boolean, error: number): SpeechLocalModel => ({
    id, name: id, description: 'Dictation', filename: id + '.gguf', size, languages, recommended,
    supportsStreaming: true, supportsTranslation: false, supportsLanguageDetection: false,
    state: 'missing', received: 0, linked: false,
    benchmark: { accuracy: { zh: { grade: 'B', errorPercent: error } }, secondsPer30s: { cpu: 20 / size } },
  })
  const zh = fixture('Mandarin', ['zh'], 5, true, 3)
  const en = fixture('English', ['en'], 2, true, 30)
  const both = fixture('Bilingual', ['en', 'zh'], 8, false, 5)
  const models = [en, both, zh]
  assert.deepEqual(localVoiceModels(models, '', 'auto', 'zh', 'recommended'), [zh, en, both])
  assert.deepEqual(localVoiceModels(models, 'dictation', 'zh', 'zh', 'accuracy'), [zh, both])
  assert.deepEqual(localVoiceModels(models, '', 'zh', 'zh', 'speed'), [both, zh])
  assert.deepEqual(localVoiceModels(models, '', 'auto', 'zh', 'size'), [en, zh, both])
})

test('recording worklet mixes stereo, downsamples to 16 kHz and flushes the last partial PCM frame once', () => {
  const packets: (Float32Array | null)[] = []
  const port: { onmessage?: (event: { data: string }) => void; postMessage: (frame: Float32Array | null) => void } = {
    postMessage: frame => packets.push(frame),
  }
  let Processor!: new () => { process: (channels: Float32Array[][]) => boolean }
  const worklet = readFileSync(new URL('../src/utils/voicePcmProcessor.js', import.meta.url), 'utf8')
  runInNewContext(worklet, {
    sampleRate: 48000,
    Float32Array,
    AudioWorkletProcessor: class { port = port },
    registerProcessor: (_: string, implementation: typeof Processor) => { Processor = implementation },
  })
  const processor = new Processor()
  for (let i = 0; i < 144; i++) {
    assert.equal(processor.process([[new Float32Array(128).fill(0.75), new Float32Array(128).fill(0.25)]]), true)
  }
  assert.equal(packets.length, 1)
  port.onmessage?.({ data: 'finish' })
  port.onmessage?.({ data: 'finish' })
  assert.equal(processor.process([]), false)
  assert.deepEqual(packets.map(frame => frame?.length ?? null), [4096, 2048, null])
  assert.ok(packets[0]!.every(value => value === 0.5))
  assert.ok(packets[1]!.every(value => value === 0.5))
})
