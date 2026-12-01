<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, useId, watch } from 'vue'
import { mdiChevronLeft, mdiChevronRight, mdiClose, mdiPaperclip, mdiSend, mdiStop, mdiTuneVariant } from '@mdi/js'
import { useI18n } from 'vue-i18n'
import ToggleSwitch from '@/components/ui/ToggleSwitch.vue'
import ProviderIcon from '@/components/ui/ProviderIcon.vue'
import MdiIcon from '@/components/ui/MdiIcon.vue'
import TruncationTooltip from '@/components/ui/TruncationTooltip.vue'
import type { SelectOption } from '@/components/ui/AppSelect.vue'
import { formatSize } from '@/utils/format'
import { formatContextTokenCount } from '@/utils/contextSize'
import { getOutputBudgetProgress } from '@/utils/usageRange'
import { extractPastedFiles, isImageFile, MAX_CHAT_UPLOAD_FILES, mergePendingFiles } from '@/utils/chatAttachments'
import { useToast } from '@/composables/useToast'
import type { ContextUsageData } from '@/api/chatSocket'
import type { ApprovalMode } from '@/types/settings'
import WorkspacePicker from '@/components/chat/WorkspacePicker.vue'
import ContextUsagePopover from '@/components/chat/ContextUsagePopover.vue'
import SlashCommandMenu from '@/components/chat/SlashCommandMenu.vue'
import { filterSlashCommands, slashQuery, type SlashCommand, type WorkspaceCommand } from '@/utils/slashCommands'
import { getApprovalModeLabelKey, getApprovalModeOptions, getApprovalModeTone } from '@/utils/approvalMode'
import { isACPEngine } from '@/utils/acp'

const props = defineProps<{
  modelValue: string
  selectedModelId: string
  modelSelectOptions: SelectOption[]
  selectedThinkingLevel: string
  thinkingSelectOptions: SelectOption[]
  thinkingStatus?: string
  selectedSubagentModelId: string
  subagentModelSelectOptions: SelectOption[]
  modelOptionsCount: number
  sendDisabled: boolean
  stopDisabled: boolean
  isStreaming: boolean
  backgroundTaskCount?: number
  pendingFiles: File[]
  placeholder: string
  planMode: boolean
  approvalMode: ApprovalMode
  workingDirectory: string
  workspaceEditable: boolean
  planConfirmationVisible?: boolean
  contextUsage?: ContextUsageData | null
  contextCompacting?: boolean
  slashCommands?: SlashCommand[]
  externalEngine?: boolean
}>()

const emit = defineEmits<{
  'update:modelValue': [value: string]
  send: []
  stop: []
  stopBackground: []
  filesChange: [files: File[]]
  removeFile: [index: number]
  modelChange: [modelId: string]
  thinkingChange: [level: string]
  subagentModelChange: [modelId: string]
  planToggle: []
  approvalModeChange: [mode: ApprovalMode]
  planExecute: []
  planCancel: []
  workspaceChange: [path: string]
  compactContext: []
  openUsageSettings: []
  slashAction: [command: WorkspaceCommand]
}>()

const textareaRef = ref<HTMLTextAreaElement | null>(null)
const fileInputRef = ref<HTMLInputElement | null>(null)
const { t } = useI18n()
const toast = useToast()
const budgetProgress = computed(() => getOutputBudgetProgress(props.contextUsage))
const showStopAction = computed(() => props.isStreaming && props.sendDisabled)
const primaryActionDisabled = computed(() => (showStopAction.value ? props.stopDisabled : props.sendDisabled))
const primaryActionLabel = computed(() => {
  if (showStopAction.value) return t('shortcutStopStream')
  return props.isStreaming ? t('steerSend') : t('send')
})
function onPrimaryAction() {
  if (showStopAction.value) {
    emit('stop')
    return
  }
  emit('send')
}
const imagePreviewMap = new Map<File, string>()
const previewUrls = ref<Map<File, string>>(new Map())
const slashMenuId = useId()
const slashFocused = ref(false)
const caret = ref(0)
const slashDismissed = ref(false)
const slashIndex = ref(0)
const slashMatches = computed(() => {
  if (!slashFocused.value || slashDismissed.value || props.planConfirmationVisible) return []
  const query = slashQuery(props.modelValue, caret.value)
  return query === undefined ? [] : filterSlashCommands(props.slashCommands ?? [], query)
})

watch(() => props.modelValue, () => {
  slashDismissed.value = false
  slashIndex.value = 0
})
watch(slashMatches, matches => {
  if (slashIndex.value >= matches.length) slashIndex.value = 0
})

function syncCaret() {
  const field = textareaRef.value
  caret.value = field?.selectionStart === field?.selectionEnd ? field?.selectionStart ?? 0 : -1
}

async function selectSlashCommand(command: SlashCommand) {
  if (command.kind === 'workbench') {
    emit('update:modelValue', '')
    emit('slashAction', command.slash)
    return
  }
  emit('update:modelValue', command.content)
  await nextTick()
  const field = textareaRef.value
  if (!field) return
  field.focus()
  field.setSelectionRange(command.content.length, command.content.length)
  resizeTextarea(field)
  syncCaret()
}

function syncImagePreviews(files: File[]) {
  const currentSet = new Set(files)
  let changed = false
  for (const [file, url] of imagePreviewMap.entries()) {
    if (!currentSet.has(file)) {
      URL.revokeObjectURL(url)
      imagePreviewMap.delete(file)
      changed = true
    }
  }
  for (const file of files) {
    if (isImageFile(file) && !imagePreviewMap.has(file)) {
      imagePreviewMap.set(file, URL.createObjectURL(file))
      changed = true
    }
  }
  if (changed) {
    previewUrls.value = new Map(imagePreviewMap)
  }
}

watch(() => props.pendingFiles, (files) => {
  syncImagePreviews(files)
}, { immediate: true, deep: true })

function resizeTextarea(el: HTMLTextAreaElement) {
  el.style.height = 'auto'
  el.style.height = `${el.scrollHeight}px`
}

function onTextareaInput(e: Event) {
  const el = e.target as HTMLTextAreaElement
  resizeTextarea(el)
  syncCaret()
  emit('update:modelValue', el.value)
}

function onTextareaKeydown(e: KeyboardEvent) {
  if (e.isComposing || e.keyCode === 229) return
  const commands = slashMatches.value
  if (commands.length && !e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey) {
    if (['ArrowUp', 'ArrowDown', 'Enter', 'Tab', 'Escape'].includes(e.key)) {
      e.preventDefault()
      e.stopPropagation()
      if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
        const step = e.key === 'ArrowDown' ? 1 : -1
        slashIndex.value = (slashIndex.value + step + commands.length) % commands.length
      } else if (e.key === 'Escape') {
        slashDismissed.value = true
      } else {
        const command = commands[slashIndex.value]
        if (command) void selectSlashCommand(command)
      }
      return
    }
  }
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault()
    emit('send')
  }
}

function openFilePicker() {
  fileInputRef.value?.click()
}

function addFiles(incoming: File[]) {
  if (incoming.length === 0) return
  if (props.planConfirmationVisible) return
  if (props.isStreaming) {
    toast.warning(t('uploadBlockedStreaming'))
    return
  }
  const result = mergePendingFiles(props.pendingFiles, incoming)
  if (result.skippedTooLarge.length > 0) {
    toast.warning(t('uploadSkippedTooLarge', { names: result.skippedTooLarge.join(', ') }))
  }
  if (result.skippedOverflow > 0) {
    toast.warning(t('uploadSkippedOverflow', { max: MAX_CHAT_UPLOAD_FILES }))
  }
  if (result.addedCount > 0) {
    emit('filesChange', result.files)
  }
}

function onFileChange(event: Event) {
  const input = event.target as HTMLInputElement
  addFiles(Array.from(input.files || []))
  input.value = ''
}

function onTextareaPaste(event: ClipboardEvent) {
  const files = extractPastedFiles(event.clipboardData)
  if (files.length === 0) return
  event.preventDefault()
  addFiles(files)
}

function focus() {
  textareaRef.value?.focus()
}

function focusAtEnd() {
  const textarea = textareaRef.value
  if (!textarea) return
  textarea.focus()
  textarea.setSelectionRange(textarea.value.length, textarea.value.length)
  resizeTextarea(textarea)
}

defineExpose({ focus, focusAtEnd, addFiles })

function getFileExt(name: string) {
  const parts = name.split('.')
  if (parts.length <= 1) return ''
  return parts[parts.length - 1]?.toUpperCase() || ''
}

// --- Settings menu ---
const menuOpen = ref(false)
const submenuKey = ref<string | null>(null)
const menuTriggerRef = ref<HTMLElement | null>(null)
const menuPanelRef = ref<HTMLElement | null>(null)
const menuStyle = ref<Record<string, string>>({})
const approvalTooltipState = reactive({
  visible: false,
  text: '',
  x: 0,
  y: 0,
})

const currentModel = computed(() => props.modelSelectOptions.find(option => option.value === props.selectedModelId))
const currentModelLabel = computed(() => currentModel.value?.label || props.selectedModelId)

const currentThinkingLabel = computed(() => {
  const found = props.thinkingSelectOptions.find((o) => o.value === props.selectedThinkingLevel)
  return props.thinkingStatus || found?.label || props.selectedThinkingLevel
})

const currentSubagentModelLabel = computed(() => {
  const found = props.subagentModelSelectOptions.find((o) => o.value === props.selectedSubagentModelId)
  return found?.label || props.selectedSubagentModelId
})

const approvalModeOptions = getApprovalModeOptions()
const currentApprovalModeLabel = computed(() => t(getApprovalModeLabelKey(props.approvalMode)))
const currentApprovalModeTone = computed(() => getApprovalModeTone(props.approvalMode))

function calcMenuStyle() {
  if (!menuTriggerRef.value) return
  const rect = menuTriggerRef.value.getBoundingClientRect()
  menuStyle.value = {
    position: 'fixed',
    bottom: `${window.innerHeight - rect.top + 6}px`,
    left: `${rect.left}px`,
  }
}

function toggleMenu() {
  if (!menuOpen.value) {
    calcMenuStyle()
    submenuKey.value = null
  }
  menuOpen.value = !menuOpen.value
}

function closeMenu() {
  menuOpen.value = false
  submenuKey.value = null
  hideApprovalTooltip()
}

function onSelectModel(value: string) {
  emit('modelChange', value)
  closeMenu()
}

function onSelectThinking(value: string) {
  emit('thinkingChange', value)
  closeMenu()
}

function onSelectSubagentModel(value: string) {
  emit('subagentModelChange', value)
  closeMenu()
}

function onSelectApprovalMode(value: ApprovalMode) {
  emit('approvalModeChange', value)
  closeMenu()
}

function showApprovalTooltip(event: MouseEvent | FocusEvent, text: string) {
  const el = event.currentTarget as HTMLElement
  const rect = el.getBoundingClientRect()
  approvalTooltipState.visible = true
  approvalTooltipState.text = text
  approvalTooltipState.x = rect.left + rect.width / 2
  approvalTooltipState.y = rect.top - 8
}

function hideApprovalTooltip() {
  approvalTooltipState.visible = false
}

function onGlobalMenuClick(e: MouseEvent) {
  const target = e.target as Node
  if (
    menuTriggerRef.value && !menuTriggerRef.value.contains(target) &&
    menuPanelRef.value && !menuPanelRef.value.contains(target)
  ) {
    closeMenu()
  }
}

function onMenuKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    if (submenuKey.value) {
      submenuKey.value = null
    } else if (menuOpen.value) {
      closeMenu()
    }
  }
}

watch(
  () => props.modelValue,
  () => {
    void nextTick(() => {
      if (textareaRef.value) {
        resizeTextarea(textareaRef.value)
      }
    })
  },
)

function onScrollCapture(e: Event) {
  const target = e.target as Node
  if (menuPanelRef.value && menuPanelRef.value.contains(target)) return
  closeMenu()
}

onMounted(() => {
  document.addEventListener('click', onGlobalMenuClick, true)
  document.addEventListener('keydown', onMenuKeydown)
  window.addEventListener('resize', closeMenu)
  window.addEventListener('scroll', onScrollCapture, true)
})

onUnmounted(() => {
  document.removeEventListener('click', onGlobalMenuClick, true)
  document.removeEventListener('keydown', onMenuKeydown)
  window.removeEventListener('resize', closeMenu)
  window.removeEventListener('scroll', onScrollCapture, true)
  for (const url of imagePreviewMap.values()) {
    URL.revokeObjectURL(url)
  }
  imagePreviewMap.clear()
})
</script>

<template>
  <WorkspacePicker v-if="workspaceEditable" :path="workingDirectory" :editable="workspaceEditable" @select="emit('workspaceChange', $event)" />
  <div v-if="budgetProgress?.exceeded" class="budget-exceeded-banner" role="alert">
    <span>{{ t('usageBudgetExceededBanner', { used: formatContextTokenCount(budgetProgress.used), budget: formatContextTokenCount(budgetProgress.budget) }) }}</span>
    <button type="button" class="budget-exceeded-action" @click="emit('openUsageSettings')">
      {{ t('usageAdjustBudget') }}
    </button>
  </div>
  <div class="input-container glass-card focus-ring rounded-xl">
    <SlashCommandMenu
      v-if="slashMatches.length" :id="slashMenuId" :commands="slashMatches" :active="slashIndex"
      @highlight="slashIndex = $event" @select="selectSlashCommand"
    />
    <div v-if="planConfirmationVisible" class="plan-confirm-inline" data-plan-confirmation="true">
      <div class="plan-confirm-copy">{{ t('planConfirmPrompt') }}</div>
      <div class="plan-confirm-actions">
        <button
          type="button"
          class="plan-confirm-btn plan-confirm-btn--cancel"
          @click="emit('planCancel')"
        >
          {{ t('planConfirmCancel') }}
        </button>
        <button
          type="button"
          class="plan-confirm-btn plan-confirm-btn--execute"
          @click="emit('planExecute')"
        >
          {{ t('planConfirmExecute') }}
        </button>
      </div>
    </div>
    <template v-else>
    <div v-if="pendingFiles.length > 0" class="px-3 pt-3 pb-1 flex flex-wrap gap-2">
      <div
        v-for="(file, idx) in pendingFiles"
        :key="`${file.name}-${idx}`"
        class="chat-upload-chip group/tip inline-flex min-w-0 items-center gap-2 rounded-lg px-2 py-1 max-w-[260px]"
      >
        <img
          v-if="previewUrls.get(file)"
          :src="previewUrls.get(file)"
          :alt="file.name"
          class="chat-upload-thumb"
        />
        <TruncationTooltip inherit-group :text="file.name" wrapper-class="min-w-0 flex-1" content-class="text-xs" />
        <span class="text-[10px] opacity-70">{{ getFileExt(file.name) }} {{ formatSize(file.size) }}</span>
        <button type="button" class="opacity-80 hover:opacity-100 cursor-pointer" @click="emit('removeFile', idx)">
          <MdiIcon :path="mdiClose" :size="12" />
        </button>
      </div>
    </div>
    <input
      ref="fileInputRef"
      type="file"
      class="hidden"
      multiple
      @change="onFileChange"
    >
    <textarea
      ref="textareaRef"
      data-chat-composer-input="true"
      :value="modelValue"
      class="textarea-primary w-full resize-none border-0 outline-none bg-transparent px-4 pt-3.5 pb-10  text-sm leading-relaxed min-h-[112px] max-h-[260px] overflow-y-auto"
      :placeholder="isStreaming ? t('steerPlaceholder') : placeholder"
      rows="1"
      @keydown="onTextareaKeydown"
      @input="onTextareaInput"
      @focus="slashFocused = true; syncCaret()"
      @blur="slashFocused = false"
      @keyup="syncCaret"
      @click="syncCaret"
      @select="syncCaret"
      :aria-controls="slashMatches.length ? slashMenuId : undefined"
      :aria-activedescendant="slashMatches.length ? `${slashMenuId}-${slashIndex}` : undefined"
      @paste="onTextareaPaste"
    />
    <div class="absolute bottom-2 left-3 right-3 flex items-center justify-between gap-2 z-10">
      <div class="flex items-center gap-1.5">
        <button
          ref="menuTriggerRef"
          type="button"
          class="composer-settings-btn w-7 h-7 flex items-center justify-center rounded-lg transition-all duration-150 cursor-pointer"
          @click.stop="toggleMenu"
        >
          <MdiIcon :path="mdiTuneVariant" :size="14" />
        </button>
        <button
          v-if="planMode"
          type="button"
          class="composer-plan-chip group/plan-chip"
          @click="emit('planToggle')"
        >
          <span class="composer-plan-chip-label">{{ t('planModeLabel') }}</span>
          <MdiIcon :path="mdiClose" :size="12" class="composer-plan-chip-icon" />
        </button>
      </div>
      <div class="flex items-center gap-2">
        <ContextUsagePopover
          v-if="contextUsage"
          :usage="contextUsage"
          :model-label="currentModelLabel"
          :compacting="contextCompacting"
          :disabled="isStreaming"
          @compact="emit('compactContext')"
          @open-usage-settings="emit('openUsageSettings')"
        />
        <div class="relative z-[120] group/upload-tip">
          <button
            type="button"
            class="w-8 h-8 flex items-center justify-center rounded-xl transition-all duration-150 cursor-pointer flex-shrink-0 attach-btn"
            :disabled="isStreaming || pendingFiles.length >= 5"
            :aria-label="t('uploadTipLine1')"
            @click="openFilePicker"
          >
            <MdiIcon :path="mdiPaperclip" :size="15" />
          </button>
          <div
            class="pointer-events-none absolute bottom-full right-0 mb-2 w-[240px] rounded-lg px-3 py-2 text-sm leading-5 text-white bg-black/78 opacity-0 translate-y-1 transition-all duration-150 shadow-lg group-hover/upload-tip:opacity-100 group-hover/upload-tip:translate-y-0 group-focus-within/upload-tip:opacity-100 group-focus-within/upload-tip:translate-y-0"
          >
            <div>{{ t('uploadTipLine1') }}</div>
            <div class="mt-1 opacity-90">{{ t('uploadTipLine2') }}</div>
          </div>
        </div>
        <button v-if="backgroundTaskCount" type="button" class="text-xs px-2 py-1 rounded-lg attach-btn" :title="t('backgroundStopHint')" @click="emit('stopBackground')">{{ t('backgroundStop', { count: backgroundTaskCount }) }}</button>
        <button
          type="button"
          :title="showStopAction || isStreaming ? primaryActionLabel : undefined"
          :aria-label="primaryActionLabel"
          class="w-8 h-8 flex items-center justify-center rounded-xl transition-all duration-150 cursor-pointer flex-shrink-0"
          :class="primaryActionDisabled ? 'send-btn-disabled' : (showStopAction ? 'stop-btn' : 'send-btn btn-primary')"
          :disabled="primaryActionDisabled"
          @click="onPrimaryAction"
        >
          <MdiIcon :path="showStopAction ? mdiStop : mdiSend" :size="15" />
        </button>
      </div>
    </div>
    </template>
  </div>

  <!-- Settings menu panel -->
  <Teleport to="body">
    <Transition name="composer-menu">
      <div
        v-if="menuOpen"
        ref="menuPanelRef"
        :style="menuStyle"
        class="composer-settings-panel z-[9999] rounded-xl overflow-hidden"
        @click.stop
      >
        <!-- Submenu: model -->
        <Transition name="composer-submenu">
          <div v-if="submenuKey === 'model'" class="composer-submenu sb-scrollbar">
            <button type="button" class="composer-submenu-header" @click="submenuKey = null">
              <MdiIcon :path="mdiChevronLeft" :size="16" />
              <span>{{ t('model') }}</span>
            </button>
            <template v-for="(opt, index) in modelSelectOptions" :key="opt.value">
              <div v-if="opt.group && (index === 0 || modelSelectOptions[index - 1]?.group !== opt.group)" class="composer-model-group"><ProviderIcon v-if="opt.groupIcon || opt.providerProtocol" :icon="opt.groupIcon" :protocol="opt.providerProtocol" :size="14" />{{ opt.group }}</div>
              <button
                type="button"
                class="composer-submenu-option"
                :class="opt.value === selectedModelId ? 'composer-submenu-option-active' : ''"
                @click="onSelectModel(opt.value)"
              >
                <span
                  class="w-1.5 h-1.5 rounded-full flex-shrink-0"
                  :class="opt.value === selectedModelId ? 'composer-option-dot--active' : 'bg-transparent'"
                />
                <ProviderIcon v-if="opt.icon || opt.providerProtocol" :icon="opt.icon" :protocol="opt.providerProtocol" :size="14" />
                <span class="composer-option-label">{{ opt.label }}</span>
                <span v-if="isACPEngine(opt.value)" class="composer-acp-pill">{{ t('acpEnginePill') }}</span>
              </button>
            </template>
          </div>
        </Transition>

        <!-- Submenu: subagent model -->
        <Transition name="composer-submenu">
          <div v-if="submenuKey === 'subagent'" class="composer-submenu sb-scrollbar">
            <button type="button" class="composer-submenu-header" @click="submenuKey = null">
              <MdiIcon :path="mdiChevronLeft" :size="16" />
              <span>{{ t('subagentModelLabel') }}</span>
            </button>
            <template v-for="(opt, index) in subagentModelSelectOptions" :key="opt.value">
              <div v-if="opt.group && (index === 0 || subagentModelSelectOptions[index - 1]?.group !== opt.group)" class="composer-model-group"><ProviderIcon v-if="opt.groupIcon || opt.providerProtocol" :icon="opt.groupIcon" :protocol="opt.providerProtocol" :size="14" />{{ opt.group }}</div>
              <button
                type="button"
                class="composer-submenu-option"
                :class="opt.value === selectedSubagentModelId ? 'composer-submenu-option-active' : ''"
                @click="onSelectSubagentModel(opt.value)"
              >
                <span
                  class="w-1.5 h-1.5 rounded-full flex-shrink-0"
                  :class="opt.value === selectedSubagentModelId ? 'composer-option-dot--active' : 'bg-transparent'"
                />
                <ProviderIcon v-if="opt.icon || opt.providerProtocol" :icon="opt.icon" :protocol="opt.providerProtocol" :size="14" />
                {{ opt.label }}
              </button>
            </template>
          </div>
        </Transition>

        <!-- Submenu: thinking -->
        <Transition name="composer-submenu">
          <div v-if="submenuKey === 'thinking' && thinkingSelectOptions.length" class="composer-submenu sb-scrollbar">
            <button type="button" class="composer-submenu-header" @click="submenuKey = null">
              <MdiIcon :path="mdiChevronLeft" :size="16" />
              <span>{{ t('thinkingStrength') }}</span>
            </button>
            <button
              v-for="opt in thinkingSelectOptions"
              :key="opt.value"
              type="button"
              class="composer-submenu-option"
              :class="opt.value === selectedThinkingLevel ? 'composer-submenu-option-active' : ''"
              @click="onSelectThinking(opt.value)"
            >
              <span
                class="w-1.5 h-1.5 rounded-full flex-shrink-0"
                :class="opt.value === selectedThinkingLevel ? 'composer-option-dot--active' : 'bg-transparent'"
              />
              {{ opt.label }}
            </button>
          </div>
        </Transition>

        <!-- Submenu: approval mode -->
        <Transition name="composer-submenu">
          <div v-if="submenuKey === 'approval'" class="composer-submenu sb-scrollbar">
            <button type="button" class="composer-submenu-header" @click="submenuKey = null">
              <MdiIcon :path="mdiChevronLeft" :size="16" />
              <span>{{ t('approvalMode') }}</span>
            </button>
            <button
              v-for="opt in approvalModeOptions"
              :key="opt.value"
              type="button"
              class="composer-submenu-option"
              :class="[
                `approval-mode-option--${opt.tone}`,
                opt.value === approvalMode ? 'composer-submenu-option-active' : '',
              ]"
              @click="onSelectApprovalMode(opt.value)"
            >
              <span
                class="approval-mode-dot flex-shrink-0"
                :class="`approval-mode-dot--${opt.tone}`"
              />
              <span class="approval-mode-option-label">{{ t(opt.labelKey) }}</span>
              <span
                class="approval-mode-help ml-auto flex-shrink-0"
                tabindex="0"
                :aria-label="t(opt.descriptionKey)"
                @click.stop
                @mouseenter="showApprovalTooltip($event, t(opt.descriptionKey))"
                @mouseleave="hideApprovalTooltip"
                @focus="showApprovalTooltip($event, t(opt.descriptionKey))"
                @blur="hideApprovalTooltip"
              >
                <span class="approval-mode-help-icon">?</span>
              </span>
            </button>
          </div>
        </Transition>

        <!-- Main menu body -->
        <div class="composer-menu-body" :class="submenuKey ? 'invisible' : ''">
          <button
            type="button"
            class="composer-menu-item"
            :disabled="modelOptionsCount === 0"
            @click="submenuKey = 'model'"
          >
            <div>
              <div class="composer-menu-item-label">{{ t('model') }}</div>
              <div class="composer-menu-item-value flex items-center gap-1.5">
                <ProviderIcon v-if="currentModel?.icon || currentModel?.providerProtocol" :icon="currentModel.icon" :protocol="currentModel.providerProtocol" :size="14" />
                {{ currentModelLabel }}
                <span v-if="externalEngine" class="composer-acp-pill">{{ t('acpEnginePill') }}</span>
              </div>
            </div>
            <MdiIcon :path="mdiChevronRight" :size="14" class="sb-text-muted" />
          </button>
          <template v-if="!externalEngine">
            <div class="composer-menu-divider" />
            <button
              type="button"
              class="composer-menu-item"
              :disabled="modelOptionsCount === 0"
              @click="submenuKey = 'subagent'"
            >
              <div>
                <div class="composer-menu-item-label">{{ t('subagentModelLabel') }}</div>
                <div class="composer-menu-item-value">{{ currentSubagentModelLabel }}</div>
              </div>
              <MdiIcon :path="mdiChevronRight" :size="14" class="sb-text-muted" />
            </button>
          </template>
          <div class="composer-menu-divider" />
          <button type="button" class="composer-menu-item" :disabled="!thinkingSelectOptions.length" @click="submenuKey = 'thinking'">
            <div>
              <div class="composer-menu-item-label">{{ t('thinkingStrength') }}</div>
              <div class="composer-menu-item-value">{{ currentThinkingLabel }}</div>
            </div>
            <MdiIcon v-if="thinkingSelectOptions.length" :path="mdiChevronRight" :size="14" class="sb-text-muted" />
          </button>
          <div class="composer-menu-divider" />
          <button type="button" class="composer-menu-item" @click="submenuKey = 'approval'">
            <div>
              <div class="composer-menu-item-label">{{ t('approvalMode') }}</div>
              <div
                class="composer-menu-item-value approval-mode-current-value"
                :class="`approval-mode-current-value--${currentApprovalModeTone}`"
              >
                {{ currentApprovalModeLabel }}
              </div>
            </div>
            <MdiIcon :path="mdiChevronRight" :size="14" class="sb-text-muted" />
          </button>
          <div class="composer-menu-divider" />
          <button type="button" class="composer-menu-item" @click="emit('planToggle')">
            <div>
              <div class="composer-menu-item-label">{{ t('planModeLabel') }}</div>
            </div>
            <ToggleSwitch
              :model-value="planMode"
              @click.stop
              @update:model-value="emit('planToggle')"
            />
          </button>
        </div>
      </div>
    </Transition>
    <Transition name="approval-tooltip-fade">
      <div
        v-if="approvalTooltipState.visible"
        class="approval-mode-tooltip"
        :style="{ left: approvalTooltipState.x + 'px', top: approvalTooltipState.y + 'px' }"
      >
        {{ approvalTooltipState.text }}
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.budget-exceeded-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 8px;
  padding: 8px 12px;
  border-radius: 10px;
  border: 1px solid rgba(239, 68, 68, 0.35);
  background: rgba(239, 68, 68, 0.1);
  color: var(--tool-error-text);
  font-size: 12px;
  line-height: 1.45;
}

.budget-exceeded-action {
  flex-shrink: 0;
  padding: 4px 10px;
  border-radius: 8px;
  border: 1px solid rgba(239, 68, 68, 0.4);
  background: transparent;
  color: inherit;
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}

.budget-exceeded-action:hover {
  background: rgba(239, 68, 68, 0.14);
}

.chat-upload-thumb {
  width: 28px;
  height: 28px;
  border-radius: 6px;
  object-fit: cover;
  flex-shrink: 0;
  border: 1px solid rgba(148, 163, 184, 0.25);
}

.plan-confirm-inline {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-height: 88px;
  padding: 16px;
}

.plan-confirm-copy {
  min-width: 0;
  color: var(--text-primary);
  font-size: 14px;
  font-weight: 650;
  line-height: 1.4;
}

.plan-confirm-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
}

.plan-confirm-btn {
  min-height: 36px;
  border-radius: 10px;
  padding: 8px 16px;
  border: 1px solid transparent;
  font-size: 14px;
  font-weight: 650;
  cursor: pointer;
  transition: background-color 160ms ease, border-color 160ms ease, box-shadow 160ms ease;
}

.plan-confirm-btn:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 2px;
}

.plan-confirm-btn--cancel {
  color: var(--text-primary);
  border-color: var(--tool-section-border);
  background: var(--tool-section-bg);
}

.plan-confirm-btn--cancel:hover {
  border-color: var(--tool-error-border);
  background: var(--tool-error-bg);
}

.plan-confirm-btn--execute {
  color: var(--tool-success-text);
  border-color: var(--tool-success-border);
  background: var(--tool-success-bg);
}

.plan-confirm-btn--execute:hover {
  background: var(--tool-success-bg-hover);
}

@media (max-width: 640px) {
  .plan-confirm-inline {
    align-items: stretch;
    flex-direction: column;
  }

  .plan-confirm-actions {
    justify-content: flex-end;
  }
}

/* --- Settings menu --- */

.composer-settings-btn {
  color: var(--text-secondary);
}
.composer-settings-btn:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}
.composer-option-dot--active {
  background: var(--sb-brand);
}

.context-usage-tip-wrap {
  --context-usage-size: 14px;
  --context-usage-core-size: 10px;
}

.context-usage-indicator {
  --context-usage-color: #22c55e;
  --context-usage-bg: color-mix(in srgb, var(--context-usage-color) 18%, transparent);
  width: var(--context-usage-size);
  height: var(--context-usage-size);
  flex: 0 0 var(--context-usage-size);
  border-radius: 999px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background:
    conic-gradient(var(--context-usage-color) var(--context-usage-deg, 0deg), rgba(148, 163, 184, 0.28) 0),
    var(--context-usage-bg);
  box-shadow: inset 0 0 0 1px rgba(148, 163, 184, 0.22);
}

.context-usage-indicator--warning {
  --context-usage-color: #f59e0b;
}

.context-usage-indicator--danger {
  --context-usage-color: #ef4444;
}

.context-usage-core {
  width: var(--context-usage-core-size);
  height: var(--context-usage-core-size);
  border-radius: 999px;
  background: var(--input-bg);
  box-shadow: inset 0 0 0 1px rgba(148, 163, 184, 0.16);
}

.composer-plan-chip {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 24px;
  padding: 0 8px;
  border-radius: 6px;
  border: 1px solid rgba(251, 191, 36, 0.22);
  background: linear-gradient(90deg, rgba(251, 191, 36, 0.1), rgba(251, 191, 36, 0.04));
  cursor: pointer;
  transition: background 150ms ease, border-color 150ms ease;
}

.composer-plan-chip-label {
  font-size: 11px;
  font-weight: 600;
  line-height: 1;
  color: #d97706;
  transition: opacity 120ms ease;
}

.composer-plan-chip-icon {
  color: #d97706;
  position: absolute;
  opacity: 0;
  transition: opacity 120ms ease;
}

.composer-plan-chip:hover {
  background: rgba(251, 191, 36, 0.22);
  border-color: rgba(245, 158, 11, 0.4);
}

.composer-plan-chip:hover .composer-plan-chip-label {
  opacity: 0;
}

.composer-plan-chip:hover .composer-plan-chip-icon {
  opacity: 1;
}

:root:not(.dark) .composer-plan-chip {
  border-color: rgba(251, 191, 36, 0.28);
}

.dark .composer-plan-chip {
  border-color: rgba(253, 224, 71, 0.24);
  background: linear-gradient(90deg, rgba(253, 224, 71, 0.14), rgba(253, 224, 71, 0.06));
}

.dark .composer-plan-chip:hover {
  background: rgba(253, 224, 71, 0.26);
  border-color: rgba(253, 224, 71, 0.4);
}

.dark .composer-plan-chip-label,
.dark .composer-plan-chip-icon {
  color: #fcd34d;
}

.composer-settings-panel {
  width: 224px;
  background: var(--glass-popover);
  backdrop-filter: var(--glass-blur-l3);
  border: 1px solid var(--border-default);
  box-shadow: var(--glass-rim-strong), var(--glass-shadow);
}

.composer-menu-body {
  padding: 4px 0;
}

.composer-menu-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  padding: 8px 12px;
  text-align: left;
  cursor: pointer;
  transition: background 100ms ease;
  border: none;
  background: transparent;
  color: inherit;
  font: inherit;
}
.composer-menu-item:hover {
  background: var(--bg-hover);
}
.composer-menu-item:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.composer-menu-item-label {
  font-size: 13px;
  font-weight: 500;
  color: var(--text-primary);
}

.composer-menu-item-value {
  font-size: 11px;
  color: var(--text-muted);
  margin-top: 1px;
}

.composer-menu-divider {
  height: 1px;
  margin: 2px 12px;
  background: var(--menu-border);
}

.composer-submenu {
  position: absolute;
  inset: 0;
  background: var(--menu-bg);
  border-radius: inherit;
  padding: 4px 0;
  overflow-y: auto;
  z-index: 1;
}

.composer-submenu-header {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  padding: 8px 12px;
  font-size: 13px;
  font-weight: 600;
  color: var(--text-primary);
  cursor: pointer;
  border: none;
  background: transparent;
}
.composer-submenu-header:hover {
  background: var(--bg-hover);
}

.composer-model-group {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 9px 12px 4px;
  border-top: 1px solid var(--menu-border);
  color: var(--text-muted);
  font-size: 9px;
  font-weight: 600;
  letter-spacing: .03em;
  text-transform: uppercase;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.composer-option-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.composer-acp-pill {
  flex-shrink: 0;
  margin-left: auto;
  padding: 1px 5px;
  border: 1px solid var(--primary-alpha-22);
  border-radius: 6px;
  background: var(--primary-alpha-08);
  color: var(--sb-brand);
  font-size: 10px;
  font-weight: 600;
  letter-spacing: .04em;
}

.composer-submenu-option {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  text-align: left;
  padding: 6px 12px;
  font-size: 13px;
  cursor: pointer;
  border: none;
  background: transparent;
  color: var(--text-secondary);
  transition: background 100ms ease;
}
.composer-submenu-option:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.composer-submenu-option-active {
  background: var(--primary-alpha-10);
  color: var(--sb-brand);
  font-weight: 500;
}

.approval-mode-dot {
  width: 7px;
  height: 7px;
  border-radius: 999px;
  box-shadow: 0 0 0 3px var(--approval-mode-soft);
  background: var(--approval-mode-color);
}

.approval-mode-option--safe,
.approval-mode-current-value--safe {
  --approval-mode-color: var(--tool-success-dot);
  --approval-mode-soft: var(--tool-success-bg);
  --approval-mode-text: var(--tool-success-text);
}

.approval-mode-option--review,
.approval-mode-current-value--review {
  --approval-mode-color: var(--color-warning);
  --approval-mode-soft: var(--warning-alpha-12);
  --approval-mode-text: #b45309;
}

.dark .approval-mode-option--review,
.dark .approval-mode-current-value--review {
  --approval-mode-text: #fbbf24;
}

.approval-mode-option--auto,
.approval-mode-current-value--auto {
  --approval-mode-color: var(--tool-error-dot);
  --approval-mode-soft: var(--tool-error-bg);
  --approval-mode-text: var(--tool-error-text);
}

.approval-mode-option-label {
  min-width: 0;
  color: inherit;
}

.approval-mode-option--safe.composer-submenu-option-active,
.approval-mode-option--review.composer-submenu-option-active,
.approval-mode-option--auto.composer-submenu-option-active {
  background: var(--approval-mode-soft);
  color: var(--approval-mode-text);
  font-weight: 600;
}

.approval-mode-current-value {
  color: var(--approval-mode-text);
  font-weight: 600;
}

.approval-mode-help {
  display: inline-flex;
  align-items: center;
  cursor: help;
}

.approval-mode-help-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  border-radius: 50%;
  font-size: 10px;
  font-weight: 700;
  line-height: 1;
  background: var(--approval-mode-soft);
  color: var(--approval-mode-text);
}

.approval-mode-tooltip {
  position: fixed;
  transform: translate(-50%, -100%);
  width: 240px;
  border-radius: 8px;
  padding: 8px 12px;
  font-size: 12px;
  line-height: 20px;
  color: #fff;
  background: rgba(0, 0, 0, 0.78);
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.15);
  z-index: 10000;
  pointer-events: none;
}

.approval-tooltip-fade-enter-active,
.approval-tooltip-fade-leave-active {
  transition: opacity 150ms;
}

.approval-tooltip-fade-enter-from,
.approval-tooltip-fade-leave-to {
  opacity: 0;
}

/* --- Menu transitions --- */

.composer-menu-enter-active,
.composer-menu-leave-active {
  transition: opacity 130ms ease-out, transform 130ms cubic-bezier(0.16, 1, 0.3, 1);
}
.composer-menu-enter-from,
.composer-menu-leave-to {
  opacity: 0;
  transform: translateY(4px) scale(0.97);
}

.composer-submenu-enter-active,
.composer-submenu-leave-active {
  transition: transform 160ms cubic-bezier(0.16, 1, 0.3, 1), opacity 120ms ease-out;
}
.composer-submenu-enter-from,
.composer-submenu-leave-to {
  transform: translateX(30px);
  opacity: 0;
}
</style>
