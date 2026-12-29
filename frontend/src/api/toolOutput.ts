import { apiClient } from './client'

export async function fetchToolOutput(sessionId: string, messageId: string, toolCallId: string): Promise<string> {
  const path = `/api/sessions/${encodeURIComponent(sessionId)}/messages/${encodeURIComponent(messageId)}/tools/${encodeURIComponent(toolCallId)}/output`
  const { data } = await apiClient.get<{ output: string }>(path)
  if (typeof data?.output !== 'string') throw new Error('Invalid tool output response')
  return data.output
}
