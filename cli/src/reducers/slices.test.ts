import assert from "node:assert/strict";
import test from "node:test";

import { createInitialState, reducer } from "../reducer.js";
import { chatReducer } from "./chatReducer.js";
import { consoleReducer } from "./consoleReducer.js";
import { navigationReducer } from "./navigationReducer.js";
import { settingsReducer } from "./settingsReducer.js";
import type { AppAction } from "../types.js";

function initialState() {
  return createInitialState("http://localhost", "token", "C:/repo", "1.37.0");
}

test("MCP warnings survive turn completion outside the timeline and clear for the next turn", () => {
  const warnings = [{ configId: "docs", serverName: "Docs", error: "connection closed" }];
  const event = { type: "MCP_WARNING", warnings } as const;
  const idle = initialState();
  assert.equal(reducer(idle, event), idle);
  const started = reducer(idle, { type: "STREAM_START", turnId: "turn-1" });
  const noticed = reducer(started, event);
  assert.deepEqual(noticed.mcpWarnings, warnings);
  assert.equal(noticed.timeline, started.timeline);
  const streamed = reducer(noticed, { type: "STREAM_CHUNK", chunk: "Done." });
  const done = reducer(streamed, { type: "STREAM_DONE", error: null });
  assert.deepEqual(done.mcpWarnings, warnings);
  assert.deepEqual(done.timeline.map(entry => entry.content), ["Done."]);
  assert.deepEqual(reducer(done, { type: "STREAM_START", turnId: "turn-2" }).mcpWarnings, []);
  assert.deepEqual(reducer(done, { type: "RESET_SESSION" }).mcpWarnings, []);
});

test("model retries show only during an active turn and clear on resumed output or stop", () => {
  const retry = { attempt: 2, maxAttempts: 5, delayMs: 2000, reason: "HTTP 429 Rate Limit" };
  const event = { type: "MODEL_RETRY", retry } as const;
  const idle = initialState();
  const streaming = reducer(idle, { type: "STREAM_START", turnId: "turn-1" });
  const waiting = reducer(streaming, event);
  assert.equal(reducer(idle, event), idle);
  assert.deepEqual(waiting.modelRetries, [retry]);

  const clearActions: AppAction[] = [
    { type: "STREAM_START", turnId: "turn-1" },
    { type: "STREAM_CHUNK", chunk: "resumed" },
    { type: "THINKING_START" },
    { type: "THINKING_CHUNK", chunk: "resumed" },
    { type: "FLUSH_AND_WAIT" },
    { type: "STREAM_STOPPING" },
    { type: "STREAM_DONE", error: null },
    { type: "SOCKET_DISCONNECTED" },
  ];
  for (const action of clearActions) {
    assert.deepEqual(reducer(waiting, action).modelRetries, [], action.type);
  }
});

const rollback = {
  attempt: 1, maxAttempts: 5, delayMs: 1000, reason: "Connection closed early",
  resetStream: true, discardTextUtf16: 3, discardThinking: true,
};

for (const priorRound of [false, true]) {
  test(`rolls back main text and thinking ${priorRound ? "after a completed tool" : "in the first step"}`, () => {
    let state = reducer(initialState(), { type: "APPEND_ENTRY", entry: { kind: "thinking", content: "prior turn", thinkingDone: true } });
    const apply = (action: AppAction) => { state = reducer(state, action); };
    apply({ type: "STREAM_START" });
    if (priorRound) {
      apply({ type: "THINKING_START" });
      apply({ type: "THINKING_CHUNK", chunk: "keep thought" });
      apply({ type: "THINKING_DONE" });
      apply({ type: "STREAM_CHUNK", chunk: "keep😀" });
      apply({ type: "FLUSH_AND_WAIT" });
      apply({ type: "UPSERT_TOOL_ENTRY", entry: { kind: "tool", toolCallId: "tool", status: "completed", content: "keep result" } });
    }
    const prior = state;
    apply({ type: "THINKING_START" });
    apply({ type: "THINKING_CHUNK", chunk: "failed thought" });
    apply({ type: "THINKING_DONE" });
    apply({ type: "STREAM_CHUNK", chunk: "废😀" });
    const failed = state;
    apply({ type: "MODEL_RETRY", retry: rollback });
    assert.equal(state.liveAssistant, "");
    assert.equal(failed.liveAssistant, "废😀");
    assert.deepEqual(state.timeline, prior.timeline);
    assert.equal(state.turnThoughtDurationMs, prior.turnThoughtDurationMs);
    assert.equal(state.assistantWaiting, true);
    assert.deepEqual(state.modelRetries, [rollback]);
    apply({ type: "STREAM_CHUNK", chunk: "replacement" });
    assert.equal(state.liveAssistant, "replacement");
    assert.deepEqual(state.modelRetries, []);
    apply({ type: "FLUSH_AND_WAIT", preamble: "replacement" });
    apply({ type: "FLUSH_AND_WAIT", preamble: "replacement" });
    assert.equal(state.timeline.filter(entry => entry.kind === "assistant" && entry.content === "replacement").length, 1);
  });
}

test("rolls back text before an open thinking block within the same step", () => {
  let state = reducer(initialState(), { type: "STREAM_START" });
  state = reducer(state, { type: "STREAM_CHUNK", chunk: "废😀" });
  state = reducer(state, { type: "THINKING_START" });
  state = reducer(state, { type: "THINKING_CHUNK", chunk: "failed thought" });
  assert.deepEqual(state.timeline.map(entry => entry.kind), ["assistant", "thinking"]);
  state = reducer(state, { type: "MODEL_RETRY", retry: rollback });
  assert.deepEqual(state.timeline, []);
  assert.equal(state.liveAssistant, "");
});

test("rolls back only the child attempt that is being retried", () => {
  let state = reducer(initialState(), { type: "STREAM_START" });
  const apply = (action: AppAction) => { state = reducer(state, action); };
  const child = { parentToolCallId: "child", subagentRunId: "run" };
  const sibling = { parentToolCallId: "sibling", subagentRunId: "other" };
  for (const scope of [child, sibling]) {
    apply({ type: "UPSERT_TOOL_ENTRY", entry: { kind: "tool", content: "", toolCallId: scope.parentToolCallId, subagentRunId: scope.subagentRunId } });
    apply({ type: "THINKING_START", ...scope });
    apply({ type: "THINKING_CHUNK", ...scope, chunk: "earlier thought" });
    apply({ type: "THINKING_DONE", ...scope });
    apply({ type: "APPEND_SUBAGENT_STREAM", ...scope, content: "keep😀" });
  }
  const prior = state.timeline;
  apply({ type: "THINKING_START", ...child });
  apply({ type: "THINKING_CHUNK", ...child, chunk: "failed thought" });
  apply({ type: "THINKING_DONE", ...child });
  apply({ type: "APPEND_SUBAGENT_STREAM", ...child, content: "废😀" });
  apply({ type: "MODEL_RETRY", retry: { ...rollback, ...child } });
  assert.deepEqual(state.timeline, prior);
  apply({ type: "MODEL_RETRY", retry: { attempt: 1, maxAttempts: 5, delayMs: 1000, reason: "Rate limit", ...sibling } });
  assert.deepEqual(state.modelRetries.map(retry => retry.subagentRunId), ["run", "other"]);
  apply({ type: "APPEND_SUBAGENT_STREAM", ...sibling, content: "parallel" });
  assert.deepEqual(state.modelRetries.map(retry => retry.subagentRunId), ["run"]);
  apply({ type: "APPEND_SUBAGENT_STREAM", ...child, content: "replacement" });
  assert.deepEqual(state.modelRetries, []);
  assert.equal(state.timeline[0]?.subagentStream, "keep😀replacement");
  assert.equal(state.timeline[1]?.subagentStream, "keep😀parallel");
});

test("feature slices decline actions owned by another domain", () => {
  const state = initialState();
  assert.equal(navigationReducer(state, { type: "STREAM_START" }), null);
  assert.equal(settingsReducer(state, { type: "SET_MENU", kind: "help", title: "Help", items: [], hint: "" }), null);
  assert.equal(consoleReducer(state, { type: "SET_MODEL", modelId: "model", modelName: "Model" }), null);
  assert.equal(chatReducer(state, { type: "SET_UPDATE_STATE", loading: true }, 0, () => 0), null);
});

test("chat replay keeps local timing separate from server turn timestamps", () => {
  const replay = () => {
    const random = () => 0;
    const started = chatReducer(initialState(), { type: "STREAM_START", startedAt: 100 }, 1000, random)!;
    const streaming = chatReducer(started, { type: "STREAM_CHUNK", chunk: "Text" }, 1250, random)!;
    return chatReducer(streaming, { type: "STREAM_DONE", error: null, finishedAt: 900 }, 1750, random)!;
  };
  const done = replay();
  assert.deepEqual(done, replay());
  assert.equal(done.timeline[0]?.durationMs, 800);
  assert.equal(done.timeline[0]?.metrics?.ttftMs, 250);
  assert.equal(done.timeline[0]?.metrics?.generationMs, 500);
  assert.equal(done.timeline[0]?.createdAt, new Date(900).toISOString());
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
