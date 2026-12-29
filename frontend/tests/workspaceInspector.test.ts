import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import {
  findDirectoryLinks,
  inspectionState,
  launcherShortcuts,
  resolveLauncherShortcut,
  resolveWorkspaceFilePreviewPath,
  resolveWorkspacePath,
  selectWorkspaceChange,
  shouldToggleCloseAgentInspector,
  subscribeBrowserReveal,
  workspaceAccess,
  workspaceLineTotals,
} from '../src/utils/workspaceInspector'

test('restoring a macOS workspace and refocusing after denial wait for an explicit retry', () => {
  const access = workspaceAccess('darwin')
  for (const path of ['/', '/Users', '/Users/test', '/Users/test/Desktop', '/Users/test/Documents/app', '/Users/test/downloads/', '/Volumes/external', '/Network/Share', '/Users/test/Library/Mobile Documents/app', '/System/Volumes/Data/Users/test/Downloads/demo', '/Users/test//./Library/CloudStorage/demo', '/Users/test/projects/..']) {
    assert.equal(access.canRefresh(path), false, path)
    assert.equal(workspaceAccess('linux').canRefresh(path), true)
    access.allow(path)
    assert.equal(access.canRefresh(path), true)
  }
  const path = '/Users/test/DocumentsBackup'
  assert.equal(access.canRefresh(path), true)
  access.deny(path)
  assert.equal(access.canRefresh(path), false)
  assert.equal(access.canRefresh('/Users/test/src'), true)
  assert.equal(access.canRefresh('/Users/test/src/Documents/app'), true)
  access.allow(path)
  assert.equal(access.canRefresh(path), true)
})

test('macOS reuses a workspace access result for equivalent paths during the window lifetime', () => {
  const access = workspaceAccess('darwin')
  const path = '/Users/test/Documents/app'
  const alias = '/System/Volumes/Data/Users/test//Documents/./app/'
  assert.equal(access.canRefresh(alias), false)
  access.allow(path)
  assert.equal(access.canRefresh(alias), true)
  access.deny(alias)
  assert.equal(access.canRefresh(path), false)
  assert.equal(workspaceAccess('darwin').canRefresh(path), false)
})

test('the inspector replaces the rail and widening temporarily collapses the left sidebar', () => {
  assert.deepEqual(inspectionState(true, null, false, true), { rail: true, sidebar: true })
  assert.deepEqual(inspectionState(true, 'agents', false, true), { rail: false, sidebar: true })
  assert.deepEqual(inspectionState(true, 'diff', true, true), { rail: false, sidebar: false })
  assert.deepEqual(inspectionState(false, null, false, false), { rail: false, sidebar: false })
  assert.deepEqual(launcherShortcuts, { d: 'diff', a: 'agents', f: 'files', b: 'browser', t: 'terminal', c: 'checkpoints' })
})

test('browser has a desktop-only launcher entry and shortcut, with a text tab', () => {
  assert.equal(resolveLauncherShortcut('B', true, true), 'browser')
  assert.equal(resolveLauncherShortcut('b', false, true), undefined)
  assert.equal(resolveLauncherShortcut('c', true, false), undefined)
  assert.equal(resolveLauncherShortcut('f', false, false), 'files')
  const inspector = readFileSync(new URL('../src/components/home/WorkspaceInspector.vue', import.meta.url), 'utf8')
  const home = readFileSync(new URL('../src/pages/HomePage.vue', import.meta.url), 'utf8')
  assert.match(inspector, /props\.browserAvailable \? \[\{ id: 'browser', key: 'B', icon: Globe2, text: t\('desktopBrowser'\)/)
  assert.match(inspector, /<Plus v-if="item.id === 'launcher'"[^>]*\/>\s*<template v-else>\{\{ item.text \}\}/)
  assert.doesNotMatch(home, /<Globe2|aria-label="t\('desktopBrowser'\)"/)
})

test('agent reveal opens only the selected browser session and removes its listener', () => {
  let listener: ((id: string, size: 'standard' | 'wide') => void) | undefined
  let session = 'first'
  const revealed: string[] = []
  const stop = subscribeBrowserReveal({
    onReveal(callback) {
      listener = callback
      return () => { listener = undefined }
    },
  }, () => session, wide => revealed.push(session + (wide ? '-wide' : '')))
  listener?.('second', 'wide')
  listener?.('first', 'standard')
  session = 'second'
  listener?.('first', 'standard')
  listener?.('second', 'wide')
  stop?.()
  listener?.('second', 'wide')
  assert.deepEqual(revealed, ['first', 'second-wide'])
  assert.equal(subscribeBrowserReveal(undefined, () => session, () => assert.fail()), undefined)
})

test('background tasks meet the composer like the project bar and expand without a shadow', () => {
  const tasks = readFileSync(new URL('../src/components/chat/BackgroundTasksBar.vue', import.meta.url), 'utf8')
  const composer = readFileSync(new URL('../src/components/chat/ChatComposer.vue', import.meta.url), 'utf8')
  const bar = tasks.match(/\.bg-tasks-bar\s*\{([^}]+)\}/)?.[1] ?? ''
  assert.match(tasks, /\.bg-tasks-header\s*\{[^}]*background: var\(--primary-alpha-05\)/)
  assert.doesNotMatch(tasks, /<Terminal\b/)
  const expanded = tasks.match(/\.bg-tasks-bar\.is-open\s*\{([^}]+)\}/)?.[1] ?? ''
  for (const rule of ['background: var(--glass-composer)', 'backdrop-filter: blur(20px) saturate(125%)']) {
    assert.ok(bar.includes(rule))
    assert.ok(composer.includes(rule))
  }
  assert.doesNotMatch(expanded, /background|backdrop-filter/)
  assert.match(bar, /position:\s*absolute/)
  assert.match(bar, /bottom:\s*0/)
  assert.match(tasks, /bg-tasks-anchor relative z-0 mx-3 h-8/)
  assert.match(bar, /border-bottom: 0/)
  assert.doesNotMatch(bar + expanded, /box-shadow/)
  assert.doesNotMatch(composer, /composer-tasks--adjacent/)
  assert.match(tasks, /\.bg-tasks-drawer\s*\{[^}]*grid-template-rows:\s*0fr/)
  assert.match(tasks, /\.bg-tasks-bar\.is-open \.bg-tasks-drawer\s*\{[^}]*grid-template-rows:\s*1fr/)
  assert.match(tasks, /:focus-visible\s*\{/)
  assert.match(tasks, /:class="\{\s*'is-open bg-tasks-popover': open\s*\}"/)
})
test('clicking the same agent inspector target toggles it closed', () => {
  assert.equal(shouldToggleCloseAgentInspector(
    { tab: null },
    { agentId: 'agent-a' },
  ), false, 'closed inspector should open')
  assert.equal(shouldToggleCloseAgentInspector(
    { tab: 'agents', focusedAgentId: 'agent-a' },
    { agentId: 'agent-a' },
  ), true, 'same agent should close')
  assert.equal(shouldToggleCloseAgentInspector(
    { tab: 'agents', focusedAgentId: 'agent-a' },
    { agentId: 'agent-b' },
  ), false, 'different agent should switch focus')
  assert.equal(shouldToggleCloseAgentInspector(
    { tab: 'agents', focusedAgentId: 'agent-a', selectedTool: { messageId: 'message-a', toolCallId: 'tool-a' } },
    { agentId: 'agent-a', tool: { messageId: 'message-a', toolCallId: 'tool-a' } },
  ), true, 'same tool should close')
  assert.equal(shouldToggleCloseAgentInspector(
    { tab: 'diff', focusedAgentId: 'agent-a' },
    { agentId: 'agent-a' },
  ), false, 'different tab should open agents')
  assert.equal(shouldToggleCloseAgentInspector(
    { tab: 'agents' },
    {},
  ), true, 'two undefined agent ids should close')
})

test('the rail bounds both scrolling agent lists and shows only a total on the history toggle', () => {
  const rail = readFileSync(new URL('../src/components/home/WorkspaceUtilityRail.vue', import.meta.url), 'utf8')
  const scrollRules = rail.match(/\.utility-agent-list, \.utility-agent-history-list\s*\{([^}]+)\}/)?.[1] || ''
  assert.match(scrollRules, /min-width:\s*0/)
  assert.match(scrollRules, /overflow-y:\s*auto/)
  assert.match(scrollRules, /overflow-x:\s*hidden/)
  assert.match(scrollRules, /overscroll-behavior:\s*contain/)
  assert.match(rail, /\.utility-agent-list\s*\{[^}]*max-height:\s*min\(200px, 28vh\)/)
  assert.match(rail, /\.utility-agent-history-list\s*\{[^}]*max-height:\s*min\(220px, 32vh\)/)
  assert.match(rail, /\.utility-card\s*\{[^}]*flex:\s*0 0 auto/)

  const toggle = rail.match(/<button[^>]*class="utility-row utility-agent-history-toggle"[^>]*>([\s\S]*?)<\/button>/)?.[1] || ''
  assert.deepEqual([...toggle.matchAll(/\{\{\s*(.*?)\s*\}\}/g)].map(match => match[1]), ["t('desktopPreviousAgents')", 'historicalAgents.length'])
  assert.match(toggle, /<code class="utility-row-value">\s*\{\{ historicalAgents\.length \}\}\s*<\/code>/)
})

test('line totals include staged and unstaged changes, and mark unavailable counts', () => {
  assert.deepEqual(workspaceLineTotals({
    isRepo: true, ahead: 0, behind: 0, truncated: false, changes: [
      { path: 'code.go', staged: 'M', unstaged: 'M', stagedStats: { added: 4, deleted: 3 }, unstagedStats: { added: 1, deleted: 0 } },
      { path: 'new.go', untracked: true, unstagedStats: { added: 2, deleted: 0 } },
      { path: 'image.png', staged: 'A', stagedStats: { added: 0, deleted: 0, binary: true } },
      { path: 'large.txt', untracked: true },
    ],
  }), { added: 7, deleted: 3, partial: true })
})

test('inline review selects the matching file or rename and prefers the working tree', () => {
  const changes = [{ path: 'other', unstaged: 'M' }, { path: 'src/new.ts', oldPath: 'src/old.ts', staged: 'R' }]
  assert.equal(resolveWorkspacePath('/src/project', '/src/project/src/old.ts'), 'src/old.ts')
  assert.equal(resolveWorkspacePath('C:\\git\\Project', 'c:\\GIT\\project\\src\\old.ts', true), 'src/old.ts')
  assert.deepEqual(selectWorkspaceChange(changes, 'src/old.ts'), { path: 'src/new.ts', staged: true })
  assert.deepEqual(selectWorkspaceChange(changes, 'other'), { path: 'other', staged: false })
  assert.equal(selectWorkspaceChange([]), undefined)
})

test('directory links preserve original paths, skip outside targets and share parent listings', async () => {
  const parents: string[] = []
  const paths = ['c:/work/SRC/Lib', 'src/index.ts', './src/lib', '.github', '../outside/dir', 'D:/docs/api']
  const result = await findDirectoryLinks('C:/Work', paths, true, new AbortController().signal, async parent => {
    parents.push(parent.toLowerCase())
    return parent
      ? [{ path: 'src/lib', isDirectory: true }, { path: 'src/index.ts', isDirectory: false }]
      : [{ path: '.github', isDirectory: true }]
  })
  assert.deepEqual(parents, ['src', ''])
  assert.deepEqual(result, new Set(['c:/work/SRC/Lib', './src/lib', '.github']))
})

test('cancelling directory lookup stops subsequent listings', async () => {
  const controller = new AbortController()
  const parents: string[] = []
  await findDirectoryLinks('/work', ['src/lib', 'docs/api'], false, controller.signal, async parent => {
    parents.push(parent)
    controller.abort()
    return []
  })
  assert.deepEqual(parents, ['src'])
})

test('file targets resolve to paths inside the current workspace', () => {
  assert.equal(resolveWorkspacePath('/src/project', './docs/../src/App.vue'), 'src/App.vue')
  assert.equal(resolveWorkspacePath('/src/project/', '/src/project/./src//App.vue'), 'src/App.vue')
  assert.equal(resolveWorkspacePath('/', '/app.go'), 'app.go')
  assert.equal(resolveWorkspacePath('C:\\Project', 'c:/project/src\\App.vue'), 'src/App.vue')
  assert.equal(resolveWorkspacePath('\\\\Host\\Share\\Project', '//host/share/project/src/App.vue'), 'src/App.vue')

  for (const path of ['../outside.ts', 'src/../../outside.ts', '/src/project/../other.ts', '/src/project-other/example.ts', '/src/Project/example.ts', '/src/project', 'C:/other/file.ts', '//host/root/file.ts']) {
    assert.equal(resolveWorkspacePath('/src/project', path), undefined, path)
  }
  for (const path of ['..\\outside.ts', 'D:/Project/src/App.vue', 'C:/Other/src/App.vue', 'C:App.vue']) {
    assert.equal(resolveWorkspacePath('C:\\Project', path), undefined, path)
  }
})

test('file previews retain relative workspace paths and allow normalized absolute paths outside', () => {
  assert.equal(resolveWorkspaceFilePreviewPath('/src/project', './src/App.vue'), 'src/App.vue')
  assert.equal(resolveWorkspaceFilePreviewPath('/src/project', '../outside.ts'), '/src/outside.ts')
  assert.equal(resolveWorkspaceFilePreviewPath('/src/project', '/var/tmp/note.txt'), '/var/tmp/note.txt')
  assert.equal(resolveWorkspaceFilePreviewPath('C:\\Project', 'D:/Download/viewer/README.txt', true), 'D:/Download/viewer/README.txt')
  assert.equal(resolveWorkspaceFilePreviewPath('C:\\Project', '..\\outside\\README.txt', true), 'C:/outside/README.txt')
  assert.equal(resolveWorkspaceFilePreviewPath('/src/project', '../../outside.ts'), '/outside.ts')
  assert.equal(resolveWorkspaceFilePreviewPath('/src/project', '../../../outside.ts'), undefined)
  assert.equal(resolveWorkspaceFilePreviewPath('', 'notes.md'), undefined)
  assert.equal(resolveWorkspaceFilePreviewPath('', '/home/alex/notes.md'), '/home/alex/notes.md')
  assert.equal(resolveWorkspaceFilePreviewPath('', 'D:\\Downloads\\meeting notes.md'), 'D:/Downloads/meeting notes.md')
  assert.equal(resolveWorkspaceFilePreviewPath('', '\\\\Host\\Share\\notes.md'), '//Host/Share/notes.md')
})

test('the rail disables VS Code until the desktop reports an installed editor', () => {
  const rail = readFileSync(new URL('../src/components/home/WorkspaceUtilityRail.vue', import.meta.url), 'utf8')
  const home = readFileSync(new URL('../src/pages/HomePage.vue', import.meta.url), 'utf8')
  const drawer = readFileSync(new URL('../src/components/chat/WorkspaceDrawer.vue', import.meta.url), 'utf8')

  assert.match(rail, /editorAvailable:\s*boolean/)
  assert.match(rail, /:disabled="!directory \|\| !editorAvailable"/)
  assert.match(rail, /desktopEditorUnavailable/)
  assert.match(home, /desktop\.isEditorAvailable\(\)/)
  assert.match(home, /:editor-available="editorAvailable"/)
  assert.doesNotMatch(home, /workspaceFileOutsideWorkspace/)
  assert.match(drawer, /isWindowsWorkspacePath\(requested\.path\) \|\| requested\.path\.startsWith\('\/'\)/)
})
