const assert = require('node:assert/strict')
const { mkdtemp, readFile, rm } = require('node:fs/promises')
const { tmpdir } = require('node:os')
const { join, resolve } = require('node:path')
const moduleRoot = process.argv[3] ? resolve(process.argv[3]) : __dirname
const { SpeechEngine } = require(join(moduleRoot, 'speech-engine.cjs'))
const { SpeechModelStore, silero } = require(join(moduleRoot, 'speech-models.cjs'))

async function smoke(source) {
  const data = await readFile(join(source, 'speech.pcm'))
  const pcm = new Float32Array(data.buffer, data.byteOffset, data.byteLength / 4)
  const runtime = await mkdtemp(join(tmpdir(), 'slimebot-voice-engine-'))
  const store = new SpeechModelStore(runtime)
  const engine = new SpeechEngine(store)
  try {
    for (const [streaming, filtering] of [[false, false], [false, true], [true, true]]) {
      if (filtering && !await store.resolve(silero.id)) await store.install(silero.id, source)
      const id = 'handy-computer/moonshine-' + (streaming ? 'streaming-' : '') + 'tiny-gguf'
      await store.install(id, source)
      const started = await engine.begin('test', {
        model: id, language: 'en', acceleration: 'cpu', idle: 'immediately', filterSilence: true, preview: true,
      })
      assert.equal(started.streaming, streaming)
      assert.equal(started.filtering, filtering)
      for (let i = 0; i < pcm.length; i += 4096) {
        const preview = await engine.send('test', 'feed', pcm.slice(i, i + 4096))
        assert.equal(typeof preview.committed, 'string')
        assert.equal(typeof preview.tentative, 'string')
      }
      const { text } = await engine.send('test', 'finish')
      assert.match(text, /hello world/i)
      assert.match(text, /transcription test/i)
      assert.equal(engine.worker, undefined)
      console.log(id + ' (' + started.backend + ', VAD ' + (started.filtering ? 'on' : 'off') + ') ' + text)
    }
  } finally {
    engine.close()
    store.close()
    await rm(runtime, { recursive: true, force: true })
  }
}

smoke(process.argv[2]).catch(error => {
  console.error(error)
  process.exitCode = 1
})
