import assert from 'node:assert/strict'
import test from 'node:test'
import { attachmentContentUrl, isImageAttachment, withAttachmentPreviews } from '../src/utils/attachmentPreviews'
import type { MessageAttachmentItem } from '../src/api/chat'

function attachment(overrides: Partial<MessageAttachmentItem> = {}): MessageAttachmentItem {
  return { id: 'att-1', name: 'shot.png', ext: 'PNG', sizeBytes: 12, mimeType: 'image/png', category: 'image', iconType: 'image', contentHash: 'abc123', ...overrides }
}

test('attachmentContentUrl points retained images at their verified bytes', () => {
  assert.equal(attachmentContentUrl('session 1', attachment()), '/api/sessions/session%201/attachments/att-1')
  assert.equal(attachmentContentUrl('s', attachment({ id: 'a/b' })), '/api/sessions/s/attachments/a%2Fb')
})

test('attachmentContentUrl needs an id, a content hash and an image', () => {
  assert.equal(attachmentContentUrl('s', attachment({ contentHash: undefined })), undefined)
  assert.equal(attachmentContentUrl('s', attachment({ id: undefined })), undefined)
  assert.equal(attachmentContentUrl('', attachment()), undefined)
  assert.equal(attachmentContentUrl('s', attachment({ mimeType: 'application/pdf', category: 'document', iconType: 'pdf' })), undefined)
})

test('isImageAttachment accepts category, icon type or mime prefix', () => {
  assert.equal(isImageAttachment(attachment()), true)
  assert.equal(isImageAttachment(attachment({ category: undefined, iconType: 'file', mimeType: 'IMAGE/JPEG' })), true)
  assert.equal(isImageAttachment(attachment({ category: undefined, iconType: 'file', mimeType: 'text/plain' })), false)
})

test('withAttachmentPreviews fills history previews and leaves existing ones alone', () => {
  const messages = [
    { id: 'm1', attachments: [attachment()] },
    { id: 'm2', attachments: [attachment({ id: 'att-2', previewUrl: 'blob:local' })] },
    { id: 'm3', attachments: [attachment({ id: 'att-3', contentHash: undefined })] },
    { id: 'm4' },
  ]
  const result = withAttachmentPreviews('s1', messages)

  assert.equal(result[0].attachments?.[0].previewUrl, '/api/sessions/s1/attachments/att-1')
  assert.equal(result[1].attachments?.[0].previewUrl, 'blob:local')
  assert.equal(result[2].attachments?.[0].previewUrl, undefined)
  assert.equal(result[3], messages[3], 'messages without attachments are returned as-is')
  assert.equal(messages[0].attachments?.[0].previewUrl, undefined, 'input is not mutated')
})
