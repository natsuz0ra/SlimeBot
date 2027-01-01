<p align="center">
  <img src="assets/title.png" alt="SlimeBot Logo" width="420" />
  <br /><br />
  <strong>English</strong> | <a href="README.zh-CN.md">简体中文</a>
</p>

# SlimeBot

> **v2.0.0 Major Release**: Redesigned frosted-glass desktop workbench, standalone web server removed (desktop app / CLI / ACP focus), **26 messaging platform gateways**, **bidirectional ACP protocol**, **62 LLM provider presets** with native Gemini support, and a full backend/protocol architecture refactor.

SlimeBot is a local-first AI agent desktop workbench and terminal assistant. It ships with a **Go** backend, an **Electron + Vue 3** desktop app, a **React + Ink** terminal CLI, and a stdio **ACP agent**—all sharing the same application services, tool sandbox, and SQLite store. See [Architecture](ARCHITECTURE.en.md) ([简体中文](ARCHITECTURE.md)) for system layers and turn data flow.

## Key Features

### Desktop Workbench & UX
- **Project Workspaces & Header Breadcrumbs**: Pick a working directory before starting a chat; the sidebar automatically organizes sessions by Pinned, Messaging Platforms, and Project Folders. The top bar shows `Project / Session` breadcrumbs with quick pin, rename, export, and privacy mapping cleanup.
- **Right Utility Rail & Inspector**: View the working directory, open in your editor, switch local Git branches, track changed line totals, browse file checkpoints, monitor subagents, and follow live Todo progress. Expand the right inspector for unified Git diffs, read-only workspace browsing, and subagent details, or toggle the integrated PTY terminal drawer.
- **Fast Authoring & Navigation**: Supports `@` workspace file mentions, `/` workbench & enabled-skill slash commands, full conversation history navigation, one-click code copy, inline image lightbox previews, and async next-prompt ghost suggestions in the idle composer (`Tab` to accept).

### Agent Execution Control & Collaboration
- **Active-Turn Steering**: Send follow-up instructions while the agent is still responding to guide subsequent tool calls and output.
- **Background Command Continuation**: Long-running commands transition to managed background execution and automatically resume the same session upon completion. See [Agent Execution Control](AGENT-FLOW.md).
- **Persistent Subagents & Isolated Worktrees**: Spawn persistent subagents that work in isolated Git worktrees with validation and recoverable artifact integration.
- **Scheduled Tasks & Usage Analytics**: Dedicated Task Center for one-shot, interval, and cron tasks with execution timeline replays; Settings includes per-session, per-model, and per-project token accounting with cache hit rates.
- **Rich Tooling**: Built-in file, exec, web fetch, web search, long-term memory, task list, Desktop Computer Use (macOS, Windows, and Linux with approval for sensitive actions), MCP servers, and Skills (including a bundled SlimeBot guide skill).
- **Custom Instructions**: Add global instructions to the system prompt for every conversation. Workspace `AGENTS.md` files supply additional project instructions.

### Multi-Provider Models & Bidirectional ACP
- **62 Provider Presets & Native Protocols**: Bundled presets for 62 providers and gateways, native **OpenAI**, **Anthropic**, and **Google Gemini** protocols, automatic model discovery, and `models.dev`-backed thinking / reasoning effort mapping.
- **Bidirectional ACP**: Expose SlimeBot to external editors and clients via `slimebot acp`, or configure and drive external ACP agent engines directly from the desktop app.

### 26 Messaging Platform Gateways
Configure and run **26 messaging platforms** from one gateway with per-platform toggles, user allowlists, group mention rules, interactive approval buttons, and live connection tests:
- **China & APAC**: Feishu / Lark, DingTalk (Stream Mode), WeCom Smart Bot, WeCom App Callback, WeChat (iLink Bot with QR binding), QQ Bot, Tencent Yuanbao.
- **Global**: Telegram, Discord, Slack (Socket Mode), WhatsApp Business (Cloud), WhatsApp (Bridge), Microsoft Teams, LINE, Google Chat.
- **Self-Hosted & Automation**: Mattermost, Matrix, Signal (`signal-cli`), BlueBubbles (iMessage), Email (IMAP/SMTP), SMS (Twilio), IRC, ntfy, SimpleX Chat, Home Assistant, Generic Webhook.

### Local Security & Privacy
- **Sandbox & Approvals**: Constrain command filesystem writes and network access with OS sandbox policies and interactive approval modes.
- **Local Sensitive Data Masking**: Replace API keys, private keys, and personal information locally before sending prompts to models, then restore them in replies and tool arguments. Supports built-in rules plus an optional pure-Go INT8 BERT local model. Mappings stay in memory by default and expire after 24 hours of inactivity. For encrypted persistence, set `SLIMEBOT_PRIVACY_MAPPING_KEY` (32 random bytes, Base64-encoded) in the host environment, restart, and enable encrypted storage in **Settings → Privacy & masking**. Store the key separately; individual chat mappings can be cleared from the session menu.
- **File Checkpoints & Rollback**: Automatically tracks per-turn file edits in workspace-bound desktop chats (retaining the last 20 entries in local storage without touching Git history or the index). Supports inspecting diffs, undoing one turn, or rolling back to a checkpoint while excluding ignored untracked files, common credential files, symlinks, and files over 4 MiB, and blocking rollback on conflicting external edits.

## Screenshots

The desktop screenshots use v2.8.0. The CLI preview uses the v2.3.3 Ink components with a sample session.

### New Chat & Working Directory

![New chat with working directory picker](assets/home-preview-en.png)

### Chat Workbench, Todo Progress & Prompt Suggestions

![Chat workbench with image attachment, right utility rail, todo progress, and composer prompt suggestion](assets/chat-navigation-preview-en.png)

### Workspace Diff Inspector & File Browser

![Workspace inspector showing Git changes and unified diff](assets/workspace-inspector-preview-en.png)

### Task Center

![Scheduled tasks and execution overview in the Task Center](assets/task-center-preview-en.png)

### Messaging Platform Gateways

![Multi-platform messaging gateway configuration in Settings](assets/platforms-settings-preview-en.png)

### Privacy & Local Masking

With masking enabled, new configurations use Smart mode by default. It scans new messages first and waits up to two seconds for the local model. If the model is unavailable or still scanning, rules alone protect the remaining text and may miss names or addresses. Scans continue locally after the timeout, with encrypted results cached for later requests. Choose Strict to require a complete scan before sending, or Rules only to skip the model.

Switch modes in **Settings → Privacy & masking** or with `/privacy mode smart|strict|rules`. Upgrades preserve the previous model setting. Enabled maps to Strict and disabled maps to Rules only.

![Privacy and local masking settings](assets/privacy-settings-preview-en.png)

### CLI TUI

![SlimeBot CLI with a code diff, retry schedule, context usage, and keyboard shortcuts](assets/cli-tui-preview.png)

## Installation & Usage

### Desktop App (Recommended)

Download the macOS (Universal `.dmg`) or Windows (NSIS installer) package from the [latest release](https://github.com/natsuz0ra/SlimeBot/releases/latest):

- Ready to chat immediately with no login; communicates with its bundled Go host over loopback using an ephemeral token.
- Closing the window keeps the app running in the system tray and remembers window bounds; quit from the tray menu.
- On Windows, the installer lets you choose whether to create a desktop shortcut and register the bundled `slimebot` CLI in your user `PATH`.
- Press `Ctrl+,` or `⌘,` to open Settings.

> **Upgrading from v1.x**: v2.0.0 removes the standalone web server. If you previously installed the legacy web user service, stop and uninstall it with the old version before upgrading. The desktop app, CLI, and ACP reuse your existing `~/.slimebot` data directory.

### Install Standalone CLI & ACP

Install the latest CLI & ACP release archive with one command:

macOS / Linux:

```bash
curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/install.sh | sh
```

Windows PowerShell:

```powershell
irm https://github.com/natsuz0ra/SlimeBot/releases/latest/download/install.ps1 | iex
```

You can also download the archive for your OS from Releases, extract it, and run `./install.sh` or `.\install.ps1`. If `slimebot` is not found in your shell, add the shim directory printed by the installer to `PATH`.

### Commands

```bash
slimebot                          # start the CLI TUI
slimebot cli                      # explicitly start the CLI TUI
slimebot acp                      # run the ACP agent over stdio
slimebot update --check           # check latest stable Release
slimebot update                   # update to latest stable Release
slimebot update --version v2.0.0  # apply a specific Release tag
slimebot version                  # show version information
slimebot help                     # show command help
```

### Update

Desktop users can check and install updates under **Settings → Update**; CLI users can run `/update` or `slimebot update`. Updates default to `SLIMEBOT_REPO` when set, otherwise `natsuz0ra/SlimeBot`. Development builds (`dev`) disable automatic latest updates by default; pass `--version vX.Y.Z` to install a specific release.

### Uninstall CLI

macOS / Linux:

```bash
curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.sh | sh
```

Windows PowerShell:

```powershell
irm https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.ps1 | iex
```

The script removes the CLI installation and shims, and prompts before deleting `~/.slimebot`. Use `--yes` / `-Yes` to uninstall non-interactively while keeping user data, or `--purge` / `-Purge` to also delete user data:

```bash
curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.sh | sh -s -- --yes
curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.sh | sh -s -- --purge
```

```powershell
& ([scriptblock]::Create((irm https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.ps1))) -Yes
& ([scriptblock]::Create((irm https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.ps1))) -Purge
```

## Development & Verification

```bash
make deps          # install Node.js dependencies for frontend, desktop, and CLI
npm run dev        # launch Electron desktop app (loopback Go host + Vite HMR)
npm run cli        # build and run the Ink CLI
npm run build      # build frontend assets, CLI, and the slimebot binary
npm run verify     # run go vet, go test, frontend tests, and CLI tests
```

## Documentation

- [Architecture (English)](ARCHITECTURE.en.md) / [架构说明（中文）](ARCHITECTURE.md): layered boundaries, chat turn data flow, 26-platform messaging gateway, shared protocol (`shared/chat-protocol/`), and client state architecture.
- [Agent Execution Control](AGENT-FLOW.md): active-turn steering, background command continuation, Task Center, and token usage accounting.
- [Repository Guidelines](AGENTS.md): directory index, build/test commands, and release workflow.

## License

This project is licensed under the [MIT License](LICENSE).
