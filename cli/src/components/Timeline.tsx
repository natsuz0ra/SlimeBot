/**
 * Timeline - message timeline component.
 * Renders user/assistant/system/tool-call entries in a single chronological view.
 */

import React, { useEffect, useMemo, useState } from "react";
import { Box, Text } from "ink";
import { splitMessageFileReferences } from "../../../shared/chat-protocol/messageFileReferences.js";
import { DOT, trimLeadingBlankLines } from "../utils/terminal.js";
import { CLI_SYMBOLS, CLI_THEME } from "../utils/theme.js";
import { fitTerminalLine, stringWidth } from "../utils/stringWidth.js";
import { buildFileToolDisplays } from "../utils/fileToolDisplay.js";
import type { RuntimeTodoItem, TimelineEntry, ToolCallStatus } from "../types.js";
import {
  wrapText,
  formatWaitingStatsSuffix,
  formatAskQuestionsDisplay,
  formatAskQuestionsPending,
  formatAskQuestionsQuestionsOnly,
} from "../utils/format.js";
import {
  PLAN_GOLD,
  TOOL_DETAIL_PREFIX,
  WAITING_STATS_COLOR,
  buildTimelineDisplayRows,
  formatPlanBorderLine,
  formatRunSubagentDetailLines,
  formatToolActivitySummary,
  formatToolActivityHeader,
  getToolActivityStatus,
  getExpandedToolActivity,
  getActiveTimelineWork,
  formatThinkingLabel,
  formatTurnDuration,
  formatFileToolChanges,
  formatToolDetailSection,
  formatToolOutputLines,
  formatToolParamLines,
  formatToolStatusPart,
  formatToolSummaryLine,
  formatToolTitle,
  isFileToolEntry,
  isRunSubagentEntry,
  readTimelineToolResult,
  separateToolDetails,
  shouldShowWaitingPrompt,
  todoStatusSymbol,
} from "../utils/timelineFormat.js";
import { getCliShortcuts } from "../utils/shortcuts.js";
import { FileToolDiffBlock } from "./FileToolDiffBlock.js";
import { Markdown, StreamingMarkdown } from "./Markdown.js";
import { Spinner } from "./Spinner.js";
import { formatAgentTeamRows } from "../utils/agentTeam.js";

interface TimelineProps {
  entries: TimelineEntry[];
  blinkOn?: boolean;
  streaming: boolean;
  liveAssistant: string;
  maxWidth: number;
  compact: boolean;
  toolOutputExpanded: boolean;
  planGenerating: boolean;
  planReceived: boolean;
  turnStartedAt?: number;
  turnTimelineStart?: number;
  turnTokenEstimate?: number;
  turnThoughtDurationMs?: number;
  thinkingExpanded?: boolean;
  runtimeTodosNote?: string;
  runtimeTodos?: RuntimeTodoItem[];
  /** Render only the last N display rows; older rows collapse into a single hint line. */
  maxRows?: number;
  /** Older history is currently being fetched for the collapsed range. */
  loadingOlder?: boolean;
  /** More history pages exist above the loaded range. */
  hasMoreHistory?: boolean;
}

interface StreamingStatusProps {
  label: string;
  startedAt?: number;
  tokenEstimate: number;
  thoughtDurationMs?: number;
}

function StreamingStatus({ label, startedAt, tokenEstimate, thoughtDurationMs }: StreamingStatusProps): React.ReactElement {
  const elapsed = () => startedAt === undefined ? 0 : Math.max(0, Date.now() - startedAt);
  const [elapsedMs, setElapsedMs] = useState(elapsed);
  useEffect(() => {
    if (startedAt === undefined) return;
    const tick = () => setElapsedMs(Math.max(0, Date.now() - startedAt));
    tick();
    const timer = setInterval(tick, 1000);
    return () => clearInterval(timer);
  }, [startedAt]);
  const suffix = formatWaitingStatsSuffix({ elapsedMs, tokenEstimate, thoughtDurationMs });
  return (
    <Box>
      <Spinner />
      <Box minWidth={0} flexShrink={1}>
        <Text wrap="truncate" color={WAITING_STATS_COLOR}>{" " + label + (suffix ? " " + suffix : "")}</Text>
      </Box>
    </Box>
  );
}

function TodoList({ items, note, maxWidth }: { items: RuntimeTodoItem[]; note: string; maxWidth: number }): React.ReactElement {
  const completed = items.filter(item => item.status === "completed").length;
  const filled = Math.round(completed / items.length * 6);
  return (
    <Box flexDirection="column">
      <Text wrap="truncate">
        <Text bold>{"Tasks " + completed + "/" + items.length + "  "}</Text>
        <Text color={CLI_THEME.success}>{"█".repeat(filled)}</Text>
        <Text color={CLI_THEME.muted}>{"░".repeat(6 - filled)}</Text>
      </Text>
      {note && <Box marginLeft={2}><Text color={CLI_THEME.hint}>{note}</Text></Box>}
      {items.flatMap((item) => {
        const prefix = "  ";
        const marker = todoStatusSymbol(item.status) + " ";
        const color = item.status === "completed" ? CLI_THEME.success : item.status === "in_progress" ? CLI_THEME.accent : CLI_THEME.muted;
        const contentWidth = Math.max(1, maxWidth - stringWidth(prefix + marker));
        return wrapText(item.content, contentWidth).split("\n").map((line, lineIndex) => (
          <Text key={item.id + "-" + lineIndex}>
            <Text>{prefix}</Text>
            <Text color={color}>{lineIndex === 0 ? marker : "  "}</Text>
            <Text strikethrough={item.status === "completed"}>{line}</Text>
          </Text>
        ));
      })}
    </Box>
  );
}

function PlanBlock({ content, maxWidth }: { content: string; maxWidth: number }): React.ReactElement {
  const topBorder = useMemo(() => formatPlanBorderLine(maxWidth, "Plan"), [maxWidth]);
  const bottomBorder = useMemo(() => formatPlanBorderLine(maxWidth), [maxWidth]);
  const contentWidth = Math.max(1, Math.max(12, Math.floor(maxWidth)) - 2);

  return (
    <Box flexDirection="column">
      <Text color={PLAN_GOLD} bold>{topBorder}</Text>
      <Box marginLeft={2}>
        <Markdown
          content={content}
          maxWidth={contentWidth}
          compact={false}
          preserveTrailingBlanks
        />
      </Box>
      <Text color={PLAN_GOLD}>{bottomBorder}</Text>
    </Box>
  );
}

function UserBlock({ entry, maxWidth }: { entry: TimelineEntry; maxWidth: number }): React.ReactElement {
  const { content, createdAt } = entry;
  const label = entry.kind === "steering" ? "↪ Guidance" : CLI_SYMBOLS.user;
  const marker = label + " ";
  const time = createdAt ? new Date(createdAt) : undefined;
  const timestamp = maxWidth >= 76 && time && Number.isFinite(time.getTime())
    ? time.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false })
    : "";
  const timeWidth = timestamp ? stringWidth(timestamp) + 2 : 0;
  const segments = useMemo(() => splitMessageFileReferences(
    trimLeadingBlankLines(content.replace(/\r\n/g, "\n").split("\n")).join("\n"),
  ), [content]);
  return (
    <Box>
      <Text bold color={CLI_THEME.user}>{marker}</Text>
      <Box width={Math.max(1, maxWidth - stringWidth(marker) - timeWidth)}>
        <Text>
          {segments.map((segment, index) => segment.kind === "text" ? segment.text : (
            <React.Fragment key={index}>
              <Text color={CLI_THEME.accent} underline>{segment.name}</Text>
              {segment.path !== segment.name && <Text color={CLI_THEME.hint}>{` (${segment.path})`}</Text>}
            </React.Fragment>
          ))}
        </Text>
      </Box>
      {timestamp && <Text color={CLI_THEME.hint}>{"  " + timestamp}</Text>}
    </Box>
  );
}

const TimelineBlock = React.memo(function TimelineBlock({
  entry,
  blinkOn,
  maxWidth,
  compact,
  toolOutputExpanded,
  thinkingExpanded,
  diffLineLimit,
  nestedTools,
}: {
  entry: TimelineEntry;
  blinkOn: boolean;
  maxWidth: number;
  compact: boolean;
  toolOutputExpanded: boolean;
  thinkingExpanded: boolean;
  diffLineLimit: number;
  nestedTools?: TimelineEntry[];
}): React.ReactElement {
  if (entry.kind === "plan") {
    return <PlanBlock content={entry.content} maxWidth={maxWidth} />;
  }

  if (entry.kind === "user" || entry.kind === "steering") {
    return <UserBlock entry={entry} maxWidth={maxWidth} />;
  }

  if (entry.kind === "assistant") {
    const cue = [formatTurnDuration(entry.durationMs), entry.isInterrupted ? "[interrupted]" : ""].filter(Boolean).join(" · ");
    return (
      <Box flexDirection="column">
        {entry.content && <AssistantBlock content={entry.content} maxWidth={maxWidth} compact={compact} />}
        {cue && <Text color={CLI_THEME.hint}>{"  " + cue}</Text>}
      </Box>
    );
  }

  if (entry.kind === "system") {
    const isError = entry.content.startsWith("Error:") || entry.content.startsWith("Failed ");
    return (
      <Box>
        <Text bold color={isError ? CLI_THEME.toolError : CLI_THEME.hint}>
          {isError ? CLI_SYMBOLS.failure : CLI_SYMBOLS.assistant}{" "}
        </Text>
        <Box width={Math.max(1, maxWidth - 2)}>
          <Text color={isError ? CLI_THEME.toolError : CLI_THEME.hint}>{entry.content}</Text>
        </Box>
      </Box>
    );
  }

  if (entry.kind === "thinking") {
    return (
      <Box flexDirection="column">
        <Text color={CLI_THEME.hint} wrap="truncate">{"◌ " + formatThinkingLabel(entry, thinkingExpanded)}</Text>
        {thinkingExpanded && entry.content && (
          <Box marginLeft={2}><Text>{wrapText(entry.content, Math.max(1, maxWidth - 2))}</Text></Box>
        )}
      </Box>
    );
  }

  const result = readTimelineToolResult(entry);
  const { status } = result;
  const failed = status === "error" || status === "rejected";
  const fileChanges = status === "completed" && isFileToolEntry(entry) ? buildFileToolDisplays(entry) : [];
  const changedPath = fileChanges.length === 1 ? fileChanges[0]?.filePath : undefined;
  const changes = fileChanges.length ? formatFileToolChanges(fileChanges) : "";
  const diffHint = changes && !toolOutputExpanded ? getCliShortcuts().tools + " diff" : "";
  const qa = entry.toolName === "ask_questions" ? formatQuestionToolDetails(entry, maxWidth, toolOutputExpanded) : null;
  let details: string[] = [];
  if (isRunSubagentEntry(entry)) {
    details = formatRunSubagentDetailLines(entry, nestedTools || [], maxWidth, toolOutputExpanded);
    if (thinkingExpanded) {
      const reasoning = (entry.subagentThinkings ?? []).map(thinking => thinking.content).join("\n");
      details = separateToolDetails(details, formatToolDetailSection("Sub-agent thinking", reasoning, maxWidth), maxWidth);
    }
  } else if (!fileChanges.length) {
    const params = qa && !failed ? [] : formatToolParamLines(entry, maxWidth, toolOutputExpanded);
    const output = qa && !failed ? qa : formatToolOutputLines(entry, maxWidth, toolOutputExpanded, result);
    details = separateToolDetails(params, output, maxWidth);
  }

  return (
    <Box flexDirection="column">
      <ToolHeader title={formatToolTitle(entry, changedPath)} status={status} changes={changes} hint={diffHint} maxWidth={maxWidth} blinkOn={blinkOn} />
      <ToolDetails lines={details} status={status} />
      {toolOutputExpanded && fileChanges.length > 0 && <FileToolDiffBlock displays={fileChanges} maxWidth={maxWidth} maxLines={diffLineLimit} />}
    </Box>
  );
});

function formatQuestionToolDetails(entry: TimelineEntry, maxWidth: number, expanded: boolean): string[] | null {
  const raw = entry.params?.questions;
  const questions = typeof raw === "string" ? raw : JSON.stringify(raw || []);
  const answered = entry.status === "completed" ? formatAskQuestionsDisplay(entry.output || entry.content) : null;
  if (!expanded) {
    const count = (answered || formatAskQuestionsQuestionsOnly(questions))?.length ?? 0;
    return count ? [formatToolSummaryLine(`${count} ${count === 1 ? "question" : "questions"}`, maxWidth, getCliShortcuts().tools + " details")] : null;
  }
  const rows = answered || formatAskQuestionsPending(questions);
  if (!rows?.length) return null;
  return formatToolDetailSection(answered ? "Answers" : "Questions", rows.join("\n"), maxWidth);
}

function ToolHeader({ title, status, changes = "", hint = "", maxWidth, blinkOn }: {
  title: string; status: ToolCallStatus; changes?: string; hint?: string; maxWidth: number; blinkOn: boolean;
}): React.ReactElement {
  const badge = formatToolStatusPart(status);
  const done = status === "completed";
  const marker = badge.blink && !blinkOn ? " " : DOT;
  const prefix = `${marker} `;
  const fullSuffix = [[changes, hint].filter(Boolean).join(" · "), badge.text].filter(Boolean).join(" ");
  const compactChanges = changes.split(" · ").at(-1);
  const compactSuffix = [compactChanges, hint, badge.text.split(" ")[0]].filter(Boolean).join(" ");
  const suffix = maxWidth - stringWidth(prefix + fullSuffix) >= 8 ? fullSuffix : compactSuffix;
  const statusText = suffix ? ` ${suffix}` : "";
  const titleWidth = maxWidth - stringWidth(prefix + statusText);
  if (titleWidth < 1) {
    return <Text color={badge.color} dimColor={done} wrap="truncate">{fitTerminalLine(`${prefix}${suffix || title}`, maxWidth)}</Text>;
  }
  return (
    <Text dimColor={done} wrap="truncate">
      <Text bold={!done} color={badge.color}>{prefix}</Text>
      <Text bold={!done} color={done ? CLI_THEME.toolDone : CLI_THEME.toolHeader}>{fitTerminalLine(title, titleWidth)}</Text>
      <Text color={badge.color}>{statusText}</Text>
    </Text>
  );
}

function ToolDetails({ lines, status }: { lines: string[]; status: ToolCallStatus }): React.ReactElement {
  const color = status === "error" || status === "rejected" ? CLI_THEME.toolError : CLI_THEME.toolDone;
  return <>
    {lines.map((line, index) => (
      <Text key={index}>
        <Text color={CLI_THEME.border}>{line.slice(0, TOOL_DETAIL_PREFIX.length)}</Text>
        <Text color={color}>{line.slice(TOOL_DETAIL_PREFIX.length)}</Text>
      </Text>
    ))}
  </>;
}

function AssistantBlock({ content, maxWidth, compact }: { content: string; maxWidth: number; compact: boolean }): React.ReactElement {
  return <StreamingMarkdown
    content={content}
    maxWidth={Math.max(1, maxWidth - stringWidth(`${CLI_SYMBOLS.assistant} `))}
    compact={compact}
    preserveParagraphSpacing
    renderPrefix={index => index === 0
      ? <Text color={CLI_THEME.assistant} bold>{CLI_SYMBOLS.assistant}{" "}</Text>
      : <Text>{"  "}</Text>}
  />;
}

function isStandaloneMessage(kind: TimelineEntry["kind"] | undefined): boolean {
  return kind === "user" || kind === "system" || kind === "steering";
}

function isToolishRow(kind: TimelineEntry["kind"] | undefined): boolean {
  return kind !== undefined && !isStandaloneMessage(kind) && kind !== "assistant" && kind !== "plan";
}

/** A blank line separates message blocks from each other and from tool activity, but never splits a run of tools. */
function needsBlankLine(previous: TimelineEntry["kind"] | undefined, current: TimelineEntry["kind"] | undefined): boolean {
  if (previous === undefined || current === undefined) return false;
  if (previous === current) return current === "assistant" || isStandaloneMessage(current);
  if (isToolishRow(previous) !== isToolishRow(current)) return true;
  return isStandaloneMessage(previous) || isStandaloneMessage(current);
}

export const Timeline = React.memo(function Timeline({
  entries,
  blinkOn = true,
  streaming,
  liveAssistant,
  maxWidth,
  compact,
  toolOutputExpanded,
  planGenerating,
  planReceived,
  turnStartedAt,
  turnTimelineStart = 0,
  turnTokenEstimate = 0,
  turnThoughtDurationMs,
  thinkingExpanded = false,
  runtimeTodosNote = "",
  runtimeTodos = [],
  maxRows,
  loadingOlder = false,
  hasMoreHistory = false,
}: TimelineProps): React.ReactElement {
  const displayRows = useMemo(() => buildTimelineDisplayRows(entries), [entries]);
  const activeWork = useMemo(() => streaming ? getActiveTimelineWork(entries, turnTimelineStart) : undefined, [entries, streaming, turnTimelineStart]);
  const lastUserRow = useMemo(() => {
    for (let index = displayRows.length - 1; index >= 0; index--) {
      const row = displayRows[index];
      if (row?.kind === "entry" && row.entry.kind === "user") return index;
    }
    return -1;
  }, [displayRows]);
  const statusLabel = !streaming ? "" :
    planGenerating && !planReceived ? "Planning…" :
    liveAssistant.trim() ? "" :
    activeWork === "thinking" ? "Thinking…" :
    activeWork === "tool" ? "Running tools…" :
    activeWork === "approval" ? "Tool approval required" :
    activeWork === "review" ? "Reviewing tool…" :
    shouldShowWaitingPrompt(planGenerating, planReceived, liveAssistant, Boolean(activeWork)) ? "Waiting for response..." : "";
  const windowStart = maxRows === undefined ? 0 : Math.max(0, displayRows.length - Math.max(1, maxRows));
  const hiddenRows = windowStart;
  const visibleRows = windowStart === 0 ? displayRows : displayRows.slice(windowStart);
  const entryKindAt = (index: number) => {
    const row = displayRows[index];
    if (!row) return undefined;
    return row.kind === "entry" ? row.entry.kind : "tool";
  };

  return (
    <Box flexDirection="column">
      {hiddenRows > 0 && (
        <Text color={CLI_THEME.hint} wrap="truncate">
          {loadingOlder
            ? "⋯ Loading earlier history…"
            : `⋯ ${hiddenRows} earlier rows hidden · PgUp show more${hasMoreHistory ? "" : " · start of session"}`}
        </Text>
      )}
      {visibleRows.map((row, offset) => {
        const index = windowStart + offset;
        const olderTurn = index < lastUserRow;
        const expandedItems = row.kind === "tool_activity" && toolOutputExpanded ? getExpandedToolActivity(row.items, 8) : [];
        const blockProps = { blinkOn, maxWidth, compact, toolOutputExpanded, thinkingExpanded, diffLineLimit: olderTurn ? 8 : 200 };
        return (
        <React.Fragment key={row.kind === "tool_activity" ? row.id : row.kind === "agent_team" ? row.team.id : `${row.entry.kind}-${row.entry.toolCallId ?? `r-${index}`}`}>
          {!(offset === 0 && hiddenRows > 0) && needsBlankLine(entryKindAt(index - 1), entryKindAt(index)) && <Text> </Text>}
          {row.kind === "agent_team" ? (
            <Box flexDirection="column">
              {formatAgentTeamRows(row.team, maxWidth, undefined, blinkOn).map((line, lineIndex) => (
                <Text key={`${row.team.id}-line-${lineIndex}`} color={line.color} dimColor={row.team.status === "succeeded"}>
                  {line.text}
                </Text>
              ))}
            </Box>
          ) : row.kind === "tool_activity" ? (
            <Box flexDirection="column">
              <ToolHeader title={formatToolActivityHeader(row.items)} status={getToolActivityStatus(row.items)} maxWidth={maxWidth} blinkOn={blinkOn} />
              {toolOutputExpanded ? (
                <>
                  {expandedItems.map(({ entry }, itemIndex) => (
                    <TimelineBlock key={entry.toolCallId ?? itemIndex} entry={entry} {...blockProps} diffLineLimit={olderTurn ? 8 : 30} />
                  ))}
                  {row.items.length > expandedItems.length && <Text color={CLI_THEME.hint}>{TOOL_DETAIL_PREFIX + "… " + (row.items.length - expandedItems.length) + " more tool calls"}</Text>}
                </>
              ) : <ToolDetails lines={formatToolActivitySummary(row.items, maxWidth)} status={getToolActivityStatus(row.items)} />}
            </Box>
          ) : (
            <TimelineBlock
              entry={row.entry}
              {...blockProps}
              nestedTools={row.nestedTools}
            />
          )}
          {row.kind === "entry" && row.nestedTools && row.nestedTools.length > 0 && !isRunSubagentEntry(row.entry) ? (
            <Box flexDirection="column" marginLeft={2}>
              {row.nestedTools.map((child, ci) => (
                <TimelineBlock
                  key={`nested-${child.toolCallId ?? ci}`}
                  entry={child}
                  {...blockProps}
                  maxWidth={Math.max(1, maxWidth - 2)}
                />
              ))}
            </Box>
          ) : null}
        </React.Fragment>
        );
      })}

      {streaming && (
        <>
          {(liveAssistant.trim() || statusLabel) && needsBlankLine(entryKindAt(displayRows.length - 1), "assistant") && <Text> </Text>}
          {liveAssistant.trim() && <AssistantBlock content={liveAssistant} maxWidth={maxWidth} compact={compact} />}
          {statusLabel && (
            <StreamingStatus
              label={statusLabel}
              startedAt={turnStartedAt}
              tokenEstimate={turnTokenEstimate}
              thoughtDurationMs={activeWork === "thinking" ? undefined : turnThoughtDurationMs}
            />
          )}
        </>
      )}
      {runtimeTodos.length > 0 && (
        <>
          {(visibleRows.length > 0 || streaming) && <Text> </Text>}
          <TodoList items={runtimeTodos} note={runtimeTodosNote} maxWidth={maxWidth} />
        </>
      )}
    </Box>
  );
});
