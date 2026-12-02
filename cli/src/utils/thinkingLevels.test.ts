import assert from "node:assert/strict";
import test from "node:test";
import { createInitialState, reducer } from "../reducer.js";
import { THINKING_LEVELS, type ThinkingCapability } from "../types.js";
import { availableThinkingLevels, fitThinkingLevel, fixedThinkingStatus, normalizeThinkingLevel, thinkingLabel } from "./thinkingLevels.js";

const sparse: ThinkingCapability = { mode: "levels", supported: true, canDisable: false, levels: ["low", "high", "max"] };
const toggle: ThinkingCapability = { mode: "toggle", supported: true, canDisable: true };

test("CLI recognizes all canonical levels and aliases", () => {
  assert.deepEqual(THINKING_LEVELS.map(normalizeThinkingLevel), THINKING_LEVELS);
  assert.equal(normalizeThinkingLevel(" NONE "), "off");
  assert.equal(normalizeThinkingLevel("ULTRA"), "max");
  assert.equal(normalizeThinkingLevel("light"), "low");
  assert.equal(normalizeThinkingLevel("extra_high"), "xhigh");
  assert.equal(normalizeThinkingLevel("bogus"), undefined);
});

test("CLI fits effort with upward ties without selecting off for an enabled request", () => {
  assert.equal(fitThinkingLevel("medium", sparse), "high");
  assert.equal(fitThinkingLevel("xhigh", sparse), "max");
  assert.equal(fitThinkingLevel("off", sparse), "low");
  assert.equal(fitThinkingLevel("minimal", toggle), "high");
  assert.deepEqual(availableThinkingLevels(toggle), ["off", "high"]);
  assert.equal(thinkingLabel("high", toggle), "on");
  const always = { mode: "always", supported: true, canDisable: false } as const;
  assert.deepEqual(availableThinkingLevels(always), []);
  assert.match(fixedThinkingStatus(always), /always thinks/);
});

test("model selection aligns the effective level while preserving the saved preference", () => {
  let state = createInitialState("http://localhost", "token", "/tmp", "test");
  state = reducer(state, { type: "SET_THINKING_LEVEL", level: "xhigh" });
  state = reducer(state, { type: "SET_MODEL", modelId: "sparse", modelName: "Sparse", thinking: sparse });
  assert.equal(state.thinkingPreference, "xhigh");
  assert.equal(state.thinkingLevel, "max");
  state = reducer(state, { type: "SET_MODEL", modelId: "unrestricted", modelName: "Unrestricted" });
  assert.equal(state.thinkingLevel, "xhigh");
});
