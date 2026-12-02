import assert from 'node:assert/strict'
import { existsSync } from 'node:fs'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { messagePlatformIds, resolvePlatformIcon } from '../src/utils/platformIcons'

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

test('every built-in messaging platform resolves to an existing SVG icon asset', () => {
  assert.equal(messagePlatformIds.length, 26)
  for (const id of messagePlatformIds) {
    const resolved = resolvePlatformIcon(id)
    assert.ok(resolved, `expected icon metadata for ${id}`)
    assert.equal(resolved.path, `/im_icon/${id}.svg`)
    const assetPath = path.join(rootDir, 'public', resolved.path.replace(/^\//, ''))
    assert.equal(existsSync(assetPath), true, `missing icon file ${assetPath}`)
  }
})

test('resolvePlatformIcon normalizes legacy aliases and returns undefined for unknown platforms', () => {
  assert.equal(resolvePlatformIcon('wechat')?.path, '/im_icon/weixin.svg')
  assert.equal(resolvePlatformIcon('googlechat')?.path, '/im_icon/google_chat.svg')
  assert.equal(resolvePlatformIcon('FEISHU')?.path, '/im_icon/feishu.svg')
  assert.equal(resolvePlatformIcon('unknown-platform'), undefined)
  assert.equal(resolvePlatformIcon(''), undefined)
})
