import type { APIClient } from "../api/client.js";
import type { AppAction } from "../types.js";
import { formatTimestamp } from "../utils/format.js";

export type WorkspaceConsoleApi = Pick<APIClient, "listCheckpoints">;

interface WorkspaceConsoleControllerOptions {
  api: WorkspaceConsoleApi;
  dispatch: (action: AppAction) => void;
  appendSystem: (content: string) => void;
  getSessionId: () => string;
}

/** Checkpoint command orchestration outside the root Ink component. */
export function createWorkspaceConsoleController(options: WorkspaceConsoleControllerOptions) {
  const {
    api, dispatch, appendSystem, getSessionId,
  } = options;

  const handleCheckpointCommand = async (input: string) => {
    const sessionId = getSessionId();
    if (!sessionId) {
      appendSystem("Create or open a session first.");
      return;
    }
    if (input === "list") {
      try {
        const list = await api.listCheckpoints(sessionId);
        if (list.length === 0) {
          appendSystem("No file checkpoints recorded for this session.");
          return;
        }
        appendSystem(list.map(checkpoint =>
          `${checkpoint.id.slice(0, 8)} · ${checkpoint.kind} · ${checkpoint.fileCount} file(s) · ${formatTimestamp(checkpoint.createdAt)}`,
        ).join("\n"));
      } catch (error) {
        appendSystem(`Failed to list checkpoints: ${(error as Error).message}`);
      }
      return;
    }
    dispatch({ type: "SET_VIEW", view: "checkpoint" });
  };

  return { handleCheckpointCommand };
}
