import React from "react";
import { Box, Text } from "ink";
import type { FileDiffLine, FileToolDisplay } from "../utils/fileToolDisplay.js";
import { TOOL_DETAIL_PREFIX } from "../utils/timelineFormat.js";
import { CLI_THEME } from "../utils/theme.js";
import { fitTerminalLine, stringWidth } from "../utils/stringWidth.js";
import { renderColorDiffRows } from "../native/colorDiff.js";

const MAX_EXPANDED_DIFF_LINES = 200;
const MAX_PREVIEW_FILES = 8;

interface FileToolDiffBlockProps {
  displays: FileToolDisplay[];
  maxWidth: number;
}

function lineNumber(line: FileDiffLine): number | undefined {
  return line.newLine ?? line.oldLine;
}

function chunkDiffLines(lines: FileDiffLine[]): FileDiffLine[][] {
  const chunks: FileDiffLine[][] = [];
  let current: FileDiffLine[] = [];
  let previousLine: number | undefined;
  for (const line of lines) {
    const currentLine = lineNumber(line);
    if (current.length > 0 && previousLine !== undefined && currentLine !== undefined && currentLine - previousLine > 1) {
      chunks.push(current);
      current = [];
    }
    current.push(line);
    if (currentLine !== undefined) previousLine = currentLine;
  }
  if (current.length > 0) chunks.push(current);
  return chunks;
}

export function FileToolDiffBlock({
  displays,
  maxWidth,
}: FileToolDiffBlockProps): React.ReactElement {
  const width = Math.max(1, maxWidth - stringWidth(TOOL_DETAIL_PREFIX));
  const visible = displays.slice(0, MAX_PREVIEW_FILES);
  const totalLines = displays.reduce((count, display) => count + display.diffLines.length, 0);
  let remainingBudget = MAX_EXPANDED_DIFF_LINES;
  return (
    <Box flexDirection="column">
      {visible.map((display, idx) => {
        const previewLines = display.diffLines.slice(0, remainingBudget);
        remainingBudget -= previewLines.length;
        const renderedRows = chunkDiffLines(previewLines).flatMap((chunk, index) => {
          const rows = renderColorDiffRows({ filePath: display.filePath, lines: chunk, width });
          return index === 0 ? rows : [{ gutter: "", content: "…" }, ...rows];
        });
        return (
          <Box key={`${display.filePath}-${display.operation}-${idx}`} flexDirection="column">
            <DiffLine color={CLI_THEME.toolDone}>{fitTerminalLine(display.summary, width)}</DiffLine>
            {renderedRows.map((row, index) => (
              <DiffLine key={index} color={row.gutter === "" ? CLI_THEME.hint : undefined}>
                {row.gutter === "" ? row.content : `${row.gutter} ${row.content}`}
              </DiffLine>
            ))}
          </Box>
        );
      })}
      {totalLines > MAX_EXPANDED_DIFF_LINES - remainingBudget && (
        <DiffLine color={CLI_THEME.hint}>{`… ${totalLines - MAX_EXPANDED_DIFF_LINES + remainingBudget} more lines`}</DiffLine>
      )}
      {visible.length < displays.length && (
        <DiffLine color={CLI_THEME.hint}>{`… ${displays.length - visible.length} more files`}</DiffLine>
      )}
    </Box>
  );
}

function DiffLine({ children, color }: { children: string; color?: string }): React.ReactElement {
  return <Text dimColor wrap="truncate">
    <Text color={CLI_THEME.border}>{TOOL_DETAIL_PREFIX}</Text>
    <Text color={color}>{children}</Text>
  </Text>;
}
