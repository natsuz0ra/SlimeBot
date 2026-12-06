import React, { useEffect, useState } from "react";
import { Text } from "ink";
import { CLI_STATUS_COLORS } from "../utils/theme.js";
import { getStatusColorLevel, interpolateWaveColor } from "./WaveText.js";

export type SpinnerVariant = "waiting" | "thinking" | "tool" | "planning" | "approval";
export const SPINNER_FRAME_INTERVAL = 90;

const STARLIGHT_FRAMES = ["·", "✧", "✦", "✶", "✷", "✸", "✷", "✶", "✦", "✧"];
const FRAMES = {
  waiting: STARLIGHT_FRAMES,
  thinking: STARLIGHT_FRAMES,
  tool: ["⣾⣽", "⣻⢿", "⡿⣟", "⣯⣷"],
  planning: ["◇", "◈", "◆", "◈"],
  approval: ["▲"],
} as const;

export function getSpinnerFrame(variant: SpinnerVariant, phase: number): string {
  const frames = FRAMES[variant];
  return frames[phase % frames.length]!;
}

interface SpinnerProps {
  phase?: number;
  variant?: SpinnerVariant;
  colorLevel?: number;
}

export function Spinner({ phase, variant = "waiting", colorLevel = getStatusColorLevel() }: SpinnerProps): React.ReactElement {
  const [frame, setFrame] = useState(0);
  const animated = phase === undefined && variant !== "approval";
  useEffect(() => {
    if (!animated) return;
    const timer = setInterval(() => setFrame(current => current + 1), SPINNER_FRAME_INTERVAL);
    return () => clearInterval(timer);
  }, [animated]);

  const currentPhase = phase ?? frame;
  let color: string = CLI_STATUS_COLORS[variant].fallback;
  if (colorLevel >= 3 && (variant === "waiting" || variant === "thinking")) {
    const progress = (currentPhase % STARLIGHT_FRAMES.length) / STARLIGHT_FRAMES.length;
    const intensity = (1 - Math.cos(2 * Math.PI * progress)) / 2;
    const rgb = interpolateWaveColor(CLI_STATUS_COLORS[variant].wave, intensity);
    color = `rgb(${rgb.join(",")})`;
  }
  return <Text bold={colorLevel > 0} color={colorLevel > 0 ? color : undefined} wrap="truncate">{getSpinnerFrame(variant, currentPhase)}</Text>;
}
