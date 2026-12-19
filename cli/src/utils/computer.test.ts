import assert from "node:assert/strict";
import test from "node:test";
import { runCliCommand, type CliCommandHandlers } from "../controllers/commands.js";
import { formatComputerStatus, runComputerCommand, type ComputerInstallState } from "./computer.js";

test("routes /cua subcommands through the status, install, update, and Doctor APIs", async () => {
  const calls: string[] = [];
  const state: ComputerInstallState = {
    active: true, stage: "downloading", operation: "install", version: "0.73.0",
    downloadedBytes: 1024 ** 2, totalBytes: 2 * 1024 ** 2,
  };
  const client = {
    getComputerStatus: async (refresh?: boolean) => {
      calls.push(`status:${refresh}`);
      return { installed: false, running: false, install: state };
    },
    installComputerDriver: async () => { calls.push("install"); return state; },
    updateComputerDriver: async () => { calls.push("update"); return { ...state, operation: "update" as const }; },
    doctorComputerUse: async () => {
      calls.push("doctor");
      return { ok: false, toolCount: 63, checks: [{ name: "screen_capture", status: "warn", hint: "Grant access." }] };
    },
  };
  const output: string[] = [];
  const handlers = {
    cua: async (command: string) => { output.push(await runComputerCommand(client, command)); },
    unknownCommand: (command: string) => assert.fail(command),
  } as unknown as CliCommandHandlers;

  for (const command of ["", " status --refresh", " install", " update", " doctor", " invalid"]) {
    await runCliCommand(`/cua${command}`, handlers);
  }
  assert.deepEqual(calls, ["status:false", "status:true", "install", "update", "doctor"]);
  assert.match(output[0], /1.0 MiB \/ 2.0 MiB/);
  assert.match(output[2], /v0.73.0 installation in progress\. Use \/cua status to check progress\./);
  assert.match(output[3], /v0.73.0 update in progress/);
  assert.match(output[4], /\[WARN\] screen capture\n  Grant access\./);
  assert.equal(output[5], "Usage: /cua [status [--refresh] | install | update | doctor]");
});

test("reports macOS permission setup failures as follow-up to a completed install", () => {
  const output = formatComputerStatus({
    installed: true, running: false,
    install: { active: false, stage: "complete", downloadedBytes: 0, totalBytes: 0, permissionSetupError: "No desktop" },
  });
  assert.match(output, /Driver installed\. Run \/cua doctor/);
});
