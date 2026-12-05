const { join, resolve } = require('node:path')
const { SpeechModelStore, catalog, silero } = require('./speech-models.cjs')
const { SpeechEngine, idleTimes } = require('./speech-engine.cjs')

const errors = new Set([
  'voiceNativeBusy', 'voiceNativeInterrupted', 'voiceNativeModelMissing',
  'voiceNativeInferenceFailed', 'voiceNativeAudioInvalid',
])

function speechOptions(options) {
  const validString = (value, max) => typeof value === 'string' && value.length <= max
  if (!options || !validString(options.model, 128) || !validString(options.language, 16) ||
      !validString(options.acceleration, 256) || !Object.hasOwn(idleTimes, options.idle) ||
      !['auto', 'cpu'].includes(options.acceleration) && !options.acceleration.startsWith('gpu:') ||
      !validString(options.prompt, 2000) || !Array.isArray(options.vocabulary) || options.vocabulary.length > 128 ||
      options.vocabulary.some(value => !validString(value, 128))) return undefined
  return {
    model: options.model, language: options.language, acceleration: options.acceleration,
    idle: options.idle, prompt: options.prompt, vocabulary: options.vocabulary,
    preview: options.preview === true, translate: options.translate === true, filterSilence: options.filterSilence === true,
  }
}

function registerSpeech({ app, dialog, ipcMain, verifySender, currentWindow }) {
  const home = app.getPath('home')
  const configured = process.env.SLIMEBOT_HOME?.trim()
  const data = configured ? resolve(home, configured.replace(/^~(?:[/\\]|$)/, home + '/')) : join(home, '.slimebot')
  const store = new SpeechModelStore(join(data, 'speech', 'models'), { onChange(id) {
    const window = currentWindow()
    if (window && !window.isDestroyed() && !window.webContents.isDestroyed()) {
      window.webContents.send('desktop:speech-model-changed', id)
    }
  } })
  const engine = new SpeechEngine(store)
  const deleting = new Set()
  let state = 'idle'
  function publishState(next) {
    if (state === next) return
    state = next
    const window = currentWindow()
    if (window && !window.isDestroyed() && !window.webContents.isDestroyed()) {
      window.webContents.send('desktop:speech-state', next)
    }
  }
  const invoke = (channel, handler) => ipcMain.handle('desktop:speech-' + channel, async (event, ...args) => {
    verifySender(event)
    try {
      return await handler(...args)
    } catch (error) {
      return { error: errors.has(error?.message) ? error.message : 'voiceNativeOperationFailed' }
    }
  })
  function modelId(id) {
    if (typeof id !== 'string' || !store.get(id)) throw new Error('voiceNativeModelMissing')
    return id
  }
  function runId(id) {
    if (typeof id !== 'string' || !/^[a-f\d-]{36}$/i.test(id)) throw new Error('voiceNativeOperationFailed')
    return id
  }

  invoke('catalog', async () => {
    const [models, [silenceModel]] = await Promise.all([store.listing(), store.listing([silero])])
    return { models, silenceModel, engineVersion: catalog.engineVersion }
  })
  invoke('devices', async () => ({ devices: await engine.devices() }))
  invoke('diagnostics', () => ({ diagnostics: engine.diagnostics() }))
  invoke('configure', options => {
    if (!options || !Object.hasOwn(idleTimes, options.idle)) throw new Error('voiceNativeOperationFailed')
    engine.configure({ idle: options.idle })
    return {}
  })
  invoke('download', id => {
    modelId(id)
    if (deleting.has(id)) throw new Error('voiceNativeBusy')
    void store.install(id).then(() => id === silero.id ? undefined : store.install(silero.id)).catch(() => {})
    return {}
  })
  invoke('cancel-download', id => { store.cancel(modelId(id)); return {} })
  invoke('link', async (id, directory) => {
    modelId(id)
    if (deleting.has(id)) throw new Error('voiceNativeBusy')
    const result = await dialog.showOpenDialog(currentWindow(), {
      properties: [directory === true ? 'openDirectory' : 'openFile'],
      filters: directory === true ? undefined : [{ name: 'GGUF', extensions: ['gguf'] }],
    })
    if (!result.canceled && !deleting.has(id)) await store.install(id, result.filePaths[0])
    return {}
  })
  invoke('delete', async id => {
    modelId(id)
    if (deleting.has(id)) throw new Error('voiceNativeBusy')
    deleting.add(id)
    try {
      await engine.releaseModel(id)
      if (!engine.run) publishState('idle')
      await store.delete(id)
    } finally {
      deleting.delete(id)
    }
    return {}
  })
  invoke('begin', async (id, input) => {
    const options = speechOptions(input)
    if (!options) throw new Error('voiceNativeOperationFailed')
    if (deleting.has(options.model)) throw new Error('voiceNativeBusy')
    const result = await engine.begin(runId(id), options)
    publishState('recording')
    return result
  })
  invoke('feed', async (id, pcm) => {
    try {
      return await engine.send(runId(id), 'feed', pcm)
    } catch (error) {
      if (!engine.run) publishState('idle')
      throw error
    }
  })
  invoke('finish', async id => {
    const run = runId(id)
    if (engine.run?.id !== run) throw new Error('voiceNativeInterrupted')
    publishState('transcribing')
    try {
      return await engine.send(run, 'finish')
    } finally {
      if (!engine.run) publishState('idle')
    }
  })
  invoke('cancel', id => {
    engine.cancel(runId(id))
    if (!engine.run) publishState('idle')
    return {}
  })
  return {
    cancel: () => { engine.close(); publishState('idle') },
    close() { engine.close(); store.close(); publishState('idle') },
  }
}

module.exports = { registerSpeech }
