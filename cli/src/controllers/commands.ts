import type React from "react";
import type { Key } from "ink";
import type { AppAction, AppState } from "../types.js";

import { stringWidth } from "../utils/stringWidth.js";
import { getChatShortcutAction, getCliShortcuts } from "../utils/shortcuts.js";

export function handleChatShortcut(input: string, key: Key, dispatch: React.Dispatch<AppAction>): boolean {
  const type = getChatShortcutAction(input, key);
  if (!type) return false;
  dispatch({ type });
  return true;
}

export function getChatFooterHint(
  planMode: boolean,
  approvalMode: AppState["approvalMode"],
  width = 80,
  streaming = false,
  platform: NodeJS.Platform = process.platform,
): string {
  const keys = getCliShortcuts(platform);
  const plan = planMode || approvalMode === "auto" || approvalMode === "auto_review" ? "mode" : "plan";
  const toggles = [keys.tools + " tools", keys.thinking + " think", keys.compact + " compact"];
  const full = [...toggles, keys.scroll, keys.plan + " " + plan, keys.cancel + (streaming ? " stop" : " clear")];
  const short = [keys.tools, keys.thinking, keys.compact];
  const variants = [
    [streaming ? "Type to steer" : "/ commands", ...full].join(" · "),
    full.join(" · "),
    [...toggles, keys.plan, keys.cancel].join(" · "),
    [...short, keys.scroll, keys.plan, keys.cancel].join(" "),
    [...short, keys.cancel].join(" "),
    short.join(" "),
  ];
  return variants.find(hint => stringWidth(hint) <= width) ?? short.join(" ");
}

export interface CliCommandHandlers {
  newSession: () => void;
  loadSessions: () => Promise<void>;
  loadModels: () => Promise<void>;
  loadProviders: () => Promise<void>;
  loadSubagentModels: () => Promise<void>;
  toggleApprovalMode: () => Promise<void>;
  toggleThinkingLevel: () => void;
  setThinkingLevel: (level: string) => void;
  loadSandboxSettings: () => Promise<void>;
  loadMemory: () => Promise<void>;
  background?: (input: string) => void | Promise<void>;
  checkpoint?: (input: string) => Promise<void>;
  editMessage?: () => Promise<void>;
  compactContext?: () => Promise<void>;
  showContext?: () => Promise<void>;
  searchSession?: (query: string) => Promise<void>;
  usage?: () => Promise<void>;
  privacy?: (input: string) => Promise<void>;
  cua?: (input: string) => Promise<void>;
  resetMemory: (target: string) => Promise<void>;
  loadUpdate: () => Promise<void>;
  loadSkills: () => Promise<void>;
  loadMCPConfigs: () => Promise<void>;
  openTeamDetail: () => void;
  manageAgents?: (command: string) => Promise<void>;
  showHelp: () => void;
  togglePlanMode: () => void;
  unknownCommand: (cmd: string) => void;
}

export async function runCliCommand(raw: string, handlers: CliCommandHandlers): Promise<void> {
  const cmd = raw.trim();
  if (cmd === "/background" || cmd.startsWith("/background ")) {
    await handlers.background?.(cmd.slice(11).trim());
    return;
  }
  if (cmd === "/checkpoint" || cmd.startsWith("/checkpoint ")) {
    if (handlers.checkpoint) await handlers.checkpoint(cmd.slice(11).trim());
    else handlers.unknownCommand(cmd);
    return;
  }
  if (cmd === "/rewind" || cmd.startsWith("/rewind ")) {
    if (handlers.checkpoint) await handlers.checkpoint(cmd.slice(7).trim());
    else handlers.unknownCommand(cmd);
    return;
  }
  if (cmd === "/edit") {
    if (handlers.editMessage) await handlers.editMessage();
    else handlers.unknownCommand(cmd);
    return;
  }
  if (cmd === "/search" || cmd.startsWith("/search ")) {
    if (handlers.searchSession) await handlers.searchSession(cmd.slice(7).trim());
    else handlers.unknownCommand(cmd);
    return;
  }
  if (cmd === "/compact") {
    if (handlers.compactContext) await handlers.compactContext();
    else handlers.unknownCommand(cmd);
    return;
  }
  if (cmd === "/context") {
    if (handlers.showContext) await handlers.showContext();
    else handlers.unknownCommand(cmd);
    return;
  }
  if (cmd === "/usage") {
    if (handlers.usage) await handlers.usage();
    else handlers.unknownCommand(cmd);
    return;
  }
  if (cmd === "/new") {
    handlers.newSession();
    return;
  }
  if (cmd === "/session") {
    await handlers.loadSessions();
    return;
  }
  if (cmd === "/model") {
    await handlers.loadModels();
    return;
  }
  if (cmd === "/provider") {
    await handlers.loadProviders();
    return;
  }
  if (cmd === "/subagent_model") {
    await handlers.loadSubagentModels();
    return;
  }
  if (cmd === "/approval") {
    await handlers.toggleApprovalMode();
    return;
  }
  if (cmd === "/effort") {
    handlers.toggleThinkingLevel();
    return;
  }
  if (cmd.startsWith("/effort ")) {
    handlers.setThinkingLevel(cmd.slice(8).trim());
    return;
  }
  if (cmd === "/sandbox") {
    await handlers.loadSandboxSettings();
    return;
  }
  if (cmd === "/privacy" || cmd.startsWith("/privacy ")) {
    if (handlers.privacy) await handlers.privacy(cmd.slice(8).trim());
    else handlers.unknownCommand(cmd);
    return;
  }
  if (cmd === "/cua" || cmd.startsWith("/cua ")) {
    if (handlers.cua) await handlers.cua(cmd.slice("/cua".length).trim());
    else handlers.unknownCommand(cmd);
    return;
  }
  if (cmd === "/memory") {
    await handlers.loadMemory();
    return;
  }
  if (cmd.startsWith("/memory reset ")) {
    await handlers.resetMemory(cmd.slice("/memory reset ".length).trim());
    return;
  }
  if (cmd === "/update") {
    await handlers.loadUpdate();
    return;
  }
  if (cmd === "/skills") {
    await handlers.loadSkills();
    return;
  }
  if (cmd === "/mcp") {
    await handlers.loadMCPConfigs();
    return;
  }
  if (cmd === "/agents" || cmd.startsWith("/agents ")) {
    await handlers.manageAgents?.(cmd.slice(7).trim());
    return;
  }
  if (cmd === "/team") {
    handlers.openTeamDetail();
    return;
  }
  if (cmd === "/help") {
    handlers.showHelp();
    return;
  }
  if (cmd === "/plan") {
    handlers.togglePlanMode();
    return;
  }
  handlers.unknownCommand(cmd);
}
