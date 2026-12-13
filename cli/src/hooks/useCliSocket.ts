import { useEffect } from "react";
import type React from "react";
import type { SessionSelection } from "../controllers/sessionRequests.js";
import type { AppAction, ToolCallResultData, ToolCallStartData } from "../types.js";
import { CLISocket } from "../ws/socket.js";
import { describeChatWSDiagnostic } from "../../../shared/chat-protocol/events.js";
import { parseChatTimestamp } from "../../../shared/chat-protocol/timeline.js";
import { parseSecretRequest, SECRET_TOOL } from "../../../shared/chat-protocol/secretRequest.js";

interface UseCliSocketProps {
  apiURL: string;
  cliToken: string;
  socketRef: React.MutableRefObject<CLISocket | null>;
  sessionRef: React.MutableRefObject<SessionSelection>;
  liveAssistantRef: React.MutableRefObject<string>;
  completedTurnCount: React.MutableRefObject<number>;
  planStartedRef: React.MutableRefObject<boolean>;
  dispatch: React.Dispatch<AppAction>;
  refreshSessionName: (sessionId: string) => Promise<void>;
  invalidateSessionRequests: () => void;
  resyncSessionHistory: (sessionId: string, afterReconnect?: boolean) => void;
  messageEditPending: React.MutableRefObject<boolean>;
  applyTerminalTitle: (sessionName?: string) => void;
  onBackgroundCountChange?: (count: number) => void;
}

export function useCliSocket({
  apiURL,
  cliToken,
  socketRef,
  sessionRef,
  liveAssistantRef,
  completedTurnCount,
  planStartedRef,
  dispatch,
  refreshSessionName,
  invalidateSessionRequests,
  resyncSessionHistory,
  messageEditPending,
  applyTerminalTitle,
  onBackgroundCountChange,
}: UseCliSocketProps): void {
  useEffect(() => {
    const socket = new CLISocket();
    socketRef.current = socket;

    socket.connect(apiURL, cliToken, {
      acceptSession: (sessionId) => sessionId === sessionRef.current.id,
      onOpen: (reconnected) => {
        const { id, watchPending } = sessionRef.current;
        if (reconnected && id && !watchPending) resyncSessionHistory(id, true);
      },
      onClose: () => {
        invalidateSessionRequests();
        liveAssistantRef.current = "";
        planStartedRef.current = false;
        onBackgroundCountChange?.(0);
        dispatch({ type: "SOCKET_DISCONNECTED" });
      },
      onProtocolError: (diagnostic) => {
        dispatch({ type: "APPEND_ENTRY", entry: { kind: "system", content: describeChatWSDiagnostic(diagnostic) } });
      },
      onBackgroundError: (error) => {dispatch({ type: "APPEND_ENTRY", entry: { kind: "system", content: error } });},
      onBackgroundTasks: (tasks) => {
        const terminal = new Set(["finished", "failed", "stopped", "completed", "interrupted"]);
        socket.backgroundTasks = new Map(tasks.filter(task => !terminal.has(task.status)).map(task => [task.taskId, task]));
        onBackgroundCountChange?.(socket.backgroundTasks.size);
      },
      onBackgroundTask: (task) => {
        if (["finished", "failed", "stopped", "completed", "interrupted"].includes(task.status)) socket.backgroundTasks.delete(task.taskId);
        else socket.backgroundTasks.set(task.taskId, task);
        onBackgroundCountChange?.(socket.backgroundTasks.size);
        if (task.status === "running") dispatch({ type: "APPEND_ENTRY", entry: { kind: "system", content: `Background task ${task.processId} is running. Completion will resume this conversation. Use /background to inspect or stop.` } });
      },

      onSession: (sessionId) => {
        // The server echoes the session for each submitted turn; a late echo must not switch the view.
        if (sessionId !== sessionRef.current.id) return;
        void refreshSessionName(sessionId);
      },
      onUserMessage: (data, sid) => {
        if (sid === sessionRef.current.id) dispatch({ type: "USER_MESSAGE", ...data });
      },
      onMessageEdited: (data, sid) => {
        if (sid === sessionRef.current.id) dispatch({ type: "MESSAGE_EDITED", ...data });
      },
      onSessionSync: (reason, sid) => {
        if (sid !== sessionRef.current.id || (reason === "rollback" && messageEditPending.current)) return;
        dispatch({ type: "CLEAR_PLAN_CONFIRMATION" });
        resyncSessionHistory(sid);
      },
      onPlanStatus: (planId, status, sid) => {
        if (sid === sessionRef.current.id && status !== "pending") dispatch({ type: "CLEAR_PLAN_CONFIRMATION", planId });
      },
      onStart: (sid, meta) => {
        if (sid !== sessionRef.current.id || (meta?.turnId && socket.activeTurnId === meta.turnId)) return;
        invalidateSessionRequests();
        socket.activeTurnId = meta?.turnId || "";
        planStartedRef.current = false;
        dispatch({ type: "STREAM_START", turnId: meta?.turnId, startedAt: parseChatTimestamp(meta?.startedAt) });
      },
      onSteering: (data, sid) => {
        if (sid !== sessionRef.current.id) return;
        if (data.error) {
          const content = data.content ? data.error + "\nUnsent guidance: " + data.content : data.error;
          dispatch({ type: "APPEND_ENTRY", entry: { kind: "system", content } });
        }
      },
      onSteeringApplied: (data, sid) => {
        if (sid !== sessionRef.current.id) return;
        dispatch({
          type: "APPEND_ENTRY",
          entry: { kind: "steering", content: data.content || "", messageId: data.messageId, createdAt: data.createdAt },
        });
      },
      onChunk: (chunk) => {
        dispatch({ type: "STREAM_CHUNK", chunk });
      },
      onMCPWarning: (warnings, sid) => {
        if (sid === sessionRef.current.id) dispatch({ type: "MCP_WARNING", warnings });
      },
      onModelRetry: (retry) => {
        dispatch({ type: "MODEL_RETRY", retry });
      },
      onStopping: () => {
        dispatch({ type: "STREAM_STOPPING" });
      },
      onSessionTitle: (title, sessionId) => {
        const trimmed = title.trim();
        if (!trimmed || !sessionId || sessionId !== sessionRef.current.id) return;
        sessionRef.current.name = trimmed;
        dispatch({ type: "APPLY_SESSION_TITLE", sessionId, title: trimmed });
        applyTerminalTitle(trimmed);
      },
      onDone: (_sid, _answer, meta) => {
        completedTurnCount.current++;
        socket.activeTurnId = "";
        dispatch({
          type: "STREAM_DONE",
          error: meta?.isStopPlaceholder ? "Generation stopped." : null,
          durationMs: meta?.durationMs,
          finishedAt: parseChatTimestamp(meta?.finishedAt),
          isInterrupted: meta?.isInterrupted,
        });
        if (meta?.planId) {
          dispatch({
            type: "SET_PLAN_CONFIRMATION",
            planId: meta.planId,
            content: meta.planBody || liveAssistantRef.current || "",
          });
        }
        if (meta?.skillLearning?.message) {
          dispatch({
            type: "APPEND_ENTRY",
            entry: {
              kind: "system",
              content: meta.skillLearning.skillId
                ? `Skill learning (${meta.skillLearning.status}): ${meta.skillLearning.skillId} — ${meta.skillLearning.message}`
                : `Skill learning (${meta.skillLearning.status}): ${meta.skillLearning.message}`,
            },
          });
        }
        const current = sessionRef.current;
        applyTerminalTitle(current.name);
        if (current.id) {
          void refreshSessionName(current.id);
        }
      },
      onError: (error, _sid, rejection) => {
        if (rejection && socket.activeTurnId) {
          dispatch({ type: "APPEND_ENTRY", entry: { kind: "system", content: `Error: ${error}` } });
          return;
        }
        socket.activeTurnId = "";
        dispatch({ type: "STREAM_DONE", error });
      },
      onToolCallStart: (data: ToolCallStartData) => {
        dispatch({
          type: "FLUSH_AND_WAIT",
          subagentRunId: data.subagentRunId,
          parentToolCallId: data.parentToolCallId,
          preamble: data.preamble,
        });
        dispatch({
          type: "UPSERT_TOOL_ENTRY",
          entry: {
            kind: "tool",
            toolCallId: data.toolCallId,
            toolName: data.toolName,
            command: data.command,
            params: data.params,
            status: data.reviewStatus === "reviewing" ? "reviewing" : data.requiresApproval ? "pending" : "executing",
            content: "",
            parentToolCallId: data.parentToolCallId,
            subagentRunId: data.subagentRunId,
            teamRunId: data.teamRunId,
            memberRunId: data.memberRunId,
          },
        });

        if (!data.requiresApproval || data.reviewStatus === "reviewing") return;
        if (data.toolName === SECRET_TOOL) {
          const request = parseSecretRequest(data.params);
          if (request) dispatch({ type: "ADD_PENDING_SECRET", item: { toolCallId: data.toolCallId, request } });
          return;
        }
        const questionsRaw = data.params?.questions;
        if (data.toolName === "ask_questions" && typeof questionsRaw === "string") {
          try {
            const questions = JSON.parse(questionsRaw);
            if (Array.isArray(questions) && questions.length > 0) {
              dispatch({
                type: "SET_QA",
                toolCallId: data.toolCallId,
                questions,
              });
            }
          } catch {
            // Ignore malformed ask_questions payloads; backend will resolve the tool.
          }
          return;
        }
        dispatch({
          type: "ADD_PENDING_APPROVAL",
          item: {
            toolCallId: data.toolCallId,
            toolName: data.toolName,
            command: data.command,
            params: data.params,
          },
        });
      },
      onToolCallReview: (data) => {
        dispatch({
          type: "UPSERT_TOOL_ENTRY",
          entry: {
            kind: "tool",
            toolCallId: data.toolCallId,
            toolName: data.toolName,
            command: data.command,
            status: data.reviewStatus === "approved" ? "executing" : data.reviewStatus === "reviewing" ? "reviewing" : "pending",
            content: data.reviewReason || "",
          },
        });
      },
      onToolApprovalRequired: (data) => {
        dispatch({
          type: "UPSERT_TOOL_ENTRY",
          entry: {
            kind: "tool",
            toolCallId: data.toolCallId,
            toolName: data.toolName,
            command: data.command,
            params: data.params,
            status: "pending",
            content: data.reviewReason || "",
          },
        });
        dispatch({
          type: "ADD_PENDING_APPROVAL",
          item: {
            toolCallId: data.toolCallId,
            toolName: data.toolName,
            command: data.command,
            params: data.params,
          },
        });
      },
      onToolCallResult: (data: ToolCallResultData) => {
        dispatch({
          type: "UPSERT_TOOL_ENTRY",
          entry: {
            kind: "tool",
            toolCallId: data.toolCallId,
            toolName: data.toolName,
            command: data.command,
            status: data.status || "completed",
            output: data.output,
            error: data.error,
            metadata: data.metadata,
            content: data.output || data.error || "",
            parentToolCallId: data.parentToolCallId,
            subagentRunId: data.subagentRunId,
            teamRunId: data.teamRunId,
            memberRunId: data.memberRunId,
          },
        });
        if (data.toolName === SECRET_TOOL) {
          dispatch({ type: "REMOVE_PENDING_SECRET", toolCallId: data.toolCallId });
        } else {
          dispatch({ type: "REMOVE_PENDING_APPROVAL", toolCallId: data.toolCallId });
        }
      },
      onSubagentStart: (data) => {
        if (!data.parentToolCallId) return;
        dispatch({
          type: "UPSERT_TOOL_ENTRY",
          entry: {
            kind: "tool",
            toolCallId: data.parentToolCallId,
            toolName: "run_subagent",
            command: "delegate",
            status: "executing",
            content: "",
            subagentRunId: data.subagentRunId,
            subagentTitle: data.title,
            subagentTask: data.task,
            teamRunId: data.teamRunId,
            memberRunId: data.memberRunId,
          },
        });
        if (data.teamRunId && data.memberRunId) {
          dispatch({
            type: "UPSERT_TEAM_MEMBER",
            member: {
              id: data.memberRunId,
              teamRunId: data.teamRunId,
              toolCallId: data.parentToolCallId,
              subagentRunId: data.subagentRunId,
              title: data.title,
              task: data.task,
              status: "running",
              startedAt: new Date().toISOString(),
            },
          });
        }
      },
      onSubagentChunk: (data) => {
        if (!data.parentToolCallId || !data.content) return;
        dispatch({
          type: "APPEND_SUBAGENT_STREAM",
          parentToolCallId: data.parentToolCallId,
          subagentRunId: data.subagentRunId,
          content: data.content,
        });
      },
      onSubagentDone: (data) => {
        if (!data.parentToolCallId) return;
        dispatch({
          type: "SUBAGENT_DONE",
          parentToolCallId: data.parentToolCallId,
          subagentRunId: data.subagentRunId,
          error: data.error,
          finishedAt: Date.now(),
        });
        if (data.teamRunId && data.memberRunId) {
          dispatch({
            type: "UPSERT_TEAM_MEMBER",
            member: {
              id: data.memberRunId,
              teamRunId: data.teamRunId,
              toolCallId: data.parentToolCallId,
              subagentRunId: data.subagentRunId,
              title: "",
              task: "",
              status: data.error ? "failed" : "succeeded",
              error: data.error,
              finishedAt: new Date().toISOString(),
            },
          });
        }
      },
      onTeamStart: (run) => {
        dispatch({ type: "UPSERT_TEAM_RUN", run });
      },
      onTeamMemberQueued: (member) => {
        dispatch({ type: "UPSERT_TEAM_MEMBER", member });
      },
      onTeamDone: (run) => {
        dispatch({ type: "UPSERT_TEAM_RUN", run });
      },
      onThinkingStart: (data) => {
        dispatch({
          type: "THINKING_START",
          startedAt: parseChatTimestamp(data.startedAt) ?? Date.now(),
          parentToolCallId: data.parentToolCallId,
          subagentRunId: data.subagentRunId,
        });
      },
      onThinkingChunk: (data) => {
        dispatch({
          type: "THINKING_CHUNK",
          chunk: data.content || "",
          startedAt: parseChatTimestamp(data.startedAt),
          parentToolCallId: data.parentToolCallId,
          subagentRunId: data.subagentRunId,
        });
      },
      onThinkingDone: (data) => {
        dispatch({
          type: "THINKING_DONE",
          finishedAt: parseChatTimestamp(data.finishedAt) ?? Date.now(),
          parentToolCallId: data.parentToolCallId,
          subagentRunId: data.subagentRunId,
        });
      },
      onTodoUpdate: (data) => {
        dispatch({
          type: "TODO_UPDATE",
          items: data.items,
          note: data.note,
          updatedAt: data.updatedAt ? Date.parse(data.updatedAt) : undefined,
        });
      },
      onContextUsage: (usage) => {
        dispatch({ type: "CONTEXT_USAGE", usage });
      },
      onContextCompacted: (usage) => {
        dispatch({ type: "CONTEXT_COMPACTED", usage });
      },
      onPlanBody: (content: string) => {
        dispatch({ type: "PLAN_BODY", planBody: content });
      },
      onPlanChunk: (chunk: string) => {
        dispatch({ type: "PLAN_CHUNK", chunk });
      },
      onPlanStart: () => {
        planStartedRef.current = true;
        dispatch({ type: "PLAN_START" });
      },
    });
    socket.watchSession(sessionRef.current.watchPending ? "" : sessionRef.current.id);

    return () => {
      invalidateSessionRequests();
      socketRef.current = null;
      socket.close();
    };
  }, [
    apiURL,
    cliToken,
    socketRef,
    sessionRef,
    liveAssistantRef,
    completedTurnCount,
    planStartedRef,
    dispatch,
    refreshSessionName,
    invalidateSessionRequests,
    resyncSessionHistory,
    messageEditPending,
    applyTerminalTitle,
    onBackgroundCountChange,
  ]);
}
