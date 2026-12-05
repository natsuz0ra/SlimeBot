import type { MessageAttachmentItem } from '@/api/chat'

/** True when an attachment is an image the chat can show as a thumbnail. */
export function isImageAttachment(file: MessageAttachmentItem): boolean {
  if (file.category === 'image' || file.iconType === 'image') return true
  return typeof file.mimeType === 'string' && file.mimeType.toLowerCase().startsWith('image/')
}

/**
 * URL of the retained bytes of one attachment.
 * The content hash identifies the file independently of its name, so a same-named file with
 * different content never resolves to the wrong image. Attachments saved before retention
 * (no hash) or non-images have no preview.
 */
export function attachmentContentUrl(sessionId: string, file: MessageAttachmentItem): string | undefined {
  if (!sessionId || !file.id || !file.contentHash || !isImageAttachment(file)) return undefined
  return `/api/sessions/${encodeURIComponent(sessionId)}/attachments/${encodeURIComponent(file.id)}`
}

/**
 * Adds preview URLs to history attachments without touching attachments that already carry one
 * (a just-sent message keeps its local blob preview until the history is reloaded).
 */
export function withAttachmentPreviews<T extends { attachments?: MessageAttachmentItem[] }>(sessionId: string, messages: T[]): T[] {
  return messages.map((message) => {
    if (!message.attachments || message.attachments.length === 0) return message
    let changed = false
    const attachments = message.attachments.map((file) => {
      if (file.previewUrl) return file
      const previewUrl = attachmentContentUrl(sessionId, file)
      if (!previewUrl) return file
      changed = true
      return { ...file, previewUrl }
    })
    return changed ? { ...message, attachments } : message
  })
}
