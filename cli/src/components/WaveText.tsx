import React from "react";
import chalk from "chalk";
import { Text } from "ink";
import { getGraphemeSegmenter } from "../utils/intl.js";
import { fitTerminalLine } from "../utils/stringWidth.js";

type WavePalette = readonly [string, string, string];

const SWEEP_FRAMES = 32;
const HIGHLIGHT_RADIUS = 0.35;

export function getStatusColorLevel(level = chalk.level, env = process.env): number {
  return env.NO_COLOR !== undefined || env.FORCE_COLOR === "0" ? 0 : level;
}

export function interpolateWaveColor(palette: WavePalette, intensity: number): number[] {
  const segment = intensity < 0.5 ? 0 : 1;
  const mix = intensity * 2 - segment;
  const from = Number.parseInt(palette[segment].slice(1), 16);
  const to = Number.parseInt(palette[segment + 1]!.slice(1), 16);
  return [16, 8, 0].map(shift => {
    const start = (from >> shift) & 255;
    const end = (to >> shift) & 255;
    return Math.round(start + (end - start) * mix);
  });
}

export function renderWaveText(
  text: string,
  phase: number,
  palette: WavePalette | undefined,
  colorEnabled: boolean,
  maxWidth: number,
): string {
  const fitted = fitTerminalLine(text, maxWidth);
  if (!fitted || !palette || !colorEnabled) return fitted;

  const characters = Array.from(getGraphemeSegmenter().segment(fitted), ({ segment }) => segment);
  const span = Math.max(1, characters.length - 1);
  // Let the highlight pass beyond each end so the sweep loops smoothly.
  const progress = ((phase + 5) % SWEEP_FRAMES) / SWEEP_FRAMES;
  const center = progress * (1 + 2 * HIGHLIGHT_RADIUS) - HIGHLIGHT_RADIUS;
  const colored = characters.map((character, index) => {
    const distance = Math.abs(index / span - center) / HIGHLIGHT_RADIUS;
    const intensity = (1 + Math.cos(Math.PI * Math.min(distance, 1))) / 2;
    const rgb = interpolateWaveColor(palette, intensity);
    return `\x1b[38;2;${rgb.join(";")}m${character}`;
  });
  return colored.join("") + "\x1b[39m";
}

interface WaveTextProps {
  text: string;
  phase: number;
  palette?: WavePalette;
  fallbackColor: string;
  colorLevel: number;
  maxWidth: number;
}

export function WaveText({ text, phase, palette, fallbackColor, colorLevel, maxWidth }: WaveTextProps): React.ReactElement {
  const waveEnabled = Boolean(palette) && colorLevel >= 3;
  const color = waveEnabled || colorLevel === 0 ? undefined : fallbackColor;
  return <Text color={color}>{renderWaveText(text, phase, palette, waveEnabled, maxWidth)}</Text>;
}
