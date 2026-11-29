<p align="center">
  <strong>简体中文</strong> | <a href="ARCHITECTURE.en.md">English</a>
</p>

# SlimeBot 架构说明

SlimeBot 采用**分层单体 + 单二进制部署 + 多端共享后端**架构：Go 后端同时承载核心 Agent 编排、工具沙盒、持久化与外部集成；Web UI（Vue 3，构建后经 `go:embed` 内嵌）、桌面端（Electron）、终端 CLI（React + Ink，驱动 Go Headless 进程）、Telegram 以及外部 ACP 客户端共用同一套应用服务与数据存储。

---

## 1. 整体逻辑架构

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
|   TurnRecorder (可靠持久化 / TurnPersistenceError)  |  EventSink (最佳努力推送)          |
+-------------------------------------------+-------------------------------------------+
                                            |
                                            v
+---------------------------------------------------------------------------------------+
|                           Agent Execution & Runtime                                   |
|   AgentLoop  ->  ToolDispatcher + Special Handlers + Parallel Jobs (per-job ctx)      |
|   TurnToolRuntime (消费方小接口)  |  SubagentExecutor (Cooperative / Direct)            |
|   Context Service | Sandbox Policy | Privacy Masking | Steering | Background Tasks    |
+-------------------------------------------+-------------------------------------------+
                                            |
                                            v
+---------------------------------------------------------------------------------------+
|                             Domain & Infrastructure                                   |
|   internal/domain (中立领域模型与值类型，零内部包依赖)                                      |
|   internal/repositories (SQLite / GORM / schema_migrations / 原子事务)                 |
|   LLM Providers (ResolveProvider / ProviderCapabilities / 阶段超时流式 HTTP)            |
|   MCP Client | ACP Client | File Checkpoints | Terminal PTY | Workspace Git/Files     |
+---------------------------------------------------------------------------------------+
```

### 设计原则

1. **严格单向依赖**：`internal/domain` 不依赖任何内部包；`internal/repositories` 与 `internal/tools` 对 `internal/services/*` 零依赖，工具层通过消费方小接口接入记忆、定时任务与技能能力。
2. **显式手工装配**：`internal/app` 作为唯一的 Composition Root，通过 `ChatServiceDeps` 一次性显式构造依赖，构造失败自动回滚已分配资源，退出时按“停止接收 → 等待 Scheduler/后台任务落库 → 关闭终端与外部连接 → 关闭数据库与运行时锁”顺序清理。
3. **协议单一来源**：Go 结构体定义出站 WebSocket 事件，零依赖的 `shared/chat-protocol/` 承载 TypeScript 事件联合类型、共享解码器、历史时间线投影器与三端共享 golden fixtures。
4. **纯状态归约 + 副作用壳**：Web 前端与 Ink CLI 均将流式事件归约与副作用（Socket、HTTP、Toast、终端控制）解耦，保证实时流式结果与刷新后的历史重放一致。

---

## 2. 一次对话回合（Chat Turn）的数据流

所有入口（WebSocket 普通对话与编辑重发、ACP Agent Bridge、Telegram Dispatcher、Scheduled Runner）统一构造 `ChatTurnRequest` 调用 `ChatService.RunTurn`：

```text
ChatTurnRequest
  │
  ├─ 1. 会话互斥与引擎选择 (resolveTurnEngine)
  │     ├─ LocalTurnEngine       ──▶ 本地 Context + AgentLoop + Skill/Memory/Compaction
  │     └─ ExternalACPTurnEngine ──▶ 外部 ACP Agent 进程桥接（按引擎能力跳过本地上下文与后台学习）
  │
  ├─ 2. 执行阶段 (AgentLoop + ToolDispatcher)
  │     ├─ 流式调用 LLM (ResolveProvider + ProviderCapabilities + Privacy 脱敏/还原)
  │     ├─ 特殊工具按独立 Handler 串行执行 (cooperative / context_read / plan_* / activate_skill / ask_questions)
  │     ├─ 普通内置/MCP/Subagent 工具经 TurnToolRuntime 并行执行（每个 goroutine 独立 jobCtx，审批提权不串权）
  │     └─ 运行中 Steering 抢占排队与后台命令托管（详见 AGENT-FLOW.md）
  │
  ├─ 3. 双通道记录与推送
  │     ├─ TurnRecorder：工具调用、思考过程等可靠落库；失败返回 TurnPersistenceError
  │     └─ EventSink：向客户端流式推送；断线只记录 PushFailed，不阻断后台执行与持久化
  │
  └─ 4. 原子完成 (CompleteChatTurn)
        ├─ 中断场景下使用带 10s 超时的 context.WithoutCancel 完成收尾
        └─ 单一 SQLite 事务内完成：幂等去重(session_id, request_id) → 关闭未结束记录 → 写入 assistant → 绑定 tool/thinking/context
```

---

## 3. 后端核心模块

| 层级 | 目录 | 核心职责 |
| --- | --- | --- |
| 入口与引导 | `cmd/server`、`cmd/cli`、`internal/app` | 启动模式（Server / Desktop / CLI Headless / ACP Agent）、配置校验（`config.LoadValidated`）、显式装配（`Core` / `App`）与优雅关停 |
| 传输与适配 | `internal/server/router`、`controller`、`ws`、`apierrors` | Chi REST 路由、统一错误码映射与内部错误脱敏（`apierrors.MapError`）、单 writer WebSocket 循环与审批 Broker |
| 平台与协议桥 | `internal/platforms/telegram`、`internal/acp/{agent,client}`、`internal/mcp` | Telegram Bot 轮询与审批、双向 ACP（作为 Agent 对外提供服务 + 作为 Client 调度外部 Agent）、MCP 工具接入 |
| 对话与 Agent | `internal/services/chat`、`context`、`llm`、`openai`、`anthropic` | 回合编排、工具分派、子代理统一执行端口（`SubagentExecutor`）、上下文预算与压缩、显式 Provider 解析与阶段超时流式 HTTP |
| 工具与安全 | `internal/tools`、`internal/sandbox`、`internal/services/privacy` | 内置文件/命令/网络/桌面/记忆/调度工具、`TurnToolRuntime` 视图隔离、沙盒策略、本地规则 + 纯 Go INT8 BERT 脱敏 |
| 协作与工作台 | `internal/services/subagent`、`runtime/{agent,workspace}`、`terminal`、`workspace` | 持久化子代理与隔离 Git Worktree、文件检查点与回滚、集成 PTY 终端、只读工作区文件与 Git 差异 |
| 调度与用量 | `internal/services/schedule`、`usage`、`memory`、`skill` | 时区/DST 感知 Cron、`Claim/Complete` 原子事务与 `Scheduler.Stop/Wait`、Token 用量统计与会话预算、文件记忆、技能运行时 |
| 领域与存储 | `internal/domain`、`internal/repositories` | 零服务依赖的领域模型与中立 LLM 值类型、SQLite 单连接池、`schema_migrations` 版本化单向迁移与崩溃恢复 |

---

## 4. 跨端共享协议与客户端架构

### 4.1 共享协议包（`shared/chat-protocol/`）

`shared/chat-protocol/` 不依赖 DOM、Node、Vue 或 Ink，直接被前端 Vite 与 CLI tsup 打包进产物：

- `events.ts`：定义全部服务端 WebSocket 事件的 discriminated union 与字段校验器。
- `dispatch.ts`：共享事件解码、字段归一化与诊断（未知帧/畸形帧可观测告警）。
- `timeline.ts`：统一 `TOOL_CALL` / `THINKING` / `PLAN_START` / `PLAN_END` 标记解析与历史时间线投影（`projectChatHistory`），以有序数组保留多段子代理思考。
- `fixtures/`：`ws-events.golden.json`、`timeline.golden.json`、`turn-consistency.json`，由 Go、Vue、CLI 三端测试共同校验，防止协议与时间线漂移。

### 4.2 Vue 3 Web 前端（`frontend/src/`）

- **纯归约 + 副作用分离**：`stores/chatSessionReducer.ts` 集中维护消息、回复批次、工具、思考、计划与审批状态不变量；`stores/chatSessionRuntime.ts` 负责按会话隔离的 WebSocket 生命周期、API 请求与通知副作用。
- **构建产物**：`vue-tsc -b && vite build` 输出至 `web/dist/`，编译 Go 服务端时通过 `web/embed.go` 内嵌进单二进制。

### 4.3 React + Ink CLI（`cli/src/`）

- **分域 Reducer Slices**：`reducer.ts` 作为轻量根组合，将状态拆分为 `reducers/chatReducer.ts`、`navigationReducer.ts`、`settingsReducer.ts`、`consoleReducer.ts`。
- **控制器与会话一致性**：独立抽离 `controllers/sessionRequests.ts`（`sessionId + generation` 防快速切会话过期覆盖）、`memoryConsole.ts`、`updateController.ts`、`workspaceConsole.ts`；`ws/socket.ts` 具备异常断线收尾、指数退避重连与自动重新订阅补拉历史能力。
- **产物**：经 `tsup` 打成自包含单文件 ESM bundle，由 Go Headless 进程拉起并经本地回环 Token 认证。

### 4.4 Electron 桌面端（`desktop/`）

Electron 主进程负责窗口、系统托盘与更新桥接，启动本地回环 Go Host（`NewDesktop` + 一次性随机 Token），复用内嵌的同一套 Web 前端，无登录弹窗。

---

## 5. 质量门禁与构建验证

- 本地统一验证：`npm run verify`（或 `make verify`），依次执行 `go vet ./...`、`go test ./...`、`npm --prefix frontend test`、`npm --prefix cli test`。
- 持续集成：`.github/workflows/ci.yml` 在 PR 与 `main` / `dev/**` 推送时运行 Go（含 WS race 测试）、前端测试与构建、CLI 构建与测试；`.github/workflows/release.yml` 在推送 `vX.Y.Z` 标签后构建跨平台 Release 归档。

---

## 6. 延伸阅读

- [运行中调整任务、后台任务自动继续与任务中心](AGENT-FLOW.md)
- [仓库目录结构与开发规范](AGENTS.md)
