import assert from "node:assert/strict";
import test from "node:test";
import { createInitialState, reducer } from "./reducer";
import type { AppAction, AppState, MemorySnapshot } from "./types";
import { WAITING_PHRASES } from "./utils/waitingPhrases";

function initState() {
	return createInitialState(
		"http://127.0.0.1:8080",
		"token",
		"C:/repo",
		"1.0.0",
	);
}

function reduce(state: AppState, action: AppAction): AppState {
	return reducer(state, action);
}

function memorySnapshot(): MemorySnapshot {
	return {
		memoryEnabled: true,
		memoryUserProfileEnabled: true,
		memoryNudgeInterval: 10,
		memoryDirectory: "/tmp/memory",
		memory: { target: "memory", entries: [], usageChars: 0, charLimit: 2200, entryCount: 0, enabled: true },
		user: { target: "user", entries: [], usageChars: 0, charLimit: 1375, entryCount: 0, enabled: true },
	};
}

test("createInitialState initializes empty input value", () => {
	const state = initState();
	assert.equal(state.inputValue, "");
	assert.equal(state.sessionName, "");
});

test("socket disconnect settles active chat, thinking, tools, and approval UI", () => {
  let state = reduce(initState(), { type: "STREAM_START" });
  state = reduce(state, { type: "THINKING_START" });
  state = reduce(state, { type: "THINKING_CHUNK", chunk: "still thinking" });
  state = reduce(state, {
    type: "UPSERT_TOOL_ENTRY",
    entry: { kind: "tool", toolCallId: "call-1", status: "executing", content: "" },
  });
  state = reduce(state, { type: "THINKING_START", parentToolCallId: "call-1", subagentRunId: "worker" });
  state = reduce(state, { type: "STREAM_CHUNK", chunk: "partial answer" });
  state = reduce(state, {
    type: "ADD_PENDING_APPROVAL",
    item: { toolCallId: "approval", toolName: "exec", command: "run", params: {} },
  });
  state = reduce(state, { type: "SET_QA", toolCallId: "question", questions: [] });

  state = reduce(state, { type: "SOCKET_DISCONNECTED" });
  assert.equal(state.streaming, false);
  assert.equal(state.assistantWaiting, false);
  assert.equal(state.liveAssistant, "");
  assert.equal(state.turnStartedAt, undefined);
  assert.equal(state.view, "chat");
  assert.deepEqual(state.pendingApprovals, []);
  assert.equal(state.qaToolCallId, "");
  assert.equal(state.timeline[0].thinkingDone, true);
  assert.equal(state.timeline[1].subagentThinkings?.at(-1)?.thinkingDone, true);
  assert.equal(state.timeline[1].status, "error");
  assert.equal(state.timeline[2]?.kind, "assistant");
  assert.equal(state.timeline[2]?.content, "partial answer");
  assert.equal(state.timeline[2]?.isInterrupted, true);
  assert.match(state.timeline[3].content, /connection interrupted/i);

  state = reduce(state, {
    type: "LOAD_HISTORY",
    afterReconnect: true,
    entries: [{ kind: "tool", toolCallId: "call-1", status: "executing", content: "" }],
  });
  assert.equal(state.timeline[0].status, "error");
  assert.match(state.timeline[1].content, /reconnected/i);
});

test("history arriving during a live turn preserves its prompt, tools and streamed reply", () => {
  const prior = { kind: "assistant" as const, messageId: "prior", content: "Prior answer" };
  const prompt = { messageId: "prompt", content: "Current prompt", createdAt: "2026-12-01T00:00:00Z" };
  let state = reduce(initState(), { type: "USER_MESSAGE", ...prompt });
  state = reduce(state, { type: "STREAM_START", turnId: "active", startedAt: 1_000 });
  const tool = { kind: "tool" as const, toolCallId: "call", status: "executing" as const, content: "" };
  state = reduce(state, { type: "UPSERT_TOOL_ENTRY", entry: tool });
  const history = { type: "LOAD_HISTORY" as const, entries: [prior, { kind: "user" as const, ...prompt }] };

  state = reduce(state, history);
  assert.equal(state.assistantWaiting, true);
  assert.equal(state.turnTimelineStart, 2);
  state = reduce(state, { type: "STREAM_CHUNK", chunk: "Partial reply" });
  state = reduce(state, history);
  assert.deepEqual(state.timeline.map(entry => entry.messageId || entry.toolCallId), ["prior", "prompt", "call"]);
  assert.equal(state.streaming, true);
  assert.equal(state.turnId, "active");
  assert.equal(state.turnStartedAt, 1_000);
  assert.equal(state.turnTimelineStart, 2);
  assert.equal(state.liveAssistant, "Partial reply");
  assert.equal(state.timeline.at(-1)?.status, "executing");

  state = reduce(state, { type: "LOAD_HISTORY", entries: [], replace: true });
  assert.deepEqual(state.timeline, []);
  assert.equal(state.streaming, false);
  assert.equal(state.liveAssistant, "");
});

test("Team reducer accepts member events before team_start and updates terminal state", () => {
	let state = reduce(initState(), {
		type: "UPSERT_TEAM_MEMBER",
		member: {
			id: "member-1", teamRunId: "team-1", toolCallId: "tool-1", title: "Research",
			task: "Inspect runtime", status: "running", startedAt: "2026-07-29T00:00:01Z",
		},
	});
	state = reduce(state, {
		type: "UPSERT_TEAM_RUN",
		run: {
			id: "team-1", sessionId: "session-1", requestId: "request-1", status: "running",
			maxMembers: 8, maxParallel: 4, startedAt: "2026-07-29T00:00:00Z",
		},
	});
	state = reduce(state, {
		type: "UPSERT_TEAM_MEMBER",
		member: {
			id: "member-1", teamRunId: "team-1", toolCallId: "tool-1", title: "",
			task: "", status: "failed", error: "boom", finishedAt: "2026-07-29T00:00:03Z",
		},
	});

	const entry = state.timeline.find((item) => item.kind === "team");
	assert.equal(entry?.teamRun?.requestId, "request-1");
	assert.equal(entry?.teamRun?.members[0]?.title, "Research");
	assert.equal(entry?.teamRun?.members[0]?.status, "failed");
});

function stateWithTeams(): AppState {
	const state = initState();
	return {
		...state,
		timeline: [
			{
				kind: "team",
				content: "",
				teamRun: {
					id: "team-1",
					sessionId: "session-1",
					requestId: "request-1",
					status: "succeeded",
					maxMembers: 8,
					maxParallel: 4,
					startedAt: "2026-07-29T00:00:00Z",
					members: [{
						id: "member-1",
						teamRunId: "team-1",
						toolCallId: "tool-1",
						title: "Research",
						task: "Inspect runtime",
						status: "succeeded",
					}],
				},
			},
			{ kind: "assistant", content: "between teams" },
			{
				kind: "team",
				content: "",
				teamRun: {
					id: "team-2",
					sessionId: "session-1",
					requestId: "request-2",
					status: "running",
					maxMembers: 8,
					maxParallel: 4,
					startedAt: "2026-07-29T00:01:00Z",
					members: [
						{
							id: "member-2",
							teamRunId: "team-2",
							toolCallId: "tool-2",
							title: "Backend",
							task: "Inspect backend",
							status: "running",
						},
						{
							id: "member-3",
							teamRunId: "team-2",
							toolCallId: "tool-3",
							title: "Frontend",
							task: "Inspect frontend",
							status: "queued",
						},
					],
				},
			},
		],
	};
}

test("OPEN_TEAM_DETAIL selects the latest Team and first member", () => {
	const state = reduce(stateWithTeams(), { type: "OPEN_TEAM_DETAIL" });

	assert.equal(state.view, "team-detail");
	assert.equal(state.teamRunCursor, 1);
	assert.equal(state.teamMemberCursor, 0);
});

test("Team detail navigation clamps cursors and resets member on Team change", () => {
	let state = reduce(stateWithTeams(), { type: "OPEN_TEAM_DETAIL" });
	state = reduce(state, { type: "TEAM_DETAIL_NAV_MEMBER", delta: 99 });
	assert.equal(state.teamMemberCursor, 1);

	state = reduce(state, { type: "TEAM_DETAIL_NAV_TEAM", delta: -1 });
	assert.equal(state.teamRunCursor, 0);
	assert.equal(state.teamMemberCursor, 0);

	state = reduce(state, { type: "TEAM_DETAIL_NAV_TEAM", delta: -99 });
	state = reduce(state, { type: "TEAM_DETAIL_NAV_MEMBER", delta: 99 });
	assert.equal(state.teamRunCursor, 0);
	assert.equal(state.teamMemberCursor, 0);
});

test("RESET_SESSION clears Agent Team detail cursors", () => {
	let state = reduce(stateWithTeams(), { type: "OPEN_TEAM_DETAIL" });
	state = reduce(state, { type: "TEAM_DETAIL_NAV_MEMBER", delta: 1 });
	state = reduce(state, { type: "RESET_SESSION" });

	assert.equal(state.teamRunCursor, 0);
	assert.equal(state.teamMemberCursor, 0);
});

test("SET_INPUT updates value", () => {
	const state = reduce(initState(), {
		type: "SET_INPUT",
		value: "hello",
	});

	assert.equal(state.inputValue, "hello");
});

test("RESET_SESSION keeps input value and clears session state", () => {
	let state = reduce(initState(), {
		type: "SET_INPUT",
		value: "cursor",
	});
	state = reduce(state, {
		type: "SET_SESSION",
		sessionId: "sid-1",
		sessionName: "My Session",
	});
	state = reduce(state, {
		type: "APPEND_ENTRY",
		entry: { kind: "system", content: "x" },
	});

	state = reduce(state, { type: "RESET_SESSION" });
	assert.equal(state.inputValue, "cursor");
	assert.equal(state.sessionId, "");
	assert.equal(state.sessionName, "");
	assert.equal(state.timeline.length, 0);
});

test("SET_SESSION_NAME updates current session title", () => {
	let state = reduce(initState(), {
		type: "SET_SESSION",
		sessionId: "sid-2",
		sessionName: "First Name",
	});
	state = reduce(state, {
		type: "SET_SESSION_NAME",
		sessionName: "Renamed",
	});
	assert.equal(state.sessionName, "Renamed");
});

test("APPLY_SESSION_TITLE updates only the matching current session", () => {
	let state = reduce(initState(), {
		type: "SET_SESSION",
		sessionId: "sid-2",
		sessionName: "New Chat",
	});
	state = reduce(state, {
		type: "APPLY_SESSION_TITLE",
		sessionId: "sid-other",
		title: "Other Title",
	});
	assert.equal(state.sessionName, "New Chat");

	state = reduce(state, {
		type: "APPLY_SESSION_TITLE",
		sessionId: "sid-2",
		title: "Generated Title",
	});
	assert.equal(state.sessionName, "Generated Title");
});

test("TOGGLE_COMPACT switches compact mode on and off", () => {
	let state = initState();
	assert.equal(state.compact, true);

	state = reduce(state, { type: "TOGGLE_COMPACT" });
	assert.equal(state.compact, false);

	state = reduce(state, { type: "TOGGLE_COMPACT" });
	assert.equal(state.compact, true);
});

test("TOGGLE_TOOL_OUTPUT switches tool output expanded on and off", () => {
	let state = initState();
	assert.equal(state.toolOutputExpanded, false);

	state = reduce(state, { type: "TOGGLE_TOOL_OUTPUT" });
	assert.equal(state.toolOutputExpanded, true);

	state = reduce(state, { type: "TOGGLE_TOOL_OUTPUT" });
	assert.equal(state.toolOutputExpanded, false);
});

test("memory console stores snapshot and clamps navigation", () => {
	let state = reduce(initState(), {
		type: "SET_MEMORY_CONSOLE",
		snapshot: memorySnapshot(),
		loading: false,
		message: "",
	});
	assert.equal(state.view, "memory-console");
	assert.equal(state.memorySnapshot?.memory.charLimit, 2200);

	state = reduce(state, { type: "MEMORY_CONSOLE_NAV", delta: 99 });
	assert.equal(state.memoryCursor, 7);
	state = reduce(state, { type: "MEMORY_CONSOLE_NAV", delta: -99 });
	assert.equal(state.memoryCursor, 0);
});

test("memory console edit and reset modes keep bounded state", () => {
	let state = reduce(initState(), {
		type: "MEMORY_CONSOLE_START_EDIT",
		field: "memoryCharLimit",
		draft: "2200",
	});
	assert.equal(state.view, "chat");
	assert.equal(state.memoryMode, "edit");
	assert.equal(state.memoryEditingField, "memoryCharLimit");

	state = reduce(state, { type: "MEMORY_CONSOLE_SET_DRAFT", draft: "3000" });
	assert.equal(state.memoryDraft, "3000");

	state = reduce(state, { type: "MEMORY_CONSOLE_SET_MODE", mode: "reset" });
	assert.equal(state.memoryMode, "reset");
	assert.equal(state.memoryEditingField, null);
	assert.equal(state.memoryDraft, "");

	state = reduce(state, { type: "MEMORY_CONSOLE_NAV", delta: 99 });
	assert.equal(state.memoryCursor, 3);
});

test("memory console can switch into entry view mode", () => {
	const state = reduce(initState(), {
		type: "MEMORY_CONSOLE_VIEW_TARGET",
		target: "user",
	});
	assert.equal(state.memoryMode, "view");
	assert.equal(state.memoryViewTarget, "user");
	assert.equal(state.memoryCursor, 0);
});

test("MCP tools actions open readonly view and store result", () => {
	let state = reduce(initState(), {
		type: "SET_MCP_TOOLS_VIEW",
		config: {
			id: "mcp-1",
			name: "github",
			config: "{}",
			isEnabled: true,
			createdAt: "",
			updatedAt: "",
		},
	});
	assert.equal(state.view, "mcp-tools");
	assert.equal(state.mcpToolsConfig?.id, "mcp-1");
	assert.equal(state.mcpToolsLoading, true);

	state = reduce(state, {
		type: "SET_MCP_TOOLS_RESULT",
		result: {
			configId: "mcp-1",
			name: "github",
			isEnabled: true,
			status: "loaded",
			toolCount: 1,
			loadedAt: "",
			error: "",
			tools: [{
				name: "search",
				functionName: "mcp_1__search",
				description: "Search repositories",
				parameterCount: 1,
				requiredParameters: ["query"],
				parameters: [],
				inputSchema: {},
			}],
		},
		error: "",
	});
	assert.equal(state.mcpToolsLoading, false);
	assert.equal(state.mcpToolsResult?.toolCount, 1);
	assert.equal(state.mcpToolsError, "");
});

test("CONTEXT_USAGE stores latest usage", () => {
	const state = reduce(initState(), {
		type: "CONTEXT_USAGE",
		usage: {
			sessionId: "sid-1",
			modelConfigId: "model-1",
			usedTokens: 420_000,
			totalTokens: 1_000_000,
			usedPercent: 42,
			availablePercent: 58,
			isCompacted: false,
		},
	});

	assert.equal(state.contextUsage?.usedPercent, 42);
	assert.equal(state.contextUsage?.totalTokens, 1_000_000);
});

test("STREAM_CHUNK leaves context usage unchanged until server usage arrives", () => {
	let state = reduce(initState(), {
		type: "CONTEXT_USAGE",
		usage: {
			sessionId: "sid-1",
			modelConfigId: "model-1",
			usedTokens: 10,
			totalTokens: 100,
			usedPercent: 10,
			availablePercent: 90,
			isCompacted: false,
		},
	});

	state = reduce(state, {
		type: "STREAM_CHUNK",
		chunk: "12345678",
	});

	assert.equal(state.contextUsage?.usedTokens, 10);
	assert.equal(state.contextUsage?.usedPercent, 10);
	assert.equal(state.contextUsage?.availablePercent, 90);
});

test("CONTEXT_COMPACTED stores usage and appends a system notice", () => {
	const state = reduce(initState(), {
		type: "CONTEXT_COMPACTED",
		usage: {
			sessionId: "sid-1",
			modelConfigId: "model-1",
			usedTokens: 120_000,
			totalTokens: 500_000,
			usedPercent: 24,
			availablePercent: 76,
			isCompacted: true,
		},
	});

	assert.equal(state.contextUsage?.isCompacted, true);
	assert.equal(state.timeline.at(-1)?.kind, "system");
	assert.match(state.timeline.at(-1)?.content || "", /Context compacted/);
});

test("SET_MODEL_EDITOR_VIEW starts with automatic context detection", () => {
	const state = reduce(initState(), { type: "SET_MODEL_EDITOR_VIEW" });

	assert.equal(state.view, "model-editor");
	assert.equal(state.modelEditorId, "");
	assert.equal(state.modelEditorContextSize, "");
	assert.equal(state.modelEditorContextSizeSource, "auto");
	assert.equal(state.modelEditorFocusIndex, 0);
});

test("SET_MODEL_EDITOR preloads existing model config for editing", () => {
	const state = reduce(initState(), {
		type: "SET_MODEL_EDITOR",
		config: {
			id: "model-1",
			providerId: "provider-1",
			name: "Claude",
			provider: "anthropic",
			baseUrl: "https://api.anthropic.com",
			model: "claude",
			contextSize: 128_000,
			createdAt: "",
			updatedAt: "",
		},
	});

	assert.equal(state.view, "model-editor");
	assert.equal(state.modelEditorId, "model-1");
	assert.equal(state.modelEditorProviderId, "provider-1");
	assert.equal(state.modelEditorContextSize, "128000");
	assert.equal(state.modelEditorContextSizeSource, "manual");
});

test("model editor preserves detected context and resets on model change", () => {
	let state = reduce(initState(), {
		type: "SET_MODEL_EDITOR",
		config: {
			id: "model-1", providerId: "provider-1", name: "Claude", provider: "anthropic",
			baseUrl: "https://api.anthropic.com", model: "claude", contextSize: 200_000,
			contextSizeSource: "detected", createdAt: "", updatedAt: "",
		},
	});
	assert.equal(state.modelEditorContextSizeSource, "detected");
	state = reduce(state, { type: "SET_MODEL_EDITOR_MODEL", model: "claude-new" });
	assert.equal(state.modelEditorContextSizeSource, "auto");
	assert.equal(state.modelEditorContextSize, "");
	state = reduce(state, { type: "SET_MODEL_EDITOR_CONTEXT_SIZE", contextSize: "128000" });
	assert.equal(state.modelEditorContextSizeSource, "manual");
	state = reduce(state, { type: "SET_MODEL_EDITOR_CONTEXT_AUTO" });
	assert.equal(state.modelEditorContextSizeSource, "auto");
});

test("MODEL_EDITOR field navigation wraps in both directions", () => {
	let state = reduce(initState(), { type: "SET_MODEL_EDITOR_VIEW" });

	for (let i = 0; i < 2; i += 1) {
		state = reduce(state, { type: "MODEL_EDITOR_NEXT_FIELD" });
	}
	assert.equal(state.modelEditorFocusIndex, 2);

	state = reduce(state, { type: "MODEL_EDITOR_NEXT_FIELD" });
	assert.equal(state.modelEditorFocusIndex, 0);

	state = reduce(state, { type: "MODEL_EDITOR_PREV_FIELD" });
	assert.equal(state.modelEditorFocusIndex, 2);
});

test("provider editor keeps protocol and connection fields separate from model editor", () => {
	let state = reduce(initState(), { type: "SET_PROVIDER_EDITOR", provider: {
		id: "provider-1", name: "Gateway", protocol: "anthropic", baseUrl: "https://example.com", hasApiKey: true,
	} });
	assert.equal(state.view, "provider-editor");
	assert.equal(state.modelEditorProvider, "anthropic");
	assert.equal(state.modelEditorApiKey, "");
	state = reduce(state, { type: "MODEL_EDITOR_PREV_FIELD" });
	assert.equal(state.modelEditorFocusIndex, 3);
});

test("THINKING_DONE stores a fixed thinking duration", () => {
	const state: AppState = {
		...initState(),
		timeline: [
			{
				kind: "thinking",
				content: "reasoning",
				thinkingDone: false,
				thinkingStartedAt: 1_000,
			},
		],
	};

	const next = reduce(state, {
		type: "THINKING_DONE",
		finishedAt: 2_750,
	});
	const entry = next.timeline[0];

	assert.equal(entry.kind, "thinking");
	assert.equal(entry.thinkingDone, true);
	assert.equal(entry.thinkingDurationMs, 1_750);
});

test("THINKING_START flushes live assistant text before new thinking block", () => {
	const state: AppState = {
		...initState(),
		liveAssistant: "spoken before more thought",
	};

	const next = reduce(state, { type: "THINKING_START" });

	assert.deepEqual(
		next.timeline.map((entry) => entry.kind),
		["assistant", "thinking"],
	);
	assert.equal(next.timeline[0].content, "spoken before more thought");
	assert.equal(next.liveAssistant, "");
});

test("approval queue supports multiple pending approvals and cursor bounds", () => {
	let state = initState();
	state = reduce(state, {
		type: "ADD_PENDING_APPROVAL",
		item: {
			toolCallId: "call-a",
			toolName: "exec",
			command: "run",
			params: { command: "npm test" },
		},
	});
	state = reduce(state, {
		type: "ADD_PENDING_APPROVAL",
		item: {
			toolCallId: "call-b",
			toolName: "exec",
			command: "run",
			params: { command: "go test ./..." },
		},
	});

	assert.equal(state.view, "approval");
	assert.deepEqual(state.pendingApprovals.map((item) => item.toolCallId), ["call-a", "call-b"]);

	state = reduce(state, { type: "APPROVAL_NAV", delta: 10 });
	assert.equal(state.approvalCursor, 1);

	state = reduce(state, { type: "REMOVE_PENDING_APPROVAL", toolCallId: "call-b" });
	assert.equal(state.view, "approval");
	assert.equal(state.approvalCursor, 0);
	assert.deepEqual(state.pendingApprovals.map((item) => item.toolCallId), ["call-a"]);

	state = reduce(state, { type: "REMOVE_PENDING_APPROVAL", toolCallId: "call-a" });
	assert.equal(state.view, "chat");
	assert.deepEqual(state.pendingApprovals, []);
});

test("approval queue marks and unmarks pending approvals", () => {
	let state = initState();
	state = reduce(state, {
		type: "ADD_PENDING_APPROVAL",
		item: {
			toolCallId: "call-a",
			toolName: "exec",
			command: "run",
			params: { command: "npm test" },
		},
	});

	state = reduce(state, { type: "TOGGLE_APPROVAL_MARK", toolCallId: "call-a" });
	assert.deepEqual(state.markedApprovalIds, ["call-a"]);

	state = reduce(state, { type: "TOGGLE_APPROVAL_MARK", toolCallId: "call-a" });
	assert.deepEqual(state.markedApprovalIds, []);
});

test("approval queue clears marks when approvals are removed or cleared", () => {
	let state = initState();
	for (const id of ["call-a", "call-b"]) {
		state = reduce(state, {
			type: "ADD_PENDING_APPROVAL",
			item: {
				toolCallId: id,
				toolName: "exec",
				command: "run",
				params: { command: id },
			},
		});
		state = reduce(state, { type: "TOGGLE_APPROVAL_MARK", toolCallId: id });
	}

	state = reduce(state, { type: "REMOVE_PENDING_APPROVAL", toolCallId: "call-a" });
	assert.deepEqual(state.markedApprovalIds, ["call-b"]);

	state = reduce(state, { type: "CLEAR_PENDING_APPROVALS" });
	assert.deepEqual(state.pendingApprovals, []);
	assert.deepEqual(state.markedApprovalIds, []);
});

test("CLEAR_PENDING_APPROVALS returns to chat view", () => {
	let state = reduce(initState(), {
		type: "ADD_PENDING_APPROVAL",
		item: {
			toolCallId: "call-a",
			toolName: "exec",
			command: "run",
			params: {},
		},
	});

	state = reduce(state, { type: "CLEAR_PENDING_APPROVALS" });

	assert.equal(state.view, "chat");
	assert.deepEqual(state.pendingApprovals, []);
	assert.equal(state.approvalCursor, 0);
});

test("STREAM_START initializes current turn stats", () => {
	const state = reduce(initState(), { type: "STREAM_START", startedAt: 1_000 });

	assert.equal(state.turnStartedAt, 1_000);
	assert.equal(state.turnTimelineStart, 0);
	assert.equal(state.turnTokenEstimate, 0);
	assert.equal(state.turnThoughtDurationMs, undefined);
});

test("STREAM_START selects a waiting phrase once per turn and excludes the preceding phrase", (t) => {
	const random = t.mock.method(Math, "random", () => 0);
	let state = reduce(initState(), { type: "STREAM_START", startedAt: 1_000 });
	const first = state.turnWaitingPhraseIndex!;
	assert.equal(WAITING_PHRASES[first], "Bubbling up ideas…");
	assert.equal(state.lastWaitingPhraseIndex, first);
	state = reduce(state, { type: "STREAM_START", startedAt: 1_100 });
	state = reduce(state, { type: "STREAM_CHUNK", chunk: "Partial" });
	state = reduce(state, { type: "FLUSH_AND_WAIT" });
	assert.equal(state.turnWaitingPhraseIndex, first);
	assert.equal(random.mock.callCount(), 1);
	state = reduce(state, { type: "STREAM_DONE", error: null });
	assert.equal(state.turnWaitingPhraseIndex, undefined);
	assert.equal(state.lastWaitingPhraseIndex, first);
	state = reduce(state, { type: "STREAM_START", startedAt: 2_000 });
	assert.equal(WAITING_PHRASES[state.turnWaitingPhraseIndex!], "Wiggling into gear…");
	assert.equal(random.mock.callCount(), 2);
	state = reduce(state, { type: "RESET_SESSION" });
	assert.equal(state.turnWaitingPhraseIndex, undefined);
	assert.equal(state.lastWaitingPhraseIndex, 1);
});

test("TODO_UPDATE survives completion until it is replaced or the session changes", () => {
	let state = reduce(initState(), {
		type: "TODO_UPDATE",
		items: [
			{ id: "a", content: "Inspect", status: "completed" },
			{ id: "b", content: "Implement", status: "in_progress" },
		],
		note: "working",
		updatedAt: 1_000,
	});

	assert.equal(state.runtimeTodosNote, "working");
	assert.equal(state.runtimeTodosUpdatedAt, 1_000);
	assert.deepEqual(state.runtimeTodos.map((item) => item.status), ["completed", "in_progress"]);

	state = reduce(state, { type: "STREAM_START", startedAt: 2_000 });
	assert.equal(state.runtimeTodos.length, 2);

	state = reduce(state, {
		type: "TODO_UPDATE",
		items: [{ id: "c", content: "Verify", status: "pending" }],
	});
	state = reduce(state, { type: "STREAM_DONE", error: null });
	assert.deepEqual(state.runtimeTodos.map(item => item.id), ["c"]);
	assert.equal(state.runtimeTodosNote, "");
	state = reduce(state, { type: "SET_SESSION", sessionId: "other" });
	assert.deepEqual(state.runtimeTodos, []);

	state = reduce(state, {
		type: "TODO_UPDATE",
		items: [{ id: "d", content: "Hidden", status: "pending" }],
	});
	state = reduce(state, { type: "RESET_SESSION" });
	assert.deepEqual(state.runtimeTodos, []);
});

test("completed assistant replies keep server duration and interruption metadata", () => {
	let state = reduce(initState(), { type: "STREAM_START", startedAt: 1_000 });
	state = reduce(state, { type: "STREAM_CHUNK", chunk: "partial answer" });
	const metrics = { ttftMs: 500, outputTokens: 64, generationMs: 800, tokensPerSecond: 80 };
	state = reduce(state, { type: "STREAM_DONE", error: null, finishedAt: 3_750, durationMs: 2_700, isInterrupted: true, metrics });
	assert.deepEqual(state.timeline.at(-1), {
		kind: "assistant", content: "partial answer", isInterrupted: true, durationMs: 2_700,
		createdAt: new Date(3_750).toISOString(), metrics,
	});
});

test("token estimates account for current-turn changes without reading old message text", () => {
	const history = { kind: "assistant" as const, get content(): string { throw Error("old text was tokenized"); } };
	let state = reduce(initState(), { type: "LOAD_HISTORY", entries: [history] });
	state = reduce(state, { type: "STREAM_START", startedAt: 1_000, prompt: "ask" });
	assert.equal(state.turnTokenEstimate, 1);
	state = reduce(state, { type: "STREAM_START", startedAt: 1_100 });
	assert.equal(state.turnStartedAt, 1_000);
	state = reduce(state, { type: "THINKING_START" });
	state = reduce(state, { type: "THINKING_CHUNK", chunk: "why" });
	state = reduce(state, { type: "THINKING_DONE" });
	assert.equal(state.turnTokenEstimate, 2);
	const tool = { kind: "tool" as const, toolCallId: "a", content: "", toolName: "exec", status: "executing" as const };
	state = reduce(state, { type: "UPSERT_TOOL_ENTRY", entry: tool });
	const running = state.turnTokenEstimate;
	assert.ok(running > 2);
	state = reduce(state, { type: "PREPEND_HISTORY", entries: [history], hasMore: false });
	const completed = { ...tool, content: "ok", status: "completed" as const };
	state = reduce(state, { type: "UPSERT_TOOL_ENTRY", entry: completed });
	assert.ok(state.turnTokenEstimate > running);
	const estimate = state.turnTokenEstimate;
	state = reduce(state, { type: "UPSERT_TOOL_ENTRY", entry: completed });
	assert.equal(state.turnTokenEstimate, estimate);
	state = reduce(state, { type: "STREAM_CHUNK", chunk: "reply" });
	const afterReply = state.turnTokenEstimate;
	state = reduce(state, { type: "FLUSH_AND_WAIT" });
	assert.equal(state.turnTokenEstimate, afterReply);
});

test("TOGGLE_THINKING toggles inline reasoning and session reset collapses it", () => {
	let state = initState();
	assert.equal(state.thinkingExpanded, false);
	state = reduce(state, { type: "TOGGLE_THINKING" });
	assert.equal(state.thinkingExpanded, true);
	state = reduce(state, { type: "TOGGLE_THINKING" });
	assert.equal(state.thinkingExpanded, false);
	state = reduce(reduce(state, { type: "TOGGLE_THINKING" }), { type: "RESET_SESSION" });
	assert.equal(state.thinkingExpanded, false);
});

test("STREAM_DONE and RESET_SESSION clear current turn stats", () => {
	let state = reduce(initState(), { type: "STREAM_START", startedAt: 1_000 });
	state = reduce(state, { type: "STREAM_CHUNK", chunk: "answer" });
	state = reduce(state, { type: "STREAM_DONE", error: null });

	assert.equal(state.turnStartedAt, undefined);
	assert.equal(state.turnTimelineStart, 0);
	assert.equal(state.turnTokenEstimate, 0);
	assert.equal(state.turnThoughtDurationMs, undefined);

	state = reduce(initState(), { type: "STREAM_START", startedAt: 1_000 });
	state = reduce(state, { type: "RESET_SESSION" });

	assert.equal(state.turnStartedAt, undefined);
	assert.equal(state.turnTimelineStart, 0);
	assert.equal(state.turnTokenEstimate, 0);
	assert.equal(state.turnThoughtDurationMs, undefined);
});

test("QA_SUBMIT_CUSTOM persists custom answer and selects custom option", () => {
	let state = initState();
	state = reduce(state, {
		type: "SET_QA",
		toolCallId: "tool-1",
		questions: [{ id: "q1", question: "Pick", options: ["A", "B"] }],
	});
	state = reduce(state, { type: "QA_SET_CUSTOM_INPUT", value: "  my answer  " });
	state = reduce(state, { type: "QA_SUBMIT_CUSTOM", value: state.qaCustomInput });

	assert.equal(state.qaAnswers[0]?.selectedOption, -1);
	assert.equal(state.qaAnswers[0]?.customAnswer, "my answer");
	assert.equal(state.qaCustomInput, "my answer");
});

test("QA_SUBMIT_CUSTOM ignores empty input", () => {
	let state = initState();
	state = reduce(state, {
		type: "SET_QA",
		toolCallId: "tool-1",
		questions: [{ id: "q1", question: "Pick", options: ["A", "B"] }],
	});
	const before = state.qaAnswers[0];
	state = reduce(state, { type: "QA_SUBMIT_CUSTOM", value: "   " });

	assert.deepEqual(state.qaAnswers[0], before);
	assert.equal(state.qaCustomInput, "");
});

test("QA_SELECT on preset option clears custom answer", () => {
	let state = initState();
	state = reduce(state, {
		type: "SET_QA",
		toolCallId: "tool-1",
		questions: [{ id: "q1", question: "Pick", options: ["A", "B"] }],
	});
	state = reduce(state, { type: "QA_SUBMIT_CUSTOM", value: "custom" });
	state = reduce(state, { type: "QA_SELECT", optionIndex: 0 });

	assert.equal(state.qaAnswers[0]?.selectedOption, 0);
	assert.equal(state.qaAnswers[0]?.customAnswer, "");
	assert.equal(state.qaCustomInput, "");
});

test("QA_EDIT_QUESTION returns from confirm to a preset answer with cursor restored", () => {
	let state = initState();
	state = reduce(state, {
		type: "SET_QA",
		toolCallId: "tool-1",
		questions: [
			{ id: "q1", question: "Pick", options: ["A", "B"] },
			{ id: "q2", question: "Choose", options: ["C", "D"] },
		],
	});
	state = reduce(state, { type: "QA_SELECT", optionIndex: 1 });
	state = reduce(state, { type: "QA_NEXT_QUESTION" });
	state = reduce(state, { type: "QA_SELECT", optionIndex: 0 });
	state = reduce(state, { type: "QA_STEP_CONFIRM" });

	state = reduce(state, { type: "QA_EDIT_QUESTION", index: 0 });

	assert.equal(state.qaStep, "questions");
	assert.equal(state.qaCurrentIndex, 0);
	assert.equal(state.qaCursor, 1);
	assert.equal(state.qaCustomInput, "");
});

test("QA_EDIT_QUESTION returns from confirm to a custom answer with input restored", () => {
	let state = initState();
	state = reduce(state, {
		type: "SET_QA",
		toolCallId: "tool-1",
		questions: [{ id: "q1", question: "Pick", options: ["A", "B"] }],
	});
	state = reduce(state, { type: "QA_SUBMIT_CUSTOM", value: "custom answer" });
	state = reduce(state, { type: "QA_STEP_CONFIRM" });

	state = reduce(state, { type: "QA_EDIT_QUESTION", index: 0 });

	assert.equal(state.qaStep, "questions");
	assert.equal(state.qaCurrentIndex, 0);
	assert.equal(state.qaCursor, 2);
	assert.equal(state.qaCustomInput, "custom answer");
});

test("THINKING_DONE stores top-level duration for waiting stats", () => {
	let state: AppState = {
		...initState(),
		turnStartedAt: 500,
		streaming: true,
		timeline: [
			{
				kind: "thinking",
				content: "reasoning",
				thinkingDone: false,
				thinkingStartedAt: 1_000,
			},
		],
	};

	state = reduce(state, {
		type: "THINKING_DONE",
		finishedAt: 2_750,
	});

	assert.equal(state.turnThoughtDurationMs, 1_750);
});

test("tagged subagent thinking updates parent tool instead of global timeline", () => {
	let state: AppState = {
		...initState(),
		timeline: [{
			kind: "tool",
			content: "",
			toolCallId: "parent-tool",
			toolName: "run_subagent",
			command: "delegate",
			status: "executing",
		}],
	};

	state = reduce(state, {
		type: "THINKING_START",
		parentToolCallId: "parent-tool",
		subagentRunId: "sub-run",
		startedAt: 1_000,
	});
	state = reduce(state, {
		type: "THINKING_CHUNK",
		chunk: "child reasoning",
		parentToolCallId: "parent-tool",
		subagentRunId: "sub-run",
	});
	state = reduce(state, {
		type: "THINKING_DONE",
		parentToolCallId: "parent-tool",
		subagentRunId: "sub-run",
		finishedAt: 1_400,
	});

	assert.deepEqual(state.timeline.map((entry) => entry.kind), ["tool"]);
	assert.equal(state.timeline[0].subagentThinkings?.at(-1)?.content, "child reasoning");
	assert.equal(state.timeline[0].subagentThinkings?.at(-1)?.thinkingDone, true);
	assert.equal(state.timeline[0].subagentThinkings?.at(-1)?.thinkingDurationMs, 400);

	state = reduce(state, {
		type: "THINKING_START", parentToolCallId: "parent-tool", subagentRunId: "sub-run", startedAt: 1_500,
	});
	state = reduce(state, {
		type: "THINKING_CHUNK", parentToolCallId: "parent-tool", subagentRunId: "sub-run", chunk: "follow-up reasoning",
	});
	state = reduce(state, {
		type: "THINKING_DONE", parentToolCallId: "parent-tool", subagentRunId: "sub-run", finishedAt: 1_750,
	});
	assert.deepEqual(
		state.timeline[0].subagentThinkings?.map(({ content, thinkingDurationMs }) => [content, thinkingDurationMs]),
		[["child reasoning", 400], ["follow-up reasoning", 250]],
	);
});

test("SUBAGENT_DONE closes open subagent thinking and marks failed parent tool", () => {
	let state: AppState = {
		...initState(),
		streaming: true,
		timeline: [{
			kind: "tool",
			content: "",
			toolCallId: "parent-tool",
			toolName: "run_subagent",
			command: "delegate",
			status: "executing",
			subagentThinkings: [{
				content: "child reasoning",
				thinkingDone: false,
				thinkingStartedAt: 1_000,
			}],
		}],
	};

	state = reduce(state, {
		type: "SUBAGENT_DONE",
		parentToolCallId: "parent-tool",
		error: "context canceled",
		finishedAt: 1_500,
	});

	assert.equal(state.timeline[0].status, "error");
	assert.equal(state.timeline[0].error, "context canceled");
	assert.equal(state.timeline[0].subagentThinkings?.at(-1)?.thinkingDone, true);
	assert.equal(state.timeline[0].subagentThinkings?.at(-1)?.thinkingDurationMs, 500);
});

test("STREAM_DONE closes open subagent thinking and open tool states", () => {
	const state: AppState = {
		...initState(),
		streaming: true,
		timeline: [{
			kind: "tool",
			content: "",
			toolCallId: "parent-tool",
			toolName: "run_subagent",
			command: "delegate",
			status: "executing",
			subagentThinkings: [{
				content: "child reasoning",
				thinkingDone: false,
				thinkingStartedAt: 1_000,
			}],
		}],
	};

	const next = reduce(state, { type: "STREAM_DONE", error: null });

	assert.equal(next.timeline[0].status, "error");
	assert.equal(next.timeline[0].error, "Execution cancelled.");
	assert.equal(next.timeline[0].subagentThinkings?.at(-1)?.thinkingDone, true);
});

test("STREAM_DONE keeps final assistant when previous timeline already has a plan", () => {
	const state: AppState = {
		...initState(),
		timeline: [{ kind: "plan", content: "# Existing plan" }],
		liveAssistant: "execution finished",
		streaming: true,
	};

	const next = reduce(state, { type: "STREAM_DONE", error: null });

	assert.deepEqual(
		next.timeline.map((entry) => entry.kind),
		["plan", "assistant"],
	);
	assert.equal(next.timeline[1].content, "execution finished");
});

test("STREAM_DONE does not duplicate a plan body received in the current turn", () => {
	let state: AppState = {
		...initState(),
		liveAssistant: "# Plan",
		streaming: true,
	};

	state = reduce(state, { type: "PLAN_BODY", planBody: "# Plan" });
	state = reduce(state, { type: "STREAM_DONE", error: null });

	assert.deepEqual(
		state.timeline.map((entry) => entry.kind),
		["assistant", "plan"],
	);
	assert.equal(
		state.timeline.filter((entry) => entry.kind === "plan").length,
		1,
	);
});

test("PLAN_CHUNK starts plan generation without showing streamed plan content", () => {
	let state: AppState = {
		...initState(),
		streaming: true,
	};

	state = reduce(state, { type: "PLAN_CHUNK", chunk: "# Plan\n" });
	state = reduce(state, { type: "PLAN_CHUNK", chunk: "\nDo the thing." });

	assert.equal(state.planGenerating, true);
	assert.equal(state.planReceived, false);
	assert.deepEqual(state.timeline, []);
	assert.equal(state.liveAssistant, "");
});

test("PLAN_CHUNK flushes narration before hiding plan chunks", () => {
	let state: AppState = {
		...initState(),
		liveAssistant: "Narration before plan.",
		streaming: true,
	};

	state = reduce(state, { type: "PLAN_CHUNK", chunk: "# Draft" });

	assert.deepEqual(
		state.timeline.map((entry) => entry.kind),
		["assistant"],
	);
	assert.equal(state.timeline[0].content, "Narration before plan.");
	assert.equal(state.liveAssistant, "");
	assert.equal(state.planGenerating, true);
});

test("PLAN_BODY appends the final plan after hidden streamed chunks", () => {
	let state: AppState = {
		...initState(),
		streaming: true,
	};

	state = reduce(state, { type: "PLAN_CHUNK", chunk: "# Draft" });
	state = reduce(state, { type: "PLAN_BODY", planBody: "# Final Plan" });

	assert.equal(state.planGenerating, false);
	assert.equal(state.planReceived, true);
	assert.deepEqual(
		state.timeline.map((entry) => entry.kind),
		["plan"],
	);
	assert.equal(state.timeline[0].content, "# Final Plan");
});

test("PLAN_BODY appends a new plan without replacing an existing plan", () => {
	let state: AppState = {
		...initState(),
		timeline: [{ kind: "plan", content: "# Existing Plan" }],
		streaming: true,
	};

	state = reduce(state, { type: "PLAN_CHUNK", chunk: "# Draft" });
	state = reduce(state, { type: "PLAN_BODY", planBody: "# Final Plan" });

	assert.deepEqual(
		state.timeline.map((entry) => entry.kind),
		["plan", "plan"],
	);
	assert.equal(state.timeline[0].content, "# Existing Plan");
	assert.equal(state.timeline[1].content, "# Final Plan");
});

test("STREAM_DONE clears plan generation after an interrupted plan stream", () => {
	let state: AppState = {
		...initState(),
		streaming: true,
	};

	state = reduce(state, { type: "PLAN_CHUNK", chunk: "# Draft" });
	state = reduce(state, { type: "STREAM_DONE", error: null });

	assert.equal(state.planGenerating, false);
	assert.equal(state.planReceived, false);
	assert.deepEqual(state.timeline, []);
});

test("SET_PLAN_CONFIRMATION enters plan-confirm view", () => {
	let state = initState();
	state = reduce(state, {
		type: "SET_PLAN_CONFIRMATION",
		planId: "plan-1",
		content: "# Plan\n\nDo it.",
	});

	assert.equal(state.view, "plan-confirm");
	assert.equal(state.pendingPlanId, "plan-1");
	assert.equal(state.pendingPlanContent, "# Plan\n\nDo it.");
	assert.equal(state.planConfirmCursor, 0);
});

test("PLAN_BODY updates visible plan content without entering plan-confirm view", () => {
	let state: AppState = {
		...initState(),
		view: "chat",
		streaming: true,
	};

	state = reduce(state, { type: "PLAN_BODY", planBody: "# Plan\n\nDo it." });

	assert.equal(state.view, "chat");
	assert.equal(state.pendingPlanId, "");
	assert.equal(state.pendingPlanContent, "");
	assert.deepEqual(state.timeline.map((entry) => entry.kind), ["plan"]);
});

test("provider presets prefill Gemini and switch to the selected protocol endpoint", () => {
  const state = reduce(initState(), {
    type: "SET_PROVIDER_EDITOR_VIEW",
    preset: {
      id: "google", name: "Google Gemini", icon: "gemini-color", kind: "vendor", protocol: "gemini",
      endpoints: { gemini: "https://example.test/v1beta", openai: "https://example.test/v1beta/openai" },
      regions: [{
        id: "default", name: "Default",
        endpoints: { gemini: "https://example.test/v1beta", openai: "https://example.test/v1beta/openai" },
      }],
    },
  });
  assert.equal(state.modelEditorName, "Google Gemini");
  assert.equal(state.modelEditorProvider, "gemini");
  assert.equal(state.modelEditorBaseUrl, "https://example.test/v1beta");
  assert.equal(state.modelEditorFocusIndex, 3);
  assert.deepEqual(state.providerEditorMetadata, { presetId: "google", icon: "gemini-color", regionId: "default" });
  assert.equal(reduce(state, { type: "SET_MODEL_EDITOR_PROVIDER", provider: "openai" }).modelEditorBaseUrl, "https://example.test/v1beta/openai");
  const custom = reduce(state, { type: "SET_PROVIDER_EDITOR_VIEW" });
  assert.deepEqual(custom.providerEditorMetadata, {});
  assert.equal(custom.providerEditorEndpoints, undefined);
});

test("editing a provider retains its branding and authentication metadata", () => {
  const provider = {
    id: "one", name: "Relay", protocol: "anthropic" as const, baseUrl: "https://example.test", hasApiKey: true,
    presetId: "openrouter", icon: "github", regionId: "us", authHeader: "bearer" as const, headers: { "X-Route": "route" },
  };
  const state = reduce(initState(), { type: "SET_PROVIDER_EDITOR", provider });
  assert.equal(state.modelEditorApiKey, "");
  assert.deepEqual(state.providerEditorMetadata, {
    presetId: "openrouter", icon: "github", regionId: "us", authHeader: "bearer", headers: { "X-Route": "route" },
  });
});

test("history paging replaces or prepends entries and tracks the older-page cursor", () => {
	let state = reduce(initState(), {
		type: "LOAD_HISTORY",
		entries: [{ kind: "assistant", content: "newer" }],
		hasMore: true,
		cursor: { createdAt: "2026-12-05T10:00:00Z", seq: 20 },
	});
	assert.deepEqual(state.timeline, [{ kind: "assistant", content: "newer" }]);
	assert.equal(state.historyHasMore, true);
	assert.deepEqual(state.historyCursor, { createdAt: "2026-12-05T10:00:00Z", seq: 20 });
	assert.equal(state.timelineExtraRows, 0);

	state = reduce(state, { type: "TIMELINE_WINDOW_DELTA", delta: 40 });
	assert.equal(state.timelineExtraRows, 40);

	state = reduce(state, {
		type: "PREPEND_HISTORY",
		entries: [{ kind: "user", content: "older" }],
		hasMore: false,
		cursor: { createdAt: "2026-12-05T09:00:00Z", seq: 1 },
	});
	assert.deepEqual(state.timeline, [{ kind: "user", content: "older" }, { kind: "assistant", content: "newer" }]);
	assert.equal(state.historyHasMore, false);
	assert.deepEqual(state.historyCursor, { createdAt: "2026-12-05T09:00:00Z", seq: 1 });
	assert.equal(state.timelineExtraRows, 40, "loading older history keeps the expanded window");

	state = reduce(state, { type: "TIMELINE_WINDOW_DELTA", delta: -100 });
	assert.equal(state.timelineExtraRows, 0, "the window never shrinks below the default size");
	state = reduce(state, { type: "TIMELINE_WINDOW_DELTA", delta: 10 });
	state = reduce(state, { type: "TIMELINE_WINDOW_RESET" });
	assert.equal(state.timelineExtraRows, 0);

	state = reduce(state, { type: "LOAD_HISTORY", entries: [] });
	assert.equal(state.historyHasMore, false);
	assert.equal(state.historyCursor, undefined);
});
