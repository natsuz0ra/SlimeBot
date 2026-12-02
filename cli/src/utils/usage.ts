import type { UsageSummary, UsageTimeRange } from "../types.js";

export function resolveUsageTimeRange(range: UsageTimeRange, now = new Date()): { since?: string; until?: string } {
  if (range === "all") return {};
  const start = new Date(now);
  start.setHours(0, 0, 0, 0);
  if (range === "7d") start.setDate(start.getDate() - 6);
  else if (range === "30d") start.setDate(start.getDate() - 29);
  return { since: start.toISOString() };
}

export function formatCompactNumber(value: number): string {
  const n = Math.max(0, Math.round(value || 0));
  if (n < 1_000) return String(n);
  if (n < 1_000_000) return `${(n / 1_000).toFixed(1)}k`;
  return `${(n / 1_000_000).toFixed(2)}m`;
}

export function summarizeUsageRows(rows: UsageSummary[]): {
  requests: number;
  input: number;
  output: number;
  cacheRead: number;
  totalInput: number;
} {
  return rows.reduce(
    (acc, row) => ({
      requests: acc.requests + (row.requestCount || 0),
      input: acc.input + (row.totalInputTokens ?? row.inputTokens),
      totalInput: acc.totalInput + (row.totalInputTokens ?? 0),
      output: acc.output + (row.outputTokens || 0),
      cacheRead: acc.cacheRead + (row.cacheReadInputTokens || 0),
    }),
    { requests: 0, input: 0, output: 0, cacheRead: 0, totalInput: 0 },
  );
}

export function formatUsageRowLabel(groupBy: "session" | "model" | "project", row: UsageSummary): string {
  if (groupBy === "session") {
    const name = row.sessionName?.trim();
    if (name) return row.sessionExists === false ? `${name} (deleted)` : name;
    return row.rootSessionId || row.groupKey || "(unknown session)";
  }
  if (groupBy === "model") {
    return row.model?.trim() || row.groupKey || "(unknown model)";
  }
  return row.workingDirectory?.trim() || row.groupKey || "(no workspace)";
}
