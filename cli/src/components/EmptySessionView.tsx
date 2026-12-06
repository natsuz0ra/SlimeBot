import React from "react";
import { Box, Text } from "ink";
import { getCliShortcuts } from "../utils/shortcuts.js";
import { fitWorkspacePath, shortenHomePath } from "../utils/terminal.js";
import { CLI_THEME } from "../utils/theme.js";
import { wrapText } from "../utils/format.js";

interface EmptySessionViewProps {
  cwd: string;
  modelReady: boolean;
  width: number;
  terminalRows: number;
  platform?: NodeJS.Platform;
}

export function EmptySessionView({ cwd, modelReady, width, terminalRows, platform }: EmptySessionViewProps): React.ReactElement {
  const keys = getCliShortcuts(platform);
  const showWorkspace = terminalRows >= 8;
  const tipBudget = Math.max(0, Math.min(4, terminalRows - (width >= 76 ? 10 : 9)));
  const tips = width >= 64
    ? [keys.help + " commands · " + keys.sessions + " history · " + keys.file + " attach",
      keys.plan + " plan mode · " + keys.tools + " tools · " + keys.thinking + " thinking"]
    : [keys.help + " · " + keys.sessions + " · " + keys.file, keys.plan + " · " + keys.tools + " · " + keys.thinking];
  const lines = tips.flatMap(tip => wrapText(tip, width).split("\n")).slice(0, tipBudget);
  const modelSetup = width < 27 ? "" : width < 35 ? "Set up " : "Set up a model ";
  return (
    <Box flexDirection="column">
      <Text wrap="truncate">
        {modelReady ? <Text bold>Ready to chat</Text> : (
          <><Text>{modelSetup}</Text><Text color={CLI_THEME.accent} bold>/model</Text><Text> or </Text><Text color={CLI_THEME.accent} bold>/provider</Text></>
        )}
      </Text>
      {showWorkspace && <Text color={CLI_THEME.hint} wrap="truncate">{"Workspace " + fitWorkspacePath(shortenHomePath(cwd), width - 10)}</Text>}
      {lines.map(line => <Text key={line} color={CLI_THEME.hint} wrap="truncate">{line}</Text>)}
    </Box>
  );
}
