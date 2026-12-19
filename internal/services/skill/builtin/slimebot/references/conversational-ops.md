# 用对话管理 SlimeBot

## macOS 目录与 CUA 授权

桌面端启动时检查桌面、文稿和下载目录。消息平台任务无法读取文件时，先确认具体路径和报错，再检查「系统设置 → 隐私与安全性 → 文件与文件夹」中对应应用的目录权限。其他受保护目录可能需要单独授权。

首次安装 CUA 后，CuaDriver 会引导用户授予辅助功能和屏幕录制权限。安装成功不代表授权完成。若未出现引导或操作失败，运行 `slimebot cua doctor` 排查，在「隐私与安全性」中检查 CuaDriver 缺少的权限，按系统提示重启后重新自检。

## QQ Bot 回复额度与主动续发

每条入站消息的被动回复预算为单聊 4 条、群聊 5 条，有效期 60 分钟。进度、审批和最终答复的各个分片共用额度。复杂任务最多给一次简短进度，关键结果放在最终答复中。SlimeBot 自动分片和计数，模型无需自行拆分或推算剩余额度。

在消息平台的 QQ Bot 设置中调整「允许主动续发最终答复」（`allowProactiveContinuation`）。新配置和未设置该字段的旧配置默认开启，显式关闭会保留。以当前会话的运行时提示为准。开启时可完整作答，被动回复过期或额度耗尽后仅向同一单聊或群聊主动续发剩余的最终正文，仍受 QQ 接收设置、权限和频率限制。关闭时结论优先、尽量简短，超出部分可能被截断。主动续发不适用于审批、密钥请求、进度、频道或频道私信。QQ 私聊和群聊的定时推送独立使用主动消息，无需近期入站消息。

## 定时任务

用 `schedule__create` 提交 `name`、`prompt` 和 `schedule_kind`。把“晚上九点”“工作日”等自然语言换成明确的时间与时区。

| `schedule_kind` | 参数 |
| --- | --- |
| `once` | `run_at`，使用 RFC 3339 时间戳，带时区偏移。 |
| `interval` | `interval_minutes`，正整数。 |
| `cron` | `cron_expr`，5 字段表达式。用 `timezone` 指定 IANA 时区，如 `Asia/Shanghai`。默认 `Local`。 |

可选参数有 `session_id`、`working_directory`、`model_config_id`、`thinking_level`、`approval_mode` 和 `max_runs`，以及投递字段。每次运行创建新的执行会话。未指定 `working_directory` 时读取源会话目录。无限次用 `max_runs=0`。省略模型 ID 时，运行器先尝试默认模型，再选可用配置。审批模式支持 `standard`、`auto_review` 和 `auto`。后台任务应能在无交互的情况下完成。

用 `schedule__list(include_inactive=true)` 查找任务。用 `schedule__update(task_id=...)` 修订所需字段，省略的字段保持原值。用 `schedule__pause`、`schedule__resume`、`schedule__trigger` 或 `schedule__delete` 操作指定 `task_id`。触发会在调度器后续检查时运行，删除也会移除运行记录。

## 投递结果

| `delivery_target` | 投递位置 |
| --- | --- |
| 空值或 `local` | 只留运行记录，默认选项。 |
| `origin` | 任务来源的消息平台会话。用户在平台说“发到这里”时使用。没有平台来源的桌面或 CLI 新任务会拒绝这个值。 |
| 平台 ID，如 `telegram` | 平台设置中的 `homeChannel`。 |
| `平台:聊天ID` | 指定聊天，例如 `qqbot:c2c:peer` 或 `teams:19:room@thread.tacv2`。第一个冒号后的整段是聊天 ID。 |

用 `delivery_thread_id` 单独填写话题或线程。它可以覆盖 `origin` 保存的话题。Telegram 需要数字话题 ID，Slack 需要父消息时间戳，Discord 用线程的频道 ID，Mattermost 用根帖子 ID，Google Chat 用线程资源名。飞书可用消息 ID，或在应用有会话历史读取权限时用飞书线程 ID。

ntfy 的聊天 ID 是主题名。Home Assistant 用 `ha_events` 沿用机器人配置的通知服务，也可直接指定 `notify.<服务名>`。

用 `schedule__targets` 查看已启用平台、连接状态、默认会话配置、`proactivePushMode` 和最近聊天。模式 `native` 表示适配器可调用平台发送接口。`webhook_fallback` 需要可用的 webhook 路由，钉钉可配置 `webhookUrl`。`context_required` 表示可能需要近期入站上下文或平台的发送窗口。连通状态和访问权限仍会影响发送。

监测任务没有变化或待处理事项时，回答只输出 `[SILENT]`。外部投递会跳过发送，运行仍记为成功。用 `schedule__runs(task_id=..., status=..., limit=...)` 查运行。执行状态可筛选 `running`、`interrupted`、`ok` 和 `error`。查看 `deliveryStatus`、`deliveryResolvedTarget` 和 `deliveryError` 诊断投递。运行成功后投递失败时先修正投递问题，重新触发会重新执行任务。

桌面端在定时任务工作区创建或编辑任务。HTTP 支持 `GET/POST /api/scheduled-tasks`、`PATCH /api/scheduled-tasks/{id}`、`POST /api/scheduled-tasks/{id}/actions` 和 `GET /api/scheduled-tasks/delivery-targets`。动作值为 `pause`、`resume` 和 `run`。运行列表、详情和执行消息依次用 `GET /api/scheduled-task-runs`、`GET /api/scheduled-task-runs/{id}`、`GET /api/scheduled-task-runs/{id}/history`。

## 记忆和技能

- `memory__read` 可指定 `target=memory` 或 `target=user`，省略时读取两者。用 `memory__add(target, content)` 保存长期信息，用 `memory__replace(target, old_text, content)` 修改，用 `memory__remove(target, old_text)` 删除。用独特的旧文本命中单个条目。记忆存储用独占一行的 `§` 分隔条目。桌面记忆设置和 CLI `/memory` 提供检查入口。
- `skills__list` 返回可见技能及其启用状态，可用 `skills__view(name)` 读正文。用 `activate_skill(name)` 加载已启用的技能，通过 `resource` 逐个加载参考文件。桌面技能设置管理上传和外部技能开关。CLI 用 `/skills` 查看。消息平台用 `/skills` 与 `/skill <name> [task]` 调用可见的已启用技能。

## 服务和常见问题

- 要在桌面退出后继续调度，先检查 `slimebot service status`。按需安装和启动服务，也可用 `slimebot daemon` 前台诊断。对同一个数据库切换进程前，先退出当前所有者。
- CLI 未连接 daemon 时，检查两端解析出的 `DB_PATH`、服务进程所在用户和 `SLIMEBOT_HOME`。查看 `cli_daemon_attached` 或 `cli_headless_ready` 日志。
- 触发后没有运行记录时，检查是否有正在运行的桌面宿主或 daemon、任务状态和 `nextRunAt`。有记录时查模型、工作目录与审批。投递失败时再查实际目标、平台连接和发送条件。
