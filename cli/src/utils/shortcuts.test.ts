import assert from "node:assert/strict";
import test from "node:test";
import { getChatShortcutAction, getCliShortcuts, isCtrlKey } from "./shortcuts.js";

test("terminal labels use caret notation only on macOS", () => {
  for (const platform of ["win32", "darwin", "linux"] as const) {
    const keys = getCliShortcuts(platform);
    const prefix = platform === "darwin" ? "^" : "Ctrl+";
    assert.deepEqual([keys.tools, keys.thinking, keys.compact, keys.save, keys.toggle],
      ["O", "T", "K", "S", "E"].map(letter => prefix + letter));
    assert.equal(keys.plan, "Shift+Tab");
  }
});

test("chat shortcuts accept Caps Lock and raw terminal control bytes", () => {
  const plain = { ctrl: false, meta: false };
  const ctrl = { ...plain, ctrl: true };
  for (const [letter, code, action] of [
    ["O", 15, "TOGGLE_TOOL_OUTPUT"], ["T", 20, "TOGGLE_THINKING"], ["K", 11, "TOGGLE_COMPACT"],
  ] as const) {
    assert.equal(getChatShortcutAction(letter, ctrl), action);
    assert.equal(getChatShortcutAction(String.fromCharCode(code), plain), action);
    assert.equal(getChatShortcutAction(String.fromCharCode(code), ctrl), action);
    assert.equal(getChatShortcutAction(letter, plain), undefined);
    assert.equal(getChatShortcutAction(letter, { ctrl: true, meta: true }), undefined);
  }
  assert.equal(isCtrlKey(String.fromCharCode(19), plain, "s"), true);
  assert.equal(getChatShortcutAction(String.fromCharCode(15) + "x", plain), undefined);
});
