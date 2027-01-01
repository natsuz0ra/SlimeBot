# 运行目录、JSON 配置和 SQLite

默认主目录是 `~/.slimebot`，可用 `SLIMEBOT_HOME` 覆盖。运行时从 `config.cfg` 读取未设置的环境变量。旧版 `.env` 可在首次创建 `config.cfg` 时迁入。

| 相对路径 | 内容 |
| --- | --- |
| `config.json` | LLM 提供商和模型、MCP 服务、ACP 代理、消息平台与用户设置。用 `SLIMEBOT_CONFIG` 覆盖路径。 |
| `config.schema.json` | 随 `config.json` 生成的 JSON Schema。覆盖配置路径时，Schema 随配置文件放在同一目录。 |
| `storage/data.db` | SQLite 主数据库。用 `DB_PATH` 覆盖。 |
| `storage/data.db.runtime.lock` | 默认数据库的运行时所有权锁。 |
| `storage/chat_uploads/` | 聊天上传文件。用 `CHAT_UPLOAD_ROOT` 覆盖。 |
| `storage/privacy/` | 以数据库所在目录为基准的本地隐私保护数据。 |
| `storage/privacy/model/scan-cache-v1.bin` | 智能模式的加密识别缓存，仅记录片段摘要、命中类别和字节位置。删除本地模型会清理缓存。会话映射的保留设置单独管理。 |
| `storage/file-checkpoints/` | 主会话文件检查点，位于数据库所在目录。 |
| `plans/<id>.md` | 计划文档。 |
| `skills/<name>/SKILL.md` | 本地技能。技能根目录可由 `SKILLS_ROOT` 覆盖，`.external-skill-state.json` 保存外部技能启用状态。 |
| `memories/MEMORY.md`、`memories/USER.md` | 长期记忆和用户偏好。记忆设置可以指定其他目录。 |
| `AGENTS.md` | 设置中的「自定义指令」。全局内容自动附加到每次对话的系统提示词，工作区的 `AGENTS.md` 会补充项目指令。 |
| `daemon.json`、`daemon.json.lock` | daemon 发现文件和写入锁。 |
| `log/server-YYYYMMDD.log`、`log/cli-YYYYMMDD.log` | Go 后端和 CLI 启动器日志。 |

首次启动时，如果 `config.json` 不存在，SlimeBot 从 SQLite 导入配置，为提供商、模型（如 `deepseek:deepseek-chat`）、MCP 服务、ACP 代理和消息平台生成可读的语义键（不使用 UUID），并同步更新 SQLite 运行表中的模型/代理/平台引用，旧配置表留作回退备份。已有 `config.json` 时，应用直接读取该文件。

外部编辑保存后，配置读取会加载新内容。应用保存前会重新读取磁盘内容，保留未识别的顶层字段，再原子替换配置文件。MCP 连接参数和消息平台的 `auth` 字段均使用 JSON 对象。配置可能含 API 密钥、认证信息和环境变量，请按凭据文件管理。

## SQLite 运行状态

| 表 | 持久化字段 |
| --- | --- |
| `sessions` | `id, kind, name, working_directory, is_title_locked, is_pinned, pinned_at, acp_agent_id, acp_remote_session_id, model_config_id, created_at, updated_at, deleted_at` |
| `messages` | `id, session_id, role, request_id, content, is_interrupted, is_stop_placeholder, attachments_json, token_usage_json, created_at, seq` |
| `tool_call_records` | `id, session_id, request_id, assistant_message_id, tool_call_id, tool_name, command, model_func_name, params_json, status, requires_approval, parent_tool_call_id, subagent_run_id, output, error, metadata_json, started_at, finished_at, created_at, updated_at` |
| `thinking_records` | `id, session_id, request_id, assistant_message_id, thinking_id, parent_tool_call_id, subagent_run_id, content, status, started_at, finished_at, duration_ms, created_at, updated_at` |
| `context_entries` | `id, scope_id, message_seq, source_message_id, request_id, tool_call_id, source_route_hash, source_kind, fidelity, payload, created_at` |
| `context_heads` | `scope_id, history_revision, projection_revision, compaction_failures, compaction_cooldown_until, last_tools_json, last_config_id, last_model, last_window, last_output_reserve, updated_at` |
| `context_checkpoints` | `id, scope_id, request_id, source_ids, parent_ids, input_hash, summary, status, active, history_revision, projection_revision, before_tokens, after_tokens, model, reason, failure, usage_json, created_at, updated_at` |
| `context_calibrations` | `id, provider, model, ratio, samples, updated_at` |
| `session_context_summaries` | `id, session_id, model_config_id, summary, summarized_until_seq, pre_compact_token_estimate, created_at, updated_at` |
| `app_settings` | `key, value, updated_at`。应用继续在此读写 `auth.*` 登录设置，其他历史设置留作迁移备份。 |
| `platform_sessions` | `session_id, conversation, active, model_id, thinking_level, revision, platform, config_id, chat_id, thread_id, last_active_at` |
| `scheduled_tasks` | `id, name, prompt, working_directory, session_id, schedule_kind, run_at, interval_minutes, cron_expr, timezone, model_config_id, thinking_level, approval_mode, max_runs, completed_runs, delivery_target, delivery_thread_id, delivery_origin_json, status, next_run_at, last_run_at, last_status, last_error, created_at, updated_at` |
| `scheduled_task_runs` | `id, task_id, session_id, request_id, status, answer, error, delivery_status, delivery_resolved_target, delivery_error, started_at, finished_at, created_at, updated_at` |
| `schema_migrations` | `version, name, applied_at`。启动时先同步表结构，再执行尚未登记的数据迁移。 |

`sessions.kind` 包含 `chat`、`task_run`、`subagent`。导入普通历史使用 `chat`、`user` 和 `assistant`。运行历史查询联表提供 `taskName`，该值来自 `scheduled_tasks.name`。

`scheduled_tasks.schedule_kind` 为 `once`、`interval` 或 `cron`。`status` 为 `scheduled`、`running`、`paused`、`completed` 或 `error`。运行 `status` 为 `running`、`interrupted`、`ok` 或 `error`。运行 `delivery_status` 使用空字符串、`delivered`、`skipped_silent` 或 `failed`。

其他运行状态表包括 `background_tasks`、`usage_records`、`team_runs` 和 `team_member_runs`。代理协作使用 `agent_descriptors`、`agent_turns`、`agent_inboxes`、`agent_root_requests`、`agent_events`、`agent_tasks`、`agent_artifacts` 和 `agent_approvals`。

旧配置备份表包括 `llm_providers`、`llm_configs`、`acp_configs`、`mcp_configs` 和 `message_platform_configs`。

## 索引和只读核对

- `idx_messages_session_created` 索引 `(session_id, created_at, seq)`。部分唯一索引 `idx_messages_assistant_request` 索引 `(session_id, request_id)`，覆盖 `role = 'assistant'` 且 `request_id <> ''` 的行。
- `idx_context_entries_scope_order` 索引 `(scope_id, message_seq)`。`idx_tool_call_request` 对 `(session_id, request_id, tool_call_id)` 唯一。
- `idx_thinking_request` 对 `(session_id, request_id, thinking_id)` 唯一。`idx_context_calibration_route` 对 `(provider, model)` 唯一。
- `idx_platform_active` 对 `conversation` 唯一，条件为 `active = 1`。`platform`、`conversation` 和 `last_active_at` 各有查询索引。
- 调度相关索引覆盖 `scheduled_tasks.status` 和 `next_run_at`，以及 `scheduled_task_runs.task_id`、`status` 和 `started_at`。

```sql
SELECT name FROM sqlite_schema WHERE type = 'table' ORDER BY name;
PRAGMA table_info('scheduled_task_runs');
PRAGMA index_list('platform_sessions');
SELECT sql FROM sqlite_schema WHERE name = 'idx_platform_active';
SELECT version, name FROM schema_migrations ORDER BY version;
SELECT status, delivery_status, COUNT(*)
FROM scheduled_task_runs
GROUP BY status, delivery_status;
```

使用安装版本创建的数据库核对表和索引。读取会话只选诊断需要的列，避免输出 `auth_config_json`、令牌、对话正文和隐私数据。
