<script setup lang="ts">
import { computed, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import { CHAT_CONTEXT_KEY } from '@/composables/chat/useChatContext'
import type { ToolCallItem } from '@/api/chat'
import { buildFileToolDisplays, type FileDiffLine, type FileToolDisplay } from '@/utils/fileToolDisplay'

const props = defineProps<{
  item: ToolCallItem
}>()

const { t } = useI18n()
const openDiff = inject(CHAT_CONTEXT_KEY, undefined)?.openWorkspaceDiff
const displays = computed(() => buildFileToolDisplays(props.item))
const errorText = computed(() => props.item.status === 'error' || props.item.status === 'rejected' ? (props.item.error || props.item.output || '') : '')

function summaryText(display: Pick<FileToolDisplay, 'summary' | 'operation' | 'fileName'>) {
  if (props.item.status === 'completed') return display.summary
  return [display.operation, display.fileName].filter(Boolean).join(' ')
}

function showDiff(display: Pick<FileToolDisplay, 'diffLines'>) {
  return props.item.status === 'completed' && display.diffLines.length > 0
}

function diffRows(display: Pick<FileToolDisplay, 'diffLines'>) {
  const rows: Array<{ kind: 'separator' } | FileDiffLine> = []
  let previousLine: number | undefined
  for (const line of display.diffLines) {
    const currentLine = line.newLine ?? line.oldLine
    if (previousLine !== undefined && currentLine !== undefined && currentLine - previousLine > 1) {
      rows.push({ kind: 'separator' })
    }
    rows.push(line)
    if (currentLine !== undefined) previousLine = currentLine
  }
  return rows
}

function diffStats(display: Pick<FileToolDisplay, 'diffLines'>) {
  let added = 0
  let removed = 0
  for (const line of display.diffLines) {
    if (line.kind === 'added') added++
    else if (line.kind === 'removed') removed++
  }
  return { added, removed }
}

function lineNumDigits(display: Pick<FileToolDisplay, 'diffLines'>) {
  let maxLine = 0
  for (const line of display.diffLines) {
    const value = line.kind === 'added' ? line.newLine : line.oldLine ?? line.newLine
    if (value !== undefined && value > maxLine) maxLine = value
  }
  return Math.max(2, String(maxLine || 1).length)
}

function lineNumber(line: Pick<FileDiffLine, 'kind' | 'oldLine' | 'newLine'>) {
  const value = line.kind === 'added' ? line.newLine : line.oldLine ?? line.newLine
  return value === undefined ? '' : String(value)
}

function marker(kind: FileDiffLine['kind']) {
  if (kind === 'added') return '+'
  if (kind === 'removed') return '-'
  return ''
}

function badgeToneClass(operation: FileToolDisplay['operation']) {
  if (operation === 'Create' || operation === 'Write') return 'file-tool-badge--create'
  if (operation === 'Update') return 'file-tool-badge--update'
  return 'file-tool-badge--read'
}
</script>

<template>
  <section v-if="displays.length > 0" class="file-tool-list">
    <div v-for="(display, displayIndex) in displays" :key="`${display.filePath}-${display.operation}-${displayIndex}`" class="file-tool">
      <div
        class="file-tool-summary"
        :class="{ 'file-tool-summary--with-body': showDiff(display) || !!errorText }"
      >
        <div class="file-tool-badge" :class="badgeToneClass(display.operation)">{{ display.operation }}</div>
        <div class="file-tool-summary-main">
          <div class="file-tool-action">{{ summaryText(display) }}</div>
          <div v-if="display.filePath" class="file-tool-path">{{ display.filePath }}</div>
        </div>
        <div v-if="showDiff(display) || (openDiff && item.status === 'completed' && display.toolName !== 'file_read' && display.filePath)" class="file-tool-summary-actions">
          <span v-if="showDiff(display)" class="file-tool-stats">
            <span v-if="diffStats(display).added > 0" class="file-tool-stat file-tool-stat--added">+{{ diffStats(display).added }}</span>
            <span v-if="diffStats(display).removed > 0" class="file-tool-stat file-tool-stat--removed">-{{ diffStats(display).removed }}</span>
          </span>
          <button
            v-if="openDiff && item.status === 'completed' && display.toolName !== 'file_read' && display.filePath"
            type="button"
            class="file-review-link"
            @click="openDiff(display.filePath)"
          >{{ t('desktopDiff') }}</button>
        </div>
      </div>

      <div
        v-if="showDiff(display)"
        class="file-tool-diff sb-scrollbar"
        :style="{ '--diff-line-num-ch': `${lineNumDigits(display)}ch` }"
        role="list"
      >
        <div class="file-tool-diff-body">
          <div
            v-for="(line, index) in diffRows(display)"
            :key="`${line.kind}-${index}-${'oldLine' in line ? line.oldLine ?? '' : ''}-${'newLine' in line ? line.newLine ?? '' : ''}`"
            :class="['file-tool-diff-row', `file-tool-diff-row--${line.kind}`]"
            role="listitem"
          >
            <template v-if="line.kind === 'separator'">
              <span class="file-tool-diff-separator" aria-hidden="true"></span>
            </template>
            <template v-else>
              <span class="file-tool-diff-line">{{ lineNumber(line) }}</span>
              <span class="file-tool-diff-marker" aria-hidden="true">{{ marker(line.kind) }}</span>
              <code class="file-tool-diff-code">{{ line.text || ' ' }}</code>
            </template>
          </div>
        </div>
      </div>

      <div v-if="errorText" class="file-tool-error">
        {{ errorText }}
      </div>
    </div>
  </section>
</template>

<style scoped>
.file-tool-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.file-tool {
  display: flex;
  flex-direction: column;
  border: 1px solid var(--tool-section-border);
  border-radius: 8px;
  background: var(--card-bg);
  overflow: hidden;
}

.file-tool-summary {
  display: flex;
  gap: 8px;
  align-items: center;
  min-width: 0;
  padding: 8px 10px;
  background: var(--tool-section-bg);
}

.file-tool-summary--with-body {
  border-bottom: 1px solid var(--tool-section-border);
}

.file-tool-badge {
  min-width: 54px;
  border: 1px solid var(--border-default);
  border-radius: 5px;
  background: var(--bg-subtle);
  color: var(--text-secondary);
  padding: 2px 7px;
  font-size: 11px;
  font-weight: 700;
  line-height: 1.3;
  letter-spacing: 0.02em;
  text-align: center;
  text-transform: uppercase;
  flex: 0 0 auto;
}

.file-tool-badge--create {
  border-color: var(--tool-success-border);
  background: var(--tool-success-bg);
  color: var(--tool-success-text);
}

.file-tool-badge--update {
  border-color: var(--tool-running-border);
  background: var(--tool-running-bg);
  color: var(--tool-running-text);
}

.file-tool-summary-main {
  min-width: 0;
  flex: 1 1 auto;
}

.file-tool-action {
  color: var(--text-primary);
  font-size: 13px;
  font-weight: 600;
  line-height: 1.35;
  overflow-wrap: anywhere;
}

.file-tool-path {
  color: var(--text-muted);
  font-family: var(--font-mono);
  font-size: 11.5px;
  line-height: 1.35;
  overflow-wrap: anywhere;
}

.file-tool-summary-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-left: auto;
  flex-shrink: 0;
}

.file-tool-stats {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-family: var(--font-mono);
  font-size: 11.5px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  line-height: 1;
}

.file-tool-stat--added {
  color: var(--diff-added-sign);
}

.file-tool-stat--removed {
  color: var(--diff-removed-sign);
}

.file-review-link {
  flex-shrink: 0;
  color: var(--sb-brand);
  font-size: 12px;
  font-weight: 500;
  border-radius: 4px;
  padding: 2px 6px;
  transition: background-color var(--duration-fast) ease, color var(--duration-fast) ease;
}

.file-review-link:hover {
  background: var(--primary-alpha-10);
  color: var(--sb-brand-hover);
}

.file-review-link:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 1px;
}

.file-tool-diff {
  max-width: 100%;
  max-height: clamp(12rem, 42dvh, 26rem);
  overflow: auto;
  background: var(--diff-bg);
  tab-size: 4;
}

.file-tool-diff-body {
  display: flex;
  flex-direction: column;
  min-width: 100%;
  width: max-content;
  padding: 4px 0;
}

.file-tool-diff-row {
  display: grid;
  grid-template-columns: calc(var(--diff-line-num-ch, 3ch) + 18px) 22px minmax(0, 1fr);
  align-items: stretch;
  font-family: var(--font-mono);
  font-size: 12px;
  line-height: 1.55;
  color: var(--text-primary);
}

.file-tool-diff-row--added {
  background: var(--diff-added-bg);
}

.file-tool-diff-row--removed {
  background: var(--diff-removed-bg);
}

.file-tool-diff-row--context {
  background: transparent;
  color: var(--text-secondary);
}

.file-tool-diff-row--separator {
  display: block;
  padding: 5px 10px;
  background: var(--diff-separator-bg);
}

.file-tool-diff-line {
  padding: 0 9px;
  text-align: right;
  font-variant-numeric: tabular-nums;
  white-space: pre;
  user-select: none;
  color: var(--diff-line-num);
  background: var(--diff-gutter-bg);
  border-right: 1px solid var(--diff-gutter-border);
}

.file-tool-diff-row--added .file-tool-diff-line {
  color: var(--diff-added-line-num);
  background: var(--diff-added-gutter-bg);
}

.file-tool-diff-row--removed .file-tool-diff-line {
  color: var(--diff-removed-line-num);
  background: var(--diff-removed-gutter-bg);
}

.file-tool-diff-marker {
  text-align: center;
  font-weight: 600;
  white-space: pre;
  user-select: none;
  color: var(--text-muted);
}

.file-tool-diff-row--added .file-tool-diff-marker {
  color: var(--diff-added-sign);
}

.file-tool-diff-row--removed .file-tool-diff-marker {
  color: var(--diff-removed-sign);
}

.file-tool-diff-separator {
  display: block;
  height: 1px;
  width: 100%;
  background: var(--diff-separator-border);
}

.file-tool-diff-code {
  color: inherit;
  white-space: pre;
  font: inherit;
  padding: 0 12px 0 2px;
}

.file-tool-error {
  margin: 8px 10px;
  border: 1px solid var(--tool-error-border);
  border-radius: 6px;
  background: var(--tool-error-bg);
  color: var(--tool-error-text);
  padding: 7px 9px;
  font-size: 13px;
  line-height: 1.45;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

@media (max-width: 640px) {
  .file-tool-summary {
    flex-wrap: wrap;
    padding: 7px 8px;
  }

  .file-tool-badge {
    min-width: 46px;
    padding-inline: 5px;
  }

  .file-tool-diff-row {
    grid-template-columns: calc(var(--diff-line-num-ch, 3ch) + 14px) 18px minmax(0, 1fr);
    font-size: 11.5px;
  }

  .file-tool-diff-line {
    padding: 0 7px;
  }

  .file-tool-diff-code {
    padding: 0 8px 0 2px;
  }
}
</style>
