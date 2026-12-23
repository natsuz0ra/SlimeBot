import { extractToolReason, toolReasonKeys } from "../../../shared/chat-protocol/toolReason.js";
import type { TurnMetrics } from "../../../shared/chat-protocol/events.js";
import { turnMetricLabels } from "../../../shared/chat-protocol/turnMetrics.js";
import { stringWidth } from "./stringWidth.js";
import { cliShortcuts } from "./shortcuts.js";
import wrapAnsi from "wrap-ansi";
import { fileToolSummaryFromParams, isFileToolName } from "./fileToolDisplay.js";
import type { TimelineEntry, ToolCallStatus } from "../types.js";

export { extractToolReason };

const BUILTIN_TOOL_NAMES = new Set([
  "ask_questions",
  "request_secret",
  "exec",
  "file_edit",
  "file_read",
  "file_write",
  "http_request",
  "html_render",
  "process",
  "run_subagent",
  "glob",
  "grep",
  "search_file",
  "search_files",
  "session_search",
  "skills",
  "todo",
  "web_extract",
  "web_search",
]);

/** Formats tool invocation text shown in timeline rows. */
export function formatToolInvocation(toolName: string, command: string): string {
  const name = toolName.trim() || "tool";
  const cmd = command.trim() || "run";
  if (BUILTIN_TOOL_NAMES.has(name.toLowerCase())) {
    return `${name}.${cmd}()`;
  }
  return `${name} | ${cmd}()`;
}

function normalizedParam(params: Record<string, unknown> | undefined, key: string): string {
  return String(params?.[key] ?? "").trim();
}

function firstNonEmptyParam(params?: Record<string, unknown>): { key: string; value: string } | null {
  if (!params) return null;
  for (const key of Object.keys(params).sort()) {
    const value = normalizedParam(params, key);
    if (value !== "") return { key, value };
  }
  return null;
}

export function getToolSummaryParamKeys(
  toolName: string,
  command: string,
  params?: Record<string, unknown>,
): string[] {
  const tool = toolName.trim().toLowerCase();
  const cmd = command.trim().toLowerCase();
  if (tool === "") return [];
  if (tool === "html_render") return ["title", "html"];
  if (tool === "request_secret") return ["label"];
  const reasonKeys = toolReasonKeys(params);
  if (reasonKeys.length) return reasonKeys;

  if (isFileToolName(tool)) {
    const keys: string[] = [];
    if (normalizedParam(params, "file_path") !== "") keys.push("file_path");
    if (normalizedParam(params, "requests") !== "") keys.push("requests");
    if (normalizedParam(params, "edits") !== "") keys.push("edits");
    if (normalizedParam(params, "writes") !== "") keys.push("writes");
    return keys;
  }

  if (tool === "ask_questions") {
    return [];
  }

  if (tool === "web_search" && normalizedParam(params, "query") !== "") {
    return ["query"];
  }
  if (tool === "grep") {
    const keys: string[] = [];
    if (normalizedParam(params, "pattern") !== "") keys.push("pattern");
    if (normalizedParam(params, "path") !== "") keys.push("path");
    if (normalizedParam(params, "glob") !== "") keys.push("glob");
    if (keys.length > 0) return keys;
  }
  if (tool === "glob") {
    const keys: string[] = [];
    if (normalizedParam(params, "pattern") !== "") keys.push("pattern");
    if (normalizedParam(params, "path") !== "") keys.push("path");
    if (keys.length > 0) return keys;
  }
  if (tool === "run_subagent") {
    const keys: string[] = [];
    if (normalizedParam(params, "title") !== "") keys.push("title");
    if (normalizedParam(params, "task") !== "") keys.push("task");
    if (keys.length > 0) return keys;
  }
  if (tool === "http_request" && cmd === "request") {
    const keys: string[] = [];
    if (normalizedParam(params, "method") !== "") keys.push("method");
    if (normalizedParam(params, "url") !== "") keys.push("url");
    if (keys.length > 0) return keys;
  }

  const fallback = firstNonEmptyParam(params);
  return fallback ? [fallback.key] : [];
}

export function formatToolCallSummary(
  toolName: string,
  command: string,
  params?: Record<string, unknown>,
): string {
  const tool = toolName.trim().toLowerCase();
  const cmd = command.trim().toLowerCase();

  if (tool === "html_render") return normalizedParam(params, "title");
  if (tool === "request_secret") return normalizedParam(params, "label");
  const reason = extractToolReason(params);
  if (reason) return reason;

  if (isFileToolName(tool)) {
    return fileToolSummaryFromParams(tool, params);
  }

  if (tool === "ask_questions") {
    return "";
  }

  if (tool === "exec" && cmd === "run") {
    const commandText = getToolCommandParam(params);
    if (!commandText) return "";
    return truncateText(commandText, 96);
  }
  if (tool === "web_search") {
    const query = normalizedParam(params, "query");
    return query ? `query: ${query}` : "";
  }
  if (tool === "session_search") {
    return normalizedParam(params, "query") || normalizedParam(params, "session_id");
  }
  if (tool === "grep") {
    const pattern = normalizedParam(params, "pattern");
    if (!pattern) return "";
    const path = normalizedParam(params, "path");
    const glob = normalizedParam(params, "glob");
    let summary = pattern;
    if (path) summary += ` in ${path}`;
    if (glob) summary += ` (${glob})`;
    return summary;
  }
  if (tool === "glob") {
    const pattern = normalizedParam(params, "pattern");
    if (!pattern) return "";
    const path = normalizedParam(params, "path");
    return path ? `${pattern} in ${path}` : pattern;
  }
  if (tool === "run_subagent") {
    const title = normalizedParam(params, "title");
    if (title) return title;
    const task = normalizedParam(params, "task");
    return task ? `task: ${task}` : "";
  }
  if (tool === "http_request" && cmd === "request") {
    const method = normalizedParam(params, "method").toUpperCase();
    const url = normalizedParam(params, "url");
    return [method, url].filter(Boolean).join(" ");
  }

  const fallback = firstNonEmptyParam(params);
  return fallback ? `${fallback.key}: ${fallback.value}` : "";
}

export function filterToolParamsForDetail(
  toolName: string,
  command: string,
  params?: Record<string, unknown>,
): Record<string, unknown> {
  if (!params || toolName === "request_secret") return {};
  const hidden = new Set(getToolSummaryParamKeys(toolName, command, params));
  const result: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(params)) {
    if (!hidden.has(key)) result[key] = value;
  }
  return result;
}

type JSONValue = null | boolean | number | string | JSONValue[] | { [k: string]: JSONValue };

export interface ExecOutputPayload {
  stdout: string;
  stderr: string;
  exit_code: number;
  timed_out: boolean;
  truncated: boolean;
  shell: string;
  working_directory: string;
  duration_ms: number;
  sandbox_permissions?: string;
  sandbox_mode?: string;
}

export interface ExecCompactSummary {
  summary: string;
  isFailure: boolean;
  preview: string[];
}

export interface WebExtractOutput {
  url: string;
  title: string;
  content: string;
}

export type LightweightToolKind = "search" | "web" | "file_read" | "terminal";

export interface LightweightToolDisplay {
  entry: TimelineEntry;
  kind: LightweightToolKind;
  target: string;
  status: ToolCallStatus;
  count: number;
}

function isJSONObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function tryParseJSON(raw: string): unknown | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  try {
    return JSON.parse(trimmed);
  } catch {
    return null;
  }
}

function parseArrayParam(value: unknown): unknown[] {
  if (Array.isArray(value)) return value;
  if (typeof value !== "string") return [];
  const parsed = tryParseJSON(value);
  return Array.isArray(parsed) ? parsed : [];
}

function compactURL(raw: string): string {
  try {
    const parsed = new URL(raw);
    return `${parsed.host}${parsed.pathname}`.replace(/\/$/, "") || parsed.host;
  } catch {
    return raw;
  }
}

function baseName(path: string): string {
  const normalized = path.replace(/\\/g, "/").replace(/\/$/, "");
  return normalized.split("/").pop() || path;
}

export function sanitizeLightweightError(toolName: string, error: string): string {
  const trimmed = error.trim();
  if (!trimmed) return "";

  const name = toolName.trim().toLowerCase();
  if (name !== "web_extract" && name !== "http_request") return trimmed;

  const parsed = tryParseJSON(trimmed);
  if (isJSONObject(parsed)) {
    const message = String(parsed.error ?? parsed.message ?? parsed.statusText ?? "").trim();
    const status = String(parsed.status ?? parsed.status_code ?? "").trim();
    return [status, message].filter(Boolean).join(" ").trim() || "request failed";
  }

  const lines = trimmed.split(/\r?\n/);
  const bodyStart = lines.findIndex((line) => /^\s*(body|content|response body)\s*:/i.test(line));
  const visibleLines = bodyStart >= 0 ? lines.slice(0, bodyStart) : lines.slice(0, 1);
  const visible = visibleLines.join("\n").trim();
  if (visible) return visible;
  return "request failed";
}

export function isLightweightToolName(toolName?: string): boolean {
  const name = (toolName || "").trim().toLowerCase();
  return name === "exec" || name === "terminal" || name === "http_request" ||
    name === "web_extract" ||
    name === "web_search" ||
    name === "session_search" ||
    name === "file_read" || name === "read" || name === "search" || name === "fetch" ||
    name === "grep" ||
    name === "glob" ||
    name === "search_files" ||
    name === "search_file";
}

function lightweightToolKind(toolName: string): LightweightToolKind {
  const name = toolName.trim().toLowerCase();
  if (name === "exec" || name === "terminal") return "terminal";
  if (name === "file_read" || name === "read") return "file_read";
  if (name === "web_extract" || name === "http_request" || name === "fetch") return "web";
  return "search";
}

function fileReadTargetAndCount(params: Record<string, unknown> | undefined): { target: string; count: number } {
  const requests = parseArrayParam(params?.requests);
  if (requests.length > 0) {
    const paths = requests
      .map((item) => isJSONObject(item) ? String(item.file_path ?? "").trim() : "")
      .filter(Boolean);
    return {
      target: paths.length === 1 ? paths[0]! : `${requests.length} files`,
      count: requests.length,
    };
  }
  const filePath = normalizedParam(params, "file_path");
  return { target: filePath || "file", count: 1 };
}

export function getToolCommandParam(params: Record<string, unknown> | undefined): string {
  const input = params?.input;
  const args = isJSONObject(input) ? input : typeof input === "string" ? tryParseJSON(input) : undefined;
  for (const value of [params?.command, params?.cmd, isJSONObject(args) ? args.command : undefined, isJSONObject(args) ? args.cmd : undefined]) {
    if (typeof value === "string" && value.trim()) return value.trim();
  }
  return "";
}

export function buildLightweightToolDisplay(entry: TimelineEntry): LightweightToolDisplay | null {
  const toolName = (entry.toolName || "").trim().toLowerCase();
  if (!isLightweightToolName(toolName)) return null;
  const outer = entry.params || {};
  const params = isJSONObject(outer.input) ? { ...outer.input, ...outer } : outer;
  const kind = lightweightToolKind(toolName);
  const title = normalizedParam(params, "title");
  let target = "";
  let count = 1;

  if (kind === "terminal") {
    target = extractToolReason(params) || getToolCommandParam(outer) || title;
  } else if (toolName === "web_search" || toolName === "search") {
    target = normalizedParam(params, "query") || normalizedParam(params, "pattern") || title || "web";
  } else if (toolName === "session_search") {
    target = formatToolCallSummary(toolName, "search", params) || "recent chats";
  } else if (toolName === "grep") {
    target = normalizedParam(params, "pattern") || "content";
    const path = normalizedParam(params, "path");
    const glob = normalizedParam(params, "glob");
    if (path) target += ` in ${path}`;
    if (glob) target += ` (${glob})`;
  } else if (toolName === "glob") {
    target = normalizedParam(params, "pattern") || "files";
    const path = normalizedParam(params, "path");
    if (path) target += ` in ${path}`;
  } else if (toolName === "search_files" || toolName === "search_file") {
    target = normalizedParam(params, "query") || normalizedParam(params, "pattern") || "files";
    const path = normalizedParam(params, "path");
    const pattern = normalizedParam(params, "pattern");
    if (path) target += ` in ${path}`;
    if (pattern && !target.includes(pattern)) target += ` (${pattern})`;
  } else if (toolName === "web_extract" || toolName === "fetch") {
    target = compactURL(normalizedParam(params, "url")) || title || "web page";
  } else if (toolName === "http_request") {
    const method = normalizedParam(params, "method").toUpperCase();
    const url = compactURL(normalizedParam(params, "url"));
    target = [method, url].filter(Boolean).join(" ") || "URL";
  } else {
    const read = fileReadTargetAndCount({ ...params, file_path: params.file_path || params.path || title });
    target = read.count === 1 ? baseName(read.target) : read.target;
    count = read.count;
  }

  return {
    entry,
    kind,
    target,
    status: entry.status || "completed",
    count,
  };
}

export function buildLightweightToolGroupSummary(items: LightweightToolDisplay[]): string {
  const count = items.reduce((total, item) => total + item.count, 0);
  switch (items[0]?.kind) {
    case "terminal": return `Ran ${count} ${count === 1 ? "command" : "commands"}`;
    case "search": return `Searched ${count} ${count === 1 ? "time" : "times"}`;
    case "web": return `Fetched ${count} ${count === 1 ? "page" : "pages"}`;
    case "file_read": return `Read ${count} ${count === 1 ? "file" : "files"}`;
    default: return "";
  }
}

function decodeCommonEscapes(raw: string): string {
  if (!raw.includes("\\")) return raw;
  return raw
    .replace(/\\r\\n/g, "\n")
    .replace(/\\n/g, "\n")
    .replace(/\\r/g, "\n")
    .replace(/\\t/g, "\t")
    .replace(/\\\\"/g, '"')
    .replace(/\\\\/g, "\\");
}

export function parseToolResult(raw: string, legacyExec = false) {
  const parsed = tryParseJSON(raw);
  const newline = raw.indexOf("\n");
  // ACP appends the display content after the JSON tool result.
  const first = parsed === null && newline > 0 && raw.trimStart().startsWith("{") ? tryParseJSON(raw.slice(0, newline)) : null;
  const data = isJSONObject(parsed) ? parsed : isJSONObject(first) ? first : {};
  const text = (value: unknown) => typeof value === "string" ? value : "";
  const stream = (value: unknown) => legacyExec ? decodeCommonEscapes(text(value)) : text(value);
  const number = (value: unknown) => typeof value === "number" && Number.isFinite(value) ? value : undefined;
  const stdout = stream(data.stdout);
  const stderr = stream(data.stderr);
  const output = stream(data.output);
  const exitCode = number(data.exit_code);
  const durationMs = number(data.duration_ms);
  const timedOut = data.timed_out === true || data.timeout === true;
  const completed = typeof data.completed === "boolean" ? data.completed : undefined;
  const terminal = [data.output, data.stdout, data.stderr].some(value => typeof value === "string") ||
    exitCode !== undefined || completed !== undefined ||
    typeof data.timed_out === "boolean" || typeof data.timeout === "boolean";
  const extra = terminal && isJSONObject(first) ? raw.slice(newline + 1).trimEnd() : "";
  return {
    terminal, stdout, stderr, output, extra, exitCode, durationMs, timedOut, completed,
    truncated: data.truncated === true,
    shell: text(data.shell), directory: text(data.working_directory),
    sandbox: text(data.sandbox_mode), permissions: text(data.sandbox_permissions),
    error: text(data.error), message: text(data.message),
    matches: number(data.match_count ?? data.matches_count ?? data.total_matches) ?? (Array.isArray(data.matches) ? data.matches.length : undefined),
    files: number(data.file_count ?? data.files_changed) ?? (Array.isArray(data.files) ? data.files.length : undefined),
    raw: typeof parsed === "string" ? parsed : raw,
    structured: isJSONObject(parsed) || Array.isArray(parsed),
  };
}

/** Formats one tool text value, attempting JSON pretty-print and common escape decoding. */
export function formatToolTextValue(raw: unknown): string {
  const text = typeof raw === "string" ? raw : JSON.stringify(raw ?? "");
  const parsed = tryParseJSON(text);
  if (parsed !== null) {
    if (typeof parsed === "string") {
      return decodeCommonEscapes(parsed);
    }
    try {
      return JSON.stringify(parsed as JSONValue, null, 2);
    } catch {
      return text;
    }
  }
  const decoded = decodeCommonEscapes(text);
  // Filter consecutive empty lines in display only
  return decoded.replace(/\n{2,}/g, "\n").trim();
}

/** Formats params into readable key/value lines. */
export function formatToolParamEntries(params?: Record<string, unknown>): string[] {
  if (!params || Object.keys(params).length === 0) return [];
  const keys = Object.keys(params).sort();
  const lines: string[] = [];
  for (const key of keys) {
    const value = formatToolTextValue(params[key] ?? "");
    const segments = value.split(/\r?\n/);
    if (segments.length <= 1) {
      lines.push(`${key}: ${segments[0]}`);
      continue;
    }
    lines.push(`${key}:`);
    for (const seg of segments) {
      lines.push(`  ${seg}`);
    }
  }
  return lines;
}

export function parseExecOutputPayload(raw: string): ExecOutputPayload | null {
  const parsed = tryParseJSON(raw);
  if (!isJSONObject(parsed)) return null;

  const stdout = parsed.stdout;
  const stderr = parsed.stderr;
  const exitCode = parsed.exit_code;
  const timedOut = parsed.timed_out;
  const truncated = parsed.truncated;
  const shell = parsed.shell;
  const workingDirectory = parsed.working_directory;
  const durationMs = parsed.duration_ms;
  const sandboxPermissions = parsed.sandbox_permissions;
  const sandboxMode = parsed.sandbox_mode;

  if (
    typeof stdout !== "string" ||
    typeof stderr !== "string" ||
    typeof exitCode !== "number" ||
    typeof timedOut !== "boolean" ||
    typeof truncated !== "boolean" ||
    typeof shell !== "string" ||
    typeof workingDirectory !== "string" ||
    typeof durationMs !== "number" ||
    (sandboxPermissions !== undefined && typeof sandboxPermissions !== "string") ||
    (sandboxMode !== undefined && typeof sandboxMode !== "string")
  ) {
    return null;
  }

  return {
    stdout,
    stderr,
    exit_code: exitCode,
    timed_out: timedOut,
    truncated,
    shell,
    working_directory: workingDirectory,
    duration_ms: durationMs,
    sandbox_permissions: sandboxPermissions,
    sandbox_mode: sandboxMode,
  };
}

function countNonEmptyLines(text: string): number {
  const normalized = formatToolTextValue(text).trim();
  if (!normalized) return 0;
  return normalized.split(/\r?\n/).filter((line) => line.trim() !== "").length;
}

function firstNonEmptyLines(text: string, limit: number): string[] {
  if (limit <= 0) return [];
  const normalized = formatToolTextValue(text).trim();
  if (!normalized) return [];
  return normalized
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line !== "")
    .slice(0, limit);
}

export function summarizeExecOutput(raw: string): ExecCompactSummary | null {
  const payload = parseExecOutputPayload(raw);
  if (!payload) return null;

  const stdoutLines = countNonEmptyLines(payload.stdout);
  const stderrLines = countNonEmptyLines(payload.stderr);
  const isFailure = payload.exit_code !== 0 || stderrLines > 0;
  const statusToken = isFailure ? "✕ fail" : "✓ ok";
  const sandboxPart = payload.sandbox_mode ? ` | sandbox: ${payload.sandbox_mode}` : "";
  const summary =
    `${statusToken} | exit_code: ${payload.exit_code} | duration_ms: ${payload.duration_ms} | ` +
    `truncated: ${payload.truncated}${sandboxPart} | stdout_lines: ${stdoutLines} | stderr_lines: ${stderrLines}`;

  const source = stderrLines > 0 ? payload.stderr : payload.stdout;
  const rawPreview = firstNonEmptyLines(source, 2);
  const preview = rawPreview.map((line, index) => {
    const truncated = truncateText(line, 140);
    return index === 0 ? `preview: ${truncated}` : `         ${truncated}`;
  });

  return { summary, isFailure, preview };
}

export function formatTurnDuration(durationMs: number): string {
  const totalSeconds = Math.max(0, Math.floor(durationMs / 1000));
  if (totalSeconds < 60) {
    return `${totalSeconds}s`;
  }
  const totalMinutes = Math.floor(totalSeconds / 60);
  const seconds = totalSeconds % 60;
  if (totalMinutes < 60) {
    return `${totalMinutes}m ${seconds}s`;
  }
  const hours = Math.floor(totalMinutes / 60);
  const minutes = totalMinutes % 60;
  return `${hours}h ${String(minutes).padStart(2, "0")}m`;
}

export function formatCompactTokenCount(tokens: number): string {
  const count = Math.max(0, Math.round(tokens));
  if (count < 1_000) {
    return `${count} tokens`;
  }
  if (count < 1_000_000) {
    return `${(count / 1_000).toFixed(1)}k tokens`;
  }
  return `${(count / 1_000_000).toFixed(1)}m tokens`;
}

export function estimateTokens(text: string): number {
  const normalized = (text ?? "").trim();
  if (!normalized) return 0;
  const cjkChars = normalized.match(/[\u3400-\u9fff\uf900-\ufaff]/g)?.length ?? 0;
  const wordLike = normalized.match(/[A-Za-z0-9_]+|[^\sA-Za-z0-9_\u3400-\u9fff\uf900-\ufaff]/g)?.length ?? 0;
  const charEstimate = Math.ceil(normalized.length / 4);
  return Math.max(1, Math.ceil(Math.max(charEstimate, cjkChars + wordLike)));
}

export function formatWaitingStatsSuffix(stats: {
  elapsedMs: number;
  tokenEstimate: number;
  thoughtDurationMs?: number;
  thinkingActive?: boolean;
  metrics?: TurnMetrics;
  maxWidth?: number;
}): string {
  const parts = [
    stats.metrics?.ttftMs !== undefined && stats.elapsedMs < 60_000
      ? `${(Math.max(0, stats.elapsedMs) / 1000).toFixed(1)}s` : formatTurnDuration(stats.elapsedMs),
    ...turnMetricLabels(stats.metrics),
    `↑ ${formatCompactTokenCount(stats.tokenEstimate)}`,
  ];
  if (stats.thinkingActive) {
    parts.push("thinking");
  } else if (stats.thoughtDurationMs !== undefined) {
    parts.push(`thought for ${formatTurnDuration(stats.thoughtDurationMs)}`);
  }
  while (parts.length && stringWidth(`(${parts.join(" · ")})`) > (stats.maxWidth ?? Infinity)) parts.pop();
  return parts.length ? `(${parts.join(" · ")})` : "";
}

/** Formats tool output for display. Exec output gets a structured layout when possible. */
export function formatToolExecutionOutput(toolName: string, command: string, raw: string): string {
  const normalizedTool = toolName.trim().toLowerCase();
  const normalizedCommand = command.trim().toLowerCase();
  if (normalizedTool === "exec" && normalizedCommand === "run") {
    const payload = parseExecOutputPayload(raw);
    if (payload) {
      const lines: string[] = [
        `exit_code: ${payload.exit_code} | timed_out: ${payload.timed_out} | truncated: ${payload.truncated} | duration_ms: ${payload.duration_ms} | shell: ${payload.shell}`,
      ];
      if (payload.sandbox_mode || payload.sandbox_permissions) {
        lines.push(`sandbox: ${payload.sandbox_mode || "unknown"} | permissions: ${payload.sandbox_permissions || "default"}`);
      }

      if (payload.stdout.trim()) {
        lines.push("stdout:");
        lines.push(formatToolTextValue(payload.stdout));
      }
      if (payload.stderr.trim()) {
        lines.push("stderr:");
        lines.push(formatToolTextValue(payload.stderr));
      }
      if (!payload.stdout.trim() && !payload.stderr.trim()) {
        lines.push("(No output)");
      }
      return lines.join("\n");
    }
  }
  return formatToolTextValue(raw);
}

/** Formats compact tool output for collapsed timeline display. */
export function formatToolExecutionCompactOutput(toolName: string, command: string, raw: string): string {
  const normalizedTool = toolName.trim().toLowerCase();
  const normalizedCommand = command.trim().toLowerCase();
  if (normalizedTool === "exec" && normalizedCommand === "run") {
    const compact = summarizeExecOutput(raw);
    if (compact) {
      const lines = [compact.summary];
      if (compact.isFailure && compact.preview.length > 0) {
        lines.push(...compact.preview);
      }
      lines.push(`(${cliShortcuts.tools} to expand)`);
      return lines.join("\n");
    }

    // Fallback for non-JSON exec failures: keep collapsed output short
    // but always preserve the expand hint for full details.
    const fallback = formatToolTextValue(raw);
    const firstLine = truncateText(fallback, 140);
    return `${firstLine}\n(${cliShortcuts.tools} to expand)`;
  }

  return formatToolExecutionOutput(toolName, command, raw);
}

export function parseWebExtractOutput(raw: string): WebExtractOutput | null {
  const normalized = formatToolTextValue(raw);
  const lines = normalized.replace(/\r\n/g, "\n").split("\n");
  const urlLine = lines.find((line) => line.startsWith("URL:"));
  const contentIndex = lines.findIndex((line) => line.startsWith("Content:"));
  if (!urlLine || contentIndex < 0) return null;

  const url = urlLine.slice("URL:".length).trim();
  if (!url) return null;

  const titleLine = lines.slice(0, contentIndex).find((line) => line.startsWith("Title:"));
  const title = titleLine ? titleLine.slice("Title:".length).trim() : "";
  const contentLine = lines[contentIndex] || "";
  const inlineContent = contentLine.slice("Content:".length).trim();
  const contentTail = lines.slice(contentIndex + 1).join("\n").trim();
  const content = [inlineContent, contentTail].filter(Boolean).join("\n").trim();
  return { url, title, content };
}

export function formatWebExtractCompactOutput(raw: string, maxContentLength = 220): string {
  const parsed = parseWebExtractOutput(raw);
  if (!parsed) {
    const fallback = truncateText(formatToolTextValue(raw), maxContentLength);
    return `${fallback}\n(${cliShortcuts.tools} to expand)`;
  }

  const lines = [`URL: ${parsed.url}`];
  if (parsed.title) {
    lines.push(`Title: ${parsed.title}`);
  }
  lines.push(`Content: ${truncateText(parsed.content, maxContentLength)}`);
  lines.push(`(${cliShortcuts.tools} to expand)`);
  return lines.join("\n");
}

/** Truncates multi-line text into a single-line preview. */
export function truncateText(text: string, maxLen: number): string {
  const singleLine = text.replace(/\r?\n/g, " ").replace(/\s+/g, " ").trim();
  if (!singleLine) return "(No output)";
  if (singleLine.length <= maxLen) return singleLine;
  const suffix = "...[truncated]";
  return singleLine.slice(0, maxLen - suffix.length) + suffix;
}

/** Default number of preview lines shown when tool output is collapsed. */
export const TOOL_OUTPUT_PREVIEW_LINES = 3;

/**
 * Formats tool output lines with collapsible support.
 * Returns the lines to display and the total line count.
 * - Short output (<= maxPreviewLines): all lines, no hint.
 * - Collapsed: first maxPreviewLines lines + expand hint.
 * - Expanded: all lines + collapse hint.
 */
export function formatCollapsedLines(
  text: string,
  maxPreviewLines: number,
  expanded: boolean,
): { lines: string[]; totalLines: number } {
  const normalized = (text ?? "").replace(/\r\n/g, "\n").trim();
  if (!normalized) {
    return { lines: ["(No output)"], totalLines: 1 };
  }

  const rawLines = normalized.split("\n");
  const totalLines = rawLines.length;

  if (totalLines <= maxPreviewLines) {
    return { lines: rawLines, totalLines };
  }

  if (expanded) {
    return {
      lines: [...rawLines, `... (${cliShortcuts.tools} to collapse)`],
      totalLines,
    };
  }

  const preview = rawLines.slice(0, maxPreviewLines);
  const remaining = totalLines - maxPreviewLines;
  preview.push(`... +${remaining} more lines (${cliShortcuts.tools} to expand)`);
  return { lines: preview, totalLines };
}

/** Pre-wraps text for terminal width, preserving ANSI and CJK width. */
export function wrapText(text: string, maxWidth: number): string {
  const normalized = (text ?? "").replace(/\r\n/g, "\n");
  const width = Math.max(1, Math.floor(maxWidth));
  return wrapAnsi(normalized, width, {
    hard: true,
    trim: false,
  });
}

/** Format ISO timestamp into local readable date-time string. */
export function formatTimestamp(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  return date.toLocaleString();
}

/** Parsed ask_questions readable answer item. */
export interface AskQuestionsReadableAnswer {
  id: string;
  question: string;
  answer: string;
}

/**
 * Parses the output of a completed ask_questions tool call.
 * Backend formats output as: [{"id":"...","question":"...","answer":"..."}]
 * Returns null if the output cannot be parsed.
 */
export function parseAskQuestionsReadableAnswers(raw: string): AskQuestionsReadableAnswer[] | null {
  const parsed = tryParseJSON(raw);
  if (!Array.isArray(parsed)) return null;
  const answers: AskQuestionsReadableAnswer[] = [];
  for (const item of parsed) {
    if (typeof item !== "object" || item === null || Array.isArray(item)) return null;
    const { id, question, answer } = item as Record<string, unknown>;
    if (typeof id !== "string" || typeof question !== "string" || typeof answer !== "string") return null;
    answers.push({ id, question, answer });
  }
  return answers.length > 0 ? answers : null;
}

/**
 * Formats ask_questions output into human-readable tree lines for the CLI timeline.
 * Uses ├─/└─ tree connectors with "question → answer" per line.
 * Returns null if parsing fails (caller should fall back to raw output).
 */
export function formatAskQuestionsDisplay(raw: string): string[] | null {
  const answers = parseAskQuestionsReadableAnswers(raw);
  if (!answers) return null;
  const lines: string[] = [];
  for (let i = 0; i < answers.length; i++) {
    const a = answers[i];
    const connector = i < answers.length - 1 ? "├─" : "└─";
    const answer = a.answer || "(Not selected)";
    lines.push(`${connector} ${a.question} → ${answer}`);
  }
  return lines;
}

/**
 * Formats ask_questions pending state into tree lines showing questions and their options.
 * Input is the raw JSON from params["questions"].
 * Returns null if parsing fails.
 */
export function formatAskQuestionsPending(raw: string): string[] | null {
  const parsed = tryParseJSON(raw);
  if (!Array.isArray(parsed) || parsed.length === 0) return null;
  const lines: string[] = [];
  for (let i = 0; i < parsed.length; i++) {
    const item = parsed[i];
    if (typeof item !== "object" || item === null) return null;
    const { question, options } = item as Record<string, unknown>;
    if (typeof question !== "string" || !Array.isArray(options)) return null;
    const connector = i < parsed.length - 1 ? "├─" : "└─";
    lines.push(`${connector} ${question}`);
    for (let j = 0; j < options.length; j++) {
      const isLastOption = j === options.length - 1;
      const optConnector = isLastOption ? "└─" : "├─";
      const indent = i < parsed.length - 1 ? "│  " : "   ";
      lines.push(`${indent}${optConnector} ${options[j]}`);
    }
  }
  return lines;
}

/**
 * Formats ask_questions question list only (without options).
 * Input is the raw JSON from params["questions"].
 * Returns null if parsing fails.
 */
export function formatAskQuestionsQuestionsOnly(raw: string): string[] | null {
  const parsed = tryParseJSON(raw);
  if (!Array.isArray(parsed) || parsed.length === 0) return null;
  const lines: string[] = [];
  for (let i = 0; i < parsed.length; i++) {
    const item = parsed[i];
    if (typeof item !== "object" || item === null) return null;
    const { question } = item as Record<string, unknown>;
    if (typeof question !== "string") return null;
    const connector = i < parsed.length - 1 ? "├─" : "└─";
    lines.push(`${connector} ${question}`);
  }
  return lines;
}
