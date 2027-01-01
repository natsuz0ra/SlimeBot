export const SECRET_TOOL = 'request_secret'
export const MAX_SECRET_BYTES = 16 * 1024

export interface SecretField {
  name: string
  label: string
  placeholder: string
  sensitive: boolean
  required: boolean
}

export interface SecretRequest {
  label: string
  reason: string
  url?: string
  fields: SecretField[]
}

export function validateSecretRequestUrl(value: unknown): string | undefined {
  if (typeof value !== 'string') return
  const raw = value.trim()
  if (!/^https?:\/\/[^/?#]/i.test(raw) || /[\s\\]/u.test(raw)) return
  try {
    const url = new URL(raw)
    if (url.hostname && !url.username && !url.password && !raw.split('/')[2]?.includes('@')) return url.href
  } catch {
    // A malformed URL does not become a link.
  }
}

export function parseSecretRequest(params?: Record<string, unknown> | null): SecretRequest | null {
  if (!params || typeof params.label !== 'string' || typeof params.reason !== 'string') return null
  const label = params.label.trim()
  const reason = params.reason.trim()
  if (!label || !reason) return null
  const url = validateSecretRequestUrl(params.url)
  const placeholder = typeof params.placeholder === 'string' ? params.placeholder : ''
  if (params.fields === undefined) return { label, reason, url, fields: [{ name: 'value', label, placeholder, sensitive: true, required: true }] }
  let raw: unknown
  try {
    raw = typeof params.fields === 'string' ? JSON.parse(params.fields) : params.fields
  } catch {
    return null
  }
  if (!Array.isArray(raw) || raw.length < 1 || raw.length > 8) return null
  const fields: SecretField[] = []
  const names = new Set<string>()
  for (const field of raw) {
    if (!field || typeof field.name !== 'string' || !/^[a-zA-Z_][a-zA-Z0-9_-]{0,63}$/.test(field.name) ||
        names.has(field.name) || typeof field.label !== 'string' || !field.label.trim() ||
        (field.required != null && typeof field.required !== 'boolean') ||
        (field.sensitive != null && typeof field.sensitive !== 'boolean')) return null
    names.add(field.name)
    fields.push({
      name: field.name,
      label: field.label.trim(),
      placeholder: typeof field.placeholder === 'string' ? field.placeholder : '',
      sensitive: field.sensitive !== false,
      required: field.required !== false,
    })
  }
  return { label, reason, url, fields }
}

export type SecretValues = Record<string, string>

export function invalidSecretFieldIndex(fields: SecretField[], values: SecretValues): number {
  return fields.findIndex(field => {
    const value = values[field.name] ?? ''
    return value === '' ? field.required : !validSecretValue(value)
  })
}

const encoder = new TextEncoder()

export function validSecretValue(value: string): boolean {
  if (!value || value.length > MAX_SECRET_BYTES) return false
  const bytes = encoder.encode(value)
  const valid = bytes.length <= MAX_SECRET_BYTES
  bytes.fill(0)
  return valid
}

export function buildSecretSubmission(toolCallId: string, sessionId: string, values: SecretValues | null) {
  const secrets: Record<string, string> = Object.create(null)
  if (values !== null) {
    for (const [name, value] of Object.entries(values)) {
      if (value === '') continue
      const bytes = encoder.encode(value)
      try {
        // Go's []byte JSON decoder accepts base64 and produces a buffer we can wipe.
        secrets[name] = btoa(String.fromCharCode(...bytes))
      } finally {
        bytes.fill(0)
      }
    }
  }
  return { type: 'secret_submit', toolCallId, sessionId, approved: values !== null, secrets }
}

export type SecretDisplayStatus = 'saved' | 'declined' | 'timed_out' | 'cancelled' | 'failed'

export function getSecretDisplayStatus(status: string | undefined, metadata?: unknown): SecretDisplayStatus | undefined {
  if (status === 'completed') return 'saved'
  if (status === 'error') return 'failed'
  if (status !== 'rejected') return
  const reason = (metadata as { secretStatus?: unknown } | undefined)?.secretStatus
  return reason === 'timed_out' || reason === 'cancelled' ? reason : 'declined'
}
