const { findPackageJSON } = require('node:module')
const { dirname, join } = require('node:path')
const { pathToFileURL } = require('node:url')
const { createSpeechAudio } = require('./speech-audio.cjs')

let model, vadModel, vadPath, run
let speech

function loadBindings() {
  if (speech) return speech
  const manifest = findPackageJSON('transcribe-cpp', pathToFileURL(__filename))
  if (!manifest) throw new Error('Native speech package unavailable.')
  speech = require(join(dirname(manifest), 'dist', 'index.js'))
  // The native loader needs a physical path in an Electron package.
  if (process.versions.electron) {
    const directory = speech.artifactDir()
    const unpacked = directory.replace(/\.asar([\\/])/g, '.asar.unpacked$1')
    if (unpacked !== directory) {
      const library = process.platform === 'win32' ? 'transcribe.dll' : process.platform === 'darwin' ? 'libtranscribe.dylib' : 'libtranscribe.so'
      process.env.TRANSCRIBE_LIBRARY = join(unpacked, library)
    }
  }
  return speech
}

function devices() {
  return loadBindings().getAvailableBackends().filter(device => device.deviceType === 'gpu' || device.deviceType === 'igpu')
}

function deviceID(device) {
  return JSON.stringify([device.kind, device.deviceId ?? device.name])
}

function languageHint(language) {
  if (language === 'auto') return undefined
  const wanted = language.toLowerCase().replaceAll('_', '-')
  const tags = model.capabilities.languages.map(tag => [tag, tag.toLowerCase().replaceAll('_', '-')])
  return tags.find(([, simplified]) => simplified === wanted)?.[0] ??
    tags.find(([, simplified]) => simplified.split('-')[0] === wanted)?.[0]
}

function makeAudio(filterSilence, nativeStreaming) {
  return createSpeechAudio({
    frameSamples: 512, filterSilence, nativeStreaming,
    longForm: model.supports('long_form'), maxAudioMs: model.capabilities.maxAudioMs,
  })
}

async function startStream() {
  if (run.nativeStreaming) {
    run.session = model.createSession()
    run.stream = await run.session.stream(run.options)
  }
}

async function begin(params) {
  const translate = params.translate && model.capabilities.supportsTranslate
  const nativeStreaming = Boolean(params.preview && !translate && model.capabilities.supportsStreaming)
  const options = {
    language: languageHint(params.language),
    task: translate ? 'translate' : 'transcribe',
    targetLanguage: translate ? 'en' : undefined,
    vocabulary: model.supports('vocabulary') ? params.vocabulary : undefined,
    prompt: model.supports('context_prompt') ? params.prompt : undefined,
  }
  let vad
  if (params.vadPath && (params.filterSilence || (!nativeStreaming && !model.supports('long_form')))) {
    try {
      if (vadPath !== params.vadPath || !vadModel) {
        vadModel?.dispose()
        vadModel = await speech.TranscribeModel.load(params.vadPath, { backend: 'cpu' })
        vadPath = params.vadPath
      }
      if (vadModel.vadInfo.sampleRate === 16000 && vadModel.vadInfo.frameSamples === 512) {
        vad = vadModel.createVadSession({ nThreads: 1 })
      }
    } catch {
      vadModel = undefined
      vadPath = undefined
    }
  }
  run = {
    options, nativeStreaming, vad, scored: 0, chunks: [], heardAudio: false,
    audio: makeAudio(Boolean(vad && params.filterSilence), nativeStreaming),
  }
  await startStream()
  return { streaming: nativeStreaming, filtering: Boolean(vad && params.filterSilence) }
}

async function transcribe(pcm) {
  try {
    const result = await model.transcribe(pcm, run.options)
    if (result.text.trim()) run.chunks.push(result.text.trim())
  } catch (error) {
    if (!(error instanceof speech.OutputTruncated || error instanceof speech.InputTooLong) || pcm.length <= 4000) throw error
    const middle = Math.floor(pcm.length / 2)
    await transcribe(pcm.subarray(0, middle))
    await transcribe(pcm.subarray(middle))
  }
}

async function feed(pcm, final) {
  if (pcm) run.audio.append(pcm)
  if (run.vad) {
    try {
      if (pcm) {
        const result = await run.vad.streamFeed(pcm)
        run.audio.score(result.firstFrame, result.probs)
      }
      if (final) {
        const result = await run.vad.streamFlush()
        run.audio.score(result.firstFrame, result.probs)
      }
    } catch {
      // Replay retained audio when the optional VAD fails.
      const raw = run.audio.audio()
      run.vad.dispose()
      run.session?.dispose()
      run.vad = run.session = run.stream = undefined
      run.chunks = []
      run.heardAudio = false
      run.audio = makeAudio(false, run.nativeStreaming)
      run.audio.append(raw)
      await startStream()
    }
  }
  if (!run.vad) {
    const frames = (final ? Math.ceil : Math.floor)(run.audio.samples() / 512)
    run.audio.score(run.scored, new Array(frames - run.scored).fill(1))
    run.scored = frames
  }
  for (const chunk of run.audio.take(final)) {
    run.heardAudio = true
    if (run.nativeStreaming) await run.stream.feed(chunk)
    else await transcribe(chunk)
  }
  if (final) {
    if (run.nativeStreaming && run.heardAudio) await run.stream.finalize()
    const text = run.nativeStreaming ? (run.heardAudio ? run.stream.text.full : '') : run.chunks.join(' ')
    run.session?.dispose()
    run.vad?.dispose()
    run = undefined
    return { text: text.trim() }
  }
  if (run.nativeStreaming) {
    const { committed, tentative } = run.stream.text
    return { committed, tentative }
  }
  return { committed: run.chunks.join(' '), tentative: '' }
}

process.on('message', async message => {
  try {
    let result
    switch (message.command) {
      case 'devices':
        result = devices().map(device => ({ id: deviceID(device), name: device.description || device.name }))
        break
      case 'load': {
        const engine = loadBindings()
        const selected = message.acceleration.startsWith('gpu:') && devices().find(device => deviceID(device) === message.acceleration.slice(4))
        if (message.acceleration.startsWith('gpu:') && !selected) throw new Error('Speech GPU unavailable.')
        model = await engine.TranscribeModel.load(message.path, selected ? { device: selected } : { backend: message.acceleration })
        result = { backend: model.backend, streaming: model.capabilities.supportsStreaming }
        break
      }
      case 'begin':
        result = await begin(message)
        break
      case 'feed':
        result = await feed(message.pcm, false)
        break
      case 'finish':
        result = await feed(undefined, true)
        break
      default:
        throw new Error('Unknown speech worker command.')
    }
    process.send({ ok: true, result })
  } catch (error) {
    process.send({ ok: false, diagnostic: String(error?.message ?? error).slice(0, 500) })
  }
})

process.on('disconnect', () => process.kill(process.pid, 'SIGKILL'))
