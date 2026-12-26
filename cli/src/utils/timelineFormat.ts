import { renderMarkdownLines } from "./markdownRenderer.js";
import { CLI_SYMBOLS, CLI_THEME } from "./theme.js";
import { fitTerminalLine, stringWidth } from "./stringWidth.js";
import type { RuntimeTodoItem, TimelineEntry, ToolCallStatus } from "../types.js";
import {
  formatToolInvocation,
  formatToolCallSummary,
  wrapText,
  formatToolParamEntries,
  getToolCommandParam,
  parseToolResult,
  parseWebExtractOutput,
  sanitizeLightweightError,
  buildLightweightToolDisplay,
  buildLightweightToolGroupSummary,
  type LightweightToolDisplay,
} from "./format.js";
import { formatFileReadSummary, isFileToolName, parseFileReadOutput, type FileToolDisplay } from "./fileToolDisplay.js";
import { getCliShortcuts } from "./shortcuts.js";
import { getSubagentThinkings } from "./subagentThinking.js";
import { getSecretDisplayStatus } from "../../../shared/chat-protocol/secretRequest.js";

export const PLAN_GOLD = CLI_THEME.plan;
export const WAITING_STATS_COLOR = CLI_THEME.hint;

const TOOL_LABELS = new Map(Object.entries({
  exec: "Ran", terminal: "Ran", process: "Managed",
  file_read: "Read", read: "Read", file_edit: "Edited", edit: "Edited", file_write: "Wrote", write: "Wrote",
  glob: "Searched", grep: "Searched", search_file: "Searched", search_files: "Searched",
  web_search: "Searched", search: "Searched", web_extract: "Fetched", http_request: "Fetched", fetch: "Fetched",
  run_subagent: "Delegated", ask_questions: "Asked", skills: "Used", todo: "Updated",
  html_render: "HTML Visual", request_secret: "Sensitive input",
}));
const TOOL_DETAIL_LINES = 8;
export const TOOL_DETAIL_PREFIX = `  ${CLI_SYMBOLS.border} `;
const EXPAND_HINT = getCliShortcuts().tools + " details";

export function formatTimelineToolInvocation(toolName: string | undefined, command: string | undefined): string {
  const name = toolName?.trim() || "tool";
  const cmd = command?.trim() || "";
  return TOOL_LABELS.get(name.toLowerCase()) || (cmd && cmd.toLowerCase() !== name.toLowerCase() ? `${name} ${cmd}` : name);
}

function firstLine(value: string): string {
  return value.trim().split(/\r?\n/, 1)[0] || "";
}

export function formatToolTitle(entry: TimelineEntry, resultPath?: string): string {
  const name = entry.toolName?.trim().toLowerCase() || "";
  const label = formatTimelineToolInvocation(entry.toolName, entry.command);
  if (name === "request_secret") {
    const title = firstLine(formatToolCallSummary(name, entry.command ?? "", entry.params));
    return title ? label + " " + title : label;
  }
  const light = buildLightweightToolDisplay(entry);
  const fileTarget = resultPath || entry.params?.file_path;
  const title = entry.subagentTitle || entry.params?.title;
  const summary = light?.target ?? (typeof title === "string" ? title : formatToolCallSummary(name, entry.command || "", entry.params));
  const target = isFileToolEntry(entry) ? (typeof fileTarget === "string" ? fileTarget : "") : summary;
  const cleanTarget = firstLine(target);
  if (name === "html_render") return cleanTarget ? `${label}: ${cleanTarget}` : label;
  return cleanTarget && cleanTarget.toLowerCase() !== name && cleanTarget !== label ? `${label} ${cleanTarget}` : label;
}

export function formatToolStatusPart(status: ToolCallStatus): { text: string; color: string; blink: boolean } {
  switch (status) {
    case "pending":
      return { text: `${CLI_SYMBOLS.pending} approval`, color: CLI_THEME.toolRunning, blink: true };
    case "reviewing":
      return { text: `${CLI_SYMBOLS.pending} review`, color: CLI_THEME.toolRunning, blink: true };
    case "executing":
      return { text: "… running", color: CLI_THEME.toolRunning, blink: true };
    case "completed":
      return { text: CLI_SYMBOLS.success, color: CLI_THEME.toolDone, blink: false };
    case "error":
      return { text: `${CLI_SYMBOLS.failure} failed`, color: CLI_THEME.toolError, blink: false };
    case "rejected":
      return { text: `${CLI_SYMBOLS.failure} denied`, color: CLI_THEME.toolError, blink: false };
    default:
      return { text: "", color: CLI_THEME.hint, blink: false };
  }
}

function parseTimelineToolResult(raw: string, tool: string | undefined, originalStatus: ToolCallStatus) {
  const result = parseToolResult(raw, tool?.trim().toLowerCase() === "exec");
  const status = originalStatus === "completed" && (result.timedOut || (result.exitCode !== undefined && result.exitCode !== 0))
    ? "error" : originalStatus;
  return { ...result, status };
}

const toolResults = new WeakMap<TimelineEntry, {
  raw: string;
  tool?: string;
  status: ToolCallStatus;
  result: ReturnType<typeof parseTimelineToolResult>;
}>();

export function readTimelineToolResult(entry: TimelineEntry): ReturnType<typeof parseTimelineToolResult> {
  const raw = entry.output || entry.content || entry.error || entry.subagentStream || "";
  const tool = entry.toolName;
  const status = entry.status || (entry.error ? "error" : "completed");
  const cached = toolResults.get(entry);
  if (cached && cached.raw === raw && cached.tool === tool && cached.status === status) return cached.result;
  const result = parseTimelineToolResult(raw, tool, status);
  toolResults.set(entry, { raw, tool, status, result });
  return result;
}

function isToolFailure(status: ToolCallStatus): boolean {
  return status === "error" || status === "rejected";
}

function getToolError(entry: TimelineEntry, result: ReturnType<typeof readTimelineToolResult>): string {
  const error = entry.error ? parseToolResult(entry.error) : undefined;
  const explicit = error?.structured ? error.error || error.message : error?.raw;
  const message = result.error || result.stderr || explicit || result.message ||
    (result.timedOut ? "Timed out" : result.output || result.stdout) ||
    (!result.structured ? result.raw : "") || (result.exitCode !== undefined ? `Exit ${result.exitCode}` : "Tool failed");
  return firstLine(sanitizeLightweightError(entry.toolName || "", message));
}

function detailLine(value: string, maxWidth: number): string {
  return fitTerminalLine(TOOL_DETAIL_PREFIX + value.replace(/\t/g, "    "), maxWidth);
}

export function formatToolDetailSection(label: string, value: string, maxWidth: number, limit = TOOL_DETAIL_LINES): string[] {
  if (!value.trim()) return [];
  const rows = value.replace(/\r\n/g, "\n").replace(/\r/g, "\n").replace(/\n$/, "").split("\n");
  return [
    detailLine(label, maxWidth),
    ...rows.slice(0, limit).flatMap(line => wrapText(line.replace(/\t/g, "    "), Math.max(1, maxWidth - stringWidth(TOOL_DETAIL_PREFIX) - 2))
      .split("\n").map(part => TOOL_DETAIL_PREFIX + "  " + part)),
    ...(rows.length > limit ? [detailLine(`  … ${rows.length - limit} more lines`, maxWidth)] : []),
  ];
}

function toolMetadata(result: ReturnType<typeof readTimelineToolResult>): string[] {
  return [
    result.exitCode !== undefined ? `Exit ${result.exitCode}` : "",
    result.durationMs !== undefined ? `${result.durationMs} ms` : "",
    result.timedOut ? "Timed out" : "",
    result.completed === false ? "Command still running" : "",
    result.truncated ? "Output truncated" : "",
    result.matches !== undefined ? `${result.matches} ${result.matches === 1 ? "match" : "matches"}` : "",
    result.files !== undefined ? `${result.files} ${result.files === 1 ? "file" : "files"}` : "",
  ].filter(Boolean);
}

export function formatToolSummaryLine(summary: string, maxWidth: number, suffix = ""): string {
  const available = maxWidth - stringWidth(TOOL_DETAIL_PREFIX);
  const separator = summary ? " · " : "";
  if (suffix === EXPAND_HINT && summary && available - stringWidth(separator + suffix) < 8) suffix = getCliShortcuts().tools;
  if (!suffix || stringWidth(suffix) >= available) return detailLine(summary || suffix, maxWidth);
  const text = fitTerminalLine(summary, available - stringWidth(separator + suffix));
  return detailLine(text ? text + separator + suffix : suffix, maxWidth);
}

export function formatToolOutputLines(entry: TimelineEntry, maxWidth: number, expanded: boolean, result = readTimelineToolResult(entry), limit = TOOL_DETAIL_LINES): string[] {
  if (entry.toolName === "request_secret") {
    const labels = {
      saved: "Saved in a local temporary file",
      declined: "Request declined",
      timed_out: "Request timed out",
      cancelled: "Request cancelled",
      failed: "Could not save the secret",
    };
    const status = getSecretDisplayStatus(entry.status, entry.metadata);
    return [detailLine(status ? labels[status] : "Waiting for sensitive input", maxWidth)];
  }
  const failed = isToolFailure(result.status);
  if (!failed && result.status !== "completed" && (!expanded || !result.raw)) return [];
  const webSearch = entry.toolName === "web_search" ? parseWebSearchOutput(result.raw) : null;
  if (webSearch && !failed) {
    const count = webSearch.sources.length;
    const summary = count ? `${count} ${count === 1 ? "source" : "sources"}` : "No search results";
    if (!expanded) return [detailLine(summary, maxWidth)];
    return [
      ...formatToolDetailSection("Search", [webSearch.provider, ...webSearch.queries, webSearch.answer].filter(Boolean).join("\n"), maxWidth, limit),
      ...formatToolDetailSection(summary, webSearch.sources.join("\n"), maxWidth, limit),
    ];
  }
  const metadata = toolMetadata(result);
  if (!expanded) {
    if (failed) return [formatToolSummaryLine(getToolError(entry, result), maxWidth, EXPAND_HINT)];
    const name = entry.toolName?.trim().toLowerCase() || "";
    const web = name === "web_extract" ? parseWebExtractOutput(result.raw) : null;
    const known = TOOL_LABELS.has(name);
    const read = name === "file_read" ? parseFileReadOutput(result.raw) : null;
    const search = formatSearchResultSummary(name, result.raw);
    const fallback = result.terminal || result.structured || known ? (result.raw ? "Output available" : "Done") : firstLine(result.raw) || "Done";
    return [detailLine(metadata.join(" · ") || (read && formatFileReadSummary(read)) || web?.title || search || fallback, maxWidth)];
  }

  const rawError = failed && !result.terminal && result.raw === entry.error;
  const streams = new Set(["", result.stdout.trim(), result.stderr.trim()]);
  const extraOutput = [result.output, result.extra === result.output ? "" : result.extra];
  const output = result.terminal ? extraOutput.filter(value => !streams.has(value.trim())).join("\n") : result.raw;
  const sections = [
    formatToolDetailSection("stdout", result.stdout, maxWidth, limit),
    formatToolDetailSection("stderr", result.stderr, maxWidth, limit),
    formatToolDetailSection(rawError ? "Error" : "Output", output, maxWidth, limit),
    formatToolDetailSection("Error", entry.error && entry.error !== result.raw ? entry.error : result.error, maxWidth, limit),
  ];
  if (metadata.length) sections.push([detailLine(metadata.join(" · "), maxWidth)]);
  const environment = [result.shell, result.directory, result.sandbox, result.permissions].filter(Boolean);
  sections.push(formatToolDetailSection("Environment", environment.join("\n"), maxWidth));
  return sections.filter(section => section.length).flatMap((section, index) =>
    index === 0 ? section : [detailLine("", maxWidth), ...section]);
}

function parseWebSearchOutput(raw: string) {
  try {
    const data = JSON.parse(raw);
    if (!Array.isArray(data?.results)) return null;
    const text = (value: unknown) => typeof value === "string" ? value.trim() : "";
    const queries = Array.isArray(data.queries) ? data.queries.map(text) : [text(data.query)];
    const provider = text(data.provider);
    const sources = data.results.flatMap((result: { title?: unknown; url?: unknown } | null) => {
      const url = text(result?.url);
      if (!/^https?:\/\//i.test(url)) return [];
      const title = text(result?.title);
      return [title ? `${title} — ${url}` : url];
    });
    return { provider: data.native === true && provider ? `${provider} (native)` : provider, queries, answer: text(data.answer), sources };
  } catch {
    return null;
  }
}

function formatSearchResultSummary(name: string, raw: string): string {
  if (name === "grep" || name === "glob") {
    if (raw === "No matches found." || raw === "No files found.") return raw;
    return raw.match(/^Found \d+ total occurrences? across \d+ files?\b/m)?.[0] ||
      raw.match(/^Found \d+(?: of \d+)? files?\b/)?.[0] || "";
  }
  if (name === "web_search") {
    const sources = raw.split(/^Sources:\s*$/m)[1];
    const count = sources?.match(/^\d+\. /gm)?.length ?? 0;
    return count ? `${count} ${count === 1 ? "source" : "sources"}` : "";
  }
  return "";
}

export function formatToolParamLines(entry: TimelineEntry, maxWidth: number, expanded = false, limit = TOOL_DETAIL_LINES): string[] {
  if (entry.toolName === "request_secret") return [];
  if (!expanded) return [];
  const params = { ...entry.params };
  if (entry.toolName === "html_render") delete params.html;
  const invocation = getToolCommandParam(params);
  const commandLines = formatToolDetailSection("Command", invocation, maxWidth, limit);
  if (params.command === invocation) delete params.command;
  if (params.cmd === invocation) delete params.cmd;
  const paramLines = formatToolDetailSection("Parameters", formatToolParamEntries(params).join("\n"), maxWidth, limit);
  return separateToolDetails(commandLines, paramLines, maxWidth);
}

export function separateToolDetails(first: string[], second: string[], width: number): string[] {
  return first.length && second.length ? [...first, detailLine("", width), ...second] : [...first, ...second];
}

type WorkTool = LightweightToolDisplay | {
  entry: TimelineEntry;
  kind: "edit" | "other";
  status: ToolCallStatus;
};

function findActiveTool(items: WorkTool[]): WorkTool | undefined {
  for (let index = items.length - 1; index >= 0; index--) {
    const item = items[index]!;
    if (formatToolStatusPart(item.status).blink) return item;
  }
}

export function getToolActivityStatus(items: WorkTool[]): ToolCallStatus {
  return findActiveTool(items)?.status ??
    (items.some(item => isToolFailure(item.status)) ? "error" : "completed");
}

export function getExpandedToolActivity(items: WorkTool[], limit: number): WorkTool[] {
  if (items.length <= limit) return items;
  const priority = items.filter(item => item.status !== "completed");
  const selected = new Set([
    ...priority.slice(-limit),
    ...items.filter(item => item.status === "completed").slice(0, Math.max(0, limit - priority.length)),
  ]);
  return items.filter(item => selected.has(item));
}

export function formatToolActivityHeader(items: WorkTool[]): string {
  const byKind = new Map<WorkTool["kind"], WorkTool[]>();
  for (const item of items) {
    const group = byKind.get(item.kind) ?? [];
    group.push(item);
    byKind.set(item.kind, group);
  }
  return [...byKind].map(([kind, group]) => {
    if (kind === "edit") return "Changed " + group.length + (group.length === 1 ? " file" : " files");
    if (kind === "other") return group.length + (group.length === 1 ? " other tool" : " other tools");
    return buildLightweightToolGroupSummary(group as LightweightToolDisplay[]);
  }).join(" · ");
}

export function formatToolActivitySummary(items: WorkTool[], maxWidth: number): string[] {
  const active = findActiveTool(items);
  const failures = items.filter(item => isToolFailure(item.status));
  const lines = active
    ? [formatToolSummaryLine(formatToolTitle(active.entry), maxWidth, EXPAND_HINT)]
    : [formatToolSummaryLine(failures.length ? failures.length + " failed" : "", maxWidth, EXPAND_HINT)];
  for (const item of failures.slice(0, 3)) {
    const error = getToolError(item.entry, readTimelineToolResult(item.entry));
    lines.push(formatToolSummaryLine(formatToolTitle(item.entry) + " · " + error, maxWidth));
  }
  if (failures.length > 3) lines.push(detailLine("… " + (failures.length - 3) + " more failures", maxWidth));
  return lines;
}

export function isFileToolEntry(entry: TimelineEntry): boolean {
  const name = entry.toolName?.trim().toLowerCase();
  return name !== undefined && name !== "file_read" && isFileToolName(name);
}

export function formatFileToolChanges(displays: FileToolDisplay[]): string {
  let added = 0;
  let removed = 0;
  for (const display of displays) {
    for (const line of display.diffLines) {
      if (line.kind === "added") added++;
      if (line.kind === "removed") removed++;
    }
  }
  const files = displays.length > 1 ? `${displays.length} files · ` : "";
  return `${files}+${added}/-${removed}`;
}

export function formatThinkingLabel(entry: TimelineEntry, expanded: boolean): string {
  const label = entry.thinkingDone ? "Thought" : "Thinking…";
  const duration = formatTurnDuration(entry.thinkingDurationMs);
  return [label, duration, expanded ? "" : getCliShortcuts().thinking].filter(Boolean).join(" · ");
}

export function formatTurnDuration(durationMs?: number): string {
  return durationMs === undefined ? "" : (durationMs / 1000).toFixed(1) + "s";
}

export function isRunSubagentEntry(entry: TimelineEntry): boolean {
  return (entry.toolName || "").trim().toLowerCase() === "run_subagent";
}

export function formatRunSubagentDetailLines(
  entry: TimelineEntry,
  nestedTools: TimelineEntry[],
  maxWidth: number,
  expanded: boolean,
): string[] {
  const result = readTimelineToolResult(entry);
  const active = [...nestedTools].reverse().find(child => formatToolStatusPart(child.status || "completed").blink);
  const working = getSubagentThinkings(entry).some(thinking => !thinking.thinkingDone) ? "Thinking…" :
    active ? formatToolTitle(active) : "";
  const count = `${nestedTools.length} ${nestedTools.length === 1 ? "tool" : "tools"}`;
  if (!expanded) {
    if (isToolFailure(result.status)) return formatToolOutputLines(entry, maxWidth, false, result);
    return [formatToolSummaryLine(working || count, maxWidth, EXPAND_HINT)];
  }

  const { context, task, title: _title, ...params } = entry.params || {};
  const sections = [
    formatToolDetailSection("Context", String(context ?? ""), maxWidth),
    formatToolDetailSection("Task", String(task ?? entry.subagentTask ?? ""), maxWidth),
    formatToolDetailSection("Parameters", formatToolParamEntries(params).join("\n"), maxWidth),
    [detailLine(working ? `Thinking & tools · ${working}` : `Tools · ${count}`, maxWidth)],
  ];
  for (const child of nestedTools.slice(0, TOOL_DETAIL_LINES)) {
    const childResult = readTimelineToolResult(child);
    sections.push([
      formatToolSummaryLine(formatToolTitle(child), maxWidth, formatToolStatusPart(childResult.status).text),
      ...formatToolOutputLines(child, maxWidth, false, childResult),
    ]);
  }
  if (nestedTools.length > TOOL_DETAIL_LINES) sections.push([detailLine(`… ${nestedTools.length - TOOL_DETAIL_LINES} more tool calls`, maxWidth)]);
  sections.push(formatToolOutputLines(entry, maxWidth, true, result));
  return sections.reduce((lines, section) => separateToolDetails(lines, section, maxWidth), []);
}

export function shouldShowWaitingPrompt(
  planGenerating: boolean,
  planReceived: boolean,
  liveAssistant = "",
  activeWork = false,
): boolean {
  return !planGenerating && !planReceived && !liveAssistant.trim() && !activeWork;
}

export function todoStatusSymbol(status: RuntimeTodoItem["status"]): string {
  switch (status) {
    case "completed":
      return CLI_SYMBOLS.success;
    case "in_progress":
      return CLI_SYMBOLS.running;
    default:
      return CLI_SYMBOLS.pending;
  }
}

export function formatPlanBorderLine(maxWidth: number, title?: string): string {
  const width = Math.max(12, Math.floor(maxWidth));
  if (!title) return "─".repeat(width);

  const label = ` ${title} `;
  const labelWidth = stringWidth(label);
  const fillWidth = Math.max(2, width - labelWidth);
  const leftWidth = Math.floor(fillWidth / 2);
  const rightWidth = fillWidth - leftWidth;
  return `${"─".repeat(leftWidth)}${label}${"─".repeat(rightWidth)}`;
}

export function formatPlanFrameLines(content: string, maxWidth: number): string[] {
  const width = Math.max(12, Math.floor(maxWidth));
  const contentWidth = Math.max(1, width - 2);
  const renderedLines = renderMarkdownLines(content, contentWidth, false, true);
  return [
    formatPlanBorderLine(maxWidth, "Plan"),
    ...renderedLines.map((line) => `  ${line}`),
    formatPlanBorderLine(maxWidth),
  ];
}

function isTodoUpdateTool(entry: TimelineEntry): boolean {
  return entry.kind === "tool" && (entry.toolName === "todo.update" || (entry.toolName === "todo" && entry.command === "update"));
}

export type TimelineDisplayRow = {
  kind: "entry";
  entry: TimelineEntry;
  nestedTools?: TimelineEntry[];
} | {
  kind: "tool_activity";
  id: string;
  items: WorkTool[];
} | {
  kind: "agent_team";
  team: NonNullable<TimelineEntry["teamRun"]>;
  memberTools: TimelineEntry[];
};

export function buildTimelineDisplayRows(entries: TimelineEntry[]): TimelineDisplayRow[] {
  const toolsById = new Map<string, TimelineEntry>();
  const childrenByParent = new Map<string, TimelineEntry[]>();
  const teamMemberToolIds = new Set<string>();
  const steeringIds = new Set<string>();
  const usersById = new Map<string, TimelineEntry>();
  for (const entry of entries) {
    if (entry.kind === "steering" && entry.messageId) steeringIds.add(entry.messageId);
    if (entry.kind === "user" && entry.messageId) usersById.set(entry.messageId, entry);
    if (entry.kind === "team" && entry.teamRun) {
      for (const member of entry.teamRun.members) teamMemberToolIds.add(member.toolCallId);
    }
    if (entry.kind !== "tool" || isTodoUpdateTool(entry)) continue;
    if (entry.toolCallId) toolsById.set(entry.toolCallId, entry);
    if (entry.parentToolCallId) {
      const children = childrenByParent.get(entry.parentToolCallId) ?? [];
      children.push(entry);
      childrenByParent.set(entry.parentToolCallId, children);
    }
  }

  const rows: TimelineDisplayRow[] = [];
  let items: WorkTool[] = [];
  const flush = () => {
    const first = items[0];
    if (!first) return;
    if (items.length === 1) rows.push({ kind: "entry", entry: first.entry });
    else rows.push({ kind: "tool_activity", id: "tools-" + (first.entry.toolCallId || rows.length), items });
    items = [];
  };
  for (const entry of entries) {
    if (isTodoUpdateTool(entry) || (entry.kind === "user" && entry.messageId && steeringIds.has(entry.messageId))) continue;
    if (entry.kind === "team" && entry.teamRun) {
      flush();
      rows.push({
        kind: "agent_team",
        team: entry.teamRun,
        memberTools: entry.teamRun.members.flatMap(member => {
          const tool = toolsById.get(member.toolCallId);
          return tool ? [tool] : [];
        }),
      });
      continue;
    }
    const id = entry.toolCallId;
    if (entry.kind === "tool" && ((id && teamMemberToolIds.has(id)) || (entry.parentToolCallId && toolsById.has(entry.parentToolCallId)))) continue;
    const nestedTools = id ? childrenByParent.get(id) : undefined;
    if (entry.kind === "tool" && !entry.parentToolCallId && !nestedTools && !isRunSubagentEntry(entry)
      && entry.toolName !== "ask_questions" && entry.toolName !== "html_render" && entry.toolName !== "request_secret") {
      const light = buildLightweightToolDisplay(entry);
      const { status } = readTimelineToolResult(entry);
      items.push(light ? { ...light, status } : {
        entry, kind: isFileToolEntry(entry) ? "edit" : "other", status,
      });
      continue;
    }
    flush();
    const steering = entry.kind === "steering" && entry.messageId && !entry.content ? usersById.get(entry.messageId) : undefined;
    rows.push({
      kind: "entry",
      entry: steering ? { ...entry, content: steering.content, createdAt: steering.createdAt } : entry,
      nestedTools,
    });
  }
  flush();
  return rows;
}

export function getActiveTimelineWork(
  entries: TimelineEntry[], turnTimelineStart: number,
): "tool" | "approval" | "review" | "thinking" | undefined {
  for (let index = entries.length - 1; index >= turnTimelineStart; index--) {
    const entry = entries[index]!;
    if (entry.kind === "thinking" && !entry.thinkingDone) return "thinking";
    if (entry.kind === "team" && entry.teamRun?.status === "running") return "tool";
    if (entry.kind !== "tool") continue;
    if (entry.status === "pending") return "approval";
    if (entry.status === "reviewing") return "review";
    if (entry.status === "executing") return "tool";
  }
}
