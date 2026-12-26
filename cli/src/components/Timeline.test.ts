import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import test from "node:test";
import React from "react";
import chalk from "chalk";
import { Box, Text } from "ink";
import type { TimelineEntry } from "../types";
import { Timeline } from "./Timeline";
import { getSpinnerFrame, type SpinnerVariant } from "./Spinner";
import {
  PLAN_GOLD,
  WAITING_STATS_COLOR,
  buildTimelineDisplayRows,
  formatRunSubagentDetailLines,
  formatThinkingLabel,
  formatToolOutputLines,
  formatToolParamLines,
  formatToolStatusPart,
  formatToolTitle,
  formatTimelineToolInvocation,
  formatToolActivityHeader,
  formatToolActivitySummary,
  getToolActivityStatus,
  readTimelineToolResult,
  formatPlanFrameLines,
  shouldShowWaitingPrompt,
} from "../utils/timelineFormat";
import { stringWidth } from "../utils/stringWidth";
import { DOT, stripAnsi } from "../utils/terminal";
import { getCliShortcuts } from "../utils/shortcuts.js";
import { CLI_SYMBOLS, CLI_THEME } from "../utils/theme";
import { WAITING_PHRASES } from "../utils/waitingPhrases";

const shortcuts = getCliShortcuts();

test("Timeline aligns user and assistant markers with the first visible line and preserves CJK wrapping", async () => {
  const { renderToScreen } = await import(new URL("../../packages/ink/src/ink/render-to-screen.ts", import.meta.url).href);
  const { cellAt } = await import(new URL("../../packages/ink/src/ink/screen.ts", import.meta.url).href);
  const props = {
    blinkOn: true, streaming: false, liveAssistant: "",
    maxWidth: 6, compact: false, toolOutputExpanded: false, planGenerating: false, planReceived: false,
  };
  for (const [kind, marker] of [["user", "❯"], ["assistant", DOT]] as const) {
    const content = " \n\n你好世界";
    const timeline = React.createElement(Timeline, { ...props, entries: [{ kind, content }] });
    const { screen, height } = renderToScreen(React.createElement(Box, { flexDirection: "column" },
      React.createElement(Text, null, " "),
      timeline,
    ), props.maxWidth);
    assert.equal(height, 3, kind);
    assert.equal(cellAt(screen, 0, 0).char, " ", kind);
    assert.equal(cellAt(screen, 2, 0).char, " ", kind);
    assert.equal(cellAt(screen, 0, 1).char, marker, kind);
    assert.equal(cellAt(screen, 1, 1).char, " ", kind);
    assert.equal(cellAt(screen, 2, 1).char, "你", kind);
    assert.equal(cellAt(screen, 4, 1).char, "好", kind);
    assert.equal(cellAt(screen, 0, 2).char, " ", kind);
    assert.equal(cellAt(screen, 1, 2).char, " ", kind);
    assert.equal(cellAt(screen, 2, 2).char, "世", kind);

    const empty = renderToScreen(React.createElement(Timeline, {
      ...props, entries: [{ kind, content: " \n  \n" }],
    }), props.maxWidth);
    assert.equal(empty.height, 1, kind);
    assert.equal(cellAt(empty.screen, 0, 0).char, marker, kind);
  }
});

function tool(fields: Partial<TimelineEntry> = {}): TimelineEntry {
  return { kind: "tool", content: "", status: "completed", ...fields };
}

async function paintTimeline(entries: TimelineEntry[], maxWidth = 80, options: Partial<React.ComponentProps<typeof Timeline>> = {}) {
  const { renderToScreen } = await import(new URL("../../packages/ink/src/ink/render-to-screen.ts", import.meta.url).href);
  const { cellAt } = await import(new URL("../../packages/ink/src/ink/screen.ts", import.meta.url).href);
  const result = renderToScreen(React.createElement(Timeline, {
    entries, maxWidth, blinkOn: true, streaming: false, liveAssistant: "",
    compact: false, toolOutputExpanded: false, planGenerating: false, planReceived: false, ...options,
  }), maxWidth);
  const cell = (x: number, y: number) => cellAt(result.screen, x, y);
  const lines = Array.from({ length: result.height }, (_, y) =>
    Array.from({ length: maxWidth }, (_, x) => cell(x, y).char).join("").trimEnd(),
  );
  return { lines, cell };
}

test("Timeline shows the last turn's MCP warning and a settings hint", async () => {
  const { lines } = await paintTimeline([{ kind: "assistant", content: "Done." }], 80, {
    mcpWarnings: [{ configId: "docs", serverName: "Docs", error: "connection closed" }],
  });
  assert.ok(lines.some(line => line.includes("Check /mcp.")));
  assert.ok(lines.some(line => line.includes("Docs - connection closed")));
});

const terminalResult = {
  output: "terminal buffer",
  stdout: "hello\nworld",
  stderr: "warning\nfrom stderr",
  exit_code: 0,
  timeout: false,
  completed: true,
  duration_ms: 20,
};

test("tool headings use verbs, retain unknown tool names, and deduplicate terminal dispatch", () => {
  assert.equal(formatTimelineToolInvocation("terminal", "terminal"), "Ran");
  assert.equal(formatTimelineToolInvocation("exec", "run"), "Ran");
  assert.equal(formatTimelineToolInvocation("github", "search_repositories"), "github search_repositories");
  assert.equal(formatTimelineToolInvocation("external", "EXTERNAL"), "external");
});

test("terminal shows the real command as a single heading and hides successful output", async () => {
  const entry = tool({ toolName: "terminal", command: "terminal", params: { command: "git status" }, output: JSON.stringify(terminalResult) });
  const { lines } = await paintTimeline([entry]);
  assert.deepEqual(lines, ["● Ran git status ✓", "  │ Exit 0 · 20 ms"]);
});

test("generic terminal output has distinct command, parameters, stdout, stderr, output and exit metadata", async () => {
  const entry = tool({ toolName: "terminal", command: "terminal", params: { command: "git status", timeout: 3 }, output: JSON.stringify(terminalResult) });
  const { lines } = await paintTimeline([entry], 60, { toolOutputExpanded: true });
  assert.deepEqual(lines, [
    "● Ran git status ✓",
    "  │ Command", "  │   git status", "  │",
    "  │ Parameters", "  │   timeout: 3", "  │",
    "  │ stdout", "  │   hello", "  │   world", "  │",
    "  │ stderr", "  │   warning", "  │   from stderr", "  │",
    "  │ Output", "  │   terminal buffer", "  │",
    "  │ Exit 0 · 20 ms",
  ]);
});

test("generic terminal output supports only output and execution fields", () => {
  const raw = JSON.stringify({ output: "raw text", exit_code: 0, timeout: false, completed: true });
  const lines = formatToolOutputLines(tool({ toolName: "terminal", output: raw }), 60, true);
  assert.deepEqual(lines.map(line => line.trimEnd()), ["  │ Output", "  │   raw text", "  │", "  │ Exit 0"]);
});

test("ACP terminal takes the command from raw input and parses a result followed by display content", async () => {
  const entry = tool({
    toolName: "terminal", command: "terminal", params: { title: "Run shell", input: { command: "git status", cwd: "repo" } },
    output: JSON.stringify({ output: "clean working tree", exit_code: 0 }) + "\nACP display note",
  });
  assert.deepEqual((await paintTimeline([entry])).lines, ["● Ran git status ✓", "  │ Exit 0"]);
  const { lines } = await paintTimeline([entry], 70, { toolOutputExpanded: true });
  assert.ok(lines.includes("  │ Command"));
  assert.ok(lines.includes("  │   git status"));
  assert.ok(lines.includes("  │   clean working tree"));
  assert.ok(lines.includes("  │   ACP display note"));
  assert.doesNotMatch(lines.join("\n"), /"exit_code"/);
});

test("terminal buffer and ACP display text are not repeated when stdout already contains them", () => {
  const entry = tool({ output: JSON.stringify({ output: "same", stdout: "same\n", exit_code: 0 }) + "\nsame" });
  const lines = formatToolOutputLines(entry, 50, true);
  assert.equal(lines.filter(line => line.endsWith("same")).length, 1);
  assert.ok(lines.includes("  │ stdout"));
});

test("structured exec output preserves legacy escaped line breaks", () => {
  const entry = tool({
    toolName: "exec", command: "run", output: JSON.stringify({
      stdout: "hello\\nworld", stderr: "", exit_code: 0, timed_out: false, truncated: false,
      shell: "powershell", working_directory: "C:/repo", duration_ms: 20,
    }),
  });
  const lines = formatToolOutputLines(entry, 80, true);
  assert.ok(lines.includes("  │ stdout"));
  assert.ok(lines.includes("  │   hello"));
  assert.ok(lines.includes("  │   world"));
  assert.ok(lines.includes("  │ Exit 0 · 20 ms"));
  assert.ok(lines.includes("  │   C:/repo"));
  assert.deepEqual(formatToolOutputLines(entry, 80, false), ["  │ Exit 0 · 20 ms"]);
});

test("nonzero exit uses a failed badge and shows only the first error line with the shortcut", async () => {
  const entry = tool({
    toolName: "exec", command: "run", params: { command: "npm test" },
    output: JSON.stringify({ ...terminalResult, exit_code: 2, stderr: "boom one\nboom two" }),
  });
  const { lines } = await paintTimeline([entry], 48);
  assert.deepEqual(lines, ["● Ran npm test ✕ failed", "  │ boom one · " + shortcuts.tools + " details"]);
});

test("narrow terminals keep a failure preview and the shortened keyboard hint together", async () => {
  const entry = tool({ toolName: "terminal", error: "permission denied\nsecond line", status: "error" });
  const { lines } = await paintTimeline([entry], 24);
  assert.equal(lines.length, 2);
  assert.match(lines[1]!, /^  │ permission(?: den)?… · /);
  assert.ok(lines[1]!.endsWith(shortcuts.tools));
});

test("generic timeout reports failure and incomplete commands retain their execution summary", () => {
  const entry = tool({ toolName: "terminal", output: JSON.stringify({ timeout: true }) });
  assert.equal(readTimelineToolResult(entry).status, "error");
  assert.match(formatToolOutputLines(entry, 48, false)[0]!, /Timed out · (?:Ctrl\+O|\^O)/);
  entry.output = JSON.stringify({ completed: false, output: "background process" });
  assert.deepEqual(formatToolOutputLines(entry, 48, false), ["  │ Command still running"]);
});

test("tool summary reports available match and file counts", () => {
  const entry = tool({ toolName: "grep", output: JSON.stringify({ matches: ["a", "b"], file_count: 1 }) });
  assert.deepEqual(formatToolOutputLines(entry, 60, false), ["  │ 2 matches · 1 file"]);
});

test("ripgrep and glob summaries read real backend count formats without showing matching paths", () => {
  const grep = tool({ toolName: "grep", output: "src/a.ts:2\nsrc/b.ts:1\n\nFound 3 total occurrences across 2 files with pagination = offset: 0" });
  const glob = tool({ toolName: "glob", output: "Found 3 of 6 files, truncated=true\na.ts\nb.ts\nc.ts" });
  assert.deepEqual(formatToolOutputLines(grep, 80, false), ["  │ Found 3 total occurrences across 2 files"]);
  assert.deepEqual(formatToolOutputLines(glob, 80, false), ["  │ Found 3 of 6 files"]);
});

test("unrecognized plain output falls back to a truncated first-line summary", () => {
  assert.deepEqual(formatToolOutputLines(tool({ output: "1234567890\nsecond" }), 10, false), ["  │ 12345…"]);
});

test("unrecognized structured output expands as the original text", () => {
  const output = '{"payload":{"author":"me"}}';
  const entry = tool({ output });
  assert.deepEqual(formatToolOutputLines(entry, 80, false), ["  │ Output available"]);
  assert.deepEqual(formatToolOutputLines(entry, 80, true), ["  │ Output", "  │   " + output]);
});

test("expanded long output shows eight lines and the omitted line count", () => {
  const output = Array.from({ length: 12 }, (_, i) => "line " + (i + 1)).join("\n");
  const lines = formatToolOutputLines(tool({ output }), 80, true);
  assert.equal(lines.length, 10);
  assert.equal(lines.at(-1), "  │   … 4 more lines");
  assert.doesNotMatch(lines.join("\n"), /line 9/);
});

test("width fitting preserves CJK cells, aligned details, and the status at the end of the header", async () => {
  const entry = tool({
    toolName: "terminal", command: "terminal", params: { command: "检查".repeat(20) },
    output: JSON.stringify({ stdout: "你好".repeat(10), stderr: "消息", exit_code: 0 }),
  });
  const width = 25;
  const { lines, cell } = await paintTimeline([entry], width, { toolOutputExpanded: true });
  assert.match(lines[0]!, /^● Ran (?:检查)+检?… ✓$/);
  assert.equal(cell(24, 0).char, "✓");
  const stdout = lines.findIndex(line => line.endsWith("stdout"));
  const stderr = lines.findIndex(line => line.endsWith("stderr"));
  assert.equal(cell(2, stdout + 1).char, "│");
  assert.equal(cell(6, stdout + 1).char, "你");
  assert.equal(cell(8, stdout + 1).char, "好");
  assert.equal(cell(2, stdout + 2).char, "│");
  assert.equal(cell(6, stdout + 2).char, "好");
  assert.equal(cell(2, stderr + 1).char, "│");
  assert.equal(cell(6, stderr + 1).char, "消");
  assert.ok(lines.every(line => stringWidth(line) <= width));
});

test("web extract displays the title until expanded and then reveals its content", () => {
  const entry = tool({
    toolName: "web_extract", command: "extract",
    output: "URL: https://example.test/article\nTitle: Example Article\nContent:\nExtracted page body",
  });
  assert.deepEqual(formatToolOutputLines(entry, 80, false), ["  │ Example Article"]);
  assert.match(formatToolOutputLines(entry, 80, true).join("\n"), /Extracted page body/);
});

test("web request failure summarizes the message without the response body", () => {
  const entry = tool({ toolName: "web_extract", command: "extract", status: "error", error: "HTTP 503\nBody: full response" });
  assert.deepEqual(formatToolOutputLines(entry, 80, false), ["  │ HTTP 503 · " + shortcuts.tools + " details"]);
  assert.match(formatToolOutputLines(entry, 80, true).join("\n"), /full response/);
});

test("file read shows the available line count without exposing the file until expanded", async () => {
  const entry = tool({
    toolName: "file_read", command: "read", params: { file_path: "main.ts" },
    output: "File: main.ts\nTotal lines: 10\nShowing lines 2-4:\nsecret code",
  });
  assert.deepEqual((await paintTimeline([entry])).lines, ["● Read main.ts ✓", "  │ Read 3 of 10 lines, showing 2-4"]);
  assert.match((await paintTimeline([entry], 80, { toolOutputExpanded: true })).lines.join("\n"), /secret code/);
});

test("file edits show diff counts on a single line and reveal diff rows with a left border", async () => {
  const entry = tool({ toolName: "file_edit", command: "edit", params: { file_path: "a.ts", old_string: "old", new_string: "new" } });
  assert.deepEqual((await paintTimeline([entry])).lines, ["● Edited a.ts +1/-1 · " + shortcuts.tools + " diff ✓"]);
  const { lines, cell } = await paintTimeline([entry], 30, { toolOutputExpanded: true });
  assert.ok(lines.every((line, index) => index === 0 || cell(2, index).char === "│"));
  assert.match(lines.join("\n"), /- \d+ old/);
  assert.match(lines.join("\n"), /\+ \d+ new/);
  assert.doesNotMatch(lines.join("\n"), /[┌┐└┘]/);
});

test("expanded file edits share a 200-line budget across files", async () => {
  const entry = tool({ toolName: "file_edit", metadata: [["a", 120], ["b", 100]].map(([file, count]) => ({
    filePath: `${file}.txt`, operation: "Update",
    diffLines: Array.from({ length: Number(count) }, (_, i) => ({ kind: "added", newLine: i + 1, text: `${file}:${i + 1}` })),
  })) });
  assert.deepEqual((await paintTimeline([entry])).lines, ["● Edited 2 files · +220/-0 · " + shortcuts.tools + " diff ✓"]);
  const { lines } = await paintTimeline([entry], 70, { toolOutputExpanded: true });
  assert.equal(lines.filter(line => /[ab]:\d+$/.test(line)).length, 200);
  assert.ok(lines.some(line => line.endsWith("a:120")));
  assert.match(lines.at(-2)!, /b:80$/);
  assert.match(lines.at(-1)!, /… 20 more diff lines/);
});

test("batch file edits retain file, added and removed counts and expand metadata for both paths", async () => {
  const entry = tool({
    toolName: "file_edit", metadata: [
      { filePath: "a.ts", operation: "Update", diffLines: [
        { kind: "removed", oldLine: 1, text: "old a" }, { kind: "added", newLine: 1, text: "new a" },
      ] },
      { filePath: "b.ts", operation: "Update", diffLines: [
        { kind: "removed", oldLine: 1, text: "old b" }, { kind: "added", newLine: 1, text: "new b" },
      ] },
    ],
  });
  const { lines } = await paintTimeline([entry], 80, { toolOutputExpanded: true });
  assert.match(lines[0]!, /2 files · \+2\/-2 ✓$/);
  assert.match(lines.join("\n"), /a\.ts.*\n.*old a/);
  assert.match(lines.join("\n"), /b\.ts.*\n.*old b/);
});

test("HTML visuals show their titles without printing markup in the timeline", async () => {
  const entry = tool({ toolName: "html_render", command: "render", params: { title: "Sales chart", html: "<p>chart</p>" } });
  assert.equal(formatToolTitle(entry), "HTML Visual: Sales chart");
  assert.doesNotMatch(formatToolParamLines(entry, 80, true).join("\n"), /<p>chart<\/p>/);
  const { lines } = await paintTimeline([tool({ toolName: "exec", command: "run" }), entry]);
  assert.match(lines.join("\n"), /HTML Visual: Sales chart/);
});

test("nested JSON parameters only appear on expansion with their own section label", () => {
  const entry = tool({ params: { filters: { author: "Ada" }, command: "git status" } });
  assert.deepEqual(formatToolParamLines(entry, 80), []);
  assert.deepEqual(formatToolParamLines(entry, 80, true).map(line => line.trimEnd()), [
    "  │ Command", "  │   git status", "  │", "  │ Parameters",
    "  │   filters:", "  │     {", '  │       "author": "Ada"', "  │     }",
  ]);
});

test("formatThinkingLabel uses fixed duration after thinking completes", () => {
  const label = formatThinkingLabel({
    kind: "thinking",
    content: "",
    thinkingDone: true,
    thinkingStartedAt: 1_000,
    thinkingDurationMs: 1_750,
  }, false);

  assert.equal(label, "Thought · 1.8s · " + shortcuts.thinking);
});

test("tool badges share status colors and blink only while active", () => {
  assert.deepEqual(formatToolStatusPart("pending"), { text: "? approval", color: CLI_THEME.toolRunning, blink: true });
  assert.deepEqual(formatToolStatusPart("reviewing"), { text: "? review", color: CLI_THEME.toolRunning, blink: true });
  assert.deepEqual(formatToolStatusPart("executing"), { text: "… running", color: CLI_THEME.toolRunning, blink: true });
  assert.deepEqual(formatToolStatusPart("completed"), { text: "✓", color: CLI_THEME.toolDone, blink: false });
  assert.deepEqual(formatToolStatusPart("error"), { text: "✕ failed", color: CLI_THEME.toolError, blink: false });
  assert.deepEqual(formatToolStatusPart("rejected"), { text: "✕ denied", color: CLI_THEME.toolError, blink: false });
});

test("thinking is a one-line summary until explicitly expanded", async () => {
  const entries: TimelineEntry[] = [
    { kind: "user", content: "question" },
    { kind: "thinking", content: "Reasoning that wraps across the available terminal width.", thinkingDone: true, thinkingDurationMs: 2400 },
    { kind: "assistant", content: "answer" },
  ];
  const collapsed = await paintTimeline(entries, 30);
  assert.ok(collapsed.lines.includes("◌ Thought · 2.4s · " + shortcuts.thinking));
  assert.doesNotMatch(collapsed.lines.join("\n"), /Reasoning/);
  const expanded = await paintTimeline(entries, 30, { thinkingExpanded: true });
  assert.ok(expanded.lines.includes("◌ Thought · 2.4s"));
  assert.match(expanded.lines.join("\n"), /  Reasoning.*\n  /);
  assert.doesNotMatch(expanded.lines.join("\n"), /Ctrl\+T|\^T/);
});

test("buildTimelineDisplayRows groups member tools under an explicit Agent Team row", () => {
  const rows = buildTimelineDisplayRows([
    {
      kind: "team", content: "", teamRun: {
        id: "team-1", sessionId: "session-1", requestId: "request-1", status: "running",
        maxMembers: 8, maxParallel: 4, startedAt: "2026-07-29T00:00:00Z",
        members: [{ id: "member-1", teamRunId: "team-1", toolCallId: "tool-1", title: "Research", task: "Inspect", status: "running" }],
      },
    },
    { kind: "tool", content: "", toolCallId: "tool-1", toolName: "run_subagent", command: "delegate", status: "executing" },
    { kind: "assistant", content: "done" },
  ]);

  assert.deepEqual(rows.map((row) => row.kind), ["agent_team", "entry"]);
  assert.equal(rows[0]?.kind === "agent_team" ? rows[0].memberTools.length : 0, 1);
});

test("buildTimelineDisplayRows batches mixed tools and preserves questions and delegation", () => {
  const calls = [
    tool({ toolCallId: "find-1", toolName: "web_search" }),
    tool({ toolCallId: "find-2", toolName: "grep" }),
    tool({ toolCallId: "web", toolName: "web_extract" }),
    tool({ toolCallId: "edit", toolName: "file_edit" }),
    tool({ toolCallId: "read-1", toolName: "file_read", params: { requests: [{ file_path: "a.ts" }, { file_path: "b.ts" }] } }),
    tool({ toolCallId: "read-2", toolName: "file_read", params: { file_path: "c.ts" } }),
  ];
  const question = tool({ toolCallId: "question", toolName: "ask_questions" });
  const delegate = tool({ toolCallId: "agent", toolName: "run_subagent" });
  const hiddenTodo = tool({ toolCallId: "todo", toolName: "todo", command: "update" });
  const rows = buildTimelineDisplayRows([...calls.slice(0, 2), hiddenTodo, ...calls.slice(2), question, delegate]);
  assert.deepEqual(rows.map(row => row.kind), ["tool_activity", "entry", "entry"]);
  const group = rows[0];
  assert.ok(group?.kind === "tool_activity");
  assert.equal(group.items.length, 6);
  assert.equal(formatToolActivityHeader(group.items), "Searched 2 times · Fetched 1 page · Changed 1 file · Read 3 files");
  assert.deepEqual(rows[1], { kind: "entry", entry: question, nestedTools: undefined });
  assert.deepEqual(rows[2], { kind: "entry", entry: delegate, nestedTools: undefined });
});

test("terminal and exec calls share one counted heading and retain their details when expanded", async () => {
  const entries = [1, 2, 3].map(index => tool({
    toolName: index === 2 ? "exec" : "terminal", command: index === 2 ? "run" : "terminal",
    toolCallId: "run-" + index, params: { command: "command " + index },
    output: JSON.stringify({ output: "output " + index, exit_code: 0 }),
  }));
  assert.deepEqual((await paintTimeline(entries)).lines, ["● Ran 3 commands ✓", "  │ " + shortcuts.tools + " details"]);
  const { lines } = await paintTimeline(entries, 80, { toolOutputExpanded: true });
  for (const index of [1, 2, 3]) {
    assert.ok(lines.some(line => line.includes("command " + index)));
    assert.ok(lines.some(line => line.includes("output " + index)));
  }
});

test("streaming groups show the active target and accurate phase", async () => {
  const entries = ["first", "second", "third", "fourth", "latest"].map((query, index) =>
    tool({ toolName: "web_search", params: { query }, status: index === 4 ? "executing" : "completed" }));
  const { lines, cell } = await paintTimeline(entries, 100, { streaming: true, blinkOn: false });
  assert.equal(cell(0, 0).char, " ");
  assert.match(lines[0]!, /Searched 5 times … running$/);
  assert.match(lines[1]!, /Searched latest/);
  assert.doesNotMatch(lines.slice(0, 2).join("\n"), /first|second/);
  assert.equal(lines[2]!.trim(), "", "a blank line separates the tool group from the streaming status");
  assert.match(lines[3]!, /^⣾⣽ Running tools/);
  assert.ok(WAITING_PHRASES.every(phrase => !lines.some(line => line.includes(phrase))));
});

test("failed tool groups show failure count and a single error first line", async () => {
  const entries = [
    tool({ toolName: "exec", output: JSON.stringify({ exit_code: 2, stderr: "network failed\nprivate details" }) }),
    tool({ toolName: "terminal", status: "rejected", error: "rejected" }),
  ];
  const rows = buildTimelineDisplayRows(entries);
  const group = rows[0];
  assert.ok(group?.kind === "tool_activity");
  assert.equal(getToolActivityStatus(group.items), "error");
  assert.deepEqual(formatToolActivitySummary(group.items, 80), [
    "  │ 2 failed · " + shortcuts.tools + " details", "  │ Ran · network failed", "  │ Ran · rejected",
  ]);
  const { lines } = await paintTimeline(entries);
  assert.equal(lines[0], "● Ran 2 commands ✕ failed");
  assert.match(lines.join("\n"), /network failed.*\n.*rejected/);
  assert.doesNotMatch(lines.join("\n"), /private details/);
});

test("tool group expansion bounds the number of calls", async () => {
  const entries = Array.from({ length: 11 }, (_, index) => tool({
    toolName: "grep", params: { pattern: "pattern " + (index + 1) }, output: "result",
  }));
  const { lines } = await paintTimeline(entries, 80, { toolOutputExpanded: true });
  assert.match(lines.at(-1)!, /… 3 more tool calls/);
  assert.doesNotMatch(lines.join("\n"), /pattern 9/);
});

test("expanded activity keeps a late failure visible when the group is capped", async () => {
  const entries = Array.from({ length: 10 }, (_, index) => tool({
    toolCallId: "command-" + index, toolName: "exec", params: { command: "command " + index },
    ...(index === 9 ? { status: "error", error: "late failure" } : {}),
  }));
  const { lines } = await paintTimeline(entries, 80, { toolOutputExpanded: true });
  assert.match(lines.join("\n"), /command 9.*failed.*\n(?:.*\n)*.*late failure/);
  assert.match(lines.at(-1)!, /2 more tool calls/);
});

function runSubagentFixture(): { parent: TimelineEntry; nested: TimelineEntry[] } {
  return {
    parent: {
      kind: "tool",
      content: "",
      toolCallId: "parent",
      toolName: "run_subagent",
      command: "delegate",
      status: "completed",
      params: {
        context: "repo context line 1\nrepo context line 2\nrepo context line 3\nrepo context line 4",
        task: "inspect the display ordering\nthen report a concise answer",
        priority: "high",
      },
      output: "final result line 1\nfinal result line 2\nfinal result line 3\nfinal result line 4",
      subagentThinkings: [{
        content: "child reason 1\nchild reason 2\nchild reason 3\nchild reason 4",
        thinkingDone: true,
        thinkingDurationMs: 1250,
      }],
    },
    nested: [{
      kind: "tool",
      content: "hits",
      toolCallId: "child",
      toolName: "web_search",
      command: "search",
      status: "completed",
      output: "hits",
      parentToolCallId: "parent",
      subagentRunId: "run-1",
    }],
  };
}

test("collapsed subagents show a tool count without context, reasoning or output", async () => {
  const { parent, nested } = runSubagentFixture();
  const { lines } = await paintTimeline([parent, ...nested], 100);
  assert.deepEqual(lines, ["● Delegated task: inspect the display ordering ✓", "  │ 1 tool · " + shortcuts.tools + " details"]);
});

test("expanded subagents retain distinct context, task, params, child tools and output sections", () => {
  const { parent, nested } = runSubagentFixture();
  const lines = formatRunSubagentDetailLines(parent, nested, 100, true);
  const sections = ["Context", "Task", "Parameters", "Tools · 1 tool", "Output"];
  const positions = sections.map(label => lines.indexOf("  │ " + label));
  assert.ok(positions.every((position, index) => position >= 0 && (index === 0 || position > positions[index - 1]!)));
  assert.ok(lines.some(line => line.includes("repo context line 4")));
  assert.ok(lines.some(line => line.includes("final result line 4")));
  assert.ok(lines.some(line => line.includes("priority: high")));
  assert.doesNotMatch(lines.join("\n"), /child reason|context:|task:/i);
});

test("structured web search details preserve native provider, queries and sources", () => {
  const entry = tool({
    toolName: "web_search",
    output: JSON.stringify({
      native: true, provider: "google", queries: ["weather", "forecast"],
      results: [{ title: "Weather report", url: "https://example.com/report" }],
    }),
  });
  assert.match(formatToolOutputLines(entry, 90, false).join("\n"), /1 source/);
  const output = formatToolOutputLines(entry, 90, true).join("\n");
  assert.match(output, /google \(native\)/);
  assert.match(output, /forecast/);
  assert.match(output, /Weather report.*https:\/\/example\.com\/report/);
});

test("running subagents report thinking activity without exposing reasoning", () => {
  const { parent, nested } = runSubagentFixture();
  parent.status = "executing";
  parent.output = "";
  parent.subagentThinkings = [{ content: "private child reasoning", thinkingDone: false }];
  const lines = formatRunSubagentDetailLines(parent, nested, 80, false);
  assert.deepEqual(lines, ["  │ Thinking… · " + shortcuts.tools + " details"]);
});

test("running subagents report their active child command and can expand streamed output", () => {
  const { parent, nested } = runSubagentFixture();
  parent.status = "executing";
  parent.output = "";
  parent.subagentStream = "Partial answer";
  nested.push(tool({ toolName: "exec", status: "executing", params: { command: "git status" } }));
  assert.deepEqual(formatRunSubagentDetailLines(parent, nested, 80, false), ["  │ Ran git status · " + shortcuts.tools + " details"]);
  assert.match(formatRunSubagentDetailLines(parent, nested, 80, true).join("\n"), /Partial answer/);
});

test("subagent details keep their guide and fit long CJK sections at narrow widths", () => {
  const { parent, nested } = runSubagentFixture();
  parent.params = { context: "工作区".repeat(35), task: "确认结果".repeat(20) };
  const lines = formatRunSubagentDetailLines(parent, nested, 30, true);
  assert.ok(lines.every(line => line.startsWith("  │") && stringWidth(line) <= 30));
  const context = lines.findIndex(line => line.endsWith("Context"));
  const task = lines.findIndex(line => line.endsWith("Task"));
  assert.equal(lines.slice(context + 1, task - 1).map(line => line.slice(6)).join(""), "工作区".repeat(35));
});

test("timeline preserves paragraph and heading spacing with adjacent tool activity", async () => {
  const entries: TimelineEntry[] = [
    { kind: "user", content: "\n  \nUser one\n\nUser paragraph two" },
    { kind: "assistant", content: "Assistant one\n\nAssistant paragraph two\n\n## Heading\nBody" },
    tool({ toolName: "exec", params: { command: "git status" } }),
    { kind: "assistant", content: "Assistant result" },
    { kind: "user", content: "Next message" },
  ];
  for (const compact of [false, true]) {
    const { lines } = await paintTimeline(entries, 80, { compact });
    assert.deepEqual(lines, [
      "❯ User one", "", "  User paragraph two", "",
      "● Assistant one", "", "  Assistant paragraph two", "", "  Heading", "  Body", "",
      "● Ran git status ✓", "  │ Done", "",
      "● Assistant result", "", "❯ Next message",
    ]);
  }
});

test("timeline separates tool activity from messages but keeps consecutive tools together", async () => {
  const entries: TimelineEntry[] = [
    { kind: "user", content: "Check the repo" },
    tool({ toolName: "exec", params: { command: "git status" } }),
    tool({ toolName: "read_file", params: { path: "README.md" } }),
    { kind: "assistant", content: "All clean" },
    tool({ toolName: "exec", params: { command: "go test ./..." } }),
    { kind: "user", content: "Thanks" },
  ];
  const { lines } = await paintTimeline(entries, 80);
  const blankBefore = (index: number) => index > 0 && lines[index - 1]!.trim() === "";
  const indexOf = (pattern: RegExp) => lines.findIndex(line => pattern.test(line));

  const firstTool = indexOf(/Ran 1 command · 1 other tool/);
  const answer = indexOf(/All clean/);
  const lastTool = indexOf(/Ran go test/);
  const thanks = indexOf(/Thanks/);
  assert.ok(firstTool >= 0 && answer > firstTool && lastTool > answer && thanks > lastTool);
  assert.ok(blankBefore(firstTool), "blank line before the first tool call");
  assert.equal(lines[firstTool + 1], "  │ " + shortcuts.tools + " details");
  assert.ok(blankBefore(answer), "blank line between tool calls and the AI message");
  assert.ok(blankBefore(lastTool), "blank line between the AI message and the next tool call");
  assert.ok(blankBefore(thanks), "blank line between a tool call and the user message");
});

test("timeline window renders only the latest rows and summarizes the hidden range", async () => {
  const entries: TimelineEntry[] = [
    { kind: "user", content: "First" },
    { kind: "assistant", content: "Second" },
    tool({ toolName: "exec", params: { command: "git status" } }),
    { kind: "assistant", content: "Third" },
    { kind: "user", content: "Fourth" },
  ];
  const { lines } = await paintTimeline(entries, 80, { maxRows: 3 });

  assert.equal(lines[0], "⋯ 2 earlier rows hidden · PgUp show more · start of session");
  const text = lines.join("\n");
  assert.ok(!text.includes("First"));
  assert.ok(!text.includes("Second"));
  assert.deepEqual(lines.slice(1), ["● Ran git status ✓", "  │ Done", "", "● Third", "", "❯ Fourth"]);

  const more = await paintTimeline(entries, 80, { maxRows: 3, hasMoreHistory: true });
  assert.equal(more.lines[0], "⋯ 2 earlier rows hidden · PgUp show more");

  const loading = await paintTimeline(entries, 80, { maxRows: 3, loadingOlder: true });
  assert.equal(loading.lines[0], "⋯ Loading earlier history…");

  const all = await paintTimeline(entries, 80, { maxRows: 99 });
  assert.ok(all.lines[0]!.startsWith("❯ First"));
  assert.ok(!all.lines.some(line => line.includes("hidden")));
});

test("timeline adds a blank line between tool activity and the streaming assistant reply", async () => {
  const entries: TimelineEntry[] = [
    { kind: "user", content: "Check the repo" },
    tool({ toolName: "exec", params: { command: "git status" } }),
  ];
  const { lines } = await paintTimeline(entries, 80, { streaming: true, liveAssistant: "Working on it" });
  const answer = lines.findIndex(line => /Working on it/.test(line));
  assert.ok(answer > 0);
  assert.equal(lines[answer - 1]!.trim(), "");
});

test("timeline keeps blank lines inside fenced code in both Markdown modes", async () => {
  const entries: TimelineEntry[] = [{ kind: "assistant", content: "Intro\n\n```txt\nline one\n\nline three\n```\n\nEnd" }];
  for (const compact of [true, false]) {
    const { lines } = await paintTimeline(entries, 80, { compact });
    const first = lines.findIndex(line => line.includes("line one"));
    assert.ok(first >= 0);
    assert.equal(lines[first + 1]!.trim(), "│");
    assert.match(lines[first + 2]!, /line three/);
  }
});

test("user messages render shared file references with a filename and full path", async (t) => {
  const previousColorLevel = chalk.level;
  chalk.level = 3;
  t.after(() => { chalk.level = previousColorLevel; });
  const content = 'Review @README.md and @"文档/用例 甲.txt"\n\nKeep name@example.com unchanged';
  const entries: TimelineEntry[] = [{ kind: "user", content }];
  const { lines, cell } = await paintTimeline(entries);
  assert.deepEqual(lines, [
    "❯ Review README.md and 用例 甲.txt (文档/用例 甲.txt)", "", "  Keep name@example.com unchanged",
  ]);
  assert.notEqual(cell(9, 0)?.styleId, cell(2, 0)?.styleId, "the filename uses the accent style");
  assert.notEqual(cell(9, 0)?.styleId, cell(0, 0)?.styleId, "the filename is underlined");
  assert.notEqual(cell(36, 0)?.styleId, cell(9, 0)?.styleId, "the path uses a different style");
  assert.equal(entries[0]?.content, content);

  const narrow = await paintTimeline([{ kind: "user", content: '@"文档/用例.txt"\n\n尾行' }], 12);
  assert.equal(narrow.lines[0], "❯ 用例.txt");
  assert.deepEqual(narrow.lines.slice(-2), ["", "  尾行"]);
  assert.ok(narrow.lines.every(line => stringWidth(line) <= 12));
});

test("pending tools keep their approval badge at the same column when the dot blinks", async () => {
  const entry = tool({ toolName: "terminal", params: { command: "git status" }, status: "pending" });
  const on = await paintTimeline([entry]);
  const off = await paintTimeline([entry], 80, { blinkOn: false });
  assert.deepEqual(on.lines, ["● Ran git status ? approval"]);
  assert.deepEqual(off.lines, ["  Ran git status ? approval"]);
  assert.equal(on.lines[0]!.indexOf("?"), off.lines[0]!.indexOf("?"));
});

test("all shared CLI symbols occupy a single terminal cell", () => {
  for (const symbol of Object.values(CLI_SYMBOLS)) assert.equal(stringWidth(symbol), 1, symbol);
});

test("PLAN_GOLD matches the frontend plan card gold", () => {
  assert.equal(PLAN_GOLD, "#f59e0b");
});

test("waiting phase is limited to receiving no text or active work", async () => {
  assert.equal(shouldShowWaitingPrompt(false, false), true);
  assert.equal(shouldShowWaitingPrompt(true, false), false);
  assert.equal(shouldShowWaitingPrompt(false, true), false);
  assert.equal(shouldShowWaitingPrompt(false, false, "partial"), false);
  assert.equal(shouldShowWaitingPrompt(false, false, "", true), false);

  const waiting = await paintTimeline([], 60, { streaming: true, turnWaitingPhraseIndex: 5, turnTokenEstimate: 42 });
  assert.equal(waiting.lines[0], "· Gathering the threads… (0s · ↑ 42 tokens)");
  const narrow = await paintTimeline([], 10, { streaming: true, turnWaitingPhraseIndex: 5 });
  assert.deepEqual(narrow.lines, ["· Gatheri…"]);
  const partial = await paintTimeline([], 60, { streaming: true, liveAssistant: "partial answer" });
  assert.deepEqual(partial.lines, ["● partial answer"]);
  const planning = await paintTimeline([], 60, { streaming: true, planGenerating: true });
  assert.match(planning.lines[0]!, /^◇ Planning…/);
  const approval = await paintTimeline([tool({ toolName: "exec", status: "pending" })], 60, { streaming: true });
  assert.match(approval.lines.at(-1)!, /^▲ Tool approval required/);
});

test("model retry status shows the attempt and countdown within the live turn", async () => {
  const retry = { attempt: 2, maxAttempts: 5, delayMs: 4000, reason: "HTTP 503 Service Unavailable" };
  const waiting = await paintTimeline([], 80, {
    streaming: true,
    liveAssistant: "earlier output",
    modelRetry: { ...retry, nextRetryAt: new Date(Date.now() + 4000).toISOString() },
  });
  assert.match(waiting.lines.at(-1)!, /Retrying model \(2\/5\) in [1-4]s… HTTP 503/);
  const running = await paintTimeline([tool({ toolName: "run_subagent", status: "executing" })], 80, {
    streaming: true,
    modelRetry: { ...retry, parentToolCallId: "parent", subagentRunId: "run", resetStream: true, discardThinking: true },
  });
  assert.match(running.lines.at(-1)!, /Retrying model \(2\/5\)…/);
});

test("streaming spinner cycles through the phase-specific frames", () => {
  const frames: Record<SpinnerVariant, string[]> = {
    waiting: ["·", "✧", "✦", "✶", "✷", "✸", "✷", "✶", "✦", "✧"],
    thinking: ["·", "✧", "✦", "✶", "✷", "✸", "✷", "✶", "✦", "✧"],
    tool: ["⣾⣽", "⣻⢿", "⡿⣟", "⣯⣷"],
    planning: ["◇", "◈", "◆", "◈"],
    approval: ["▲"],
  };
  for (const variant of Object.keys(frames) as SpinnerVariant[]) {
    const expected = frames[variant];
    assert.deepEqual(expected.map((_, phase) => getSpinnerFrame(variant, phase)), expected);
    assert.equal(getSpinnerFrame(variant, expected.length), expected[0]);
    assert.ok(expected.every(frame => stringWidth(frame) === (variant === "tool" ? 2 : 1)));
  }
});

test("streaming status uses one local timer and approval only updates elapsed time", async (t) => {
  const intervals = t.mock.method(globalThis, "setInterval");
  const cleared = t.mock.method(globalThis, "clearInterval");
  const approval = [tool({ status: "pending" })];
  const turnStartedAt = Date.now();

  await paintTimeline([], 60, { streaming: true, turnStartedAt });
  await paintTimeline(approval, 60, { streaming: true, turnStartedAt });
  await paintTimeline(approval, 60, { streaming: true });

  assert.deepEqual(intervals.mock.calls.map(call => call.arguments[1]), [90, 1000]);
  assert.deepEqual(cleared.mock.calls.map(call => call.arguments[0]), intervals.mock.calls.map(call => call.result));
});

test("Timeline uses a color wave in each active phase and a uniform warning for approval", async (t) => {
  const previousColorLevel = chalk.level;
  const colorEnv = { NO_COLOR: process.env.NO_COLOR, FORCE_COLOR: process.env.FORCE_COLOR };
  chalk.level = 3;
  for (const key of Object.keys(colorEnv)) delete process.env[key];
  t.after(() => {
    chalk.level = previousColorLevel;
    for (const [key, value] of Object.entries(colorEnv)) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
  });

  const phases = [
    { entries: [], prefix: "· ", label: WAITING_PHRASES[0] },
    { entries: [{ kind: "thinking", content: "", thinkingDone: false }], prefix: "· ", label: "Thinking…" },
    { entries: [], prefix: "◇ ", label: "Planning…", planGenerating: true },
    { entries: [tool({ status: "executing" })], prefix: "⣾⣽ ", label: "Running tools…" },
    { entries: [tool({ status: "reviewing" })], prefix: "⣾⣽ ", label: "Reviewing tool…" },
    { entries: [tool({ status: "pending" })], prefix: "▲ ", label: "Tool approval required" },
  ] satisfies { entries: TimelineEntry[]; prefix: string; label: string; planGenerating?: boolean }[];

  for (const { entries, prefix, label, planGenerating } of phases) {
    const { lines, cell } = await paintTimeline(entries, 60, { streaming: true, planGenerating });
    const y = lines.length - 1;
    assert.equal(lines[y], `${prefix}${label} (0s · ↑ 0 tokens)`);
    const labelStart = stringWidth(prefix);
    const labelEnd = labelStart + stringWidth(label);
    const first = cell(labelStart, y)?.styleId;
    const last = cell(labelEnd - 1, y)?.styleId;
    if (prefix === "▲ ") assert.equal(first, last, label);
    else assert.notEqual(first, last, label);
    assert.notEqual(first, cell(labelEnd + 1, y)?.styleId, `${label} stats color`);
  }

  process.env.NO_COLOR = "";
  const { cell } = await paintTimeline([], 60, { streaming: true });
  assert.equal(cell(0, 0)?.styleId, 0);
  assert.equal(cell(2, 0)?.styleId, 0);
  assert.equal(cell(20, 0)?.styleId, 0);
});

test("WAITING_STATS_COLOR matches the chat footer hint color", () => {
  assert.equal(WAITING_STATS_COLOR, "#7c8ba1");
});

test("formatPlanFrameLines renders only top and bottom borders", () => {
  const lines = formatPlanFrameLines("# Plan\n\nDo the thing.", 40);
  const plain = lines.map((line) => stripAnsi(line));

  assert.ok(lines.length >= 4);
  assert.match(plain[0]!, /^─+ Plan ─+$/);
  assert.match(plain[plain.length - 1]!, /^─+$/);
  assert.equal(stringWidth(plain[0]!), 40);
  assert.equal(stringWidth(plain[plain.length - 1]!), 40);
  assert.ok(plain.slice(1, -1).every((line) => line.startsWith("  ")));
  assert.ok(plain.slice(1, -1).every((line) => !line.startsWith("│") && !line.endsWith("│")));
  assert.equal(new Set([stringWidth(plain[0]!), stringWidth(plain[plain.length - 1]!)]).size, 1);
});

test("formatPlanFrameLines keeps horizontal borders aligned for CJK content", () => {
  const lines = formatPlanFrameLines("# 更新计划\n\n检查当前版本并备份配置。", 36);
  const plain = lines.map((line) => stripAnsi(line));

  assert.equal(stringWidth(plain[0]!), stringWidth(plain[plain.length - 1]!));
  assert.ok(plain.some((line) => line.includes("更新计划")));
  assert.ok(plain.slice(1, -1).every((line) => !line.includes("│")));
});

test("formatPlanFrameLines keeps plan body spacious even when chat is compact", () => {
  const lines = formatPlanFrameLines("# Plan\n\nParagraph one.\n\n- item one\n- item two", 60);
  const plain = lines.map((line) => stripAnsi(line));
  const body = plain.slice(1, -1);

  assert.ok(body.includes("  "));
  assert.ok(body.some((line) => line.trim() === "Plan"));
  assert.ok(body.some((line) => line.trim() === "Paragraph one."));
  assert.ok(body.some((line) => line.trim() === "- item one"));
  assert.ok(body.filter((line) => line.trim() === "").length >= 2);
});

test("completed replies, steering, and persisted tasks render with their metadata", async () => {
  const entries: TimelineEntry[] = [
    { kind: "user", content: "Start", createdAt: "2026-12-06T10:10:00Z" },
    { kind: "steering", content: "New direction" },
    { kind: "assistant", content: "Partial result", durationMs: 3250, isInterrupted: true },
    { kind: "system", content: "Notice\ncontinuation" },
    tool({ toolName: "todo.update", output: "hidden todo tool" }),
  ];
  const { lines } = await paintTimeline(entries, 100, {
    runtimeTodos: [{ id: "one", content: "First task", status: "completed" }, { id: "two", content: "Follow up", status: "in_progress" }],
    runtimeTodosNote: "Carry over to the next turn",
  });
  const text = lines.join("\n");
  assert.match(text, /❯ Start\s+\d\d:\d\d/);
  assert.match(text, /Guidance New direction/);
  assert.match(text, /3\.3s · \[interrupted\]/);
  assert.match(text, /● Notice\n  continuation/);
  assert.match(text, /Tasks 1\/2  ███░░░\n  Carry over to the next turn\n  ✓ First task\n  ● Follow up/);
  assert.doesNotMatch(text, /hidden todo tool/);
});

test("expanded tool lines wrap instead of hiding trailing details", async () => {
  const output = "Starting some work with enough words to wrap a few times. Final marker";
  const { lines } = await paintTimeline([tool({ toolName: "exec", output })], 30, { toolOutputExpanded: true });
  assert.ok(lines.every(line => stringWidth(line) <= 30));
  assert.match(lines.join("\n"), /Final marker/);
});

test("collapsed file rows advertise diff and older expanded diffs stay bounded", async () => {
  const edit = tool({
    toolName: "file_write",
    metadata: { filePath: "older.txt", operation: "Create", diffLines: Array.from({ length: 30 }, (_, i) => ({ kind: "added", text: "source row " + i, newLine: i + 1 })) },
  });
  const collapsed = await paintTimeline([edit]);
  assert.ok(collapsed.lines[0]?.includes("+30/-0 · " + shortcuts.tools + " diff"));
  const older = await paintTimeline([{ kind: "user", content: "old" }, edit, { kind: "user", content: "new" }], 70, { toolOutputExpanded: true });
  assert.equal(older.lines.filter(line => line.includes("source row")).length, 8);
  assert.match(older.lines.join("\n"), /more diff lines/);
});
