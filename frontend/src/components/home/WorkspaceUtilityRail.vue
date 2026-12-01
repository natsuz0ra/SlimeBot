<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Code2, FileDiff, FolderOpen, FolderPlus, GitBranch, History, Plus, Users } from 'lucide-vue-next'
import type { WorkspaceGitStatus } from '@/api/workspace'
import { cooperativeStatus } from '@/utils/cooperative'
import { workspaceLineTotals } from '@/utils/workspaceInspector'

const props = defineProps<{
  directory: string
  existingSession: boolean
  git?: WorkspaceGitStatus
  gitFailed: boolean
  checkpointCount?: number
  canCheckpoint: boolean
  agents: { id: string; title: string; status: string; activity: string }[]
  activeAgents: number
}>()
const emit = defineEmits<{
  folder: []; changeDirectory: []; editor: []; launcher: []; diff: []; checkpoints: []; agents: [id?: string]
}>()
const { t, locale } = useI18n()
const english = computed(() => locale.value.startsWith('en'))
const name = computed(() => props.directory.split(/[\\/]/).filter(Boolean).pop() || props.directory)
const totals = computed(() => workspaceLineTotals(props.git))
</script>

<template>
  <aside class="utility-rail sb-scrollbar" :aria-label="t('desktopUtilityRail')">
    <section class="utility-card glass-card motion-cascade">
      <div class="utility-dir">
        <button type="button" class="utility-row min-w-0" :title="directory || t('desktopChooseDirectory')"
          @click="directory ? emit('folder') : emit('changeDirectory')">
          <FolderOpen :size="15" /><span class="truncate">{{ name || t('desktopChooseDirectory') }}</span>
        </button>
        <button v-if="directory" type="button" class="desktop-icon" :aria-label="t(existingSession ? 'desktopDirectoryForNewChat' : 'desktopChooseDirectory')"
          :title="t(existingSession ? 'desktopDirectoryForNewChat' : 'desktopChooseDirectory')" @click="emit('changeDirectory')"><FolderPlus :size="14" /></button>
      </div>
      <button type="button" class="utility-row" :disabled="!directory" @click="emit('editor')">
        <Code2 :size="15" class="utility-editor" />{{ t('desktopOpenEditor') }}
      </button>
      <button type="button" class="utility-row" @click="emit('launcher')">
        <Plus :size="15" />{{ t('desktopOpenInspector') }}
      </button>
      <hr>
      <div class="utility-row utility-branch" :title="git?.branch">
        <GitBranch :size="15" /><code class="truncate">{{ git?.branch || (gitFailed ? t('workspaceLoadFailed') : '—') }}</code>
      </div>
      <button type="button" class="utility-row" :disabled="!canCheckpoint" @click="emit('checkpoints')">
        <History :size="15" /><span class="grow">{{ t('checkpoints.title') }}</span><code>{{ checkpointCount ?? '—' }}</code>
      </button>
      <button type="button" class="utility-row" @click="emit('diff')">
        <FileDiff :size="15" /><span class="grow">{{ t('desktopChanges') }}</span>
        <code v-if="git?.isRepo && !gitFailed" :title="totals.partial ? t('workspaceTruncated') : undefined" class="utility-stats">
          <span>+{{ totals.added }}</span><span>−{{ totals.deleted }}</span><span v-if="totals.partial">…</span>
        </code>
        <span v-else>—</span>
      </button>
    </section>
    <section class="utility-card glass-card motion-cascade" style="--reveal-index: 1">
      <button class="utility-row utility-agent-heading" type="button" @click="emit('agents')">
        <Users :size="15" /><span class="grow">{{ t('desktopCollaboration') }}</span><code v-if="activeAgents">{{ activeAgents }}</code>
      </button>
      <button v-for="agent in agents" :key="agent.id" type="button" class="utility-agent" @click="emit('agents', agent.id)">
        <span class="truncate">{{ agent.title }}</span>
        <small class="truncate" :title="agent.activity">{{ cooperativeStatus(agent.status, english) }}<template v-if="agent.activity"> · {{ agent.activity }}</template></small>
      </button>
      <p v-if="!agents.length" class="utility-empty">{{ t('desktopNoAgents') }}</p>
    </section>
  </aside>
</template>

<style scoped>
.utility-rail { width: 212px; flex: 0 0 212px; min-width: 0; padding: 12px 12px 12px 4px; display: flex; flex-direction: column; gap: 10px; overflow: auto; }
.utility-card { display: flex; flex-direction: column; gap: 2px; padding: 6px; border-radius: 12px; }
.utility-card hr { margin: 4px 6px; border: 0; border-top: 1px solid var(--border-subtle); }
.utility-dir { display: flex; align-items: center; gap: 2px; }
.utility-row { display: flex; align-items: center; gap: 7px; width: 100%; padding: 6px 7px; min-height: 29px; border-radius: 7px; text-align: left; font-size: 12px; }
.utility-row svg { flex-shrink: 0; color: var(--text-muted); }
.utility-row .utility-editor { color: var(--sb-brand); }
.utility-row:disabled { opacity: .55; cursor: default; }
button.utility-row:not(:disabled):hover, .utility-agent:hover { background: var(--bg-hover); }
.utility-branch, .utility-empty, .utility-agent small { color: var(--text-secondary); }
.utility-empty { padding: 1px 7px 5px; font-size: 11px; }
.utility-stats { white-space: nowrap; display: flex; gap: 4px; font-size: 11px; }
.utility-stats span:first-child { color: var(--tool-success-text); }
.utility-stats span:nth-child(2) { color: var(--tool-error-text); }
.utility-agent { display: flex; flex-direction: column; min-width: 0; padding: 5px 7px; border: 1px solid var(--border-subtle); border-radius: 8px; text-align: left; font-size: 12px; }
.utility-agent small { font-size: 11px; }
.utility-agent-heading { color: var(--text-secondary); }
.utility-agent-heading code { color: var(--sb-brand); }
</style>
