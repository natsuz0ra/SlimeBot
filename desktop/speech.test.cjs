const assert = require('node:assert/strict')
const { createHash } = require('node:crypto')
const { readFileSync } = require('node:fs')
const { access, mkdir, mkdtemp, readFile, rm, symlink, writeFile } = require('node:fs/promises')
const { tmpdir } = require('node:os')
const { join } = require('node:path')
const { test } = require('node:test')
const { runInNewContext } = require('node:vm')
const { SpeechModelStore, catalog, silero } = require('./speech-models.cjs')
const { SpeechEngine } = require('./speech-engine.cjs')
const { createSpeechAudio } = require('./speech-audio.cjs')

const sample = 'fake-gguf-fixture'
const model = {
  id: 'fixture/model', revision: '1'.repeat(40), filename: 'test.gguf', size: sample.length,
  sha256: createHash('sha256').update(sample).digest('hex'), supportsStreaming: true,
}

async function fixture(t) {
  const root = await mkdtemp(join(tmpdir(), 'slimebot-speech-test-'))
  t.after(() => rm(root, { recursive: true, force: true, maxRetries: 5, retryDelay: 20 }))
  return root
}

function loadSpeechModule(filename, modules, globals = {}) {
  const path = join(__dirname, filename)
  const module = { exports: {} }
  runInNewContext(readFileSync(path, 'utf8'), {
    module, require: name => Object.hasOwn(modules, name) ? modules[name] : require(name),
    __filename: path, process, fetch, AbortController, AbortSignal, ...globals,
  }, { filename: path })
  return module.exports
}

test('downloads the pinned revision, verifies contents, and restores installed state on restart', async t => {
  const root = await fixture(t)
  const states = []
  const store = new SpeechModelStore(root, { models: [model], onChange: () => states.push(store.jobs.get(model.id)?.state),
    fetchModel: async url => {
      assert.ok(url.endsWith('/resolve/' + model.revision + '/' + model.filename))
      return new Response(sample)
    },
  })
  await writeFile(store.files(model).partial, 'old incomplete part')
  assert.equal((await store.listing())[0].state, 'missing')
  const download = store.install(model.id)
  assert.equal(store.install(model.id), download)
  await download
  assert.ok(states.includes('downloading'))
  assert.ok(states.includes('verifying'))
  assert.equal((await store.listing())[0].state, 'installed')
  await assert.rejects(access(store.files(model).partial), { code: 'ENOENT' })
  const restarted = new SpeechModelStore(root, { models: [model] })
  assert.equal(await readFile(await restarted.resolve(model.id), 'utf8'), sample)
  await restarted.delete(model.id)
  assert.equal(await restarted.resolve(model.id), undefined)
})

test('resumes a retained partial download and rejects an invalid range without destroying progress', async t => {
  const root = await fixture(t)
  const prefix = sample.slice(0, 5)
  let range
  let resume = true
  const store = new SpeechModelStore(root, { models: [model], fetchModel: async (_url, options) => {
    range = options.headers.Range
    if (!resume) return new Response(sample)
    return new Response(sample.slice(5), { status: 206, headers: { 'Content-Range': `bytes 5-${sample.length - 1}/${sample.length}` } })
  } })
  await writeFile(store.files(model).partial, prefix)
  await store.install(model.id)
  assert.equal(range, 'bytes=5-')
  assert.equal(await readFile(await store.resolve(model.id), 'utf8'), sample)

  await store.delete(model.id)
  await writeFile(store.files(model).partial, prefix)
  resume = false
  await store.install(model.id)
  assert.equal(range, 'bytes=5-')
  assert.equal(await readFile(await store.resolve(model.id), 'utf8'), sample)

  await store.delete(model.id)
  await writeFile(store.files(model).partial, prefix)
  resume = true
  const invalid = new SpeechModelStore(root, { models: [model], fetchModel: async () =>
    new Response(sample.slice(5), { status: 206, headers: { 'Content-Range': 'bytes 0-4/17' } }) })
  await assert.rejects(invalid.install(model.id), /range/)
  assert.equal(await readFile(invalid.files(model).partial, 'utf8'), prefix)
})

test('rejects a bad checksum, cancels an active stream, and can link an existing directory without deleting its data', async t => {
  const root = await fixture(t)
  let response = new Response('x'.repeat(sample.length))
  const store = new SpeechModelStore(root, { models: [model], fetchModel: async () => response })
  await assert.rejects(store.install(model.id), /checksum/)
  assert.equal((await store.listing())[0].state, 'failed')
  await assert.rejects(access(store.files(model).partial), { code: 'ENOENT' })

  let began
  const opened = new Promise(resolve => { began = resolve })
  response = new Response(new ReadableStream({
    pull(controller) {
      return new Promise(() => {
        controller.enqueue(Uint8Array.of(1))
        began()
      })
    },
  }))
  const slow = store.install(model.id)
  await opened
  for (let attempt = 0; attempt < 50; attempt++) {
    const retained = await readFile(store.files(model).partial, 'utf8').catch(() => '')
    if (retained.length) break
    await new Promise(resolve => setTimeout(resolve, 2))
  }
  store.cancel(model.id)
  await assert.rejects(slow, { name: 'AbortError' })
  assert.equal((await store.listing())[0].state, 'missing')
  assert.equal(await readFile(store.files(model).partial, 'utf8'), '\x01')

  const externalDirectory = join(root, 'nested', 'models')
  const external = join(externalDirectory, model.filename)
  await mkdir(externalDirectory, { recursive: true })
  await writeFile(external, sample)
  await store.install(model.id, root)
  assert.equal((await store.listing())[0].linked, true)
  assert.equal(await store.resolve(model.id), external)
  await store.delete(model.id)
  assert.equal(await readFile(external, 'utf8'), sample)
})

test('native engine serializes recording, streams previews, falls back to CPU, unloads, and can cancel inference', async () => {
  const calls = []
  let rejectsPending
  const store = { get: () => model, resolve: async id => '/verified/' + id }
  const engine = new SpeechEngine(store, () => ({
    live: true,
    close() { this.live = false; rejectsPending?.(new Error('voiceNativeInterrupted')) },
    async call(command, args) {
      calls.push([command, args])
      if (command === 'load' && args.acceleration === 'auto') throw new Error('GPU unavailable')
      if (command === 'load') return { backend: 'CPU' }
      if (command === 'begin') return { streaming: true }
      if (command === 'finish') return { text: 'fixture transcript' }
      if (args.pcm.length === 2) return { committed: 'first', tentative: 'second' }
      return new Promise((_resolve, reject) => { rejectsPending = reject })
    },
  }))
  const options = { model: model.id, acceleration: 'auto', idle: 'immediately', preview: true }
  const opening = engine.begin('first', options)
  await assert.rejects(engine.begin('second', options), /Busy/)
  assert.deepEqual(await opening, { streaming: true, backend: 'CPU' })
  await assert.rejects(engine.send('second', 'feed', Float32Array.of(0)), /Interrupted/)
  assert.deepEqual(await engine.send('first', 'feed', Float32Array.of(0, 1)), { committed: 'first', tentative: 'second' })
  assert.deepEqual(await engine.send('first', 'finish'), { text: 'fixture transcript' })
  assert.equal(engine.worker, undefined)
  assert.deepEqual(calls.filter(([command]) => command === 'load').map(([, args]) => args.acceleration), ['auto', 'cpu'])
  await engine.begin('second', options)
  const transcribing = engine.send('second', 'feed', Float32Array.of(0))
  engine.cancel('first')
  assert.equal(engine.run.id, 'second')
  engine.cancel('second')
  await assert.rejects(transcribing, /Interrupted/)
  assert.equal(engine.worker, undefined)
})

test('runtime idle changes apply after recording and CPU fallback survives unloading', async () => {
  const loads = []
  const store = { get: () => model, resolve: async id => '/verified/' + id }
  const engine = new SpeechEngine(store, () => ({
    live: true,
    close() { this.live = false },
    async call(command, args) {
      if (command === 'load') {
        loads.push(args.acceleration)
        if (args.acceleration === 'auto') throw new Error('GPU unavailable')
        return { backend: 'CPU' }
      }
      return command === 'begin' ? { streaming: true } : { text: '' }
    },
  }))
  const options = { model: model.id, acceleration: 'auto', idle: 'never', preview: false }
  await engine.begin('first', options)
  await engine.send('first', 'finish')
  assert.equal(engine.worker.live, true)
  await engine.begin('second', options)
  engine.configure({ idle: 'immediately' })
  assert.equal(engine.worker.live, true)
  await engine.send('second', 'finish')
  assert.equal(engine.worker, undefined)
  await engine.begin('third', { ...options, idle: 'immediately' })
  assert.deepEqual(loads, ['auto', 'cpu', 'cpu'])
  await engine.send('third', 'finish')
})

test('native recording uses a verified VAD when present and never downloads while recording', async () => {
  const vadId = 'handy-computer/silero-vad-v6.2-gguf'
  let vadInstalled = false
  const store = {
    get: id => id === model.id ? model : { id },
    resolve: async id => id === vadId ? (vadInstalled ? '/verified/vad.gguf' : undefined) : '/verified/' + id,
    install: async () => assert.fail('recording must not download a model'),
  }
  const engine = new SpeechEngine(store, () => ({
    live: true, close() {},
    async call(command, args) {
      if (command === 'load') return { backend: 'CPU' }
      if (command === 'begin') return { streaming: true, filtering: Boolean(args.vadPath) }
      return { text: '' }
    },
  }))
  const options = { model: model.id, acceleration: 'cpu', idle: 'immediately', filterSilence: true, preview: false }
  assert.equal((await engine.begin('first', options)).filtering, false)
  await engine.send('first', 'finish')
  vadInstalled = true
  assert.equal((await engine.begin('second', options)).filtering, true)
  await engine.send('second', 'finish')
})

test('fixed-language models resolve automatic language selection before native inference', async () => {
  const calls = []
  const fixed = { ...model, languages: ['en', 'zh'], supportsLanguageDetection: false }
  const store = { get: () => fixed, resolve: async id => '/verified/' + id }
  const engine = new SpeechEngine(store, () => ({
    live: true, close() {},
    async call(command, args) {
      calls.push([command, args])
      if (command === 'load') return { backend: 'CPU' }
      return command === 'begin' ? { streaming: false } : { text: '' }
    },
  }))
  await engine.begin('fixed', { model: fixed.id, language: 'auto', acceleration: 'cpu', idle: 'immediately', preview: false })
  assert.equal(calls.find(([command]) => command === 'begin')[1].language, 'en')
  engine.close()
})

test('Silero frame gate omits silence but preserves short speech and bounded batch chunks', () => {
  const silence = createSpeechAudio({ frameSamples: 512, filterSilence: true, nativeStreaming: false, longForm: false, maxAudioMs: 8000 })
  silence.append(new Float32Array(1536))
  silence.score(0, [0, 0, 0])
  assert.deepEqual(silence.take(true), [])
  const short = createSpeechAudio({ frameSamples: 512, filterSilence: true, nativeStreaming: true, longForm: false, maxAudioMs: 8000 })
  short.append(new Float32Array(1536).fill(0.5))
  short.score(0, [0, 0, 0.9])
  assert.deepEqual(short.take(true).map(chunk => chunk.length), [1536])
  const bounded = createSpeechAudio({ frameSamples: 512, filterSilence: false, nativeStreaming: false, longForm: false, maxAudioMs: 8000 })
  bounded.append(new Float32Array(160000))
  bounded.score(0, new Array(Math.ceil(160000 / 512)).fill(1))
  const chunks = bounded.take(true)
  assert.ok(chunks.length > 1 && chunks.every(chunk => chunk.length <= 64000))
  assert.equal(chunks.reduce((sum, chunk) => sum + chunk.length, 0), 160000)
})

test('desktop ships the same version of transcribe.cpp as the catalog and unpacks worker dependencies', () => {
  const pkg = require('./package.json')
  const build = require('./electron-builder.config.cjs')
  assert.equal(pkg.dependencies['transcribe-cpp'], catalog.engineVersion)
  for (const artifact of ['speech-worker.cjs', 'speech-audio.cjs', 'node_modules/transcribe-cpp/**', 'node_modules/@transcribe-cpp/**', 'node_modules/koffi/**']) {
    assert.ok(build.asarUnpack.includes(artifact))
  }
  assert.ok(build.files.includes('speech-catalog.json'))
})

test('a download rejects a concurrent external link and completes its own install', async t => {
  const root = await fixture(t)
  const { promise: response, resolve: download } = Promise.withResolvers()
  const store = new SpeechModelStore(root, { models: [model], fetchModel: () => response })
  const external = join(root, model.filename)
  await writeFile(external, sample)
  const installing = store.install(model.id)
  try {
    await assert.rejects(store.install(model.id, external), /voiceNativeBusy/)
    assert.equal(store.install(model.id), installing)
  } finally {
    download(new Response(sample))
    await installing
  }
  assert.equal((await store.listing())[0].linked, false)
  await store.install(model.id, external)
  assert.equal(await store.resolve(model.id), external)
})

test('directory links skip unavailable directories and dangling links and accept a linked model file', async t => {
  const root = await fixture(t)
  const directory = join(root, 'scan')
  const unreadable = join(directory, 'a-unreadable')
  const nested = join(directory, 'b-model')
  const external = join(root, 'actual.gguf')
  const linkedModel = join(nested, model.filename)
  await mkdir(unreadable, { recursive: true })
  await mkdir(nested, { recursive: true })
  await writeFile(external, sample)
  await symlink(join(root, 'missing.gguf'), join(directory, model.filename), 'file')
  await symlink(external, linkedModel, 'file')
  const fs = require('node:fs/promises')
  const visited = []
  const { SpeechModelStore: TestStore } = loadSpeechModule('speech-models.cjs', {
    'node:fs/promises': { ...fs, readdir: async (path, options) => {
      visited.push(path)
      if (path === unreadable) throw Object.assign(new Error('permission denied'), { code: 'EACCES' })
      return fs.readdir(path, options)
    } },
  })
  const store = new TestStore(join(root, 'managed'), { models: [model] })
  await store.install(model.id, directory)
  assert.deepEqual(visited, [directory, unreadable, nested])
  assert.equal(await store.resolve(model.id), linkedModel)
  await assert.rejects(store.install(model.id, unreadable), { code: 'EACCES' })
})

test('releasing the Silero model shuts down the worker holding its VAD and waits for exit', async () => {
  const { promise: closed, resolve: closeWorker } = Promise.withResolvers()
  const worker = {
    live: true, closed, close() { this.live = false },
    async call(command, args) {
      if (command === 'load') return { backend: 'CPU' }
      if (command === 'begin') return { filtering: args.vadPath === '/models/vad.gguf' }
      return { text: 'completed' }
    },
  }
  const engine = new SpeechEngine({ get: () => model, resolve: async id => id === silero.id ? '/models/vad.gguf' : '/models/test.gguf' }, () => worker)
  assert.equal((await engine.begin('first', { model: model.id, acceleration: 'cpu', idle: 'never', filterSilence: true })).filtering, true)
  await engine.send('first', 'finish')
  assert.equal(worker.live, true)
  let exited = false
  const released = engine.releaseModel(silero.id).then(() => { exited = true })
  assert.equal(worker.live, false)
  assert.equal(engine.worker, undefined)
  await Promise.resolve()
  assert.equal(exited, false)
  closeWorker()
  await released
  assert.equal(exited, true)
})

test('speech-link locks an installed model until its worker exits and the replacement is verified', async t => {
  const root = await fixture(t)
  const prior = join(root, 'old.gguf')
  const replacement = join(root, 'new.gguf')
  await Promise.all([writeFile(prior, sample), writeFile(replacement, sample)])
  const store = new SpeechModelStore(join(root, 'managed'), { models: [model] })
  await store.install(model.id, prior)
  const install = t.mock.method(store, 'install')
  const { promise: selected, resolve: select } = Promise.withResolvers()
  const { promise: exiting, resolve: signalExit } = Promise.withResolvers()
  const { promise: closed, resolve: closeWorker } = Promise.withResolvers()
  const makeWorker = () => ({
    live: true, closed,
    close() { this.live = false; signalExit() },
    async call(command) { return command === 'load' ? { backend: 'CPU' } : {} },
  })
  const handlers = new Map()
  const { registerSpeech } = loadSpeechModule('speech.cjs', {
    './speech-models.cjs': { SpeechModelStore: function () { return store }, catalog, silero },
    './speech-engine.cjs': { SpeechEngine: class extends SpeechEngine {
      constructor(store) { super(store, makeWorker) }
    }, idleTimes: require('./speech-engine.cjs').idleTimes },
  })
  const speech = registerSpeech({
    app: { getPath: () => root }, currentWindow: () => undefined, verifySender: () => {},
    ipcMain: { handle: (name, handler) => handlers.set(name, handler) },
    dialog: { showOpenDialog: () => selected },
  })
  t.after(async () => { closeWorker(); await speech.close() })
  const invoke = (name, ...args) => handlers.get('desktop:speech-' + name)({}, ...args)
  const id = 'a'.repeat(36)
  const options = { model: model.id, language: 'auto', acceleration: 'cpu', idle: 'never', prompt: '', vocabulary: [] }
  assert.equal((await invoke('begin', id, options)).backend, 'CPU')
  await invoke('finish', id)
  const linking = invoke('link', model.id, false)
  assert.equal((await invoke('link', model.id, false)).error, 'voiceNativeBusy')
  assert.equal((await invoke('delete', model.id)).error, 'voiceNativeBusy')
  assert.equal((await invoke('download', model.id)).error, 'voiceNativeBusy')
  assert.equal((await invoke('begin', id, options)).error, 'voiceNativeBusy')
  select({ canceled: false, filePaths: [replacement] })
  await exiting
  assert.equal(install.mock.callCount(), 0)
  assert.equal(await store.resolve(model.id), prior)
  assert.equal((await invoke('begin', id, options)).error, 'voiceNativeBusy')
  closeWorker()
  assert.equal((await linking).error, undefined)
  assert.equal(await store.resolve(model.id), replacement)
  assert.equal((await invoke('begin', id, options)).backend, 'CPU')
})

test('auto retries begin on CPU after a GPU loads successfully but cannot start recording', async () => {
  const calls = []
  const workers = []
  const engine = new SpeechEngine({ get: () => model, resolve: async () => '/models/test.gguf' }, () => {
    const worker = {
      live: true,
      close() { this.live = false },
      async call(command, args) {
        if (command === 'load') this.acceleration = args.acceleration
        calls.push([command, this.acceleration])
        if (command === 'load') return { backend: this.acceleration === 'auto' ? 'GPU' : 'CPU' }
        if (command === 'begin' && this.acceleration === 'auto') throw new Error('GPU session failed')
        if (command === 'begin') return { streaming: true }
        return { text: 'CPU transcript' }
      },
    }
    workers.push(worker)
    return worker
  })
  const options = { model: model.id, acceleration: 'auto', idle: 'immediately', language: 'auto' }
  assert.deepEqual(await engine.begin('first', options), { backend: 'CPU', streaming: true })
  assert.equal(workers[0].live, false)
  assert.deepEqual(await engine.send('first', 'finish'), { text: 'CPU transcript' })
  assert.equal((await engine.begin('next', options)).backend, 'CPU')
  assert.deepEqual(calls, [['load', 'auto'], ['begin', 'auto'], ['load', 'cpu'], ['begin', 'cpu'], ['finish', 'cpu'], ['load', 'cpu'], ['begin', 'cpu']])
  await engine.close()
})

test('the worker splits and retries audio when native transcription reports OutputRepetition', async () => {
  const { OutputRepetition, OutputTruncated, InputTooLong } = await import('transcribe-cpp')
  let handle
  let reply
  const sizes = []
  const bindings = { OutputTruncated, InputTooLong, TranscribeModel: {
    async load() {
      return {
        backend: 'CPU', capabilities: {}, supports: feature => feature === 'long_form',
        async transcribe(pcm) {
          sizes.push(pcm.length)
          if (pcm.length === 8192) throw new OutputRepetition('repeated output', -1)
          return { text: pcm[0] === 0.5 ? 'first half' : 'second half' }
        },
      }
    },
  } }
  loadSpeechModule('speech-worker.cjs', {
    'node:module': { findPackageJSON: () => join(__dirname, 'fixture', 'package.json') },
    [join(__dirname, 'fixture', 'dist', 'index.js')]: bindings,
  }, { process: {
    versions: {}, on: (event, listener) => { if (event === 'message') handle = listener },
    send: message => { reply = message },
  } })
  const send = async (command, params) => {
    await handle({ command, ...params })
    assert.equal(reply.ok, true, reply.diagnostic)
    return reply.result
  }
  await send('load', { acceleration: 'cpu', path: 'test.gguf' })
  await send('begin', { language: 'auto' })
  const pcm = new Float32Array(8192).fill(0.5, 0, 4096)
  await send('feed', { pcm })
  assert.equal((await send('finish')).text, 'first half second half')
  assert.deepEqual(sizes, [8192, 4096, 4096])
})
