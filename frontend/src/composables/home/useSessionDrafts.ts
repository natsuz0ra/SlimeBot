import { computed, reactive, ref, watch, type Ref } from 'vue'
import type { ComposerReplyReference } from '@/utils/composerReply'

/** Draft bucket for the composer before a session exists. */
export const NEW_SESSION_DRAFT_ID = '__new__'
export const SESSION_DRAFTS_STORAGE_KEY = 'slimebot:drafts:v1'

export interface SessionDraft {
  text: string
  files: File[]
}

export function isDraftContent(text: string, files: readonly File[]): boolean {
  return text.trim() !== '' || files.length > 0
}

function readStoredDrafts(): Record<string, string> {
  if (typeof localStorage === 'undefined') return {}
  try {
    const raw = localStorage.getItem(SESSION_DRAFTS_STORAGE_KEY)
    if (!raw) return {}
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {}
    const stored: Record<string, string> = {}
    for (const [id, value] of Object.entries(parsed as Record<string, unknown>)) {
      if (typeof value === 'string' && value.trim() !== '') stored[id] = value
    }
    return stored
  } catch {
    // Ignore unreadable or malformed storage.
    return {}
  }
}

function writeStoredDrafts(drafts: Record<string, SessionDraft>): void {
  if (typeof localStorage === 'undefined') return
  try {
    const textOnly: Record<string, string> = {}
    for (const [id, draft] of Object.entries(drafts)) {
      if (draft.text.trim() !== '') textOnly[id] = draft.text
    }
    localStorage.setItem(SESSION_DRAFTS_STORAGE_KEY, JSON.stringify(textOnly))
  } catch {
    // Ignore storage quota errors; drafts stay in memory for this tab.
  }
}

/**
 * Keeps unsent composer content per session so switching chats never carries text into the wrong one,
 * and exposes which sessions still hold a draft for the sidebar marker.
 */
export function useSessionDrafts(options: { inputValue: Ref<string>; pendingFiles: Ref<File[]> }) {
  const { inputValue, pendingFiles } = options
  const drafts = reactive<Record<string, SessionDraft>>(
    Object.fromEntries(Object.entries(readStoredDrafts()).map(([id, text]) => [id, { text, files: [] }])),
  )
  const ownerId = ref(NEW_SESSION_DRAFT_ID)
  const references = reactive(new Map<string, ComposerReplyReference>())
  const replyReference = computed(() => references.get(ownerId.value) ?? null)
  // A draft is only flagged in the sidebar once the user leaves its session, not while they are still typing in it.
  const markedIds = reactive(new Set<string>())

  function setDraft(id: string, text: string, files: File[]): void {
    if (isDraftContent(text, files)) {
      drafts[id] = { text, files }
    } else if (id in drafts) {
      delete drafts[id]
    }
  }

  function save(id: string): void {
    setDraft(id, inputValue.value, [...pendingFiles.value])
    writeStoredDrafts(drafts)
  }

  /** Moves the composer to another session: stores the current content and restores that session's draft. */
  function switchTo(id: string): void {
    if (id === ownerId.value) return
    save(ownerId.value)
    const leaving = ownerId.value
    ownerId.value = id
    if (leaving !== NEW_SESSION_DRAFT_ID && hasDraft(leaving)) markedIds.add(leaving)
    markedIds.delete(id)
    const draft = drafts[id]
    inputValue.value = draft?.text ?? ''
    pendingFiles.value = draft ? [...draft.files] : []
  }

  function clear(id: string): void {
    references.delete(id)
    markedIds.delete(id)
    if (!(id in drafts)) return
    delete drafts[id]
    writeStoredDrafts(drafts)
  }

  function consumeSentDraft(id: string, sentText: string, sentFiles: readonly File[], sentReference: ComposerReplyReference | null): void {
    const active = ownerId.value === id
    const draft = active ? { text: inputValue.value, files: pendingFiles.value } : drafts[id]
    if (draft) {
      const text = draft.text === sentText ? '' : draft.text
      const sent = new Set(sentFiles)
      const files = draft.files.filter(file => !sent.has(file))
      if (active) {
        inputValue.value = text
        pendingFiles.value = files
      }
      setDraft(id, text, files)
    }
    if (references.get(id) === sentReference) references.delete(id)
    if (!hasDraft(id)) markedIds.delete(id)
    writeStoredDrafts(drafts)
  }

  function hasDraft(id: string): boolean {
    const draft = drafts[id]
    return references.has(id) || (!!draft && isDraftContent(draft.text, draft.files))
  }

  function setReplyReference(reference: ComposerReplyReference | null): void {
    if (reference) references.set(ownerId.value, reference)
    else references.delete(ownerId.value)
  }

  /** Drops drafts of sessions that no longer exist. */
  function prune(validIds: Iterable<string>): void {
    const valid = new Set(validIds)
    let changed = false
    for (const id of new Set([...Object.keys(drafts), ...references.keys()])) {
      if (id === NEW_SESSION_DRAFT_ID || valid.has(id)) continue
      delete drafts[id]
      references.delete(id)
      markedIds.delete(id)
      changed = true
    }
    if (changed) writeStoredDrafts(drafts)
  }

  // The new-chat bucket has no sidebar row, so it never appears in the marked ids.
  const draftSessionIds = computed(() => [...markedIds].filter(id => id !== NEW_SESSION_DRAFT_ID && hasDraft(id)))

  watch([inputValue, pendingFiles], () => save(ownerId.value), { deep: true })

  return { drafts, ownerId, draftSessionIds, replyReference, setReplyReference, hasDraft, switchTo, clear, consumeSentDraft, prune }
}
