export type ApprovalMode = 'standard' | 'auto_review' | 'auto'

export interface ApprovalAllowRule {
  id: string
  tool: string
  pattern?: string
  workspace?: string
  enabled: boolean
}
export type ThinkingLevel = 'off' | 'minimal' | 'low' | 'medium' | 'high' | 'xhigh' | 'max'
export type SandboxMode = 'read-only' | 'workspace-write' | 'danger-full-access'
export type SettingsTabKey = 'basic' | 'shortcuts' | 'voice' | 'llm' | 'mcp' | 'acp' | 'computer' | 'skills' | 'agents' | 'archived' | 'memory' | 'privacy' | 'usage' | 'platform' | 'update' | 'about'
export type MemoryTarget = 'memory' | 'user'
export type WebSearchMode = 'auto' | 'tool_only' | 'off'
export type WebSearchBackend = 'tavily' | 'deepseek' | 'zhipu' | 'kimi'
export type WebSearchProvider = 'auto' | WebSearchBackend

export interface WebSearchBackendStatus {
  provider: WebSearchBackend
  ready: boolean
  usingModelKey: boolean
  hasModelKey: boolean
}

export interface WebSearchStatus {
  resolvedProvider: WebSearchBackend | ''
  usingModelKey: boolean
  availableProviders: WebSearchBackendStatus[]
}

export interface ProxyTestResult {
  success: boolean
  route: 'proxy' | 'environment' | 'direct'
  targetUrl: string
  latencyMs: number
  statusCode?: number
  errorCode?: 'timeout' | 'dns' | 'tls' | 'refused' | 'network' | 'http' | 'proxy_auth' | 'proxy_http'
}

export interface AppSettings {
  subagentMaxDepth?: number
  language: 'zh-CN' | 'en-US'
  defaultModel?: string
  messagePlatformDefaultModel?: string
  messagePlatformThinkingLevel?: ThinkingLevel
  messagePlatformApprovalMode?: ApprovalMode
  scheduledTaskDefaultModel?: string
  webSearchKey?: string
  webSearchApiKeys?: Partial<Record<WebSearchBackend, string>>
  webSearchMode?: WebSearchMode
  webSearchProvider?: WebSearchProvider
  webSearchStatus?: WebSearchStatus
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

export interface MemoryTargetState {
  target: MemoryTarget
  entries: string[]
  usageChars: number
  charLimit: number
  entryCount: number
  enabled: boolean
}

export interface MemorySnapshot {
  memory: MemoryTargetState
  user: MemoryTargetState
  memoryEnabled: boolean
  memoryUserProfileEnabled: boolean
  memoryNudgeInterval: number
  memoryDirectory: string
}

export type ModelProvider = 'openai' | 'anthropic' | 'deepseek' | 'gemini'
export type ProviderAuthHeader = '' | 'x-api-key' | 'bearer'

export interface ThinkingCapability {
  supported: boolean
  mode: 'none' | 'always' | 'toggle' | 'levels' | 'budget' | 'unknown'
  canDisable: boolean
  alwaysOn?: boolean
  levels?: ThinkingLevel[]
  defaultLevel?: ThinkingLevel
}

export interface LLMConfig {
  thinking?: ThinkingCapability
  id: string
  name: string
  providerId: string
  providerName?: string
  providerIcon?: string
  providerPresetId?: string
  provider: ModelProvider
  baseUrl: string
  model: string
  contextSize?: number
  contextSizeSource?: 'detected' | 'fallback' | 'manual'
  /** Undefined means the default: images are sent inline to the model. */
  supportsVision?: boolean
}

export interface LLMProvider {
  id: string
  name: string
  protocol: ModelProvider
  presetId?: string
  icon?: string
  regionId?: string
  authHeader?: ProviderAuthHeader
  headers?: Record<string, string>
  baseUrl: string
  hasApiKey: boolean
}

export interface ProviderPresetRegion {
  id: string
  name: string
  endpoints: Partial<Record<ModelProvider, string>>
  website?: string
  keysUrl?: string
  lists?: boolean
  defaultModels?: string[]
}

export interface ProviderPreset extends Omit<ProviderPresetRegion, 'lists'> {
  protocol: ModelProvider
  icon: string
  kind: 'vendor' | 'relay' | 'local'
  note?: string
  regionLabel?: string
  regions?: ProviderPresetRegion[]
  noKey?: boolean
  noList?: boolean
  keyHint?: string
  endpointHint?: string
  endpointPlaceholder?: string
  headerHints?: string[]
  modelPrefix?: string
}

export interface ProviderPresetCatalog {
  presets: ProviderPreset[]
  moreIcons: string[]
}

export interface ProviderForm {
  name: string
  protocol: ModelProvider
  baseUrl: string
  apiKey: string
  clearApiKey: boolean
  presetId: string
  icon: string
  regionId: string
  authHeader: ProviderAuthHeader
  headers: Record<string, string>
}

export interface DiscoveredModel {
  thinking?: ThinkingCapability
  id: string
  name: string
  contextSize?: number
}

export interface MCPConfig {
  id: string
  name: string
  config: string
  isEnabled: boolean
  createdAt?: string
  updatedAt?: string
  runtimeStatus?: MCPRuntimeStatus
}

export interface MCPRuntimeStatus {
  status: 'ok' | 'error'
  error?: string
  checkedAt: string
  toolCount: number
}

export type MCPToolLoadStatus = 'loaded' | 'error' | 'disabled'

export interface MCPToolParameterSummary {
  name: string
  type: string
  required: boolean
  description: string
}

export interface MCPToolItem {
  name: string
  functionName: string
  description: string
  parameterCount: number
  requiredParameters: string[]
  parameters: MCPToolParameterSummary[]
  inputSchema: Record<string, unknown>
}

export interface MCPToolListResponse {
  configId: string
  name: string
  isEnabled: boolean
  status: MCPToolLoadStatus
  toolCount: number
  loadedAt: string
  tools: MCPToolItem[]
  error: string
}

export interface SkillItem {
  id: string
  name: string
  relativePath: string
  description: string
  source: string
  sourceLabel: string
  provider: string
  readOnly: boolean
  enabled: boolean
  absolutePath?: string
  uploadedAt: string
  createdAt?: string
  updatedAt?: string
}

export type MessagePlatformCategory = 'china' | 'global' | 'selfhosted'
export type MessagePlatformTransport = 'websocket' | 'webhook' | 'polling' | 'sse' | 'socket'

export interface MessagePlatformFieldOption {
  value: string
  label: string
}

export interface MessagePlatformField {
  key: string
  label: string
  type: 'text' | 'password' | 'select' | 'boolean' | 'number' | 'textarea'
  required: boolean
  secret: boolean
  default?: string | number | boolean
  placeholder?: string
  help?: string
  options?: MessagePlatformFieldOption[]
  section: 'credentials' | 'access'
}

export interface MessagePlatformSpec {
  id: string
  name: string
  category: MessagePlatformCategory
  transport: MessagePlatformTransport
  icon: string
  description: string
  docsUrl: string
  webhookPath?: string
  supportsButtons: boolean
  maxMessageLen: number
  maxMessageUnit: 'runes' | 'bytes' | 'utf16'
  fields: MessagePlatformField[]
}

export interface MessagePlatformStatus {
  platform: string
  state: 'disabled' | 'stopped' | 'connecting' | 'connected' | 'error'
  lastError?: string
  connectedAt?: string
}

export interface MessagePlatformConfig {
  id: string
  platform: string
  displayName: string
  authConfigJson: string
  isEnabled: boolean
  configuredSecrets?: string[]
  status?: MessagePlatformStatus
  createdAt?: string
  updatedAt?: string
}

export interface MessagePlatformTestResult {
  ok: boolean
  message: string
  latencyMs: number
}

export interface WeixinQRStartResult {
  qrcode: string
  qrUrl: string
  baseUrl: string
}

export interface WeixinQRPollResult {
  status: 'wait' | 'scaned' | 'confirmed' | 'expired'
  accountId?: string
  token?: string
  baseUrl?: string
}
