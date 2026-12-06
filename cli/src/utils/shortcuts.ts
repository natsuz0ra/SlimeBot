import type { Key } from "ink";

export function formatControlKey(letter: string, platform: NodeJS.Platform = process.platform): string {
  return `${platform === "darwin" ? "^" : "Ctrl+"}${letter.toUpperCase()}`;
}

export function getCliShortcuts(platform: NodeJS.Platform = process.platform) {
  return {
    help: "/help",
    sessions: "/session",
    file: "@file",
    tools: formatControlKey("o", platform),
    thinking: formatControlKey("t", platform),
    compact: formatControlKey("k", platform),
    plan: "Shift+Tab",
    scroll: "PgUp/PgDn",
    altScroll: platform === "darwin" ? "⌥↑/↓" : "Alt+↑/↓",
    newline: "Shift+Enter",
    cancel: "Esc",
    save: formatControlKey("s", platform),
    toggle: formatControlKey("e", platform),
  };
}

export const cliShortcuts = getCliShortcuts();

export function rawControlLetter(input: string): string {
  if (input.length !== 1) return "";
  const code = input.charCodeAt(0);
  return code >= 1 && code <= 26 ? String.fromCharCode(code + 96) : "";
}

export function isCtrlKey(input: string, key: Pick<Key, "ctrl" | "meta">, letter: string): boolean {
  if (!input || key.meta) return false;
  const normalized = letter.toLowerCase();
  return rawControlLetter(input) === normalized || (key.ctrl && input.toLowerCase() === normalized);
}

export function getChatShortcutAction(input: string, key: Pick<Key, "ctrl" | "meta">) {
  if (isCtrlKey(input, key, "o")) return "TOGGLE_TOOL_OUTPUT";
  if (isCtrlKey(input, key, "t")) return "TOGGLE_THINKING";
  if (isCtrlKey(input, key, "k")) return "TOGGLE_COMPACT";
  return undefined;
}
