/**
 * Banner — top bar showing pixel Slime logo, product name, version, model, session, and working directory.
 * CompactBanner — single-line heading used by full-screen subviews that need the vertical space.
 */

import React from "react";
import { Box, Text } from "ink";
import { CLI_THEME } from "../utils/theme.js";
import { fitTerminalLine, stringWidth } from "../utils/stringWidth.js";
import { fitWorkspacePath, shortenHomePath } from "../utils/terminal.js";

interface BannerProps {
  version: string;
  modelName: string;
  cwd: string;
  sessionName?: string;
  width?: number;
  thinkingLevel?: string;
  updateAvailable?: boolean;
}

export function Banner({
  version,
  modelName,
  cwd,
  sessionName,
  width = 80,
  thinkingLevel,
  updateAvailable,
}: BannerProps): React.ReactElement {
  const shortCwd = shortenHomePath(cwd);
  const session = sessionName?.trim() || "";
  const model = modelName || "(none)";
  const compact = width < 76;
  const heading = compact ? "SlimeBot" : "SlimeBot CLI";
  const versionLabel = compact && width < 42 ? "" : " " + version;
  const update = updateAvailable ? " [new]" : "";
  const title = (
    <>
      <Text bold>{heading}</Text>
      <Text color={CLI_THEME.secondary}>{versionLabel}</Text>
      {update && <Text color={CLI_THEME.warning}>{update}</Text>}
    </>
  );

  if (compact) {
    const sessionWidth = width - stringWidth(heading + versionLabel + update) - 3;
    const path = shortCwd || cwd;
    const modelWidth = path ? Math.min(stringWidth(model), Math.max(1, Math.floor((width - 3) * 0.55))) : width;
    return (
      <Box flexDirection="column">
        <Text wrap="truncate">
          {title}
          {session && sessionWidth > 0 && <Text color={CLI_THEME.hint}>{" · " + fitTerminalLine(session, sessionWidth)}</Text>}
        </Text>
        <Text wrap="truncate">
          <Text>{fitTerminalLine(model, modelWidth)}</Text>
          {path && <Text color={CLI_THEME.hint}>{" · " + fitWorkspacePath(path, width - modelWidth - 3)}</Text>}
        </Text>
      </Box>
    );
  }

  const think = thinkingLevel && thinkingLevel !== "off" ? " [think:" + thinkingLevel + "]" : "";
  const metadataWidth = width - 12 - stringWidth(think);
  const modelWidth = session ? Math.min(stringWidth(model), Math.floor((metadataWidth - 3) * 0.65)) : metadataWidth;
  const sessionWidth = metadataWidth - modelWidth - 3;

  return (
    <Box flexDirection="row">
      <Box flexDirection="column" marginRight={2} width={10} flexShrink={0}>
        <Text>
          {" "}
          <Text backgroundColor={CLI_THEME.logo}>{"        "}</Text>
          {" "}
        </Text>
        <Text>
          <Text backgroundColor={CLI_THEME.logo}>{"   "}</Text>
          <Text backgroundColor={CLI_THEME.logoEye}>{" "}</Text>
          <Text backgroundColor={CLI_THEME.logo}>{"  "}</Text>
          <Text backgroundColor={CLI_THEME.logoEye}>{" "}</Text>
          <Text backgroundColor={CLI_THEME.logo}>{"   "}</Text>
        </Text>
        <Text backgroundColor={CLI_THEME.logo}>{"          "}</Text>
      </Box>

      <Box flexDirection="column" flexGrow={1} flexShrink={1} minWidth={0}>
        <Text wrap="truncate">{title}</Text>
        <Text wrap="truncate">
          <Text>{fitTerminalLine(model, modelWidth)}</Text>
          {think && <Text color={CLI_THEME.accent}>{think}</Text>}
          {session && <Text color={CLI_THEME.hint}>{" · " + fitTerminalLine(session, sessionWidth)}</Text>}
        </Text>
        <Text color={CLI_THEME.hint} wrap="truncate">
          {fitWorkspacePath(shortCwd || cwd, width - 12)}
        </Text>
      </Box>
    </Box>
  );
}

interface CompactBannerProps {
  version: string;
  cwd: string;
  modelName?: string;
  updateAvailable?: boolean;
}

export function CompactBanner({
  version,
  cwd,
  modelName,
  updateAvailable,
}: CompactBannerProps): React.ReactElement {
  const label = modelName || shortenHomePath(cwd) || cwd;

  return (
    <Text wrap="truncate">
      <Text bold>SlimeBot CLI </Text>
      <Text color={CLI_THEME.secondary}>{version}</Text>
      {updateAvailable && <Text color={CLI_THEME.warning}> [new]</Text>}
      {label && <Text color={CLI_THEME.hint}>{` · ${label}`}</Text>}
    </Text>
  );
}
