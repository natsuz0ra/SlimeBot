import React from "react";
import { Box, Text } from "ink";
import type { FileDiffLine, FileToolDisplay } from "../utils/fileToolDisplay.js";
import { TOOL_DETAIL_PREFIX } from "../utils/timelineFormat.js";
import { CLI_THEME } from "../utils/theme.js";
import { fitTerminalLine, stringWidth } from "../utils/stringWidth.js";
import { wrapAnsi } from "../utils/wrapAnsi.js";
import { renderColorDiffRows } from "../native/colorDiff.js";

const MAX_EXPANDED_DIFF_LINES = 200;
const MAX_PREVIEW_FILES = 8;

interface FileToolDiffBlockProps {
  displays: FileToolDisplay[];
  maxWidth: number;
  maxLines?: number;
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
  maxLines = MAX_EXPANDED_DIFF_LINES,
}: FileToolDiffBlockProps): React.ReactElement {
  const width = Math.max(1, maxWidth - stringWidth(TOOL_DETAIL_PREFIX));
  const visible = displays.slice(0, MAX_PREVIEW_FILES);
  let remainingBudget = maxLines;
  return (
    <Box flexDirection="column">
      {visible.map((display, idx) => {
        const previewLines = display.diffLines.slice(0, remainingBudget)
          .map(line => ({ ...line, text: line.text.replace(/\t/g, "    ") }));
        const renderedRows = chunkDiffLines(previewLines).flatMap((chunk, index) => {
          // Keep each source line intact through syntax highlighting, then wrap the colored text.
          const sourceWidth = chunk.reduce((longest, line) => Math.max(longest, stringWidth(line.text) + 20), width);
          const rows = renderColorDiffRows({ filePath: display.filePath, lines: chunk, width: sourceWidth });
          const wrapped = rows.flatMap(row => {
            const gutterWidth = Math.min(stringWidth(row.gutter) + 1, Math.max(0, width - 2));
            const gutter = gutterWidth === stringWidth(row.gutter) + 1 ? row.gutter + " " : "";
            return wrapAnsi(row.content, Math.max(1, width - gutterWidth), { hard: true, trim: false, wordWrap: false })
              .split("\n").map((content, lineIndex) => (lineIndex === 0 ? gutter : " ".repeat(gutterWidth)) + content);
          });
          return index === 0 ? wrapped : ["…", ...wrapped];
        });
        const summary = stringWidth(display.summary) > width
          ? display.summary.replace(/^(\S+) .*[/\\]/, "$1 …/")
          : display.summary;
        const shown = renderedRows.slice(0, remainingBudget);
        remainingBudget -= shown.length;
        const hidden = display.diffLines.length - previewLines.length + renderedRows.length - shown.length;
        return (
          <Box key={display.filePath + "-" + display.operation + "-" + idx} flexDirection="column">
            <DiffLine color={CLI_THEME.toolDone}>{fitTerminalLine(summary, width)}</DiffLine>
            {shown.map((row, index) => <DiffLine key={index}>{row}</DiffLine>)}
            {hidden > 0 && <DiffLine color={CLI_THEME.hint}>{"… " + hidden + " more diff lines"}</DiffLine>}
          </Box>
        );
      })}
      {visible.length < displays.length && (
        <DiffLine color={CLI_THEME.hint}>{`… ${displays.length - visible.length} more files`}</DiffLine>
      )}
    </Box>
  );
}

function DiffLine({ children, color }: { children: string; color?: string }): React.ReactElement {
  return <Text>
    <Text color={CLI_THEME.border}>{TOOL_DETAIL_PREFIX}</Text>
    <Text color={color}>{children}</Text>
  </Text>;
}
