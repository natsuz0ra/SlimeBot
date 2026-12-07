import assert from 'node:assert/strict'
import test from 'node:test'
import {
  hasMarkdownSyntax, isInsideOpenCodeFence, markdownIndent, markdownNewline, toggleMarkdownWrap,
  type ComposerMarkdownEdit,
} from '../src/utils/composerMarkdown'

const backtick = '\x60'
const fence = backtick.repeat(3)

function apply(text: string, edit: ComposerMarkdownEdit | undefined) {
  assert.ok(edit)
  for (const { start, end, value } of [...edit.replacements].reverse()) {
    text = text.slice(0, start) + value + text.slice(end)
  }
  return { text, ...edit.selection }
}

test('fence detection responds to caret position, indentation and matching fences', () => {
  const text = 'draft\n  ' + fence + 'ts\n  code\n  ' + fence + '\nreply'
  assert.equal(isInsideOpenCodeFence(text, 3), false)
  assert.equal(isInsideOpenCodeFence(text, text.indexOf('code') + 2), true)
  assert.equal(isInsideOpenCodeFence(text, text.lastIndexOf(fence) + 2), true)
  assert.equal(isInsideOpenCodeFence(text, text.lastIndexOf(fence) + 3), false)
  assert.equal(isInsideOpenCodeFence(text, text.length), false)
  assert.equal(isInsideOpenCodeFence(fence + '\n' + fence + 'not closing', 7), true)
  assert.equal(isInsideOpenCodeFence(fence + backtick + '\n' + fence, 8), true)
  assert.equal(isInsideOpenCodeFence('~~~js\n' + fence, 9), true)
  assert.equal(isInsideOpenCodeFence('text ' + backtick + 'code' + backtick, 10), false)
})

test('Enter inside a fence inserts an indented newline and closing it restores submit', () => {
  const text = fence + 'go\n  if ok {'
  const expected = text + '\n  '
  assert.deepEqual(apply(text, markdownNewline(text, text.length, text.length, false)), {
    text: expected, start: expected.length, end: expected.length,
  })
  const closed = text + '\n' + fence
  assert.equal(markdownNewline(closed, closed.length, closed.length, false), undefined)
  const selected = fence + '\n  old text'
  assert.equal(apply(selected, markdownNewline(selected, 6, selected.length, true)).text, fence + '\n  \n  ')
})

test('Shift+Enter continues and exits Markdown lists and quotes', () => {
  for (const [item, next] of [
    ['- one', '- '], ['* one', '* '], ['+ one', '+ '], ['- [ ] todo', '- [ ] '],
    ['- [x] done', '- [ ] '], ['  9. count', '  10. '], ['> quote', '> '],
  ] as const) {
    assert.equal(apply(item, markdownNewline(item, item.length, item.length, true)).text, item + '\n' + next)
    assert.equal(markdownNewline(item, item.length, item.length, false), undefined)
  }
  for (const item of ['- ', '* ', '+ ', '  - [ ] ', '- [x]', '9. ', '> ']) {
    const text = 'previous\n' + item + '\nnext'
    assert.deepEqual(apply(text, markdownNewline(text, 9 + item.length, 9 + item.length, true)), {
      text: 'previous\n\nnext', start: 9, end: 9,
    })
  }
  assert.equal(apply('plain', markdownNewline('plain', 5, 5, true)).text, 'plain\n')
})

test('Tab and Shift+Tab adjust indentation and selection inside lists and fences', () => {
  assert.deepEqual(apply('- item', markdownIndent('- item', 2, 6, false)), {
    text: '  - item', start: 4, end: 8,
  })
  assert.deepEqual(apply(' - item', markdownIndent(' - item', 3, 7, true)), {
    text: '- item', start: 2, end: 6,
  })
  const text = fence + '\n   code'
  assert.deepEqual(apply(text, markdownIndent(text, text.length, text.length, true)), {
    text: fence + '\n code', start: text.length - 2, end: text.length - 2,
  })
  assert.equal(markdownIndent('plain', 5, 5, false), undefined)
})

test('format shortcuts preserve selected text and toggle surrounding markers', () => {
  for (const marker of ['**', '*', backtick, '~~', fence]) {
    const value = '你好 @src/file_name.ts'
    const wrapped = apply(value, toggleMarkdownWrap(value, 0, value.length, marker))
    const open = marker === fence ? fence + '\n' : marker
    const close = marker === fence ? '\n' + fence : marker
    assert.equal(wrapped.text, open + value + close)
    assert.equal(wrapped.text.slice(wrapped.start, wrapped.end), value)
    const edit = toggleMarkdownWrap(wrapped.text, wrapped.start, wrapped.end, marker)
    assert.deepEqual(apply(wrapped.text, edit), { text: value, start: 0, end: value.length })
    assert.ok(edit.replacements.every(entry => entry.end <= wrapped.start || entry.start >= wrapped.end))
    assert.deepEqual(apply(wrapped.text, toggleMarkdownWrap(wrapped.text, 0, wrapped.text.length, marker)), {
      text: value, start: 0, end: value.length,
    })
  }
  assert.deepEqual(apply('word', toggleMarkdownWrap('word', 2, 2, '**')), { text: 'wo****rd', start: 4, end: 4 })
  assert.equal(apply('**bold**', toggleMarkdownWrap('**bold**', 2, 6, '*')).text, '***bold***')
  assert.equal(apply('**bold**', toggleMarkdownWrap('**bold**', 0, 8, '*')).text, '***bold***')
  const wrapped = apply('a word b', toggleMarkdownWrap('a word b', 2, 6, fence))
  assert.equal(wrapped.text, 'a \n' + fence + '\nword\n' + fence + '\n b')
  assert.equal(wrapped.text.slice(wrapped.start, wrapped.end), 'word')
})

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
