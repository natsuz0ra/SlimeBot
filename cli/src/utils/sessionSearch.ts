export interface CliSessionSearchMatch {
  messageId: string;
  seq: number;
  role: "user" | "assistant";
  snippet: string;
  createdAt: string;
  matchCount: number;
}

export interface CliSessionSearchResult {
  matches: CliSessionSearchMatch[];
  total: number;
}

export function formatSessionSearchResults(
  query: string,
  result: CliSessionSearchResult,
  maxItems = 12,
): string {
  const trimmed = query.trim();
  if (!trimmed) {
    return "Usage: /search <query> (searches messages in the current session)";
  }
  const matches = result.matches ?? [];
  if (matches.length === 0) {
    return `No matches for "${trimmed}" in this session.`;
  }
  const visible = matches.slice(0, maxItems);
  const lines = [
    `Search "${trimmed}": ${result.total} occurrence${result.total === 1 ? "" : "s"} across ${matches.length} message${matches.length === 1 ? "" : "s"}`,
  ];
  visible.forEach((match, idx) => {
    const roleLabel = match.role === "user" ? "You" : "Assistant";
    const snippet = match.snippet.replace(/\s+/g, " ").trim();
    const hits = match.matchCount > 1 ? ` (${match.matchCount} hits)` : "";
    lines.push(`  [${idx + 1}/${matches.length}] ${roleLabel}${hits}: ${snippet}`);
  });
  if (matches.length > visible.length) {
    lines.push(`  ... and ${matches.length - visible.length} more matching message(s). Refine your query to narrow results.`);
  }
  return lines.join("\n");
}
