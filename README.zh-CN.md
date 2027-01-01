<p align="center">
  <img src="assets/title.png" alt="SlimeBot Logo" width="420" />
  <br /><br />
  <a href="README.md">English</a> | <strong>简体中文</strong>
</p>

# SlimeBot

> **v2.0.0 重大更新**：全新磨砂桌面工作台、移除独立 Web 服务（专注桌面端 / CLI / ACP）、接入 **26 个消息平台网关**、**双向 ACP 协议**、**62 个模型供应商预设**与原生 Gemini 协议，并完成底层架构与跨端共享协议重构。

SlimeBot 是一个本地优先的 AI Agent 桌面工作台与终端助手，采用 **Go** 后端、**Electron + Vue 3** 桌面应用、**React + Ink** 终端 CLI，以及标准输入输出 **ACP Agent**，共用一套应用服务、工具沙盒与 SQLite 存储。系统分层与数据流详见 [架构说明](ARCHITECTURE.md)（[English](ARCHITECTURE.en.md)）。

## 核心能力

### 桌面工作台与交互体验
- **项目工作区与顶部面包屑**：新对话支持选择工作目录，侧边栏按置顶、消息平台会话与项目目录自动归类；顶部标题栏以 `项目名 / 会话名` 呈现，支持置顶、重命名、导出与清空脱敏映射。
- **右侧工作区功能卡与检查器**：展示工作目录、一键在编辑器中打开、本地 Git 分支切换、实时变更行数、文件检查点计数、子代理状态与任务清单进度；展开右侧检查器即可查看 Git Diff、浏览工作区文件或跟踪协作子代理，底部支持内置 PTY 终端与对话联动。
- **高效输入与导航**：支持 `@` 工作区文件引用、`/` 工作台与技能快捷命令、会话内全量历史导航、代码块一键复制、内联图片灯箱预览，以及回复结束后空闲输入框的下一轮提示词建议（按 `Tab` 一键补全）。

### Agent 执行控制与协作
- **运行中调整任务（Steering）**：Agent 生成期间可继续追加要求，及时引导后续工具调用与回答方向。
- **后台任务自动继续**：长耗时命令可自动或手动转入托管后台，进程结束后自动携带输出继续同一会话。详见 [对话执行控制](AGENT-FLOW.md)。
- **持久化子代理与隔离协作**：支持主会话派生持久化子代理，在隔离 Git Worktree 中并行执行、校验与合入产物。
- **定时任务中心与用量统计**：独立的任务中心支持一次性、固定间隔与 Cron 定时任务及执行时间轴回放；设置页提供按会话、模型与项目汇总的 Token 用量与缓存命中率统计。
- **完整工具生态**：内置文件、命令、网络请求、网络搜索、长短期记忆、待办清单、桌面 Computer Use（macOS / Windows / Linux，敏感操作需审批），以及 MCP 和 Skills（含内置 SlimeBot 引导技能）。
- **自定义指令**：将全局指令添加到每次对话的系统提示词中。工作区的 `AGENTS.md` 会补充项目指令。

### 多模型与双向 ACP
- **62 个供应商预设与原生协议**：内置 62 个主流模型厂商与网关预设，原生支持 **OpenAI**、**Anthropic** 与 **Google Gemini** 协议，支持模型列表自动发现与基于 `models.dev` 目录的全模型思考强度（Thinking / Reasoning Effort）映射。
- **双向 ACP 协议**：既可通过 `slimebot acp` 作为标准 ACP Agent 接入外部编辑器/客户端，也可在桌面端配置并调度外部 ACP Agent 引擎。

### 26 个消息平台网关
统一接入并管理 **26 个消息平台**，支持独立开关、用户白名单、群聊提及策略、交互审批按钮与在线连通性测试：
- **国内常用**：飞书 / Lark、钉钉（Stream Mode）、企业微信智能机器人、企业微信自建应用回调、微信（iLink Bot 扫码绑定）、QQ 机器人、腾讯元宝。
- **国际常用**：Telegram、Discord、Slack（Socket Mode）、WhatsApp Business (Cloud)、WhatsApp (Bridge)、Microsoft Teams、LINE、Google Chat。
- **自托管与自动化**：Mattermost、Matrix、Signal (`signal-cli`)、BlueBubbles (iMessage)、Email (IMAP/SMTP)、SMS (Twilio)、IRC、ntfy、SimpleX Chat、Home Assistant、通用 Webhook。

### 本地安全与隐私保护
- **沙盒与审批策略**：支持按工作区约束命令读写与网络权限，对高风险操作进行人工审批。
- **本地敏感信息脱敏**：发送模型前在本机替换 API Key、私钥与个人信息，返回后自动还原；支持内置规则与可选的纯 Go INT8 BERT 本地识别模型。映射默认仅存于内存，闲置 24 小时后过期；如需加密持久化，请在宿主环境中设置 `SLIMEBOT_PRIVACY_MAPPING_KEY`（32 随机字节的 Base64 编码）并重启，再于「设置 → 隐私与脱敏」中启用。密钥请独立保管，会话菜单支持单独清除当前会话映射。
- **文件检查点与回滚**：在绑定工作目录的桌面对话中自动记录每轮文件变更（保留最近 20 条，存放在本地数据目录，不改动 Git 历史与暂存区），支持查看单轮 Diff、撤销单轮或回滚至指定检查点；忽略文件、常见密钥、符号链接与超过 4 MiB 的文件不记录，存在外部冲突时自动阻止回滚。

## UI 预览

桌面端截图采集自 v2.8.0，CLI 预览使用 v2.3.3 的 Ink 组件和示例会话渲染。

### 新对话与工作目录

![新对话与工作目录](assets/home-preview.png)

### 对话工作台、任务清单与提示词建议

![对话工作台、图片附件、右侧工作区功能卡、任务清单与输入框提示词建议](assets/chat-navigation-preview.png)

### 工作区差异检查与文件浏览

![右侧工作区检查器中的 Git 变更与统一差异视图](assets/workspace-inspector-preview.png)

### 任务中心

![任务中心中的定时任务与运行状态总览](assets/task-center-preview.png)

### 多平台消息网关

![设置页中的多平台消息网关配置](assets/platforms-settings-preview.png)

### 隐私与本地脱敏

开启脱敏后，新配置默认使用智能模式。它优先扫描新消息，最多等待本地模型 2 秒。模型不可用或扫描未完成时，剩余文本仅按规则脱敏，可能漏掉人名、地址等信息。超时后本机会继续补扫，识别结果加密缓存，供后续请求复用。需要每次完整扫描时，请选择严格模式。仅规则模式不调用本地模型。

可在「设置 → 隐私与脱敏」或通过 `/privacy mode smart|strict|rules` 切换。升级时保留旧版选择，原先开启模型的配置沿用严格模式，关闭模型的配置沿用仅规则模式。

![隐私与本地脱敏设置](assets/privacy-settings-preview.png)

### CLI 终端界面（TUI）

![SlimeBot CLI 中的代码差异、重试时间表、上下文用量与快捷键](assets/cli-tui-preview.png)

## 安装与使用

### 桌面应用（推荐）

前往 [最新版本下载页](https://github.com/natsuz0ra/SlimeBot/releases/latest) 获取 macOS（Universal `.dmg`）或 Windows（NSIS 安装器）安装包：

- 打开即用，无需登录；通过本地回环临时令牌与内置 Go 宿主通信。
- 关闭窗口后默认常驻系统托盘，自动记忆窗口尺寸与位置，可从托盘菜单退出。
- Windows 安装向导可自行选择是否创建桌面快捷方式，以及是否自动将内置的 `slimebot` CLI 注册到用户 `PATH`。
- 按 `Ctrl+,` 或 `⌘,` 打开设置面板。

> **从 v1.x 升级提示**：v2.0.0 已移除独立 Web 服务。如之前安装过旧版 Web 用户服务，请先用旧版本停止并卸载服务后再升级；桌面端、CLI 与 ACP 可直接沿用原有 `~/.slimebot` 数据目录。

### 独立安装 CLI 与 ACP

如只需在终端或无界面环境中使用 CLI 与 ACP，可一条命令安装最新 Release：

macOS / Linux：

```bash
curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/install.sh | sh
```

Windows PowerShell：

```powershell
irm https://github.com/natsuz0ra/SlimeBot/releases/latest/download/install.ps1 | iex
```

也可以从 Release 页面下载对应系统的压缩包，解压后执行 `./install.sh` 或 `.\install.ps1`。若终端找不到 `slimebot`，请将安装脚本输出的 shim 目录加入 `PATH`。

### 常用命令

```bash
slimebot                          # 启动 CLI TUI
slimebot cli                      # 显式启动 CLI TUI
slimebot acp                      # 通过标准输入输出运行 ACP Agent
slimebot update --check           # 检查最新稳定 Release
slimebot update                   # 更新到最新稳定 Release
slimebot update --version v2.0.0  # 安装指定 Release 版本
slimebot version                  # 输出版本信息
slimebot help                     # 显示命令帮助
```

### 更新

桌面端用户可在 **设置 → 更新** 检查并应用更新；CLI 用户可运行 `/update` 或上述 `slimebot update` 命令。更新源默认读取 `SLIMEBOT_REPO`，未设置时使用 `natsuz0ra/SlimeBot`。开发构建（`dev`）默认禁用自动更新，如需切换至指定版本请使用 `slimebot update --version vX.Y.Z`。

### 卸载 CLI

macOS / Linux：

```bash
curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.sh | sh
```

Windows PowerShell：

```powershell
irm https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.ps1 | iex
```

卸载脚本会移除 CLI 安装目录与命令入口，删除 `~/.slimebot` 用户数据前会询问确认。支持 `--yes` / `-Yes`（非交互卸载并保留数据）与 `--purge` / `-Purge`（非交互彻底清除数据）：

```bash
curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.sh | sh -s -- --yes
curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.sh | sh -s -- --purge
```

```powershell
& ([scriptblock]::Create((irm https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.ps1))) -Yes
& ([scriptblock]::Create((irm https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.ps1))) -Purge
```

## 本地开发与验证

```bash
make deps          # 安装前端、桌面端与 CLI 的 Node.js 依赖
npm run dev        # 启动 Electron 桌面端（内置 Go 宿主 + Vite 热更新）
npm run cli        # 构建并启动 Ink CLI
npm run build      # 构建前端资源、CLI 与 slimebot 可执行文件
npm run verify     # 运行 go vet、go test、frontend test 与 cli test
```

## 相关文档

- [架构说明（中文）](ARCHITECTURE.md) / [Architecture (English)](ARCHITECTURE.en.md)：整体分层、对话回合数据流、26 平台网关、跨端共享协议（`shared/chat-protocol/`）与客户端状态设计。
- [对话执行控制](AGENT-FLOW.md)：运行中调整任务、后台命令自动继续、任务中心与 Token 用量说明。
- [仓库开发规范](AGENTS.md)：目录结构索引、构建测试命令与提交发布规范。

## 许可

本项目以 [MIT 许可证](LICENSE) 授权。
