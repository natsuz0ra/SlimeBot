<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Code2, FileDiff, FolderOpen, FolderPlus, History, Plus, Users } from 'lucide-vue-next'
import WorkspaceBranchPicker from '@/components/home/WorkspaceBranchPicker.vue'
import type { WorkspaceGitStatus } from '@/api/workspace'
import { cooperativeStatus } from '@/utils/cooperative'
import { workspaceLineTotals } from '@/utils/workspaceInspector'

const props = defineProps<{
  directory: string
  sessionId?: string
  branchBusy?: boolean
  git?: WorkspaceGitStatus
  gitFailed: boolean
  checkpointCount?: number
  canCheckpoint: boolean
  agents: { id: string; title: string; status: string; activity: string }[]
  activeAgents: number
  resizing?: boolean
}>()
const emit = defineEmits<{
  folder: []; changeDirectory: []; editor: []; launcher: []; diff: []; checkpoints: []; agents: [id?: string]
  resizeStart: [event: PointerEvent]; resizeReset: []
  branchSwitched: [sessionId: string, branch: string]
}>()
const { t, locale } = useI18n()
const english = computed(() => locale.value.startsWith('en'))
const name = computed(() => props.directory.split(/[\\/]/).filter(Boolean).pop() || props.directory)
const totals = computed(() => workspaceLineTotals(props.git))
</script>

<template>
  <aside class="utility-rail" :class="{ 'utility-rail--resizing': resizing }" :aria-label="t('desktopUtilityRail')">
    <div
      class="utility-rail-resize-handle"
      :class="{ 'is-resizing': resizing }"
      role="separator"
      aria-orientation="vertical"
      :aria-label="t('workspaceResize')"
      @pointerdown="emit('resizeStart', $event)"
      @dblclick="emit('resizeReset')"
    />
    <section class="utility-card glass-card motion-cascade">
      <div class="utility-dir">
        <button type="button" class="utility-row min-w-0" :title="directory || t('desktopChooseDirectory')"
          @click="directory ? emit('folder') : emit('changeDirectory')">
          <span class="utility-row-icon" aria-hidden="true"><FolderOpen :size="15" /></span>
          <span class="utility-row-label truncate">{{ name || t('desktopChooseDirectory') }}</span>
        </button>
        <button v-if="directory" type="button" class="desktop-icon" :aria-label="t(sessionId ? 'desktopDirectoryForNewChat' : 'desktopChooseDirectory')"
          :title="t(sessionId ? 'desktopDirectoryForNewChat' : 'desktopChooseDirectory')" @click="emit('changeDirectory')"><FolderPlus :size="14" /></button>
      </div>
      <button type="button" class="utility-row" :disabled="!directory" @click="emit('editor')">
        <span class="utility-row-icon" aria-hidden="true"><Code2 :size="15" class="utility-editor" /></span>
        <span class="utility-row-label truncate">{{ t('desktopOpenEditor') }}</span>
      </button>
      <button type="button" class="utility-row" @click="emit('launcher')">
        <span class="utility-row-icon" aria-hidden="true"><Plus :size="15" /></span>
        <span class="utility-row-label truncate">{{ t('desktopOpenInspector') }}</span>
      </button>
      <hr>
      <WorkspaceBranchPicker :session-id="sessionId" :branch="git?.branch || (gitFailed ? t('workspaceLoadFailed') : '—')"
        :available="Boolean(git?.isRepo && !gitFailed)" :busy="branchBusy" @switched="(id, branch) => emit('branchSwitched', id, branch)" />
      <button type="button" class="utility-row" :disabled="!canCheckpoint" @click="emit('checkpoints')">
        <span class="utility-row-icon" aria-hidden="true"><History :size="15" /></span>
        <span class="utility-row-label grow truncate">{{ t('checkpoints.title') }}</span>
        <code class="utility-row-value">{{ checkpointCount ?? '—' }}</code>
      </button>
      <button type="button" class="utility-row" @click="emit('diff')">
        <span class="utility-row-icon" aria-hidden="true"><FileDiff :size="15" /></span>
        <span class="utility-row-label grow truncate">{{ t('desktopChanges') }}</span>
        <code v-if="git?.isRepo && !gitFailed" :title="totals.partial ? t('workspaceTruncated') : undefined" class="utility-stats">
          <span>+{{ totals.added }}</span><span>−{{ totals.deleted }}</span><span v-if="totals.partial">…</span>
        </code>
        <code v-else class="utility-row-value">—</code>
      </button>
    </section>
    <section class="utility-card glass-card motion-cascade" style="--reveal-index: 1">
      <button class="utility-row utility-agent-heading" type="button" @click="emit('agents')">
        <span class="utility-row-icon" aria-hidden="true"><Users :size="15" /></span>
        <span class="utility-row-label grow truncate">{{ t('desktopAgents') }}</span>
        <code v-if="activeAgents" class="utility-row-value">{{ activeAgents }}</code>
      </button>
      <button v-for="agent in agents" :key="agent.id" type="button" class="utility-agent" @click="emit('agents', agent.id)">
        <span class="truncate">{{ agent.title }}</span>
        <small class="truncate" :title="agent.activity">{{ cooperativeStatus(agent.status, english) }}<template v-if="agent.activity"> · {{ agent.activity }}</template></small>
      </button>
      <p v-if="!agents.length" class="utility-empty">{{ t('desktopNoAgents') }}</p>
    </section>
    <slot name="progress" />
  </aside>
</template>

<style scoped>
.utility-rail { position: absolute; top: 0; right: 12px; z-index: 12; width: var(--utility-rail-width, 206px); max-height: 100%; padding: 12px 2px 12px 6px; display: flex; flex-direction: column; gap: 10px; overflow-y: auto; scrollbar-width: none; -ms-overflow-style: none; pointer-events: none; }
.utility-rail::-webkit-scrollbar { display: none; }
.utility-rail--resizing { transition: none !important; }
.utility-rail-resize-handle { position: absolute; top: 12px; left: 0; bottom: 12px; width: 7px; z-index: 14; cursor: col-resize; pointer-events: auto; }
.utility-rail-resize-handle::after { content: ''; position: absolute; top: 0; bottom: 0; left: 2px; width: 2px; border-radius: 999px; background: transparent; transition: background 140ms ease; }
.utility-rail-resize-handle:hover::after, .utility-rail-resize-handle.is-resizing::after { background: var(--primary-alpha-38); }
.utility-card { display: flex; flex-direction: column; gap: 2px; padding: 6px; border-radius: 12px; pointer-events: auto; }
.utility-card hr { margin: 4px 8px; border: 0; border-top: 1px solid var(--border-subtle); }
.utility-dir { display: flex; align-items: center; gap: 2px; min-width: 0; }
.utility-row { display: flex; align-items: center; gap: 8px; width: 100%; min-width: 0; padding: 6px 8px; min-height: 30px; border-radius: 7px; text-align: left; font-size: 12px; line-height: 1.25; }
.utility-row-icon { display: inline-flex; align-items: center; justify-content: center; width: 16px; height: 16px; flex-shrink: 0; color: var(--text-muted); }
.utility-row-icon svg { display: block; flex-shrink: 0; }
.utility-row-label { min-width: 0; line-height: 1.25; }
.utility-row-value { flex-shrink: 0; font-family: var(--font-mono); font-size: 11px; line-height: 1; color: var(--text-secondary); font-variant-numeric: tabular-nums; }
.utility-row .utility-editor { color: var(--sb-brand); }
.utility-row:disabled { opacity: .55; cursor: default; }
button.utility-row:not(:disabled):hover, .utility-agent:hover { background: var(--bg-hover); }
.utility-empty, .utility-agent small { color: var(--text-secondary); }
.utility-empty { padding: 1px 8px 5px; font-size: 11px; }
.utility-stats { white-space: nowrap; display: inline-flex; align-items: center; gap: 4px; font-family: var(--font-mono); font-size: 11px; line-height: 1; font-variant-numeric: tabular-nums; }
.utility-stats span:first-child { color: var(--tool-success-text); }
.utility-stats span:nth-child(2) { color: var(--tool-error-text); }
.utility-agent { display: flex; flex-direction: column; min-width: 0; padding: 5px 8px; border: 1px solid var(--border-subtle); border-radius: 8px; text-align: left; font-size: 12px; }
.utility-agent small { font-size: 11px; }
.utility-agent-heading { color: var(--text-secondary); }
.utility-agent-heading .utility-row-value { color: var(--sb-brand); }
</style>
