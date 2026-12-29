/**
 * Terminal helpers.
 */

import { stringWidth } from "./stringWidth.js";
import { homedir } from "node:os";
import { CLI_SYMBOLS, CLI_THEME } from "./theme.js";

export function shortenHomePath(dir: string): string {
  const trimmed = (dir || "").trim();
  if (!trimmed) return "";
  const home = homedir();
  if (!home) return trimmed;
  const normalizedHome = home.replace(/[\\/]+$/, "");
  if (trimmed === normalizedHome) return "~";
  if (trimmed.startsWith(`${normalizedHome}/`) || trimmed.startsWith(`${normalizedHome}\\`)) {
    return `~${trimmed.slice(normalizedHome.length)}`;
  }
  return trimmed;
}

export function fitWorkspacePath(path: string, width: number): string {
  if (width < 1) return "";
  if (stringWidth(path) <= width) return path;
  let tail = "";
  for (const char of [...path].reverse()) {
    if (stringWidth(char + tail) > width - 1) break;
    tail = char + tail;
  }
  return "…" + tail;
}

export function terminalWorkspaceHeight(rows: number): number {
  // The banner, spacer and two separators each use one row.
  return Math.max(6, rows - 4);
}

/** Clear screen and move cursor to top-left */
export function clearScreen(): void {
  process.stdout.write("\x1b[2J\x1b[3J\x1b[H");
}

/** Terminal width (default 80) */
export function terminalWidth(): number {
  return process.stdout.columns || 80;
}

/** Strip ANSI escapes for approximate visible width */
export function stripAnsi(str: string): string {
  // eslint-disable-next-line no-control-regex
  return str.replace(/\x1b\[[0-9;]*[a-zA-Z]/g, "");
}

export function trimLeadingBlankLines(lines: string[]): string[] {
  const firstVisible = lines.findIndex(line => stripAnsi(line).trim() !== "");
  return firstVisible < 0 ? [""] : lines.slice(firstVisible);
}

/** Set terminal title (OSC sequence) */
export function setTerminalTitle(title: string): void {
  if (!process.stdout.isTTY) return;
  process.stdout.write(`\x1b]2;${title}\x07`);
}

export const DOT = CLI_SYMBOLS.running;
export const CLI_ACCENT_COLOR = CLI_THEME.accent;
