import type { MessagePlatformConfigInput } from '../api/messagePlatform'
import type { MessagePlatformConfig, MessagePlatformSpec } from '../types/settings'

export interface MessagePlatformForm {
  displayName: string
  isEnabled: boolean
  values: Record<string, string | boolean>
  clearSecrets: string[]
}

export function parsePlatformAuthConfig(raw?: string): Record<string, unknown> {
  try {
    const value = JSON.parse(raw || '{}')
    return value && typeof value === 'object' && !Array.isArray(value) ? value : {}
  } catch {
    return {}
  }
}

export function createPlatformForm(spec: MessagePlatformSpec, name: string, config?: MessagePlatformConfig): MessagePlatformForm {
  const stored = parsePlatformAuthConfig(config?.authConfigJson)
  const values: MessagePlatformForm['values'] = {}
  for (const field of spec.fields) {
    const value = field.secret ? '' : stored[field.key] ?? field.default
    values[field.key] = field.type === 'boolean'
      ? value === true
      : typeof value === 'string' || typeof value === 'number' ? String(value) : ''
  }
  return { displayName: config?.displayName ?? name, isEnabled: config?.isEnabled ?? true, values, clearSecrets: [] }
}

export function serializePlatformForm(
  spec: MessagePlatformSpec,
  form: MessagePlatformForm,
  configuredSecrets: readonly string[] = [],
): { payload: MessagePlatformConfigInput & { clearSecrets: string[] }; invalidField?: string } {
  const values: Record<string, string | boolean | number> = {}
  const clearSecrets: string[] = []
  let invalidField: string | undefined
  for (const field of spec.fields) {
    const raw = form.values[field.key]
    const value = typeof raw === 'string' ? raw.trim() : raw
    const clearing = field.secret && form.clearSecrets.includes(field.key) && !value
    if (clearing) clearSecrets.push(field.key)
    if (value === '' || value === undefined) {
      const retained = field.secret && !clearing && configuredSecrets.includes(field.key)
      if (field.required && !retained) invalidField ??= field.key
      continue
    }
    if (field.type === 'number') {
      if (/^-?\d+$/.test(String(value)) && Number.isSafeInteger(Number(value))) values[field.key] = Number(value)
      else invalidField ??= field.key
    } else {
      values[field.key] = value
    }
  }
  return {
    payload: { platform: spec.id, displayName: form.displayName.trim(), isEnabled: form.isEnabled, authConfigJson: JSON.stringify(values), clearSecrets },
    invalidField,
  }
}

export function getPlatformTransport(spec: MessagePlatformSpec, connectionMode?: unknown) {
  return spec.id === 'feishu' && connectionMode === 'webhook' ? 'webhook' : spec.transport
}

export function getPlatformWebhookUrl(spec: MessagePlatformSpec, origin: string, connectionMode?: unknown): string {
  return spec.webhookPath && getPlatformTransport(spec, connectionMode) === 'webhook'
    ? new URL(spec.webhookPath, origin).href
    : ''
}

const searchAliases: Record<string, string> = {
  feishu: 'lark',
  dingtalk: 'ding ding',
  wecom: '企微 企业微信 wechat work',
  wecom_callback: '企微 企业微信 wechat work',
  weixin: 'wx wechat ilink',
  qqbot: 'qq',
  yuanbao: 'tencent 元宝',
  teams: 'msteams microsoft',
  homeassistant: 'ha',
}

export function matchesPlatformSearch(spec: MessagePlatformSpec, query: string, localizedText: readonly string[]) {
  const searchable = [spec.id, spec.name, spec.description, searchAliases[spec.id], ...localizedText].join(' ').toLowerCase()
  return query.trim().toLowerCase().split(/\s+/).every(term => searchable.includes(term))
}

export function platformRequestError(error: unknown, fallback: string): string {
  const response = error as { response?: { data?: { error?: unknown } } } | undefined
  const message = response?.response?.data?.error
  return typeof message === 'string' && message ? message : fallback
}
