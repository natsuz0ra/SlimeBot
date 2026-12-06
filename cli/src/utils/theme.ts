/**
 * Unified CLI TUI color tokens designed for both dark and light terminal themes.
 * Avoids hardcoded "white" so foreground text adapts to the host terminal theme.
 */

const accent = "#818cf8";
const secondary = "#94a3b8";
const error = "red";

export const CLI_THEME = {
  /** Indigo brand accent aligned with the Web/Desktop palette. */
  accent,
  user: accent,
  assistant: undefined,
  toolHeader: accent,
  toolDone: secondary,
  toolError: error,
  toolRunning: "yellow",
  /** Softer accent tint for secondary tags and active indicators. */
  accentSoft: "#a5b4fc",
  /** Pixel Slime logo brand purple matching the SlimeBot icon. */
  logo: "#8b5cf6",
  /** Pure white eyes on the pixel Slime logo. */
  logoEye: "#ffffff",
  /** Readable secondary slate for descriptions, metadata, and table labels. */
  secondary,
  /** Balanced slate for footer hints and shortcut legends. */
  hint: "#7c8ba1",
  /** Quiet slate for horizontal rules and panel borders. */
  border: "#475569",
  /** Muted gray for inactive cursors and subtle guides. */
  muted: "gray",
  /** Semantic status colors with high contrast on dark and light backgrounds. */
  success: "green",
  warning: "yellow",
  error,
  /** Distinct warm amber for Plan mode framing. */
  plan: "#f59e0b",
} as const;

const starlight = { fallback: CLI_THEME.accent, wave: ["#6366f1", "#8b5cf6", "#0ea5e9"] } as const;

export const CLI_STATUS_COLORS = {
  waiting: starlight,
  thinking: starlight,
  tool: { fallback: "cyan", wave: ["#0e7490", "#6366f1", "#22b8cf"] },
  planning: { fallback: CLI_THEME.plan, wave: ["#b45309", "#d97706", CLI_THEME.plan] },
  approval: { fallback: CLI_THEME.warning, wave: undefined },
} as const;

export const CLI_SYMBOLS = {
  running: "●",
  success: "✓",
  failure: "✕",
  pending: "?",
  user: "❯",
  assistant: "●",
  border: "│",
} as const;
