<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, toRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { isAxiosError } from 'axios'
import { apiClient } from '@/api/client'
import { Archive, ArchiveRestore, CalendarClock, Download, GitFork, List, PanelBottom, PanelLeftOpen, PanelRight, Paperclip, Pencil, Pin, PinOff, Trash2, TriangleAlert, X } from 'lucide-vue-next'

import SecretRequestDrawer from '@/components/chat/SecretRequestDrawer.vue'
import TodoPanel from '@/components/chat/TodoPanel.vue'
import ChatComposer from '@/components/chat/ChatComposer.vue'
import TerminalDrawer from '@/components/chat/TerminalDrawer.vue'
import SessionExportDialog from '@/components/chat/SessionExportDialog.vue'
import WorkspaceDrawer from '@/components/chat/WorkspaceDrawer.vue'
import ChatCheckpointDialog from '@/components/chat/ChatCheckpointDialog.vue'
import CooperativePanel from '@/components/chat/CooperativePanel.vue'
import SessionSearchBar from '@/components/chat/SessionSearchBar.vue'
import type { SessionContentMatch } from '@/api/chat'
import type { SessionSearchTarget } from '@/utils/sessionSearchHighlight'
import { liveTurnMetrics } from '../../../shared/chat-protocol/turnMetrics.js'
import ChatMessageList from '@/components/chat/ChatMessageList.vue'
import ToolCallCard from '@/components/chat/ToolCallCard.vue'
import HomeDialogs from '@/components/home/HomeDialogs.vue'
import HomeHeaderBar from '@/components/home/HomeHeaderBar.vue'
import SettingsModal from '@/components/home/SettingsModal.vue'
import WorkspaceInspector from '@/components/home/WorkspaceInspector.vue'
import WorkspaceBrowser from '@/components/home/WorkspaceBrowser.vue'
import WorkspaceUtilityRail from '@/components/home/WorkspaceUtilityRail.vue'
import ChatSearchDialog from '@/components/home/ChatSearchDialog.vue'
import ScheduledTasksWorkspace from '@/components/home/ScheduledTasksWorkspace.vue'
import HomeSidebar from '@/components/home/HomeSidebar.vue'
import AppLogo from '@/components/ui/AppLogo.vue'
import AppDialog from '@/components/ui/AppDialog.vue'
import { provideChatContext, type ToolCallLocation } from '@/composables/chat/useChatContext'
import { useHomeChatPage } from '@/composables/home/useHomeChatPage'
import { useHomeShortcuts } from '@/composables/home/useHomeShortcuts'
import { useShortcutSettings } from '@/composables/useShortcutSettings'
import { formatActionShortcut, formatTooltipWithShortcut } from '@/utils/shortcuts'
import { useHomeTransitions } from '@/composables/home/useHomeTransitions'
import { useResizablePanel } from '@/composables/home/useResizablePanel'
import { useUpdateNotice } from '@/composables/useUpdateNotice'
import UpdateInstallDialog from '@/components/settings/UpdateInstallDialog.vue'
import type { UpdateJobStatus } from '@/types/update'
import { imageLightboxState } from '@/composables/useImageLightbox'
import { useTheme } from '@/composables/useTheme'
import { useToast } from '@/composables/useToast'
import { CHAT_CONTENT_MAX_WIDTH, resolveChatLaneLayout } from '@/utils/chatLaneLayout'
import { useTerminalStore } from '@/stores/terminal'
import { extractTerminalCommand, canStageTerminalCommand } from '@/utils/terminalLink'
import { acpAPI } from '@/api/acp'
import { messagePlatformAPI } from '@/api/messagePlatform'
import { skillsAPI } from '@/api/skills'
import { isUpdateJobActive, quickUpdateAction } from '@/utils/updateStatus'
import { sessionAPI, type HistoryNavItem, type SessionItem } from '@/api/chat'
import { checkpointAPI } from '@/api/checkpoints'
import {
  findDirectoryLinks,
  inspectionState,
  resolveWorkspaceFilePreviewPath,
  resolveWorkspacePath,
  shouldToggleCloseAgentInspector,
  subscribeBrowserReveal,
  workspaceAccess,
  type InspectorAction,
  type InspectorTab,
  type WorkspaceFileRequest,
} from '@/utils/workspaceInspector'
import { canManageSession, isMessagePlatformSessionId } from '@/utils/messagePlatformSessions'
import type { MessagePlatformConfig, SettingsTabKey, SkillItem } from '@/types/settings'
import { getSlashCommands, type WorkspaceCommand } from '@/utils/slashCommands'
import { workspaceAPI, type WorkspaceGitStatus } from '@/api/workspace'
import type { RailAgentSummary } from '@/utils/cooperative'
import { buildReplyPreview, cleanAssistantReply, parseUserMessageReplyReference, type ComposerReplyReference } from '@/utils/composerReply'

const props = defineProps<{ desktopCloseDialogVisible?: boolean }>()
const {
  t,
  store,
  ui,
  models,
  sessions,
  composer,
  tools,
  network,
  scroll,
} = useHomeChatPage()

const searchVisible = ref(false)
const globalSearchQuery = ref<string>()
const sessionSearchVisible = ref(false)
const sessionSearchBar = ref<InstanceType<typeof SessionSearchBar>>()
const sessionSearchTarget = ref<SessionSearchTarget>()
const waitingInteraction = computed(() => store.pendingApprovalToolCallIds.length > 0 || !!store.pendingQuestions)
const latestTurnMetrics = computed(() => {
  const batches = store.replyBatches
  for (let i = batches.length - 1; i >= 0; i--) {
    const batch = batches[i]!
    if (store.waiting && batch.metricsTracker) return liveTurnMetrics(batch.metricsTracker)
    if (batch.metrics) return batch.metrics
  }
  return null
})
const userPromptHistory = computed(() =>
  store.messages
    .filter(message => message.role === 'user' && message.content.trim())
    .map(message => message.content),
)
const approvalFocus = ref<string>()
let unsubscribeFocusSession: (() => void) | undefined
const shortcutsHelpVisible = ref(false)
const settingsInitialTab = ref<SettingsTabKey>('basic')
const settingsSkillId = ref('')
const composerRef = ref<InstanceType<typeof ChatComposer> | null>(null)
const rollingBackMessage = ref(false)
const rollbackComposerSessionId = ref('')
const composerFooterRef = ref<HTMLElement | null>(null)
const welcomeComposerRef = ref<HTMLElement | null>(null)
watch(() => ui.isEmptySession, async (empty, wasEmpty) => {
  const welcome = welcomeComposerRef.value
  if (empty || !wasEmpty || !welcome || !store.waiting || !store.messages[0]?.clientSubmissionId
    || window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return
  const start = welcome.getBoundingClientRect()
  await nextTick()
  const footer = composerFooterRef.value
  const target = footer?.querySelector<HTMLElement>('.composer-shell')
  if (!target || !footer) return
  const end = target.getBoundingClientRect()
  const dy = start.top + start.height / 2 - end.top - end.height / 2
  const easing = 'cubic-bezier(0.22, 1, 0.36, 1)'
  target.animate?.([{ transform: `translateY(${dy}px)` }, { transform: 'none' }], { duration: 320, easing })
  footer.parentElement?.querySelector('.chat-content-scroll')?.animate?.([
    { opacity: 0, transform: 'translateY(10px)' },
    { opacity: 1, transform: 'none' },
  ], { duration: 240, easing })
})
const composerFooterHeight = ref(0)
const effectiveComposerFooterHeight = computed(() =>
  sessions.isMessagePlatformSession ? 0 : composerFooterHeight.value,
)
watch(composerFooterRef, (footer, _, onCleanup) => {
  if (footer?.offsetHeight) composerFooterHeight.value = footer.offsetHeight
  if (!footer) return
  const observer = new ResizeObserver(() => {
    if (footer.offsetHeight) composerFooterHeight.value = footer.offsetHeight
  })
  observer.observe(footer)
  onCleanup(() => observer.disconnect())
}, { flush: 'post' })
const chatColumnRef = ref<HTMLElement | null>(null)
const chatColumnWidth = ref(0)
watch(chatColumnRef, (column, _, onCleanup) => {
  chatColumnWidth.value = column?.clientWidth ?? 0
  if (!column) return
  const observer = new ResizeObserver(() => { chatColumnWidth.value = column.clientWidth })
  observer.observe(column)
  onCleanup(() => observer.disconnect())
}, { flush: 'post' })
const terminalRef = ref<InstanceType<typeof TerminalDrawer>>()
const terminal = useTerminalStore()
const dragDepth = ref(0)
const route = useRoute()
const router = useRouter()
const isTasksWorkspace = computed(() => route.name === 'tasks')
const canAcceptChatDrop = computed(() => (
  !isTasksWorkspace.value
  && !sessions.isMessagePlatformSession
  && !composer.currentSessionPlanConfirmationVisible
))
const isDragOver = computed(() => dragDepth.value > 0 && canAcceptChatDrop.value)
const checkpointSessionId = ref<string>()
const checkpointSession = computed(() => {
  const session = sessions.currentSession
  if (sessions.canManageCurrentSession && !sessions.isMessagePlatformSession && session?.workingDirectory?.trim() && !isTasksWorkspace.value) return session
})
const privacyMappingTarget = ref<{ id: string; name: string; busy: boolean; error: string }>()
const announcePrivacyMappingCleared = ref(false)
const toast = useToast()
const exportSession = ref<SessionItem>()
const pinning = new Set<string>()
const archiving = new Set<string>()
const skills = ref<SkillItem[]>([])
const configuredPlatforms = ref<MessagePlatformConfig[]>([])
let platformConfigsRequest: AbortController | undefined
const slashCommands = computed(() => getSlashCommands(
  skills.value, command => t(`slashCommand.${command}`), name => t('slashSkillPrompt', { name }),
))
const floatingSession = computed(() => store.sessions.find(session => session.id === sessions.activeSessionMenu?.id))
const floatingSessionMenuRef = ref<HTMLElement | null>(null)

function clampFloatingSessionMenu() {
  const menu = floatingSessionMenuRef.value
  const active = sessions.activeSessionMenu
  if (!menu || !active) return
  const width = menu.offsetWidth
  const height = menu.offsetHeight
  if (!width && !height) return
  const nextX = Math.max(8, Math.min(active.x, window.innerWidth - width - 8))
  const nextY = Math.max(8, Math.min(active.y, window.innerHeight - height - 8))
  if (nextX !== active.x || nextY !== active.y) {
    sessions.activeSessionMenu = { ...active, x: nextX, y: nextY }
  }
}

watch(
  [floatingSessionMenuRef, () => sessions.activeSessionMenu?.id, () => sessions.activeSessionMenu?.x, () => sessions.activeSessionMenu?.y],
  () => {
    clampFloatingSessionMenu()
  },
  { flush: 'post' },
)
const acpAgentName = computed(() => {
  const agentId = sessions.currentSession?.acpAgentId
  if (!agentId) return undefined
  return models.acpAgents.find(agent => agent.id === agentId)?.name || agentId
})
const resettingACPSession = ref(false)

async function resetACPSession() {
  const sessionId = store.currentSessionId
  if (!sessionId || resettingACPSession.value) return
  resettingACPSession.value = true
  try {
    await acpAPI.reset(sessionId)
    toast.success(t('acpRestartSuccess'))
    await store.loadSessions()
  } catch {
    toast.error(t('acpRestartFailed'))
  } finally {
    resettingACPSession.value = false
  }
}
const RAIL_VISIBLE_STORAGE_KEY = 'slimebot:layout:rail-visible'
const INSPECTOR_TAB_STORAGE_KEY = 'slimebot:layout:inspector-tab'
const INSPECTOR_WIDE_STORAGE_KEY = 'slimebot:layout:inspector-wide'

function readLayoutBoolean(key: string, fallback: boolean) {
  if (typeof localStorage === 'undefined') return fallback
  try {
    const raw = localStorage.getItem(key)
    if (raw === 'true') return true
    if (raw === 'false') return false
  } catch { /* ignore */ }
  return fallback
}

function readLayoutInspectorTab(): InspectorTab | null {
  if (typeof localStorage === 'undefined') return null
  try {
    const raw = localStorage.getItem(INSPECTOR_TAB_STORAGE_KEY)
    if (raw === 'diff' || raw === 'agents' || raw === 'files') return raw
  } catch { /* ignore */ }
  return null
}

function writeLayoutItem(key: string, value: string | null) {
  if (typeof localStorage === 'undefined') return
  try {
    if (value === null) localStorage.removeItem(key)
    else localStorage.setItem(key, value)
  } catch { /* ignore */ }
}

const railVisible = ref(readLayoutBoolean(RAIL_VISIBLE_STORAGE_KEY, true))
const {
  width: utilityRailWidth,
  resizing: utilityRailResizing,
  startResize: startUtilityRailResize,
  resetWidth: resetUtilityRailWidth,
} = useResizablePanel({
  storageKey: 'slimebot:rail-width',
  defaultWidth: 206,
  minWidth: 180,
  maxWidth: () => (typeof window === 'undefined' ? 360 : Math.min(360, Math.round(window.innerWidth * 0.35))),
  edge: 'left',
})
const hasChatSession = computed(() => Boolean(store.currentSessionId))
const sessionInspectorTab = ref<InspectorTab | null>(readLayoutInspectorTab())
// A draft starts clear, but an explicit file preview or /workspace can still open it.
const draftInspectorTab = ref<InspectorTab | null>(null)
watch(hasChatSession, () => { draftInspectorTab.value = null })
const inspectorTab = computed({
  get: () => hasChatSession.value ? sessionInspectorTab.value : draftInspectorTab.value,
  set: (tab: InspectorTab | null) => {
    if (hasChatSession.value) sessionInspectorTab.value = tab
    else draftInspectorTab.value = tab
  },
})
const preferredInspectorWide = ref(sessionInspectorTab.value !== null && readLayoutBoolean(INSPECTOR_WIDE_STORAGE_KEY, false))
const browserWide = ref<boolean>()
const inspectorWide = computed({
  get: () => browserWide.value ?? preferredInspectorWide.value,
  set: (wide: boolean) => {
    browserWide.value = undefined
    preferredInspectorWide.value = wide
  },
})
const browser = window.slimebotDesktop?.browser
const inspectorRef = ref<InstanceType<typeof WorkspaceInspector> | null>(null)
const browserSessionId = computed(() => store.currentSessionId || 'new_chat')
let unsubscribeBrowserReveal: (() => void) | undefined
onMounted(() => {
  unsubscribeBrowserReveal = subscribeBrowserReveal(browser, () => isTasksWorkspace.value ? '' : store.currentSessionId ?? '', wide => {
    openInspector('browser')
    browserWide.value = wide
  })
})
onUnmounted(() => unsubscribeBrowserReveal?.())
watch(railVisible, (value) => writeLayoutItem(RAIL_VISIBLE_STORAGE_KEY, String(value)))
watch(sessionInspectorTab, (value) => writeLayoutItem(INSPECTOR_TAB_STORAGE_KEY, value === 'diff' || value === 'agents' || value === 'files' ? value : null))
watch([browserSessionId, inspectorTab], () => { browserWide.value = undefined }, { flush: 'sync' })
watch(preferredInspectorWide, (value) => writeLayoutItem(INSPECTOR_WIDE_STORAGE_KEY, String(value)))
const inspectorButton = ref<HTMLButtonElement>()
const focusedAgent = ref<{ id: string }>()
const selectedTool = ref<ToolCallLocation>()
const directAgentTool = computed(() => selectedTool.value && tools.getReplyToolItem(selectedTool.value.messageId, selectedTool.value.toolCallId))
const requestedPath = ref('')
const requestedFile = ref<WorkspaceFileRequest>()
let fileRequestNonce = 0
const agentSummary = ref<RailAgentSummary>({
  current: [], historical: [], active: 0, approvals: 0,
})
const checkpointCount = ref<number>()
const gitStatus = ref<WorkspaceGitStatus>()
const gitLoading = ref(false)
const gitFailed = ref(false)
const gitAccessDenied = ref(false)
const workspaceDirectory = computed(() => store.currentWorkingDirectory.trim())
const previewDirectory = computed(() => workspaceDirectory.value || requestedFile.value?.directory || '')
const terminalMaximized = computed(() => terminal.isOpen && terminal.isMaximized)
const layout = computed(() => inspectionState(
  hasChatSession.value && railVisible.value && !terminalMaximized.value, inspectorTab.value, inspectorWide.value, ui.drawerOpen,
))
const railToggling = ref(false)
let railToggleTimer: number | undefined
watch(() => layout.value.rail, () => {
  railToggling.value = true
  window.clearTimeout(railToggleTimer)
  railToggleTimer = window.setTimeout(() => { railToggling.value = false }, 240)
})
onUnmounted(() => { window.clearTimeout(railToggleTimer) })
const chatLaneLayout = computed(() => resolveChatLaneLayout({
  containerWidth: chatColumnWidth.value,
  hasUtilityRail: layout.value.rail,
  utilityRailWidth: utilityRailWidth.value,
}))
const platform = window.slimebotDesktop?.platform
const access = workspaceAccess(platform)
const editorAvailable = ref(false)
let statusRequest: AbortController | undefined
let checkpointRequest: AbortController | undefined

async function refreshWorkspace() {
  await Promise.all([refreshGitStatus(), refreshCheckpointCount()])
}

function refreshInspector() {
  if (inspectorTab.value === 'diff') void refreshGitStatus(true)
  void refreshCheckpointCount()
}

function onBranchSwitched(id: string, branch: string) {
  if (id === store.currentSessionId && gitStatus.value) {
    requestedPath.value = ''
    requestedFile.value = undefined
    gitStatus.value = { ...gitStatus.value, branch, changes: [], truncated: false }
  }
  void refreshWorkspace()
}

async function refreshCheckpointCount() {
  checkpointRequest?.abort()
  const id = checkpointSession.value?.id
  if (!id || isTasksWorkspace.value) return
  const request = new AbortController()
  checkpointRequest = request
  try {
    const list = await checkpointAPI.list(id, request.signal)
    if (!request.signal.aborted) checkpointCount.value = list?.length ?? 0
  } catch {
    if (!request.signal.aborted) checkpointCount.value = undefined
  }
}

function openCheckpoints() {
  if (checkpointSession.value) checkpointSessionId.value = checkpointSession.value.id
  else toast.warning(t('slashNeedsWorkspace'))
}

function openInspector(action: InspectorAction, focus?: string) {
  if (action === 'terminal') {
    if (!terminal.isOpen) void toggleTerminal()
    return
  }
  if (action === 'checkpoints') {
    openCheckpoints()
    return
  }
  if (action !== 'files') requestedFile.value = undefined
  if (action === 'diff') requestedPath.value = focus ? resolveWorkspacePath(workspaceDirectory.value, focus, platform === 'win32') ?? '' : ''
  if (action === 'agents') {
    focusedAgent.value = focus ? { id: focus } : undefined
    selectedTool.value = undefined
  }
  inspectorTab.value = action
  if (action === 'diff') void refreshGitStatus(true)
}

function openWorkspaceFile(path: string, lineStart?: number, lineEnd?: number) {
  const previewPath = resolveWorkspaceFilePreviewPath(workspaceDirectory.value, path, platform === 'win32')
  if (!previewPath) {
    toast.warning(t(workspaceDirectory.value ? 'workspaceInvalid' : 'slashNeedsWorkspace'))
    return
  }
  const directory = workspaceDirectory.value || previewPath.slice(0, previewPath.lastIndexOf('/') + 1)
  requestedFile.value = { path: previewPath, lineStart, lineEnd, nonce: ++fileRequestNonce, directory }
  openInspector('files')
}

async function closeInspector() {
  if (inspectorTab.value === 'browser') void browser?.close(browserSessionId.value).catch(() => {})
  inspectorTab.value = null
  requestedFile.value = undefined
  focusedAgent.value = undefined
  selectedTool.value = undefined
  inspectorWide.value = false
  if (hasChatSession.value) railVisible.value = true
  await nextTick()
  inspectorButton.value?.focus()
}

function toggleLeftSidebar() {
  if (inspectorTab.value && inspectorWide.value) {
    inspectorWide.value = false
    ui.drawerOpen = true
  } else {
    ui.toggleSidebar()
  }
}

function toggleUtilityRail() {
  if (terminalMaximized.value) {
    terminal.isMaximized = false
    railVisible.value = true
    if (inspectorTab.value) void closeInspector()
    return
  }
  if (inspectorTab.value) void closeInspector()
  else railVisible.value = !railVisible.value
}

async function refreshEditorAvailability() {
  const desktop = window.slimebotDesktop
  if (!desktop?.isEditorAvailable) {
    editorAvailable.value = false
    return
  }
  try {
    editorAvailable.value = await desktop.isEditorAvailable()
  } catch {
    editorAvailable.value = false
  }
}

async function openDesktopDirectory(inEditor = false) {
  const desktop = window.slimebotDesktop
  if (!workspaceDirectory.value) return
  if (!desktop) {
    toast.warning(t('desktopRequiresApp'))
    return
  }
  if (inEditor && !editorAvailable.value) {
    toast.warning(t('desktopEditorUnavailable'))
    return
  }
  try {
    if (inEditor) await desktop.openInEditor(workspaceDirectory.value)
    else await desktop.openPath(workspaceDirectory.value)
  } catch {
    toast.error(t(inEditor ? 'desktopOpenEditorFailed' : 'desktopOpenFolderFailed'))
  }
}

async function changeWorkspaceDirectory() {
  const desktop = window.slimebotDesktop
  if (!desktop) {
    toast.warning(t('desktopRequiresApp'))
    return
  }
  const sessionId = store.currentSessionId
  try {
    const path = await desktop.chooseWorkingDirectory(workspaceDirectory.value)
    if (!path) return
    const selected = await sessionAPI.validateWorkingDirectory(path)
    if (sessionId !== store.currentSessionId || isTasksWorkspace.value) return
    if (sessionId) await createSession(selected.path)
    else store.setDraftWorkingDirectory(selected.path)
  } catch (error) {
    const denied = platform === 'darwin' && isAxiosError(error) && error.response?.status === 403
    toast.error(t(denied ? 'workspacePermissionDenied' : 'workspaceInvalid'))
  }
}

async function refreshGitStatus(explicit = false) {
  const id = store.currentSessionId
  const directory = workspaceDirectory.value
  if (isTasksWorkspace.value || !id || !directory) return
  if (!explicit && (!access.canRefresh(directory) || gitLoading.value)) return
  statusRequest?.abort()
  const request = new AbortController()
  statusRequest = request
  gitLoading.value = true
  gitFailed.value = false
  gitAccessDenied.value = false
  try {
    const status = await workspaceAPI.status(id, request.signal)
    if (!request.signal.aborted) {
      if (explicit) access.allow(directory)
      gitStatus.value = status
    }
  } catch (error) {
    if (request.signal.aborted) return
    if (isAxiosError(error) && error.response?.status === 403) {
      access.deny(directory)
      gitStatus.value = undefined
      gitAccessDenied.value = true
    }
    gitFailed.value = true
  } finally {
    if (!request.signal.aborted) gitLoading.value = false
  }
}

watch([() => store.currentSessionId, workspaceDirectory, isTasksWorkspace], () => {
  statusRequest?.abort()
  if (!access.canRefresh(workspaceDirectory.value) && (inspectorTab.value === 'files' || inspectorTab.value === 'diff')) {
    inspectorTab.value = null
  }
  requestedPath.value = ''
  requestedFile.value = undefined
  focusedAgent.value = undefined
  selectedTool.value = undefined
  agentSummary.value = { current: [], historical: [], active: 0, approvals: 0 }
  checkpointCount.value = undefined
  gitStatus.value = undefined
  gitLoading.value = false
  gitFailed.value = false
  gitAccessDenied.value = false
  if (isTasksWorkspace.value) {
    inspectorTab.value = null
    inspectorWide.value = false
  }
  void refreshWorkspace()
}, { immediate: true })
watch([() => store.waiting, () => store.backgroundTaskCount], ([waiting, jobs], [wasWaiting, previousJobs]) => {
  if ((!waiting && wasWaiting) || jobs < previousJobs) void refreshWorkspace()
})

async function quoteWorkspacePath(path: string) {
  const longest = Math.max(0, ...(path.match(/`+/g) ?? []).map(match => match.length))
  const fence = '`'.repeat(longest + 1)
  const text = path.replace(/[\r\n]/g, ' ')
  await appendToComposer(t('workspaceQuote', { path: `${fence} ${text} ${fence}` }))
}

async function refreshSlashSkills() {
  try {
    skills.value = await skillsAPI.list()
  } catch {
    // Keep the last loaded skills if the request fails.
  }
}

async function refreshPlatformConfigs() {
  platformConfigsRequest?.abort()
  const request = new AbortController()
  platformConfigsRequest = request
  try {
    const configs = await messagePlatformAPI.list(request.signal)
    if (!request.signal.aborted) configuredPlatforms.value = configs
  } catch {
    // Keep the last loaded configs if the request fails.
  }
}

function refreshPlatformSessions() {
  if (configuredPlatforms.value.some(config => config.isEnabled)) {
    void store.loadSessions(true).catch(() => {})
  }
}

let settingsTrigger: HTMLElement | null = null
watch(() => ui.settingsVisible, async visible => {
  if (visible) {
    settingsTrigger = document.activeElement instanceof HTMLElement ? document.activeElement : null
    return
  }
  await nextTick()
  if (!ui.settingsVisible && settingsTrigger?.isConnected) settingsTrigger.focus()
  settingsTrigger = null
  void refreshSlashSkills()
  void refreshPlatformConfigs()
})

async function toggleSessionPin(session: SessionItem) {
  sessions.activeSessionMenu = null
  if (isMessagePlatformSessionId(session.id) || pinning.has(session.id)) return
  pinning.add(session.id)
  try { await store.setSessionPinned(session.id, !session.isPinned) }
  catch { toast.error(t('sessionPinFailed')) }
  finally { pinning.delete(session.id) }
}

async function toggleSessionArchive(session: SessionItem) {
  sessions.activeSessionMenu = null
  if (isMessagePlatformSessionId(session.id) || archiving.has(session.id)) return
  archiving.add(session.id)
  const nextArchived = !session.isArchived
  try {
    await store.setSessionArchived(session.id, nextArchived)
    if (nextArchived) {
      if (store.currentSessionId === session.id) {
        await sessions.createSession()
      }
      toast.success(t('sessionArchivedMovedHint'))
    }
  }
  catch { toast.error(t('sessionArchiveFailed')) }
  finally { archiving.delete(session.id) }
}

function showSessionExport(session?: SessionItem) {
  sessions.activeSessionMenu = null
  if (!session) toast.warning(t('slashNeedsSession'))
  else if (canManageSession(session.id)) exportSession.value = session
}

function runSlashAction(command: WorkspaceCommand) {
  switch (command) {
    case 'terminal': void toggleTerminal(); break
    case 'plan': composer.onPlanToggle(); break
    case 'help': shortcutsHelpVisible.value = true; break
    case 'export': showSessionExport(sessions.currentSession); break
    case 'compact':
      if (store.currentSessionId) void store.compactContext(models.selectedModelId)
      else toast.warning(t('slashNeedsSession'))
      break
    case 'checkpoints': openCheckpoints(); break
    case 'clear-privacy':
      if (sessions.currentSession) openPrivacyMappingConfirmation()
      else toast.warning(t('slashNeedsSession'))
      break
    case 'workspace': openInspector('files'); break
  }
}

function terminalError() {
  toast.error(t('terminalError'))
}

async function toggleTerminal() {
  if (terminal.isOpen) {
    terminal.isOpen = false
    await nextTick()
    composerRef.value?.focus()
    return
  }
  try {
    await terminal.openFor({ chatSessionId: store.currentSessionId || undefined, cwd: store.currentWorkingDirectory })
  } catch { terminalError() }
}

async function sendToTerminal(code: string, language: string) {
  const command = extractTerminalCommand(code, language)
  if (!canStageTerminalCommand(command, true)) {
    toast.error(t('terminalUnsafeCommand'))
    return
  }
  try {
    const tab = await terminal.openFor({ chatSessionId: store.currentSessionId || undefined, cwd: store.currentWorkingDirectory }, true)
    await nextTick()
    if (tab) terminalRef.value?.stage(tab.id, command)
  } catch { terminalError() }
}

async function appendToComposer(text: string) {
  terminal.isMaximized = false
  composer.inputValue = composer.inputValue ? `${composer.inputValue}\n\n${text}` : text
  await nextTick()
  composerRef.value?.focusAtEnd()
}

async function rollbackMessageForEdit(messageId: string) {
  const sessionId = store.currentSessionId
  if (!sessionId || rollingBackMessage.value) return
  rollingBackMessage.value = true
  try {
    const result = await store.rollbackMessageForEdit(messageId)
    if (!result || store.currentSessionId !== sessionId || isTasksWorkspace.value) return
    // Keep editing in the footer even after rolling back the entire history.
    if (store.messages.length === 0) rollbackComposerSessionId.value = sessionId
    const { reference, body } = parseUserMessageReplyReference(result.content)
    const sameValue = composer.inputValue === body
    composer.inputValue = body
    composer.setReplyReference(reference)
    await nextTick()
    if (store.currentSessionId !== sessionId || isTasksWorkspace.value) return
    if (sameValue) composerRef.value?.restoreEditorValue()
    composerRef.value?.focusAtEnd()
    if (!models.externalEngine) void store.refreshContextUsage(models.selectedModelId)
  } catch {
    toast.error(t('messageEditFailed'))
  } finally {
    rollingBackMessage.value = false
  }
}

watch([() => store.currentSessionId, isTasksWorkspace], () => {
  checkpointSessionId.value = undefined
  privacyMappingTarget.value = undefined
  announcePrivacyMappingCleared.value = false
})

function openPrivacyMappingConfirmation() {
  const session = sessions.currentSession
  if (session && sessions.canManageCurrentSession && !isTasksWorkspace.value) {
    announcePrivacyMappingCleared.value = false
    privacyMappingTarget.value = { id: session.id, name: session.name, busy: false, error: '' }
  }
}

async function destroyPrivacyMappings() {
  const target = privacyMappingTarget.value
  if (!target || target.busy || target.id !== store.currentSessionId) return
  target.busy = true
  target.error = ''
  try {
    await apiClient.delete(`/api/sessions/${encodeURIComponent(target.id)}/privacy-mappings`)
    if (privacyMappingTarget.value === target) {
      privacyMappingTarget.value = undefined
      announcePrivacyMappingCleared.value = true
      toast.success(t('sessionPrivacyDestroyed'))
    }
  } catch (error) {
    if (privacyMappingTarget.value === target) {
      const message = isAxiosError<{ error?: string }>(error) ? error.response?.data?.error : undefined
      target.error = typeof message === 'string' && message.trim() ? message : t('sessionPrivacyDestroyFailed')
    }
  } finally {
    target.busy = false
  }
}

async function openTasks() {
  ui.topMenuVisible = false
  sessions.activeSessionMenu = null
  await router.push('/tasks')
}
async function createSession(workingDirectory?: string) {
  await sessions.createSession(workingDirectory)
  await nextTick()
  composerRef.value?.focus()
}
async function pickChat(id: string) {
  if (!await sessions.pickSession(id)) return
  await router.push(`/chat/${encodeURIComponent(id)}`)
}
async function pickSearchResult(hit: Parameters<typeof sessions.pickSearchResult>[0]) {
  if (!await sessions.pickSearchResult(hit)) return
  await router.push(`/chat/${encodeURIComponent(hit.sessionId)}`)
}
async function openSessionFind() {
  if (!store.currentSessionId || isTasksWorkspace.value) return
  sessionSearchVisible.value = true
  await nextTick()
  sessionSearchBar.value?.focus()
}

function clearSessionFind() {
  if (sessionSearchTarget.value && store.focusedMessageId === sessionSearchTarget.value.messageId) store.focusedMessageId = ''
  sessionSearchTarget.value = undefined
}

function closeSessionFind() {
  sessionSearchVisible.value = false
  clearSessionFind()
}

function closeGlobalSearch() {
  searchVisible.value = false
  globalSearchQuery.value = undefined
}

async function openSessionMatch(hit: SessionContentMatch, query: string, occurrence: number, requested: () => boolean) {
  const id = store.currentSessionId
  if (!id) return
  const stillRequested = () => requested() && sessionSearchVisible.value && store.currentSessionId === id
  if (!store.messages.some(item => item.id === hit.messageId || item.persistedId === hit.messageId)) {
    await store.selectSession(id, { ...hit, sessionId: id, sessionName: sessions.currentSession?.name ?? '' }, stillRequested)
  }
  if (stillRequested()) sessionSearchTarget.value = { messageId: hit.messageId, query, occurrence }
}

watch([() => store.currentSessionId, isTasksWorkspace], () => {
  closeSessionFind()
  approvalFocus.value = undefined
}, { flush: 'sync' })

async function focusNotification({ sessionId, kind }: DesktopFocusSession) {
  try {
    closeGlobalSearch()
    closeSessionFind()
    if (store.currentSessionId !== sessionId || isTasksWorkspace.value) await pickChat(sessionId)
    if (kind === 'approval' && store.currentSessionId === sessionId) approvalFocus.value = sessionId
  } catch {
    toast.error(t('chatSearchOpenFailed'))
  }
}

async function jumpToUnloadedHistoryItem(item: HistoryNavItem) {
  const sessionId = store.currentSessionId
  if (!sessionId) return
  try {
    await sessions.pickSearchResult({
      sessionId,
      sessionName: sessions.currentSession?.name || '',
      messageId: item.id,
      role: 'user',
      snippet: item.content,
      createdAt: item.createdAt,
      seq: item.seq,
    })
  } catch {
    toast.error(t('chatSearchOpenFailed'))
  }
}
function openSettings(initialTab: SettingsTabKey = 'basic', skillId = '') {
  settingsInitialTab.value = initialTab
  settingsSkillId.value = skillId
  ui.settingsVisible = true
}
async function openSessionFromSettings(sessionId: string) {
  ui.settingsVisible = false
  await pickChat(sessionId)
}
function hasFileTransfer(event: DragEvent): boolean {
  const types = event.dataTransfer?.types
  if (!types) return false
  return Array.from(types).includes('Files')
}
function resetDragDepth() {
  dragDepth.value = 0
}
function onChatDragEnter(event: DragEvent) {
  if (!canAcceptChatDrop.value || !hasFileTransfer(event)) return
  event.preventDefault()
  dragDepth.value += 1
}
function onChatDragOver(event: DragEvent) {
  if (!canAcceptChatDrop.value || !hasFileTransfer(event)) return
  event.preventDefault()
  if (event.dataTransfer) {
    event.dataTransfer.dropEffect = 'copy'
  }
}
function onChatDragLeave(event: DragEvent) {
  if (!hasFileTransfer(event)) return
  dragDepth.value = Math.max(0, dragDepth.value - 1)
}
function onChatDrop(event: DragEvent) {
  if (!hasFileTransfer(event)) return
  event.preventDefault()
  event.stopPropagation()
  dragDepth.value = 0
  if (!canAcceptChatDrop.value) return
  if (event.dataTransfer) composerRef.value?.addDroppedFiles(event.dataTransfer)
}
function onWindowDragOver(event: DragEvent) {
  if (hasFileTransfer(event)) event.preventDefault()
}
function onWindowDrop(event: DragEvent) {
  if (hasFileTransfer(event)) event.preventDefault()
  resetDragDepth()
}
const { isDark, toggleTheme } = useTheme()
const {
  checkResult: updateCheckResult,
  latestVersion: updateLatestVersion,
  hasUpdateAvailable,
  hasUnreadUpdate,
  checkForUpdate,
  markUpdateNoticeRead,
  updateJob,
  startingBackgroundDownload,
  startBackgroundDownload,
} = useUpdateNotice()
const quickInstallJob = ref<UpdateJobStatus | null>(null)
let quickDownloadRequested = false

watch(() => updateJob.value.phase, phase => {
  if (!quickDownloadRequested || isUpdateJobActive(phase)) return
  quickDownloadRequested = false
  if (phase === 'failed') toast.error(updateJob.value.error || t('updateApplyFailed'))
})

async function triggerQuickUpdate() {
  const update = updateCheckResult.value
  switch (quickUpdateAction(update, updateJob.value.phase)) {
    case 'none':
      return
    case 'settings':
      openSettings('update')
      return
    case 'install':
      quickInstallJob.value = updateJob.value
      return
  }

  if (startingBackgroundDownload.value) return
  markUpdateNoticeRead()
  quickDownloadRequested = true
  try {
    await startBackgroundDownload(update?.latest)
  } catch (err: unknown) {
    quickDownloadRequested = false
    toast.error(err instanceof Error ? err.message : t('updateApplyFailed'))
  }
}
const {
  playChatContentSwitch,
  chatContentSwitchDirection,
  isChatAssistantAvatarAnimated,
} = useHomeTransitions({
  t,
  route,
  store,
  loading: toRef(ui, 'loading'),
  isEmptySession: toRef(ui, 'isEmptySession'),
})

function referenceMessage(kind: ComposerReplyReference['kind'], messageId: string, text: string) {
  const preview = buildReplyPreview(text)
  if (!store.currentSessionId || sessions.isMessagePlatformSession || !preview) return
  composer.setReplyReference({ kind, messageId, preview, content: text })
  void nextTick(() => composerRef.value?.focusInput())
}

provideChatContext({
  isFollowingLatest: scroll.isFollowingLatest,
  settleToolExpansion: scroll.settleToolExpansion,
  isMessagePlatformSession: computed(() => sessions.isMessagePlatformSession),
  forkingSession: computed(() => sessions.forkingSession),
  forkFromMessage: async (id) => {
    if (store.currentSessionId) await sessions.forkSession(store.currentSessionId, id)
  },
  replyToMessage: message => {
    if (message.sessionId === store.currentSessionId) {
      const text = cleanAssistantReply(message.content, tools.getReplyTimeline(message.id))
      referenceMessage('reply', message.persistedId ?? message.id, text)
    }
  },
  quoteMessageSelection: (id, text) => {
    const message = store.messages.find(item => item.id === id && item.role === 'assistant')
    if (message && message.sessionId === store.currentSessionId) referenceMessage('quote', message.persistedId ?? id, text)
  },
  sendToTerminal,
  openWorkspaceFile,
  async findWorkspaceDirectories(paths, signal) {
    const directory = workspaceDirectory.value
    const id = store.currentSessionId
    if (!directory || !id || !access.canRefresh(directory)) return new Set<string>()
    return findDirectoryLinks(directory, paths, platform === 'win32', signal,
      parent => workspaceAPI.tree(id, parent, true, signal, directory).catch(() => []))
  },
  openWorkspaceDiff: path => openInspector('diff', path),
  openAgentDetails: (id, tool) => {
    if (shouldToggleCloseAgentInspector(
      { tab: inspectorTab.value, focusedAgentId: focusedAgent.value?.id, selectedTool: selectedTool.value },
      { agentId: id, tool },
    )) {
      void closeInspector()
      return
    }
    openInspector('agents', id)
    selectedTool.value = tool
  },
  waiting: computed(() => store.waiting),
  planGenerating: computed(() => store.planGenerating),
  canEditUserMessage: store.isEditableUserMessage,
  rollingBackMessage: computed(() => rollingBackMessage.value || store.rollingBackMessage),
  isStreamingMessage: store.isStreamingMessage,
  getReplyToolCount: tools.getReplyToolCount,
  getReplyToolSummary: tools.getReplyToolSummary,
  getReplyTimeline: tools.getReplyTimeline,
  getVisibleReplyTimeline: tools.getVisibleReplyTimeline,
  getReplyToolItem: tools.getReplyToolItem,
  getSubagentChildTools: tools.getSubagentChildTools,
  shouldShowInlineToolCall: tools.shouldShowInlineToolCall,
  isReplyToolCollapsed: tools.isReplyToolCollapsed,
  toggleReplyCollapsed: tools.toggleReplyCollapsed,
  getReplyElapsedMs: tools.getReplyElapsedMs,
  shouldShowReplyCollapseBar: tools.shouldShowReplyCollapseBar,
  isEmptyPlaceholder: tools.isEmptyPlaceholder,
  openToolDetail: tools.openToolDetail,
  approveToolCall: store.approveToolCall,
  approveAllPendingToolCalls: store.approveAllPendingToolCalls,
  rejectAllPendingToolCalls: store.rejectAllPendingToolCalls,
  rollbackMessageForEdit,
  isFailedUserMessage: store.isFailedUserMessage,
  isAssistantErrorMessage: store.isAssistantErrorMessage,
  isChatAssistantAvatarAnimated,
  sendBlockedOfflineText: computed(() => t('sendBlockedOffline')),
  toolExecutionDetailTitle: computed(() => t('toolExecutionDetailTitle')),
})

const hasModalOpen = computed(() => Boolean(
  searchVisible.value
  || ui.settingsVisible
  || shortcutsHelpVisible.value
  || ui.renameVisible
  || ui.deleteConfirmVisible
  || tools.toolDetailVisible
  || checkpointSessionId.value
  || exportSession.value
  || privacyMappingTarget.value
  || props.desktopCloseDialogVisible
  || imageLightboxState.visible,
))
const browserObscured = computed(() => hasModalOpen.value || ui.topMenuVisible || Boolean(sessions.activeSessionMenu) ||
  utilityRailResizing.value || Boolean(inspectorRef.value?.inspectorResizing || composerRef.value?.menuOpen))
const { isMac, isDesktop } = useHomeShortcuts({
  hasModalOpen: () => hasModalOpen.value,
  searchVisible: () => searchVisible.value,
  hasChatSession: () => Boolean(store.currentSessionId) && !isTasksWorkspace.value,
  sessionSearchVisible: () => sessionSearchVisible.value,
  settingsVisible: () => ui.settingsVisible,
  shortcutsHelpVisible: () => shortcutsHelpVisible.value,
  hasPopoverOrMenuOpen: () => Boolean(ui.topMenuVisible || sessions.activeSessionMenu),
  editingMessage: () => false,
  pendingPlanConfirmation: () => composer.currentSessionPlanConfirmationVisible,
  isTasksWorkspace: () => isTasksWorkspace.value,
  isStreaming: () => store.waiting,
  stopDisabled: () => composer.stopDisabled,
  isMessagePlatformSession: () => sessions.isMessagePlatformSession,
  onAction: (action) => {
    switch (action) {
      case 'open-search':
        searchVisible.value = true
        break
      case 'toggle-search':
        if (searchVisible.value) closeGlobalSearch()
        else searchVisible.value = true
        break
      case 'find-in-session':
        void openSessionFind()
        break
      case 'close-session-search':
        closeSessionFind()
        break
      case 'new-session':
        void createSession()
        break
      case 'toggle-sidebar':
        toggleLeftSidebar()
        break
      case 'toggle-terminal':
        void toggleTerminal()
        break
      case 'toggle-settings':
        if (ui.settingsVisible) ui.settingsVisible = false
        else openSettings('basic')
        break
      case 'toggle-plan-mode':
        composer.onPlanToggle()
        break
      case 'stop-stream':
        composer.stopMessage()
        break
      case 'toggle-shortcuts-help':
        shortcutsHelpVisible.value = !shortcutsHelpVisible.value
        break
    }
  },
})
const { shortcutOverrides } = useShortcutSettings()
const toggleSidebarTooltip = computed(() =>
  formatTooltipWithShortcut(t('scheduleToggleSidebar'), formatActionShortcut('toggle-sidebar', isMac, isDesktop, shortcutOverrides.value)),
)
const terminalTooltip = computed(() =>
  formatTooltipWithShortcut(t('terminalTitle'), formatActionShortcut('toggle-terminal', isMac, isDesktop, shortcutOverrides.value)),
)

onMounted(() => {
  unsubscribeFocusSession = window.slimebotDesktop?.onFocusSession?.(target => void focusNotification(target))
  window.addEventListener('focus', refreshWorkspace)
  window.addEventListener('focus', refreshPlatformSessions)
  window.addEventListener('focus', refreshEditorAvailability)
  void refreshEditorAvailability()
  void refreshSlashSkills()
  void refreshPlatformConfigs()
  void terminal.refresh().catch(() => {})
  void checkForUpdate()
  window.addEventListener('dragover', onWindowDragOver)
  window.addEventListener('drop', onWindowDrop)
  window.addEventListener('dragend', resetDragDepth)
  window.addEventListener('blur', resetDragDepth)
})

onUnmounted(() => {
  unsubscribeFocusSession?.()
  window.removeEventListener('focus', refreshWorkspace)
  window.removeEventListener('focus', refreshPlatformSessions)
  window.removeEventListener('focus', refreshEditorAvailability)
  checkpointRequest?.abort()
  statusRequest?.abort()
  platformConfigsRequest?.abort()
  window.removeEventListener('dragover', onWindowDragOver)
  window.removeEventListener('drop', onWindowDrop)
  window.removeEventListener('dragend', resetDragDepth)
  window.removeEventListener('blur', resetDragDepth)
})
</script>

<template>
  <SessionExportDialog v-if="exportSession" :session="exportSession" @close="exportSession = undefined" />
  <ChatSearchDialog :visible="searchVisible" :initial-query="globalSearchQuery" :pick-result="pickSearchResult" @close="closeGlobalSearch" />
  <ChatCheckpointDialog
    v-if="checkpointSession?.workingDirectory"
    :key="checkpointSession.id"
    :visible="checkpointSessionId === checkpointSession.id"
    :session-id="checkpointSession.id"
    :working-directory="checkpointSession.workingDirectory"
    :turn-running="store.waiting"
    :workspace-running="store.waiting || store.backgroundTaskCount > 0"
    @close="checkpointSessionId = undefined"
    @restored="refreshWorkspace"
  />
  <AppDialog
    :visible="!!privacyMappingTarget"
    :title="t('sessionPrivacyDestroyTitle')"
    :confirm-text="t('sessionPrivacyDestroyConfirm')"
    :confirm-loading="privacyMappingTarget?.busy"
    :show-cancel="!privacyMappingTarget?.busy"
    :show-close="!privacyMappingTarget?.busy"
    :close-on-esc="!privacyMappingTarget?.busy"
    :close-on-mask="!privacyMappingTarget?.busy"
    confirm-danger
    @update:visible="!$event && !privacyMappingTarget?.busy && (privacyMappingTarget = undefined)"
    @confirm="destroyPrivacyMappings"
  >
    <p v-if="privacyMappingTarget" class="sb-text-secondary text-sm break-words">
      {{ t('sessionPrivacyDestroyHint', { name: privacyMappingTarget.name }) }}
    </p>
    <p v-if="privacyMappingTarget?.busy" class="sb-text-secondary mt-2 text-sm" role="status">{{ t('sessionPrivacyDestroying') }}</p>
    <p v-if="privacyMappingTarget?.error" class="mt-2 text-sm break-words [color:var(--tool-error-text)]" role="alert">{{ privacyMappingTarget.error }}</p>
  </AppDialog>
  <p class="sr-only" role="status">{{ announcePrivacyMappingCleared ? t('sessionPrivacyDestroyed') : '' }}</p>
  <div
    class="page-shell h-full w-full flex overflow-hidden transition-colors duration-200"
    :class="{
      'desktop-windows': platform === 'win32',
      'desktop-mac': platform === 'darwin',
      'desktop-sidebar-hidden': !layout.sidebar,
    }"
  >
    <!-- Full-bleed edge-to-edge workspace shell -->
    <div
      class="page-card relative w-full h-full flex overflow-hidden"
      :inert="ui.settingsVisible"
    >

      <!-- ───── Sidebar ───── -->
      <Transition name="sidebar">
        <HomeSidebar
          v-if="layout.sidebar"
          :sessions="store.sessions"
          :current-session-id="isTasksWorkspace ? undefined : store.currentSessionId"
          :tasks-active="isTasksWorkspace"
          :is-dark="isDark"
          :has-update-notice="hasUnreadUpdate"
          :update-available="hasUpdateAvailable"
          :update-latest-version="updateLatestVersion"
          :update-can-apply="updateCheckResult?.canApply"
          :update-job="updateJob"
          :set-sidebar-list-ref="sessions.setSidebarListRef"
          :draft-session-ids="sessions.draftSessionIds"
          @create-session="createSession"
          @pick-session="pickChat"
          @toggle-session-menu="ui.toggleSessionMenu"
          @toggle-sidebar="toggleLeftSidebar"
          @toggle-theme="toggleTheme"
          @quick-update="triggerQuickUpdate"
          @open-settings="openSettings('basic')"
          @open-search="searchVisible = true"
          @open-tasks="openTasks"
        />
      </Transition>

      <main class="relative z-0 flex-1 flex flex-col min-w-0">
        <header v-if="isTasksWorkspace" class="header-bar desktop-drag flex items-center h-10 shrink-0 px-3">
          <span
            class="header-sidebar-toggle-wrap"
            :class="{ 'header-sidebar-toggle-wrap--hidden': layout.sidebar }"
            :aria-hidden="layout.sidebar ? 'true' : undefined"
          >
            <button
              type="button"
              class="sb-text-muted w-7 h-7 flex shrink-0 items-center justify-center rounded-lg hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] transition-colors duration-150 cursor-pointer"
              :tabindex="layout.sidebar ? -1 : 0"
              :aria-label="t('scheduleToggleSidebar')"
              v-tooltip="toggleSidebarTooltip"
              @click="ui.toggleSidebar"
            >
              <PanelLeftOpen :size="17" :stroke-width="1.75" aria-hidden="true" />
            </button>
          </span>
          <span class="inline-flex items-center gap-2.5 min-w-0">
            <CalendarClock :size="17" :stroke-width="1.75" class="sb-text-muted shrink-0" aria-hidden="true" />
            <span class="sb-text-primary text-sm font-semibold truncate">{{ t('scheduleSettings') }}</span>
          </span>
        </header>
        <div v-if="isTasksWorkspace" class="tasks-workspace-scroll sb-scrollbar flex-1 min-h-0 overflow-y-auto">
          <ScheduledTasksWorkspace :model-options="models.modelSelectOptions" :models="models.modelOptions" :initial-working-directory="store.currentWorkingDirectory" />
        </div>
        <template v-else>
        <HomeHeaderBar
          :current-session="sessions.currentSession"
          :working-directory="workspaceDirectory"
          :can-manage-current-session="sessions.canManageCurrentSession"
          :top-menu-visible="ui.topMenuVisible"
          :sidebar-open="layout.sidebar"
          :network-status-text="network.networkStatusText"
          :connection-status="store.connectionStatus"
          :acp-agent-name="acpAgentName"
          @toggle-sidebar="toggleLeftSidebar"
          @update:top-menu-visible="ui.topMenuVisible = $event"
          @rename-current="sessions.currentSession && sessions.openRename(sessions.currentSession.id, sessions.currentSession.name)"
          @pin-current="sessions.currentSession && toggleSessionPin(sessions.currentSession)"
          @export-current="showSessionExport(sessions.currentSession)"
          @remove-current="sessions.currentSession && sessions.removeSession(sessions.currentSession.id)"
          @open-checkpoints="openCheckpoints"
          @clear-privacy-mappings="openPrivacyMappingConfirmation"
          @reset-acp-session="resetACPSession"
        >
          <template #right>
            <button v-if="hasChatSession" type="button" class="desktop-icon" :aria-pressed="layout.rail" :aria-label="t('desktopUtilityRail')"
              v-tooltip="t('desktopUtilityRail')" @click="toggleUtilityRail"><List :size="16" aria-hidden="true" /></button>
            <button type="button" class="desktop-icon" :aria-pressed="terminal.isOpen" v-tooltip="terminalTooltip"
              :aria-label="t('terminalTitle')" @click="toggleTerminal">
              <PanelBottom :size="16" aria-hidden="true" />
              <span v-if="terminal.hasRunning && !terminal.isOpen" class="terminal-header-dot" />
            </button>
            <button v-if="hasChatSession" ref="inspectorButton" type="button" class="desktop-icon" :aria-pressed="Boolean(inspectorTab)"
              :aria-label="t('desktopOpenInspector')" v-tooltip="t('desktopOpenInspector')"
              @click="inspectorTab ? closeInspector() : openInspector('launcher')"><PanelRight :size="16" aria-hidden="true" /></button>
          </template>
        </HomeHeaderBar>
        <div
          class="desktop-body"
          :class="{
            'desktop-body--has-rail': layout.rail,
            'desktop-body--rail-toggling': railToggling && !utilityRailResizing,
            'desktop-body--resizing-rail': utilityRailResizing,
          }"
          :style="{ '--utility-rail-width': `${utilityRailWidth}px` }"
        >
          <div
            ref="chatColumnRef"
            class="desktop-chat-column"
            :style="{
              '--chat-content-max-width': `${CHAT_CONTENT_MAX_WIDTH}px`,
              '--chat-lane-padding': `${chatLaneLayout.padding}px`,
              '--chat-lane-inset-start': `${chatLaneLayout.insetStart}px`,
              '--chat-lane-inset-end': `${chatLaneLayout.insetEnd}px`,
            }"
          >
        <div
          v-show="!terminalMaximized"
          class="chat-content-shell relative"
          :style="{ '--chat-composer-height': `${effectiveComposerFooterHeight}px` }"
          :class="[
            playChatContentSwitch ? 'chat-content-shell--switching' : '',
            chatContentSwitchDirection === 'backward'
              ? 'chat-content-shell--from-left'
              : 'chat-content-shell--from-right',
          ]"
          @dragenter="onChatDragEnter"
          @dragover="onChatDragOver"
          @dragleave="onChatDragLeave"
          @drop.capture="onChatDrop"
        >
          <Transition name="overlay-fade">
            <div v-if="isDragOver" class="chat-drop-overlay pointer-events-none">
              <div class="chat-drop-card">
                <Paperclip :size="24" :stroke-width="1.75" aria-hidden="true" />
                <div class="chat-drop-title">{{ t('uploadDropTitle') }}</div>
                <div class="chat-drop-hint">{{ t('uploadDropHint') }}</div>
              </div>
            </div>
          </Transition>
          <Transition name="session-find-float">
            <SessionSearchBar v-if="sessionSearchVisible && store.currentSessionId && !layout.rail" :key="store.currentSessionId" ref="sessionSearchBar"
              mode="floating"
              :session-id="store.currentSessionId" :open-match="openSessionMatch"
              @close="closeSessionFind()" @clear="clearSessionFind" />
          </Transition>
          <!-- ───── Empty session: welcome + composer ───── -->
          <template v-if="ui.isEmptySession && store.currentSessionId !== rollbackComposerSessionId && store.contextCompactionActivities.length === 0">
          <div class="welcome-stage flex-1 flex flex-col items-center justify-center px-4 pb-8">
            <!-- Loading -->
            <div v-if="ui.loading" class="sb-text-muted flex items-center gap-2 text-sm mb-8">
              <svg class="loading-spinner-accent animate-spin w-4 h-4" fill="none" viewBox="0 0 24 24">
                <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4" />
                <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8v8H4z" />
              </svg>
              {{ t('loading') }}
            </div>

            <template v-else>
              <AppLogo :size="64" class="mb-1" />

              <!-- Welcome title -->
              <h2 v-if="!sessions.isMessagePlatformSession" class="text-xl font-semibold mb-1.5 text-center welcome-title">
                {{ t('welcomeTitle') }}
              </h2>
              <p class="sb-text-muted text-sm mb-6 text-center">
                {{ sessions.isMessagePlatformSession ? t('messagePlatformEmptySubtitle') : t('welcomeSubtitle') }}
              </p>

              <!-- Centered composer -->
              <div v-if="!sessions.isMessagePlatformSession" ref="welcomeComposerRef" class="w-full max-w-[680px]">
                <ChatComposer
                  ref="composerRef"
                  v-model="composer.inputValue"
                  :reply-reference="composer.replyReference"
                  @clear-reply-reference="composer.setReplyReference(null)"
                  :selected-model-id="models.selectedModelId"
                  :model-select-options="models.engineSelectOptions"
                  :selected-thinking-level="models.thinkingLevel"
                  :thinking-select-options="models.thinkingSelectOptions"
                  :thinking-status="models.thinkingStatus"
                  :selected-subagent-model-id="models.subagentModelId"
                  :subagent-model-select-options="models.subagentModelSelectOptions"
                  :model-options-count="models.engineCount"
                  :send-disabled="composer.sendDisabled"
                  :send-blocked="composer.sendBlocked"
                  :stop-disabled="composer.stopDisabled"
                  :is-streaming="store.waiting"
                  :waiting-interaction="waitingInteraction"
                  :background-tasks="store.backgroundTasks"
                  :background-task-count="store.backgroundTaskCount"
                  :pending-files="composer.pendingFiles"
                  :context-usage="null"
                :context-compacting="store.contextCompacting"
                  :placeholder="t('inputPlaceholder', { mention: '@' })"
                  :session-id="store.currentSessionId || ''"
                  :working-directory="store.currentWorkingDirectory"
                  :workspace-editable="!store.currentSessionId && !store.creatingSession"
                  :plan-mode="composer.planMode"
                  :approval-mode="composer.approvalMode"
                  :plan-confirmation-visible="composer.currentSessionPlanConfirmationVisible"
                    :slash-commands="slashCommands"
                  :external-engine="models.externalEngine"
                  @slash-action="runSlashAction"
                  @open-file="openWorkspaceFile"
                  @send="composer.sendMessage"
                  @stop="composer.stopMessage"
                  :stop-background-tasks="store.stopBackgroundTasks"
                  :stop-background-task="store.stopBackgroundTask"
                  @compact-context="store.compactContext(models.selectedModelId)"
                  @files-change="composer.onSelectFiles"
                  @remove-file="composer.removePendingFile"
                  @model-change="models.onModelChange"
                  @thinking-change="models.onThinkingLevelChange"
                  @subagent-model-change="models.onSubagentModelChange"
                  @plan-toggle="composer.onPlanToggle"
                  @approval-mode-change="composer.onApprovalModeChange"
                  @workspace-change="store.setDraftWorkingDirectory"
                  @plan-execute="store.approvePlan(models.selectedModelId, t('planExecuteUserMessage'))"
                  @plan-cancel="store.rejectPlan()"
                />
              </div>
            </template>
          </div>
          </template>

          <!-- ───── With messages: list + footer composer ───── -->
          <template v-else>
          <div class="chat-content-scroll relative flex min-h-0 flex-1 flex-col overflow-hidden">
            <ChatMessageList
              :messages="store.messages"
              :search-target="sessionSearchTarget"
              :approval-focus="approvalFocus === store.currentSessionId && !!approvalFocus"
              @approval-located="approvalFocus = undefined"
              :history-nav-items="store.historyNavItems"
              :focused-message-id="store.focusedMessageId"
              :has-newer-history="store.hasNewerHistory"
              :loading-newer-messages="store.loadingNewerMessages"
              :show-scroll-to-bottom="scroll.showScrollToBottom"
              :set-messages-ref="scroll.setMessagesRef"
              @scroll-to-bottom="scroll.scrollToBottomByButton"
              @load-newer="store.currentSessionId && store.loadNewMessagesForSession(store.currentSessionId)"
              @jump-to-message="scroll.jumpToMessage"
              @jump-to-history-item="jumpToUnloadedHistoryItem"
              @open-skill="openSettings('skills', $event)"
            />
          </div>

          <!-- Footer composer -->
          <footer
            v-if="!sessions.isMessagePlatformSession"
            ref="composerFooterRef"
            class="composer-footer px-4 py-3"
          >
            <div class="chat-lane-width mx-auto">
              <aside v-if="store.mcpWarnings.length" class="mcp-chat-warning mb-2 flex items-start gap-2 rounded-lg px-3 py-2">
                <TriangleAlert :size="15" class="mt-0.5 shrink-0" aria-hidden="true" />
                <div class="min-w-0 flex-1" role="status">
                  <div class="font-medium">{{ t('mcpChatWarning') }}</div>
                  <ul class="mcp-chat-warning-reasons mt-1">
                    <li v-for="warning in store.mcpWarnings" :key="warning.configId">
                      <span class="font-medium">{{ warning.serverName }}</span> · {{ warning.error }}
                    </li>
                  </ul>
                  <button type="button" class="mt-1 cursor-pointer underline" @click="openSettings('mcp')">
                    {{ t('mcpOpenSettings') }}
                  </button>
                </div>
                <button type="button" class="shrink-0 cursor-pointer p-0.5" :aria-label="t('mcpDismissWarning')" @click="store.dismissMCPWarning()">
                  <X :size="14" aria-hidden="true" />
                </button>
              </aside>
              <ChatComposer
                ref="composerRef"
                v-model="composer.inputValue"
                :reply-reference="composer.replyReference"
                @clear-reply-reference="composer.setReplyReference(null)"
                :selected-model-id="models.selectedModelId"
                :model-select-options="models.engineSelectOptions"
                :selected-thinking-level="models.thinkingLevel"
                :thinking-select-options="models.thinkingSelectOptions"
                :thinking-status="models.thinkingStatus"
                :selected-subagent-model-id="models.subagentModelId"
                :subagent-model-select-options="models.subagentModelSelectOptions"
                :model-options-count="models.engineCount"
                :send-disabled="composer.sendDisabled"
                :send-blocked="composer.sendBlocked"
                :stop-disabled="composer.stopDisabled"
                :is-streaming="store.waiting"
                :waiting-interaction="waitingInteraction"
                :background-tasks="store.backgroundTasks"
                :background-task-count="store.backgroundTaskCount"
                :pending-files="composer.pendingFiles"
                :context-usage="models.externalEngine || store.messages.length === 0 ? null : store.contextUsage"
                :turn-metrics="models.externalEngine || store.messages.length === 0 ? null : latestTurnMetrics"
                :context-compacting="store.contextCompacting"
                :placeholder="t('inputPlaceholder', { mention: '@' })"
                :session-id="store.currentSessionId || ''"
                :working-directory="store.currentWorkingDirectory"
                :workspace-editable="!store.currentSessionId && !store.creatingSession"
                :plan-mode="composer.planMode"
                :approval-mode="composer.approvalMode"
                :plan-confirmation-visible="composer.currentSessionPlanConfirmationVisible"
                :slash-commands="slashCommands"
                :external-engine="models.externalEngine"
                :prompt-suggestion="composer.promptSuggestion"
                :prompt-history="userPromptHistory"
                @slash-action="runSlashAction"
                @open-file="openWorkspaceFile"
                @dismiss-prompt-suggestion="composer.clearPromptSuggestion"
                @send="composer.sendMessage"
                @stop="composer.stopMessage"
                :stop-background-tasks="store.stopBackgroundTasks"
                :stop-background-task="store.stopBackgroundTask"
                @compact-context="store.compactContext(models.selectedModelId)"
                @files-change="composer.onSelectFiles"
                @remove-file="composer.removePendingFile"
                @model-change="models.onModelChange"
                @thinking-change="models.onThinkingLevelChange"
                @subagent-model-change="models.onSubagentModelChange"
                @plan-toggle="composer.onPlanToggle"
                @approval-mode-change="composer.onApprovalModeChange"
                @workspace-change="store.setDraftWorkingDirectory"
                @plan-execute="store.approvePlan(models.selectedModelId, t('planExecuteUserMessage'))"
                @plan-cancel="store.rejectPlan()"
              />
            </div>
          </footer>
          </template>
        </div>
        <TerminalDrawer
          ref="terminalRef"
          :session-id="store.currentSessionId || ''"
          :cwd="store.currentWorkingDirectory"
          :dark="isDark"
          :can-send-output="!sessions.isMessagePlatformSession"
          @output="appendToComposer"
          @error="terminalError"
          @staged="toast.success(t('terminalStaged'))"
        />
          </div>
          <Transition name="utility-rail">
            <WorkspaceUtilityRail v-if="layout.rail"
              :directory="workspaceDirectory" :session-id="store.currentSessionId || undefined" :git="gitStatus" :git-failed="gitFailed"
              :branch-busy="store.waiting || store.backgroundTaskCount > 0" @branch-switched="onBranchSwitched"
              :checkpoint-count="checkpointCount" :can-checkpoint="Boolean(checkpointSession)"
              :current-agents="agentSummary.current" :historical-agents="agentSummary.historical"
              :active-agents="agentSummary.active" :resizing="utilityRailResizing" :editor-available="editorAvailable"
              @folder="openDesktopDirectory()" @change-directory="changeWorkspaceDirectory"
              @editor="openDesktopDirectory(true)" @launcher="openInspector('launcher')"
              @diff="openInspector('diff')" @checkpoints="openCheckpoints" @agents="openInspector('agents', $event)"
              @resize-start="startUtilityRailResize($event)" @resize-reset="resetUtilityRailWidth"
            >
              <template #top>
                <Transition name="session-find-rail">
                  <div v-if="sessionSearchVisible && store.currentSessionId" :key="store.currentSessionId" class="session-find-slot">
                    <div class="session-find-clip">
                      <SessionSearchBar ref="sessionSearchBar" mode="rail"
                        :session-id="store.currentSessionId" :open-match="openSessionMatch"
                        @close="closeSessionFind()" @clear="clearSessionFind" />
                    </div>
                  </div>
                </Transition>
              </template>
              <template #progress>
                <TodoPanel :items="store.runtimeTodos" :note="store.runtimeTodoNote" :open="store.todoPanelOpen" @toggle="store.toggleTodoPanel" />
              </template>
            </WorkspaceUtilityRail>
          </Transition>
          <WorkspaceInspector ref="inspectorRef" :tab="inspectorTab" :wide="inspectorWide" :changes="gitStatus?.changes.length"
            :truncated="gitStatus?.truncated" :active-agents="agentSummary.active" :pending-approvals="agentSummary.approvals"
            :can-checkpoint="Boolean(checkpointSession)" :browser-available="Boolean(browser)"
            @select="openInspector" @widen="inspectorWide = !inspectorWide" @custom-resize="inspectorWide = false" @close="closeInspector()">
            <template #browser>
              <WorkspaceBrowser :key="browserSessionId" :session-id="browserSessionId" :obscured="browserObscured"
                @close="closeInspector()" />
            </template>
            <template #workspace>
              <WorkspaceDrawer v-if="(store.currentSessionId && workspaceDirectory) || (inspectorTab === 'files' && previewDirectory)"
                :session-id="workspaceDirectory ? store.currentSessionId || '' : ''" :directory="previewDirectory" :tab="inspectorTab === 'diff' ? 'git' : 'files'"
                :status="gitStatus" :status-loading="gitLoading" :status-failed="gitFailed" :status-access-denied="gitAccessDenied"
                :requested-path="requestedPath" :requested-file="requestedFile"
                :can-quote="!sessions.isMessagePlatformSession" :can-checkpoint="Boolean(checkpointSession)" :editor-available="editorAvailable"
                @refresh="refreshInspector" @access-denied="access.deny" @quote="quoteWorkspacePath" @checkpoints="openCheckpoints"
              />
              <p v-else class="desktop-panel-empty">{{ t('slashNeedsWorkspace') }}</p>
            </template>
            <template #agents>
              <div v-if="inspectorTab === 'agents' && selectedTool && directAgentTool" class="desktop-direct-agent sb-scrollbar">
                <ToolCallCard :item="directAgentTool" dense
                  :nested-tools="tools.getSubagentChildTools(selectedTool.messageId, selectedTool.toolCallId)"
                  @approve="store.approveToolCall($event, true)" @reject="store.approveToolCall($event, false)"
                />
              </div>
              <CooperativePanel inline :active-pane="inspectorTab === 'agents' && !directAgentTool" :focused-agent="focusedAgent"
                :session-id="store.currentSessionId" :session-waiting="store.waiting" @summary="agentSummary = $event"
                @settled="id => { if (!store.waiting) { void store.loadNewMessagesForSession(id); void refreshWorkspace() } }"
              />
              <p v-if="inspectorTab === 'agents' && !store.currentSessionId" class="desktop-panel-empty">{{ t('slashNeedsSession') }}</p>
            </template>
          </WorkspaceInspector>
        </div>
        </template>
      </main>
    </div>

    <!-- ───── Floating session menu ───── -->
    <Transition name="session-menu-pop">
      <div
        v-if="sessions.activeSessionMenu && floatingSession && canManageSession(floatingSession.id)"
        ref="floatingSessionMenuRef"
        class="floating-session-menu fixed z-[80] min-w-44 w-max max-w-[calc(100vw-16px)] max-h-[calc(100vh-16px)] flex flex-col gap-0.5 p-[5px] overflow-y-auto"
        :style="{ left: `${sessions.activeSessionMenu.x}px`, top: `${sessions.activeSessionMenu.y}px` }"
        @click.stop
      >
        <button
          v-if="!isMessagePlatformSessionId(floatingSession.id) && !floatingSession.isArchived"
          type="button" class="w-full flex items-center gap-2.5 px-2.5 h-8 text-[13px] whitespace-nowrap cursor-pointer menu-item"
          @click="toggleSessionPin(floatingSession)"
        >
          <component :is="floatingSession.isPinned ? PinOff : Pin" :size="15" :stroke-width="1.75" class="shrink-0" aria-hidden="true" />
          {{ t(floatingSession.isPinned ? 'sessionUnpin' : 'sessionPin') }}
        </button>
        <button
          v-if="!isMessagePlatformSessionId(floatingSession.id)"
          type="button" class="w-full flex items-center gap-2.5 px-2.5 h-8 text-[13px] whitespace-nowrap cursor-pointer menu-item"
          @click="toggleSessionArchive(floatingSession)"
        >
          <component :is="floatingSession.isArchived ? ArchiveRestore : Archive" :size="15" :stroke-width="1.75" class="shrink-0" aria-hidden="true" />
          {{ t(floatingSession.isArchived ? 'sessionUnarchive' : 'sessionArchive') }}
        </button>
        <button
          type="button"
          class="w-full flex items-center gap-2.5 px-2.5 h-8 text-[13px] whitespace-nowrap cursor-pointer menu-item"
          @click="sessions.renameFromFloatingMenu"
        >
          <Pencil :size="15" :stroke-width="1.75" class="shrink-0" aria-hidden="true" />
          <span>{{ t('rename') }}</span>
        </button>
        <button
          type="button" class="w-full flex items-center gap-2.5 px-2.5 h-8 text-[13px] whitespace-nowrap cursor-pointer menu-item"
          :disabled="sessions.forkingSession"
          @click="sessions.forkSession(floatingSession.id)"
        >
          <GitFork :size="15" :stroke-width="1.75" class="shrink-0" aria-hidden="true" />
          {{ t('sessionFork') }}
        </button>
        <button
          type="button" class="w-full flex items-center gap-2.5 px-2.5 h-8 text-[13px] whitespace-nowrap cursor-pointer menu-item"
          @click="showSessionExport(floatingSession)"
        >
          <Download :size="15" :stroke-width="1.75" class="shrink-0" aria-hidden="true" />
          {{ t('sessionExport') }}
        </button>
        <div class="menu-divider" role="separator" />
        <button
          type="button"
          class="w-full flex items-center gap-2.5 px-2.5 h-8 text-[13px] whitespace-nowrap cursor-pointer menu-item-danger"
          @click="sessions.deleteFromFloatingMenu"
        >
          <Trash2 :size="15" :stroke-width="1.75" class="shrink-0" aria-hidden="true" />
          <span>{{ t('delete') }}</span>
        </button>
      </div>
    </Transition>

    <SecretRequestDrawer
      v-if="store.pendingSecret"
      :key="`${store.currentSessionId}:${store.pendingSecret.toolCallId}`"
      :request="store.pendingSecret.request"
      :tool-call-id="store.pendingSecret.toolCallId"
      :submit="store.submitSecret"
    />

    <SettingsModal
      v-model:visible="ui.settingsVisible"
      :initial-tab="settingsInitialTab"
      :focused-skill-id="settingsSkillId"
      :working-directory="sessions.currentSession?.workingDirectory ?? ''"
      :has-update-notice="hasUnreadUpdate"
      :mark-update-notice-read="markUpdateNoticeRead"
      @refresh-model-options="models.refreshModelOptions"
      @open-session="openSessionFromSettings"
    />

    <UpdateInstallDialog
      v-if="quickInstallJob"
      :visible="true"
      :current="quickInstallJob.current || updateCheckResult?.current || ''"
      :latest="quickInstallJob.target || updateLatestVersion"
      @update:visible="quickInstallJob = null"
    />

    <HomeDialogs
      v-model:rename-visible="ui.renameVisible"
      v-model:rename-value="ui.renameValue"
      v-model:delete-confirm-visible="ui.deleteConfirmVisible"
      v-model:tool-detail-visible="tools.toolDetailVisible"
      v-model:shortcuts-help-visible="shortcutsHelpVisible"
      :is-mac="isMac"
      :is-desktop="isDesktop"
      :voice-shortcut="composerRef?.voiceShortcut"
      :tool-detail-dialog-width="tools.toolDetailDialogWidth"
      :tool-detail-items="tools.toolDetailItems"
      :tool-detail-tool-timeline="tools.toolDetailToolTimeline"
      @confirm-rename="sessions.confirmRename"
      @confirm-delete-session="sessions.confirmDeleteSession"
      @approve-tool-call="store.approveToolCall($event, true)"
      @reject-tool-call="store.approveToolCall($event, false)"
    />

  </div>
</template>

<style>
@import './home-page.css';

.mcp-chat-warning {
  background: color-mix(in srgb, var(--color-warning) 8%, transparent);
  border: 1px solid color-mix(in srgb, var(--color-warning) 22%, transparent);
  color: var(--color-warning);
  font-size: 12px;
  line-height: 1.45;
}

.mcp-chat-warning-reasons {
  max-height: 6rem;
  overflow: auto;
  overflow-wrap: anywhere;
}

.chat-drop-overlay {
  position: absolute;
  inset: 12px;
  z-index: 40;
  display: flex;
  align-items: center;
  justify-content: center;
  border-radius: 12px;
  background: color-mix(in srgb, var(--bg-main) 88%, transparent);
}

.chat-drop-card {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  padding: 24px 32px;
  border-radius: 12px;
  border: 1.5px dashed var(--sb-brand);
  background: var(--primary-alpha-06);
  color: var(--text-primary);
  text-align: center;
}

.chat-drop-title {
  font-size: 14px;
  font-weight: 650;
}

.chat-drop-hint {
  font-size: 12px;
  color: var(--text-muted);
}
</style>
