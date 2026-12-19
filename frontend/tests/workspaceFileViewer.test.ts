import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { buildFileBreadcrumbs, isMarkdownFile, resolveAbsoluteFilePath, splitHighlightedLines } from '../src/utils/workspaceFileViewer'

test('workspace breadcrumbs include clickable ancestors and a current filename', () => {
  assert.deepEqual(buildFileBreadcrumbs('C:\\work\\SlimeBot', 'doc/guides/over-defensive-scan.md'), {
    isExternal: false,
    rootLabel: 'SlimeBot',
    segments: [
      { label: 'doc', folderPath: 'doc', isCurrent: false },
      { label: 'guides', folderPath: 'doc/guides', isCurrent: false },
      { label: 'over-defensive-scan.md', isCurrent: true },
    ],
    fullPath: 'C:/work/SlimeBot/doc/guides/over-defensive-scan.md',
  })
  assert.deepEqual(buildFileBreadcrumbs('/work/SlimeBot', 'README.md'), {
    isExternal: false,
    rootLabel: 'SlimeBot',
    segments: [{ label: 'README.md', isCurrent: true }],
    fullPath: '/work/SlimeBot/README.md',
  })
})

test('external breadcrumbs collapse the location and retain the absolute path', () => {
  assert.deepEqual(buildFileBreadcrumbs('C:\\work\\SlimeBot', 'D:/Download/notes.md'), {
    isExternal: true,
    rootLabel: '...',
    segments: [{ label: 'notes.md', isCurrent: true }],
    fullPath: 'D:/Download/notes.md',
  })
  assert.deepEqual(buildFileBreadcrumbs('/work/SlimeBot', '/tmp/foo.txt'), {
    isExternal: true,
    rootLabel: '...',
    segments: [{ label: 'foo.txt', isCurrent: true }],
    fullPath: '/tmp/foo.txt',
  })
})

test('absolute file paths resolve relative and external paths on Windows and POSIX', () => {
  assert.equal(resolveAbsoluteFilePath('C:\\work\\project', 'doc\\a.md', true), 'C:/work/project/doc/a.md')
  assert.equal(resolveAbsoluteFilePath('C:\\work\\project', 'D:\\Download\\a.md', true), 'D:/Download/a.md')
  assert.equal(resolveAbsoluteFilePath('/work/project', 'doc/a.md'), '/work/project/doc/a.md')
  assert.equal(resolveAbsoluteFilePath('/work/project', '/tmp/a.md'), '/tmp/a.md')
  assert.equal(resolveAbsoluteFilePath('C:\\', 'README.md', true), 'C:/README.md')
  assert.equal(resolveAbsoluteFilePath('/', 'README.md'), '/README.md')
})

test('Markdown detection accepts extensions, casing, and backend language metadata', () => {
  for (const path of ['README.md', 'README.MD', 'guide.markdown', 'component.mdx']) {
    assert.equal(isMarkdownFile(path), true, path)
  }
  assert.equal(isMarkdownFile('README.txt', 'markdown'), true)
  assert.equal(isMarkdownFile('README.txt', 'Markdown'), true)
  assert.equal(isMarkdownFile('README.txt', 'plaintext'), false)
  assert.equal(isMarkdownFile('markdown.ts'), false)
})

test('highlighted markup splits plain, empty, and single-line span content', () => {
  assert.deepEqual(splitHighlightedLines('one\n\nthree'), ['one', '', 'three'])
  assert.deepEqual(splitHighlightedLines(''), [''])
  assert.deepEqual(splitHighlightedLines('<span class="hljs-keyword">const</span> value = 1'), [
    '<span class="hljs-keyword">const</span> value = 1',
  ])
  assert.deepEqual(splitHighlightedLines('one\n'), ['one', ''])
})

test('multi-line nested spans are closed and reopened with balanced tags per line', () => {
  const lines = splitHighlightedLines('<span class="outer">one <span class="inner">two\nthree</span> four\nfive</span>')
  assert.deepEqual(lines, [
    '<span class="outer">one <span class="inner">two</span></span>',
    '<span class="outer"><span class="inner">three</span> four</span>',
    '<span class="outer">five</span>',
  ])
  for (const line of lines) {
    const opens = line.match(/<span\b/g)?.length ?? 0
    const closes = line.match(/<\/span>/g)?.length ?? 0
    assert.equal(opens, closes, line)
  }
})

test('the workspace file viewer owns the full pane and exposes only the requested actions', () => {
  const source = readFileSync(new URL('../src/components/chat/WorkspaceDrawer.vue', import.meta.url), 'utf8')
  assert.match(source, /<template v-if="!activePath">/)
  assert.match(source, /<div v-else class="workspace-file-viewer"/)
  assert.match(source, /fileBreadcrumbs\.rootLabel/)
  assert.match(source, /workspaceBackToRoot/)
  assert.match(source, /openViewedFileInEditor/)
  assert.match(source, /revealViewedFile/)
  assert.match(source, /workspace-editor-menu/)
  assert.match(source, /markdownPreview = !markdownPreview/)
  assert.match(source, /renderMarkdown\(fileText\.value, \{ codeCopyButton: true, sessionId: props\.sessionId \}\)/)
  assert.match(source, /wordWrap = !wordWrap/)
  assert.match(source, /'slimebot:workspace-file-wrap'/)
  assert.match(source, /copyContent/)
  assert.match(source, /splitHighlightedLines/)
  assert.match(source, /workspace-code-line--highlighted/)
  assert.doesNotMatch(source, /workspace-file-tools|workspace-preview-bar/)
  const directoryHeader = source.match(/<header[^>]*class="workspace-header workspace-subbar"[^>]*>([\s\S]*?)<\/header>/)?.[1]
  assert.ok(directoryHeader)
  assert.match(directoryHeader, /v-if="tab === 'files'"[^>]*v-tooltip="t\('workspaceHidden'\)"/)
  assert.match(directoryHeader, /v-if="tab === 'files'"[^>]*v-tooltip="t\('workspaceCollapse'\)"/)
  assert.match(source, /<div class="workspace-file-viewer-bar workspace-subbar">/)
  assert.match(source, /\.workspace-subbar\s*\{[^}]*min-height:\s*40px/s)
  assert.match(source, /\.workspace-subbar-actions\s*\{[^}]*gap:\s*2px/s)
  assert.doesNotMatch(source, /\stitle\s*=/)
  assert.doesNotMatch(source, /workspaceShowFileExplorer|PanelLeftOpen|FolderTree/)
})

test('macOS linked-file previews avoid reading the rest of the workspace', () => {
  const source = readFileSync(new URL('../src/components/chat/WorkspaceDrawer.vue', import.meta.url), 'utf8')
  assert.match(source, /deferLinkedFileTree = computed\(\(\) => desktop\?\.platform === 'darwin' && Boolean\(props\.requestedFile\)\)/)
  assert.match(source, /if \(props\.tab === 'files' && !deferLinkedFileTree\.value\) void loadFolder\(''\)/)
  assert.match(source, /void selectFile\(requested\.path, requested\)\s+if \(deferLinkedFileTree\.value/)
  assert.match(source, /function closeFileView\(\)[\s\S]*?void loadFolder\(''\)/)
})
