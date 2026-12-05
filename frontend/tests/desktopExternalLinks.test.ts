import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'

const mainSource = readFileSync(new URL('../../desktop/main.cjs', import.meta.url), 'utf8')

test('desktop opens HTTP and HTTPS links with the system browser', t => {
  const helper = mainSource.match(/function openExternalWebUrl\(url\) \{[\s\S]*?\r?\n\}/)?.[0]
  assert.ok(helper, 'main.cjs should define openExternalWebUrl')
  const openExternal = t.mock.fn(async () => '')
  const context = { shell: { openExternal }, URL }
  runInNewContext(helper, context, { filename: 'main.cjs' }) as void
  const open = (url: string) => runInNewContext(`openExternalWebUrl(${JSON.stringify(url)})`, context)

  assert.equal(open('https://example.com/docs'), true)
  assert.equal(open('http://example.com/insecure'), true)
  assert.equal(open('HTTPS://EXAMPLE.COM/UPPERCASE'), true)
  assert.deepEqual(openExternal.mock.calls.map(call => call.arguments[0]), [
    'https://example.com/docs',
    'http://example.com/insecure',
    'https://example.com/UPPERCASE',
  ])

  for (const url of ['file:///C:/temp/file.txt', 'javascript:alert(1)', 'mailto:user@example.com', 'not a url']) {
    assert.equal(open(url), false, url)
  }
  assert.equal(openExternal.mock.calls.length, 3)
})

test('desktop denies embedded windows and routes external navigation to the browser', () => {
  assert.match(mainSource, /setWindowOpenHandler\(\(\{ url \}\) => \{\s*openExternalWebUrl\(url\)\s*return \{ action: 'deny' \}/)
  assert.match(mainSource, /on\('will-navigate', \(event, url\) => \{[\s\S]*?event\.preventDefault\(\)\s*openExternalWebUrl\(url\)/)
})
