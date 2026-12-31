# 对话执行控制

## 运行中追加变更

桌面端生成回复时，可以继续在输入框输入文字。按 Enter 或点击发送，会将文字追加到当前任务。停止按钮仍独立可用。CLI 在执行中也接受文本输入。运行中暂不支持追加附件。

服务端返回 `start.turnId`。客户端提交 `steer` 时，必须带上会话 ID、目标 turn ID 和独立的 submission ID。相同 submission ID 的重试只保存一次；目标轮次已结束时会拒绝变更，不会将文字自动转交给下一轮。

已接收的文字先写入会话历史，再返回 `steer_accepted`。当消息进入当前轮的模型上下文时，后端返回 `steer_applied` 并记录时序锚点，桌面端据此在工具分段之间显示用户消息。收起过程或重新打开历史后仍可看到消息。正在执行的工具先返回结果，尚未执行的旧工具调用会跳过。待审批的操作会退出等待，让模型根据最新要求重新决定。

追加变更不会更改本轮的模型、工作目录、计划模式或权限设置。停止任务后，已接收的文字仍保留在历史中。桌面端拒绝的变更显示为发送失败；CLI 保留未发送的文字，便于重新提交。

实现入口：`internal/services/chat/steering.go`、`internal/services/chat/agent.go` 和 `internal/server/ws/ws_controller.go`。

行为参考 [Codex App Server 的 turn/steer 协议](https://learn.chatgpt.com/docs/app-server#steer-an-active-turn)。SlimeBot 使用自己的 Go 执行循环与会话存储，不依赖 Codex 服务。

验证覆盖目标轮次、重试去重、会话互斥、最终回复前到达的变更、旧工具调用和审批等待。桌面端与 CLI 协议测试确认追加变更不会结束当前流。

## 后台任务完成后自动继续

Agent 执行命令超过前台等待时间时，命令会转入托管后台，返回 `process_id`。默认等待 10 秒，也可以用 `yield_time_ms` 指定 0 至 30,000 毫秒。明确设置 `background: true` 会立即返回。命令只启动一次，转入后台不会重新执行。

模型收到后台任务 ID 后，可以先结束本轮回复。命令完成时，服务端会将结果作为工具输出交给同一会话，再自动继续任务。新回复和工具输出都保存到会话历史。这里的异步任务覆盖 `exec` 命令，不会把模型本身的推理请求迁移到后台。

普通交互会话连续两批只调用 `process__status` 或 `process__inspect`、结果完全相同且仍有自动唤醒的进程时，调度器最多等待 45 秒再请求模型。用户追加消息、后台任务完成或取消本轮均可中断等待。等待不占用工具执行槽，也不会停止后台进程。混合其他操作的批次和协作任务不进入该等待。

`process__inspect` 一次最多检查 32 个目标，支持会话内的进程 ID 和沙箱允许读取的文件或目录路径。它只返回状态、大小、类型和修改时间等元数据，不执行 Shell。日志内容通过 `file_read__read` 的 `offset` 读取。模型上下文会简写重复的只读结果，对确认只追加了新行的完整文件读取仅展示增量。原始记录保留。

桌面端关闭窗口后（应用常驻托盘），后台任务仍由本地 Go 宿主运行。重新打开会话时，可以恢复任务状态和进行中的回复。后续操作需要审批时，会等待用户；重连后仍可批准或拒绝。CLI 可用 `/background` 查看任务，或用 `/background stop` 停止当前会话的后台任务。桌面端输入区也提供停止后台任务的按钮。

自动继续会等待前一轮的结束事件发出，并让已排队的用户消息先执行。同一会话的两个 Agent 循环不会同时修改历史。完成结果会读取最新会话内容，也会保留用户后来追加的要求。后续操作重新检查沙箱和审批设置，审批权限只能保留或收紧。

停止后台任务会取消排队中的自动继续；已经开始的后续轮次也会停止。停止当前生成时，同一会话的后台任务一并取消。单个托管命令最长运行 10 分钟；命令进入自动后台流程且未指定 `timeout_ms` 时，默认采用该上限。每个会话最多同时托管 128 个命令，连续自动唤醒最多递进 16 轮。达到递进上限时，工具结果的 `wake_on_completion` 为 `false`，需要用户手动继续。

后台运行要求 SlimeBot 宿主进程保持启动。退出桌面应用或 CLI 独立进程会停止托管命令，但命令、运行参数和已捕获结果会保存在数据库中。启动时，未结束的执行统一标记为 `interrupted`，绝不自动重跑。CLI 可用 `/background` 查看记录、明确重试或将已保存的结果交给 Agent 继续对话。手动重试本身不会自动续聊。

实现入口：`internal/tools/process.go`、`internal/tools/exec.go`、`internal/services/chat/background_tasks.go`、`internal/services/chat/background_recovery.go` 和 `internal/server/ws/ws_controller.go`。进程退出回调触发自动继续，不靠定时查询进程状态。

命令运行期间，每路输出最多保留 64 KiB。超出部分会丢弃并标记截断，避免长任务的持续日志占满内存。

参考 [Codex 的独立工具输出入口](https://learn.chatgpt.com/docs/app-server#start-a-turn)：工具结果仍以工具输出身份进入上下文，不作为新的用户授权。SlimeBot 自行管理任务、事件、会话互斥与完成后的执行。

集成测试覆盖真实命令、结束本轮后继续、断开连接、重新订阅、审批拒绝、排队用户消息优先、取消和结果持久化。模型请求使用本机测试桩，不访问真实模型厂商。

## 下一轮提示词建议

普通对话回合正常结束后，后端会基于最近上下文异步生成一条简短的下一轮提示词建议，并通过独立投递队列在 `done` 事件之后发送 `prompt_suggestion`。若用户在建议返回前发起新回合，旧建议会被自动取消并丢弃。桌面端仅在输入框为空且会话空闲时以淡色幽灵文本与 `⇥ Tab` 按钮展示，按 `Tab` 键即可一键填入，按 `Esc` 或直接输入会立即隐藏。

实现入口：`internal/services/chat/prompt_suggestion.go`、`frontend/src/utils/promptSuggestion.ts` 和 `frontend/src/components/chat/ChatComposer.vue`。

## 任务中心与 Token 用量

桌面端任务中心展示定时任务和运行记录，支持按任务和执行状态筛选，并可查看每次执行的结果和时间轴。

模型厂商在成功响应中上报的非零 Token 用量会逐次保存，覆盖主对话、工具循环、上下文压缩、标题生成、审批和子代理。桌面端「设置 → 用量」和 CLI `/usage` 可按会话、模型或项目汇总。缓存命中率为缓存读取 Token 占全部输入 Token 的比例。OpenAI 和 Gemini 的输入已包含缓存读取，Anthropic 的全部输入还要计入单独上报的缓存读取与写入。只有成功且上报用量的请求计入统计。

实现入口：`internal/app/task_center.go`、`internal/server/controller/task_center.go`、`frontend/src/components/home/ScheduledTasksWorkspace.vue`、`internal/services/usage/`、`internal/services/llm/request_observer.go` 和 `frontend/src/components/settings/SettingsUsageTab.vue`。
