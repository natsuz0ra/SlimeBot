import { splitMessageFileReferences } from '../../../shared/chat-protocol/messageFileReferences.js'
import { collectMessageImages, getMarkdownFileReferencePaths } from './markdown'

export { splitMessageFileReferences, type MessageFileReferenceSegment } from '../../../shared/chat-protocol/messageFileReferences.js'

export function getUserMessageImages(content: string, sessionId?: string, markdown = false) {
  const paths = markdown ? getMarkdownFileReferencePaths(content)
    : splitMessageFileReferences(content).flatMap(segment => segment.kind === 'reference' ? [segment.path] : [])
  return collectMessageImages(paths, sessionId)
}
