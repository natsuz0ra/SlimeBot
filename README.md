<p align="center">
  <img src="assets/title.png" alt="SlimeBot Logo" width="420" />
  <br /><br />
  <strong>简体中文</strong> | <a href="README.en.md">English</a>
</p>

# SlimeBot

个人练手的 Agent Demo，目标是搭建可扩展的 AI 会话应用雏形。采用 **Go** 后端、**Electron + Vue 3** 桌面端，以及 **React + Ink** 终端 CLI。系统分层与数据流详见 [架构说明](ARCHITECTURE.md)（[English](ARCHITECTURE.en.md)）。

## 当前支持功能

- 会话列表、流式回复、多模态消息和自动标题。桌面端可用会话内导航快速回看历史消息。
- **运行中调整任务**。Agent 回复时可以追加要求，引导它调整下一步。
- **后台任务自动继续**。长命令可转到后台运行，结束后自动继续同一会话。[使用说明](AGENT-FLOW.md)
- Agent 多轮 tool call、审批模式、沙盒策略、命令/文件工具、网络请求、网络搜索和待办事项
- 桌面 Computer Use：让 SlimeBot 查看并操作电脑上的应用，支持 macOS、Windows 和 Linux，敏感操作需经过审批
- 规划模式、流式思考、上下文压缩、MCP 配置、Skills 与 AGENTS.md 指令
- **本地敏感信息脱敏**。发送给模型前替换密钥和个人信息，支持内置规则和可选的本地识别模型。映射默认仅存于内存，闲置 24 小时后过期。可在服务进程环境中设置 `SLIMEBOT_PRIVACY_MAPPING_KEY`（32 随机字节的 Base64 编码）并重启，然后在「隐私与脱敏」中启用加密持久化。密钥请独立保管；会话菜单可清除该会话的映射，不影响聊天记录。
- **文件检查点**。在有工作目录的 桌面对话中，从会话菜单查看每轮文件差异、撤销一轮，或撤回选中检查点之后的已记录变更。检查点保留最近 20 条，存放在本地数据目录；不修改 Git 历史或暂存区。Git 忽略的未跟踪文件、常见密钥文件、符号链接和超过 4 MiB 的文件不记录。遇到当前文件冲突会阻止回滚。
- 桌面应用、终端 CLI 和 Telegram 集成
- 桌面对话可在首次对话前选择工作目录，侧边栏按项目归类；旧会话归入“未分类”，消息平台会话按平台归类

## 桌面应用

前往[最新版本下载页](https://github.com/natsuz0ra/SlimeBot/releases/latest)获取 macOS 或 Windows 桌面应用。打开后无需登录即可开始对话；关闭窗口后仍会在后台运行，可以从系统托盘退出。Windows 安装时可自行选择是否创建桌面快捷方式。

右侧功能卡显示工作目录、Git 分支、改动行数和文件检查点。展开右侧面板即可查看差异、浏览文件或跟踪子代理。按 `Ctrl+,` 或 `⌘,` 打开设置。

如果安装过旧版 Web 用户服务，请先用旧版本停止并卸载服务，再升级。桌面端、CLI 和 ACP 可继续使用原有数据目录。

## 从 Release 安装 CLI 和 ACP

用一条命令安装最新 Release：

macOS / Linux：

```bash
curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/install.sh | sh
```

Windows PowerShell：

```powershell
irm https://github.com/natsuz0ra/SlimeBot/releases/latest/download/install.ps1 | iex
```

也可以从项目 Release 下载适合当前系统的压缩包，解压后在解压目录执行 `./install.sh` 或 `.\install.ps1`。

安装脚本会在需要时自动下载匹配的压缩包，把 SlimeBot 放到用户本地目录，并创建命令入口。如果终端找不到 `slimebot`，请把安装脚本输出的 shim 目录加入 `PATH`。

## 更新

SlimeBot 可以通过已安装的命令检查 GitHub Release 并执行更新：

```bash
slimebot update --check          # 检查最新稳定 Release
slimebot update                  # 更新到最新稳定 Release
slimebot update --version v1.26.3
```

更新源沿用安装逻辑：优先读取 `SLIMEBOT_REPO`，否则使用 `natsuz0ra/SlimeBot`。桌面端用户可在 **设置 -> 关于** 打开更新中心，CLI TUI 用户可输入 `/update`。

如果当前构建版本是 `dev`、空值，或无法解析为版本号，默认会禁用一键更新。确认要安装某个指定 Release 时，请使用 `slimebot update --version vX.Y.Z`。

## 卸载

用一条命令运行最新 Release 中的卸载脚本，或在解压后的 Release 目录、已安装目录中运行卸载脚本。

macOS / Linux：

```bash
curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.sh | sh
./uninstall.sh
```

Windows PowerShell：

```powershell
irm https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.ps1 | iex
.\uninstall.ps1
```

卸载脚本会删除 CLI 安装目录和命令入口。删除 `~/.slimebot` 用户数据前会询问确认。使用 `--purge` / `-Purge` 可非交互删除用户数据，使用 `--yes` / `-Yes` 可非交互卸载但保留用户数据。

远程执行并传入参数：

```bash
curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.sh | sh -s -- --yes
curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.sh | sh -s -- --purge
```

```powershell
& ([scriptblock]::Create((irm https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.ps1))) -Yes
& ([scriptblock]::Create((irm https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.ps1))) -Purge
```

## 常用命令

```bash
slimebot                         # 启动 CLI TUI
slimebot cli                     # 显式启动 CLI TUI
slimebot acp                     # 通过标准输入输出运行 ACP Agent
slimebot update --check          # 检查更新
slimebot update                  # 应用最新稳定更新
slimebot version                 # 输出版本信息
slimebot help                    # 显示命令帮助
```

## 开发桌面应用

运行 `make deps` 安装 Node.js 项目依赖，再运行 `npm run dev`。Electron 会启动本地 Go 宿主和支持热更新的 Vite 渲染进程。

## UI 预览

以下截图使用示例数据。

### 新对话与工作目录

![新对话与工作目录](assets/home-preview.png)

### 会话导航与项目侧边栏

![会话内的消息导航和悬停预览](assets/chat-navigation-preview.png)

### 任务中心

![任务中心总览中的子代理、后台命令与定时任务](assets/task-center-preview.png)

### 隐私与脱敏

![隐私与脱敏设置](assets/privacy-settings-preview.png)

## 功能状态与待办

**已完成：** 桌面和 CLI 会话、WebSocket 流式回复、Agent 工具、桌面 Computer Use、审批、沙盒约束、规划模式、思考控制、子代理、MCP、Skills、AGENTS.md 指令、SQLite 摘要、Telegram、多模态和本地令牌鉴权。

**待完成：** 更多消息平台接入，如 Discord、Slack 等。

## 架构文档

- [架构说明（中文）](ARCHITECTURE.md) / [Architecture (English)](ARCHITECTURE.en.md)：整体分层、对话回合数据流、跨端共享协议（`shared/chat-protocol/`）与客户端状态设计。
- [对话执行控制](AGENT-FLOW.md)：运行中调整任务、后台命令自动继续与任务中心说明。

## 许可

本项目以 [MIT 许可证](LICENSE) 授权。
