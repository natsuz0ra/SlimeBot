import type { MCPRuntimeStatus, MCPToolItem } from '@/types/settings'

export type MCPToolsBadgeTone = 'ok' | 'warn' | 'muted'

export interface MCPToolsBadge {
  label: string
  count?: number
  tone: MCPToolsBadgeTone
}

export function formatMCPToolParameters(tool: Pick<MCPToolItem, 'parameterCount' | 'requiredParameters'>) {
  const count = `${tool.parameterCount} 参数`
  const requiredParameters = Array.isArray(tool.requiredParameters) ? tool.requiredParameters : []
  if (!requiredParameters.length) {
    return count
  }
  return `${count} · 必填 ${requiredParameters.join(', ')}`
}

export function getMCPToolsBadge(enabled: boolean, loading: boolean, status?: MCPRuntimeStatus): MCPToolsBadge {
  if (!enabled) return { label: 'mcpToolsDisabled', tone: 'muted' }
  if (status?.status === 'error') return { label: 'mcpToolsUnavailable', tone: 'warn' }
  if (loading) return { label: 'mcpToolsChecking', tone: 'muted' }
  if (!status) return { label: 'mcpToolsUnchecked', tone: 'muted' }
  return { label: 'mcpToolsCount', count: status.toolCount, tone: 'ok' }
}

export function filterMCPTools(tools: MCPToolItem[], query: string) {
  const needle = query.trim().toLowerCase()
  if (!needle) return tools
  return tools.filter((tool) => {
    return tool.name.toLowerCase().includes(needle) || (tool.description || '').toLowerCase().includes(needle)
  })
}
