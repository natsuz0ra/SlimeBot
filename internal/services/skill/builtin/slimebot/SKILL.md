---
name: slimebot
description: Diagnose and operate SlimeBot itself, including process modes, local storage and migration, scheduled delivery, skills, memory, models, and permissions.
---

# 使用和排查 SlimeBot

先确认用户在桌面端、CLI、ACP 客户端还是消息平台。CLI 会尝试连接同一数据库的 daemon，连接失败时启动随 CLI 退出的本地后端。桌面宿主和 daemon 都运行调度器和消息平台。涉及后台提醒时，先确认实际由哪个进程运行。

能访问目标机器时，用 `slimebot version` 核对版本和提交，用 `slimebot help` 确认二进制命令。CLI 的斜杠命令用 `/help` 查看。记录出错的入口、会话、任务或运行 ID，读取与问题有关的状态和错误。

## 对话内操作

| 用户请求 | 入口 |
| --- | --- |
| 创建或编辑定时任务 | `schedule__create`、`schedule__update`。先确认执行时间、任务指令、工作目录和投递意图。 |
| 查看提醒可以发到哪里 | `schedule__targets`。当前消息平台的聊天用 `delivery_target="origin"`，本地记录用 `local`。 |
| 排查定时任务 | `schedule__list` 查任务，`schedule__runs` 分别查执行和投递状态。桌面任务页面可查看完整运行记录。 |
| 查看或修改长期记忆 | `memory__read`，按需用 `memory__add`、`memory__replace` 或 `memory__remove`。`target` 是 `memory` 或 `user`。 |
| 查看或加载技能 | `skills__list`、`skills__view` 和 `activate_skill`。桌面技能设置可上传 ZIP 和管理外部技能。 |
| 检查模型、权限或更新 | 用桌面设置或 CLI 的 `/provider`、`/model`、`/effort`、`/sandbox`、`/approval` 和 `/update`。检查发布版本也可用 `slimebot update --check`。 |

用户要求“在这里提醒我”时，在消息对话选择 `origin`。只安排运行时保留 `local`。执行成功但投递失败时，先查目标、连接和平台的回复条件，以免重新运行已经完成的操作。

## 按问题加载参考资料

调用 `activate_skill(name="slimebot:builtin:slimebot", resource="<下表路径>")`。打包版可直接读取内置资料。

| 问题 | 路径 |
| --- | --- |
| 哪个进程持有数据库，daemon、系统服务、CLI 和 ACP 如何启动 | `references/architecture.md` |
| 运行目录、SQLite 表、字段、索引、状态值和检查 SQL | `references/storage-schema.md` |
| 消息持久化、模型上下文、平台会话和定时投递的数据流 | `references/data-flows.md` |
| 从 Hermes Agent 或其他工具导入聊天、记忆和技能 | `references/migration-import.md` |
| QQ Bot 回复额度与主动续发、定时任务参数、投递目标、macOS 目录与 CUA 授权、记忆、技能和服务排查 | `references/conversational-ops.md` |

日常配置用应用支持的工具和设置。导入前核对实际数据库位置，停止占用进程并备份。诊断时保留报错和必要字段，避免输出访问令牌、完整配置和对话内容。完成后通过用户原来的入口验证结果。
