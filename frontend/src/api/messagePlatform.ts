import { apiClient } from './client'
import type { DeliverablePlatformChat } from './schedule'
import type {
  MessagePlatformConfig, MessagePlatformSpec, MessagePlatformTestResult, WeixinQRPollResult, WeixinQRStartResult,
} from '@/types/settings'

export type MessagePlatformConfigInput = Pick<MessagePlatformConfig, 'platform' | 'displayName' | 'authConfigJson' | 'isEnabled'>

const path = '/api/message-platform-configs'

export const messagePlatformAPI = {
  catalog: async () => (await apiClient.get<MessagePlatformSpec[]>(`${path}/catalog`)).data,
  list: async (signal?: AbortSignal) => (await apiClient.get<MessagePlatformConfig[]>(path, { signal })).data,
  recentChats: async (id: string, signal?: AbortSignal) =>
    (await apiClient.get<DeliverablePlatformChat[]>(`${path}/${encodeURIComponent(id)}/recent-chats`, { signal })).data,
  create: async (payload: MessagePlatformConfigInput) =>
    (await apiClient.post<MessagePlatformConfig>(path, payload)).data,
  update: async (id: string, payload: MessagePlatformConfigInput & { clearSecrets?: string[] }) =>
    apiClient.put(`${path}/${encodeURIComponent(id)}`, payload),
  remove: async (id: string) => apiClient.delete(`${path}/${encodeURIComponent(id)}`),
  test: async (payload: { id?: string; platform: string; authConfigJson?: string }, signal?: AbortSignal) =>
    (await apiClient.post<MessagePlatformTestResult>(`${path}/test`, payload, { timeout: 20000, signal })).data,
  startWeixinQR: async (signal?: AbortSignal) =>
    (await apiClient.post<WeixinQRStartResult>(`${path}/weixin/qr-start`, undefined, { timeout: 40000, signal })).data,
  pollWeixinQR: async (qrcode: string, baseUrl?: string, signal?: AbortSignal) =>
    (await apiClient.get<WeixinQRPollResult>(`${path}/weixin/qr-poll`, { params: { qrcode, baseUrl }, timeout: 40000, signal })).data,
}
