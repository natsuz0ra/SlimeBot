<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { Bot, Check, ChevronLeft, ChevronRight, ChevronUp, Search, Star } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import type { SelectOption } from '@/components/ui/AppSelect.vue'
import ProviderIcon from '@/components/ui/ProviderIcon.vue'
import ToggleSwitch from '@/components/ui/ToggleSwitch.vue'
import type { ApprovalMode } from '@/types/settings'
import { isACPEngine } from '@/utils/acp'
import { getApprovalModeLabelKey, getApprovalModeOptions, getApprovalModeTone } from '@/utils/approvalMode'
import {
  defaultComposerModelFilter,
  FAVORITES_FILTER,
  filterComposerModels,
  formatComposerModelShortcut,
  groupComposerModels,
  readFavoriteModelIds,
  resolveComposerModelShortcut,
  saveFavoriteModelIds,
  toggleFavoriteModelId,
} from '@/utils/composerModelMenu'
import { detectMacPlatform } from '@/utils/shortcuts'

const props = defineProps<{
  id: string
  open: boolean
  trigger: HTMLElement | null
  modelSelectOptions: SelectOption[]
  selectedModelId: string
  currentModelLabel: string
  thinkingSelectOptions: SelectOption[]
  selectedThinkingLevel: string
  currentThinkingLabel: string
  subagentModelSelectOptions: SelectOption[]
  selectedSubagentModelId: string
  externalEngine?: boolean
  planMode: boolean
  approvalMode: ApprovalMode
}>()

const emit = defineEmits<{
  close: []
  modelChange: [id: string]
  thinkingChange: [level: string]
  subagentModelChange: [id: string]
  planToggle: []
  approvalModeChange: [mode: ApprovalMode]
}>()

const { t } = useI18n()
const isMac = detectMacPlatform()
const panel = ref<HTMLElement | null>(null)
const searchInput = ref<HTMLInputElement | null>(null)
const modelList = ref<HTMLElement | null>(null)
const approvalTrigger = ref<HTMLButtonElement | null>(null)
const subagentTrigger = ref<HTMLButtonElement | null>(null)
const subagentBack = ref<HTMLButtonElement | null>(null)
const search = ref('')
const activeFilter = ref(FAVORITES_FILTER)
const favoriteIds = ref(readFavoriteModelIds() ?? [])
const favorites = computed(() => new Set(favoriteIds.value))
const groups = computed(() => groupComposerModels(props.modelSelectOptions, {
  local: t('acpLocalGroup'),
  external: t('acpModelGroup'),
}))
const visibleModels = computed(() => filterComposerModels(groups.value, activeFilter.value, favorites.value, search.value))
const canSelectSubagent = computed(() => !props.externalEngine && props.subagentModelSelectOptions.length > 1)
const currentSubagentLabel = computed(() => props.subagentModelSelectOptions.find(option => option.value === props.selectedSubagentModelId)?.label || props.selectedSubagentModelId)
const subagentOpen = ref(false)
const approvalOpen = ref(false)
const approvalModeOptions = getApprovalModeOptions()
const currentApprovalModeLabel = computed(() => t(getApprovalModeLabelKey(props.approvalMode)))
const currentApprovalModeTone = computed(() => getApprovalModeTone(props.approvalMode))
const approvalHelp = ref<{ id: string; text: string; style: Record<string, string> }>()
const panelStyle = ref({ left: '8px', top: '8px' })
const viewportMargin = 8

function positionPanel() {
  if (!props.trigger || !panel.value) return
  const anchor = props.trigger.getBoundingClientRect()
  const { width, height } = panel.value.getBoundingClientRect()
  const above = anchor.top - height - 6
  const below = anchor.bottom + 6
  const maxTop = window.innerHeight - height - viewportMargin
  const top = above < viewportMargin && below <= maxTop ? below : above
  panelStyle.value = {
    left: `${Math.max(viewportMargin, Math.min(anchor.right - width, window.innerWidth - width - viewportMargin))}px`,
    top: `${Math.max(viewportMargin, Math.min(top, maxTop))}px`,
  }
}

function chooseFilter(filter: string) {
  activeFilter.value = filter
  search.value = ''
}

function toggleFavorite(id: string) {
  const removingFromFavorites = !search.value.trim() && activeFilter.value === FAVORITES_FILTER && favorites.value.has(id)
  favoriteIds.value = toggleFavoriteModelId(favoriteIds.value, id)
  saveFavoriteModelIds(favoriteIds.value)
  if (removingFromFavorites) searchInput.value?.focus({ preventScroll: true })
}

function closeMenu(restoreFocus = false) {
  emit('close')
  if (restoreFocus) props.trigger?.focus({ preventScroll: true })
}

function selectModel(id: string) {
  emit('modelChange', id)
  closeMenu(true)
}

function selectThinking(level: string) {
  emit('thinkingChange', level)
  closeMenu(true)
}

function selectSubagent(id: string) {
  emit('subagentModelChange', id)
  closeMenu(true)
}

function selectApprovalMode(mode: ApprovalMode) {
  emit('approvalModeChange', mode)
  closeMenu(true)
}

function toggleApproval() {
  approvalOpen.value = !approvalOpen.value
  approvalHelp.value = undefined
}

function openSubagent() {
  subagentOpen.value = true
  void nextTick(() => subagentBack.value?.focus({ preventScroll: true }))
}

function closeSubagent() {
  subagentOpen.value = false
  void nextTick(() => subagentTrigger.value?.focus({ preventScroll: true }))
}

function showApprovalHelp(event: MouseEvent | FocusEvent, mode: ApprovalMode, text: string) {
  const anchor = (event.currentTarget as HTMLElement).getBoundingClientRect()
  const width = Math.min(260, window.innerWidth - viewportMargin * 2)
  const left = Math.max(viewportMargin, Math.min(anchor.right - width, window.innerWidth - width - viewportMargin))
  const style: Record<string, string> = { left: `${left}px`, width: `${width}px` }
  if (anchor.top >= window.innerHeight / 2) style.bottom = `${window.innerHeight - anchor.top + 6}px`
  else style.top = `${anchor.bottom + 6}px`
  approvalHelp.value = { id: `${props.id}-approval-help-${mode}`, text, style }
}

function onOutsideInteraction(event: PointerEvent | FocusEvent) {
  const target = event.target as Node
  if (!panel.value?.contains(target) && !props.trigger?.contains(target)) closeMenu()
}

function onKeyDown(event: KeyboardEvent) {
  if (event.defaultPrevented || event.isComposing || event.keyCode === 229) return
  if (event.key === 'Escape') {
    event.preventDefault()
    event.stopPropagation()
    if (approvalOpen.value) {
      toggleApproval()
      approvalTrigger.value?.focus({ preventScroll: true })
    } else if (subagentOpen.value) {
      closeSubagent()
    } else {
      closeMenu(true)
    }
    return
  }
  const index = resolveComposerModelShortcut(event, isMac)
  const option = index === undefined ? undefined : visibleModels.value[index]
  if (!option) return
  event.preventDefault()
  event.stopPropagation()
  selectModel(option.value)
}

function onGeometryChange(event: Event) {
  approvalHelp.value = undefined
  if (event.target instanceof Node && panel.value?.contains(event.target)) return
  positionPanel()
}

watch([activeFilter, search], () => {
  if (modelList.value) modelList.value.scrollTop = 0
}, { flush: 'post' })

watch(groups, (nextGroups) => {
  if (activeFilter.value !== FAVORITES_FILTER && !nextGroups.some(group => group.key === activeFilter.value)) {
    activeFilter.value = defaultComposerModelFilter(nextGroups, props.selectedModelId, favorites.value)
  }
})

watch(canSelectSubagent, (canSelect) => {
  if (!canSelect) subagentOpen.value = false
})

watch([() => props.open, panel], ([open, element], _, onCleanup) => {
  if (!open || !element) return
  activeFilter.value = defaultComposerModelFilter(groups.value, props.selectedModelId, favorites.value)
  search.value = ''
  subagentOpen.value = false
  approvalOpen.value = false
  approvalHelp.value = undefined
  positionPanel()
  searchInput.value?.focus({ preventScroll: true })

  const observer = new ResizeObserver(positionPanel)
  observer.observe(element)
  if (props.trigger) observer.observe(props.trigger)
  document.addEventListener('pointerdown', onOutsideInteraction, true)
  document.addEventListener('focusin', onOutsideInteraction)
  document.addEventListener('keydown', onKeyDown, true)
  window.addEventListener('resize', onGeometryChange)
  window.addEventListener('scroll', onGeometryChange, true)
  onCleanup(() => {
    observer.disconnect()
    document.removeEventListener('pointerdown', onOutsideInteraction, true)
    document.removeEventListener('focusin', onOutsideInteraction)
    document.removeEventListener('keydown', onKeyDown, true)
    window.removeEventListener('resize', onGeometryChange)
    window.removeEventListener('scroll', onGeometryChange, true)
  })
}, { flush: 'post' })
</script>

<template>
  <Teleport to="body">
    <Transition name="composer-model-popover">
      <section
        v-if="open"
        :id="id"
        ref="panel"
        class="composer-settings-panel composer-model-menu"
        :style="panelStyle"
        role="dialog"
        :aria-label="t('model')"
      >
        <div class="composer-model-grid">
          <div class="provider-rail sb-scrollbar" role="group" :aria-label="t('modelProviders')">
            <button
              type="button"
              class="provider-tab"
              :title="t('favoriteModels')"
              :aria-label="t('favoriteModels')"
              :aria-pressed="activeFilter === FAVORITES_FILTER"
              @click="chooseFilter(FAVORITES_FILTER)"
            >
              <Star :size="17" aria-hidden="true" />
            </button>
            <div v-if="groups.length" class="provider-divider" />
            <button
              v-for="group in groups"
              :key="group.key"
              type="button"
              class="provider-tab"
              :title="group.label"
              :aria-label="group.label"
              :aria-pressed="activeFilter === group.key"
              @click="chooseFilter(group.key)"
            >
              <Bot v-if="group.external" :size="18" aria-hidden="true" />
              <ProviderIcon v-else :icon="group.icon" :protocol="group.protocol" :size="18" />
            </button>
          </div>

          <div class="model-column">
            <label class="model-search">
              <Search :size="15" aria-hidden="true" />
              <input
                ref="searchInput"
                v-model="search"
                type="search"
                :aria-label="t('searchModelsPlaceholder')"
                :placeholder="t('searchModelsPlaceholder')"
              />
            </label>
            <div ref="modelList" class="model-list sb-scrollbar" role="group" :aria-label="t('model')">
              <p v-if="!visibleModels.length" class="menu-status" role="status">
                {{ !search.trim() && activeFilter === FAVORITES_FILTER ? t('noFavoriteModels') : t('noMatchingModels') }}
              </p>
              <div
                v-for="(option, index) in visibleModels"
                :key="option.value"
                class="model-row"
                :class="{ 'model-row-selected': option.value === selectedModelId }"
              >
                <button
                  type="button"
                  class="menu-option model-option"
                  :title="option.label"
                  :aria-pressed="option.value === selectedModelId"
                  :aria-keyshortcuts="index < 9 ? `${isMac ? 'Meta' : 'Control'}+${index + 1}` : undefined"
                  @click="selectModel(option.value)"
                >
                  <ProviderIcon :icon="option.icon || option.groupIcon" :protocol="option.providerProtocol" :size="16" />
                  <span class="min-w-0 flex-1 truncate">{{ option.label }}</span>
                  <span v-if="isACPEngine(option.value)" class="acp-pill">{{ t('acpEnginePill') }}</span>
                  <Check v-if="option.value === selectedModelId" :size="14" class="option-check" aria-hidden="true" />
                  <kbd v-if="index < 9" aria-hidden="true">{{ formatComposerModelShortcut(index, isMac) }}</kbd>
                </button>
                <button
                  type="button"
                  class="favorite-toggle"
                  :aria-pressed="favorites.has(option.value)"
                  :aria-label="t(favorites.has(option.value) ? 'removeFavoriteModel' : 'addFavoriteModel', { model: option.label })"
                  :title="t(favorites.has(option.value) ? 'removeFavoriteModel' : 'addFavoriteModel', { model: option.label })"
                  @click.stop="toggleFavorite(option.value)"
                >
                  <Star :size="14" aria-hidden="true" />
                </button>
              </div>
            </div>
          </div>

          <section class="turn-options" :aria-label="t('thinkingStrength')">
            <template v-if="subagentOpen && canSelectSubagent">
              <button ref="subagentBack" type="button" class="menu-option turn-header" @click="closeSubagent">
                <ChevronLeft :size="15" aria-hidden="true" />
                <span class="truncate">{{ t('subagentModelLabel') }}</span>
              </button>
              <div class="turn-options-list sb-scrollbar" role="group" :aria-label="t('subagentModelLabel')">
                <template v-for="(option, index) in subagentModelSelectOptions" :key="option.value">
                  <div v-if="option.group && subagentModelSelectOptions[index - 1]?.group !== option.group" class="subagent-group" :title="option.group">
                    <ProviderIcon :icon="option.groupIcon" :protocol="option.providerProtocol" :size="14" />
                    <span class="truncate">{{ option.group }}</span>
                  </div>
                  <button
                    type="button"
                    class="menu-option"
                    :aria-pressed="option.value === selectedSubagentModelId"
                    :title="option.label"
                    @click="selectSubagent(option.value)"
                  >
                    <span class="min-w-0 flex-1 truncate">{{ option.label }}</span>
                    <Check v-if="option.value === selectedSubagentModelId" :size="14" class="option-check" aria-hidden="true" />
                  </button>
                </template>
              </div>
            </template>
            <template v-else>
              <header class="turn-header">
                <span>{{ t('thinkingStrength') }}</span>
                <span class="turn-model-label truncate" :title="currentModelLabel">{{ currentModelLabel }}</span>
              </header>
              <div class="turn-options-list sb-scrollbar">
                <template v-if="!externalEngine && thinkingSelectOptions.length">
                  <button
                    v-for="option in thinkingSelectOptions"
                    :key="option.value"
                    type="button"
                    class="menu-option"
                    :aria-pressed="option.value === selectedThinkingLevel"
                    @click="selectThinking(option.value)"
                  >
                    <span class="min-w-0 flex-1 truncate">{{ option.label }}</span>
                    <Check v-if="option.value === selectedThinkingLevel" :size="14" class="option-check" aria-hidden="true" />
                  </button>
                </template>
                <p v-else class="menu-status">{{ currentThinkingLabel }}</p>
                <div v-if="canSelectSubagent" class="subagent-section">
                  <button ref="subagentTrigger" type="button" class="menu-option subagent-trigger" @click="openSubagent">
                    <span class="min-w-0 flex flex-1 flex-col">
                      <span class="truncate">{{ t('subagentModelLabel') }}</span>
                      <span class="subagent-label truncate" :title="currentSubagentLabel">{{ currentSubagentLabel }}</span>
                    </span>
                    <ChevronRight :size="14" aria-hidden="true" />
                  </button>
                </div>
              </div>
            </template>
          </section>
        </div>

        <footer class="model-menu-footer">
          <div class="plan-control">
            <ToggleSwitch
              :id="`${id}-plan`"
              :model-value="planMode"
              role="switch"
              :aria-checked="planMode"
              @update:model-value="emit('planToggle')"
            />
            <label class="truncate" :for="`${id}-plan`">{{ t('planModeLabel') }}</label>
          </div>
          <button
            ref="approvalTrigger"
            type="button"
            class="approval-trigger menu-option"
            :class="`approval-tone-${currentApprovalModeTone}`"
            :aria-label="`${t('approvalMode')} · ${currentApprovalModeLabel}`"
            :aria-expanded="approvalOpen"
            :aria-controls="approvalOpen ? `${id}-approval` : undefined"
            @click="toggleApproval"
          >
            <span class="approval-dot" aria-hidden="true" />
            <span class="truncate">{{ currentApprovalModeLabel }}</span>
            <ChevronUp :size="14" aria-hidden="true" />
          </button>
          <div v-if="approvalOpen" :id="`${id}-approval`" class="approval-picker sb-scrollbar" role="group" :aria-label="t('approvalMode')">
            <div v-for="option in approvalModeOptions" :key="option.value" class="approval-row" :class="`approval-tone-${option.tone}`">
              <button
                type="button"
                class="menu-option"
                :aria-pressed="option.value === approvalMode"
                @click="selectApprovalMode(option.value)"
              >
                <span class="approval-dot" aria-hidden="true" />
                <span class="min-w-0 flex-1 truncate">{{ t(option.labelKey) }}</span>
                <Check v-if="option.value === approvalMode" :size="14" class="option-check" aria-hidden="true" />
              </button>
              <span
                class="approval-help"
                tabindex="0"
                :aria-label="t(option.descriptionKey)"
                :aria-describedby="approvalHelp?.id === `${id}-approval-help-${option.value}` ? approvalHelp.id : undefined"
                @mouseenter="showApprovalHelp($event, option.value, t(option.descriptionKey))"
                @mouseleave="approvalHelp = undefined"
                @focus="showApprovalHelp($event, option.value, t(option.descriptionKey))"
                @blur="approvalHelp = undefined"
              >?</span>
            </div>
          </div>
        </footer>
      </section>
    </Transition>
    <div v-if="open && approvalHelp" :id="approvalHelp.id" class="approval-tooltip" role="tooltip" :style="approvalHelp.style">
      {{ approvalHelp.text }}
    </div>
  </Teleport>
</template>

<style scoped>
.composer-model-menu {
  --footer-height: 44px;
  --body-height: 308px;
  position: fixed;
  z-index: 9999;
  width: 480px;
  max-width: calc(100vw - 16px);
  background: var(--glass-composer-menu);
  backdrop-filter: var(--glass-blur-l3);
  border: 1px solid var(--border-default);
  border-radius: 12px;
  box-shadow: var(--glass-rim-strong), var(--glass-shadow);
  color: var(--text-primary);
  font-size: 12px;
}

.composer-model-grid {
  display: grid;
  grid-template-columns: 44px minmax(0, 1fr) 172px;
  height: min(var(--body-height), max(0px, calc(100dvh - var(--footer-height) - 18px)));
  border-radius: inherit;
}

.provider-rail, .model-list, .turn-options-list, .approval-picker {
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.provider-rail {
  display: flex;
  flex-direction: column;
  gap: 3px;
  padding: 6px 5px;
  border-right: 1px solid var(--border-subtle);
  border-top-left-radius: inherit;
  background: var(--bg-hover);
}

.provider-tab {
  position: relative;
  display: grid;
  flex: 0 0 32px;
  place-items: center;
  border-radius: 7px;
  color: var(--text-secondary);
  cursor: pointer;
}

.provider-tab:hover, .menu-option:hover, .favorite-toggle:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.provider-tab[aria-pressed='true'] {
  background: var(--primary-alpha-10);
  color: var(--sb-brand);
}

.provider-tab[aria-pressed='true']::after {
  position: absolute;
  inset: 7px 0 7px auto;
  width: 2px;
  border-radius: 2px;
  background: var(--sb-brand);
  content: '';
}

.provider-divider {
  flex: 0 0 1px;
  margin: 2px 3px;
  background: var(--border-subtle);
}

.model-column, .turn-options {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
}

.model-search, .turn-header {
  display: flex;
  flex: 0 0 38px;
  align-items: center;
  gap: 7px;
  min-width: 0;
  padding: 0 10px;
  border-bottom: 1px solid var(--border-subtle);
}

.model-search {
  color: var(--text-muted);
  transition: border-color 120ms ease;
  cursor: text;
}

.model-search:focus-within {
  border-color: var(--sb-brand);
  color: var(--text-secondary);
}

.model-search input {
  min-width: 0;
  width: 100%;
  color: var(--text-primary);
  outline: none;
}

.model-search input::placeholder { color: var(--text-muted); }
.model-list, .turn-options-list { padding: 4px; }
.model-list { max-height: 272px; }

.model-row, .approval-row {
  display: flex;
  align-items: center;
  border-radius: 7px;
}

.menu-option, .favorite-toggle {
  display: flex;
  align-items: center;
  justify-content: flex-start;
  gap: 6px;
  min-width: 0;
  min-height: 28px;
  width: 100%;
  padding: 3px 7px;
  border-radius: 7px;
  color: var(--text-secondary);
  text-align: left;
  cursor: pointer;
}

.menu-option > svg, .model-search > svg { flex-shrink: 0; }
.model-option { min-height: 31px; }
.model-row-selected, .turn-options-list .menu-option[aria-pressed='true'] { background: var(--primary-alpha-10); }
.menu-option[aria-pressed='true'] { color: var(--text-primary); }
.option-check { color: var(--sb-brand); }

.favorite-toggle {
  flex: 0 0 25px;
  justify-content: center;
  min-height: 25px;
  padding: 0;
  margin-right: 2px;
  opacity: 0;
}

.model-row:hover .favorite-toggle, .model-row:focus-within .favorite-toggle,
.favorite-toggle[aria-pressed='true'] { opacity: 1; }
.favorite-toggle[aria-pressed='true'] { color: var(--sb-brand); }
.favorite-toggle[aria-pressed='true'] svg { fill: currentColor; }

@media (hover: none) {
  .favorite-toggle { opacity: 1; }
}

.acp-pill, kbd {
  flex: none;
  padding: 1px 4px;
  border: 1px solid var(--border-subtle);
  border-radius: 4px;
  font-size: 10px;
  line-height: 1.35;
}

.acp-pill { background: var(--primary-alpha-08); color: var(--sb-brand); }
kbd { color: var(--text-muted); }
.turn-options { border-left: 1px solid var(--border-subtle); }

.turn-header {
  font-weight: 600;
  color: var(--text-primary);
}

button.turn-header { border-radius: 0; padding: 0 10px; }
.turn-header > :first-child { flex-shrink: 0; }
.turn-model-label, .subagent-label, .menu-status, .subagent-group { color: var(--text-muted); }
.turn-model-label, .subagent-label { font-size: 11px; font-weight: 400; }
.turn-model-label { margin-left: auto; }
.menu-status { padding: 7px; }

.subagent-section {
  margin-top: 4px;
  padding-top: 4px;
  border-top: 1px solid var(--border-subtle);
}

.subagent-trigger { min-height: 38px; }
.subagent-group { display: flex; align-items: center; gap: 5px; padding: 6px 7px 2px; font-size: 11px; }

.model-menu-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  height: var(--footer-height);
  padding: 0 8px 0 10px;
  border-top: 1px solid var(--border-subtle);
}

.plan-control { display: flex; align-items: center; gap: 7px; min-width: 0; }
.plan-control label { color: var(--text-secondary); cursor: pointer; }
.approval-trigger { width: auto; min-height: 30px; font-weight: 600; color: var(--approval-color); }
.approval-trigger:hover { color: var(--approval-color); }
.approval-trigger[aria-expanded='true'] { background: var(--approval-bg); }
.approval-tone-safe { --approval-color: var(--tool-success-text); --approval-dot: var(--tool-success-dot); --approval-bg: var(--tool-success-bg); }
.approval-tone-review { --approval-color: light-dark(var(--color-warning), #fbbf24); --approval-dot: var(--approval-color); --approval-bg: var(--warning-alpha-12); }
.approval-tone-auto { --approval-color: var(--tool-error-text); --approval-dot: var(--tool-error-dot); --approval-bg: var(--tool-error-bg); }

.approval-dot {
  width: 7px;
  height: 7px;
  flex-shrink: 0;
  margin: 0 3px;
  border-radius: 50%;
  background: var(--approval-dot);
  box-shadow: 0 0 0 3px var(--approval-bg);
}

.approval-picker {
  position: absolute;
  right: 7px;
  bottom: calc(var(--footer-height) + 3px);
  width: min(228px, calc(100% - 14px));
  max-height: calc(100% - var(--footer-height) - 10px);
  padding: 4px;
  border: 1px solid var(--menu-border);
  border-radius: 9px;
  background: var(--menu-bg);
  box-shadow: var(--menu-shadow);
}

.approval-row .menu-option[aria-pressed='true'] { background: var(--approval-bg); color: var(--approval-color); }
.approval-row .option-check { color: var(--approval-color); }

.approval-help {
  display: grid;
  flex: 0 0 16px;
  place-items: center;
  height: 16px;
  margin: 0 6px;
  border-radius: 50%;
  background: var(--approval-bg);
  color: var(--approval-color);
  font-size: 10px;
  font-weight: 700;
  cursor: help;
}

.approval-tooltip {
  position: fixed;
  z-index: 10000;
  padding: 8px 10px;
  border-radius: 8px;
  background: var(--menu-bg);
  border: 1px solid var(--menu-border);
  box-shadow: var(--menu-shadow);
  color: var(--text-primary);
  font-size: 12px;
  pointer-events: none;
}

.composer-model-menu :is(button, .approval-help):focus-visible {
  outline: 1px solid var(--sb-brand);
  outline-offset: -1px;
}

.composer-model-popover-enter-active, .composer-model-popover-leave-active { transition: opacity 120ms ease; }
.composer-model-popover-enter-from, .composer-model-popover-leave-to { opacity: 0; }
.composer-model-popover-leave-active { pointer-events: none; }

@media (max-width: 559px) {
  .composer-model-menu { --body-height: 394px; }
  .composer-model-grid {
    grid-template-columns: 44px minmax(0, 1fr);
    grid-template-rows: minmax(0, 1fr) minmax(0, 0.8fr);
  }
  .provider-rail { grid-row: 1 / span 2; }
  .turn-options { border-top: 1px solid var(--border-subtle); border-left: 0; }
}

@media (prefers-reduced-motion: reduce) {
  .composer-model-popover-enter-active, .composer-model-popover-leave-active, .model-search { transition: none; }
}
</style>
