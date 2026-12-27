import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'

import { formatFileMention } from '../../shared/chat-protocol/fileMentions.js'
import { MAX_CHAT_UPLOAD_BYTES } from '../src/utils/chatAttachments'
import {
  classifyDroppedFiles,
  extractDroppedFiles,
  extractPickedFiles,
  formatFileReferenceTooltip,
  insertFileReferences,
} from '../src/utils/droppedFiles'

function makeFile(name: string, size: number, type = 'application/octet-stream'): File {
  const file = new File([new Uint8Array(Math.min(size, 16))], name, { type })
  if (file.size !== size) Object.defineProperty(file, 'size', { value: size })
  return file
}

test('dropped images become attachments by MIME or extension', () => {
  const byMime = makeFile('photo', 100, 'image/jpeg')
  const byExtension = makeFile('diagram.avif', 100, '')
  const result = classifyDroppedFiles([
    { file: byMime, path: '/tmp/photo', isDirectory: false },
    { file: byExtension, path: '/tmp/diagram.avif', isDirectory: false },
  ])

  assert.deepEqual(result.attachments, [byMime, byExtension])
  assert.deepEqual(result.references, [])
})

test('oversized images with a native path become rich references instead of rejected uploads', () => {
  const image = makeFile('large.png', MAX_CHAT_UPLOAD_BYTES + 1, 'image/png')
  const result = classifyDroppedFiles(
    [{ file: image, path: '/workspace/assets/large.png', isDirectory: false }],
    { workspaceDirectory: '/workspace' },
  )

  assert.deepEqual(result.attachments, [])
  assert.deepEqual(result.references, [{
    path: 'assets/large.png',
    fullPath: '/workspace/assets/large.png',
    name: 'large.png',
    size: MAX_CHAT_UPLOAD_BYTES + 1,
    isDirectory: false,
  }])
})

test('PDF and archive drops with native paths become local references with display metadata', () => {
  const pdf = makeFile('report.pdf', 100, 'application/pdf')
  const zip = makeFile('archive.zip', 200, 'application/zip')
  const result = classifyDroppedFiles([
    { file: pdf, path: '/workspace/docs/report.pdf', isDirectory: false },
    { file: zip, path: '/outside/archive.zip', isDirectory: false },
  ], { workspaceDirectory: '/workspace' })

  assert.deepEqual(result.attachments, [])
  assert.deepEqual(result.references, [
    { path: 'docs/report.pdf', fullPath: '/workspace/docs/report.pdf', name: 'report.pdf', size: 100, isDirectory: false },
    { path: '/outside/archive.zip', fullPath: '/outside/archive.zip', name: 'archive.zip', size: 200, isDirectory: false },
  ])
})

test('path-less non-image files retain the browser upload fallback', () => {
  const file = makeFile('notes.txt', 100, 'text/plain')
  const result = classifyDroppedFiles([{ file, path: '', isDirectory: false }])

  assert.deepEqual(result.attachments, [file])
  assert.deepEqual(result.references, [])
})

test('chat file drops use the composer while a reply is streaming', () => {
  const source = readFileSync(new URL('../src/pages/HomePage.vue', import.meta.url), 'utf8')
  const acceptDrop = source.match(/const canAcceptChatDrop = computed[\s\S]*?(?=const isDragOver)/)?.[0]
  const dragOver = source.match(/function onChatDragOver[\s\S]*?(?=function onChatDragLeave)/)?.[0]
  const drop = source.match(/function onChatDrop[\s\S]*?(?=function onWindowDragOver)/)?.[0]
  assert.ok(acceptDrop && dragOver && drop)
  assert.doesNotMatch(acceptDrop + dragOver + drop, /store\.waiting/)
  assert.match(dragOver, /dropEffect = 'copy'/)
  assert.match(drop, /addDroppedFiles\(event\.dataTransfer\)/)
  assert.match(source, /@drop\.capture="onChatDrop"/)
})

test('folders use native references without a size and are ignored without a path', () => {
  const folder = makeFile('assets', 0, '')
  const result = classifyDroppedFiles([
    { file: folder, path: '/workspace/assets', isDirectory: true },
    { file: makeFile('unknown', 0, ''), path: '', isDirectory: true },
  ], { workspaceDirectory: '/workspace' })

  assert.deepEqual(result.attachments, [])
  assert.deepEqual(result.references, [{
    path: 'assets', fullPath: '/workspace/assets', name: 'assets', size: undefined, isDirectory: true,
  }])
})

test('classification de-duplicates native paths case-insensitively on Windows', () => {
  const first = makeFile('first.txt', 10, 'text/plain')
  const duplicate = makeFile('duplicate.txt', 10, 'text/plain')
  const result = classifyDroppedFiles([
    { file: first, path: 'C:\\workspace\\docs\\note.txt', isDirectory: false },
    { file: duplicate, path: 'c:\\WORKSPACE\\docs\\NOTE.txt', isDirectory: false },
  ], { workspaceDirectory: 'C:\\workspace', isWindows: true })

  assert.deepEqual(result.references, [{
    path: 'docs/note.txt', fullPath: 'C:\\workspace\\docs\\note.txt', name: 'first.txt', size: 10, isDirectory: false,
  }])
  assert.deepEqual(result.attachments, [])
})

test('Windows references are workspace-relative and use mention quoting for spaces', () => {
  const file = makeFile('report final.pdf', 100, 'application/pdf')
  const result = classifyDroppedFiles([
    { file, path: 'C:\\work repo\\docs\\report final.pdf', isDirectory: false },
  ], { workspaceDirectory: 'C:\\work repo', isWindows: true })

  assert.deepEqual(result.references, [{
    path: 'docs/report final.pdf',
    fullPath: 'C:\\work repo\\docs\\report final.pdf',
    name: 'report final.pdf',
    size: 100,
    isDirectory: false,
  }])
  assert.equal(formatFileMention(result.references[0]!.path), '@"docs/report final.pdf"')

  const outside = classifyDroppedFiles([
    { file: makeFile('a.zip', 10), path: 'D:\\outside dir\\a.zip', isDirectory: false },
  ], { workspaceDirectory: 'C:\\work repo', isWindows: true })
  assert.deepEqual(outside.references, [{
    path: 'D:\\outside dir\\a.zip', fullPath: 'D:\\outside dir\\a.zip', name: 'a.zip', size: 10, isDirectory: false,
  }])
  assert.equal(formatFileMention(outside.references[0]!.path), '@"D:\\\\outside dir\\\\a.zip"')
})

test('reference insertion accepts rich references and maintains spacing and caret', () => {
  const result = insertFileReferences('review now', 7, 7, [
    { path: 'docs/a.txt', fullPath: '/workspace/docs/a.txt', name: 'a.txt', size: 10, isDirectory: false },
    'outside file.zip',
  ])
  assert.equal(result.value, 'review @docs/a.txt @"outside file.zip" now')
  assert.equal(result.value.slice(result.caret), 'now')

  const replaced = insertFileReferences('keep old tail', 5, 8, ['docs/a.txt'])
  assert.equal(replaced.value, 'keep @docs/a.txt tail')
  assert.equal(replaced.value.slice(replaced.caret), ' tail')
})

test('drop extraction reads native paths and directory metadata synchronously', () => {
  const file = makeFile('folder', 0, '')
  const item = {
    kind: 'file',
    getAsFile: () => file,
    webkitGetAsEntry: () => ({ isDirectory: true }),
  }
  const transfer = {
    items: [item],
    files: { 0: file, length: 1, item: (index: number) => index === 0 ? file : null },
  } as unknown as DataTransfer
  const result = extractDroppedFiles(transfer, candidate => candidate === file ? 'C:\\workspace\\folder' : '')

  assert.deepEqual(result, [{ file, path: 'C:\\workspace\\folder', isDirectory: true }])
})

test('picked files share native path extraction and tolerate bridge failures', () => {
  const first = makeFile('a.txt', 10)
  const second = makeFile('b.txt', 20)
  assert.deepEqual(extractPickedFiles([first, second], file => {
    if (file === second) throw new Error('unavailable')
    return 'C:\\work\\a.txt'
  }), [
    { file: first, path: 'C:\\work\\a.txt', isDirectory: false },
    { file: second, path: '', isDirectory: false },
  ])
})

test('file reference tooltips include name, size and distinct full path', () => {
  assert.equal(formatFileReferenceTooltip({
    name: 'user.cfg', size: 2048, path: 'user.cfg', fullPath: 'G:\\work\\user.cfg', isDirectory: false,
  }), 'user.cfg\n2.0KB\nG:\\work\\user.cfg')
  assert.equal(formatFileReferenceTooltip({
    name: 'user.cfg', size: 20, path: 'user.cfg', fullPath: 'user.cfg', isDirectory: false,
  }), 'user.cfg\n20B')
  assert.equal(formatFileReferenceTooltip({
    name: 'assets', path: 'assets', fullPath: '/workspace/assets', isDirectory: true,
  }), 'assets\n/workspace/assets')
})

test('desktop preload exposes native drop paths through webUtils and hides errors', () => {
  const source = readFileSync(new URL('../../desktop/preload.cjs', import.meta.url), 'utf8')
  assert.match(source, /webUtils\.getPathForFile\(file\)/)

  const file = makeFile('notes.txt', 10, 'text/plain')
  let exposed: { getPathForFile: (candidate: File) => string } | undefined
  const context = {
    process: { platform: 'win32' },
    require: (id: string) => {
      assert.equal(id, 'electron')
      return {
        contextBridge: { exposeInMainWorld: (_name: string, value: typeof exposed) => { exposed = value } },
        ipcRenderer: { invoke: () => Promise.resolve(), on: () => {}, removeListener: () => {} },
        webUtils: {
          getPathForFile: (candidate: File) => {
            if (candidate !== file) throw new Error('unexpected file')
            return 'C:\\tmp\\notes.txt'
          },
        },
      }
    },
  }
  runInNewContext(source, context, { filename: 'preload.cjs' })
  assert.equal(exposed?.getPathForFile(file), 'C:\\tmp\\notes.txt')
  assert.equal(exposed?.getPathForFile(makeFile('other.txt', 10)), '')
})
