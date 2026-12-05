import type React from "react";
import type { Key } from "ink";
import type { AppAction, AppState } from "../types.js";

/** Handles terminals that emit raw Ctrl+A-Z bytes without setting Ink's ctrl flag. */
function isCtrlKey(input: string, key: Key, letter: string): boolean {
  if (key.ctrl && input === letter) return true;
  const expected = letter.charCodeAt(0) - 96;
  return input.charCodeAt(0) === expected;
}

export function handleChatShortcut(input: string, key: Key, dispatch: React.Dispatch<AppAction>): boolean {
  if (isCtrlKey(input, key, "k")) {
    dispatch({ type: "TOGGLE_COMPACT" });
    return true;
  }
  if (isCtrlKey(input, key, "o")) {
    dispatch({ type: "TOGGLE_TOOL_OUTPUT" });
    return true;
  }
  return false;
}

export function getChatFooterHint(planMode: boolean, approvalMode: AppState["approvalMode"]): string {
  return planMode || approvalMode === "auto" || approvalMode === "auto_review"
    ? "/ for commands · Shift+Tab toggle · Esc cancel"
    : "/ for commands · Shift+Tab plan · Esc cancel";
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
  usage?: () => Promise<void>;
  privacy?: (input: string) => Promise<void>;
  computer?: (input: string) => Promise<void>;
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
  if (cmd === "/computer" || cmd.startsWith("/computer ")) {
    if (handlers.computer) await handlers.computer(cmd.slice(9).trim());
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
