# Repository Guidelines

## Project Structure & Module Organization

SlimeBot ships an Electron desktop app, a React + Ink CLI, and an ACP agent. The desktop app uses a Vue renderer, and all three entry points share the Go backend.

Top-level navigation:

```text
.
├─ .github/
│  └─ workflows/             # GitHub Actions CI/release workflows
├─ cmd/                      # Go entrypoints
│  ├─ server/                # Desktop host, CLI, ACP, daemon, service, update, and version entrypoint
│  └─ cli/                   # Headless CLI bridge bootstrap
├─ internal/                 # Backend application code
├─ frontend/                 # Vue 3 desktop renderer
├─ cli/                      # React + Ink terminal app
├─ desktop/                  # Electron window, tray, updater, and installers
├─ shared/
│  └─ chat-protocol/         # Chat contracts, golden fixtures, history projection, and shared composer helpers
├─ prompts/                  # Embedded prompts and templates
├─ scripts/                  # Release packaging and install scripts
├─ third_party/              # Third-party runtime binaries copied into release packages
├─ web/                      # Embedded renderer assets for the desktop host
└─ assets/                   # README screenshots and images
```

Backend structure (`cmd/` + `internal/`):

```text
cmd/
├─ server/
└─ cli/

internal/
├─ acp/                      # Agent Client Protocol (ACP) support
│  ├─ agent/                 # `slimebot acp` agent-side bridge over ChatService
│  └─ client/                # External ACP agent process pool, sessions, and permission bridge
├─ app/                      # App composition/wiring
├─ apperrors/                # Shared application errors
├─ auth/                     # Loopback authentication and random CLI tokens
├─ clicmd/                   # Direct CLI commands, offline configuration, and headless chat client
├─ config/                   # Runtime configuration
├─ configstore/              # JSON configuration, schema, SQLite import, and external edit reload
├─ constants/                # Shared constants
├─ domain/                   # Domain models, provider-neutral LLM value types, and shared service/tool DTOs
├─ logging/                  # Logger setup and helpers
├─ mcp/                      # MCP protocol integration
├─ platforms/                # Messaging platform runtime, conversation routing, slash commands, and approvals
│  ├─ bluebubbles/            # BlueBubbles iMessage callbacks and chat replies
│  ├─ dingtalk/              # DingTalk Stream Mode and session webhook replies
│  ├─ discord/               # Discord Gateway, REST, attachments, and approval buttons
│  ├─ email/                 # IMAP polling, MIME parsing, and threaded SMTP replies
│  ├─ feishu/                # Feishu and Lark WebSocket, webhooks, attachments, and approval cards
│  ├─ googlechat/            # Google Chat webhooks and service account OAuth
│  ├─ homeassistant/         # Home Assistant entity state events and notifications
│  ├─ irc/                   # IRC TCP/TLS registration, SASL, and channel messages
│  ├─ line/                  # LINE signed webhooks, reply/push messages, media, and postbacks
│  ├─ matrix/                # Matrix password login, room sync, and message sends
│  ├─ mattermost/            # Mattermost authenticated WebSocket and thread replies
│  ├─ ntfy/                  # ntfy topic streaming and reply publishing
│  ├─ pbwire/                # Shared Protobuf wire-format primitives
│  ├─ platformtest/          # Local HTTP and WebSocket fixtures for adapter tests
│  ├─ qqbot/                 # QQ Bot Gateway and conversation-specific REST replies
│  ├─ signal/                # signal-cli event streaming and JSON-RPC sends
│  ├─ simplex/               # SimpleX CLI WebSocket commands and chat events
│  ├─ slack/                 # Slack Socket Mode, threaded replies, files, and Block Kit approvals
│  ├─ sms/                   # Twilio signed callbacks and SMS REST sends
│  ├─ teams/                 # Teams Bot Framework activities and Azure AD OAuth
│  ├─ telegram/              # Telegram long polling, media, and approval buttons
│  ├─ webhook/               # Signed or Bearer-authenticated JSON events and reply callbacks
│  ├─ wecom/                 # WeCom smart bot WebSocket and encrypted app callbacks
│  ├─ weixin/                # WeChat iLink polling, contextual replies, and QR login
│  ├─ whatsapp/              # WhatsApp Cloud API webhooks and self-hosted bridge
│  └─ yuanbao/               # Yuanbao signed authentication and Protobuf WebSocket
├─ repositories/             # Persistence/data access, versioned schema migrations, and atomic scheduled-run transactions
├─ runtime/                  # Host state, lifecycle, and managed agent execution
│  ├─ agent/                 # Durable activations, inbox scheduling, root budgets, and database ownership
│  └─ workspace/             # Isolated worktrees, integration journals, and main-session file checkpoints
├─ sandbox/                  # Tool sandbox policies and OS sandbox runners
├─ servicecontrol/           # Background daemon registration and status via OS service managers
├─ server/
│  ├─ apierrors/             # HTTP API error mapping
│  ├─ controller/            # HTTP handlers/controllers
│  ├─ middleware/            # HTTP middlewares
│  ├─ router/                # Route registration
│  └─ ws/                    # WebSocket handlers
├─ services/
│  ├─ anthropic/             # Anthropic provider integration
│  ├─ chat/                  # Chat orchestration, tool dispatch, subagent execution, and active-turn steering
│  ├─ computer/              # Managed cua-driver releases, MCP stdio, desktop observations and actions, and Doctor
│  ├─ context/               # Model transcript projection, per-request budgets, pruning, and atomic checkpoints
│  ├─ config/                # Configuration, LLM provider presets, and model discovery
│  ├─ gemini/                # Native Google Gemini streaming and tool calling
│  ├─ llm/                   # LLM abstraction, thinking effort planning, and retry constraints
│  │  └─ catalog/           # Embedded reasoning and context capabilities from models.dev
│  ├─ memory/                # Long-term file memory store/service
│  ├─ openai/                # OpenAI provider integration
│  ├─ plan/                  # Planning workflow logic
│  ├─ privacy/               # Local request masking, response restoration, and model lifecycle
│  │  └─ inference/          # Pure Go Unigram tokenizer and fixed INT8 BERT inference; offline reference fixtures in testdata/
│  ├─ schedule/              # Scheduled chat tasks, delivery target validation, and run history
│  ├─ session/               # Session lifecycle/state
│  ├─ settings/              # User/system settings
│  ├─ skill/                 # Skill catalogs, activation, and embedded SlimeBot guidance in builtin/slimebot/
│  │  └─ builtin/slimebot/references/ # Architecture, storage, data flows, migration, and operations
│  ├─ subagent/              # Persistent agents, scoped messaging, task DAG/CAS, and artifact acceptance
│  ├─ terminal/              # Interactive PTY sessions, replay, and process lifecycle
│  ├─ team/                  # Legacy Agent Team history and compatibility records
│  ├─ usage/                 # Provider-reported token accounting and usage summaries
│  ├─ voice/                 # Local dictation settings, scoped dictionaries, and text cleanup
│  └─ workspace/             # Session file previews, Git status/diffs, and local branch switching
├─ tools/                    # Tool implementations
├─ updater/                  # Release update checking/apply helper
└─ version/                  # Build/version metadata
```

Frontend assets in `frontend/public/provider-icons/` contain the bundled provider logos copied into the desktop renderer.

Frontend structure (`frontend/src`):

```text
frontend/src/
├─ api/                      # HTTP client calls
├─ components/
│  ├─ chat/                  # Chat-specific UI components
│  ├─ home/                  # Home page, scheduled task workspace, and run detail components
│  ├─ settings/              # Settings UI components
│  └─ ui/                    # Shared base UI components
├─ composables/
│  ├─ chat/                  # Chat composables
│  ├─ home/                  # Home composables
│  └─ settings/              # Settings composables
├─ directives/               # Shared Vue directives
├─ pages/                    # Desktop route views
├─ stores/                   # Pinia stores and pure chat session event reduction
├─ styles/                   # Global styles/themes
├─ types/                    # Frontend shared types
└─ utils/                    # Frontend utilities
```

CLI structure (`cli/src`):

```text
cli/src/
├─ api/                      # Backend/API clients
├─ components/               # Ink UI components
├─ controllers/              # CLI flow/control logic
├─ hooks/                    # Ink/React hooks
├─ native/                   # Native bridge wrappers
├─ reducers/                 # Chat, navigation, settings, and console state slices
├─ types/                    # CLI types/interfaces
├─ utils/                    # CLI utilities
└─ ws/                       # WebSocket client logic
```

Desktop structure (`desktop/`):

```text
desktop/
├─ main.cjs                   # Electron process, tray, Go host, and updater
├─ browser.cjs                # Isolated web session and per-chat WebContentsView lifecycle
├─ browser-{automation,bridge}.cjs # Session browser commands, snapshots, and authenticated loopback requests
├─ speech*.cjs                # Local model store, trusted IPC, and isolated native transcribe.cpp worker
├─ preload.cjs                # Narrow IPC bridge for trusted desktop renderer
├─ mac-cli.cjs                # macOS CLI symlinks and managed shell PATH setup
├─ mac-updater.cjs            # Unsigned macOS update download and app bundle replacement
├─ electron-builder.config.cjs # macOS/Windows installer configuration
├─ resources/                 # App and tray icons derived from the project logo
└─ scripts/                   # Backend, ripgrep, icon packaging, and macOS ad hoc signing
```

Quick index (feature -> first place to inspect):

- HTTP route definitions: `internal/server/router/`
- Declarative configuration and SQLite migration: `internal/configstore/`, `internal/config/config.go` (`config.json`, `config.schema.json`, `SLIMEBOT_CONFIG`)
- HTTP controller behavior: `internal/server/controller/`
- Messaging platform gateway and configuration: `internal/platforms/catalog.go`, `internal/platforms/manager.go`, `internal/platforms/adapter_runtime.go`, `internal/platforms/adapter_transport.go`, `internal/app/app.go` (`wirePlatformManager`), `internal/server/controller/message_platform_configs.go`
- QQ Bot reply quotas, text fallback, and proactive continuation: `internal/platforms/qqbot/reply.go`
- Messaging platform commands and conversation history: `internal/platforms/commands.go`, `internal/platforms/command_sessions.go`, `internal/repositories/repo_platform_sessions.go`, `frontend/src/utils/messagePlatformSessions.ts`
- WebSocket server flow: `internal/server/ws/`
- Shared chat wire contract and history timeline: `internal/server/ws/events.go`, `shared/chat-protocol/` (Vue and CLI decoding, projection, and cross-surface golden fixtures)
- Desktop panel widths: `frontend/src/composables/home/useResizablePanel.ts`, `desktop/preload.cjs`, `desktop/main.cjs` (desktop preferences across loopback port changes)
- Desktop inline approvals and questions: `frontend/src/components/chat/ReplyToolSegment.vue`, `PendingApprovalDock.vue`, `PendingQuestionDock.vue`, and shared `toolDock.css` in the same directory
- Integrated terminal: `internal/services/terminal/`, `internal/server/controller/terminal.go`, `internal/server/ws/terminal.go`, `frontend/src/components/chat/TerminalDrawer.vue`
- Voice dictation: `internal/services/voice/`, `internal/server/controller/voice.go`, `desktop/speech.cjs`, `desktop/speech-catalog.json`, `frontend/src/composables/chat/useVoiceInput.ts`, `frontend/src/components/chat/ChatComposer.vue`, `frontend/src/components/settings/SettingsVoiceSection.vue`
- Read-only workspace browser: `internal/services/workspace/`, `internal/server/controller/workspace.go`, `frontend/src/components/chat/WorkspaceDrawer.vue`, `frontend/src/utils/workspaceInspector.ts` (workspace paths and plan directory links)
- Workspace branch switching: `internal/services/workspace/branches.go`, `internal/server/controller/workspace.go`, `frontend/src/components/home/WorkspaceBranchPicker.vue`
- System prompt and built-in SlimeBot skill: `prompts/system_prompt.md`, `internal/services/chat/service_context.go`, `internal/services/skill/builtin/slimebot/SKILL.md`
- ACP agent mode (`slimebot acp`): `internal/acp/agent/`, `internal/app/acp.go`, `internal/app/acp_ws.go` (relays stdio JSON-RPC over loopback `/ws/acp` onto the shared local host; stdout reserved for JSON-RPC and logs redirected to stderr in `cmd/server/main.go`)
- External ACP agents: `internal/acp/client/`, `internal/services/chat/acp.go`, `internal/services/config/acp_config.go`, `internal/repositories/repo_acp_configs.go`, `internal/server/controller/acp_configs.go`, `internal/command/command.go`
- Desktop ACP settings and external engine picker: `frontend/src/components/settings/SettingsACPTab.vue`, `frontend/src/api/acp.ts`, `frontend/src/utils/acp.ts`, `frontend/src/composables/home/useHomeModelSelector.ts`
- Sandbox policy and command isolation: `internal/sandbox/`
- LLM abstraction/provider wiring: `internal/services/llm/` (compatibility aliases and HTTP authentication), `internal/domain/llm_types.go` (provider-neutral values), `internal/services/openai/`, `internal/services/anthropic/`, `internal/services/gemini/`
- Model reasoning capabilities and wire parameters: `internal/services/llm/catalog/`, `internal/services/llm/effort.go`, `internal/services/llm/thinking_plan.go`, `internal/services/llm/refusal_cache.go`
- Prompt cache route policy lives in `internal/services/llm/prompt_cache.go`. See `internal/services/context/prefix.go` for frozen prompts and pinned tools, and `internal/services/context/cache_clock.go` for cache expiry, provider usage anchors, and durable tool stubs.
- Provider presets and model discovery: `internal/services/config/provider_presets.go`, `internal/services/config/llm_discovery.go`, `frontend/src/components/settings/ProviderPresetDialog.vue`, CLI `/provider`
- Turn tool execution: `internal/services/chat/tool_dispatcher.go`, `internal/services/chat/special_tool_handlers.go`, `internal/tools/runtime_context.go` (per-turn dependencies, tool batches, approvals, and special handlers)
- Nested subagent execution: `internal/services/chat/agent_run_subagent.go` (shared executor contract and team lifecycle for cooperative and direct execution)
- Active-turn steering: `internal/services/chat/steering.go`, `internal/services/chat/agent.go`, `AGENT-FLOW.md`
- Composer next-prompt suggestions: `internal/services/chat/prompt_suggestion.go`, `frontend/src/utils/promptSuggestion.ts`, `frontend/src/components/chat/ChatComposer.vue`
- Desktop assistant reply grouping and todo progress: `frontend/src/utils/replyActivity.ts`, `frontend/src/components/chat/AssistantMessageBody.vue`, `frontend/src/components/chat/TodoPanel.vue`, `frontend/src/components/home/WorkspaceUtilityRail.vue`
- Desktop inline HTML visuals and session artifacts: `internal/tools/html_render.go`, `internal/server/controller/html_renders.go`, `frontend/src/components/chat/HtmlRenderCard.vue`
- Desktop composer shortcuts, rich input, and sent user messages: `frontend/src/utils/composerTiptap.ts`, `frontend/src/utils/composerMarkdown.ts`, `frontend/src/components/chat/ChatComposer.vue`, `frontend/src/components/chat/UserMarkdown.vue`
- Desktop composer file drops: `frontend/src/pages/HomePage.vue` handles the drop area, `frontend/src/components/chat/ChatComposer.vue` adds attachments and file references, and `frontend/src/composables/home/useSessionDrafts.ts` retains unsent files.
- Desktop chat Markdown and KaTeX rendering: `frontend/src/utils/markdown.ts`, `frontend/src/utils/markdownMath.ts`, `frontend/src/styles/markdown.css`
- Desktop conversation history navigation: `frontend/src/components/chat/ChatHistoryNav.vue`, `frontend/src/composables/home/useHomeScroll.ts`
- Desktop session opening and progressive history: `frontend/src/stores/chat.ts`, `frontend/src/utils/sessionOpen.ts` (first-frame timing and idle pagination), `internal/server/controller/sessions.go` (optional session metadata and compact tool records), `frontend/src/composables/chat/useToolOutput.ts` (deferred command output)
- Desktop history code highlighting: `frontend/src/utils/markdownHighlight.ts` and `frontend/src/utils/markdownHighlight.worker.ts` (viewport scheduling and off-thread highlighting)
- Conversation pinning and export: `internal/repositories/repo_sessions.go`, `internal/services/session/export.go`, `internal/server/controller/session_export.go`, `frontend/src/components/chat/SessionExportDialog.vue`
- Desktop slash commands for workbench actions and enabled skills: `frontend/src/components/chat/SlashCommandMenu.vue`, `frontend/src/utils/slashCommands.ts`
- Desktop hover and focus tooltips: `frontend/src/directives/tooltip.ts`, `frontend/src/utils/tooltip.ts`, `frontend/src/styles/base.css`
- Background command completion, persistence and manual recovery: `internal/tools/process.go`, `internal/tools/exec.go`, `internal/services/chat/background_tasks.go`, `internal/services/chat/background_recovery.go`, `AGENT-FLOW.md`
- Context compaction: `internal/services/context/`, `internal/repositories/repo_context.go`, `internal/services/chat/context_bridge.go` (raw model steps are separate from UI messages; usage reads never call models; `SLIMEBOT_CONTEXT_COMPACTION=off` bypasses checkpoints while keeping pruning/budget guards)
- Sensitive data masking, encrypted mapping retention and local model lifecycle: `internal/services/privacy/`, `internal/server/controller/privacy.go`, `internal/server/controller/session_privacy.go`
- Smart scanning and encrypted result caching: `internal/services/privacy/smart.go`, `internal/services/privacy/smart_cache.go`
- Placeholder restoration and rejection of individual tool calls with unresolved arguments: `internal/services/privacy/restore.go`, `internal/services/privacy/provider.go`, `internal/services/chat/tool_dispatcher.go`
- Main-session file checkpoints and rollback: `internal/runtime/workspace/checkpoints.go`, `internal/services/chat/file_checkpoints.go`, `internal/server/controller/file_checkpoints.go`, `frontend/src/components/chat/ChatCheckpointDialog.vue`
- Pure Go privacy inference and tokenizer reference tests: `internal/services/privacy/inference/`
- Long-term memory store/service: `internal/services/memory/`, `internal/tools/memory.go`
- Scheduled tasks and execution history: `internal/services/schedule/`, `internal/tools/schedule.go`, `internal/app/schedule_runner.go`, `internal/server/controller/scheduled_tasks.go` (claim/completion use atomic store transactions)
- Scheduled result delivery and recent platform chats: `internal/platforms/proactive.go`, `internal/repositories/repo_platform_sessions.go`, `internal/app/schedule_runner.go` (platform routing, thread metadata, and per-run delivery status)
- Embedded SlimeBot reference guides: `internal/services/skill/builtin/slimebot/` (load individual references with `activate_skill` and its `resource` argument)
- Home scheduled task workspace: `frontend/src/components/home/ScheduledTasksWorkspace.vue`, `frontend/src/components/home/TaskRunTimeline.vue`, `frontend/src/api/schedule.ts` (sidebar entry and `/tasks` route; execution contexts are excluded from ordinary chats)
- Task center API: `internal/app/task_center.go`, `internal/server/controller/task_center.go` (background commands, subagents and scheduled runs)
- Workspace file mentions: `internal/services/workspace/search.go`, `shared/chat-protocol/fileMentions.ts`, `frontend/src/components/chat/ChatComposer.vue`, `cli/src/hooks/useFileMentions.ts`
- Token usage summaries and cache hit rates: `internal/services/usage/`, `internal/services/llm/request_observer.go`, `internal/repositories/repo_usage.go`, `frontend/src/components/settings/SettingsUsageTab.vue`
- Persistent subagents and collaboration: `internal/services/subagent/`, `internal/runtime/agent/`, `internal/runtime/workspace/`, `internal/services/chat/cooperative.go`, `internal/server/controller/cooperative.go` (hidden sessions, durable inbox, budgets, isolated worker artifacts, validation and recoverable integration)
- Desktop collaboration workspace: `frontend/src/components/chat/CooperativePanel.vue`, `frontend/src/api/cooperative.ts` (agents, shared task board, artifacts and pending approvals in chat)
- CLI collaboration: `cli/src/components/CooperativeView.tsx`, `/agents` routing in `cli/src/controllers/commands.ts` and `cli/src/app.tsx`
- Legacy Agent Team compatibility: `internal/services/team/`, `internal/services/chat/team_runtime.go`
- Tool implementations: `internal/tools/`
- Computer Use and cua-driver lifecycle: `internal/services/computer/`, shared tool and service types in `internal/domain/computer_use.go`, `internal/tools/computer.go`, `internal/server/controller/computer_use.go`, `frontend/src/components/settings/SettingsComputerUseTab.vue`, and `cli/src/utils/computer.ts` (`slimebot cua` and Ink `/cua`)
- Update checking/apply flow: `internal/updater/`, `internal/server/controller/update.go`
- Build/version metadata: `internal/version/`
- Desktop settings page UI: `frontend/src/components/settings/`, `frontend/src/composables/settings/`, `frontend/src/pages/`. `SettingsShortcutsTab.vue` edits keyboard bindings including dictation, which is persisted via the voice settings API.
- Desktop memory settings: `frontend/src/components/settings/SettingsMemoryTab.vue`, `frontend/src/api/memory.ts`
- Desktop privacy settings and previews: `frontend/src/components/settings/SettingsPrivacyTab.vue`, `frontend/src/api/privacy.ts`
- Desktop update center and about tab: `frontend/src/components/settings/SettingsUpdateTab.vue`, `frontend/src/components/settings/SettingsAboutTab.vue`, `frontend/src/api/update.ts`
- Vue live chat event reduction: `frontend/src/stores/chatSessionReducer.ts` (pure state transitions), `frontend/src/stores/chatSessionRuntime.ts` (Vue/WebSocket/API side effects)
- Headless CLI and direct commands: `cmd/server/main.go`, `internal/command/`, `internal/clicmd/`, `internal/server/ws/ws_controller.go` (authenticated `/ws/run`, per-turn overrides), `internal/cliapp/cliapp.go` (TUI resume)
- CLI interaction flow: `cmd/cli/`, `cli/src/controllers/`, `cli/src/components/`, `cli/src/ws/`; feature reducers in `cli/src/reducers/` composed by `cli/src/reducer.ts`
- CLI session layout and streaming activity: `cli/src/components/Banner.tsx`, `cli/src/components/EmptySessionView.tsx`, `cli/src/components/Timeline.tsx`, `cli/src/utils/timelineFormat.ts`
- CLI composer history and shortcut labels: `cli/src/hooks/useTextInput.ts`, `cli/src/utils/history.ts`, `cli/src/utils/shortcuts.ts`; desktop platform keys and dictation: `frontend/src/utils/platform.ts`, `frontend/src/utils/shortcuts.ts`, `frontend/src/utils/voiceInput.ts`
- CLI memory command: `/memory` routing in `cli/src/controllers/commands.ts`, API in `cli/src/api/client.ts`
- CLI background task controls: `/background` routing in `cli/src/controllers/commands.ts`, events in `cli/src/hooks/useCliSocket.ts`
- CLI privacy commands: `/privacy` routing in `cli/src/controllers/commands.ts`, parsing and formatting in `cli/src/utils/privacy.ts`
- CLI update view: `cli/src/components/UpdateView.tsx`, `/update` command routing in `cli/src/controllers/commands.ts`
- Prompt templates: `prompts/`
- Release/install packaging: `scripts/`
- GitHub Release automation: `.github/workflows/release.yml`
- Shared local host discovery, client leases, and idle shutdown: `internal/app/local_host.go`, `internal/runtime/daemon_state.go` (`host.json` for managed sessions and `daemon.json` for explicit daemons), `internal/runtime/local_host_client.go`, `internal/cliapp/local_host.go`, `desktop/host-client.cjs`
- Windows desktop backend startup and exit diagnostics: `desktop/backend-diagnostics.cjs`, `desktop/host-client.cjs`, `cmd/server/main.go`
- Background daemon and OS service management: `internal/app/bootstrap.go`, `internal/servicecontrol/`
- Desktop host and loopback token middleware: `internal/app/desktop.go`, `cmd/server/main.go`, `internal/server/middleware/auth_local.go`
- Desktop title bar, settings modal, and inspector: `desktop/main.cjs`, `frontend/src/components/home/HomeHeaderBar.vue`, `frontend/src/components/home/SettingsModal.vue`, `frontend/src/components/home/WorkspaceInspector.vue`, `frontend/src/components/home/WorkspaceUtilityRail.vue`
- Desktop in-app browser: `desktop/browser.cjs`, `desktop/browser-automation.cjs`, `internal/tools/browser.go`, `internal/app/browser_bridge.go`, `frontend/src/components/home/WorkspaceBrowser.vue`, `frontend/src/pages/HomePage.vue`
- Desktop packaging and release: `desktop/`, `.github/workflows/release.yml`
- macOS desktop CLI PATH and update routing: `desktop/mac-cli.cjs`, `desktop/mac-updater.cjs`, `desktop/main.cjs`, `frontend/src/components/settings/SettingsBasicTab.vue`. Bundled CLI updates stop and relaunch the target app via `internal/updater/helper_mac.go` and `internal/updater/stop_mac_app.js`.
- macOS startup folder access and CUA permissions: `desktop/main.cjs`, `internal/server/router/desktop_folders.go`, `frontend/src/pages/HomePage.vue`, `internal/services/computer/mac_driver.go`
- Checkpoint summary sizing and fallback: `internal/services/context/summary.go`, `internal/services/context/service.go`
- Bundled ripgrep binaries for release packages: `third_party/ripgrep/`

Notes:

- Ignore noise directories (for example: `.git/`, `node_modules/`, build outputs) when navigating.
- `web/dist/` is generated output; do not treat it as source of truth for frontend logic.

## Documentation Maintenance

Any repository structure changes must update this file in the same PR.

- If a PR adds, removes, or renames directories relevant to development, update the structure trees and quick index in `AGENTS.md`.
- If module responsibilities move across directories (even without directory renaming), update the corresponding responsibility descriptions.
- PR description must include one of:
  - `Docs sync: AGENTS.md updated`
  - `Docs sync: N/A (<reason>)`

## Build, Test, and Development Commands

- `make deps`: install renderer, Electron, and CLI npm dependencies. Install CLI dependencies from `cli/` so the linked Ink package shares the CLI's React installation.
- `npm run dev`: start Electron with its loopback Go host and a Vite renderer with hot reload.
- `npm run build` or `make build`: build the frontend into `web/dist` and compile the `slimebot` executable with the desktop renderer.
- `make package`: build CLI and ACP archives under `dist/` using the `slimebot_cli` tag.
- `npm run cli`: build the Ink CLI and run the Go CLI entrypoint.
- `make test` or `go test ./...`: run backend tests.
- `npm --prefix frontend test`: run frontend Node tests.
- `npm --prefix cli test`: run CLI Node tests.

## Coding Style & Naming Conventions

Use `gofmt`/`go test` conventions for Go. Keep package names short and lowercase, and place tests beside packages as `*_test.go`. TypeScript uses ES modules; prefer explicit, descriptive component and composable names such as `SettingsLLMTab.vue` and `useHomeScroll.ts`. Keep frontend path aliases under `@/` for `frontend/src`. Preserve existing two-space indentation in Vue/TS files and tab indentation in Go.

## Testing Guidelines

Add focused tests near changed behavior. Backend tests use Go's standard `testing` package. Frontend and CLI tests use Node's built-in test runner with `tsx` loaders. Name TypeScript tests `*.test.ts` and Go tests `*_test.go`. For UI logic, prefer reducer, formatter, store, and utility tests over brittle visual assertions.

Directory-aware test targeting hints:

- Backend changes under `internal/` or `cmd/`: run `go test ./...`
- Frontend changes under `frontend/src`: run `npm --prefix frontend test`
- CLI changes under `cli/src`: run `npm --prefix cli test`
- Optional real privacy-model integration: set `SLIMEBOT_PRIVACY_TEST_MODEL_DIR` to the verified AstrLink Guard model directory, then run `go test ./internal/services/privacy/...`. This covers pure Go inference, publisher tokenizer/ONNX reference fixtures and model lifecycle without Python. Normal tests do not download models.

## Commit & Pull Request Guidelines

Recent history uses concise messages like `update: 更新版本号`, `update: 支持一条命令安装`, and `update: 前端ai消息中的代码块新增复制按钮`; follow `type: short summary`, usually `update:` for incremental changes. Keep summaries short, imperative or noun-phrase style, and prefer Chinese descriptions consistent with the existing history. Merge commits may keep the hosting platform's default format, for example `Merge branch 'dev/1.26.0'` or `Merge pull request #29 from natsuz0ra/dev/1.25.0`.

Use release branch names in the `dev/x.y.z` format, matching existing branches such as `dev/1.24.0`, `dev/1.25.0`, and `dev/1.26.0`. For patch releases, continue the same pattern, for example `dev/1.26.1`. Use other prefixes only when the branch is not a release/version branch and the purpose is clear.

Pull requests should include a clear summary, test commands run, linked issues when available, and screenshots or short recordings for visible Desktop/CLI UI changes.

## Release Publishing Notes

Official Release packages are built on GitHub Actions, not locally. CI and Release both use Node.js 24. Linux CI installs ripgrep before running Go integration tests. After a release branch such as `dev/1.27.1` is merged into `main`, create and push the matching stable tag from the merged `main` commit:

```bash
git checkout main
git pull origin main
git tag v1.27.1
git push origin v1.27.1
```

Pushing a stable version tag of the form `vX.Y.Z` triggers packaging and publishing in `.github/workflows/release.yml`. The workflow runs `scripts/package-release.sh` and uploads the macOS and Windows desktop installers to the same GitHub Release. Branch pushes trigger CI checks. Local packaging commands may be used for verification.

Release PR descriptions should use the existing Chinese numbered-list style and include the verification commands that were actually run:

```markdown
1. 更新版本号或修复摘要
2. 关键行为变更
3. 测试或文档补充

验证：
- npm --prefix cli test
- go test ./...
```

GitHub Release notes should use the current bilingual format:

```markdown
## English

- Short user-facing release note.

## 中文

- 简短的面向用户的发布说明。
```

## Security & Configuration Tips

Runtime data defaults to `~/.slimebot`. Keep `config.cfg`, runtime `config.json`, legacy `.env`, SQLite data, uploads, credentials, and local `.slimebot` directories out of commits. Desktop and CLI hosts listen on ephemeral loopback ports with per-process tokens.
