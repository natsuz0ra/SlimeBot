<p align="center">
  <strong>简体中文</strong> | <a href="ARCHITECTURE.en.md">English</a>
</p>

# SlimeBot 架构说明

SlimeBot 提供 **Electron + Vue 3** 桌面应用、**React + Ink** 终端 CLI，以及通过标准输入输出通信的 **ACP Agent**。各入口共用 Go 应用服务、26 平台消息网关、工具沙盒与 SQLite 存储。

---

## 1. 整体逻辑架构

```text
                    +---------------------------------------------------------+
                    |                    Client Surfaces                      |
                    |  Electron + Vue 3  |  Ink CLI  |  26 IM Platforms / ACP |
                    +---------+----------+-----+-----+------------+-----------+
                              | REST / WS      | Loopback         | Gateway / JSON-RPC
                              v                v                  v
+-----------------------------------------------------------------------------------------+
|                           Surface Adapters & Transport                                  |
|   HTTP Controller (apierrors.MapError) | WS Controller (typed events) | Platforms / ACP |
+---------------------------------------------+-------------------------------------------+
                                              | ChatTurnRequest + EventSink
                                              v
+-----------------------------------------------------------------------------------------+
|                         Application Layer (ChatService)                                 |
|   RunTurn  ->  TurnEngine (Local Agent / External ACP)                                  |
|   TurnRecorder (可靠持久化 / TurnPersistenceError)  |  EventSink (最佳努力推送)            |
+---------------------------------------------+-------------------------------------------+
                                              |
                                              v
+-----------------------------------------------------------------------------------------+
|                           Agent Execution & Runtime                                     |
|   AgentLoop  ->  ToolDispatcher + Special Handlers + Parallel Jobs (per-job ctx)        |
|   TurnToolRuntime (消费方小接口)  |  SubagentExecutor (Cooperative / Direct)              |
|   Context Service | Sandbox Policy | Privacy Masking | Steering | Background Tasks      |
+---------------------------------------------+-------------------------------------------+
                                              |
                                              v
+-----------------------------------------------------------------------------------------+
|                             Domain & Infrastructure                                     |
|   internal/domain (中立领域模型与值类型，零内部包依赖)                                        |
|   internal/repositories (SQLite / GORM / schema_migrations / 原子事务)                   |
|   LLM Providers (OpenAI / Anthropic / Native Gemini / models.dev Catalog / Thinking)    |
|   MCP Client | ACP Client | File Checkpoints | Terminal PTY | Workspace Git & Files     |
+-----------------------------------------------------------------------------------------+
```

### 设计原则

1. **严格单向依赖**：`internal/domain` 不依赖任何内部包；`internal/repositories` 与 `internal/tools` 对 `internal/services/*` 零依赖，工具层通过消费方小接口接入记忆、定时任务与技能能力。
2. **显式手工装配**：`internal/app` 作为唯一的 Composition Root，通过 `ChatServiceDeps` 一次性显式构造依赖，构造失败自动回滚已分配资源，退出时按“停止接收 → 等待 Scheduler/后台任务落库 → 关闭终端与外部连接 → 关闭数据库与运行时锁”顺序清理。
3. **协议单一来源**：Go 结构体定义出站 WebSocket 事件，零依赖的 `shared/chat-protocol/` 承载 TypeScript 事件联合类型、共享解码器、历史时间线投影器、工作区 `@` 文件引用工具与三端共享 golden fixtures。
4. **纯状态归约 + 副作用壳**：桌面渲染层和 Ink CLI 均将流式事件归约与副作用（Socket、HTTP、Toast、终端控制）解耦，保证实时流式结果与刷新后的历史重放一致。

---

## 2. 一次对话回合（Chat Turn）的数据流

所有入口（WebSocket 普通对话与编辑重发、ACP Agent Bridge、26 平台消息网关、Scheduled Runner）统一构造 `ChatTurnRequest` 调用 `ChatService.RunTurn`：

```text
ChatTurnRequest
  │
  ├─ 1. 会话互斥与引擎选择 (resolveTurnEngine)
  │     ├─ LocalTurnEngine       ──▶ 本地 Context + AgentLoop + Skill/Memory/Compaction
  │     └─ ExternalACPTurnEngine ──▶ 外部 ACP Agent 进程桥接（按引擎能力跳过本地上下文与后台学习）
  │
  ├─ 2. 执行阶段 (AgentLoop + ToolDispatcher)
  │     ├─ 流式调用 LLM (ResolveProvider + ThinkingPlan + Privacy 脱敏/还原)
  │     ├─ 特殊工具按独立 Handler 串行执行 (cooperative / context_read / plan_* / activate_skill / ask_questions)
  │     ├─ 普通内置/MCP/Subagent 工具经 TurnToolRuntime 并行执行（每个 goroutine 独立 jobCtx，审批提权不串权）
  │     └─ 运行中 Steering 抢占排队与后台命令托管（详见 AGENT-FLOW.md）
  │
  ├─ 3. 双通道记录与推送
  │     ├─ TurnRecorder：工具调用、思考过程等可靠落库；失败返回 TurnPersistenceError
  │     └─ EventSink：向客户端流式推送；断线只记录 PushFailed，不阻断后台执行与持久化
  │
  └─ 4. 原子完成与后续异步建议 (CompleteChatTurn)
        ├─ 中断场景下使用带 10s 超时的 context.WithoutCancel 完成收尾
        ├─ 单一 SQLite 事务内完成：幂等去重(session_id, request_id) → 关闭未结束记录 → 写入 assistant → 绑定 tool/thinking/context
        └─ 普通回合结束后在独立投递通道中异步生成 `prompt_suggestion`（严格位于 `done` 之后，新回合发起即取消旧建议）
```

---

## 3. 后端核心模块

| 层级 | 目录 | 核心职责 |
| --- | --- | --- |
| 入口与引导 | `cmd/server`、`cmd/cli`、`internal/app` | 启动模式（Desktop Host / CLI Headless / ACP Agent）、配置校验（`config.LoadValidated`）、显式装配（`Core` / `App`）与优雅关停 |
| 传输与适配 | `internal/server/router`、`controller`、`ws`、`apierrors` | Chi REST 路由、统一错误码映射与内部错误脱敏（`apierrors.MapError`）、单 writer WebSocket 循环与审批 Broker |
| 平台与协议桥 | `internal/platforms/*`、`internal/acp/{agent,client}`、`internal/mcp` | 26 平台统一消息网关与访问策略/审批按钮、双向 ACP（对外作为 `slimebot acp` Agent + 对内调度外部 ACP Agent）、MCP 工具池 |
| 对话与 LLM | `internal/services/chat`、`context`、`llm`、`openai`、`anthropic`、`gemini` | 回合编排、工具分派、提示词建议、子代理统一执行端口（`SubagentExecutor`）、上下文预算与压缩、62 供应商预设、原生 Gemini / OpenAI / Anthropic 协议、`models.dev` 能力目录与思考强度规划 |
| 工具与安全 | `internal/tools`、`internal/sandbox`、`internal/services/privacy` | 内置文件/命令/网络/桌面/记忆/调度工具、`TurnToolRuntime` 视图隔离、OS 沙盒策略、本地规则 + 纯 Go INT8 BERT 脱敏与加密映射生命周期 |
| 协作与工作台 | `internal/services/subagent`、`runtime/{agent,workspace}`、`terminal`、`workspace` | 持久化子代理与隔离 Git Worktree、文件检查点与回滚、集成 PTY 终端、只读工作区文件、文件搜索、Git 差异与本地分支切换 |
| 调度与用量 | `internal/services/schedule`、`usage`、`memory`、`skill` | 时区/DST 感知 Cron、`Claim/Complete` 原子事务与 `Scheduler.Stop/Wait`、Token 用量与缓存命中率统计、文件记忆、技能运行时（含内置 SlimeBot 引导技能） |
| 领域与存储 | `internal/domain`、`internal/repositories` | 零服务依赖的领域模型与中立 LLM 值类型、SQLite 单连接池、`schema_migrations` 版本化单向迁移与崩溃恢复 |

---

## 4. 跨端共享协议与客户端架构

### 4.1 共享协议包（`shared/chat-protocol/`）

`shared/chat-protocol/` 不依赖 DOM、Node、Vue 或 Ink，直接被前端 Vite 与 CLI tsup 打包进产物：

- `events.ts`：定义全部服务端 WebSocket 事件（含 `prompt_suggestion`、`todo_update`、`steer_*` 等）的 discriminated union 与字段校验器。
- `dispatch.ts`：共享事件解码、字段归一化与诊断（未知帧/畸形帧可观测告警）。
- `timeline.ts`：统一 `TOOL_CALL` / `THINKING` / `STEERING` / `PLAN_START` / `PLAN_END` 标记解析与历史时间线投影（`projectChatHistory`），以有序数组保留多段子代理思考。
- `fileMentions.ts`：桌面端与 CLI 共用的 `@` 工作区文件引用解析与补全辅助逻辑。
- `fixtures/`：`ws-events.golden.json`、`timeline.golden.json`、`turn-consistency.json`，由 Go、Vue、CLI 三端测试共同校验，防止协议与时间线漂移。

### 4.2 Vue 3 桌面渲染层（`frontend/src/`）

- **纯归约 + 副作用分离**：`stores/chatSessionReducer.ts` 集中维护消息、回复批次、工具、思考、计划与审批状态不变量；`stores/chatSessionRuntime.ts` 负责按会话隔离的 WebSocket 生命周期、流式 `chunk` 帧合批（`requestAnimationFrame`）、API 请求与通知副作用。
- **桌面工作台布局**：磨砂玻璃侧边栏、顶部 `[项目 / 会话]` 面包屑标题栏、可拖拽右侧工作区功能卡（Git 分支切换、变更统计、文件检查点、子代理与任务清单）、侧边检查器（Diff / 文件 / 协作面板）与底部集成终端。
- **构建产物**：`vue-tsc -b && vite build` 输出至 `web/dist/`，桌面宿主通过 `web/embed.go` 内嵌资源。CLI 和 ACP 发布包使用 `slimebot_cli` 构建标签，跳过桌面资源。

### 4.3 React + Ink CLI（`cli/src/`）

- **分域 Reducer Slices**：`reducer.ts` 作为轻量根组合，将状态拆分为 `reducers/chatReducer.ts`、`navigationReducer.ts`、`settingsReducer.ts`、`consoleReducer.ts`。
- **控制器与会话一致性**：独立抽离 `controllers/sessionRequests.ts`（`sessionId + generation` 防快速切会话过期覆盖）、`memoryConsole.ts`、`updateController.ts`、`workspaceConsole.ts`；支持 `@` 文件引用与 `/provider`、`/agents`、`/background`、`/memory`、`/privacy`、`/update` 等斜杠命令；`ws/socket.ts` 具备异常断线收尾、指数退避重连与自动重新订阅补拉历史能力。
- **产物**：经 `tsup` 打成自包含单文件 ESM bundle，由 Go Headless 进程拉起并经本地回环 Token 认证。

### 4.4 Electron 桌面端（`desktop/`）

Electron 主进程管理窗口状态记忆、系统托盘、原生剪贴板与桌面自动更新。启动时通过标准输入把随机令牌传给本地 Go 宿主，并为渲染层的 HTTP 和 WebSocket 请求注入令牌；CLI 本地桥接使用独立令牌。Windows 安装器内置 `slimebot` CLI 并可选注册至用户 `PATH`。

---

## 5. 质量门禁与构建验证

- 本地统一验证：`npm run verify`（或 `make verify`），依次执行 `go vet ./...`、`go test ./...`、`npm --prefix frontend test`、`npm --prefix cli test`。
- 持续集成：`.github/workflows/ci.yml` 在 PR 与 `main` / `dev/**` 推送时运行 Go（含 WS race 测试）、前端测试与构建、CLI 构建与测试；`.github/workflows/release.yml` 仅在推送 `vX.Y.Z` 版本标签后构建跨平台 Release 归档与 macOS / Windows 桌面安装包。

---

## 6. 延伸阅读

- [运行中调整任务、后台任务自动继续与任务中心](AGENT-FLOW.md)
- [仓库目录结构与开发规范](AGENTS.md)
