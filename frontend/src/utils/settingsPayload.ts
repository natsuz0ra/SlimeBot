import type { AppSettings, ApprovalAllowRule, ApprovalMode, SandboxMode, ThinkingLevel } from '../types/settings'

export type SettingsPayload = {
  subagentMaxDepth?: number
  language: 'zh-CN' | 'en-US'
  defaultModel?: string
  messagePlatformDefaultModel?: string
  messagePlatformThinkingLevel?: ThinkingLevel
  messagePlatformApprovalMode?: ApprovalMode
  scheduledTaskDefaultModel?: string
  webSearchApiKey?: string
  proxyUrl?: string
  approvalMode?: ApprovalMode
  approvalAllowRules?: ApprovalAllowRule[]
  keyboardShortcuts?: Record<string, string>
  thinkingLevel?: ThinkingLevel
  sandboxMode?: SandboxMode
  sandboxWritableRoots?: string[]
  sandboxNetworkEnabled?: boolean
  sandboxNetworkAllowedDomains?: string[]
  cliSandboxMode?: SandboxMode
  cliSandboxWritableRoots?: string[]
  cliSandboxNetworkEnabled?: boolean
  cliSandboxNetworkAllowedDomains?: string[]
  memoryEnabled?: boolean
  memoryUserProfileEnabled?: boolean
  memoryCharLimit?: number
  memoryUserCharLimit?: number
  memoryNudgeInterval?: number
  skillAutoLearning?: boolean
}

export function normalizeSettingsPayload(data: Partial<SettingsPayload>): AppSettings {
  return {
    ...(data as SettingsPayload),
    language: data.language || 'zh-CN',
    webSearchKey: data.webSearchApiKey,
    proxyUrl: data.proxyUrl || '',
    approvalMode: data.approvalMode || 'standard',
    approvalAllowRules: Array.isArray(data.approvalAllowRules) ? data.approvalAllowRules : [],
    keyboardShortcuts: data.keyboardShortcuts && typeof data.keyboardShortcuts === 'object' ? { ...data.keyboardShortcuts } : {},
    thinkingLevel: data.thinkingLevel || 'off',
    messagePlatformThinkingLevel: data.messagePlatformThinkingLevel || 'off',
    messagePlatformApprovalMode: data.messagePlatformApprovalMode || 'standard',
    sandboxMode: data.sandboxMode || 'workspace-write',
    sandboxWritableRoots: Array.isArray(data.sandboxWritableRoots) ? data.sandboxWritableRoots : [],
    sandboxNetworkEnabled: data.sandboxNetworkEnabled !== undefined ? data.sandboxNetworkEnabled : true,
    sandboxNetworkAllowedDomains: Array.isArray(data.sandboxNetworkAllowedDomains) ? data.sandboxNetworkAllowedDomains : [],
    cliSandboxMode: data.cliSandboxMode || 'workspace-write',
    cliSandboxWritableRoots: Array.isArray(data.cliSandboxWritableRoots) ? data.cliSandboxWritableRoots : [],
    cliSandboxNetworkEnabled: data.cliSandboxNetworkEnabled !== undefined ? data.cliSandboxNetworkEnabled : true,
    cliSandboxNetworkAllowedDomains: Array.isArray(data.cliSandboxNetworkAllowedDomains) ? data.cliSandboxNetworkAllowedDomains : [],
    memoryEnabled: data.memoryEnabled !== undefined ? data.memoryEnabled : true,
    memoryUserProfileEnabled: data.memoryUserProfileEnabled !== undefined ? data.memoryUserProfileEnabled : true,
    memoryCharLimit: typeof data.memoryCharLimit === 'number' ? data.memoryCharLimit : 2200,
    memoryUserCharLimit: typeof data.memoryUserCharLimit === 'number' ? data.memoryUserCharLimit : 1375,
    memoryNudgeInterval: typeof data.memoryNudgeInterval === 'number' ? data.memoryNudgeInterval : 10,
    skillAutoLearning: data.skillAutoLearning ?? false,
  }
}

export function buildSettingsPayload(payload: Partial<AppSettings>): Partial<SettingsPayload> {
  const wirePayload: Partial<SettingsPayload> = {}
  if (payload.subagentMaxDepth !== undefined) wirePayload.subagentMaxDepth = payload.subagentMaxDepth
  if (payload.language !== undefined) wirePayload.language = payload.language
  if (payload.defaultModel !== undefined) wirePayload.defaultModel = payload.defaultModel
  if (payload.messagePlatformDefaultModel !== undefined) wirePayload.messagePlatformDefaultModel = payload.messagePlatformDefaultModel
  if (payload.messagePlatformThinkingLevel !== undefined) wirePayload.messagePlatformThinkingLevel = payload.messagePlatformThinkingLevel
  if (payload.messagePlatformApprovalMode !== undefined) wirePayload.messagePlatformApprovalMode = payload.messagePlatformApprovalMode
  if (payload.scheduledTaskDefaultModel !== undefined) wirePayload.scheduledTaskDefaultModel = payload.scheduledTaskDefaultModel
  if (payload.webSearchKey !== undefined) wirePayload.webSearchApiKey = payload.webSearchKey
  if (payload.proxyUrl !== undefined) wirePayload.proxyUrl = payload.proxyUrl
  if (payload.approvalMode !== undefined) wirePayload.approvalMode = payload.approvalMode
  if (payload.approvalAllowRules !== undefined) wirePayload.approvalAllowRules = payload.approvalAllowRules
  if (payload.keyboardShortcuts !== undefined) wirePayload.keyboardShortcuts = payload.keyboardShortcuts
  if (payload.thinkingLevel !== undefined) wirePayload.thinkingLevel = payload.thinkingLevel
  if (payload.sandboxMode !== undefined) wirePayload.sandboxMode = payload.sandboxMode
  if (payload.sandboxWritableRoots !== undefined) wirePayload.sandboxWritableRoots = payload.sandboxWritableRoots
  if (payload.sandboxNetworkEnabled !== undefined) wirePayload.sandboxNetworkEnabled = payload.sandboxNetworkEnabled
  if (payload.sandboxNetworkAllowedDomains !== undefined) wirePayload.sandboxNetworkAllowedDomains = payload.sandboxNetworkAllowedDomains
  if (payload.cliSandboxMode !== undefined) wirePayload.cliSandboxMode = payload.cliSandboxMode
  if (payload.cliSandboxWritableRoots !== undefined) wirePayload.cliSandboxWritableRoots = payload.cliSandboxWritableRoots
  if (payload.cliSandboxNetworkEnabled !== undefined) wirePayload.cliSandboxNetworkEnabled = payload.cliSandboxNetworkEnabled
  if (payload.cliSandboxNetworkAllowedDomains !== undefined) wirePayload.cliSandboxNetworkAllowedDomains = payload.cliSandboxNetworkAllowedDomains
  if (payload.memoryEnabled !== undefined) wirePayload.memoryEnabled = payload.memoryEnabled
  if (payload.memoryUserProfileEnabled !== undefined) wirePayload.memoryUserProfileEnabled = payload.memoryUserProfileEnabled
  if (payload.memoryCharLimit !== undefined) wirePayload.memoryCharLimit = payload.memoryCharLimit
  if (payload.memoryUserCharLimit !== undefined) wirePayload.memoryUserCharLimit = payload.memoryUserCharLimit
  if (payload.memoryNudgeInterval !== undefined) wirePayload.memoryNudgeInterval = payload.memoryNudgeInterval
  if (payload.skillAutoLearning !== undefined) wirePayload.skillAutoLearning = payload.skillAutoLearning
  return wirePayload
}
