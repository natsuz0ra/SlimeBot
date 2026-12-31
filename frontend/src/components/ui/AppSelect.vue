<script setup lang="ts">
import { computed, nextTick, ref, onMounted, onUnmounted, useId } from 'vue'
import { ChevronDown } from 'lucide-vue-next'
import ProviderIcon from '@/components/ui/ProviderIcon.vue'
import type { ModelProvider } from '@/types/settings'

export interface SelectOption {
  value: string
  label: string
  group?: string
  icon?: string
  groupIcon?: string
  providerProtocol?: ModelProvider
}

const props = withDefaults(defineProps<{
  modelValue: string
  options: SelectOption[]
  disabled?: boolean
  placeholder?: string
  variant?: 'default' | 'ghost'
  size?: 'md' | 'sm' | 'xs'
  block?: boolean
  ariaLabel?: string
  hideOptionIcons?: boolean
}>(), {
  disabled: false,
  placeholder: '',
  variant: 'default',
  size: 'sm',
  block: false,
})

const emit = defineEmits<{
  'update:modelValue': [value: string]
}>()

const open = ref(false)
const triggerRef = ref<HTMLElement | null>(null)
const dropdownRef = ref<HTMLElement | null>(null)
const dropdownStyle = ref<Record<string, string>>({})
const goUp = ref(false)
const listId = useId()

const selectedOption = computed(() => props.options.find(opt => opt.value === props.modelValue))
const selectedLabel = computed(() => selectedOption.value?.label || props.placeholder || props.modelValue)

function calcDropdownStyle() {
  if (!triggerRef.value) return
  const rect = triggerRef.value.getBoundingClientRect()
  const spaceBelow = window.innerHeight - rect.bottom
  const spaceAbove = rect.top
  const minWidth = `${rect.width}px`
  const clampedLeft = Math.max(8, Math.min(rect.left, window.innerWidth - rect.width - 8))

  if (spaceBelow < 180 && spaceAbove > spaceBelow) {
    goUp.value = true
    dropdownStyle.value = {
      position: 'fixed',
      bottom: `${window.innerHeight - rect.top + 4}px`,
      left: `${clampedLeft}px`,
      minWidth,
      maxWidth: 'calc(100vw - 16px)',
      maxHeight: `${Math.max(96, Math.min(320, spaceAbove - 12))}px`,
    }
  } else {
    goUp.value = false
    dropdownStyle.value = {
      position: 'fixed',
      top: `${rect.bottom + 4}px`,
      left: `${clampedLeft}px`,
      minWidth,
      maxWidth: 'calc(100vw - 16px)',
      maxHeight: `${Math.max(96, Math.min(320, spaceBelow - 12))}px`,
    }
  }
}

function adjustDropdownHorizontalPosition() {
  if (!triggerRef.value || !dropdownRef.value) return
  const triggerRect = triggerRef.value.getBoundingClientRect()
  const panelRect = dropdownRef.value.getBoundingClientRect()
  const viewportPadding = 8
  if (panelRect.right > window.innerWidth - viewportPadding) {
    const alignedLeft = Math.max(
      viewportPadding,
      Math.min(triggerRect.right - panelRect.width, window.innerWidth - panelRect.width - viewportPadding),
    )
    dropdownStyle.value = {
      ...dropdownStyle.value,
      left: `${alignedLeft}px`,
    }
  }
}

async function openDropdown(fallbackIndex = 0) {
  if (props.disabled) return
  calcDropdownStyle()
  open.value = true
  await nextTick()
  adjustDropdownHorizontalPosition()
  const selected = props.options.findIndex(option => option.value === props.modelValue)
  dropdownRef.value?.querySelectorAll<HTMLElement>('[role="option"]')[selected < 0 ? fallbackIndex : selected]?.focus()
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

function onOptionKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' || event.key === 'Tab') {
    if (event.key === 'Escape') {
      event.preventDefault()
      event.stopPropagation()
    }
    closeDropdown()
    triggerRef.value?.focus()
    return
  }
  if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return
  const options = Array.from(dropdownRef.value?.querySelectorAll<HTMLElement>('[role="option"]') ?? [])
  if (!options.length) return
  event.preventDefault()
  const index = options.indexOf(document.activeElement as HTMLElement)
  if (event.key === 'Home') options[0]?.focus()
  else if (event.key === 'End') options[options.length - 1]?.focus()
  else {
    const step = event.key === 'ArrowDown' ? 1 : -1
    options[Math.max(0, Math.min(options.length - 1, index + step))]?.focus()
  }
}

function closeDropdown() {
  open.value = false
}

function onScroll(event: Event) {
  if (dropdownRef.value?.contains(event.target as Node)) return
  closeDropdown()
}

function onGlobalClick(e: MouseEvent) {
  const target = e.target as Node
  if (
    triggerRef.value && !triggerRef.value.contains(target) &&
    dropdownRef.value && !dropdownRef.value.contains(target)
  ) {
    open.value = false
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
  <div class="relative" :class="block ? 'block w-full' : 'inline-block max-w-full'">
    <!-- Trigger -->
    <button
      ref="triggerRef"
      type="button"
      :disabled="disabled"
      :aria-label="ariaLabel ? `${ariaLabel}: ${selectedLabel}` : undefined"
      aria-haspopup="listbox"
      :aria-expanded="open"
      :aria-controls="open ? listId : undefined"
      class="select-trigger flex items-center gap-1.5 cursor-pointer transition-all duration-150 select-none"
      :class="[
        block
          ? ['w-full justify-between rounded-xl px-3.5 py-2.5 select-trigger-block', 'text-sm']
          : size === 'xs'
            ? 'max-w-full rounded-lg text-xs px-2 py-1'
            : 'max-w-full rounded-lg text-sm px-3 py-1.5',
        variant === 'default' ? 'select-trigger-default' : 'select-trigger-ghost',
        disabled ? 'opacity-50 cursor-not-allowed' : '',
        open && variant === 'default' ? 'select-trigger-focused' : '',
      ]"
      @click.stop="toggle"
      @keydown.down.prevent="openDropdown()"
      @keydown.up.prevent="openDropdown(Math.max(0, options.length - 1))"
    >
      <span class="flex items-center gap-1.5 min-w-0 truncate">
        <ProviderIcon v-if="selectedOption?.icon || selectedOption?.providerProtocol" :icon="selectedOption.icon" :protocol="selectedOption.providerProtocol" :size="size === 'md' ? 16 : 14" />
        <span class="select-label truncate">{{ selectedLabel }}</span>
      </span>
      <ChevronDown
        :size="size === 'xs' ? 12 : 14"
        :stroke-width="1.75"
        class="sb-text-muted flex-shrink-0 transition-transform duration-200"
        :class="open ? 'rotate-180' : ''"
        aria-hidden="true"
      />
    </button>

    <!-- Dropdown list -->
    <Teleport to="body">
      <Transition :name="goUp ? 'select-dropdown-top' : 'select-dropdown'">
        <div
          v-if="open"
          :id="listId"
          ref="dropdownRef"
          role="listbox"
          :aria-label="ariaLabel || selectedLabel"
          :style="dropdownStyle"
          class="select-panel z-[9999] flex flex-col gap-0.5 p-[5px]"
          @click.stop
          @keydown="onOptionKeydown"
        >
          <template v-for="(opt, index) in options" :key="opt.value">
            <div v-if="opt.group && (index === 0 || options[index - 1]?.group !== opt.group)" class="select-group-label" :class="{ 'select-group-label--md': size === 'md' }"><ProviderIcon v-if="opt.groupIcon || opt.providerProtocol" :icon="opt.groupIcon" :protocol="opt.providerProtocol" :size="size === 'md' ? 18 : 16" /><span>{{ opt.group }}</span></div>
            <button
              type="button"
              role="option"
              tabindex="-1"
              :aria-selected="opt.value === modelValue"
              class="select-option w-full text-left px-2.5 py-1.5 cursor-pointer transition-colors duration-100 flex items-center gap-2"
              :class="[
                size === 'xs' ? 'text-xs' : size === 'md' ? 'text-[13px]' : 'text-sm',
                opt.value === modelValue ? 'select-option-active' : 'select-option-default',
              ]"
              @click="select(opt.value)"
            >
              <span class="control-label min-w-0 flex-1">{{ opt.label }}</span>
              <ProviderIcon v-if="!hideOptionIcons && !opt.group && (opt.icon || opt.providerProtocol)" :icon="opt.icon" :protocol="opt.providerProtocol" :size="14" />
            </button>
          </template>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<style scoped>
.select-trigger {
  color: var(--text-secondary);
}

@supports (text-box: trim-both cap alphabetic) {
  .select-label {
    text-box: trim-both cap alphabetic;
    /* Keep glyphs inside the clipping box used for ellipsis. */
    padding-block: max(0px, (1lh - 1cap) / 2);
  }
}

.select-trigger-block {
  color: var(--text-primary);
}

.select-trigger-default {
  color: var(--text-primary);
  background: var(--input-bg);
  border: 1px solid var(--input-border);
}
.select-trigger-default:not(:disabled):hover {
  border-color: var(--sb-brand);
  background: var(--primary-alpha-05);
}

.select-trigger-ghost:not(:disabled):hover {
  background: var(--primary-alpha-08);
  color: var(--text-primary);
}

.select-trigger-focused {
  border-color: var(--sb-brand) !important;
  box-shadow: 0 0 0 2px var(--primary-alpha-15);
}

.select-panel {
  background: var(--glass-menu-bg);
  border: 0.5px solid var(--glass-menu-border);
  border-radius: 14px;
  box-shadow: var(--glass-menu-shadow);
  -webkit-backdrop-filter: var(--glass-menu-blur);
  backdrop-filter: var(--glass-menu-blur);
  max-height: min(320px, 60vh);
  overflow-y: auto;
}
.select-group-label { display: flex; align-items: center; gap: 7px; padding: 8px 10px 4px; margin-top: 2px; border-top: 1px solid var(--glass-menu-sep); color: var(--text-muted); font-size: 11px; font-weight: 600; letter-spacing: .01em; }
.select-group-label--md { font-size: 13px; color: var(--text-primary); }
.select-group-label:first-child { margin-top: 0; border-top: 0; }

.select-option {
  border-radius: 9px;
}

.select-option-active {
  background: var(--primary-alpha-14);
  color: var(--sb-brand);
  font-weight: 500;
}

.select-option-default {
  color: var(--text-primary);
}
.select-option-default:hover,
.select-option-default:focus-visible,
.select-option-active:hover,
.select-option-active:focus-visible {
  background: var(--glass-menu-active-bg);
  color: var(--glass-menu-active-fg);
}
.select-option:focus-visible { outline: none; }

/* Transitions */
.select-dropdown-enter-active,
.select-dropdown-leave-active {
  transition: opacity 130ms ease-out, transform 130ms cubic-bezier(0.16, 1, 0.3, 1);
}
.select-dropdown-enter-from,
.select-dropdown-leave-to {
  opacity: 0;
  transform: translateY(-4px) scale(0.97);
}
.select-dropdown-top-enter-active,
.select-dropdown-top-leave-active {
  transition: opacity 130ms ease-out, transform 130ms cubic-bezier(0.16, 1, 0.3, 1);
}
.select-dropdown-top-enter-from,
.select-dropdown-top-leave-to {
  opacity: 0;
  transform: translateY(4px) scale(0.97);
}
</style>
