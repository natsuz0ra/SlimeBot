<p align="center">
  <a href="ARCHITECTURE.md">简体中文</a> | <strong>English</strong>
</p>

# SlimeBot Architecture

SlimeBot is a **layered monolith delivered as a single binary with multi-surface clients sharing one backend**. The Go backend owns agent orchestration, tool sandboxing, persistence, and external integrations, while the Vue 3 Web UI (embedded via `go:embed`), Electron desktop app, React + Ink CLI (backed by Go headless mode), Telegram adapter, and external ACP clients all talk to the same application services and SQLite store.

---

## 1. High-Level Architecture

```text
                    +-------------------------------------------------------+
                    |                  Client Surfaces                      |
                    |  Vue 3 Web  |  Electron  |  Ink CLI  |  Telegram/ACP  |
                    +------+-----------+------------+------------+----------+
                           | REST / WS | Loopback   | Loopback   | Bot / JSON-RPC
                           v           v            v            v
+---------------------------------------------------------------------------------------+
|                          Surface Adapters & Transport                                 |
|   HTTP Controller (apierrors.MapError) | WS Controller (typed events) | ACP / TG      |
+-------------------------------------------+-------------------------------------------+
                                            | ChatTurnRequest + EventSink
                                            v
+---------------------------------------------------------------------------------------+
|                         Application Layer (ChatService)                               |
|   RunTurn  ->  TurnEngine (Local Agent / External ACP)                                |
|   TurnRecorder (durable writes / TurnPersistenceError) | EventSink (best-effort push) |
+-------------------------------------------+-------------------------------------------+
                                            |
                                            v
+---------------------------------------------------------------------------------------+
|                           Agent Execution & Runtime                                   |
|   AgentLoop  ->  ToolDispatcher + Special Handlers + Parallel Jobs (per-job ctx)      |
|   TurnToolRuntime (consumer interfaces) | SubagentExecutor (Cooperative / Direct)     |
|   Context Service | Sandbox Policy | Privacy Masking | Steering | Background Tasks    |
+-------------------------------------------+-------------------------------------------+
                                            |
                                            v
+---------------------------------------------------------------------------------------+
|                             Domain & Infrastructure                                   |
|   internal/domain (neutral domain models & LLM value types, zero internal imports)    |
|   internal/repositories (SQLite / GORM / schema_migrations / atomic transactions)     |
|   LLM Providers (ResolveProvider / ProviderCapabilities / phased streaming HTTP)      |
|   MCP Client | ACP Client | File Checkpoints | Terminal PTY | Workspace Git/Files     |
+---------------------------------------------------------------------------------------+
```

### Guiding Principles

1. **Strict One-Way Dependencies**: `internal/domain` imports no internal packages; `internal/repositories` and `internal/tools` have zero imports of `internal/services/*`. Tools consume narrow interfaces instead of concrete services.
2. **Explicit Manual Wiring**: `internal/app` is the single composition root. Services are wired explicitly via `ChatServiceDeps`, partial construction failures roll back acquired resources, and shutdown drains the scheduler/background tasks before closing terminals, external clients, SQLite, and runtime locks.
3. **Single Source of Truth for Wire Contracts**: Typed Go structs emit WebSocket events, while the zero-dependency `shared/chat-protocol/` package defines discriminated TypeScript unions, shared decoding, history timeline projection, and cross-surface golden fixtures.
4. **Pure Reducers + Effect Shells**: Both Vue and Ink CLI separate pure turn-event state transitions from transport/UI side effects, verified by live-vs-history consistency tests.

---

## 2. Chat Turn Data Flow

Every surface (WebSocket chat/edit, ACP Agent Bridge, Telegram Dispatcher, Scheduled Runner) constructs a `ChatTurnRequest` and enters `ChatService.RunTurn`:

```text
ChatTurnRequest
  │
  ├─ 1. Session Lock & Engine Selection (resolveTurnEngine)
  │     ├─ LocalTurnEngine       ──▶ Local Context + AgentLoop + Skill/Memory/Compaction
  │     └─ ExternalACPTurnEngine ──▶ External ACP agent process (skips local context/learning by capability)
  │
  ├─ 2. Execution Loop (AgentLoop + ToolDispatcher)
  │     ├─ Stream LLM calls (ResolveProvider + ProviderCapabilities + Privacy masking/restoration)
  │     ├─ Run special tools via dedicated serial handlers (cooperative / context_read / plan_* / activate_skill / ask_questions)
  │     ├─ Run built-in / MCP / subagent tools via TurnToolRuntime (isolated per-goroutine jobCtx prevents approval escalation leaks)
  │     └─ Handle active-turn steering and managed background commands (see AGENT-FLOW.md)
  │
  ├─ 3. Separated Durability & Notification
  │     ├─ TurnRecorder: durable tool/thinking writes; failures surface as TurnPersistenceError
  │     └─ EventSink: best-effort client push; disconnects set PushFailed without aborting durable completion
  │
  └─ 4. Atomic Completion (CompleteChatTurn)
        ├─ Cancelled turns finalize under context.WithoutCancel with a bounded 10s timeout
        └─ Single SQLite transaction: idempotent (session_id, request_id) check -> close open records -> insert assistant -> bind tool/thinking/context
```

---

## 3. Backend Modules

| Layer | Packages | Responsibilities |
| --- | --- | --- |
| Entry & Composition | `cmd/server`, `cmd/cli`, `internal/app` | Server / Desktop / CLI Headless / ACP Agent entrypoints, strict config validation (`config.LoadValidated`), explicit wiring (`Core` / `App`), graceful shutdown |
| Transport & API | `internal/server/router`, `controller`, `ws`, `apierrors` | Chi REST routes, unified error codes & internal error redaction (`apierrors.MapError`), single-writer WebSocket loop & approval broker |
| Platforms & Bridges | `internal/platforms/telegram`, `internal/acp/{agent,client}`, `internal/mcp` | Telegram bot & approvals, bidirectional ACP (expose SlimeBot as an ACP agent + drive external ACP agents), MCP server pool |
| Chat & LLM | `internal/services/chat`, `context`, `llm`, `openai`, `anthropic` | Turn orchestration, tool dispatching, unified `SubagentExecutor`, context budgeting & compaction, explicit `ResolveProvider`, `ProviderCapabilities`, phased streaming HTTP timeouts |
| Tools & Security | `internal/tools`, `internal/sandbox`, `internal/services/privacy` | File/exec/web/desktop/memory/schedule tools, `TurnToolRuntime` isolation, OS sandbox policies, local rule + pure-Go INT8 BERT PII/secret masking |
| Collaboration & Workbench | `internal/services/subagent`, `runtime/{agent,workspace}`, `terminal`, `workspace` | Persistent subagents & isolated Git worktrees, file checkpoints & rollback, integrated PTY terminal, read-only workspace browser & Git diff |
| Scheduling & Usage | `internal/services/schedule`, `usage`, `memory`, `skill` | IANA timezone/DST-aware cron, atomic `Claim/Complete` transactions & `Scheduler.Stop/Wait`, provider token accounting & budgets, file memory, skill runtime |
| Domain & Persistence | `internal/domain`, `internal/repositories` | Service-free domain models & neutral LLM value types, single-connection SQLite pool, forward-only `schema_migrations` runner & startup crash recovery |

---

## 4. Cross-Surface Protocol & Clients

### 4.1 Shared Protocol Package (`shared/chat-protocol/`)

`shared/chat-protocol/` has zero DOM, Node, Vue, or Ink dependencies and is bundled directly by Vite and tsup:

- `events.ts`: Discriminated union types and field validators for all server-sent WebSocket frames.
- `dispatch.ts`: Shared decoding, normalization, and diagnostics for unknown/malformed frames.
- `timeline.ts`: Unified `TOOL_CALL` / `THINKING` / `PLAN_START` / `PLAN_END` marker parsing and `projectChatHistory`, preserving ordered arrays of subagent thinking segments.
- `fixtures/`: `ws-events.golden.json`, `timeline.golden.json`, and `turn-consistency.json`, verified by Go, Vue, and CLI test suites to prevent cross-surface drift.

### 4.2 Vue 3 Web Frontend (`frontend/src/`)

- **Pure Reducer + Effect Shell**: `stores/chatSessionReducer.ts` owns turn/message/tool/thinking/plan/approval state invariants, while `stores/chatSessionRuntime.ts` manages per-session WebSocket lifecycle, API calls, and UI notifications.
- **Packaging**: `vue-tsc -b && vite build` writes into `web/dist/`, embedded into the Go server binary via `web/embed.go`.

### 4.3 React + Ink CLI (`cli/src/`)

- **Feature Reducer Slices**: `reducer.ts` composes `reducers/chatReducer.ts`, `navigationReducer.ts`, `settingsReducer.ts`, and `consoleReducer.ts`.
- **Controllers & Recovery**: `controllers/sessionRequests.ts` guards async session switches with `(sessionId, generation)` tokens; `memoryConsole.ts`, `updateController.ts`, and `workspaceConsole.ts` encapsulate domain flows; `ws/socket.ts` finalizes open turn state on unexpected disconnect, reconnects with exponential backoff, and re-watches + resyncs history.
- **Packaging**: Bundled by `tsup` into a self-contained ESM bundle launched by Go headless mode with a loopback auth token.

### 4.4 Electron Desktop (`desktop/`)

The Electron shell manages the window, tray, and desktop updater, spawns the local loopback Go host (`NewDesktop` with an ephemeral token), and renders the same embedded Web UI without a login screen.

---

## 5. Verification & CI

- Local verification: `npm run verify` (or `make verify`) runs `go vet ./...`, `go test ./...`, `npm --prefix frontend test`, and `npm --prefix cli test`.
- CI: `.github/workflows/ci.yml` runs on pull requests and pushes to `main` / `dev/**` (Go vet/tests including WS race checks, frontend test/build, CLI build/test). `.github/workflows/release.yml` packages cross-platform archives on `vX.Y.Z` tags.

---

## 6. Further Reading

- [Active-turn steering, background continuation, and task center](AGENT-FLOW.md)
- [Repository structure and development guidelines](AGENTS.md)
