import { computed, type MaybeRefOrGetter, toValue } from 'vue'
import { mdiBookOpenOutline, mdiCalendarClockOutline, mdiCogPlayOutline, mdiConsoleLine, mdiFileDocumentOutline, mdiFileEditOutline, mdiFilePlusOutline, mdiFileSearchOutline, mdiFormatListChecks, mdiHelpCircleOutline, mdiLockOutline, mdiServerNetwork, mdiSourceBranch, mdiWeb, mdiWebBox } from '@mdi/js'
import type { ToolCallItem } from '../../api/chat'
import { buildToolCallSummary, extractToolReason } from '../../utils/toolDisplay'

type Translate = (key: string) => string

export function getToolCallIcon(toolName: string) {
  if (toolName === 'exec') return mdiConsoleLine
  if (
    toolName === 'run_subagent' ||
    toolName === 'spawn_agent' ||
    toolName === 'send_message' ||
    toolName === 'wait_agents' ||
    toolName === 'wait_team' ||
    toolName === 'list_agents' ||
    toolName === 'interrupt_agent' ||
    toolName === 'read_agent_result' ||
    toolName === 'validate_artifact' ||
    toolName === 'inspect_artifact' ||
    toolName === 'integrate_artifact'
  ) return mdiSourceBranch
  if (toolName === 'team_task') return mdiFormatListChecks
  if (toolName === 'http_request' || toolName === 'web_search') return mdiWeb
  if (toolName === 'grep' || toolName === 'glob' || toolName === 'search_files') return mdiFileSearchOutline
  if (toolName === 'web_extract' || toolName === 'html_render') return mdiWebBox
  if (toolName === 'skills') return mdiBookOpenOutline
  if (toolName === 'todo') return mdiFormatListChecks
  if (toolName === 'process') return mdiCogPlayOutline
  if (toolName === 'schedule') return mdiCalendarClockOutline
  if (toolName === 'ask_questions') return mdiHelpCircleOutline
  if (toolName === 'request_secret') return mdiLockOutline
  if (toolName === 'file_read') return mdiFileDocumentOutline
  if (toolName === 'file_edit') return mdiFileEditOutline
  if (toolName === 'file_write') return mdiFilePlusOutline
  return mdiServerNetwork
}

export function getToolCallLabel(toolName: string, t: Translate) {
  if (toolName === 'exec') return t('toolExec')
  if (toolName === 'http_request') return t('toolHttpRequest')
  if (toolName === 'web_search') return t('toolWebSearch')
  if (toolName === 'session_search') return t('toolSessionSearch')
  if (toolName === 'html_render') return t('toolHtmlRender')
  if (toolName === 'grep') return t('toolGrep')
  if (toolName === 'glob') return t('toolGlob')
  if (toolName === 'search_files') return t('toolSearchFiles')
  if (toolName === 'web_extract') return t('toolWebExtract')
  if (toolName === 'skills') return t('toolSkills')
  if (toolName === 'todo') return t('toolTodo')
  if (toolName === 'process') return t('toolProcess')
  if (toolName === 'schedule') return t('toolSchedule')
  if (toolName === 'run_subagent') return t('toolRunSubagent')
  if (toolName === 'spawn_agent') return t('toolSpawnAgent')
  if (toolName === 'send_message') return t('toolSendAgentMessage')
  if (toolName === 'wait_agents') return t('toolWaitAgents')
  if (toolName === 'wait_team') return t('toolWaitTeam')
  if (toolName === 'list_agents') return t('toolListAgents')
  if (toolName === 'interrupt_agent') return t('toolInterruptAgent')
  if (toolName === 'read_agent_result') return t('toolReadAgentResult')
  if (toolName === 'team_task') return t('toolTeamTask')
  if (toolName === 'validate_artifact') return t('toolValidateArtifact')
  if (toolName === 'inspect_artifact') return t('toolInspectArtifact')
  if (toolName === 'integrate_artifact') return t('toolIntegrateArtifact')
  if (toolName === 'ask_questions') return t('toolAskQuestions')
  if (toolName === 'request_secret') return t('toolRequestSecret')
  if (toolName === 'file_read') return t('toolFileRead')
  if (toolName === 'file_edit') return t('toolFileEdit')
  if (toolName === 'file_write') return t('toolFileWrite')
  return toolName
}

export function getToolCallCommandLabel(toolName: string, command: string, t: Translate) {
  const label = getToolCallLabel(toolName, t)
  const trimmed = command.trim()
  if (label !== toolName || !trimmed || trimmed === toolName) return ''
  return trimmed
}

export function getToolCallStatusLabel(status: ToolCallItem['status'], t: Translate) {
  switch (status) {
    case 'pending': return t('toolCallPending')
    case 'reviewing': return t('toolCallReviewing')
    case 'executing': return t('toolCallExecuting')
    case 'completed': return t('toolCallCompleted')
    case 'rejected': return t('toolCallRejected')
    case 'error': return t('toolCallError')
    default: return ''
  }
}

export function getToolCallStatusTone(status: ToolCallItem['status']) {
  switch (status) {
    case 'pending': return 'pending'
    case 'reviewing': return 'executing'
    case 'executing': return 'executing'
    case 'completed': return 'success'
    case 'rejected':
    case 'error': return 'error'
    default: return 'default'
  }
}

export function useToolCallDisplay(item: MaybeRefOrGetter<ToolCallItem>, t: Translate) {
  const toolIcon = computed(() => getToolCallIcon(toValue(item).toolName))
  const toolLabel = computed(() => getToolCallLabel(toValue(item).toolName, t))
  const toolCommandLabel = computed(() => getToolCallCommandLabel(toValue(item).toolName, toValue(item).command, t))
  const statusLabel = computed(() => getToolCallStatusLabel(toValue(item).status, t))
  const statusTone = computed(() => getToolCallStatusTone(toValue(item).status))
  const toolReason = computed(() => {
    const call = toValue(item)
    return call.toolName === 'request_secret' ? '' : extractToolReason(call.params)
  })
  const toolSummary = computed(() => buildToolCallSummary(toValue(item)))

  const statusDotClass = computed(() => `status-dot-${statusTone.value}`)
  const statusTextClass = computed(() => `tool-status-text tool-status-text-${statusTone.value}`)

  return {
    toolIcon,
    toolLabel,
    toolCommandLabel,
    toolSummary,
    toolReason,
    statusLabel,
    statusDotClass,
    statusTextClass,
  }
}
