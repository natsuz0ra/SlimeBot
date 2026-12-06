import React from "react";
import { Box, Text } from "ink";
import type { AgentTeamRun, TimelineEntry } from "../types.js";
import {
  agentTeamStatusColor,
  agentTeamStatusSymbol,
  clampAgentTeamCursor,
  formatAgentTeamHeaderStatus,
  formatAgentTeamMemberDetail,
} from "../utils/agentTeam.js";
import { fitTerminalLine, stringWidth } from "../utils/stringWidth.js";
import { CLI_ACCENT_COLOR } from "../utils/terminal.js";
import { CLI_SYMBOLS, CLI_THEME } from "../utils/theme.js";

interface TeamViewProps {
  runs: AgentTeamRun[];
  entries: TimelineEntry[];
  teamCursor: number;
  memberCursor: number;
  columns: number;
  now?: number;
}

export default function TeamView({
  runs,
  entries,
  teamCursor,
  memberCursor,
  columns,
  now = Date.now(),
}: TeamViewProps): React.ReactElement {
  const width = Math.max(20, Math.min(columns || 80, 96));

  if (runs.length === 0) {
    return (
      <Box flexDirection="column" paddingX={1} width={width}>
        <Text bold color={CLI_ACCENT_COLOR}>Agent Team</Text>
        <Text color={CLI_THEME.secondary}>No Agent Team runs in this session.</Text>
      </Box>
    );
  }

  const safeTeamCursor = clampAgentTeamCursor(teamCursor, runs.length);
  const run = runs[safeTeamCursor]!;
  const safeMemberCursor = clampAgentTeamCursor(memberCursor, run.members.length);
  const selectedMember = run.members[safeMemberCursor];
  const headerWidth = width - 2;
  const title = fitTerminalLine(`Agent Team ${safeTeamCursor + 1}/${runs.length}`, headerWidth);
  const separator = " · ";
  const teamSummary = formatAgentTeamHeaderStatus(run, headerWidth - stringWidth(title + separator), now);
  const childTools = selectedMember
    ? entries.filter((entry) => entry.kind === "tool" && entry.parentToolCallId === selectedMember.toolCallId)
    : [];
  const detailLines = selectedMember
    ? formatAgentTeamMemberDetail(selectedMember, childTools, Math.max(10, width - 4), now)
    : [];

  return (
    <Box flexDirection="column" paddingX={1} width={width}>
      <Text wrap="truncate">
        <Text bold color={CLI_ACCENT_COLOR}>{title}</Text>
        {teamSummary && (
          <>
            <Text color={CLI_THEME.hint}>{separator}</Text>
            <Text color={agentTeamStatusColor(run.status)}>{teamSummary}</Text>
          </>
        )}
      </Text>

      <Box flexDirection="column" marginTop={1}>
        {run.members.length === 0 ? (
          <Text color={CLI_THEME.secondary}>No members yet.</Text>
        ) : run.members.map((member, index) => {
          const selected = index === safeMemberCursor;
          return (
            <Text key={member.id} bold={selected} color={selected ? CLI_THEME.assistant : CLI_THEME.secondary}>
              <Text color={CLI_THEME.user}>{selected ? `${CLI_SYMBOLS.user} ` : "  "}</Text>
              <Text color={agentTeamStatusColor(member.status)}>{agentTeamStatusSymbol(member.status)} </Text>
              {member.title || "Team member"}
            </Text>
          );
        })}
      </Box>

      {selectedMember && (
        <Box flexDirection="column" marginTop={1} paddingLeft={2}>
          {detailLines.map((line, index) => (
            <Text key={`${index}-${line.text}`} color={line.color}>{line.text}</Text>
          ))}
        </Box>
      )}
    </Box>
  );
}
