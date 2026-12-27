import assert from "node:assert/strict";
import { mock, test } from "node:test";
import { APIClient } from "../api/client.js";
import { createInitialState, reducer } from "../reducer.js";
import type { Message, SessionHistoryPayload } from "../types.js";
import { loadMessageEditItems, rollbackMessageForEdit, type MessageEditTarget } from "./messageEdit.js";

function message(id: string, seq: number | undefined, fields: Partial<Message> = {}): Message {
  return { id, seq, sessionId: "session", role: "user", content: id, createdAt: "2026-12-05T12:00:00Z", ...fields };
}

function page(messages: Message[], hasMore = false): SessionHistoryPayload {
  return { messages, hasMore, toolCallsByAssistantMessageId: {}, thinkingByAssistantMessageId: {} };
}

test("edit menu pages through persisted history and filters ineligible messages", async () => {
  const older = message("older", 1);
  const latest = message("latest", 3);
  const getSessionMessages = mock.fn(async (_id: string, _limit: number, before?: { createdAt: string; seq: number }) =>
    before ? page([older]) : page([
      message("assistant", 2, { role: "assistant" }), latest,
      message("interrupted", 4, { isInterrupted: true }), message("placeholder", 5, { isStopPlaceholder: true }),
      message("optimistic", undefined),
    ], true));

  const items = await loadMessageEditItems({ getSessionMessages }, "session", () => true);
  assert.deepEqual(getSessionMessages.mock.calls.map(call => call.arguments), [
    ["session", 50, undefined], ["session", 50, { createdAt: older.createdAt, seq: 2 }],
  ]);
  assert.deepEqual(items.map(item => [item.title, item.desc]), [["#3", "latest"], ["#1", "older"]]);
});

test("successful rollback restores exactly the remaining history and the server's multiline draft", async () => {
  const target: MessageEditTarget = {
    sessionId: "session", messageId: "target",
    pages: [page([message("target", 3), message("later", 4)]), page([
      message("earlier user", 1), message("earlier reply", 2, { role: "assistant" }),
    ])],
  };
  const draft = '  Server text\n\n@"docs/file name.md"';
  const rollbackMessage = mock.fn(async (_sessionId: string, _messageId: string) => ({ messageId: "target", content: draft, seq: 3 }));
  const initial = createInitialState("http://localhost", "token", ".", "2.1.0");
  let state = { ...initial, view: "menu" as const, menuKind: "edit-message" as const, inputValue: "old draft" } as typeof initial;
  await rollbackMessageForEdit({ rollbackMessage }, target, actions => { state = actions.reduce(reducer, state); });

  assert.deepEqual(rollbackMessage.mock.calls[0]?.arguments, ["session", "target"]);
  assert.deepEqual(state.timeline, [
    { kind: "user", content: "earlier user", messageId: "earlier user", createdAt: "2026-12-05T12:00:00Z" },
    { kind: "assistant", content: "earlier reply", messageId: "earlier reply", createdAt: "2026-12-05T12:00:00Z" },
  ]);
  assert.equal(state.inputValue, draft);
  assert.equal(state.inputKey, initial.inputKey + 1);
  assert.equal(state.view, "chat");
});

test("edit menu keeps messages after the compaction boundary eligible for rollback", async () => {
  const older = page([message("older", 1)]);
  const latest = {
    ...page([message("covered", 2), message("latest", 3)], true),
    compactedUntilSeq: 2,
  };
  const getSessionMessages = mock.fn(async (_id: string, _limit: number, before?: { createdAt: string; seq: number }) =>
    before ? older : latest);
  const items = await loadMessageEditItems({ getSessionMessages }, "session", () => true);
  assert.deepEqual(items.map(item => item.title), ["#3"]);
  assert.deepEqual((items[0]?.data as MessageEditTarget).pages, [latest, older]);
  assert.equal(getSessionMessages.mock.callCount(), 2);
});

test("rollback sends an encoded POST and applies no local changes on 409 or 400", async (t) => {
  const api = new APIClient("http://localhost", "token");
  const target = { sessionId: "session /", messageId: "message ?", pages: [] };
  const apply = mock.fn();
  const conflict = "A turn is running for this session.";
  const badRequest = "Message platform sessions cannot be rolled back.";
  const fetch = t.mock.method(globalThis, "fetch", async () => new Response(JSON.stringify({ error: conflict }), { status: 409 }));

  await assert.rejects(rollbackMessageForEdit(api, target, apply), /409.*A turn is running/);
  assert.equal(fetch.mock.calls[0]?.arguments[0], "http://localhost/api/sessions/session%20%2F/messages/message%20%3F/rollback");
  assert.equal(fetch.mock.calls[0]?.arguments[1]?.method, "POST");
  fetch.mock.mockImplementation(async () => new Response(JSON.stringify({ error: badRequest }), { status: 400 }));
  await assert.rejects(rollbackMessageForEdit(api, target, apply), /400.*Message platform sessions/);
  assert.equal(apply.mock.callCount(), 0);
});
