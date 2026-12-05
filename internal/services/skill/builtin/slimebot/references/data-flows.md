# 消息、上下文和任务投递

## 一轮对话

1. 桌面、CLI、ACP、消息平台和调度器把输入交给 ChatService。服务解析会话、工作目录、模型和审批模式，处理附件，并为普通本地模型运行准备系统指令、技能目录和历史。
2. `messages` 保存用户可见的历史。助手消息可包含工具调用、思考和计划标记，`tool_call_records` 与 `thinking_records` 保存各阶段的记录。
3. `context_entries` 保存实际进入模型请求的消息与工具结果。每条记录有 `scope_id`、`message_seq`、`source_message_id`、`fidelity` 和 JSON `payload`。旧历史以 `legacy_replay` 重建，已捕获的输入与响应使用 `exact`。上下文摘要由 `context_checkpoints` 管理。压缩或裁剪的结果影响后续模型请求，桌面和 CLI 仍读取原有聊天历史。
4. 投影没有条目时，`applyContextCompression` 使用 `historyToChatMessages` 重放历史。下次本地模型运行会从历史创建投影。获取用量或显示历史时可以读取已有记录。

## 消息平台会话

每条入站消息带平台、配置 ID、聊天和可选话题 ID。消息分发器将这四个字段按 Go 的 `%q/%q/%q/%q` 格式组合后计算 SHA-256，得到 `platform_sessions.conversation`。同一键最多有一个活动会话，`/new` 可建立新历史，`/resume` 可切换旧历史。平台会话存储在 `sessions` 和 `messages` 中。

处理入站消息时，分发器在会话绑定上写入明文 `platform`、`config_id`、`chat_id`、`thread_id` 和 `last_active_at`。旧数据库的路由会随新消息补齐。新建 `origin` 任务时，工具从该轮入站路由保存原始目标。已有平台会话也可用 `session_id` 查到原始目标。凭据和短期令牌留在适配器中。

## 定时任务

桌面宿主和 daemon 每 30 秒检查到期任务。调度服务用事务领取任务并建立 `running` 记录，为本次执行建立新的 `task_run` 会话。执行时读取当前任务设置，并在未指定工作目录时回退到源会话目录。独立的执行会话可从运行详情打开。

执行后清除回答中的历史标记，再检查投递目标。外部投递且成功回答严格等于 `[SILENT]` 时记录 `skipped_silent`。其余结果按平台限制分段发送，临时失败在总计 30 秒预算内可等 2 秒再试一次。已成功发送部分文字时不重发整份结果。

最终在同一个事务内写入运行结果与任务计数。执行状态写入 `status`，投递状态写入 `delivery_status`。如执行成功、平台断开，运行仍为 `ok`，同时记录 `failed` 和公开可读的投递错误。重启时中断遗留的 `running` 记录并恢复调度。
