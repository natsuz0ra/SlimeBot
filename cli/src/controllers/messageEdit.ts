import type { APIClient } from "../api/client.js";
import type { AppAction, MenuItem, SessionHistoryPayload } from "../types.js";
import { mapHistoryMessages } from "../utils/history.js";

export interface MessageEditTarget {
  sessionId: string;
  messageId: string;
  pages: SessionHistoryPayload[];
}

export async function loadMessageEditItems(
  api: Pick<APIClient, "getSessionMessages">,
  sessionId: string,
  isCurrent: () => boolean,
): Promise<MenuItem[]> {
  const pages: SessionHistoryPayload[] = [];
  let compactedUntilSeq = 0;
  let before: { createdAt: string; seq: number } | undefined;
  while (isCurrent()) {
    const page = await api.getSessionMessages(sessionId, 50, before);
    compactedUntilSeq = Math.max(compactedUntilSeq, page.compactedUntilSeq ?? 0);
    pages.push(page);
    const oldest = page.messages[0];
    if (!page.hasMore || !oldest) break;
    before = { createdAt: oldest.createdAt, seq: oldest.seq ?? 0 };
  }

  return pages.flatMap(page => page.messages)
    .filter(message => message.role === "user" && typeof message.seq === "number" &&
      (compactedUntilSeq <= 0 || message.seq > compactedUntilSeq) &&
      !message.isInterrupted && !message.isStopPlaceholder)
    .sort((left, right) => right.seq! - left.seq!)
    .map(message => ({
      title: `#${message.seq}`,
      desc: message.content.replace(/\s+/g, " ").trim() || "(Empty message)",
      data: { sessionId, messageId: message.id, pages } satisfies MessageEditTarget,
    }));
}

export async function rollbackMessageForEdit(
  api: Pick<APIClient, "rollbackMessage">,
  { sessionId, messageId, pages }: MessageEditTarget,
  apply: (actions: AppAction[]) => void,
): Promise<void> {
  const result = await api.rollbackMessage(sessionId, messageId);
  // Match the server's seq cutoff while retaining the associated history for earlier replies.
  const entries = mapHistoryMessages(
    pages.flatMap(page => page.messages).filter(message => (message.seq ?? 0) < result.seq),
    Object.assign({}, ...pages.map(page => page.toolCallsByAssistantMessageId)),
    Object.assign({}, ...pages.map(page => page.thinkingByAssistantMessageId)),
    pages.flatMap(page => page.teamRuns ?? []),
    pages.flatMap(page => page.teamMemberRuns ?? []),
  );
  apply([
    { type: "LOAD_HISTORY", entries, replace: true },
    { type: "SET_INPUT_WITH_KEY", value: result.content },
    { type: "CLOSE_MENU" },
  ]);
}
