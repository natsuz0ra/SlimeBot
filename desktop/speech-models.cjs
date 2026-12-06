const { createHash } = require('node:crypto')
const { createReadStream, createWriteStream } = require('node:fs')
const { mkdir, readdir, readFile, realpath, rename, stat, unlink, writeFile } = require('node:fs/promises')
const { join } = require('node:path')
const { Readable, Transform } = require('node:stream')
const { pipeline } = require('node:stream/promises')
const catalog = require('./speech-catalog.json')

const silero = Object.freeze({
  id: 'handy-computer/silero-vad-v6.2-gguf',
  revision: '97bbd75179f535e4708bccdf61e9278b8b60dfc7',
  filename: 'silero-vad-v6.2-F32.gguf',
  size: 1241056,
  sha256: '0d871a800c420fdd5d1b17a3aea4296d1c39608f0ff4a9295eb76457eb1c88e6',
})

async function remove(path) {
  try { await unlink(path) } catch (error) {
    if (error.code !== 'ENOENT') throw error
  }
}

const unavailableEntry = error => ['EACCES', 'EPERM', 'ENOENT', 'ELOOP'].includes(error.code)

async function findModelFile(directory, filename, depth = 0, budget = { entries: 10000 }) {
  if (depth > 16 || budget.entries <= 0) return
  let entries
  try {
    entries = await readdir(directory, { withFileTypes: true })
  } catch (error) {
    if (depth > 0 && unavailableEntry(error)) return
    throw error
  }
  entries.sort((a, b) => a.name.localeCompare(b.name))
  budget.entries -= entries.length
  const direct = entries.find(entry => entry.name === filename && (entry.isFile() || entry.isSymbolicLink()))
  if (direct?.isFile()) return join(directory, direct.name)
  if (direct?.isSymbolicLink()) {
    const path = join(directory, direct.name)
    try {
      if ((await stat(path)).isFile()) return path
    } catch (error) {
      if (!unavailableEntry(error)) throw error
    }
  }
  for (const entry of entries) {
    if (!entry.isDirectory() || entry.isSymbolicLink()) continue
    const found = await findModelFile(join(directory, entry.name), filename, depth + 1, budget)
    if (found) return found
    if (budget.entries <= 0) return
  }
}

class SpeechModelStore {
  constructor(directory, { models = catalog.models, fetchModel = fetch, onChange = () => {} } = {}) {
    this.directory = directory
    this.models = models
    this.fetchModel = fetchModel
    this.onChange = onChange
    this.jobs = new Map()
    this.failures = new Map()
    this.verified = new Map()
  }

  files(model) {
    if (!/^[-\w]+\/[-.\w]+$/.test(model.id) || !/^[a-f\d]{40}$/.test(model.revision) ||
        !/^[-.\w]+\.gguf$/.test(model.filename) || !/^[a-f\d]{64}$/.test(model.sha256)) {
      throw new Error('Invalid speech model manifest.')
    }
    const base = join(this.directory, model.revision + '-' + model.filename)
    return { model: base, partial: base + '.part', manifest: base + '.json', draft: base + '.json.part' }
  }

  get(id) {
    return id === silero.id ? silero : this.models.find(model => model.id === id)
  }

  async installed(model) {
    const files = this.files(model)
    try {
      const record = JSON.parse(await readFile(files.manifest, 'utf8'))
      if (record.revision !== model.revision || record.sha256 !== model.sha256) return
      const path = record.link || files.model
      const info = await stat(path)
      if (info.isFile() && info.size === model.size && info.mtimeMs === record.mtimeMs) return { path, linked: Boolean(record.link), info }
    } catch {
      return undefined
    }
  }

  async listing(models = this.models) {
    return Promise.all(models.map(async model => {
      const job = this.jobs.get(model.id)
      const installed = await this.installed(model)
      return {
        ...model,
        state: job?.state ?? (installed ? 'installed' : this.failures.has(model.id) ? 'failed' : 'missing'),
        received: job?.received ?? (installed ? model.size : 0),
        linked: installed?.linked ?? false,
        sourcePath: installed?.path,
      }
    }))
  }

  async verify(model, path, signal) {
    const hash = createHash('sha256')
    let received = 0
    for await (const chunk of createReadStream(path, { signal })) {
      received += chunk.length
      if (received > model.size) throw new Error('Speech model size mismatch.')
      hash.update(chunk)
    }
    if (received !== model.size || hash.digest('hex') !== model.sha256) throw new Error('Speech model checksum mismatch.')
  }

  async resolve(id) {
    const model = this.get(id)
    const installation = model && await this.installed(model)
    if (!installation) return
    const { path, info } = installation
    const fingerprint = [path, info.mtimeMs, info.ctimeMs, info.size].join('\0')
    if (this.verified.get(id) !== fingerprint) {
      try {
        await this.verify(model, path)
      } catch {
        this.failures.set(id, true)
        await remove(this.files(model).manifest)
        this.onChange(id)
        return
      }
      this.verified.set(id, fingerprint)
    }
    return path
  }

  install(id, external) {
    const model = this.get(id)
    if (!model) throw new Error('Unknown speech model.')
    const existing = this.jobs.get(id)
    if (existing) {
      if (external) return Promise.reject(new Error('voiceNativeBusy'))
      return existing.promise
    }
    const job = { controller: new AbortController(), state: external ? 'verifying' : 'downloading', received: 0, lastEvent: 0 }
    this.jobs.set(id, job)
    this.failures.delete(id)
    this.onChange(id)
    job.promise = this.installModel(model, job, external).catch(error => {
      if (!job.controller.signal.aborted) this.failures.set(id, true)
      throw error
    }).finally(() => {
      this.jobs.delete(id)
      this.onChange(id)
    })
    return job.promise
  }

  async installModel(model, job, external) {
    const { signal } = job.controller
    const files = this.files(model)
    await mkdir(this.directory, { recursive: true })
    if (!external && await this.installed(model)) return
    let completed = false
    try {
      let source
      if (external) {
        const file = await realpath(external)
        source = (await stat(file)).isDirectory() ? await findModelFile(file, model.filename) : file
        if (!source) throw new Error('Speech model file not found.')
      } else {
        let offset = 0
        try {
          const partial = await stat(files.partial)
          if (partial.isFile() && partial.size <= model.size) offset = partial.size
          else await remove(files.partial)
        } catch (error) {
          if (error.code !== 'ENOENT') throw error
        }
        job.received = offset
        if (offset < model.size) {
          const endpoint = 'https://huggingface.co/' + model.id + '/resolve/' + model.revision + '/' + model.filename
          const response = await this.fetchModel(endpoint, {
            signal: AbortSignal.any([signal, AbortSignal.timeout(30 * 60 * 1000)]),
            headers: offset ? { Range: `bytes=${offset}-` } : undefined,
          })
          if (!response.ok || !response.body) {
            await response.body?.cancel().catch(() => {})
            throw new Error('Speech model download failed.')
          }
          let append = false
          if (offset && response.status === 206) {
            const match = /^bytes (\d+)-(\d+)\/(\d+)$/.exec(response.headers.get('Content-Range') ?? '')
            if (!match || Number(match[1]) !== offset || Number(match[2]) !== model.size - 1 || Number(match[3]) !== model.size) {
              await response.body.cancel().catch(() => {})
              throw new Error('Speech model download returned an invalid range.')
            }
            append = true
          } else if (offset && response.status === 200) {
            offset = job.received = 0
          } else if (response.status !== 200) {
            await response.body.cancel().catch(() => {})
            throw new Error('Speech model download returned an invalid range.')
          }
          const meter = new Transform({
            transform: (chunk, _encoding, callback) => {
              job.received += chunk.length
              if (job.received > model.size) return callback(new Error('Speech model size mismatch.'))
              if (Date.now() - job.lastEvent >= 200) {
                job.lastEvent = Date.now()
                this.onChange(model.id)
              }
              callback(null, chunk)
            },
          })
          await pipeline(Readable.fromWeb(response.body), meter, createWriteStream(files.partial, { flags: append ? 'a' : 'w' }), { signal })
        }
        source = files.partial
      }
      job.state = 'verifying'
      this.onChange(model.id)
      const before = await stat(source)
      if (!before.isFile() || before.size !== model.size) throw new Error('Speech model size mismatch.')
      await this.verify(model, source, signal)
      const after = await stat(source)
      if (before.mtimeMs !== after.mtimeMs || before.ctimeMs !== after.ctimeMs || before.size !== after.size) {
        throw new Error('Speech model changed during verification.')
      }
      signal.throwIfAborted()
      const record = { revision: model.revision, sha256: model.sha256, mtimeMs: after.mtimeMs, link: external ? source : undefined }
      await writeFile(files.draft, JSON.stringify(record), { mode: 0o600, signal })
      signal.throwIfAborted()
      if (!external) await rename(files.partial, files.model)
      await rename(files.draft, files.manifest)
      if (external && source !== files.model) await remove(files.model)
      this.verified.delete(model.id)
      completed = true
    } finally {
      await remove(files.draft)
      try {
        const partial = await stat(files.partial)
        if (completed || partial.size >= model.size) await remove(files.partial)
      } catch (error) {
        if (error.code !== 'ENOENT') throw error
      }
    }
  }

  cancel(id) {
    this.jobs.get(id)?.controller.abort()
  }

  async delete(id) {
    const model = this.get(id)
    if (!model) throw new Error('Unknown speech model.')
    const job = this.jobs.get(id)
    if (job) {
      job.controller.abort()
      await job.promise.catch(() => {})
    }
    const files = this.files(model)
    await remove(files.manifest)
    await Promise.all([remove(files.model), remove(files.partial), remove(files.draft)])
    this.failures.delete(id)
    this.verified.delete(id)
    this.onChange(id)
  }

  close() {
    const jobs = [...this.jobs.values()]
    for (const job of jobs) job.controller.abort()
    return Promise.allSettled(jobs.map(job => job.promise))
  }
}

module.exports = { SpeechModelStore, catalog, silero }
