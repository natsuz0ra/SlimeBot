import { apiClient } from './client'
import type { ComputerDoctorReport, ComputerInstallState, ComputerUseConfig, ComputerUseStatus } from '@/types/computerUse'

const url = '/api/computer-use'

export const computerUseAPI = {
  status: async (refresh = false, signal?: AbortSignal) =>
    (await apiClient.get<ComputerUseStatus>(`${url}/status`, { params: { refresh }, timeout: 45000, signal })).data,
  config: async (value: ComputerUseConfig) => (await apiClient.put<ComputerUseConfig>(`${url}/config`, value)).data,
  install: async () => (await apiClient.post<ComputerInstallState>(`${url}/install`)).data,
  update: async () => (await apiClient.post<ComputerInstallState>(`${url}/update`)).data,
  cancel: async () => (await apiClient.post<ComputerInstallState>(`${url}/cancel`)).data,
  uninstall: async () => apiClient.delete(`${url}/driver`),
  doctor: async () => (await apiClient.post<ComputerDoctorReport>(`${url}/doctor`, undefined, { timeout: 120000 })).data,
}
