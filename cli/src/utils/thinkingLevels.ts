import { THINKING_LEVELS, type ThinkingCapability, type ThinkingLevel } from "../types.js";

const aliases: Record<string, ThinkingLevel> = {
  none: "off", ultra: "max", light: "low", extra_high: "xhigh", default: "medium",
};

export function normalizeThinkingLevel(value: string): ThinkingLevel | undefined {
  const level = value.trim().toLowerCase();
  if (!level) return "off";
  if ((THINKING_LEVELS as readonly string[]).includes(level)) return level as ThinkingLevel;
  return Object.hasOwn(aliases, level) ? aliases[level] : undefined;
}

export function availableThinkingLevels(capability?: ThinkingCapability): readonly ThinkingLevel[] {
  if (!capability) return THINKING_LEVELS;
  if (capability.mode === "none" || capability.mode === "always") return [];
  if (capability.mode === "toggle") return ["off", "high"];
  return capability.levels ?? THINKING_LEVELS;
}

export function fitThinkingLevel(want: string, capability?: ThinkingCapability): ThinkingLevel {
  const desired = normalizeThinkingLevel(want) ?? "off";
  const supported = availableThinkingLevels(capability);
  if (!supported.length) return "off";
  if (supported.includes(desired)) return desired;

  const target = THINKING_LEVELS.indexOf(desired);
  let best = desired;
  let bestDistance = Infinity;
  for (const level of supported) {
    if (level === "off") continue;
    const rank = THINKING_LEVELS.indexOf(level);
    const distance = Math.abs(rank - target);
    if (distance < bestDistance || (distance === bestDistance && rank > THINKING_LEVELS.indexOf(best))) {
      best = level;
      bestDistance = distance;
    }
  }
  return best;
}

export function thinkingLabel(level: ThinkingLevel, capability?: ThinkingCapability): string {
  return capability?.mode === "toggle" && level === "high" ? "on" : level;
}

export function fixedThinkingStatus(capability?: ThinkingCapability): string {
  if (capability?.mode === "none") return "The selected model does not support thinking.";
  if (capability?.mode === "always") return "The selected model always thinks.";
  return "";
}
