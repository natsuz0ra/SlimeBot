/**
 * Timeline - message timeline component.
 * Renders user/assistant/system/tool-call entries in a single chronological view.
 */

import React, { useMemo } from "react";
import { Box, Text } from "ink";
import { splitMessageFileReferences } from "../../../shared/chat-protocol/messageFileReferences.js";
import { DOT, trimLeadingBlankLines } from "../utils/terminal.js";
import { CLI_SYMBOLS, CLI_THEME } from "../utils/theme.js";
import { fitTerminalLine, stringWidth } from "../utils/stringWidth.js";
import { buildFileToolDisplays } from "../utils/fileToolDisplay.js";
import type { RuntimeTodoItem, TimelineEntry, ToolCallStatus } from "../types.js";
import {
  wrapText,
  formatAskQuestionsDisplay,
  formatAskQuestionsPending,
  formatAskQuestionsQuestionsOnly,
} from "../utils/format.js";
import {
  PLAN_GOLD,
  TODO_FIRST_PREFIX,
  TODO_NEXT_PREFIX,
  TOOL_DETAIL_PREFIX,
  WAITING_STATS_COLOR,
  buildTimelineDisplayRows,
  formatPlanBorderLine,
  formatPlanningIndicatorParts,
  formatRunSubagentDetailLines,
  formatLightweightToolGroupLines,
  formatLightweightToolGroupHeader,
  getLightweightToolGroupStatus,
  formatThinkingLabel,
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
import { GradientFlowText } from "./GradientFlowText.js";
import { FileToolDiffBlock } from "./FileToolDiffBlock.js";
import { Markdown, StreamingMarkdown } from "./Markdown.js";
import { Spinner } from "./Spinner.js";
import { formatAgentTeamRows } from "../utils/agentTeam.js";

interface TimelineProps {
  entries: TimelineEntry[];
  blinkOn: boolean;
  streaming: boolean;
  assistantWaiting: boolean;
  liveAssistant: string;
  maxWidth: number;
  compact: boolean;
  toolOutputExpanded: boolean;
  planGenerating: boolean;
  planReceived: boolean;
  waitingStatsSuffix?: string;
  runtimeTodos?: RuntimeTodoItem[];
  /** Render only the last N display rows; older rows collapse into a single hint line. */
  maxRows?: number;
  /** Older history is currently being fetched for the collapsed range. */
  loadingOlder?: boolean;
  /** More history pages exist above the loaded range. */
  hasMoreHistory?: boolean;
}

function WaitingPrompt({ waitingStatsSuffix }: { waitingStatsSuffix?: string }): React.ReactElement {
  const suffix = waitingStatsSuffix?.trim();
  return (
    <Text>
      <GradientFlowText
        text=" Waiting for response..."
        enabled={true}
      />
      {suffix ? (
        <Text color={WAITING_STATS_COLOR}>{` ${suffix}`}</Text>
      ) : null}
    </Text>
  );
}

function TodoList({ items, maxWidth }: { items: RuntimeTodoItem[]; maxWidth: number }): React.ReactElement | null {
  if (items.length === 0) return null;
  return (
    <Box flexDirection="column">
      {items.flatMap((item, itemIndex) => {
        const prefix = itemIndex === 0 ? TODO_FIRST_PREFIX : TODO_NEXT_PREFIX;
        const marker = `${todoStatusSymbol(item.status)} `;
        const contentWidth = Math.max(1, maxWidth - stringWidth(prefix + marker));
        return wrapText(item.content, contentWidth).split("\n").map((line, lineIndex) => (
          <Text key={`todo-${item.id}-${lineIndex}`}>
            <Text>{lineIndex === 0 ? prefix : TODO_NEXT_PREFIX}</Text>
            <Text>{lineIndex === 0 ? marker : "  "}</Text>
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

function PlanningIndicator({ blinkOn }: { blinkOn: boolean }): React.ReactElement {
  const parts = formatPlanningIndicatorParts(blinkOn);
  return (
    <Text>
      <Text bold color={parts.color}>{parts.dot}</Text>
      <Text>{" "}</Text>
      <Text color={parts.color} bold>{parts.label}</Text>
    </Text>
  );
}

function UserBlock({ content, maxWidth }: { content: string; maxWidth: number }): React.ReactElement {
  const marker = `${CLI_SYMBOLS.user} `;
  const segments = useMemo(() => splitMessageFileReferences(
    trimLeadingBlankLines(content.replace(/\r\n/g, "\n").split("\n")).join("\n"),
  ), [content]);
  return (
    <Box>
      <Text color={CLI_THEME.user}>{marker}</Text>
      <Box width={Math.max(1, maxWidth - stringWidth(marker))}>
        <Text>
          {segments.map((segment, index) => segment.kind === "text" ? segment.text : (
            <React.Fragment key={index}>
              <Text color={CLI_THEME.accent} underline>{segment.name}</Text>
              {segment.path !== segment.name && <Text color={CLI_THEME.hint}>{` (${segment.path})`}</Text>}
            </React.Fragment>
          ))}
        </Text>
      </Box>
    </Box>
  );
}

function TimelineBlock({
  entry,
  blinkOn,
  maxWidth,
  compact,
  toolOutputExpanded,
  nestedTools,
}: {
  entry: TimelineEntry;
  blinkOn: boolean;
  maxWidth: number;
  compact: boolean;
  toolOutputExpanded: boolean;
  nestedTools?: TimelineEntry[];
}): React.ReactElement {
  if (entry.kind === "plan") {
    return <PlanBlock content={entry.content} maxWidth={maxWidth} />;
  }

  if (entry.kind === "user") {
    return <UserBlock content={entry.content} maxWidth={maxWidth} />;
  }

  if (entry.kind === "assistant") {
    return <AssistantBlock content={entry.content} maxWidth={maxWidth} compact={compact} />;
  }

  if (entry.kind === "system") {
    const isError = entry.content.startsWith("Error:") || entry.content.startsWith("Failed ");
    return (
      <Text>
        <Text bold color={isError ? CLI_THEME.toolError : CLI_THEME.hint}>
          {isError ? CLI_SYMBOLS.failure : CLI_SYMBOLS.assistant}{" "}
        </Text>
        <Text color={isError ? CLI_THEME.toolError : CLI_THEME.hint}>{entry.content}</Text>
      </Text>
    );
  }

  if (entry.kind === "thinking") {
    return <ToolHeader title={formatThinkingLabel(entry)} status={entry.thinkingDone ? "completed" : "executing"} maxWidth={maxWidth} blinkOn={blinkOn} />;
  }

  const result = readTimelineToolResult(entry);
  const { status } = result;
  const failed = status === "error" || status === "rejected";
  const fileChanges = status === "completed" && isFileToolEntry(entry) ? buildFileToolDisplays(entry) : [];
  const changedPath = fileChanges.length === 1 ? fileChanges[0]?.filePath : undefined;
  const changes = fileChanges.length ? formatFileToolChanges(fileChanges) : "";
  const qa = entry.toolName === "ask_questions" ? formatQuestionToolDetails(entry, maxWidth, toolOutputExpanded) : null;
  let details: string[] = [];
  if (isRunSubagentEntry(entry)) {
    details = formatRunSubagentDetailLines(entry, nestedTools || [], maxWidth, toolOutputExpanded);
  } else if (!fileChanges.length) {
    const params = qa && !failed ? [] : formatToolParamLines(entry, maxWidth, toolOutputExpanded);
    const output = qa && !failed ? qa : formatToolOutputLines(entry, maxWidth, toolOutputExpanded, result);
    details = separateToolDetails(params, output, maxWidth);
  }

  return (
    <Box flexDirection="column">
      <ToolHeader title={formatToolTitle(entry, changedPath)} status={status} changes={changes} maxWidth={maxWidth} blinkOn={blinkOn} />
      <ToolDetails lines={details} status={status} />
      {toolOutputExpanded && fileChanges.length > 0 && <FileToolDiffBlock displays={fileChanges} maxWidth={maxWidth} />}
    </Box>
  );
}

function formatQuestionToolDetails(entry: TimelineEntry, maxWidth: number, expanded: boolean): string[] | null {
  const raw = entry.params?.questions;
  const questions = typeof raw === "string" ? raw : JSON.stringify(raw || []);
  const answered = entry.status === "completed" ? formatAskQuestionsDisplay(entry.output || entry.content) : null;
  if (!expanded) {
    const count = (answered || formatAskQuestionsQuestionsOnly(questions))?.length ?? 0;
    return count ? [formatToolSummaryLine(`${count} ${count === 1 ? "question" : "questions"}`, maxWidth, "Ctrl+O details")] : null;
  }
  const rows = answered || formatAskQuestionsPending(questions);
  if (!rows?.length) return null;
  return formatToolDetailSection(answered ? "Answers" : "Questions", rows.join("\n"), maxWidth);
}

function ToolHeader({ title, status, changes = "", maxWidth, blinkOn }: {
  title: string; status: ToolCallStatus; changes?: string; maxWidth: number; blinkOn: boolean;
}): React.ReactElement {
  const badge = formatToolStatusPart(status);
  const done = status === "completed";
  const marker = badge.blink && !blinkOn ? " " : DOT;
  const prefix = `${marker} `;
  const fullSuffix = [changes, badge.text].filter(Boolean).join(" ");
  const compactChanges = changes.split(" · ").at(-1);
  const compactSuffix = [compactChanges, badge.text.split(" ")[0]].filter(Boolean).join(" ");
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
      <Text key={index} wrap="truncate" dimColor={status === "completed"}>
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
  return kind === "user" || kind === "system";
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

export function Timeline({
  entries,
  blinkOn,
  streaming,
  assistantWaiting,
  liveAssistant,
  maxWidth,
  compact,
  toolOutputExpanded,
  planGenerating,
  planReceived,
  waitingStatsSuffix,
  runtimeTodos = [],
  maxRows,
  loadingOlder = false,
  hasMoreHistory = false,
}: TimelineProps): React.ReactElement {
  const displayRows = useMemo(() => buildTimelineDisplayRows(entries), [entries]);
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
        return (
        <React.Fragment key={row.kind === "lightweight_tool_group" ? row.id : row.kind === "agent_team" ? row.team.id : `${row.entry.kind}-${row.entry.toolCallId ?? `r-${index}`}`}>
          {!(offset === 0 && hiddenRows > 0) && needsBlankLine(entryKindAt(index - 1), entryKindAt(index)) && <Text> </Text>}
          {row.kind === "agent_team" ? (
            <Box flexDirection="column">
              {formatAgentTeamRows(row.team, maxWidth, undefined, blinkOn).map((line, lineIndex) => (
                <Text key={`${row.team.id}-line-${lineIndex}`} color={line.color} dimColor={row.team.status === "succeeded"}>
                  {line.text}
                </Text>
              ))}
            </Box>
          ) : row.kind === "lightweight_tool_group" ? (
            (() => {
              const status = getLightweightToolGroupStatus(row.items);
              const details = formatLightweightToolGroupLines(row.items, maxWidth, toolOutputExpanded, streaming && row.trailing);
              return (
                <Box flexDirection="column">
                  <ToolHeader title={formatLightweightToolGroupHeader(row.items)} status={status} maxWidth={maxWidth} blinkOn={blinkOn} />
                  <ToolDetails lines={details} status={status} />
                </Box>
              );
            })()
          ) : (
            <TimelineBlock
              entry={row.entry}
              blinkOn={blinkOn}
              maxWidth={maxWidth}
              compact={compact}
              toolOutputExpanded={toolOutputExpanded}
              nestedTools={row.nestedTools}
            />
          )}
          {row.kind === "entry" && row.nestedTools && row.nestedTools.length > 0 && !isRunSubagentEntry(row.entry) ? (
            <Box flexDirection="column" marginLeft={2}>
              {row.nestedTools.map((child, ci) => (
                <TimelineBlock
                  key={`nested-${child.toolCallId ?? ci}`}
                  entry={child}
                  blinkOn={blinkOn}
                  maxWidth={Math.max(1, maxWidth - 2)}
                  compact={compact}
                  toolOutputExpanded={toolOutputExpanded}
                />
              ))}
            </Box>
          ) : null}
        </React.Fragment>
        );
      })}

      {streaming && (
        <>
          {((liveAssistant && !assistantWaiting) || planGenerating || shouldShowWaitingPrompt(planGenerating, planReceived) || runtimeTodos.length > 0)
            && needsBlankLine(entryKindAt(displayRows.length - 1), "assistant") && <Text> </Text>}
          {liveAssistant && !assistantWaiting && (
            <AssistantBlock content={liveAssistant} maxWidth={maxWidth} compact={compact} />
          )}
          {planGenerating && !planReceived && (
            <PlanningIndicator blinkOn={blinkOn} />
          )}
          {shouldShowWaitingPrompt(planGenerating, planReceived) && (
            <Box key="waiting">
              <Spinner />
              <WaitingPrompt waitingStatsSuffix={waitingStatsSuffix} />
            </Box>
          )}
          {runtimeTodos.length > 0 && (
            <TodoList items={runtimeTodos} maxWidth={maxWidth} />
          )}
        </>
      )}
    </Box>
  );
}
