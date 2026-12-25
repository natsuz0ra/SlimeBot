import type { PrivacyConfig, PrivacyPreview, PrivacySnapshot } from "../types/privacy.js";
import type { ComputerDoctorReport, ComputerInstallState, ComputerStatus } from "../utils/computer.js";
/**
 * HTTP API client for the Go backend REST API.
 * CLI mode uses X-CLI-Token header for bypass auth.
 */

import type {
  Session,
  SessionListResponse,
  SessionHistoryPayload,
  LLMConfig,
  LLMProvider,
  LLMProviderInput,
  ProviderPresetCatalog,
  DiscoveredModel,
  MCPConfig,
  MCPToolListResponse,
  Skill,
  Settings,
  MemorySnapshot,
  MemoryTarget,
  ContextUsage,
  CompactContextResult,
  Checkpoint,
  CheckpointDetail,
  CheckpointDiff,
  CheckpointRollbackMode,
  PersistedBackgroundTask,
  UsageGroup,
  UsageSummary,
  UpdateCheckResult,
  UpdateJobStatus,
} from "../types.js";

export function daemonWorkspaceHeaders(): Record<string, string> {
  const cwd = process.env.SLIMEBOT_CLI_CWD;
  if (process.env.SLIMEBOT_DAEMON_ATTACHED === "1" && cwd) {
    return { "X-CLI-Working-Directory": encodeURIComponent(cwd) };
  }
  return {};
}

export class APIClient {
  private baseURL: string;
  private cliToken: string;

  constructor(baseURL: string, cliToken: string) {
    this.baseURL = baseURL;
    this.cliToken = cliToken;
  }

  private async request<T>(path: string, options: RequestInit = {}): Promise<T> {
    const url = `${this.baseURL}${path}`;
    const headers: Record<string, string> = {
      "Content-Type": "application/json",
      "X-CLI-Token": this.cliToken,
      ...daemonWorkspaceHeaders(),
      ...(options.headers as Record<string, string> ?? {}),
    };

    const res = await fetch(url, { ...options, headers });
    if (!res.ok) {
      const body = await res.text().catch(() => "");
      throw new Error(`API ${res.status}: ${body || res.statusText}`);
    }
    if (res.status === 204) {
      return undefined as T;
    }

    const text = await res.text();
    if (!text.trim()) {
      return undefined as T;
    }
    return JSON.parse(text) as T;
  }

  cooperativeTurns(id: string, turnId?: string): Promise<import("../types/cooperative.js").CooperativeSnapshot["turns"]> { return this.request(`/api/agents/${encodeURIComponent(id)}/turns${turnId ? `?turnId=${encodeURIComponent(turnId)}` : ""}`); }
  cooperativeSnapshot(id: string): Promise<import("../types/cooperative.js").CooperativeSnapshot> { return this.request(`/api/sessions/${encodeURIComponent(id)}/cooperative`); }
  cooperativeAction(id: string, input: Record<string, unknown>): Promise<unknown> { return this.request(`/api/agents/${encodeURIComponent(id)}/actions`, {method:"POST", body:JSON.stringify(input)}); }
  cooperativeStop(id: string): Promise<unknown> { return this.request(`/api/sessions/${encodeURIComponent(id)}/cooperative/stop`, {method:"POST"}); }
  cooperativeTask(id: string, input: Record<string, unknown>): Promise<unknown> { return this.request(`/api/sessions/${encodeURIComponent(id)}/cooperative/tasks`, {method:"POST", body:JSON.stringify(input)}); }
  cooperativeArtifact(id: string, root: string, action: string, command?: string): Promise<{diff?: string}> { return this.request(`/api/agent-artifacts/${encodeURIComponent(id)}/actions`, {method:"POST", body:JSON.stringify({rootId:root,action,command})}); }
  cooperativeApprove(id: string, approved: boolean): Promise<unknown> { return this.request(`/api/agent-approvals/${encodeURIComponent(id)}`, {method:"POST",body:JSON.stringify({approved})}); }
  // ===== Sessions =====

  listSessions(limit = 200, offset = 0, q = ""): Promise<SessionListResponse> {
    const params = new URLSearchParams();
    if (limit) params.set("limit", String(limit));
    if (offset) params.set("offset", String(offset));
    if (q) params.set("q", q);
    return this.request(`/api/sessions?${params}`);
  }

  createSession(name?: string, workingDirectory?: string): Promise<Session> {
    return this.request("/api/sessions", {
      method: "POST",
      body: JSON.stringify({ name: name || "New Chat", workingDirectory }),
    });
  }

  searchWorkspaceFiles(id: string, workingDirectory: string, q: string, signal: AbortSignal): Promise<string[]> {
    const params = new URLSearchParams(id ? { q } : { workingDirectory, q });
    const endpoint = id ? `/api/sessions/${encodeURIComponent(id)}/workspace/files` : "/api/working-directory/files";
    return this.request(`${endpoint}?${params}`, { signal });
  }

  deleteSession(id: string): Promise<void> {
    return this.request(`/api/sessions/${id}`, { method: "DELETE" }).then(() => {});
  }

  renameSession(id: string, name: string): Promise<void> {
    return this.request(`/api/sessions/${id}/name`, {
      method: "PATCH",
      body: JSON.stringify({ name }),
    }).then(() => {});
  }

  getSessionMessages(id: string, limit = 500, before?: { createdAt: string; seq: number }): Promise<SessionHistoryPayload> {
    const query = new URLSearchParams({ limit: String(limit) });
    if (before) {
      query.set("before", before.createdAt);
      query.set("beforeSeq", String(before.seq));
    }
    return this.request(`/api/sessions/${encodeURIComponent(id)}/messages?${query}`);
  }

  rollbackMessage(sessionId: string, messageId: string): Promise<{ messageId: string; content: string; seq: number }> {
    return this.request(
      `/api/sessions/${encodeURIComponent(sessionId)}/messages/${encodeURIComponent(messageId)}/rollback`,
      { method: "POST" },
    );
  }

  getContextUsage(id: string, modelId: string): Promise<ContextUsage> {
    const params = new URLSearchParams({ modelId });
    return this.request(`/api/sessions/${encodeURIComponent(id)}/context-usage?${params}`);
  }

  findSessionContent(id: string, q: string): Promise<{
    matches: Array<{
      messageId: string;
      seq: number;
      role: "user" | "assistant";
      snippet: string;
      createdAt: string;
      matchCount: number;
    }>;
    total: number;
  }> {
    const params = new URLSearchParams({ q });
    return this.request(`/api/sessions/${encodeURIComponent(id)}/messages/search?${params}`);
  }

  compactContext(id: string, modelId: string): Promise<CompactContextResult> {
    return this.request(`/api/sessions/${encodeURIComponent(id)}/context/compact`, {
      method: "POST",
      body: JSON.stringify({ modelId }),
    });
  }

  // ===== Checkpoints =====

  async listCheckpoints(sessionId: string): Promise<Checkpoint[]> {
    const resp = await this.request<{ checkpoints: Checkpoint[] }>(
      `/api/sessions/${encodeURIComponent(sessionId)}/checkpoints`,
    );
    return resp?.checkpoints ?? [];
  }

  getCheckpoint(sessionId: string, checkpointId: string): Promise<CheckpointDetail> {
    return this.request(
      `/api/sessions/${encodeURIComponent(sessionId)}/checkpoints/${encodeURIComponent(checkpointId)}`,
    );
  }

  diffCheckpoint(sessionId: string, checkpointId: string, filePath: string): Promise<CheckpointDiff> {
    const params = new URLSearchParams({ path: filePath });
    return this.request(
      `/api/sessions/${encodeURIComponent(sessionId)}/checkpoints/${encodeURIComponent(checkpointId)}/diff?${params}`,
    );
  }

  rollbackCheckpoint(sessionId: string, checkpointId: string, mode: CheckpointRollbackMode): Promise<void> {
    return this.request(
      `/api/sessions/${encodeURIComponent(sessionId)}/checkpoints/${encodeURIComponent(checkpointId)}/rollback`,
      {
        method: "POST",
        body: JSON.stringify({ mode }),
      },
    ).then(() => {});
  }

  // ===== Background Tasks =====

  listBackgroundTasks(sessionId: string, limit = 100): Promise<PersistedBackgroundTask[]> {
    const params = new URLSearchParams({ limit: String(limit) });
    return this.request(`/api/sessions/${encodeURIComponent(sessionId)}/background-tasks?${params}`);
  }

  actOnBackgroundTask(taskId: string, action: "retry" | "continue" | "stop"): Promise<PersistedBackgroundTask> {
    return this.request(`/api/background-tasks/${encodeURIComponent(taskId)}/actions`, {
      method: "POST",
      body: JSON.stringify({ action }),
    });
  }

  // ===== Usage =====

  async getUsageSummary(
    groupBy: UsageGroup,
    options?: { since?: string; until?: string; rootSessionId?: string },
  ): Promise<UsageSummary[]> {
    const params = new URLSearchParams({ groupBy });
    if (options?.since) params.set("since", options.since);
    if (options?.until) params.set("until", options.until);
    if (options?.rootSessionId) params.set("rootSessionId", options.rootSessionId);
    const resp = await this.request<{ items: UsageSummary[] }>(`/api/usage/summary?${params}`);
    return resp?.items ?? [];
  }

  // ===== Settings =====

  getSettings(): Promise<Settings> {
    return this.request("/api/settings");
  }

  updateSettings(data: Partial<Settings>): Promise<void> {
    return this.request("/api/settings", {
      method: "PUT",
      body: JSON.stringify(data),
    }).then(() => {});
  }

  getMemory(): Promise<MemorySnapshot> {
    return this.request("/api/memory");
  }

  clearMemory(target: MemoryTarget | "all"): Promise<void> {
    return this.request(`/api/memory/${target}`, { method: "DELETE" }).then(() => {});
  }

  getPrivacy(): Promise<PrivacySnapshot> { return this.request("/api/privacy"); }
  updatePrivacy(config: PrivacyConfig): Promise<void> { return this.request("/api/privacy", { method: "PUT", body: JSON.stringify(config) }); }
  previewPrivacy(text: string): Promise<PrivacyPreview> { return this.request("/api/privacy/preview", { method: "POST", body: JSON.stringify({ text }) }); }
  clearPrivacyRecords(): Promise<void> { return this.request("/api/privacy/records", { method: "DELETE" }); }
  installPrivacyModel(): Promise<unknown> { return this.request("/api/privacy/model/install", { method: "POST" }); }
  cancelPrivacyModel(): Promise<unknown> { return this.request("/api/privacy/model/cancel", { method: "POST" }); }
  removePrivacyModel(): Promise<void> { return this.request("/api/privacy/model", { method: "DELETE" }); }
  getComputerStatus(refresh = false): Promise<ComputerStatus> {
    return this.request(refresh ? "/api/computer-use/status?refresh=true" : "/api/computer-use/status");
  }
  installComputerDriver(): Promise<ComputerInstallState> {
    return this.request("/api/computer-use/install", { method: "POST" });
  }
  updateComputerDriver(): Promise<ComputerInstallState> {
    return this.request("/api/computer-use/update", { method: "POST" });
  }
  doctorComputerUse(): Promise<ComputerDoctorReport> {
    return this.request("/api/computer-use/doctor", { method: "POST" });
  }
  destroySessionPrivacyMappings(sessionId: string): Promise<void> {
    return this.request(`/api/sessions/${encodeURIComponent(sessionId)}/privacy-mappings`, { method: "DELETE" }).then(() => {});
  }

  // ===== Updates =====

  getUpdateCheck(force = false): Promise<UpdateCheckResult> {
    const params = force ? "?force=1" : "";
    return this.request(`/api/update/check${params}`);
  }

  getUpdateJob(): Promise<UpdateJobStatus> {
    return this.request("/api/update/job");
  }

  applyUpdate(targetVersion?: string): Promise<UpdateJobStatus> {
    return this.request("/api/update/apply", {
      method: "POST",
      body: JSON.stringify({ targetVersion: targetVersion || "" }),
    });
  }

  // ===== LLM Configs =====

  listLLMConfigs(): Promise<LLMConfig[]> {
    return this.request("/api/llm-configs");
  }

  createLLMConfig(data: {
    name: string;
    providerId: string;
    model: string;
    contextSize?: number;
    contextSizeSource?: "auto" | "detected" | "fallback" | "manual";
  }): Promise<LLMConfig> {
    return this.request("/api/llm-configs", {
      method: "POST",
      body: JSON.stringify(data),
    });
  }

  updateLLMConfig(id: string, data: {
    name: string;
    providerId: string;
    model: string;
    contextSize?: number;
    contextSizeSource?: "auto" | "detected" | "fallback" | "manual";
  }): Promise<void> {
    return this.request(`/api/llm-configs/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(data),
    }).then(() => {});
  }

  deleteLLMConfig(id: string): Promise<void> {
    return this.request(`/api/llm-configs/${encodeURIComponent(id)}`, { method: "DELETE" }).then(() => {});
  }

  listLLMProviderPresets(): Promise<ProviderPresetCatalog> {
    return this.request("/api/llm-providers/presets");
  }

  listLLMProviders(): Promise<LLMProvider[]> {
    return this.request("/api/llm-providers");
  }

  createLLMProvider(data: LLMProviderInput): Promise<LLMProvider> {
    return this.request("/api/llm-providers", { method: "POST", body: JSON.stringify(data) });
  }

  updateLLMProvider(id: string, data: LLMProviderInput): Promise<void> {
    return this.request(`/api/llm-providers/${encodeURIComponent(id)}`, { method: "PUT", body: JSON.stringify(data) }).then(() => {});
  }

  deleteLLMProvider(id: string): Promise<void> {
    return this.request(`/api/llm-providers/${encodeURIComponent(id)}`, { method: "DELETE" }).then(() => {});
  }

  discoverLLMModels(id: string): Promise<DiscoveredModel[]> {
    return this.request(`/api/llm-providers/${encodeURIComponent(id)}/discover`, { method: "POST" });
  }

  // ===== MCP Configs =====

  listMCPConfigs(): Promise<MCPConfig[]> {
    return this.request("/api/mcp-configs");
  }

  createMCPConfig(data: { name: string; config: string; isEnabled: boolean }): Promise<MCPConfig> {
    return this.request("/api/mcp-configs", {
      method: "POST",
      body: JSON.stringify(data),
    });
  }

  updateMCPConfig(id: string, data: { name: string; config: string; isEnabled: boolean }): Promise<void> {
    return this.request(`/api/mcp-configs/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(data),
    }).then(() => {});
  }

  deleteMCPConfig(id: string): Promise<void> {
    return this.request(`/api/mcp-configs/${encodeURIComponent(id)}`, { method: "DELETE" }).then(() => {});
  }

  getMCPConfigTools(id: string): Promise<MCPToolListResponse> {
    return this.request(`/api/mcp-configs/${encodeURIComponent(id)}/tools`);
  }

  // ===== Skills =====

  listSkills(): Promise<Skill[]> {
    return this.request("/api/skills");
  }

  setSkillEnabled(id: string, enabled: boolean): Promise<void> {
    return this.request(`/api/skills/${encodeURIComponent(id)}/enabled`, {
      method: "PATCH",
      body: JSON.stringify({ enabled }),
    }).then(() => {});
  }

  deleteSkill(id: string): Promise<void> {
    return this.request(`/api/skills/${id}`, { method: "DELETE" }).then(() => {});
  }
}
