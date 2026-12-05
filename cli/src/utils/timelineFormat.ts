import { renderMarkdownLines } from "./markdownRenderer.js";
import { DOT } from "./terminal.js";
import { CLI_SYMBOLS, CLI_THEME } from "./theme.js";
import { fitTerminalLine, stringWidth } from "./stringWidth.js";
import type { RuntimeTodoItem, TimelineEntry, ToolCallStatus } from "../types.js";
import {
  formatToolInvocation,
  formatToolCallSummary,
  wrapText,
  formatCollapsedLines,
  TOOL_OUTPUT_PREVIEW_LINES,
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
import { getSubagentThinkings } from "./subagentThinking.js";

export const PLAN_GOLD = CLI_THEME.plan;
export const WAITING_STATS_COLOR = CLI_THEME.hint;
export const SHOW_CLI_THINKING = false;

const TOOL_LABELS = new Map(Object.entries({
  exec: "Ran", terminal: "Ran", process: "Managed",
  file_read: "Read", read: "Read", file_edit: "Edited", edit: "Edited", file_write: "Wrote", write: "Wrote",
  glob: "Searched", grep: "Searched", search_file: "Searched", search_files: "Searched",
  web_search: "Searched", search: "Searched", web_extract: "Fetched", http_request: "Fetched", fetch: "Fetched",
  run_subagent: "Delegated", ask_questions: "Asked", skills: "Used", todo: "Updated",
}));
const TOOL_DETAIL_LINES = 8;
export const TOOL_DETAIL_PREFIX = `  ${CLI_SYMBOLS.border} `;
const EXPAND_HINT = "Ctrl+O details";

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
  const light = buildLightweightToolDisplay(entry);
  const fileTarget = resultPath || entry.params?.file_path;
  const title = entry.subagentTitle || entry.params?.title;
  const summary = light?.target ?? (typeof title === "string" ? title : formatToolCallSummary(name, entry.command || "", entry.params));
  const target = isFileToolEntry(entry) ? (typeof fileTarget === "string" ? fileTarget : "") : summary;
  const cleanTarget = firstLine(target);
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

export function readTimelineToolResult(entry: TimelineEntry) {
  const raw = entry.output || entry.content || entry.error || entry.subagentStream || "";
  const result = parseToolResult(raw, entry.toolName?.trim().toLowerCase() === "exec");
  const originalStatus = entry.status || (entry.error ? "error" : "completed");
  const status = originalStatus === "completed" && (result.timedOut || (result.exitCode !== undefined && result.exitCode !== 0))
    ? "error" : originalStatus;
  return { ...result, status };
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
    ...rows.slice(0, limit).map(line => detailLine(`  ${line}`, maxWidth)),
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
  if (suffix === EXPAND_HINT && summary && available - stringWidth(separator + suffix) < 8) suffix = "Ctrl+O";
  if (!suffix || stringWidth(suffix) >= available) return detailLine(summary || suffix, maxWidth);
  const text = fitTerminalLine(summary, available - stringWidth(separator + suffix));
  return detailLine(text ? text + separator + suffix : suffix, maxWidth);
}

export function formatToolOutputLines(entry: TimelineEntry, maxWidth: number, expanded: boolean, result = readTimelineToolResult(entry), limit = TOOL_DETAIL_LINES): string[] {
  const failed = isToolFailure(result.status);
  if (!failed && result.status !== "completed" && (!expanded || !result.raw)) return [];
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
  if (!expanded) return [];
  const params = { ...entry.params };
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

export function getLightweightToolGroupStatus(items: LightweightToolDisplay[]): ToolCallStatus {
  return items.find(item => formatToolStatusPart(item.status).blink)?.status ??
    (items.some(item => isToolFailure(item.status)) ? "error" : "completed");
}

export function formatLightweightToolGroupHeader(items: LightweightToolDisplay[]): string {
  return buildLightweightToolGroupSummary(items);
}

export function formatLightweightToolGroupLines(
  items: LightweightToolDisplay[],
  maxWidth: number,
  expanded: boolean,
  preview = false,
): string[] {
  const failures = items.filter(item => isToolFailure(item.status));
  if (preview && !expanded) {
    const recent = items.slice(-3).map(item => firstLine(item.target || formatToolTitle(item.entry)));
    const summary = [failures.length ? `${failures.length} failed` : "", ...recent].filter(Boolean).join(" · ");
    return [formatToolSummaryLine(summary, maxWidth, EXPAND_HINT)];
  }
  if (!expanded) {
    const error = failures[0];
    const summary = error ? `${failures.length} failed · ${getToolError(error.entry, readTimelineToolResult(error.entry))}` : "";
    return [formatToolSummaryLine(summary, maxWidth, EXPAND_HINT)];
  }

  const visible = items.slice(0, TOOL_DETAIL_LINES);
  const lines = visible.flatMap((item) => {
    const badge = formatToolStatusPart(item.status).text;
    const title = formatToolSummaryLine(formatToolTitle(item.entry), maxWidth, badge);
    const params = formatToolParamLines(item.entry, maxWidth, true, 3);
    const output = formatToolOutputLines(item.entry, maxWidth, true, undefined, 3);
    return [title, ...separateToolDetails(params, output, maxWidth)];
  });
  if (visible.length < items.length) lines.push(detailLine(`… ${items.length - visible.length} more tool calls`, maxWidth));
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

export function formatThinkingLabel(entry: TimelineEntry): string {
  const done = entry.thinkingDone;
  const duration = done && entry.thinkingDurationMs !== undefined
    ? (entry.thinkingDurationMs / 1000).toFixed(1) + "s"
    : done && entry.thinkingStartedAt
    ? ((Date.now() - entry.thinkingStartedAt) / 1000).toFixed(1) + "s"
    : "";
  return done ? `Thought for ${duration}` : "Thinking...";
}

export function formatSubagentThinkingLines(entry: TimelineEntry, maxWidth: number, expanded = false): string[] {
  const lines: string[] = [];
  for (const thinking of getSubagentThinkings(entry)) {
    const done = thinking.thinkingDone;
    const duration = done && thinking.thinkingDurationMs !== undefined
      ? (thinking.thinkingDurationMs / 1000).toFixed(1) + "s"
      : "";
    const label = done ? `Sub-agent thought for ${duration}` : "Sub-agent thinking...";
    lines.push(`   ${label}`);
    if (thinking.content.trim()) {
      const { lines: rawLines } = formatCollapsedLines(thinking.content, TOOL_OUTPUT_PREVIEW_LINES, expanded);
      for (const raw of rawLines) {
        const wrapped = wrapText(raw, Math.max(20, maxWidth - 6));
        lines.push(...wrapped.split("\n").map((line) => `     ${line}`));
      }
    }
  }
  return lines;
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

export function formatPlanningIndicatorParts(blinkOn: boolean): { dot: string; label: string; color: string } {
  return {
    dot: blinkOn ? DOT : " ",
    label: "Planning...",
    color: PLAN_GOLD,
  };
}

export function shouldShowWaitingPrompt(_planGenerating: boolean, planReceived: boolean): boolean {
  return !planReceived;
}

export function formatWaitingPromptText(waitingStatsSuffix?: string): string {
  const suffix = waitingStatsSuffix?.trim();
  return suffix ? ` Waiting for response... ${suffix}` : " Waiting for response...";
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

export const TODO_FIRST_PREFIX = "  ";
export const TODO_NEXT_PREFIX = TODO_FIRST_PREFIX;

export function formatTodoListLines(items: RuntimeTodoItem[], maxWidth: number): string[] {
  const result: string[] = [];
  items.forEach((item, index) => {
    const prefix = index === 0 ? TODO_FIRST_PREFIX : TODO_NEXT_PREFIX;
    const marker = `${todoStatusSymbol(item.status)} `;
    const contentWidth = Math.max(1, maxWidth - prefix.length - marker.length);
    const wrapped = wrapText(item.content, contentWidth).split("\n");
    wrapped.forEach((line, lineIndex) => {
      result.push(`${lineIndex === 0 ? prefix : TODO_NEXT_PREFIX}${lineIndex === 0 ? marker : "  "}${line}`);
    });
  });
  return result;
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

function parentToolEntryExists(entries: TimelineEntry[], parentId: string): boolean {
  return entries.some((e) => e.kind === "tool" && e.toolCallId === parentId);
}

function buildChildrenByParent(entries: TimelineEntry[]): Map<string, TimelineEntry[]> {
  const m = new Map<string, TimelineEntry[]>();
  for (const e of entries) {
    if (e.kind !== "tool" || !e.parentToolCallId) {
      continue;
    }
    const id = e.parentToolCallId;
    const list = m.get(id) ?? [];
    list.push(e);
    m.set(id, list);
  }
  return m;
}

function nestedToolCallIdsToSkip(entries: TimelineEntry[]): Set<string> {
  const skip = new Set<string>();
  for (const e of entries) {
    if (e.kind !== "tool" || !e.toolCallId || !e.parentToolCallId) {
      continue;
    }
    if (parentToolEntryExists(entries, e.parentToolCallId)) {
      skip.add(e.toolCallId);
    }
  }
  return skip;
}

export type TimelineDisplayRow = {
  kind: "entry";
  entry: TimelineEntry;
  nestedTools?: TimelineEntry[];
} | {
  kind: "lightweight_tool_group";
  id: string;
  items: LightweightToolDisplay[];
  trailing: boolean;
} | {
  kind: "agent_team";
  team: NonNullable<TimelineEntry["teamRun"]>;
  memberTools: TimelineEntry[];
};

export function buildTimelineDisplayRows(entries: TimelineEntry[]): TimelineDisplayRow[] {
  const skip = nestedToolCallIdsToSkip(entries);
  const teamMemberToolIds = new Set(entries.flatMap((entry) =>
    entry.kind === "team" && entry.teamRun
      ? entry.teamRun.members.map((member) => member.toolCallId).filter(Boolean)
      : [],
  ));
  const toolsById = new Map(entries
    .filter((entry) => entry.kind === "tool" && entry.toolCallId)
    .map((entry) => [entry.toolCallId!, entry]));
  const childrenByParent = buildChildrenByParent(entries);
  const rows: TimelineDisplayRow[] = [];
  let lightweightItems: LightweightToolDisplay[] = [];
  const flushLightweight = (trailing: boolean) => {
    if (lightweightItems.length === 0) return;
    const first = lightweightItems[0]!;
    if (lightweightItems.length === 1) rows.push({ kind: "entry", entry: first.entry });
    else rows.push({
      kind: "lightweight_tool_group",
      id: `lightweight-${first.entry.toolCallId || rows.length}`,
      items: lightweightItems,
      trailing,
    });
    lightweightItems = [];
  };
  for (const e of entries) {
    if (!SHOW_CLI_THINKING && e.kind === "thinking") {
      continue;
    }
    if (e.kind === "team" && e.teamRun) {
      flushLightweight(false);
      rows.push({
        kind: "agent_team",
        team: e.teamRun,
        memberTools: e.teamRun.members
          .map((member) => toolsById.get(member.toolCallId))
          .filter((entry): entry is TimelineEntry => !!entry),
      });
      continue;
    }
    if (e.kind === "tool" && e.toolCallId && teamMemberToolIds.has(e.toolCallId)) {
      continue;
    }
    if (e.kind === "tool" && e.toolCallId && skip.has(e.toolCallId)) {
      continue;
    }
    const nestedTools = e.toolCallId ? childrenByParent.get(e.toolCallId) : undefined;
    if (e.kind === "tool" && !e.parentToolCallId && !nestedTools) {
      const display = buildLightweightToolDisplay(e);
      if (display) {
        if (lightweightItems[0]?.kind !== display.kind) flushLightweight(false);
        lightweightItems.push({ ...display, status: readTimelineToolResult(e).status });
        continue;
      }
    }
    flushLightweight(false);
    rows.push({ kind: "entry", entry: e, nestedTools });
  }
  flushLightweight(true);
  return rows;
}
