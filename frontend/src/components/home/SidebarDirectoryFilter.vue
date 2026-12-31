<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useId } from 'vue'
import { Check, ChevronsUpDown, Folder, ListFilter, X } from 'lucide-vue-next'

export interface DirectoryFilterOption {
  value: string
  label: string
  path?: string
  count: number
  isAll?: boolean
}

const props = defineProps<{
  modelValue: string
  options: DirectoryFilterOption[]
  label: string
  clearLabel: string
}>()

const emit = defineEmits<{
  'update:modelValue': [value: string]
}>()

const open = ref(false)
const goUp = ref(false)
const triggerRef = ref<HTMLElement | null>(null)
const dropdownRef = ref<HTMLElement | null>(null)
const dropdownStyle = ref<Record<string, string>>({})
const listId = useId()

const selectedOption = computed(() => props.options.find(opt => opt.value === props.modelValue) ?? props.options[0])
const isFiltered = computed(() => props.modelValue !== 'all')

function calcDropdownStyle() {
  if (!triggerRef.value) return
  const rect = triggerRef.value.getBoundingClientRect()
  const spaceBelow = window.innerHeight - rect.bottom
  const spaceAbove = rect.top
  const minW = Math.max(rect.width, 204)
  const width = `${minW}px`
  const left = `${Math.max(8, Math.min(rect.left, window.innerWidth - minW - 8))}px`

  if (spaceBelow < 200 && spaceAbove > spaceBelow) {
    goUp.value = true
    dropdownStyle.value = {
      position: 'fixed',
      bottom: `${window.innerHeight - rect.top + 6}px`,
      left,
      minWidth: width,
      maxWidth: 'min(264px, calc(100vw - 16px))',
      maxHeight: `${Math.max(96, Math.min(300, spaceAbove - 14))}px`,
    }
  } else {
    goUp.value = false
    dropdownStyle.value = {
      position: 'fixed',
      top: `${rect.bottom + 6}px`,
      left,
      minWidth: width,
      maxWidth: 'min(264px, calc(100vw - 16px))',
      maxHeight: `${Math.max(96, Math.min(300, spaceBelow - 14))}px`,
    }
  }
}

async function openDropdown(fallbackIndex = 0) {
  calcDropdownStyle()
  open.value = true
  await nextTick()
  const selectedIndex = props.options.findIndex(option => option.value === props.modelValue)
  dropdownRef.value?.querySelectorAll<HTMLElement>('[role="option"]')[selectedIndex < 0 ? fallbackIndex : selectedIndex]?.focus()
}

function closeDropdown() {
  open.value = false
}

function toggle() {
  if (open.value) closeDropdown()
  else void openDropdown()
}

function select(value: string) {
  emit('update:modelValue', value)
  closeDropdown()
  triggerRef.value?.focus()
}

function clearFilter() {
  emit('update:modelValue', 'all')
  closeDropdown()
  triggerRef.value?.focus()
}

function onOptionKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' || event.key === 'Tab') {
    if (event.key === 'Escape') event.preventDefault()
    closeDropdown()
    triggerRef.value?.focus()
    return
  }
  if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return
  const items = Array.from(dropdownRef.value?.querySelectorAll<HTMLElement>('[role="option"]') ?? [])
  if (!items.length) return
  event.preventDefault()
  const index = items.indexOf(document.activeElement as HTMLElement)
  if (event.key === 'Home') items[0]?.focus()
  else if (event.key === 'End') items[items.length - 1]?.focus()
  else {
    const step = event.key === 'ArrowDown' ? 1 : -1
    items[Math.max(0, Math.min(items.length - 1, index + step))]?.focus()
  }
}

function onScroll(event: Event) {
  if (dropdownRef.value?.contains(event.target as Node)) return
  closeDropdown()
}

function onGlobalClick(event: MouseEvent) {
  const target = event.target as Node
  if (
    triggerRef.value && !triggerRef.value.contains(target) &&
    dropdownRef.value && !dropdownRef.value.contains(target)
  ) {
    closeDropdown()
  }
}

onMounted(() => {
  document.addEventListener('click', onGlobalClick, true)
  window.addEventListener('resize', closeDropdown)
  window.addEventListener('scroll', onScroll, true)
})

onUnmounted(() => {
  document.removeEventListener('click', onGlobalClick, true)
  window.removeEventListener('resize', closeDropdown)
  window.removeEventListener('scroll', onScroll, true)
})
</script>

<template>
  <div class="dir-filter-wrap" :class="{ 'dir-filter-wrap--active': isFiltered, 'dir-filter-wrap--open': open }">
    <button
      ref="triggerRef"
      type="button"
      class="dir-filter-trigger"
      :aria-label="`${label}: ${selectedOption?.label ?? ''}`"
      v-tooltip="{ text: selectedOption?.path || selectedOption?.label, truncate: !selectedOption?.path }"
      aria-haspopup="listbox"
      :aria-expanded="open"
      :aria-controls="open ? listId : undefined"
      @click.stop="toggle"
      @keydown.down.prevent="openDropdown()"
      @keydown.up.prevent="openDropdown(Math.max(0, options.length - 1))"
    >
      <component :is="isFiltered ? Folder : ListFilter" :size="14" :stroke-width="1.8" class="dir-filter-icon" aria-hidden="true" />
      <span class="dir-filter-label">{{ selectedOption?.label }}</span>
      <span v-if="isFiltered && selectedOption" class="dir-filter-count">{{ selectedOption.count }}</span>
      <ChevronsUpDown :size="13" :stroke-width="1.8" class="dir-filter-chevron" aria-hidden="true" />
    </button>

    <button
      v-if="isFiltered"
      type="button"
      class="dir-filter-clear"
      :aria-label="clearLabel"
      v-tooltip="clearLabel"
      @click.stop="clearFilter"
    >
      <X :size="12" :stroke-width="2" aria-hidden="true" />
    </button>

    <Teleport to="body">
      <Transition :name="goUp ? 'dir-filter-pop-up' : 'dir-filter-pop'">
        <div
          v-if="open"
          :id="listId"
          ref="dropdownRef"
          role="listbox"
          :aria-label="label"
          :style="dropdownStyle"
          class="dir-filter-menu top-menu-glass"
          @click.stop
          @keydown="onOptionKeydown"
        >
          <template v-for="(opt, index) in options" :key="opt.value">
            <div v-if="index === 1 && options[0]?.isAll" class="dir-filter-divider" />
            <button
              type="button"
              role="option"
              tabindex="-1"
              v-tooltip="{ text: opt.path || opt.label, truncate: !opt.path }"
              :aria-selected="opt.value === modelValue"
              class="dir-filter-option"
              :class="{ 'dir-filter-option--active': opt.value === modelValue }"
              @click="select(opt.value)"
            >
              <component :is="opt.isAll ? ListFilter : Folder" :size="14" :stroke-width="1.75" class="dir-filter-option-icon" aria-hidden="true" />
              <span class="dir-filter-option-label">{{ opt.label }}</span>
              <span class="dir-filter-option-count">{{ opt.count }}</span>
              <Check v-if="opt.value === modelValue" :size="13" :stroke-width="2.2" class="dir-filter-option-check" aria-hidden="true" />
            </button>
          </template>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<style scoped>
.dir-filter-wrap {
  display: flex;
  align-items: center;
  width: 100%;
  height: 30px;
  border-radius: 8px;
  background: var(--bg-hover);
  border: 1px solid transparent;
  transition: background 150ms ease, border-color 150ms ease, box-shadow 150ms ease;
}

.dir-filter-wrap:hover,
.dir-filter-wrap--open {
  background: var(--glass-card);
  border-color: var(--border-default);
}

.dir-filter-wrap--active {
  background: var(--primary-alpha-08);
  border-color: var(--primary-alpha-18);
}

.dir-filter-wrap--active:hover,
.dir-filter-wrap--active.dir-filter-wrap--open {
  background: var(--primary-alpha-10);
  border-color: var(--primary-alpha-25);
}

.dir-filter-trigger {
  flex: 1 1 auto;
  min-width: 0;
  height: 100%;
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 0 8px 0 9px;
  border-radius: 7px;
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  user-select: none;
  text-align: left;
}

.dir-filter-wrap:hover .dir-filter-trigger,
.dir-filter-wrap--open .dir-filter-trigger {
  color: var(--text-primary);
}

.dir-filter-wrap--active .dir-filter-trigger {
  color: var(--sb-brand);
}

.dir-filter-trigger:focus-visible,
.dir-filter-clear:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: -2px;
}

.dir-filter-icon {
  flex-shrink: 0;
  opacity: 0.78;
}

.dir-filter-wrap--active .dir-filter-icon {
  opacity: 1;
}

.dir-filter-label {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dir-filter-count {
  flex-shrink: 0;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  opacity: 0.75;
}

.dir-filter-chevron {
  flex-shrink: 0;
  opacity: 0.55;
  transition: opacity 150ms ease;
}

.dir-filter-wrap:hover .dir-filter-chevron,
.dir-filter-wrap--open .dir-filter-chevron {
  opacity: 0.9;
}

.dir-filter-clear {
  flex-shrink: 0;
  width: 22px;
  height: 22px;
  margin-right: 4px;
  border-radius: 6px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--sb-brand);
  opacity: 0.72;
  cursor: pointer;
  transition: background 120ms ease, opacity 120ms ease;
}

.dir-filter-clear:hover {
  background: var(--primary-alpha-14);
  opacity: 1;
}

.dir-filter-menu {
  z-index: 9999;
  display: flex;
  flex-direction: column;
  gap: 1px;
  border-radius: 14px;
  padding: 5px;
  max-height: min(300px, 56vh);
  overflow-y: auto;
}

.dir-filter-divider {
  height: 1px;
  margin: 4px 9px;
  background: var(--glass-menu-sep);
}

.dir-filter-option {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 9px;
  border-radius: 9px;
  font-size: 12.5px;
  color: var(--text-primary);
  text-align: left;
  cursor: pointer;
  transition: background-color 110ms ease, color 110ms ease;
}

.dir-filter-option--active {
  background: var(--primary-alpha-14);
  color: var(--sb-brand);
  font-weight: 500;
}

.dir-filter-option:hover,
.dir-filter-option:focus-visible,
.dir-filter-option--active:hover,
.dir-filter-option--active:focus-visible {
  background: var(--glass-menu-active-bg);
  color: var(--glass-menu-active-fg);
  outline: none;
}

.dir-filter-option:hover .dir-filter-option-icon,
.dir-filter-option:focus-visible .dir-filter-option-icon {
  opacity: 1;
}

.dir-filter-option:hover .dir-filter-option-count,
.dir-filter-option:focus-visible .dir-filter-option-count {
  color: var(--glass-menu-active-muted);
  opacity: 1;
}

.dir-filter-option:hover .dir-filter-option-check,
.dir-filter-option:focus-visible .dir-filter-option-check {
  color: var(--glass-menu-active-fg);
}

.dir-filter-option-icon {
  flex-shrink: 0;
  opacity: 0.75;
}

.dir-filter-option--active .dir-filter-option-icon {
  opacity: 1;
}

.dir-filter-option-label {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dir-filter-option-count {
  flex-shrink: 0;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  color: var(--text-muted);
}

.dir-filter-option--active .dir-filter-option-count {
  color: var(--sb-brand);
  opacity: 0.78;
}

.dir-filter-option-check {
  flex-shrink: 0;
  color: var(--sb-brand);
}

.dir-filter-pop-enter-active,
.dir-filter-pop-leave-active,
.dir-filter-pop-up-enter-active,
.dir-filter-pop-up-leave-active {
  transition: opacity 130ms ease-out, transform 130ms cubic-bezier(0.16, 1, 0.3, 1);
}

.dir-filter-pop-enter-from,
.dir-filter-pop-leave-to {
  opacity: 0;
  transform: translateY(-4px) scale(0.97);
}

.dir-filter-pop-up-enter-from,
.dir-filter-pop-up-leave-to {
  opacity: 0;
  transform: translateY(4px) scale(0.97);
}
</style>
