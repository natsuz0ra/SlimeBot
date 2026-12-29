import assert from 'node:assert/strict'
import test from 'node:test'
import { hasMarkdownSyntax } from '../src/utils/composerMarkdown'

const backtick = '\x60'
const fence = backtick.repeat(3)

test('detects rendered Markdown without treating plain multiline text or ordinary punctuation as syntax', () => {
  for (const value of ['## heading', '**bold**', '*italic*', '~~strike~~', 'use ' + backtick + 'code' + backtick,
    fence + '\ncode\n' + fence, '- item', '1. item', '> quote', '[link](https://example.com)',
    '| A | B |\n| --- | --- |\n| one | two |']) {
    assert.equal(hasMarkdownSyntax(value), true, value)
  }
  for (const value of ['', 'hello\nworld', '2 * 3 = 6', 'file_name.txt', 'see @docs/file_name.md',
    '\\*literal\\*', 'an unmatched **marker']) {
    assert.equal(hasMarkdownSyntax(value), false, value)
  }
})
