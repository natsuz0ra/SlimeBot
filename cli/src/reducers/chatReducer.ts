import type { AppAction, AppState, SubagentThinking, TimelineEntry } from "../types.js";
import { clearModelRetryScope, type ModelRetryData } from "../../../shared/chat-protocol/dispatch.js";
import { finishTurnMetrics, pauseTurnMetrics, startTurnMetrics, trackTurnOutput } from "../../../shared/chat-protocol/turnMetrics.js";
import { estimateTokens } from "../utils/format.js";
import {
  clampAgentTeamCursor,
  getAgentTeamRuns,
  upsertAgentTeamMember,
  upsertAgentTeamRun,
} from "../utils/agentTeam.js";
import { getSubagentThinkings, withSubagentThinkings } from "../utils/subagentThinking.js";
import { pickWaitingPhraseIndex } from "../utils/waitingPhrases.js";

const SOCKET_INTERRUPTION = "WebSocket connection interrupted.";

function clearTurnStats() {
  return {
    modelRetries: [],
    mcpWarnings: [],
    turnId: undefined,
    disconnectedTurn: undefined,
    turnStartedAt: undefined,
    turnMetricsTracker: undefined,
    turnWaitingPhraseIndex: undefined,
    turnTimelineStart: 0,
    turnTokenEstimate: 0,
    turnThoughtDurationMs: undefined,
  };
}

function clearRuntimeTodos() {
  return { runtimeTodos: [], runtimeTodosNote: "", runtimeTodosUpdatedAt: undefined };
}

function clearPendingApprovals() {
  return {
    pendingApprovals: [],
    approvalReviewItems: [],
    approvalCursor: 0,
    markedApprovalIds: [],
    approvalToolCallId: "",
    approvalToolName: "",
    approvalCommand: "",
    approvalParams: {},
    approvalReplyCh: null,
  };
}

function clearQuestionAnswer() {
  return {
    qaToolCallId: "",
    qaQuestions: [],
    qaCurrentIndex: 0,
    qaAnswers: [],
    qaStep: "questions" as const,
    qaCursor: 0,
    qaCustomInput: "",
    qaEditingFromConfirm: false,
  };
}

function entryTokenText(entry?: TimelineEntry): string {
  if (!entry || entry.kind === "system") return "";
  return [
    entry.content,
    entry.output !== entry.content ? entry.output : "",
    entry.error !== entry.content ? entry.error : "",
    entry.subagentStream,
    ...getSubagentThinkings(entry).map(thinking => thinking.content),
    entry.toolName,
    entry.command,
    entry.teamRun?.lastError,
    ...(entry.teamRun?.members.flatMap(member => [member.title, member.task, member.answer, member.error]) || []),
    ...(entry.params ? Object.values(entry.params) : []),
  ].filter(Boolean).join("\n");
}

function estimateTurnTokens(state: AppState, entry?: TimelineEntry, previous?: TimelineEntry): number {
  if (!state.streaming) return state.turnTokenEstimate;
  return Math.max(0, state.turnTokenEstimate + estimateTokens(entryTokenText(entry)) - estimateTokens(entryTokenText(previous)));
}

function addTokenEstimate(state: AppState, chunk: string): number {
  return Math.max(0, state.turnTokenEstimate + estimateTokens(chunk));
}

function restoreQuestionCursor(state: AppState, index: number): Pick<AppState, "qaCurrentIndex" | "qaCursor" | "qaCustomInput"> {
  const safeIndex = Math.max(0, Math.min(index, Math.max(0, state.qaQuestions.length - 1)));
  const question = state.qaQuestions[safeIndex];
  const answer = state.qaAnswers[safeIndex];
  const customCursor = question?.options.length ?? 0;
  const selectedOption = answer?.selectedOption ?? -2;
  return {
    qaCurrentIndex: safeIndex,
    qaCursor: selectedOption >= 0 ? Math.min(selectedOption, Math.max(0, customCursor)) : customCursor,
    qaCustomInput: selectedOption === -1 ? answer?.customAnswer ?? "" : "",
  };
}

function isOpenToolStatus(status?: string): boolean {
  return status === "pending" || status === "reviewing" || status === "executing";
}

function computeThinkingDurationMs(startedAt: number | undefined, finishedAt: number, fallback: number | undefined): number | undefined {
  return startedAt !== undefined ? Math.max(0, finishedAt - startedAt) : fallback;
}

function finishSubagentSegment(thinking: SubagentThinking, finishedAt: number): SubagentThinking {
  if (thinking.thinkingDone) return thinking;
  return {
    ...thinking,
    thinkingDone: true,
    thinkingDurationMs: computeThinkingDurationMs(thinking.thinkingStartedAt, finishedAt, thinking.thinkingDurationMs),
  };
}

function finishThinkingEntry(entry: TimelineEntry, finishedAt: number): TimelineEntry {
  if (entry.kind === "thinking" && !entry.thinkingDone) {
    return {
      ...entry,
      thinkingDone: true,
      thinkingDurationMs: computeThinkingDurationMs(entry.thinkingStartedAt, finishedAt, entry.thinkingDurationMs),
    };
  }
  if (entry.kind === "tool") {
    const segments = getSubagentThinkings(entry);
    if (segments.some(thinking => !thinking.thinkingDone)) {
      return withSubagentThinkings(entry, segments.map(thinking => finishSubagentSegment(thinking, finishedAt)));
    }
  }
  return entry;
}

function finalizeOpenRuntimeEntries(entries: TimelineEntry[], error = "Execution cancelled.", finishedAt = Date.now()): TimelineEntry[] {
  return entries.map(entry => {
    const finished = finishThinkingEntry(entry, finishedAt);
    if (finished.kind !== "tool" || !isOpenToolStatus(finished.status)) return finished;
    return { ...finished, status: "error", error: finished.error || error, content: finished.content || finished.error || error };
  });
}

function rollbackModelStream(state: AppState, retry: ModelRetryData): AppState {
  let remaining = retry.discardTextUtf16 ?? 0;
  const timeline = [...state.timeline];
  let discardedTokens = 0;
  function trim(text: string): string {
    const end = Math.max(0, text.length - remaining);
    remaining -= text.length - end;
    discardedTokens += estimateTokens(text.slice(end));
    return text.slice(0, end);
  }

  if (retry.parentToolCallId || retry.subagentRunId) {
    const index = timeline.findIndex((entry, index) => index >= state.turnTimelineStart && entry.kind === "tool" &&
      (retry.parentToolCallId
        ? entry.toolCallId === retry.parentToolCallId && (!retry.subagentRunId || !entry.subagentRunId || entry.subagentRunId === retry.subagentRunId)
        : entry.subagentRunId === retry.subagentRunId && !entry.parentToolCallId));
    if (index === -1) return state;
    let entry = timeline[index]!;
    if (remaining && entry.subagentStream) entry = { ...entry, subagentStream: trim(entry.subagentStream) };
    if (retry.discardThinking) {
      const segments = getSubagentThinkings(entry);
      discardedTokens += estimateTokens(segments.at(-1)?.content ?? "");
      entry = withSubagentThinkings(entry, segments.slice(0, -1));
    }
    timeline[index] = entry;
    return { ...state, timeline, turnTokenEstimate: Math.max(0, state.turnTokenEstimate - discardedTokens) };
  }

  const liveAssistant = remaining ? trim(state.liveAssistant) : state.liveAssistant;
  let turnThoughtDurationMs = state.turnThoughtDurationMs;
  if (retry.discardThinking) {
    for (let index = timeline.length - 1; index >= state.turnTimelineStart; index--) {
      const entry = timeline[index]!;
      if (entry.kind === "thinking") {
        discardedTokens += estimateTokens(entry.content);
        timeline.splice(index, 1);
        // THINKING_START flushes any text that preceded thinking in the same step.
        const preamble = timeline[index - 1];
        if (remaining && index > state.turnTimelineStart && preamble?.kind === "assistant") {
          const content = trim(preamble.content);
          if (content) timeline[index - 1] = { ...preamble, content };
          else timeline.splice(index - 1, 1);
        }
        turnThoughtDurationMs = timeline.slice(state.turnTimelineStart).reverse()
          .find(item => item.kind === "thinking" && item.thinkingDone)?.thinkingDurationMs;
        break;
      }
      if (entry.kind === "tool" || entry.kind === "assistant" || entry.kind === "steering") break;
    }
  }
  return {
    ...state, liveAssistant, timeline, turnThoughtDurationMs,
    assistantWaiting: !liveAssistant,
    turnTokenEstimate: Math.max(0, state.turnTokenEstimate - discardedTokens),
  };
}

/** Streaming chat, tools, subagents, approvals, Q&A, plans, and Team state. */
export function chatReducer(state: AppState, action: AppAction): AppState | null {
  const tracker = state.turnMetricsTracker;
  if (tracker) {
    const now = Date.now();
    if (action.type === "STREAM_CHUNK" || action.type === "PLAN_CHUNK" ||
      (action.type === "THINKING_CHUNK" && !action.parentToolCallId && !action.subagentRunId)) {
      state = { ...state, turnMetricsTracker: trackTurnOutput(tracker, action.chunk, now) };
    } else {
      const scope = action.type === "FLUSH_AND_WAIT" ? action
        : action.type === "MODEL_RETRY" ? action.retry
        : action.type === "ADD_PENDING_APPROVAL" ? action.item : undefined;
      if (scope && !scope.parentToolCallId && !scope.subagentRunId) {
        state = { ...state, turnMetricsTracker: pauseTurnMetrics(tracker, now) };
      }
    }
  }
  if (state.modelRetries.length) {
    switch (action.type) {
      case "STREAM_START":
      case "STREAM_STOPPING":
        state = { ...state, modelRetries: [] };
        break;
      case "STREAM_CHUNK":
      case "PLAN_CHUNK": {
        const modelRetries = clearModelRetryScope(state.modelRetries, {});
        if (modelRetries !== state.modelRetries) state = { ...state, modelRetries };
        break;
      }
      case "FLUSH_AND_WAIT":
      case "THINKING_START":
      case "THINKING_CHUNK":
      case "APPEND_SUBAGENT_STREAM":
      case "SUBAGENT_DONE": {
        const modelRetries = clearModelRetryScope(state.modelRetries, action);
        if (modelRetries !== state.modelRetries) state = { ...state, modelRetries };
        break;
      }
    }
  }
  switch (action.type) {
    case "MCP_WARNING":
      return state.streaming ? { ...state, mcpWarnings: action.warnings } : state;
    case "MODEL_RETRY":
      if (!state.streaming) return state;
      return {
        ...(action.retry.resetStream ? rollbackModelStream(state, action.retry) : state),
        modelRetries: [...clearModelRetryScope(state.modelRetries, action.retry), action.retry],
      };
    case "STREAM_STOPPING":
      return state;
    case "STREAM_START": {
      if (state.streaming) {
        return action.turnId && !state.turnId
          ? { ...state, turnId: action.turnId, turnStartedAt: action.startedAt ?? state.turnStartedAt, turnMetricsTracker: startTurnMetrics(Date.now()) }
          : state;
      }
      const timeline = state.disconnectedTurn?.id === action.turnId && state.disconnectedTurn
        ? state.timeline.slice(0, state.disconnectedTurn.timelineStart)
        : state.timeline;
      const waitingPhraseIndex = pickWaitingPhraseIndex(state.lastWaitingPhraseIndex);
      return {
        ...state,
        timeline,
        turnId: action.turnId,
        mcpWarnings: [],
        disconnectedTurn: undefined,
        streaming: true,
        assistantWaiting: true,
        liveAssistant: "",
        planReceived: false,
        turnStartedAt: action.startedAt ?? Date.now(),
        turnMetricsTracker: startTurnMetrics(Date.now()),
        turnWaitingPhraseIndex: waitingPhraseIndex,
        lastWaitingPhraseIndex: waitingPhraseIndex,
        turnTimelineStart: timeline.length,
        turnTokenEstimate: estimateTokens(action.prompt ?? ""),
        turnThoughtDurationMs: undefined,
      };
    }
    case "STREAM_CHUNK": {
      const liveAssistant = state.liveAssistant + action.chunk;
      return {
        ...state,
        streaming: true,
        assistantWaiting: false,
        liveAssistant,
        turnTokenEstimate: addTokenEstimate(state, action.chunk),
      };
    }
    case "CONTEXT_USAGE":
      return { ...state, contextUsage: { ...action.usage } };
    case "CONTEXT_COMPACTED":
      return {
        ...state,
        contextUsage: { ...action.usage, isCompacted: true },
        timeline: [...state.timeline, { kind: "system", content: "Context compacted; continuing with summary + recent messages." }],
      };
    case "SOCKET_DISCONNECTED":
    case "STREAM_DONE": {
      const disconnected = action.type === "SOCKET_DISCONNECTED";
      const error = disconnected ? SOCKET_INTERRUPTION : action.error;
      const finishedAt = action.type === "STREAM_DONE" ? action.finishedAt ?? Date.now() : Date.now();
      const durationMs = (action.type === "STREAM_DONE" ? action.durationMs : undefined)
        ?? (state.turnStartedAt === undefined ? undefined : Math.max(0, finishedAt - state.turnStartedAt));
      const isInterrupted = Boolean(error || (action.type === "STREAM_DONE" && action.isInterrupted));
      const entries = finalizeOpenRuntimeEntries(state.timeline, error || "Execution cancelled.", finishedAt);
      // PLAN_BODY already flushed narration and cleared liveAssistant. Any remaining text
      // therefore belongs to the post-plan execution response, not to the plan itself.
      const metrics = finishTurnMetrics(state.turnMetricsTracker, Date.now(), action.type === "STREAM_DONE" ? action.metrics : undefined);
      const metadata = { durationMs, isInterrupted, createdAt: new Date(finishedAt).toISOString(), ...(metrics ? { metrics } : {}) };
      if (state.liveAssistant.trim()) entries.push({ kind: "assistant", content: state.liveAssistant, ...metadata });
      else if (state.streaming) {
        let lastReply = entries.length - 1;
        while (lastReply >= state.turnTimelineStart && entries[lastReply]?.kind !== "assistant") lastReply--;
        if (lastReply < state.turnTimelineStart) lastReply = -1;
        if (lastReply !== -1) entries[lastReply] = { ...entries[lastReply]!, ...metadata };
        else if (isInterrupted || metrics) entries.push({ kind: "assistant", content: "", ...metadata });
      }
      if (error) entries.push({ kind: "system", content: `Error: ${error}` });
      return {
        ...state,
        streaming: false,
        assistantWaiting: false,
        liveAssistant: "",
        timeline: entries,
        planGenerating: false,
        planReceived: false,
        ...clearTurnStats(),
        pendingSecrets: [],
        mcpWarnings: disconnected ? [] : state.mcpWarnings,
        ...(disconnected ? {
          disconnectedTurn: state.turnId ? { id: state.turnId, timelineStart: state.turnTimelineStart } : state.disconnectedTurn,
          ...clearPendingApprovals(),
          ...clearQuestionAnswer(),
          view: state.view === "approval" || state.view === "question-answer" ? "chat" : state.view,
        } : {}),
      };
    }
    case "UPSERT_TOOL_ENTRY": {
      const nextEntry: TimelineEntry = { ...action.entry, kind: "tool" };
      if (!nextEntry.toolCallId) {
        const timeline = [...state.timeline, nextEntry];
        return { ...state, timeline, turnTokenEstimate: estimateTurnTokens(state, nextEntry) };
      }
      const entries = [...state.timeline];
      const index = entries.findIndex(entry => entry.kind === "tool" && entry.toolCallId === nextEntry.toolCallId);
      if (index === -1) entries.push(nextEntry);
      else {
        const previous = entries[index];
        entries[index] = {
          ...previous,
          ...nextEntry,
          subagentStream: nextEntry.subagentStream ?? previous.subagentStream,
          subagentThinkings: nextEntry.subagentThinkings ?? previous.subagentThinkings,
        };
      }
      const previous = index === -1 ? undefined : state.timeline[index];
      return {
        ...state, timeline: entries,
        turnTokenEstimate: index === -1 || index >= state.turnTimelineStart
          ? estimateTurnTokens(state, index === -1 ? nextEntry : entries[index], previous)
          : state.turnTokenEstimate,
      };
    }
    case "UPSERT_TEAM_RUN":
    case "UPSERT_TEAM_MEMBER": {
      const id = action.type === "UPSERT_TEAM_RUN" ? action.run.id : action.member.teamRunId;
      const index = state.timeline.findIndex(entry => entry.teamRun?.id === id);
      const timeline = action.type === "UPSERT_TEAM_RUN"
        ? upsertAgentTeamRun(state.timeline, action.run)
        : upsertAgentTeamMember(state.timeline, action.member);
      return {
        ...state, timeline,
        turnTokenEstimate: index === -1 || index >= state.turnTimelineStart
          ? estimateTurnTokens(state, index === -1 ? timeline.at(-1) : timeline[index], state.timeline[index])
          : state.turnTokenEstimate,
      };
    }
    case "OPEN_TEAM_DETAIL": {
      const runs = getAgentTeamRuns(state.timeline);
      return {
        ...state,
        view: "team-detail",
        teamRunCursor: clampAgentTeamCursor(runs.length - 1, runs.length),
        teamMemberCursor: 0,
      };
    }
    case "TEAM_DETAIL_NAV_TEAM": {
      const runs = getAgentTeamRuns(state.timeline);
      return {
        ...state,
        teamRunCursor: clampAgentTeamCursor(state.teamRunCursor + action.delta, runs.length),
        teamMemberCursor: 0,
      };
    }
    case "TEAM_DETAIL_NAV_MEMBER": {
      const runs = getAgentTeamRuns(state.timeline);
      const teamRunCursor = clampAgentTeamCursor(state.teamRunCursor, runs.length);
      const memberCount = runs[teamRunCursor]?.members.length || 0;
      return {
        ...state,
        teamRunCursor,
        teamMemberCursor: clampAgentTeamCursor(state.teamMemberCursor + action.delta, memberCount),
      };
    }
    case "APPEND_SUBAGENT_STREAM": {
      const entries = [...state.timeline];
      const index = entries.findIndex(entry => entry.kind === "tool" && entry.toolCallId === action.parentToolCallId);
      if (index === -1) return state;
      const previous = entries[index];
      entries[index] = { ...previous, subagentStream: (previous.subagentStream || "") + action.content };
      return {
        ...state,
        timeline: entries,
        turnTokenEstimate: state.streaming && index >= state.turnTimelineStart ? addTokenEstimate(state, action.content) : state.turnTokenEstimate,
      };
    }
    case "SUBAGENT_DONE": {
      const index = state.timeline.findIndex(entry => entry.kind === "tool" && entry.toolCallId === action.parentToolCallId);
      if (index === -1) return state;
      const previous = state.timeline[index]!;
      const finished = finishThinkingEntry(previous, action.finishedAt ?? Date.now());
      const entry: TimelineEntry = action.error && isOpenToolStatus(finished.status)
        ? { ...finished, status: "error", error: action.error, content: finished.content || action.error }
        : finished;
      const timeline = [...state.timeline];
      timeline[index] = entry;
      return {
        ...state, timeline,
        turnTokenEstimate: index >= state.turnTimelineStart ? estimateTurnTokens(state, entry, previous) : state.turnTokenEstimate,
      };
    }
    case "APPEND_ENTRY": {
      const entry = { ...action.entry };
      const flush = entry.kind === "steering" && state.liveAssistant.trim();
      return {
        ...state,
        timeline: [...state.timeline, ...(flush ? [{ kind: "assistant" as const, content: state.liveAssistant }] : []), entry],
        liveAssistant: flush ? "" : state.liveAssistant,
        turnTokenEstimate: estimateTurnTokens(state, entry),
      };
    }
    case "USER_MESSAGE": {
      const latestUser = [...state.timeline].reverse().find(entry => entry.kind === "user");
      const pending = latestUser && !latestUser.messageId ? latestUser : undefined;
      const matches = pending && (action.submissionId
        ? pending.clientSubmissionId === action.submissionId
        : !pending.clientSubmissionId && pending.content === action.content);
      if (state.timeline.some(entry => entry.messageId === action.messageId)) {
        if (!matches) return state;
        const index = state.timeline.indexOf(pending);
        return {
          ...state,
          timeline: state.timeline.filter(entry => entry !== pending),
          turnTimelineStart: state.turnTimelineStart - Number(index < state.turnTimelineStart),
        };
      }
      const entry = { kind: "user" as const, messageId: action.messageId, content: action.content, createdAt: action.createdAt };
      const timeline = state.timeline.slice();
      const index = pending ? timeline.indexOf(pending) : timeline.length;
      timeline.splice(index, matches ? 1 : 0, entry);
      return { ...state, timeline };
    }
    case "MESSAGE_EDITED": {
      const index = state.timeline.findIndex(entry => entry.kind === "user" && entry.messageId === action.messageId);
      const user = state.timeline[index];
      if (!user) return state;
      return {
        ...state,
        timeline: [...state.timeline.slice(0, index), { ...user, content: action.content, createdAt: action.createdAt ?? user.createdAt }],
        contextUsage: null,
        pendingPlanId: "",
        pendingPlanContent: "",
        view: state.view === "plan-confirm" ? "chat" : state.view,
        ...clearRuntimeTodos(),
      };
    }
    case "RESET_SESSION":
      return {
        ...state,
        sessionId: "",
        sessionName: "",
        timeline: [],
        liveAssistant: "",
        streaming: false,
        assistantWaiting: false,
        toolOutputExpanded: false,
        thinkingExpanded: false,
        planMode: false,
        planGenerating: false,
        planReceived: false,
        ...clearTurnStats(),
        ...clearRuntimeTodos(),
        updateLoading: false,
        updateApplying: false,
        updateConfirming: false,
        contextUsage: null,
        teamRunCursor: 0,
        teamMemberCursor: 0,
        view: "chat",
        pendingApprovals: [],
        pendingSecrets: [],
        approvalCursor: 0,
        markedApprovalIds: [],
        menuKind: null,
        menuTitle: "",
        menuItems: [],
        menuCursor: 0,
      };
    case "CLEAR_TIMELINE":
      return { ...state, timeline: [], turnTimelineStart: 0 };
    case "SET_APPROVAL":
      return {
        ...state,
        view: "approval",
        approvalToolCallId: action.toolCallId,
        approvalToolName: action.toolName,
        approvalCommand: action.command,
        approvalParams: action.params,
        approvalReplyCh: action.replyCh,
      };
    case "CLEAR_APPROVAL":
      return {
        ...state,
        view: "chat",
        approvalToolCallId: "",
        approvalToolName: "",
        approvalCommand: "",
        approvalParams: {},
        approvalReplyCh: null,
      };
    case "ADD_PENDING_SECRET":
      if (state.pendingSecrets.some((item) => item.toolCallId === action.item.toolCallId)) return state;
      return { ...state, pendingSecrets: [...state.pendingSecrets, action.item] };
    case "REMOVE_PENDING_SECRET":
      return { ...state, pendingSecrets: state.pendingSecrets.filter((item) => item.toolCallId !== action.toolCallId) };
    case "ADD_PENDING_APPROVAL": {
      const existing = state.pendingApprovals.find(item => item.toolCallId === action.item.toolCallId);
      const pendingApprovals = existing
        ? state.pendingApprovals.map(item => item.toolCallId === action.item.toolCallId ? action.item : item)
        : [...state.pendingApprovals, action.item];
      const existingReview = state.approvalReviewItems.find(item => item.toolCallId === action.item.toolCallId);
      const approvalReviewItems = existingReview
        ? state.approvalReviewItems.map(item => item.toolCallId === action.item.toolCallId ? { ...action.item, approvalStatus: item.approvalStatus } : item)
        : [...state.approvalReviewItems, { ...action.item, approvalStatus: "pending" as const }];
      return {
        ...state,
        view: "approval",
        pendingApprovals,
        approvalReviewItems,
        approvalCursor: Math.min(state.approvalCursor, Math.max(0, pendingApprovals.length - 1)),
        approvalToolCallId: action.item.toolCallId,
        approvalToolName: action.item.toolName,
        approvalCommand: action.item.command,
        approvalParams: action.item.params,
      };
    }
    case "REMOVE_PENDING_APPROVAL": {
      if (state.qaToolCallId === action.toolCallId) {
        return { ...state, ...clearQuestionAnswer(), view: state.view === "question-answer" ? "chat" : state.view };
      }
      if (!state.pendingApprovals.some(item => item.toolCallId === action.toolCallId)) return state;
      const pendingApprovals = state.pendingApprovals.filter(item => item.toolCallId !== action.toolCallId);
      const settledStatus = action.approved === undefined ? undefined : action.approved ? "approved" as const : "rejected" as const;
      const approvalReviewItems = settledStatus
        ? state.approvalReviewItems.map(item => item.toolCallId === action.toolCallId ? { ...item, approvalStatus: settledStatus } : item)
        : state.approvalReviewItems;
      return {
        ...state,
        view: pendingApprovals.length > 0 ? "approval" : "chat",
        pendingApprovals,
        approvalReviewItems: pendingApprovals.length > 0 ? approvalReviewItems : [],
        markedApprovalIds: state.markedApprovalIds.filter(id => id !== action.toolCallId),
        approvalCursor: Math.min(state.approvalCursor, Math.max(0, pendingApprovals.length - 1)),
        ...(pendingApprovals.length === 0 ? {
          approvalToolCallId: "", approvalToolName: "", approvalCommand: "", approvalParams: {}, approvalReplyCh: null,
        } : {}),
      };
    }
    case "CLEAR_PENDING_APPROVALS":
      return { ...state, view: "chat", ...clearPendingApprovals() };
    case "APPROVAL_NAV": {
      const maxIndex = Math.max(0, state.pendingApprovals.length - 1);
      return { ...state, approvalCursor: Math.max(0, Math.min(maxIndex, state.approvalCursor + action.delta)) };
    }
    case "TOGGLE_APPROVAL_MARK": {
      if (!action.toolCallId) return state;
      const exists = state.markedApprovalIds.includes(action.toolCallId);
      return {
        ...state,
        markedApprovalIds: exists ? state.markedApprovalIds.filter(id => id !== action.toolCallId) : [...state.markedApprovalIds, action.toolCallId],
      };
    }
    case "LOAD_HISTORY": {
      const reconnectNotice: TimelineEntry[] = action.afterReconnect
        ? [{ kind: "system", content: "WebSocket reconnected. Session history refreshed." }]
        : [];
      const history = {
        historyHasMore: action.hasMore ?? false,
        historyCursor: action.cursor,
      };
      if (!action.replace && (state.streaming || state.assistantWaiting)) {
        const start = state.turnTimelineStart;
        // The user prompt arrives before STREAM_START. Keep it with the live turn.
        const liveStart = state.timeline[start - 1]?.kind === "user" ? start - 1 : start;
        const live = state.timeline.slice(liveStart);
        const promptId = live[0]?.kind === "user" ? live[0].messageId : undefined;
        const promptIndex = promptId ? action.entries.findIndex(entry => entry.messageId === promptId) : -1;
        const liveIds = new Set(live.filter(entry => entry.messageId).map(entry => entry.messageId));
        const persisted = action.entries
          .slice(0, promptIndex >= 0 ? promptIndex : undefined)
          .filter(entry => !entry.messageId || !liveIds.has(entry.messageId));
        const timeline = [...persisted, ...reconnectNotice, ...live];
        return {
          ...state, ...history, timeline,
          turnTimelineStart: persisted.length + reconnectNotice.length + start - liveStart,
        };
      }
      return {
        ...state, ...history,
        timeline: [
          ...(action.afterReconnect ? finalizeOpenRuntimeEntries(action.entries, SOCKET_INTERRUPTION) : action.entries),
          ...reconnectNotice,
        ],
        timelineExtraRows: 0,
        streaming: false,
        assistantWaiting: false,
        liveAssistant: "",
        planGenerating: false,
        planReceived: false,
        ...clearTurnStats(),
      };
    }
    case "PREPEND_HISTORY":
      if (action.entries.length === 0 && !action.hasMore) return state;
      return {
        ...state,
        timeline: [...action.entries, ...state.timeline],
        turnTimelineStart: state.turnTimelineStart + action.entries.length,
        historyHasMore: action.hasMore,
        historyCursor: action.cursor,
      };
    case "TIMELINE_WINDOW_DELTA":
      return { ...state, timelineExtraRows: Math.max(0, state.timelineExtraRows + action.delta) };
    case "TIMELINE_WINDOW_RESET":
      return state.timelineExtraRows === 0 ? state : { ...state, timelineExtraRows: 0 };
    case "THINKING_START": {
      if (action.parentToolCallId && action.subagentRunId) {
        const entries = [...state.timeline];
        const index = entries.findIndex(entry => entry.kind === "tool" && entry.toolCallId === action.parentToolCallId);
        if (index === -1) return state;
        const previous = entries[index];
        entries[index] = withSubagentThinkings(previous, [...getSubagentThinkings(previous), {
          content: "", thinkingDone: false, thinkingStartedAt: action.startedAt ?? Date.now(),
        }]);
        return { ...state, timeline: entries };
      }
      const entries = [...state.timeline];
      if (state.liveAssistant.trim()) entries.push({ kind: "assistant", content: state.liveAssistant });
      entries.push({ kind: "thinking", content: "", thinkingDone: false, thinkingStartedAt: action.startedAt ?? Date.now() });
      return {
        ...state,
        timeline: entries,
        liveAssistant: "",
      };
    }
    case "THINKING_CHUNK": {
      if (action.parentToolCallId && action.subagentRunId) {
        const entries = [...state.timeline];
        const index = entries.findIndex(entry => entry.kind === "tool" && entry.toolCallId === action.parentToolCallId);
        if (index === -1) return state;
        const previous = entries[index];
        const segments = getSubagentThinkings(previous);
        const latest = segments.at(-1);
        entries[index] = withSubagentThinkings(previous, latest && !latest.thinkingDone
          ? [...segments.slice(0, -1), { ...latest, content: latest.content + action.chunk }]
          : [...segments, { content: action.chunk, thinkingDone: false, thinkingStartedAt: action.startedAt ?? Date.now() }]);
        return { ...state, timeline: entries, turnTokenEstimate: state.streaming && index >= state.turnTimelineStart ? addTokenEstimate(state, action.chunk) : state.turnTokenEstimate };
      }
      const entries = [...state.timeline];
      for (let index = entries.length - 1; index >= 0; index--) {
        if (entries[index].kind === "thinking" && !entries[index].thinkingDone) {
          entries[index] = { ...entries[index], content: entries[index].content + action.chunk };
          return { ...state, timeline: entries, turnTokenEstimate: state.streaming && index >= state.turnTimelineStart ? addTokenEstimate(state, action.chunk) : state.turnTokenEstimate };
        }
      }
      return state;
    }
    case "THINKING_DONE": {
      if (action.parentToolCallId && action.subagentRunId) {
        const entries = [...state.timeline];
        const index = entries.findIndex(entry => entry.kind === "tool" && entry.toolCallId === action.parentToolCallId);
        if (index === -1) return state;
        const previous = entries[index];
        const segments = getSubagentThinkings(previous);
        const thinking = segments.at(-1);
        if (!thinking || thinking.thinkingDone) return state;
        entries[index] = withSubagentThinkings(previous, [
          ...segments.slice(0, -1), finishSubagentSegment(thinking, action.finishedAt ?? Date.now()),
        ]);
        return { ...state, timeline: entries };
      }
      const entries = [...state.timeline];
      for (let index = entries.length - 1; index >= 0; index--) {
        if (entries[index].kind === "thinking" && !entries[index].thinkingDone) {
          const durationMs = computeThinkingDurationMs(
            entries[index].thinkingStartedAt,
            action.finishedAt ?? Date.now(),
            entries[index].thinkingDurationMs,
          );
          entries[index] = { ...entries[index], thinkingDone: true, thinkingDurationMs: durationMs };
          return { ...state, timeline: entries, turnThoughtDurationMs: durationMs };
        }
      }
      return { ...state, timeline: entries };
    }
    case "TOGGLE_PLAN_MODE":
      return { ...state, planMode: !state.planMode };
    case "SET_PLAN_CONFIRMATION":
      return {
        ...state,
        view: "plan-confirm",
        pendingPlanId: action.planId,
        pendingPlanContent: action.content,
        planConfirmCursor: 0,
        planModifyInput: "",
      };
    case "PLAN_CONFIRM_NAV":
      return { ...state, planConfirmCursor: Math.max(0, Math.min(1, state.planConfirmCursor + action.delta)) };
    case "SET_PLAN_MODIFY_INPUT":
      return { ...state, planModifyInput: action.value };
    case "CLEAR_PLAN_CONFIRMATION":
      if (action.planId && state.pendingPlanId !== action.planId) return state;
      return {
        ...state,
        view: state.view === "plan-confirm" ? "chat" : state.view,
        pendingPlanId: "", pendingPlanContent: "", planConfirmCursor: 0, planModifyInput: "",
      };
    case "PLAN_START": {
      const entries = [...state.timeline];
      if (state.liveAssistant.trim()) entries.push({ kind: "assistant", content: state.liveAssistant });
      return {
        ...state,
        timeline: entries,
        liveAssistant: "",
        planGenerating: true,
      };
    }
    case "TODO_UPDATE":
      return {
        ...state,
        runtimeTodos: action.items.map(item => ({ ...item })),
        runtimeTodosNote: action.note || "",
        runtimeTodosUpdatedAt: action.updatedAt,
      };
    case "PLAN_CHUNK": {
      if (action.chunk === "") return state;
      const entries = [...state.timeline];
      if (!state.planGenerating && state.liveAssistant.trim()) entries.push({ kind: "assistant", content: state.liveAssistant });
      return {
        ...state,
        timeline: entries,
        liveAssistant: "",
        planGenerating: true,
        planReceived: false,
      };
    }
    case "PLAN_BODY": {
      const entries = [...state.timeline];
      if (state.liveAssistant.trim()) entries.push({ kind: "assistant", content: state.liveAssistant });
      const plan: TimelineEntry = { kind: "plan", content: action.planBody };
      entries.push(plan);
      return {
        ...state,
        timeline: entries,
        liveAssistant: "",
        planGenerating: false,
        planReceived: true,
        turnTokenEstimate: estimateTurnTokens(state, plan),
      };
    }
    case "SET_QA":
      return {
        ...state,
        view: "question-answer",
        qaToolCallId: action.toolCallId,
        qaQuestions: action.questions,
        qaCurrentIndex: 0,
        qaAnswers: action.questions.map(question => ({ questionId: question.id, selectedOption: -1, customAnswer: "" })),
        qaStep: "questions",
        qaCursor: 0,
        qaCustomInput: "",
        qaCustomInputKey: 0,
        qaEditingFromConfirm: false,
      };
    case "QA_NAV": {
      const question = state.qaQuestions[state.qaCurrentIndex];
      const maxIndex = question ? question.options.length : 0;
      return { ...state, qaCursor: Math.max(0, Math.min(state.qaCursor + action.delta, maxIndex)) };
    }
    case "QA_NAV_TO": {
      const question = state.qaQuestions[state.qaCurrentIndex];
      const maxIndex = question ? question.options.length : 0;
      return { ...state, qaCursor: Math.max(0, Math.min(action.cursor, maxIndex)) };
    }
    case "QA_SELECT": {
      const answers = [...state.qaAnswers];
      const current = answers[state.qaCurrentIndex];
      const isCustom = action.optionIndex === -1;
      answers[state.qaCurrentIndex] = { ...current, selectedOption: action.optionIndex, customAnswer: isCustom ? current.customAnswer : "" };
      return { ...state, qaAnswers: answers, qaCustomInput: isCustom ? current.customAnswer || "" : "" };
    }
    case "QA_SET_CUSTOM_INPUT":
      return { ...state, qaCustomInput: action.value };
    case "QA_SUBMIT_CUSTOM": {
      const value = action.value.trim();
      if (!value) return state;
      const answers = [...state.qaAnswers];
      answers[state.qaCurrentIndex] = { ...answers[state.qaCurrentIndex], selectedOption: -1, customAnswer: value };
      return { ...state, qaAnswers: answers, qaCustomInput: value };
    }
    case "QA_NEXT_QUESTION": {
      if (state.qaEditingFromConfirm) {
        return { ...state, qaStep: "confirm", qaCursor: state.qaQuestions.length, qaCustomInput: "", qaEditingFromConfirm: false };
      }
      const nextIndex = state.qaCurrentIndex + 1;
      if (nextIndex >= state.qaQuestions.length) return { ...state, qaStep: "confirm", qaCursor: state.qaQuestions.length };
      return { ...state, qaCurrentIndex: nextIndex, qaCursor: 0, qaCustomInput: "" };
    }
    case "QA_PREV_QUESTION":
      if (state.qaCurrentIndex <= 0) return state;
      return { ...state, qaCurrentIndex: state.qaCurrentIndex - 1, qaCursor: 0, qaCustomInput: "" };
    case "QA_EDIT_QUESTION":
      return { ...state, ...restoreQuestionCursor(state, action.index), qaStep: "questions", qaEditingFromConfirm: true };
    case "QA_STEP_CONFIRM":
      return { ...state, qaStep: "confirm", qaCursor: state.qaQuestions.length, qaEditingFromConfirm: false };
    case "QA_STEP_BACK":
      return {
        ...state,
        ...restoreQuestionCursor(state, Math.max(0, state.qaQuestions.length - 1)),
        qaStep: "questions",
        qaEditingFromConfirm: false,
      };
    case "QA_CONFIRM_NAV":
      return { ...state, qaCursor: Math.max(0, Math.min(state.qaCursor + action.delta, state.qaQuestions.length)) };
    case "CLEAR_QA":
      return { ...state, view: "chat", ...clearQuestionAnswer() };
    case "FLUSH_AND_WAIT": {
      const entries = [...state.timeline];
      const preamble = action.preamble?.trim();
      if (state.liveAssistant.trim()) {
        entries.push({ kind: "assistant", content: state.liveAssistant });
      } else if (preamble) {
        const lastAssistant = entries.slice(state.turnTimelineStart).reverse().find(entry => entry.kind === "assistant");
        if (lastAssistant?.content.trim() !== preamble) entries.push({ kind: "assistant", content: preamble });
      }
      return {
        ...state,
        assistantWaiting: true,
        liveAssistant: "",
        timeline: entries,
      };
    }
    default:
      return null;
  }
}
