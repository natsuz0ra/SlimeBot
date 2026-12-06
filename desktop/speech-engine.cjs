const { fork } = require('node:child_process')
const { join } = require('node:path')
const { silero } = require('./speech-models.cjs')

const idleTimes = { immediately: 0, '2min': 120000, '5min': 300000, '10min': 600000, '15min': 900000, '1h': 3600000, never: Infinity }

function validatedIdle(value) {
  return Object.hasOwn(idleTimes, value) ? value : '5min'
}

function speechLanguage(model, language) {
  if (language !== 'auto' || model.supportsLanguageDetection) return language
  return model.languages?.[0] ?? 'en'
}

function startWorker() {
  const directory = __dirname.replace(/\.asar$/, '.asar.unpacked')
  const child = fork(join(directory, 'speech-worker.cjs'), [], {
    serialization: 'advanced',
    stdio: ['ignore', 'ignore', 'pipe', 'ipc'],
    env: { ...process.env, ELECTRON_RUN_AS_NODE: '1' },
    windowsHide: true,
  })
  let active
  let live = true
  let diagnostics = ''
  const appendDiagnostics = value => { diagnostics = (diagnostics + String(value ?? '')).slice(-2000) }
  child.stderr.on('data', appendDiagnostics)
  const closed = new Promise(resolve => {
    child.once('exit', resolve)
    child.once('error', resolve)
  })
  function close() {
    live = false
    child.kill('SIGKILL')
    active?.reject(new Error('voiceNativeInterrupted'))
  }
  child.on('error', close)
  child.on('exit', close)
  child.on('message', reply => {
    if (reply.ok) active?.resolve(reply.result)
    else {
      appendDiagnostics(reply.diagnostic)
      active?.reject(Object.assign(new Error('voiceNativeInferenceFailed'), { diagnostic: reply.diagnostic }))
    }
  })
  return {
    close,
    closed,
    diagnostics: () => diagnostics,
    get live() { return live },
    async call(command, params = {}, timeout = 60000) {
      if (!live || active) throw new Error('voiceNativeInterrupted')
      let deadline
      try {
        return await new Promise((resolve, reject) => {
          active = { resolve, reject }
          deadline = setTimeout(close, timeout)
          child.send({ command, ...params }, error => {
            if (error) close()
          })
        })
      } finally {
        clearTimeout(deadline)
        active = undefined
      }
    },
  }
}

class SpeechEngine {
  constructor(store, workerFactory = startWorker) {
    this.store = store
    this.workerFactory = workerFactory
    this.cpuOnly = new Set()
    this.deviceWorkers = new Set()
    this.closingWorkers = new Set()
    this.idle = idleTimes['5min']
  }

  configure(options) {
    this.idle = idleTimes[validatedIdle(options?.idle)]
    this.scheduleIdle()
  }

  scheduleIdle() {
    clearTimeout(this.idleTimer)
    if (this.run || !this.worker) return
    if (this.idle === 0) this.unload()
    else if (Number.isFinite(this.idle)) {
      this.idleTimer = setTimeout(() => this.unload(), this.idle)
      this.idleTimer.unref()
    }
  }

  async devices() {
    const worker = this.workerFactory()
    this.deviceWorkers.add(worker)
    try { return await worker.call('devices', {}, 10000) }
    catch { return [] }
    finally {
      this.deviceWorkers.delete(worker)
      this.stopWorker(worker)
    }
  }

  diagnostics() {
    return this.worker?.diagnostics?.() ?? this.lastDiagnostics ?? ''
  }

  stopWorker(worker) {
    if (!worker) return
    worker.close()
    if (worker.closed && !this.closingWorkers.has(worker.closed)) {
      this.closingWorkers.add(worker.closed)
      void worker.closed.then(() => this.closingWorkers.delete(worker.closed))
    }
  }

  unload() {
    clearTimeout(this.idleTimer)
    this.lastDiagnostics = this.worker?.diagnostics?.() || this.lastDiagnostics
    this.stopWorker(this.worker)
    this.worker = undefined
    this.loaded = undefined
    this.loadedModel = undefined
  }

  async releaseModel(id) {
    if (this.run?.options.model === id || this.loadedModel === id || (id === silero.id && this.worker)) {
      this.run = undefined
      this.unload()
    }
    await Promise.all(this.closingWorkers)
  }

  cancel(id) {
    if (this.run?.id !== id) return
    this.run = undefined
    this.unload()
  }

  close() {
    this.run = undefined
    this.unload()
    for (const worker of this.deviceWorkers) this.stopWorker(worker)
    this.deviceWorkers.clear()
    return Promise.all(this.closingWorkers)
  }

  async loadWorker(run, acceleration) {
    this.unload()
    const worker = this.worker = this.workerFactory()
    const { backend } = await worker.call('load', { path: run.path, acceleration })
    if (this.run !== run) throw new Error('voiceNativeInterrupted')
    this.backend = backend
    this.loaded = [run.path, acceleration]
    this.loadedModel = run.options.model
    return worker
  }

  async fallbackWorker(run) {
    this.cpuOnly.add(run.path)
    return this.loadWorker(run, 'cpu')
  }

  async begin(id, options) {
    if (this.run) throw new Error('voiceNativeBusy')
    const run = { id, options, samples: 0, operating: true, frames: [] }
    this.run = run
    this.idle = idleTimes[validatedIdle(options.idle)]
    clearTimeout(this.idleTimer)
    try {
      const model = this.store.get(options.model)
      const path = model && await this.store.resolve(model.id)
      if (this.run !== run) throw new Error('voiceNativeInterrupted')
      if (!path || !model || model.id === silero.id) throw new Error('voiceNativeModelMissing')
      run.path = path
      const acceleration = options.acceleration === 'auto' && this.cpuOnly.has(path) ? 'cpu' : options.acceleration
      if (!this.worker?.live || this.loaded?.[0] !== path || this.loaded?.[1] !== acceleration) {
        try {
          await this.loadWorker(run, acceleration)
        } catch (error) {
          if (this.run !== run || acceleration !== 'auto') throw error
          await this.fallbackWorker(run)
        }
      }
      const vadPath = options.filterSilence || !model.supportsStreaming
        ? await this.store.resolve(silero.id)
        : undefined
      if (this.run !== run) throw new Error('voiceNativeInterrupted')
      run.parameters = { ...options, language: speechLanguage(model, options.language), vadPath }
      let result
      try {
        result = await this.worker.call('begin', run.parameters)
      } catch (error) {
        if (this.run !== run || options.acceleration !== 'auto' || /^cpu/i.test(this.backend)) throw error
        const worker = await this.fallbackWorker(run)
        result = await worker.call('begin', run.parameters)
      }
      if (this.run !== run) throw new Error('voiceNativeInterrupted')
      return { ...result, backend: this.backend }
    } catch (error) {
      this.cancel(id)
      throw error
    } finally {
      run.operating = false
    }
  }

  async send(id, command, pcm) {
    const run = this.run
    if (!run || run.id !== id || !this.worker?.live) throw new Error('voiceNativeInterrupted')
    if (run.operating) throw new Error('voiceNativeBusy')
    if (command === 'feed') {
      if (!(pcm instanceof Float32Array) || pcm.length < 1 || pcm.length > 16000 ||
          run.samples + pcm.length > 16000 * 300 || pcm.some(sample => !Number.isFinite(sample) || Math.abs(sample) > 1.01)) {
        this.cancel(id)
        throw new Error('voiceNativeAudioInvalid')
      }
      run.samples += pcm.length
      if (run.options.acceleration === 'auto' && !/^cpu/i.test(this.backend)) run.frames.push(pcm)
    }
    run.operating = true
    try {
      let reply
      try {
        reply = await this.worker.call(command, { pcm })
      } catch (error) {
        if (this.run !== run || run.options.acceleration !== 'auto' || /^cpu/i.test(this.backend)) throw error
        const worker = await this.fallbackWorker(run)
        await worker.call('begin', run.parameters)
        for (const frame of run.frames) {
          reply = await worker.call('feed', { pcm: frame })
        }
        run.frames.length = 0
        if (command === 'finish') reply = await worker.call(command)
      }
      if (this.run !== run) throw new Error('voiceNativeInterrupted')
      if (command === 'finish') {
        this.run = undefined
        this.scheduleIdle()
      }
      return reply
    } catch (error) {
      this.cancel(id)
      throw error
    } finally {
      run.operating = false
    }
  }
}

module.exports = { SpeechEngine, idleTimes }
