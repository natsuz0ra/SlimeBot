import type { SelectOption } from '../components/ui/AppSelect.vue'
import { isACPEngine } from './acp'
import { formatShortcutKeys, type ShortcutEventLike } from './shortcuts'

export const FAVORITE_MODEL_IDS_KEY = 'slimebot:favoriteModelIds'
export const FAVORITES_FILTER = 'favorites'

export interface ComposerModelGroup {
  key: string
  label: string
  icon?: string
  protocol?: SelectOption['providerProtocol']
  external: boolean
  models: SelectOption[]
}

export function groupComposerModels(
  options: readonly SelectOption[],
  labels: { local: string; external: string },
): ComposerModelGroup[] {
  const groups = new Map<string, ComposerModelGroup>()
  for (const option of options) {
    const external = isACPEngine(option.value)
    const provider = option.group || option.providerProtocol || ''
    const key = external ? 'acp' : `provider:${provider}`
    const icon = option.groupIcon || option.icon
    let group = groups.get(key)
    if (!group) {
      group = {
        key,
        label: option.group || (external ? labels.external : provider || labels.local),
        icon,
        protocol: option.providerProtocol,
        external,
        models: [],
      }
      groups.set(key, group)
    }
    group.icon ||= icon
    group.protocol ||= option.providerProtocol
    group.models.push(option)
  }
  return [...groups.values()]
}

export function defaultComposerModelFilter(
  groups: readonly ComposerModelGroup[],
  selectedId: string,
  favoriteIds: ReadonlySet<string>,
): string {
  const selectedGroup = groups.find(group => group.models.some(option => option.value === selectedId))
  if (selectedGroup) return selectedGroup.key
  if (groups.some(group => group.models.some(option => favoriteIds.has(option.value)))) return FAVORITES_FILTER
  return groups[0]?.key ?? FAVORITES_FILTER
}

export function filterComposerModels(
  groups: readonly ComposerModelGroup[],
  filter: string,
  favoriteIds: ReadonlySet<string>,
  search: string,
): SelectOption[] {
  const query = search.trim().toLowerCase()
  if (query) {
    return groups.flatMap(group => group.label.toLowerCase().includes(query)
      ? group.models
      : group.models.filter(option => option.label.toLowerCase().includes(query)))
  }
  if (filter === FAVORITES_FILTER) {
    return groups.flatMap(group => group.models.filter(option => favoriteIds.has(option.value)))
  }
  return groups.find(group => group.key === filter)?.models ?? []
}

function normalizeFavoriteModelIds(ids: readonly unknown[]): string[] {
  return [...new Set(ids.filter((id): id is string => typeof id === 'string' && !!id.trim()))]
}

export function readFavoriteModelIds(storage?: Pick<Storage, 'getItem'>): string[] | undefined {
  try {
    const source = storage ?? globalThis.localStorage
    if (!source) return undefined
    const ids: unknown = JSON.parse(source.getItem(FAVORITE_MODEL_IDS_KEY) ?? '[]')
    return Array.isArray(ids) ? normalizeFavoriteModelIds(ids) : []
  } catch {
    return undefined
  }
}

export function saveFavoriteModelIds(ids: readonly string[], storage?: Pick<Storage, 'setItem'>): void {
  try {
    const target = storage ?? globalThis.localStorage
    target?.setItem(FAVORITE_MODEL_IDS_KEY, JSON.stringify(normalizeFavoriteModelIds(ids)))
  } catch {
    // Favorites remain available in memory when storage is unavailable.
  }
}

export function toggleFavoriteModelId(ids: readonly string[], id: string): string[] {
  const favorites = new Set(normalizeFavoriteModelIds(ids))
  if (id.trim() && !favorites.delete(id)) favorites.add(id)
  return [...favorites]
}

export function formatComposerModelShortcut(index: number, isMac: boolean): string {
  if (!Number.isInteger(index) || index < 0 || index >= 9) return ''
  const number = index + 1
  return formatShortcutKeys(isMac, { mac: `⌘${number}`, other: `Ctrl+${number}` })
}

export function resolveComposerModelShortcut(event: ShortcutEventLike, isMac: boolean): number | undefined {
  if (event.isComposing || event.keyCode === 229 || event.altKey || event.shiftKey) return undefined
  const modifier = isMac ? event.metaKey && !event.ctrlKey : event.ctrlKey && !event.metaKey
  if (modifier && /^[1-9]$/.test(event.key)) return Number(event.key) - 1
}

export function composerModelTriggerLabels({
  modelLabel,
  fallbackLabel,
  selectedThinkingLevel,
  selectedThinkingLabel,
  thinkingStatus,
  unsupportedThinkingLabel,
  externalEngine,
}: {
  modelLabel: string
  fallbackLabel: string
  selectedThinkingLevel: string
  selectedThinkingLabel?: string
  thinkingStatus?: string
  unsupportedThinkingLabel: string
  externalEngine?: boolean
}): { model: string; thinking: string } {
  let thinking = ''
  if (!externalEngine && thinkingStatus !== unsupportedThinkingLabel) {
    thinking = thinkingStatus || (selectedThinkingLevel !== 'off' ? selectedThinkingLabel || selectedThinkingLevel : '')
  }
  return { model: modelLabel || fallbackLabel, thinking }
}
