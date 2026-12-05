import { apiClient } from './client'
import type { DiscoveredModel, LLMConfig, LLMProvider, ProviderForm, ProviderPresetCatalog } from '@/types/settings'

type ModelPayload = { providerId: string; name: string; model: string; contextSize: number; contextSizeSource: 'auto' | 'detected' | 'fallback' | 'manual'; supportsVision: boolean }

export const llmAPI = {
  list: async () => (await apiClient.get<LLMConfig[]>('/api/llm-configs')).data,
  create: async (payload: ModelPayload) => (await apiClient.post<LLMConfig>('/api/llm-configs', payload)).data,
  update: async (id: string, payload: ModelPayload) => apiClient.put(`/api/llm-configs/${encodeURIComponent(id)}`, payload),
  remove: async (id: string) => apiClient.delete(`/api/llm-configs/${encodeURIComponent(id)}`),
  presets: async () => (await apiClient.get<ProviderPresetCatalog>('/api/llm-providers/presets')).data,
  providers: async () => (await apiClient.get<LLMProvider[]>('/api/llm-providers')).data,
  createProvider: async (payload: ProviderForm) => (await apiClient.post<LLMProvider>('/api/llm-providers', payload)).data,
  updateProvider: async (id: string, payload: ProviderForm) => apiClient.put(`/api/llm-providers/${encodeURIComponent(id)}`, payload),
  removeProvider: async (id: string) => apiClient.delete(`/api/llm-providers/${encodeURIComponent(id)}`),
  discover: async (id: string) => (await apiClient.post<DiscoveredModel[]>(`/api/llm-providers/${encodeURIComponent(id)}/discover`)).data,
}
