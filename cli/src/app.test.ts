import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { PassThrough } from "node:stream";
import { setTimeout as delay } from "node:timers/promises";
import React from "react";
import { forceRedraw, renderSync, type Key } from "ink";
import stripAnsi from "strip-ansi";
import { APIClient } from "./api/client.js";
import { CLISocket, type WSHandlers } from "./ws/socket.js";
import { App, formatModelLine, getChatFooterHint, handleChatShortcut, timelineWindowRows } from "./app";
import { getSessionPromptHistory, mapHistoryMessages } from "./utils/history";
import type { Message, SessionHistoryPayload, ThinkingHistoryItem, ToolCallHistoryItem } from "./types";

test("formatModelLine uses the configured provider name", () => {
  assert.equal(formatModelLine({ providerName: " DeepSeek ", provider: "openai", model: "deepseek-v4.1-flash" }), "DeepSeek · deepseek-v4.1-flash");
});

test("formatModelLine falls back to the provider type", () => {
  assert.equal(formatModelLine({ provider: "openai", model: "deepseek-v4.1-flash" }), "openai · deepseek-v4.1-flash");
});

test("formatModelLine shows the model alone when there is no provider", () => {
  assert.equal(formatModelLine({ providerName: " ", provider: "", model: "deepseek-v4.1-flash" }), "deepseek-v4.1-flash");
  assert.equal(formatModelLine({ provider: "openai", model: " " }), "(none)");
});

test("timelineWindowRows keeps about two screens and grows with revealed rows", () => {
  assert.equal(timelineWindowRows(40, 0), 80);
  assert.equal(timelineWindowRows(10, 0), 24, "short terminals still get a usable window");
  assert.equal(timelineWindowRows(40, 36), 116);
  assert.equal(timelineWindowRows(40, -5), 80, "negative deltas never shrink the default window");
});

test("mapHistoryMessages inserts tool calls after assistant messages in timeline order", () => {
  const messages: Message[] = [
    {
      id: "u1",
      sessionId: "s1",
      role: "user",
      content: "hello",
      seq: 1,
      createdAt: "2026-01-01T00:00:00Z",
    },
    {
      id: "a1",
      sessionId: "s1",
      role: "assistant",
      content: "running tool",
      seq: 2,
      createdAt: "2026-01-01T00:00:01Z",
    },
    {
      id: "a-stop",
      sessionId: "s1",
      role: "assistant",
      content: "placeholder",
      seq: 3,
      isStopPlaceholder: true,
      createdAt: "2026-01-01T00:00:02Z",
    },
  ];

  const toolCallsByMsgId: Record<string, ToolCallHistoryItem[]> = {
    a1: [
      {
        toolCallId: "tc1",
        toolName: "web_search",
        command: "search",
        params: { q: "hello" },
        status: "completed",
        requiresApproval: false,
        output: "result",
        startedAt: "2026-01-01T00:00:01Z",
        finishedAt: "2026-01-01T00:00:02Z",
      },
    ],
  };

  const entries = mapHistoryMessages(messages, toolCallsByMsgId);

  assert.deepEqual(entries, [
    { kind: "user", content: "hello", messageId: "u1", createdAt: "2026-01-01T00:00:00Z" },
    {
      kind: "tool",
      content: "result",
      createdAt: "2026-01-01T00:00:01Z",
      toolCallId: "tc1",
      toolName: "web_search",
      command: "search",
      params: { q: "hello" },
      status: "completed",
      output: "result",
      error: undefined,
      metadata: undefined,
    },
    { kind: "assistant", content: "running tool", messageId: "a1", createdAt: "2026-01-01T00:00:01Z" },
  ]);
});

test("mapHistoryMessages restores only explicit Agent Team history", () => {
  const messages: Message[] = [{
    id: "a1", sessionId: "s1", role: "assistant", content: "done", seq: 1, createdAt: "2026-07-29T00:00:05Z",
  }];
  const entries = mapHistoryMessages(messages, {}, {}, [{
    id: "team-1", sessionId: "s1", requestId: "request-1", assistantMessageId: "a1", status: "succeeded",
    maxMembers: 8, maxParallel: 4, startedAt: "2026-07-29T00:00:00Z", finishedAt: "2026-07-29T00:00:04Z",
  }], [{
    id: "member-1", teamRunId: "team-1", toolCallId: "tool-1", title: "Research", task: "Inspect", status: "succeeded",
    createdAt: "2026-07-29T00:00:01Z", finishedAt: "2026-07-29T00:00:03Z",
  }]);

  assert.equal(entries.filter((entry) => entry.kind === "team").length, 1);
  assert.equal(entries.find((entry) => entry.kind === "team")?.teamRun?.members[0]?.id, "member-1");
  assert.equal(mapHistoryMessages(messages, {}, {}).some((entry) => entry.kind === "team"), false);
});

test("getChatFooterHint shows shared controls for streaming and idle chat on each platform", () => {
  for (const platform of ["win32", "linux", "darwin"] as const) {
    const prefix = platform === "darwin" ? "^" : "Ctrl+";
    const idle = getChatFooterHint(false, "standard", 108, false, platform);
    const busy = getChatFooterHint(false, "auto_review", 108, true, platform);
    for (const key of ["O", "K", "T"]) {
      assert.ok(idle.includes(prefix + key));
      assert.ok(busy.includes(prefix + key));
    }
    assert.match(idle, /Shift\+Tab plan.*Esc clear/);
    assert.match(busy, /Type to steer.*Shift\+Tab mode.*Esc stop/);
    if (platform !== "darwin") assert.doesNotMatch(busy + idle, /\^[OKT]/);
  }
});

// Memory console behavior is covered by controllers/memoryConsole.test.ts.


test("Agent Team command opens a dedicated compact detail view", () => {
  const source = readFileSync(new URL("./app.tsx", import.meta.url), "utf-8");

  assert.match(source, /openTeamDetail:\s*\(\)\s*=>\s*dispatch\(\{\s*type:\s*"OPEN_TEAM_DETAIL"/);
  assert.match(source, /<TeamView/);
  assert.match(source, /teamRunCursor/);
  assert.match(source, /teamMemberCursor/);
  assert.match(source, /←\/→ Team · ↑\/↓ member · Esc back/);
});

test("app footer operation hints use the shared slate hint color", () => {
  const source = readFileSync(new URL("./app.tsx", import.meta.url), "utf8");

  assert.doesNotMatch(source, /color="gray" dimColor/);
});

test("MCP tools return and refresh shortcuts appear only in the app footer", () => {
  const app = readFileSync(new URL("./app.tsx", import.meta.url), "utf8");
  const view = readFileSync(new URL("./components/MCPToolsView.tsx", import.meta.url), "utf8");

  assert.match(app, /state\.view === "mcp-tools" && \(\s*<Text color=\{CLI_HINT_COLOR\} wrap="truncate">\s*Esc return · R refresh/);
  assert.doesNotMatch(view, /Esc return · R refresh/);
});

test("sandbox menu persists CLI-specific sandbox settings", () => {
  const source = readFileSync(new URL("./app.tsx", import.meta.url), "utf8");

  assert.match(source, /updateSettings\(\{ cliSandboxMode: action\.mode \}\)/);
  assert.match(source, /updateSettings\(\{ cliSandboxNetworkEnabled: action\.enabled \}\)/);
  assert.doesNotMatch(source, /updateSettings\(\{ sandboxMode: action\.mode \}\)/);
  assert.doesNotMatch(source, /updateSettings\(\{ sandboxNetworkEnabled: action\.enabled \}\)/);
});

test("CLI entry lets the app handle Ctrl+C shortcuts", () => {
  const source = readFileSync(new URL("./index.tsx", import.meta.url), "utf8");

  assert.match(source, /exitOnCtrlC:\s*false/);
});

test("CLI release bundle opts runtime dependencies back into tsup bundling", () => {
  const source = readFileSync(new URL("../tsup.config.ts", import.meta.url), "utf8");

  assert.match(source, /noExternal:\s*\[/);
  assert.match(source, /shims:\s*true/);
  assert.match(source, /__slimebotCreateRequire\(import\.meta\.url\)/);
  assert.match(source, /@slimebot\\\/color-diff-native/);
  assert.match(source, /external:\s*\[\s*["']@slimebot\/color-diff-native["']\s*\]/);
  assert.match(source, /options\.alias\s*=\s*\{/);
  assert.match(source, /["']react["']:\s*resolve\(__dirname,\s*["']node_modules\/react\/index\.js["']\)/);
  assert.match(source, /["']react\/jsx-runtime["']:\s*resolve\(__dirname,\s*["']node_modules\/react\/jsx-runtime\.js["']\)/);
  assert.match(source, /["']react\/compiler-runtime["']:\s*resolve\(__dirname,\s*["']node_modules\/react\/compiler-runtime\.js["']\)/);
  assert.match(source, /["']react-reconciler["']:\s*resolve\(__dirname,\s*["']node_modules\/react-reconciler\/index\.js["']\)/);
  assert.match(source, /["']react-reconciler\/constants\.js["']:\s*resolve\(__dirname,\s*["']node_modules\/react-reconciler\/constants\.js["']\)/);
});

test("release packaging fails when CLI bundle still imports runtime packages", () => {
  const source = readFileSync(new URL("../../scripts/package-release.sh", import.meta.url), "utf8");

  assert.match(source, /assert_cli_bundle_self_contained/);
  assert.match(source, /grep -Fq/);
  assert.match(source, /react\/jsx-runtime/);
  assert.match(source, /packages\/ink\/node_modules\/react/);
  assert.match(source, /react_module_count/);
  assert.match(source, /"node_modules\/react\/index\.js"\(exports, module\)/);
  assert.match(source, /assert_cli_bundle_self_contained "cli\/dist\/index\.js"/);
});

test("session redraw uses Ink frame reset instead of raw terminal clearing", () => {
  const source = readFileSync(new URL("./app.tsx", import.meta.url), "utf8");

  assert.match(source, /forceRedraw\(stdout,\s*\{\s*clearScrollback:\s*true\s*\}\)/);
  assert.match(source, /forceRedraw\(stdout,\s*\{\s*clearScrollback:\s*true\s*\}\)[\s\S]*clearScreen\(\)/);
  assert.doesNotMatch(source, /const clearScreenDeferred = useCallback/);
});

test("app passes update availability to the banner", () => {
  const source = readFileSync(new URL("./app.tsx", import.meta.url), "utf8");

  assert.match(source, /updateAvailable=\{Boolean\(state\.updateCheck\?\.updateAvailable\)\}/);
});

test("internal Ink forceRedraw keeps scrollback optional", () => {
  const inkSource = readFileSync(new URL("../packages/ink/src/ink/ink.tsx", import.meta.url), "utf8");
  const rootSource = readFileSync(new URL("../packages/ink/src/ink/root.ts", import.meta.url), "utf8");

  assert.match(inkSource, /export type ForceRedrawOptions = \{\s*clearScrollback\?: boolean\s*\}/);
  assert.match(inkSource, /options\.clearScrollback \? clearTerminal : ERASE_SCREEN \+ CURSOR_HOME/);
  assert.match(rootSource, /options: ForceRedrawOptions = \{\}/);
  assert.match(rootSource, /instance\.forceRedraw\(options\)/);
});

test("mapHistoryMessages preserves parentToolCallId for nested tool calls", () => {
  const messages: Message[] = [
    {
      id: "a1",
      sessionId: "s1",
      role: "assistant",
      content: "done",
      seq: 1,
      createdAt: "2026-01-01T00:00:01Z",
    },
  ];
  const toolCallsByMsgId: Record<string, ToolCallHistoryItem[]> = {
    a1: [
      {
        toolCallId: "parent",
        toolName: "run_subagent",
        command: "delegate",
        params: { task: "x" },
        status: "completed",
        requiresApproval: false,
        output: "ok",
        startedAt: "2026-01-01T00:00:00Z",
      },
      {
        toolCallId: "child",
        toolName: "web_search",
        command: "search",
        params: { q: "y" },
        status: "completed",
        requiresApproval: false,
        parentToolCallId: "parent",
        subagentRunId: "run-1",
        output: "hits",
        startedAt: "2026-01-01T00:00:01Z",
      },
    ],
  };
  const entries = mapHistoryMessages(messages, toolCallsByMsgId);
  const child = entries.find((e) => e.kind === "tool" && e.toolCallId === "child");
  assert.ok(child && child.kind === "tool");
  assert.equal(child.parentToolCallId, "parent");
  assert.equal(child.subagentRunId, "run-1");
});

test("mapHistoryMessages restores run_subagent title from history params", () => {
  const messages: Message[] = [
    {
      id: "a1",
      sessionId: "s1",
      role: "assistant",
      content: "done",
      seq: 1,
      createdAt: "2026-01-01T00:00:01Z",
    },
  ];
  const toolCallsByMsgId: Record<string, ToolCallHistoryItem[]> = {
    a1: [
      {
        toolCallId: "parent",
        toolName: "run_subagent",
        command: "delegate",
        params: { title: "Inspect UI cards", task: "Inspect UI cards and report exact files" },
        status: "completed",
        requiresApproval: false,
        output: "ok",
        startedAt: "2026-01-01T00:00:00Z",
      },
    ],
  };

  const entries = mapHistoryMessages(messages, toolCallsByMsgId);
  const parent = entries.find((e) => e.kind === "tool" && e.toolCallId === "parent");

  assert.ok(parent && parent.kind === "tool");
  assert.equal(parent.subagentTitle, "Inspect UI cards");
  assert.equal(parent.subagentTask, "Inspect UI cards and report exact files");
});

test("mapHistoryMessages marks interrupted open subagent tool history as error", () => {
  const messages: Message[] = [
    {
      id: "a1",
      sessionId: "s1",
      role: "assistant",
      content: "<!-- TOOL_CALL:parent -->",
      seq: 1,
      isInterrupted: true,
      createdAt: "2026-01-01T00:00:01Z",
    },
  ];
  const toolCallsByMsgId: Record<string, ToolCallHistoryItem[]> = {
    a1: [
      {
        toolCallId: "parent",
        toolName: "run_subagent",
        command: "delegate",
        params: { task: "x" },
        status: "executing",
        requiresApproval: false,
        startedAt: "2026-01-01T00:00:00Z",
      },
    ],
  };

  const entries = mapHistoryMessages(messages, toolCallsByMsgId);
  const parent = entries.find((e) => e.kind === "tool" && e.toolCallId === "parent");

  assert.ok(parent && parent.kind === "tool");
  assert.equal(parent.status, "error");
  assert.equal(parent.error, "Execution cancelled.");
});

test("mapHistoryMessages closes interrupted streaming subagent thinking history", () => {
  const messages: Message[] = [
    {
      id: "a1",
      sessionId: "s1",
      role: "assistant",
      content: "<!-- TOOL_CALL:parent -->",
      seq: 1,
      isInterrupted: true,
      createdAt: "2026-01-01T00:00:01Z",
    },
  ];
  const toolCallsByMsgId: Record<string, ToolCallHistoryItem[]> = {
    a1: [
      {
        toolCallId: "parent",
        toolName: "run_subagent",
        command: "delegate",
        params: { task: "x" },
        status: "error",
        error: "Execution cancelled.",
        requiresApproval: false,
        startedAt: "2026-01-01T00:00:00Z",
      },
    ],
  };
  const thinkingByMsgId: Record<string, ThinkingHistoryItem[]> = {
    a1: [
      {
        thinkingId: "think-child",
        parentToolCallId: "parent",
        subagentRunId: "sub-run",
        content: "child reasoning",
        status: "streaming",
        startedAt: "2026-01-01T00:00:00Z",
      },
    ],
  };

  const entries = mapHistoryMessages(messages, toolCallsByMsgId, thinkingByMsgId);
  const parent = entries.find((e) => e.kind === "tool" && e.toolCallId === "parent");

  assert.ok(parent && parent.kind === "tool");
  assert.equal(parent.subagentThinkings?.at(-1)?.thinkingDone, true);
});

test("mapHistoryMessages restores thinking entries from history markers", () => {
  const messages: Message[] = [
    {
      id: "a1",
      sessionId: "s1",
      role: "assistant",
      content: "<!-- THINKING:think-1 -->\nDone",
      seq: 1,
      createdAt: "2026-01-01T00:00:01Z",
    },
  ];
  const thinkingByMsgId: Record<string, ThinkingHistoryItem[]> = {
    a1: [
      {
        thinkingId: "think-1",
        content: "reasoning text",
        status: "completed",
        startedAt: "2026-01-01T00:00:00Z",
        finishedAt: "2026-01-01T00:00:01Z",
        durationMs: 1000,
      },
    ],
  };

  const entries = mapHistoryMessages(messages, {}, thinkingByMsgId);

  assert.deepEqual(entries, [
    {
      kind: "thinking",
      content: "reasoning text",
      thinkingDone: true,
      thinkingDurationMs: 1000,
      thinkingStartedAt: Date.parse("2026-01-01T00:00:00Z"),
    },
    { kind: "assistant", content: "Done", messageId: "a1", createdAt: "2026-01-01T00:00:01Z" },
  ]);
});

test("mapHistoryMessages restores thinking markers inside plan history in marker order", () => {
  const messages: Message[] = [
    {
      id: "a1",
      sessionId: "s1",
      role: "assistant",
      content: [
        "<!-- PLAN_START -->",
        "<!-- THINKING:think-in-plan -->",
        "# Plan",
        "",
        "Do the thing.",
        "<!-- PLAN_END -->",
      ].join("\n"),
      seq: 1,
      createdAt: "2026-01-01T00:00:01Z",
    },
  ];
  const thinkingByMsgId: Record<string, ThinkingHistoryItem[]> = {
    a1: [
      {
        thinkingId: "think-in-plan",
        content: "internal plan reasoning",
        status: "completed",
        startedAt: "2026-01-01T00:00:00Z",
        finishedAt: "2026-01-01T00:00:01Z",
        durationMs: 1000,
      },
    ],
  };

  const entries = mapHistoryMessages(messages, {}, thinkingByMsgId);

  assert.deepEqual(entries.map((entry) => entry.kind), ["thinking", "plan"]);
  assert.equal(entries[0].content, "internal plan reasoning");
  assert.equal(entries[1].content, "# Plan\n\nDo the thing.");
});

test("mapHistoryMessages keeps thinking outside and inside a plan in order", () => {
  const messages: Message[] = [
    {
      id: "a1",
      sessionId: "s1",
      role: "assistant",
      content: [
        "<!-- THINKING:think-before -->",
        "Preamble",
        "<!-- PLAN_START -->",
        "<!-- THINKING:think-in-plan -->",
        "# Plan",
        "<!-- PLAN_END -->",
        "<!-- THINKING:think-after -->",
        "Done",
      ].join("\n"),
      seq: 1,
      createdAt: "2026-01-01T00:00:01Z",
    },
  ];
  const thinkingByMsgId: Record<string, ThinkingHistoryItem[]> = {
    a1: [
      {
        thinkingId: "think-before",
        content: "before reasoning",
        status: "completed",
        startedAt: "2026-01-01T00:00:00Z",
        durationMs: 1000,
      },
      {
        thinkingId: "think-in-plan",
        content: "internal plan reasoning",
        status: "completed",
        startedAt: "2026-01-01T00:00:01Z",
        durationMs: 1000,
      },
      {
        thinkingId: "think-after",
        content: "after reasoning",
        status: "completed",
        startedAt: "2026-01-01T00:00:02Z",
        durationMs: 1000,
      },
    ],
  };

  const entries = mapHistoryMessages(messages, {}, thinkingByMsgId);

  assert.deepEqual(entries.map((entry) => entry.kind), ["thinking", "assistant", "thinking", "plan", "thinking", "assistant"]);
  assert.equal(entries.filter((entry) => entry.kind === "thinking").length, 3);
  assert.equal(entries.find((entry) => entry.kind === "plan")?.content, "# Plan");
});

test("mapHistoryMessages restores text, thinking, and plan markers without dropping plan thinking", () => {
  const messages: Message[] = [
    {
      id: "a1",
      sessionId: "s1",
      role: "assistant",
      content: [
        "<!-- THINKING:think-1 -->",
        "Narration",
        "<!-- THINKING:think-2 -->",
        "<!-- PLAN_START -->",
        "<!-- THINKING:think-3 -->",
        "# Plan",
        "",
        "Do the thing.",
        "<!-- PLAN_END -->",
      ].join("\n"),
      seq: 1,
      createdAt: "2026-01-01T00:00:01Z",
    },
  ];
  const thinkingByMsgId: Record<string, ThinkingHistoryItem[]> = {
    a1: [
      {
        thinkingId: "think-1",
        content: "first thought",
        status: "completed",
        startedAt: "2026-01-01T00:00:00Z",
        durationMs: 1000,
      },
      {
        thinkingId: "think-2",
        content: "second thought",
        status: "completed",
        startedAt: "2026-01-01T00:00:01Z",
        durationMs: 1000,
      },
      {
        thinkingId: "think-3",
        content: "plan thought",
        status: "completed",
        startedAt: "2026-01-01T00:00:02Z",
        durationMs: 1000,
      },
    ],
  };

  const entries = mapHistoryMessages(messages, {}, thinkingByMsgId);

  assert.deepEqual(entries.map((entry) => entry.kind), ["thinking", "assistant", "thinking", "thinking", "plan"]);
  assert.equal(entries[0].content, "first thought");
  assert.equal(entries[1].content, "Narration");
  assert.equal(entries[2].content, "second thought");
  assert.equal(entries[3].content, "plan thought");
  assert.equal(entries[4].content, "# Plan\n\nDo the thing.");
});

function key(overrides: Partial<Key> = {}): Key {
  return {
    upArrow: false,
    downArrow: false,
    leftArrow: false,
    rightArrow: false,
    pageDown: false,
    pageUp: false,
    home: false,
    end: false,
    return: false,
    escape: false,
    ctrl: false,
    shift: false,
    tab: false,
    backspace: false,
    delete: false,
    meta: false,
    ...overrides,
  } as Key;
}

test("handleChatShortcut handles Ctrl+O and raw Ctrl+O", () => {
  const actions: string[] = [];
  const dispatch = (action: { type: string }) => {
    actions.push(action.type);
    return action as any;
  };

  const handledNormal = handleChatShortcut("o", key({ ctrl: true }), dispatch as any);
  const handledRaw = handleChatShortcut(String.fromCharCode(15), key(), dispatch as any);

  assert.equal(handledNormal, true);
  assert.equal(handledRaw, true);
  assert.equal(actions.filter((x) => x === "TOGGLE_TOOL_OUTPUT").length, 2);
});

test("session history places steering inside its owning reply, preserving timestamps and interruption", () => {
  const createdAt = "2026-12-06T10:11:00Z";
  const base = { sessionId: "chat", createdAt };
  const entries = mapHistoryMessages([
    { ...base, id: "start", seq: 1, role: "user", content: "Start" },
    { ...base, id: "guide", seq: 2, role: "user", content: "Change direction" },
    { ...base, id: "answer", seq: 3, role: "assistant", content: "Before\n<!-- STEERING:guide -->\nAfter", isInterrupted: true },
  ], {});
  assert.deepEqual(entries.map(entry => [entry.kind, entry.content]), [
    ["user", "Start"], ["assistant", "Before"], ["steering", "Change direction"], ["assistant", "After"],
  ]);
  assert.equal(entries[2]?.messageId, "guide");
  assert.equal(entries[2]?.createdAt, createdAt);
  assert.equal(entries.at(-1)?.isInterrupted, true);
  assert.deepEqual(getSessionPromptHistory(entries), ["Start", "Change direction"]);
});

test("opening and reconnecting to a remote turn keeps history and one copy of its prompt", async (t) => {
  const session = { id: "remote", name: "Remote conversation", updatedAt: "2026-12-06T10:11:00Z" };
  const prior: Message = { id: "prior", sessionId: session.id, role: "assistant", content: "Prior reply", seq: 2, createdAt: session.updatedAt };
  const prompt: Message = { ...prior, id: "live", role: "user", content: "Remote prompt", seq: 3 };
  const history: SessionHistoryPayload = {
    messages: [prior, prompt], toolCallsByAssistantMessageId: {}, thinkingByAssistantMessageId: {}, hasMore: false,
  };
  t.mock.method(APIClient.prototype, "getSettings", async () => ({}));
  t.mock.method(APIClient.prototype, "listLLMConfigs", async () => []);
  t.mock.method(APIClient.prototype, "getUpdateCheck", async () => ({}));
  t.mock.method(APIClient.prototype, "listSessions", async () => ({ sessions: [session], total: 1 }));
  let resolveHistory!: (value: SessionHistoryPayload) => void;
  const loadHistory = t.mock.method(APIClient.prototype, "getSessionMessages", () =>
    new Promise<SessionHistoryPayload>(resolve => { resolveHistory = resolve; }));
  let handlers!: WSHandlers;
  let socket!: CLISocket;
  t.mock.method(CLISocket.prototype, "connect", function (this: CLISocket, _url: string, _token: string, callbacks: WSHandlers) {
    handlers = callbacks;
    socket = this;
  });
  function replay(chunk: string) {
    handlers.onUserMessage?.({ messageId: prompt.id, content: prompt.content, seq: prompt.seq!, createdAt: prompt.createdAt }, session.id);
    handlers.onStart?.(session.id, { turnId: "remote-turn" });
    handlers.onChunk?.(chunk, session.id);
  }
  const watchSession = t.mock.method(CLISocket.prototype, "watchSession", (id: string) => {
    if (id === session.id) replay("Live partial reply");
    return true;
  });

  const stdout = Object.assign(new PassThrough(), { columns: 80, rows: 24 });
  const stdin = Object.assign(new PassThrough(), { isTTY: true, setRawMode() {}, ref() {}, unref() {} });
  const stderr = new PassThrough();
  let frame = "";
  stdout.on("data", chunk => { frame = stripAnsi(chunk.toString()); });
  const instance = renderSync(React.createElement(App, { apiURL: "http://localhost", cliToken: "test", version: "2.2.0" }),
    { stdout: stdout as never, stdin: stdin as never, stderr: stderr as never, exitOnCtrlC: false, patchConsole: false });
  try {
    for (const key of ["/session", "\r", "\r"]) {
      stdin.write(key);
      await delay(60);
    }
    assert.equal(loadHistory.mock.callCount(), 1);
    assert.equal(watchSession.mock.calls.some(call => call.arguments[0] === session.id), false);
    resolveHistory(history);
    await delay(60);
    assert.match(frame, /Prior reply/);
    assert.match(frame, /Live partial reply/);
    assert.equal(frame.match(/Remote prompt/g)?.length, 1);

    socket.activeTurnId = "";
    handlers.onClose?.();
    handlers.onOpen?.(true);
    assert.equal(loadHistory.mock.callCount(), 2);
    replay("Replayed partial reply");
    resolveHistory({ ...history, messages: [{ ...prior, id: "earlier", role: "user", content: "Earlier question", seq: 1 }, ...history.messages] });
    await delay(60);
    assert.match(frame, /Earlier question/);
    assert.match(frame, /Prior reply/);
    assert.match(frame, /Replayed partial reply/);
    assert.doesNotMatch(frame, /Live partial reply/);
    assert.equal(frame.match(/Remote prompt/g)?.length, 1);

    socket.activeTurnId = "";
    handlers.onClose?.();
    handlers.onOpen?.(true);
    assert.equal(loadHistory.mock.callCount(), 3);
    replay("Final remote reply");
    handlers.onDone?.(session.id);
    resolveHistory(history);
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(loadHistory.mock.callCount(), 4);
    const finished = { ...prior, id: "finished", seq: 4, content: "Final remote reply" };
    resolveHistory({ ...history, messages: [...history.messages, finished] });
    await delay(60);
    assert.match(frame, /Prior reply/);
    assert.equal(frame.match(/Remote prompt/g)?.length, 1);
    assert.equal(frame.match(/Final remote reply/g)?.length, 1);
  } finally {
    instance.unmount();
    instance.cleanup();
    stdin.destroy();
    stdout.destroy();
    stderr.destroy();
  }
});

test("Ink composer preserves its draft and a full subview repaints a scrolled chat", async (t) => {
  const session = { id: "chat", name: "Ink test", updatedAt: "2026-12-06T10:11:00Z" };
  t.mock.method(APIClient.prototype, "getSettings", async () => ({ defaultModel: "model" }));
  t.mock.method(APIClient.prototype, "listLLMConfigs", async () => [{ id: "model", model: "test-model", provider: "openai" }]);
  t.mock.method(APIClient.prototype, "getUpdateCheck", async () => ({}));
  t.mock.method(APIClient.prototype, "createSession", async () => session);
  t.mock.method(APIClient.prototype, "listSessions", async () => ({ sessions: [session], total: 1 }));
  let socketHandlers: WSHandlers | undefined;
  const sent: string[] = [];
  t.mock.method(CLISocket.prototype, "connect", (_url: string, _token: string, handlers: WSHandlers) => {
    socketHandlers = handlers;
  });
  t.mock.method(CLISocket.prototype, "send", (content: string) => {
    sent.push(content);
    socketHandlers?.onChunk?.("Test reply");
    socketHandlers?.onDone?.(session.id, undefined, { durationMs: 2400 });
    return true;
  });

  const stdout = Object.assign(new PassThrough(), { isTTY: true, columns: 80, rows: 10, getWindowSize: () => [80, 10] });
  const stdin = Object.assign(new PassThrough(), { isTTY: true, setRawMode() {}, ref() {}, unref() {} });
  const stderr = new PassThrough();
  let output = "";
  stdout.on("data", chunk => { output += chunk.toString(); });
  const instance = renderSync(React.createElement(App, { apiURL: "http://localhost", cliToken: "test", version: "2.2.0" }),
    { stdout: stdout as never, stdin: stdin as never, stderr: stderr as never, exitOnCtrlC: false, patchConsole: false });
  async function press(key: string) {
    stdin.write(key);
    await delay(key === "\x1b" ? 130 : 60);
  }
  function paintedFrame() {
    const offset = output.length;
    forceRedraw(stdout as never);
    return stripAnsi(output.slice(offset)).replace(/\s/g, "");
  }
  try {
    await press("first prompt");
    await press("\r");
    assert.deepEqual(sent, ["first prompt"]);
    await press("unsent draft");
    await press("\x1b[D");
    await press("\x0b");
    await press("\x0f");
    await press("\x14");
    const toggled = paintedFrame();
    assert.match(toggled, /❯unsentdraft/);
    assert.match(toggled, /Tools\+/);
    assert.match(toggled, /Thinking/);
    assert.doesNotMatch(toggled, /Compact/);
    await press("\x1b[A");
    assert.match(paintedFrame(), /❯firstprompt/);
    await press("\x1b[B");
    assert.match(paintedFrame(), /❯unsentdraft/);
    assert.deepEqual(sent, ["first prompt"]);

    await press("\x1b");
    await press("/team");
    const offset = output.length;
    await press("\r");
    const transition = output.slice(offset);
    assert.match(transition, /\x1b\[2J/);
    const subview = stripAnsi(transition.slice(transition.lastIndexOf("\x1b[2J"))).replace(/\s/g, "");
    assert.match(subview, /NoAgentTeamrunsinthissession/);
    assert.doesNotMatch(subview, /Testreply|firstprompt/);
  } finally {
    instance.unmount();
    instance.cleanup();
    stdin.destroy();
    stdout.destroy();
    stderr.destroy();
  }
});

test("Ink chat puts context at the bottom and removes conversation content from full subviews", async (t) => {
  const session = { id: "chat", name: "Conversation title", updatedAt: "2026-12-06T10:11:00Z" };
  const usage = {
    sessionId: session.id, modelConfigId: "model", usedTokens: 4000, totalTokens: 8000,
    usedPercent: 50, availablePercent: 50, isCompacted: false,
  };
  t.mock.method(APIClient.prototype, "getSettings", async () => ({ defaultModel: "model" }));
  t.mock.method(APIClient.prototype, "listLLMConfigs", async () => [
    { id: "model", name: "Test model", model: "test-model", provider: "openai" },
  ]);
  t.mock.method(APIClient.prototype, "listLLMProviders", async () => [
    { id: "provider", name: "Test provider", protocol: "openai", baseUrl: "https://example.com" },
  ]);
  t.mock.method(APIClient.prototype, "listMCPConfigs", async () => [
    { id: "mcp", name: "Test MCP", config: "{}", isEnabled: true },
  ]);
  t.mock.method(APIClient.prototype, "getMCPConfigTools", async () => ({ connected: true, tools: [] }));
  t.mock.method(APIClient.prototype, "getUpdateCheck", async () => ({ currentVersion: "2.2.0" }));
  t.mock.method(APIClient.prototype, "getUpdateJob", async () => null);
  t.mock.method(APIClient.prototype, "getMemory", async () => null);
  t.mock.method(APIClient.prototype, "getUsageSummary", async () => []);
  t.mock.method(APIClient.prototype, "listCheckpoints", async () => []);
  t.mock.method(APIClient.prototype, "getContextUsage", async () => usage);
  t.mock.method(APIClient.prototype, "searchWorkspaceFiles", async () => ["layout-file.ts"]);
  t.mock.method(APIClient.prototype, "createSession", async () => session);
  t.mock.method(APIClient.prototype, "listSessions", async () => ({ sessions: [session], total: 1 }));
  const reloadHistory = t.mock.method(APIClient.prototype, "getSessionMessages", async () => ({
    messages: [{ id: "kept", sessionId: session.id, role: "user" as const, content: "Kept history", seq: 1, createdAt: session.updatedAt }],
  }));
  let socketHandlers: WSHandlers | undefined;
  t.mock.method(CLISocket.prototype, "connect", (_url: string, _token: string, handlers: WSHandlers) => {
    socketHandlers = handlers;
  });
  t.mock.method(CLISocket.prototype, "send", () => {
    socketHandlers?.onChunk?.("Timeline marker");
    socketHandlers?.onDone?.(session.id);
    socketHandlers?.onContextUsage?.(usage);
    return true;
  });
  t.mock.method(CLISocket.prototype, "sendToolApproval", () => true);
  t.mock.method(CLISocket.prototype, "sendPlanReject", () => true);

  const stdout = Object.assign(new PassThrough(), { columns: 80, rows: 24 });
  const stdin = Object.assign(new PassThrough(), { isTTY: true, setRawMode() {}, ref() {}, unref() {} });
  const stderr = new PassThrough();
  let frame = "";
  stdout.on("data", chunk => { frame = stripAnsi(chunk.toString()).trimEnd(); });
  const instance = renderSync(React.createElement(App, { apiURL: "http://localhost", cliToken: "test", version: "2.2.0" }),
    { stdout: stdout as never, stdin: stdin as never, stderr: stderr as never, exitOnCtrlC: false, patchConsole: false });

  async function press(...keys: string[]) {
    for (const key of keys) {
      stdin.write(key);
      await delay(key === "\x1b" ? 130 : 60);
    }
  }
  function assertSubview(title: RegExp) {
    assert.match(frame, title);
    assert.match(frame, /^SlimeBot CLI 2\.2\.0 · openai · test-model\n/);
    assert.doesNotMatch(frame, /Timeline marker|Conversation title|Ready to chat|CTX \[|Tools\+/);
  }
  function assertChatStatus(hint: RegExp) {
    const lines = frame.split("\n");
    const divider = lines.lastIndexOf("─".repeat(80));
    const hintIndex = lines.findIndex(line => hint.test(line));
    assert.ok(divider >= 0 && divider < hintIndex && hintIndex < lines.length - 1, frame);
    assert.match(lines.at(-1)!, /^CTX \[████░░░░\] 50%.*Tools\+/);
    assert.equal(lines.filter(line => line.includes("CTX [")).length, 1);
  }
  function assertConversationDialog(title: RegExp) {
    assert.match(frame, title);
    assert.match(frame, /Timeline marker/);
    assert.match(frame, /Conversation title/);
    assert.doesNotMatch(frame, /CTX \[|Tools\+/);
  }

  const originalColumns = Object.getOwnPropertyDescriptor(process.stdout, "columns");
  try {
    await press("/mcp", "\r");
    assertSubview(/MCP Menu/);
    await press("\x1b", "layout prompt", "\r", "\x0f", "\x0b");
    assert.match(frame, /Timeline marker/);
    assertChatStatus(/ tools · /);

    await press("@layout");
    await delay(200);
    assert.match(frame, /layout-file\.ts/);
    assertChatStatus(/reference · Esc close/);
    await press("\x1b", "\x1b", "/mcp");
    assertChatStatus(/Enter run\/fill/);
    await press("\r");
    assertSubview(/MCP Menu/);
    for (const [key, title] of [["e", /MCP Editor/], ["a", /Select MCP Transport/], ["t", /MCP Tools/]] as const) {
      await press(key);
      assertSubview(title);
      await press("\x1b");
      assertSubview(/MCP Menu/);
    }
    await press("\x1b");
    assert.match(frame, /Timeline marker/);
    assertChatStatus(/ tools · /);

    for (const [command, menu, editor] of [
      ["/model", /Model Menu/, /Model Editor/],
      ["/provider", /Model Providers/, /Provider Editor/],
    ] as const) {
      await press(command, "\r");
      assertSubview(menu);
      await press("e");
      assertSubview(editor);
      await press("\x1b");
      assertSubview(menu);
      await press("\x1b");
      assert.match(frame, /Timeline marker/);
      assertChatStatus(/ tools · /);
    }

    for (const [command, title] of [
      ["/update", /Update /], ["/memory", /Memory Console/], ["/team", /No Agent Team runs/],
      ["/checkpoint", /File Checkpoints/], ["/usage", /Token Usage Summary/], ["/context", /Context Window/],
    ] as const) {
      await press(command, "\r");
      assertSubview(title);
      await press("\x1b");
      assert.match(frame, /Timeline marker/);
      assertChatStatus(/ tools · /);
    }

    socketHandlers?.onToolCallStart?.({
      toolCallId: "approval", toolName: "edit", command: "", params: {}, requiresApproval: true,
    });
    await delay(60);
    assertConversationDialog(/Tool Approval/i);
    await press("n");
    socketHandlers?.onDone?.(session.id, undefined, { planId: "plan", planBody: "Test plan" });
    await delay(60);
    assertConversationDialog(/Plan Generated/);
    socketHandlers?.onPlanStatus?.("plan", "approved", session.id);
    await delay(60);
    assert.doesNotMatch(frame, /Plan Generated/);
    socketHandlers?.onToolCallStart?.({
      toolCallId: "question", toolName: "ask_questions", command: "", requiresApproval: true,
      params: { questions: JSON.stringify([{ id: "question", question: "Pick a format", options: ["Text"] }]) },
    });
    await delay(60);
    assertConversationDialog(/Answer questions/);
    await press("\x1b");

    Object.defineProperty(process.stdout, "columns", { value: 20, configurable: true });
    process.stdout.emit("resize");
    await press("\x14");
    const narrowLines = frame.split("\n");
    assert.match(narrowLines.at(-2)!, /^CTX \[████░░░░\] 50%$/, frame);
    assert.match(narrowLines.at(-1)!, /^Tools\+ · Thinking$/, frame);
    socketHandlers?.onDone?.(session.id);
    socketHandlers?.onSessionSync?.("rollback", session.id);
    await delay(60);
    assert.equal(reloadHistory.mock.callCount(), 1);
    assert.match(frame, /Kept history/);
    assert.doesNotMatch(frame, /Timeline marker|Session history refreshed/);
  } finally {
    if (originalColumns) Object.defineProperty(process.stdout, "columns", originalColumns);
    else Reflect.deleteProperty(process.stdout, "columns");
    instance.unmount();
    instance.cleanup();
    stdin.destroy();
    stdout.destroy();
    stderr.destroy();
  }
});
