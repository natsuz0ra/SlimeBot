import { useEffect, useState } from "react";
import type { APIClient } from "../api/client.js";
import { findFileMention } from "../../../shared/chat-protocol/fileMentions.js";

export function useFileMentions(api: APIClient, value: string, sessionId: string, directory: string, enabled: boolean) {
  const [caret, setCaret] = useState(0);
  const [dismissed, setDismissed] = useState(false);
  const [activeIndex, setActiveIndex] = useState(0);
  const [result, setResult] = useState<{ key: string; files: string[]; error?: boolean }>();
  const mention = enabled && !dismissed ? findFileMention(value, caret) : undefined;
  const query = mention?.query;
  const key = JSON.stringify([sessionId, directory, query]);

  useEffect(() => { setDismissed(false); }, [value, caret, sessionId, directory]);

  useEffect(() => {
    setActiveIndex(0);
    setResult(undefined);
    if (query === undefined) return;
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      try {
        const files = await api.searchWorkspaceFiles(sessionId, directory, query, controller.signal);
        if (!controller.signal.aborted) setResult({ key, files });
      } catch {
        if (!controller.signal.aborted) setResult({ key, files: [], error: true });
      }
    }, 160);
    return () => { clearTimeout(timer); controller.abort(); };
  }, [api, sessionId, directory, query, key]);

  const current = result?.key === key ? result : undefined;
  const files = current?.files ?? [];
  const selected = Math.min(activeIndex, Math.max(0, files.length - 1));
  return {
    mention, files, selected, setCaret, loading: !current, error: Boolean(current?.error),
    dismiss: () => setDismissed(true),
    move: (direction: number) => setActiveIndex(current => (current + direction + files.length) % files.length),
  };
}
