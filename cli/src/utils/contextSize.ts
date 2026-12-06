export const CONTEXT_SIZE_MIN = 8_000;
export const CONTEXT_SIZE_MAX = 1_000_000;
export const CONTEXT_SIZE_DEFAULT = 1_000_000;

export function clampContextSize(value: number | string | null | undefined): number {
  const numeric = typeof value === "string" ? Number(value.replace(/,/g, "").trim()) : Number(value);
  if (!Number.isFinite(numeric) || numeric <= 0) return CONTEXT_SIZE_DEFAULT;
  return Math.min(CONTEXT_SIZE_MAX, Math.max(CONTEXT_SIZE_MIN, Math.round(numeric)));
}

export function formatContextSize(value: number): string {
  const size = Number.isFinite(value) && value > 0 ? Math.round(value) : CONTEXT_SIZE_DEFAULT;
  if (size % 1_000_000 === 0) return `${size / 1_000_000}M`;
  if (size % 1_000 === 0) return `${size / 1_000}K`;
  return size.toLocaleString("en-US");
}

export function formatContextTokenCount(tokens: number): string {
  const count = Math.max(0, Math.round(tokens));
  if (count < 1_000) return `${count} tokens`;
  if (count < 1_000_000) return `${(count / 1_000).toFixed(1)}k tokens`;
  return `${(count / 1_000_000).toFixed(1)}m tokens`;
}

export function formatContextUsageStatus(
  usage: {
    usedTokens: number;
    totalTokens: number;
    usedPercent: number;
    isCompacted?: boolean;
    state?: "compacting" | "ready" | "cooldown";
    source?: "estimated" | "provider-reported";
  } | null | undefined,
  width: number,
  meter = false,
): string {
  if (!usage) return "";
  const percent = Math.max(0, Math.min(100, Math.round(usage.usedPercent)));
  const filled = Math.round(percent * 8 / 100);
  const bar = meter && width >= 20 ? "[" + "█".repeat(filled) + "░".repeat(8 - filled) + "] " : "";
  const base = "CTX " + bar + percent + "%";
  if (width < 24) return base;
  const stateLabel = usage.state === "compacting" ? " · organizing" : usage.state === "cooldown" ? " · cooldown" : "";
  const status = `${base}${stateLabel}`;
  const full = `${status} · ${formatContextTokenCount(usage.usedTokens)}/${formatContextTokenCount(usage.totalTokens)}${usage.isCompacted ? " · compacted" : ""}${usage.source === "estimated" ? " · est." : ""}`;
  if (width < status.length) return base;
  if (width < full.length + 4) return status;
  return full;
}

export function adjustContextSize(value: number, delta: number): number {
  return clampContextSize(value + delta);
}

export function renderContextSizeBar(value: number, width: number): string {
  const clamped = clampContextSize(value);
  const columns = Math.max(8, width);
  const ratio = (clamped - CONTEXT_SIZE_MIN) / (CONTEXT_SIZE_MAX - CONTEXT_SIZE_MIN);
  const filled = Math.max(0, Math.min(columns, Math.round(ratio * columns)));
  return `${"=".repeat(filled)}${"-".repeat(columns - filled)}`;
}
