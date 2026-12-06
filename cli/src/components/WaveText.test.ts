import assert from "node:assert/strict";
import test from "node:test";
import { stringWidth } from "../utils/stringWidth.js";
import { stripAnsi } from "../utils/terminal.js";
import { CLI_STATUS_COLORS } from "../utils/theme.js";
import { getStatusColorLevel, renderWaveText } from "./WaveText.js";

test("wave text sweeps through each animated palette and repeats smoothly", () => {
  const text = "Streaming";
  for (const variant of ["waiting", "thinking", "tool", "planning"] as const) {
    const { wave } = CLI_STATUS_COLORS[variant];
    const first = renderWaveText(text, 0, wave, true, 20);
    const later = renderWaveText(text, 16, wave, true, 20);
    assert.equal(stripAnsi(first), text);
    assert.equal(stripAnsi(later), text);
    assert.notEqual(first, later);
    assert.equal(first, renderWaveText(text, 32, wave, true, 20));
    const colors = first.match(/\x1b\[38;2;\d+;\d+;\d+m/g)!;
    assert.equal(colors.length, text.length);
    assert.ok(new Set(colors).size > 1);
    assert.match(first, /\x1b\[39m$/);
  }
});

test("non-truecolor, NO_COLOR, and approval render wave text without raw ANSI", () => {
  const text = "Thinking…";
  const { wave } = CLI_STATUS_COLORS.thinking;
  for (const [level, env] of [
    [0, {}], [1, {}], [2, {}], [3, { NO_COLOR: "" }], [3, { NO_COLOR: "1" }], [3, { FORCE_COLOR: "0" }],
  ] as const) {
    assert.equal(renderWaveText(text, 8, wave, getStatusColorLevel(level, env) >= 3, 20), text);
  }
  assert.equal(getStatusColorLevel(3, {}), 3);
  for (const phase of [0, 8, 16]) {
    assert.equal(renderWaveText("Tool approval required", phase, CLI_STATUS_COLORS.approval.wave, true, 30), "Tool approval required");
  }
});

test("wave truncation preserves terminal cell width, graphemes, and complete ANSI sequences", () => {
  const { wave } = CLI_STATUS_COLORS.waiting;
  const text = "👩‍💻你好世界";
  const colored = renderWaveText(text, 8, wave, true, 5);
  assert.match(colored, /^\x1b\[38;2;\d+;\d+;\d+m👩‍💻\x1b\[38;2;\d+;\d+;\d+m你\x1b\[38;2;\d+;\d+;\d+m…\x1b\[39m$/);
  assert.equal(stripAnsi(colored), "👩‍💻你…");
  assert.equal(stringWidth(colored), 5);
  assert.equal(renderWaveText(text, 8, wave, false, 5), "👩‍💻你…");
  assert.equal(renderWaveText(text, 8, wave, true, 0), "");
});
