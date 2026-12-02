---
name: slimebot
description: Use, configure, and troubleshoot SlimeBot itself, including its desktop and CLI interfaces, ACP, providers, tools, skills, permissions, scheduled tasks, and updates.
---

# Operating SlimeBot

Start by identifying the user's surface (desktop, CLI, ACP, or messaging), the running version, and the affected session or workspace. When a terminal is available and the installed executable is in scope, use `slimebot version` and `slimebot help` to check the local build. In the CLI, use `/help` to look up available slash commands. If the relevant surface is inaccessible to your tools, give its verified steps and ask only for the observation needed to continue.

## Choose the entry point

| Task | Entry point |
| --- | --- |
| Configure a desktop model or provider | Settings → Model. Check the selected provider, model, and capabilities there. For CLI, use `/provider`, `/model`, and `/effort`. |
| Run SlimeBot as an ACP agent | Start `slimebot acp` as the IDE's agent process. Stdout carries JSON-RPC. Look for diagnostic logs on stderr. Desktop ACP settings manage external agents used as engines. |
| Check permissions or sandbox access | Inspect the active surface's sandbox and approval settings and the failing tool result. Use `/sandbox` and `/approval` in CLI. Request only the scope needed for the current action. |
| Inspect context or usage | Open the desktop context indicator or Settings → Usage. The CLI provides `/context`, `/compact`, and `/usage`. Model context occupancy and cumulative token use are separate measurements. |
| Manage skills, memory, or privacy protection | Use the corresponding settings page, or `/skills`, `/memory`, and `/privacy` in CLI. Keep reusable procedures in skills and durable preferences in memory. Check the enabled state before claiming a skill is usable. |
| Inspect a scheduled or background run | The desktop Task Center shows scheduled tasks and their run details. CLI `/background list` shows background commands. Check the status before retrying or starting another run. |
| Switch a desktop conversation's Git branch | In the right-hand workspace indicators, open the branch picker and select an existing local branch. Git switches the checkout for that workspace and reports conflicts with local files. |
| Check for a release | Use Settings → Update, CLI `/update`, or `slimebot update --check`. Use `slimebot update` only when the user requests applying an update. |

## Diagnose with evidence

1. Reproduce through the affected surface, and capture the smallest relevant error, status, or configuration value. For provider failures, check whether the model and protocol are supported and whether the failure is authentication, connection, or model-specific. Use a read-only check first.
2. Prefer the installed build's output. For feature details, use the matching source or release at `https://github.com/natsuz0ra/SlimeBot`. `README.md`, `AGENTS.md`, and `AGENT-FLOW.md` are starting points when the source is available. Use `https://github.com/natsuz0ra/SlimeBot/releases` for release notes and version-specific changes.
3. Use supported settings and commands. A source checkout and the app's runtime data are separate. Runtime data defaults to `~/.slimebot` and may be relocated. Avoid editing the live SQLite database or printing full configuration and logs that may contain conversation text or secrets. Keep tokens and credentials in the normal secure input flow.
4. Apply only changes the user authorized, then verify through the original entry point. Report the version or session checked, the resulting state, and what still requires action. Preserve data and configuration when reinstalling, rolling back, or diagnosing an update.
