# 进程和入口

| 入口 | 后端与生命周期 |
| --- | --- |
| Electron 桌面端 | Electron 启动 `slimebot desktop-host` 并加载 Vue 界面。Go 后端提供带本地令牌的环回 HTTP 和 WebSocket，拥有调度器与消息平台连接。 |
| `slimebot` 或 `slimebot cli` | Go 启动器先读 `daemon.json`，用环回 HTTP 验证 daemon 的 PID 和数据库路径。匹配时将地址和 CLI 凭据交给 React + Ink TUI。否则启动进程内的本地后端，CLI 退出时随之关闭。独立 CLI 不启动调度器或消息平台。 |
| `slimebot daemon` | 在前台运行 Go 后端，不显示桌面界面。退出信号会停止调度和平台连接。默认监听 `127.0.0.1:0`，可用 `DAEMON_LISTEN_ADDR` 指定供平台回调使用的监听地址。CLI 仍通过环回地址连接。 |
| `slimebot acp` | 作为 ACP 客户端的子进程运行。标准输入和输出传输 JSON-RPC，终端日志走标准错误。可用 `--model` 指定 ID 或名称，用 `--approval-mode` 选择审批模式。桌面 ACP 设置用于配置 SlimeBot 按会话调用的外部 ACP 引擎。 |
| 消息平台 | 桌面宿主或 daemon 的 `platforms.Manager` 根据配置启停适配器。入站消息经过平台访问规则和会话路由后进入同一 ChatService。HTTP 回调在 `/api/webhooks/platforms/{platform}`，由适配器校验。 |

## 数据库所有权

Go 后端用数据库文件旁的 `<DB_PATH>.runtime.lock` 串行管理运行时所有权。启动另一个桌面、独立 CLI、daemon 或本地 ACP 后端前，确认目标数据库没有其他所有者。文件路径默认是 `~/.slimebot/storage/data.db`，按环境和 `config.cfg` 解析。以进程是否持锁判断占用，锁文件可在进程退出后保留。

daemon 将 `pid`、`address`、`token`、`version`、`dbPath` 和 `startedAt` 写入 SlimeBot 主目录的 `daemon.json`。CLI 探测 `GET /api/daemon/status`，用 `X-CLI-Token` 鉴权并检查响应。该文件含本地访问凭据。排查时使用 `slimebot service status` 或日志里的 `daemon_ready`、`cli_daemon_attached` 和 `cli_headless_ready`。

## 系统服务

- `slimebot service install` 注册服务。接着用 `slimebot service start` 启动并等候 daemon 就绪。
- `slimebot service status` 同时报告服务状态、可连接的 daemon、启用与已连接的平台数以及活动定时任务数。
- `slimebot service stop` 停止服务，`restart` 重启并等待就绪。用 `uninstall` 移除服务注册。
- macOS 使用当前用户的 `~/Library/LaunchAgents/com.natsuzora.slimebot.plist`，服务标准输出和错误写到 `~/.slimebot/log/service.out.log`、`service.err.log`。使用当前登录用户安装。
- Windows 使用该用户的登录计划任务 `slimebot-<SID>`。Linux 使用用户级 systemd 服务。用相同用户和 `SLIMEBOT_HOME` 运行 CLI，才能连接预期实例。
