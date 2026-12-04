import { formatFileMention } from '../../../shared/chat-protocol/fileMentions.js'
import { MAX_CHAT_UPLOAD_BYTES } from './chatAttachments'
import { formatSize } from './format'
import { isWindowsWorkspacePath, resolveWorkspacePath } from './workspaceInspector'

export interface DroppedFileCandidate {
  file?: File
  path: string
  isDirectory: boolean
}

export interface DroppedFileReference {
  path: string
  fullPath: string
  name: string
  size?: number
  isDirectory: boolean
}

export interface DroppedFileClassification {
  attachments: File[]
  references: DroppedFileReference[]
}

export interface DroppedFileClassificationOptions {
  workspaceDirectory?: string
  isWindows?: boolean
}

const IMAGE_EXTENSION_PATTERN = /\.(png|jpe?g|gif|webp|bmp|avif|svg)$/i

function isDroppedImage(candidate: DroppedFileCandidate): boolean {
  const file = candidate.file
  if (!file || candidate.isDirectory) return false
  return file.type.toLowerCase().startsWith('image/')
    || IMAGE_EXTENSION_PATTERN.test(file.name)
    || IMAGE_EXTENSION_PATTERN.test(candidate.path)
}

function nativePathForFile(file: File, getPathForFile?: (file: File) => string): string {
  try {
    return getPathForFile?.(file) || ''
  } catch {
    return ''
  }
}

/** Resolve a native path while the drop event's original File handles are alive. */
export function extractDroppedFiles(
  transfer: DataTransfer,
  getPathForFile?: (file: File) => string,
): DroppedFileCandidate[] {
  const result: DroppedFileCandidate[] = []
  const seenFiles = new Set<File>()

  const pushFile = (file: File, isDirectory: boolean) => {
    if (seenFiles.has(file)) return
    seenFiles.add(file)
    result.push({ file, path: nativePathForFile(file, getPathForFile), isDirectory })
  }

  if (transfer.items) {
    for (let index = 0; index < transfer.items.length; index += 1) {
      const item = transfer.items[index]
      if (!item || item.kind !== 'file') continue
      let isDirectory = false
      try {
        isDirectory = item.webkitGetAsEntry?.()?.isDirectory === true
      } catch {
        isDirectory = false
      }
      const file = item.getAsFile()
      if (file) pushFile(file, isDirectory)
      else if (isDirectory) result.push({ path: '', isDirectory: true })
    }
  }

  if (transfer.files) {
    for (let index = 0; index < transfer.files.length; index += 1) {
      const file = transfer.files.item(index)
      if (file) pushFile(file, false)
    }
  }

  return result
}

/** Resolve file-picker handles through the same native-path pipeline as drops. */
export function extractPickedFiles(
  files: File[],
  getPathForFile?: (file: File) => string,
): DroppedFileCandidate[] {
  return files.map(file => ({
    file,
    path: nativePathForFile(file, getPathForFile),
    isDirectory: false,
  }))
}

function referenceName(candidate: DroppedFileCandidate): string {
  if (candidate.file?.name) return candidate.file.name
  const parts = candidate.path.split(/[\\/]/).filter(Boolean)
  return parts[parts.length - 1] || candidate.path
}

export function formatFileReferenceTooltip(
  ref: Pick<DroppedFileReference, 'name' | 'size' | 'path' | 'fullPath' | 'isDirectory'>,
): string {
  const lines = [ref.name]
  if (!ref.isDirectory && typeof ref.size === 'number') lines.push(formatSize(ref.size))
  const fullPath = ref.fullPath || ref.path
  if (fullPath && fullPath !== ref.name) lines.push(fullPath)
  return lines.join('\n')
}

/** Split drops into vision uploads and paths the agent can read with local tools. */
export function classifyDroppedFiles(
  candidates: DroppedFileCandidate[],
  options: DroppedFileClassificationOptions = {},
): DroppedFileClassification {
  const attachments: File[] = []
  const references: DroppedFileReference[] = []
  const seenPaths = new Set<string>()
  const workspaceDirectory = options.workspaceDirectory || ''

  for (const candidate of candidates) {
    const path = candidate.path
    const windowsPath = options.isWindows
      ?? (isWindowsWorkspacePath(workspaceDirectory) || isWindowsWorkspacePath(path))
    if (path) {
      const dedupeKey = windowsPath ? path.toLowerCase() : path
      if (seenPaths.has(dedupeKey)) continue
      seenPaths.add(dedupeKey)
    }

    if (!candidate.isDirectory && candidate.file && isDroppedImage(candidate)
      && (candidate.file.size <= MAX_CHAT_UPLOAD_BYTES || !path)) {
      attachments.push(candidate.file)
      continue
    }
    if (path) {
      references.push({
        path: resolveWorkspacePath(workspaceDirectory, path, windowsPath) || path,
        fullPath: path,
        name: referenceName(candidate),
        size: !candidate.isDirectory && candidate.file ? candidate.file.size : undefined,
        isDirectory: candidate.isDirectory,
      })
      continue
    }
    if (!candidate.isDirectory && candidate.file) attachments.push(candidate.file)
  }

  return { attachments, references }
}

/** Insert already-classified paths at a textarea selection using shared mention quoting. */
export function insertFileReferences(
  value: string,
  selectionStart: number,
  selectionEnd: number,
  references: (string | DroppedFileReference)[],
): { value: string; caret: number } {
  const start = Math.max(0, Math.min(selectionStart, value.length))
  const end = Math.max(start, Math.min(selectionEnd, value.length))
  const reference = references
    .map(item => typeof item === 'string' ? item : item.path)
    .filter(path => path.length > 0)
    .map(formatFileMention)
    .join(' ')
  if (!reference) return { value, caret: start }

  const before = value.slice(0, start)
  const after = value.slice(end)
  const leadingSpace = before && !/\s$/.test(before) ? ' ' : ''
  const trailingSpace = !after || !/^\s/.test(after) ? ' ' : ''
  const inserted = `${leadingSpace}${reference}${trailingSpace}`
  return {
    value: `${before}${inserted}${after}`,
    caret: before.length + inserted.length,
  }
}
