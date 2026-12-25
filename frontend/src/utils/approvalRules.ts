import type { ToolCallItem } from '../api/chat'
import type { ApprovalAllowRule } from '../types/settings'

const SHELL_CONTROL_PATTERN = /(&&|\|\||[;|`\n\r><&]|\$\()/

export interface ApprovalRulePreset {
  tool: string
  pattern?: string
  label: string
}

export const APPROVAL_RULE_PRESETS: ApprovalRulePreset[] = [
  { tool: 'exec', pattern: 'git status', label: 'git status' },
  { tool: 'exec', pattern: 'git diff', label: 'git diff' },
  { tool: 'exec', pattern: 'git log', label: 'git log' },
  { tool: 'exec', pattern: 'go test', label: 'go test' },
  { tool: 'exec', pattern: 'npm test', label: 'npm test' },
  { tool: 'file_edit', pattern: '', label: 'file_edit' },
]

export function isSafeExecPrefix(command: string): boolean {
  const trimmed = command.trim()
  if (!trimmed) return false
  return !SHELL_CONTROL_PATTERN.test(trimmed)
}

/**
 * Derive a safe, narrow auto-approval rule suggestion from a pending tool call.
 * Returns null if the call is high-risk, interactive, or contains shell chaining.
 */
export function suggestAllowRuleFromToolCall(
  item: ToolCallItem,
  workspace = '',
): Omit<ApprovalAllowRule, 'id'> | null {
  if (item.toolName === 'ask_questions' || item.toolName === 'request_secret') return null
  if (item.reviewRisk === 'high' || item.reviewRisk === 'critical') return null
  if (item.toolName === 'exec') {
    const rawCmd = typeof item.params?.command === 'string' ? item.params.command.trim() : ''
    if (!isSafeExecPrefix(rawCmd)) return null
    const tokens = rawCmd.split(/\s+/).filter(Boolean)
    if (tokens.length === 0) return null
    // Use first two tokens for subcommand CLIs (git/npm/go/cargo/pnpm/yarn/docker/kubectl),
    // otherwise keep the executable name itself unless it's a single-word command.
    const subcommandTools = new Set(['git', 'go', 'npm', 'npx', 'pnpm', 'yarn', 'cargo', 'docker', 'kubectl', 'uv', 'pytest', 'make'])
    const prefix = tokens.length >= 2 && subcommandTools.has(tokens[0]!.toLowerCase()) && !tokens[1]!.startsWith('-')
      ? `${tokens[0]} ${tokens[1]}`
      : tokens[0]!
    return {
      tool: 'exec',
      pattern: prefix,
      workspace: workspace.trim() || undefined,
      enabled: true,
    }
  }
  return {
    tool: item.toolName,
    pattern: item.command && item.command !== 'run' ? item.command : undefined,
    workspace: workspace.trim() || undefined,
    enabled: true,
  }
}

export function formatApprovalRuleSummary(rule: Pick<ApprovalAllowRule, 'tool' | 'pattern'>): string {
  const pattern = rule.pattern?.trim()
  return pattern ? `${rule.tool}: ${pattern}` : rule.tool
}

export function appendUniqueAllowRule(
  existing: ApprovalAllowRule[],
  candidate: Omit<ApprovalAllowRule, 'id'>,
): ApprovalAllowRule[] {
  const key = (r: Pick<ApprovalAllowRule, 'tool' | 'pattern' | 'workspace'>) =>
    `${r.tool.trim().toLowerCase()}\0${(r.pattern ?? '').trim()}\0${(r.workspace ?? '').trim()}`
  const targetKey = key(candidate)
  const found = existing.findIndex(item => key(item) === targetKey)
  if (found >= 0) {
    return existing.map((item, idx) => idx === found ? { ...item, enabled: true } : item)
  }
  const id = `rule-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`
  return [...existing, { ...candidate, id, enabled: candidate.enabled ?? true }]
}
