# 导入会话、记忆和技能

SlimeBot 可导出会话（`GET /api/sessions/{id}/export`）。跨产品历史可通过离线 SQLite 导入。迁移前先确定要保留的会话、文本、工作区和记忆，记录源 ID 与分配的新 ID。首轮只导入一个会话验证。

## 准备数据库

1. 用目标版本启动一次 SlimeBot，完成 SQLite 建表和迁移。确认实际的 `DB_PATH` 与 `SLIMEBOT_HOME`。
2. 关闭桌面窗口对应的整个应用、独立 CLI 和 ACP 进程。有服务时运行 `slimebot service stop`，再用 `slimebot service status` 验证。前台 daemon 用退出信号关闭。以操作系统中进程是否持有 `<DB_PATH>.runtime.lock` 为准。保留锁文件。
3. 给源库和目标库各做一次 SQLite `.backup`，并另存要修改的记忆和技能目录。不要把独立拷贝的主文件当作 WAL 模式数据库的完整快照。先在目标备份的副本上演练，再写入原库。
4. 检查两端的 `PRAGMA table_info`，使用明确的列清单和事务插入。写入失败时回滚。保存映射表可避免重复导入。

## Hermes Agent 对照

| Hermes Agent | SlimeBot |
| --- | --- |
| 默认 `~/.hermes/state.db` 中的 `sessions.id`、`title`、`started_at`、`ended_at` | 给每条会话分配新 ID，写入 `sessions`。使用标题和 UTC 时间，设置 `kind='chat'`。配置可用的本地模型和工作目录后再继续对话。 |
| `messages.session_id`、`role`、`content`、`timestamp`、`id` | 按 `timestamp, id` 排序，生成独立的消息 ID 和从 1 开始的 `seq`。导入已确认的用户和助手正文，转换 Unix 秒为 SQLite 日期文本。 |
| 工具调用、推理、模型配置、附件、平台会话和任务 | 分别审查后映射。普通文本导入省略这些字段。平台路由由目标端收到的入站消息建立，定时任务按当前环境重新创建。 |
| `~/.hermes/memories/MEMORY.md`、`USER.md` | 按条目合并到 `memory` 和 `user`。优先调用 `memory__add`，保留条目上限和内容检查。 |
| `~/.hermes/skills` | 全局发现包含该目录。其他 Hermes 技能目录可通过 `HERMES_SKILLS_ROOTS` 配置，多个目录用操作系统路径列表分隔符。要独立管理，可将每个带 `SKILL.md` 的技能打包成 ZIP 从桌面上传。 |

Hermes 的不同版本可能含已归档的上下文行。存在 `messages.active` 时，核对当前视图并按需将示例过滤改为 `m.active = 1`。先预览内容类型，复杂的消息部件、附件和工具轨迹应单独转换。Hermes 参考 [会话存储文档](https://github.com/NousResearch/hermes-agent/blob/main/website/docs/developer-guide/session-storage.md)。

## SQLite 示例

在离线目标库里运行。先连接已备份的 Hermes 库，将 `:source_session` 绑定为源 ID，`:new_session` 绑定为新 UUID。示例只导入一个会话的非空对话文本。检查 SELECT 返回的数量后再提交。

```sql
ATTACH DATABASE '/absolute/path/hermes-backup.db' AS hermes;
BEGIN IMMEDIATE;

INSERT INTO sessions (id, kind, name, created_at, updated_at)
SELECT :new_session, 'chat',
       substr(coalesce(nullif(trim(title), ''), 'Hermes 导入'), 1, 128),
       strftime('%Y-%m-%d %H:%M:%f', started_at, 'unixepoch'),
       strftime('%Y-%m-%d %H:%M:%f', coalesce(ended_at, started_at), 'unixepoch')
FROM hermes.sessions WHERE id = :source_session;

INSERT INTO messages (id, session_id, role, request_id, content, created_at, seq)
SELECT lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' ||
             substr(hex(randomblob(2)), 2) || '-a' ||
             substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6))),
       s.id, m.role, '', m.content,
       strftime('%Y-%m-%d %H:%M:%f', m.timestamp, 'unixepoch'),
       row_number() OVER (ORDER BY m.timestamp, m.id)
FROM hermes.messages AS m
JOIN sessions AS s ON s.id = :new_session
WHERE m.session_id = :source_session
  AND m.role IN ('user', 'assistant')
  AND typeof(m.content) = 'text' AND trim(m.content) <> '';

SELECT id, kind, name FROM sessions WHERE id = :new_session;
SELECT count(*) AS messages, min(seq), max(seq), count(DISTINCT seq)
FROM messages WHERE session_id = :new_session;
PRAGMA quick_check;
-- 核对数量与顺序后执行 COMMIT，发现偏差时执行 ROLLBACK。
```

无需手工生成 `context_entries`。新会话没有投影时，`applyContextCompression` 会调用 `historyToChatMessages`，下一次本地模型运行会从导入的历史构建投影。

提交后，用 `SELECT seq, role, created_at FROM messages WHERE session_id = :new_session ORDER BY seq;` 核对顺序。新会话第一次运行前，该 ID 对应的 `context_entries.scope_id` 可以没有记录。随后启动原入口，打开导入会话，发一条简短的追问验证历史重放。记忆用 `memory__read` 核对，技能用 `skills__list` 检查来源和启用状态。
