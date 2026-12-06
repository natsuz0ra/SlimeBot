import assert from "node:assert/strict";
import test from "node:test";
import React from "react";
import { EmptySessionView } from "./EmptySessionView.js";

async function paint(width: number, terminalRows: number, modelReady: boolean, platform: NodeJS.Platform) {
  const { renderToScreen } = await import(new URL("../../packages/ink/src/ink/render-to-screen.ts", import.meta.url).href);
  const { cellAt } = await import(new URL("../../packages/ink/src/ink/screen.ts", import.meta.url).href);
  const element = React.createElement(EmptySessionView, { cwd: "C:/work/long/project", width, terminalRows, modelReady, platform });
  const { screen, height } = renderToScreen(element, width);
  return Array.from({ length: height }, (_, y) =>
    Array.from({ length: width }, (_, x) => cellAt(screen, x, y).char).join("").trimEnd(),
  );
}

test("welcome names the workspace, model setup, and platform shortcuts", async () => {
  const windows = (await paint(80, 24, false, "win32")).join("\n");
  assert.match(windows, /\/model or \/provider/);
  assert.match(windows, /Workspace C:\/work\/long\/project/);
  assert.match(windows, /\/help.*\/session.*@file/);
  assert.match(windows, /Shift\+Tab.*Ctrl\+O.*Ctrl\+T/);
  const mac = (await paint(80, 24, true, "darwin")).join("\n");
  assert.match(mac, /Ready to chat/);
  assert.match(mac, /Shift\+Tab.*\^O.*\^T/);
});

test("welcome fits short terminals and keeps setup available", async () => {
  const lines = await paint(24, 9, false, "linux");
  assert.equal(lines.length, 2);
  assert.equal(lines[0], "/model or /provider");
  assert.match(lines[1]!, /project$/);
});
