import assert from "node:assert/strict";
import test from "node:test";

import { createInitialState, reducer } from "../reducer.js";
import type { AppAction } from "../types.js";
import { createWorkspaceConsoleController } from "./workspaceConsole.js";

test("workspace console lists checkpoints or opens the interactive checkpoint view", async () => {
  let state = createInitialState("http://localhost", "token", "C:/repo", "1.37.0");
  const messages: string[] = [];
  const controller = createWorkspaceConsoleController({
    api: {
      listCheckpoints: async () => [{
        id: "checkpoint-123456", createdAt: "2026-01-01T00:00:00Z", kind: "turn", fileCount: 2,
      }],
    },
    dispatch: (action: AppAction) => { state = reducer(state, action); },
    appendSystem: message => messages.push(message),
    getSessionId: () => "session-1",
  });

  await controller.handleCheckpointCommand("list");
  assert.match(messages[0] || "", /checkpoi · turn · 2 file\(s\)/);
  await controller.handleCheckpointCommand("");
  assert.equal(state.view, "checkpoint");
});
