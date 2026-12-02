import assert from 'node:assert/strict'
import test from 'node:test'
import { inspectionState, launcherShortcuts, resolveWorkspacePath, selectWorkspaceChange, workspaceLineTotals } from '../src/utils/workspaceInspector'

test('the inspector replaces the rail and widening temporarily collapses the left sidebar', () => {
  assert.deepEqual(inspectionState(true, null, false, true), { rail: true, sidebar: true })
  assert.deepEqual(inspectionState(true, 'agents', false, true), { rail: false, sidebar: true })
  assert.deepEqual(inspectionState(true, 'diff', true, true), { rail: false, sidebar: false })
  assert.deepEqual(inspectionState(false, null, false, false), { rail: false, sidebar: false })
  assert.deepEqual(launcherShortcuts, { d: 'diff', a: 'agents', f: 'files', t: 'terminal', c: 'checkpoints' })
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
