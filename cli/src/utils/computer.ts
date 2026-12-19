export interface ComputerInstallState {
  active: boolean;
  operation?: "install" | "update";
  stage: string;
  version?: string;
  downloadedBytes: number;
  totalBytes: number;
  error?: string;
  permissionSetupError?: string;
}

export interface ComputerStatus {
  installed: boolean;
  version?: string;
  source?: "managed" | "system_path" | "env_override";
  executable?: string;
  running: boolean;
  install: ComputerInstallState;
  update?: { version: string; available: boolean; error?: string };
}

export interface ComputerDoctorReport {
  ok: boolean;
  toolCount: number;
  checks: { name: string; status: string; detail?: string; hint?: string }[];
}

interface ComputerClient {
  getComputerStatus(refresh?: boolean): Promise<ComputerStatus>;
  installComputerDriver(): Promise<ComputerInstallState>;
  updateComputerDriver(): Promise<ComputerInstallState>;
  doctorComputerUse(): Promise<ComputerDoctorReport>;
}

const sources = { managed: "SlimeBot managed", system_path: "system PATH", env_override: "environment override" };
const bytes = (value: number) => `${(value / 1024 ** 2).toFixed(1)} MiB`;

export function formatComputerStatus(status: ComputerStatus): string {
  const { installed, executable, version, source, running, install, update } = status;
  const lines = [installed ? `cua-driver${version ? ` v${version}` : ""} · ${running ? "session running" : "session stopped"}` : "cua-driver is not installed."];
  if (source) lines.push(`Source: ${sources[source]}`);
  if (executable) lines.push(`Executable: ${executable}`);
  if (update?.available) lines.push(`Update available: v${update.version}`);
  if (update?.error) lines.push(`Release check: ${update.error}`);
  if (install.active) {
    const progress = install.totalBytes > 0
      ? ` · ${bytes(install.downloadedBytes)} / ${bytes(install.totalBytes)}`
      : install.downloadedBytes > 0 ? ` · ${bytes(install.downloadedBytes)}` : "";
    lines.push(`${install.operation === "update" ? "Update" : "Install"}: ${install.stage}${install.version ? ` v${install.version}` : ""}${progress}`);
  } else if (install.error) {
    lines.push(`Driver installation failed: ${install.error}`);
  } else if (install.stage === "canceled") {
    lines.push("Driver installation canceled.");
  } else if (install.permissionSetupError) {
    lines.push("Driver installed. Run /cua doctor for help granting CuaDriver Accessibility and Screen Recording access.");
  }
  return lines.join("\n");
}

export async function runComputerCommand(client: ComputerClient, command: string): Promise<string> {
  switch (command) {
    case "":
    case "status":
    case "status --refresh":
      return formatComputerStatus(await client.getComputerStatus(command === "status --refresh"));
    case "install":
    case "update": {
      const state = command === "install" ? await client.installComputerDriver() : await client.updateComputerDriver();
      const target = state.version ? ` v${state.version}` : "";
      return `cua-driver${target} ${state.operation === "update" ? "update" : "installation"} in progress. Use /cua status to check progress.`;
    }
    case "doctor": {
      const report = await client.doctorComputerUse();
      const title = `Computer Use Doctor · ${report.ok ? "ready" : "needs attention"} · ${report.toolCount} MCP tools`;
      const checks = report.checks.flatMap(({ name, status, detail, hint }) => [
        `[${status.toUpperCase()}] ${name.replaceAll("_", " ")}${detail ? ` · ${detail}` : ""}`,
        ...(hint ? [`  ${hint}`] : []),
      ]);
      return [title, ...checks].join("\n");
    }
    default:
      return "Usage: /cua [status [--refresh] | install | update | doctor]";
  }
}
