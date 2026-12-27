import type { UpdateCheckResult, UpdateJobStatus, UpdatePhase } from '@/types/update'

export type UpdateTone = 'neutral' | 'info' | 'success' | 'danger'

const phases = new Set<UpdatePhase>([
  'idle',
  'checking',
  'downloading',
  'installing',
  'restarting',
  'ready',
  'succeeded',
  'failed',
])

export function normalizeUpdatePhase(value: unknown): UpdatePhase {
  return typeof value === 'string' && phases.has(value as UpdatePhase) ? value as UpdatePhase : 'idle'
}

export function normalizeUpdateCheck(payload: Partial<UpdateCheckResult> | null | undefined): UpdateCheckResult {
  return {
    current: payload?.current || '',
    latest: payload?.latest || '',
    updateAvailable: Boolean(payload?.updateAvailable),
    canApply: Boolean(payload?.canApply),
    reason: payload?.reason || '',
    releaseName: payload?.releaseName || '',
    releaseNotes: payload?.releaseNotes || '',
    releaseUrl: payload?.releaseUrl || '',
    publishedAt: payload?.publishedAt || '',
    assetName: payload?.assetName || '',
    manualHint: payload?.manualHint || '',
  }
}

export function normalizeUpdateJob(payload: Partial<UpdateJobStatus> | null | undefined): UpdateJobStatus {
  const downloadedBytes = normalizeNonNegativeNumber(payload?.downloadedBytes)
  const totalBytes = normalizeNonNegativeNumber(payload?.totalBytes)
  const progressPercent = Math.min(100, Math.max(0, Math.trunc(normalizeNonNegativeNumber(payload?.progressPercent))))
  return {
    phase: normalizeUpdatePhase(payload?.phase),
    current: payload?.current || '',
    target: payload?.target || '',
    message: payload?.message || '',
    error: payload?.error || '',
    manualHint: payload?.manualHint || '',
    downloadedBytes,
    totalBytes,
    progressPercent,
    updatedAt: payload?.updatedAt || '',
  }
}

function normalizeNonNegativeNumber(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : 0
}

export function isUpdateJobActive(phase: UpdatePhase): boolean {
  return phase === 'checking' || phase === 'downloading' || phase === 'installing' || phase === 'restarting'
}

export function quickUpdateAction(update: UpdateCheckResult | null, phase: UpdatePhase) {
  if (phase === 'installing' || phase === 'restarting') return 'none'
  if (update && !update.canApply) return 'settings'
  if (phase === 'ready') return 'install'
  if (phase === 'idle' && update?.updateAvailable) return 'download'
  return 'settings'
}

export function formatUpdateBytes(value: number): string {
  if (value < 1024) return `${value} B`
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KiB`
  return `${(value / 1024 / 1024).toFixed(1)} MiB`
}

export function updateJobStatusLabelKey(phase: UpdatePhase): string {
  if (phase === 'checking') return 'updateChecking'
  if (phase === 'downloading') return 'updateDownloading'
  if (phase === 'installing') return 'updateInstalling'
  if (phase === 'restarting') return 'updateRestarting'
  if (phase === 'ready') return 'updateReady'
  if (phase === 'succeeded') return 'updateSucceeded'
  if (phase === 'failed') return 'updateFailed'
  return ''
}

export function updateJobProgressPercent(job: UpdateJobStatus): number {
  if (job.phase === 'downloading') {
    return job.totalBytes > 0 ? job.progressPercent : 42
  }
  if (job.phase === 'installing' || job.phase === 'restarting' || job.phase === 'ready' || job.phase === 'succeeded' || job.phase === 'failed') {
    return 100
  }
  return 0
}

export function updatePhaseTone(phase: UpdatePhase): UpdateTone {
  if (phase === 'succeeded') return 'success'
  if (phase === 'failed') return 'danger'
  if (isUpdateJobActive(phase)) return 'info'
  return 'neutral'
}

function classifyReleaseNoteLanguage(text: string): 'zh' | 'en' | 'unknown' {
  const cjkCount = (text.match(/[\u4e00-\u9fff]/g) || []).length
  const latinWordCount = (text.match(/[A-Za-z]{2,}/g) || []).length
  if (cjkCount >= 6 && cjkCount * 2 >= latinWordCount) return 'zh'
  if (latinWordCount >= 4 && cjkCount === 0) return 'en'
  if (cjkCount > 0 && cjkCount >= latinWordCount) return 'zh'
  if (latinWordCount > 0 && cjkCount < 4) return 'en'
  return 'unknown'
}

function classifyReleaseHeading(headingText: string): 'zh' | 'en' | null {
  const normalized = headingText.trim().toLowerCase()
  if (/^(中文|简体中文|更新|更新内容|更新日志|新版特性|chinese|zh(?:-cn)?)$/i.test(normalized)) return 'zh'
  if (/^(english|update|updates|what'?s changed|changelog|release notes|en(?:-us)?)$/i.test(normalized)) return 'en'
  return null
}

/**
 * Extracts the release notes section matching the active UI locale ('zh' or 'en').
 * Supports explicit bilingual headings (e.g. `## English` / `## 中文`, `## Update` / `## 更新`)
 * as well as horizontal-rule separated bilingual sections (`---` / `------`).
 * Falls back to the full notes when the release is monolingual or cannot be split cleanly.
 */
export function selectLocalizedReleaseNotes(rawNotes: string, locale: string): string {
  const normalized = (rawNotes || '').replace(/\r\n/g, '\n').trim()
  if (!normalized) return ''
  const targetLang: 'zh' | 'en' = locale.toLowerCase().startsWith('zh') ? 'zh' : 'en'

  // 1. Explicit bilingual Markdown headings (## English / ## 中文, ## Update / ## 更新)
  const headingMatches = [...normalized.matchAll(/^#{1,3}\s+(.+)$/gm)]
  if (headingMatches.length >= 2) {
    const sections: Array<{ lang: 'zh' | 'en'; body: string }> = []
    for (let i = 0; i < headingMatches.length; i += 1) {
      const current = headingMatches[i]!
      const lang = classifyReleaseHeading(current[1] || '')
      if (!lang) continue
      const start = (current.index ?? 0) + current[0].length
      const end = i + 1 < headingMatches.length ? (headingMatches[i + 1]!.index ?? normalized.length) : normalized.length
      const body = normalized.slice(start, end).trim()
      if (body) sections.push({ lang, body })
    }
    const hasZh = sections.some((s) => s.lang === 'zh')
    const hasEn = sections.some((s) => s.lang === 'en')
    if (hasZh && hasEn) {
      const matched = sections.filter((s) => s.lang === targetLang).map((s) => s.body).join('\n\n').trim()
      if (matched) return matched
    }
  }

  // 2. Horizontal-rule separated bilingual blocks (---, ------, ***, ___)
  const hrParts = normalized
    .split(/\n[ \t]*(?:-{3,}|\*{3,}|_{3,})[ \t]*\n/)
    .map((part) => part.trim())
    .filter(Boolean)

  if (hrParts.length >= 2) {
    const classified = hrParts.map((part) => ({ part, lang: classifyReleaseNoteLanguage(part) }))
    const hasZh = classified.some((item) => item.lang === 'zh')
    const hasEn = classified.some((item) => item.lang === 'en')
    if (hasZh && hasEn) {
      const matched = classified
        .filter((item) => item.lang === targetLang)
        .map((item) => item.part)
        .join('\n\n')
        .trim()
      if (matched) return matched
    }
  }

  return normalized
}
