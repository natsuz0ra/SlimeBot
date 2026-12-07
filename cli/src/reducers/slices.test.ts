import assert from "node:assert/strict";
import test from "node:test";

import { createInitialState, reducer } from "../reducer.js";
import { chatReducer } from "./chatReducer.js";
import { consoleReducer } from "./consoleReducer.js";
import { navigationReducer } from "./navigationReducer.js";
import { settingsReducer } from "./settingsReducer.js";

function initialState() {
  return createInitialState("http://localhost", "token", "C:/repo", "1.37.0");
}

test("feature slices decline actions owned by another domain", () => {
  const state = initialState();
  assert.equal(navigationReducer(state, { type: "STREAM_START" }), null);
  assert.equal(settingsReducer(state, { type: "SET_MENU", kind: "help", title: "Help", items: [], hint: "" }), null);
  assert.equal(consoleReducer(state, { type: "SET_MODEL", modelId: "model", modelName: "Model" }), null);
  assert.equal(chatReducer(state, { type: "SET_UPDATE_STATE", loading: true }), null);
});

test("root reducer composes navigation, settings, console, and chat without changing their behavior", () => {
  let state = reducer(initialState(), { type: "SET_MENU", kind: "help", title: "Help", items: [], hint: "" });
  assert.equal(state.view, "menu");

  state = reducer(state, { type: "SET_MODEL", modelId: "model-1", modelName: "Model" });
  assert.equal(state.modelId, "model-1");

  state = reducer(state, { type: "SET_UPDATE_STATE", loading: true });
  assert.equal(state.updateLoading, true);

  state = reducer(state, { type: "STREAM_START", startedAt: 1000 });
  assert.equal(state.streaming, true);
  assert.equal(state.turnStartedAt, 1000);
});

test("root reducer preserves state for an unknown action", () => {
  const state = initialState();
  assert.equal(reducer(state, { type: "FUTURE_ACTION" } as never), state);
});

test("live user messages acknowledge the optimistic row and retain same-text submissions from other clients", () => {
  let state = reducer(initialState(), {
    type: "APPEND_ENTRY", entry: { kind: "user", content: "hello", clientSubmissionId: "local" },
  });
  const persisted = { type: "USER_MESSAGE" as const, content: "hello", createdAt: "2026-04-29T01:00:00Z" };
  state = reducer(state, { ...persisted, submissionId: "remote", messageId: "user-1" });
  state = reducer(state, { ...persisted, submissionId: "local", messageId: "user-2" });
  assert.deepEqual(state.timeline.map(item => item.messageId), ["user-1", "user-2"]);
  assert.equal(reducer(state, { ...persisted, submissionId: "remote", messageId: "user-1" }), state);
});

test("replayed start replaces a disconnected partial reply and plan decisions only clear their own confirmation", () => {
  const start = { type: "STREAM_START" as const, turnId: "turn-1", startedAt: 1000 };
  let state = reducer(initialState(), { type: "USER_MESSAGE", messageId: "user-1", content: "hello", createdAt: "" });
  state = reducer(state, start);
  state = reducer(state, { type: "STREAM_CHUNK", chunk: "partial" });
  assert.equal(reducer(state, start), state);
  state = reducer(state, { type: "SOCKET_DISCONNECTED" });
  state = reducer(state, start);
  state = reducer(state, { type: "STREAM_CHUNK", chunk: "partial and complete" });
  state = reducer(state, { type: "STREAM_DONE", error: null });
  assert.deepEqual(state.timeline.map(item => item.content), ["hello", "partial and complete"]);

  state = reducer(state, { type: "SET_PLAN_CONFIRMATION", planId: "plan-2", content: "Plan" });
  assert.equal(reducer(state, { type: "CLEAR_PLAN_CONFIRMATION", planId: "plan-1" }), state);
  state = reducer(state, { type: "CLEAR_PLAN_CONFIRMATION", planId: "plan-2" });
  assert.equal(state.view, "chat");
  assert.equal(state.pendingPlanId, "");
});
