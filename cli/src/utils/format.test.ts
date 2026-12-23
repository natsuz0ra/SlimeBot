import { getCliShortcuts } from "./shortcuts.js";
import assert from "node:assert/strict";
import test from "node:test";
import { resolve } from "node:path";
import {
  buildLightweightToolDisplay,
  wrapText,
  formatCollapsedLines,
  formatToolTextValue,
  formatToolParamEntries,
  extractToolReason,
  filterToolParamsForDetail,
  formatToolCallSummary,
  formatToolInvocation,
  parseExecOutputPayload,
  summarizeExecOutput,
  formatToolExecutionCompactOutput,
  formatWebExtractCompactOutput,
  parseWebExtractOutput,
  estimateTokens,
  formatCompactTokenCount,
  formatTurnDuration,
  formatWaitingStatsSuffix,
  formatAskQuestionsQuestionsOnly,
} from "./format";
import {
  buildFileToolDisplay,
  buildLineDiff,
  formatFileReadSummary,
  parseFileReadOutput,
} from "./fileToolDisplay";

test("session search groups as lightweight history activity", () => {
  const entry = { kind: "tool" as const, content: "", toolName: "session_search", command: "search", params: { query: "工作区" } };
  assert.equal(formatToolInvocation(entry.toolName, entry.command), "session_search.search()");
  assert.equal(buildLightweightToolDisplay(entry)?.kind, "search");
  assert.equal(buildLightweightToolDisplay(entry)?.target, "工作区");
  assert.equal(buildLightweightToolDisplay({ ...entry, params: { session_id: "past-chat" } })?.target, "past-chat");
  assert.equal(buildLightweightToolDisplay({ ...entry, params: {} })?.target, "recent chats");
});

test("wrapText wraps plain text with target width", () => {
  const wrapped = wrapText("1234567890", 4);
  assert.equal(wrapped, "1234\n5678\n90");
});

test("formatCollapsedLines returns all lines for short text", () => {
  const result = formatCollapsedLines("line1\nline2\nline3", 5, false);
  assert.deepEqual(result.lines, ["line1", "line2", "line3"]);
  assert.equal(result.totalLines, 3);
});

test("formatCollapsedLines collapses long text when not expanded", () => {
  const lines = Array.from({ length: 10 }, (_, i) => `line${i + 1}`);
  const text = lines.join("\n");
  const result = formatCollapsedLines(text, 5, false);
  assert.equal(result.totalLines, 10);
  assert.equal(result.lines.length, 6);
  assert.ok(result.lines[5]!.includes("+5 more lines"));
  assert.ok(result.lines[5]!.includes(getCliShortcuts().tools + " to expand"));
});

test("formatCollapsedLines shows all lines with hint when expanded", () => {
  const lines = Array.from({ length: 10 }, (_, i) => `line${i + 1}`);
  const text = lines.join("\n");
  const result = formatCollapsedLines(text, 5, true);
  assert.equal(result.totalLines, 10);
  assert.equal(result.lines.length, 11);
  assert.ok(result.lines[10]!.includes(getCliShortcuts().tools + " to collapse"));
});

test("formatCollapsedLines handles empty text", () => {
  const result = formatCollapsedLines("", 5, false);
  assert.deepEqual(result.lines, ["(No output)"]);
  assert.equal(result.totalLines, 1);
});

test("formatToolTextValue pretty prints JSON object", () => {
  const result = formatToolTextValue('{"a":1,"b":{"c":2}}');
  assert.ok(result.includes("\n"));
  assert.ok(result.includes('"a": 1'));
});

test("formatToolTextValue decodes escaped newlines", () => {
  const result = formatToolTextValue("line1\\nline2");
  assert.equal(result, "line1\nline2");
});

test("formatToolTextValue trims leading and trailing blank lines", () => {
  const result = formatToolTextValue("\n\nline1\\n\\nline2\n\n");
  assert.equal(result, "line1\nline2");
});

test("formatToolParamEntries formats multiline JSON values", () => {
  const entries = formatToolParamEntries({
    a: "plain",
    b: '{"x":1,"y":2}',
  });
  assert.ok(entries[0]!.startsWith("a:"));
  assert.ok(entries.some((line) => line.includes("b:")));
  assert.ok(entries.some((line) => line.includes('"x": 1')));
});

test("formatToolCallSummary uses core tool parameters", () => {
  assert.equal(
    formatToolCallSummary("exec", "run", { command: "go test ./...", description: "Run Go tests" }),
    "Run Go tests",
  );
  assert.equal(
    formatToolCallSummary("web_search", "search", { query: "SlimeBot latest" }),
    "query: SlimeBot latest",
  );
  assert.equal(
    formatToolCallSummary("grep", "search", { pattern: "BuildToolDefs", path: "internal/tools", glob: "*.go" }),
    "BuildToolDefs in internal/tools (*.go)",
  );
  assert.equal(
    formatToolCallSummary("glob", "find", { pattern: "**/*.go", path: "internal/tools" }),
    "**/*.go in internal/tools",
  );
  assert.equal(
    formatToolCallSummary("http_request", "request", { method: "post", url: "https://example.test/api" }),
    "POST https://example.test/api",
  );
  assert.equal(
    formatToolCallSummary("run_subagent", "delegate", {
      title: "Inspect UI cards",
      task: "Inspect UI cards and report exact files",
    }),
    "Inspect UI cards",
  );
  assert.equal(
    formatToolCallSummary("run_subagent", "delegate", { task: "Inspect UI cards and report exact files" }),
    "task: Inspect UI cards and report exact files",
  );
  assert.equal(
    formatToolCallSummary("file_read", "read", { file_path: "frontend/src/App.vue" }),
    "Read App.vue",
  );
  assert.equal(
    formatToolCallSummary("file_edit", "edit", { file_path: "cli/src/utils/format.ts", old_string: "a", new_string: "b" }),
    "Update format.ts",
  );
  assert.equal(
    formatToolCallSummary("file_write", "write", { file_path: "cli/src/utils/fileToolDisplay.ts", content: "x" }),
    "Write fileToolDisplay.ts",
  );
  assert.equal(
    formatToolCallSummary("file_read", "read", { requests: [{ file_path: "a.ts" }, { file_path: "b.ts" }] }),
    "Read 2 files",
  );
  assert.equal(
    formatToolCallSummary("file_write", "write", { writes: [{ file_path: "a.ts", content: "a" }] }),
    "Write 1 file",
  );
  assert.equal(
    formatToolCallSummary("file_edit", "edit", {
      edits: [
        { file_path: "a.ts", operations: [{ old_string: "", new_string: "x" }] },
        { file_path: "b.ts", operations: [{ old_string: "a", new_string: "b" }] },
      ],
    }),
    "Update 1 file / Create 1 file",
  );
  assert.equal(
    formatToolCallSummary("ask_questions", "ask", { questions: "[{\"question\":\"Pick one\"}]" }),
    "",
  );
});

test("formatToolInvocation includes command for MCP-style custom tools", () => {
  assert.equal(formatToolInvocation("github", "search_repositories"), "github | search_repositories()");
  assert.equal(formatToolInvocation("exec", "run"), "exec.run()");
});

test("tool summaries prefer the supplied explanation and keep raw parameters in details", () => {
  assert.equal(extractToolReason({ description: "  ", reason: "  Run tests " }), "Run tests");
  assert.equal(extractToolReason({ description: "Verify", reason: "Other" }), "Verify");
  const params = { command: "npm test", reason: "Verify the change" };
  assert.equal(formatToolCallSummary("exec", "run", params), "Verify the change");
  assert.deepEqual(filterToolParamsForDetail("exec", "run", params), { command: "npm test" });
});

test("formatToolCallSummary falls back to compact exec command text", () => {
  assert.equal(formatToolCallSummary("exec", "run", { command: "go test ./..." }), "go test ./...");
});

test("filterToolParamsForDetail removes params already shown in summary", () => {
  assert.deepEqual(
    filterToolParamsForDetail("exec", "run", { command: "go test ./...", description: "Run Go tests" }),
    { command: "go test ./..." },
  );
  assert.deepEqual(
    filterToolParamsForDetail("web_search", "search", { query: "SlimeBot latest" }),
    {},
  );
  assert.deepEqual(
    filterToolParamsForDetail("grep", "search", { pattern: "BuildToolDefs", path: "internal/tools", glob: "*.go", head_limit: 20 }),
    { head_limit: 20 },
  );
  assert.deepEqual(
    filterToolParamsForDetail("glob", "find", { pattern: "**/*.go", path: "internal/tools", limit: 20 }),
    { limit: 20 },
  );
  assert.deepEqual(
    filterToolParamsForDetail("run_subagent", "delegate", {
      title: "Inspect UI cards",
      task: "Inspect UI cards and report exact files",
      context: "repo state",
      priority: "high",
    }),
    { context: "repo state", priority: "high" },
  );
  assert.deepEqual(
    filterToolParamsForDetail("file_edit", "edit", {
      file_path: "cli/src/utils/format.ts",
      old_string: "old",
      new_string: "new",
      replace_all: "false",
    }),
    { old_string: "old", new_string: "new", replace_all: "false" },
  );
  assert.deepEqual(
    filterToolParamsForDetail("ask_questions", "ask", { questions: "[{\"question\":\"Pick one\"}]" }),
    { questions: "[{\"question\":\"Pick one\"}]" },
  );
});

test("formatAskQuestionsQuestionsOnly shows only question lines", () => {
  const lines = formatAskQuestionsQuestionsOnly(JSON.stringify([
    {
      id: "q1",
      question: "你打算主要面向哪个平台？",
      options: ["移动端", "Web 端"],
    },
    {
      id: "q2",
      question: "你的 AI App 主要做什么类型的任务？",
      options: ["聊天/对话机器人", "图像生成/处理"],
    },
  ]));

  assert.deepEqual(lines, [
    "├─ 你打算主要面向哪个平台？",
    "└─ 你的 AI App 主要做什么类型的任务？",
  ]);
});

test("parseFileReadOutput extracts read summary without keeping file content", () => {
  const parsed = parseFileReadOutput([
    "File: /repo/cli/src/utils/timelineFormat.ts",
    "Total lines: 462",
    "Showing lines 120-159:",
    "   120\tconst x = 1",
    "... [truncated; use offset/limit to read another range] ...",
  ].join("\n"));

  assert.deepEqual(parsed, {
    filePath: "/repo/cli/src/utils/timelineFormat.ts",
    totalLines: 462,
    startLine: 120,
    endLine: 159,
    truncated: true,
  });
  assert.equal(formatFileReadSummary(parsed!), "Read 40 of 462 lines, showing 120-159");
});

test("parseFileReadOutput supports range-based output format", () => {
  const parsed = parseFileReadOutput([
    "File: /repo/cli/src/utils/timelineFormat.ts",
    "Total lines: 462",
    "Range 1 lines 120-159:",
    "   120\tconst x = 1",
  ].join("\n"));

  assert.deepEqual(parsed, {
    filePath: "/repo/cli/src/utils/timelineFormat.ts",
    totalLines: 462,
    startLine: 120,
    endLine: 159,
    truncated: false,
  });
});

test("buildLineDiff emits concrete removed and added lines", () => {
  assert.deepEqual(buildLineDiff("a\nb\nc\n", "a\nx\nc\n"), [
    { kind: "context", oldLine: 1, newLine: 1, text: "a" },
    { kind: "removed", oldLine: 2, text: "b" },
    { kind: "added", newLine: 2, text: "x" },
    { kind: "context", oldLine: 3, newLine: 3, text: "c" },
  ]);
});

test("buildFileToolDisplay formats file_write as concrete added lines", () => {
  const filePath = "frontend/src/utils/fileToolDisplay.ts";
  const display = buildFileToolDisplay({
    toolName: "file_write",
    params: {
      file_path: filePath,
      content: "export const ok = true\n",
    },
  });

  assert.equal(display?.summary, `Wrote 1 line to ${resolve(filePath)}`);
  assert.equal(display?.fileName, "fileToolDisplay.ts");
  assert.deepEqual(display?.diffLines, [
    { kind: "added", newLine: 1, text: "export const ok = true" },
  ]);
});

test("buildFileToolDisplay prefers backend metadata diff and absolute summary", () => {
  const display = buildFileToolDisplay({
    toolName: "file_edit",
    params: {
      file_path: "cli/src/utils/fileToolDisplay.ts",
      old_string: "old",
      new_string: "new",
    },
    metadata: {
      filePath: "cli/src/utils/fileToolDisplay.ts",
      operation: "Update",
      summary: "Updated fileToolDisplay.ts",
      diffLines: [
        { kind: "context", oldLine: 9, newLine: 9, text: "before" },
        { kind: "removed", oldLine: 10, text: "old" },
        { kind: "added", newLine: 10, text: "new" },
        { kind: "context", oldLine: 11, newLine: 11, text: "after" },
      ],
    },
  });

  assert.equal(display?.fileName, "fileToolDisplay.ts");
  assert.equal(display?.filePath, "cli/src/utils/fileToolDisplay.ts");
  assert.equal(display?.summary, `Updated ${resolve("cli/src/utils/fileToolDisplay.ts")}`);
  assert.deepEqual(display?.diffLines, [
    { kind: "context", oldLine: 9, newLine: 9, text: "before" },
    { kind: "removed", oldLine: 10, text: "old" },
    { kind: "added", newLine: 10, text: "new" },
    { kind: "context", oldLine: 11, newLine: 11, text: "after" },
  ]);
});

test("buildFileToolDisplay uses first item when metadata is array", () => {
  const display = buildFileToolDisplay({
    toolName: "file_edit",
    params: {},
    metadata: [{
      filePath: "a.ts",
      operation: "Update",
      summary: "Updated a.ts",
      diffLines: [{ kind: "added", newLine: 1, text: "x" }],
    }, {
      filePath: "b.ts",
      operation: "Create",
      summary: "Created b.ts",
      diffLines: [{ kind: "added", newLine: 1, text: "y" }],
    }],
  });
  assert.equal(display?.filePath, "a.ts");
  assert.equal(display?.summary, `${"Updated"} ${resolve("a.ts")}`);
});

test("parseExecOutputPayload parses valid exec output payload", () => {
  const payload = parseExecOutputPayload(JSON.stringify({
    stdout: "ok",
    stderr: "",
    exit_code: 0,
    timed_out: false,
    truncated: false,
    shell: "powershell",
    working_directory: "C:/repo",
    duration_ms: 12,
  }));
  assert.ok(payload);
  assert.equal(payload?.exit_code, 0);
});

test("parseExecOutputPayload returns null on invalid payload", () => {
  const payload = parseExecOutputPayload('{"stdout":"ok"}');
  assert.equal(payload, null);
});

test("summarizeExecOutput returns compact success summary", () => {
  const summary = summarizeExecOutput(JSON.stringify({
    stdout: "line1\nline2",
    stderr: "",
    exit_code: 0,
    timed_out: false,
    truncated: false,
    shell: "bash",
    working_directory: "/repo",
    duration_ms: 31,
  }));
  assert.ok(summary);
  assert.equal(summary?.isFailure, false);
  assert.match(summary?.summary || "", /stdout_lines: 2/);
  assert.match(summary?.summary || "", /stderr_lines: 0/);
});

test("summarizeExecOutput returns failure preview from stderr first", () => {
  const summary = summarizeExecOutput(JSON.stringify({
    stdout: "ok",
    stderr: "error line 1\nerror line 2\nerror line 3",
    exit_code: 1,
    timed_out: false,
    truncated: false,
    shell: "bash",
    working_directory: "/repo",
    duration_ms: 40,
  }));
  assert.ok(summary);
  assert.equal(summary?.isFailure, true);
  assert.equal(summary?.preview.length, 2);
  assert.match(summary?.preview[0] || "", /error line 1/);
});

test("formatToolExecutionCompactOutput prints compact exec summary with expand hint", () => {
  const text = formatToolExecutionCompactOutput("exec", "run", JSON.stringify({
    stdout: "done",
    stderr: "",
    exit_code: 0,
    timed_out: false,
    truncated: false,
    shell: "bash",
    working_directory: "/repo",
    duration_ms: 18,
  }));
  assert.match(text, /duration_ms: 18/);
  assert.ok(text.includes("(" + getCliShortcuts().tools + " to expand)"));
});

test("formatToolExecutionCompactOutput keeps expand hint for non-JSON exec failure text", () => {
  const text = formatToolExecutionCompactOutput("exec", "run", "permission denied");
  assert.match(text, /permission denied/);
  assert.ok(text.includes("(" + getCliShortcuts().tools + " to expand)"));
});

test("parseWebExtractOutput extracts url title and content", () => {
  const parsed = parseWebExtractOutput([
    "URL: https://example.test/article",
    "Title: Example Article",
    "Content:",
    "First paragraph.",
    "Second paragraph.",
  ].join("\n"));

  assert.deepEqual(parsed, {
    url: "https://example.test/article",
    title: "Example Article",
    content: "First paragraph.\nSecond paragraph.",
  });
});

test("formatWebExtractCompactOutput collapses content with expand hint", () => {
  const content = Array.from({ length: 80 }, (_, index) => `word${index + 1}`).join(" ");
  const text = formatWebExtractCompactOutput([
    "URL: https://example.test/article",
    "Title: Example Article",
    "Content:",
    content,
  ].join("\n"));

  assert.match(text, /URL: https:\/\/example\.test\/article/);
  assert.match(text, /Title: Example Article/);
  assert.match(text, /Content: word1 word2/);
  assert.match(text, /\.\.\.\[truncated\]/);
  assert.ok(text.includes("(" + getCliShortcuts().tools + " to expand)"));
});

test("formatWebExtractCompactOutput omits missing title", () => {
  const text = formatWebExtractCompactOutput([
    "URL: https://example.test/plain",
    "Content:",
    "Plain content",
  ].join("\n"));

  assert.match(text, /URL: https:\/\/example\.test\/plain/);
  assert.doesNotMatch(text, /Title:/);
  assert.match(text, /Content: Plain content/);
});

test("formatWebExtractCompactOutput safely falls back for unknown output", () => {
  const text = formatWebExtractCompactOutput("unexpected output");

  assert.match(text, /unexpected output/);
  assert.ok(text.includes("(" + getCliShortcuts().tools + " to expand)"));
});

test("formatTurnDuration formats seconds, minutes, and hours", () => {
  assert.equal(formatTurnDuration(5_200), "5s");
  assert.equal(formatTurnDuration(13 * 60_000 + 27_000), "13m 27s");
  assert.equal(formatTurnDuration(64 * 60_000 + 12_000), "1h 04m");
});

test("formatCompactTokenCount formats plain, thousand, and million counts", () => {
  assert.equal(formatCompactTokenCount(987), "987 tokens");
  assert.equal(formatCompactTokenCount(23_700), "23.7k tokens");
  assert.equal(formatCompactTokenCount(1_240_000), "1.2m tokens");
});

test("estimateTokens is deterministic and nonzero for normal text", () => {
  const text = "Update the store with streamed thinking and tool output.";

  assert.equal(estimateTokens(text), estimateTokens(text));
  assert.ok(estimateTokens(text) > 0);
});

test("formatWaitingStatsSuffix omits thought duration when unavailable", () => {
  assert.equal(
    formatWaitingStatsSuffix({
      elapsedMs: 13 * 60_000 + 27_000,
      tokenEstimate: 23_700,
    }),
    "(13m 27s · ↑ 23.7k tokens)",
  );
});

test("formatWaitingStatsSuffix includes thought duration when present", () => {
  assert.equal(
    formatWaitingStatsSuffix({
      elapsedMs: 13 * 60_000 + 27_000,
      tokenEstimate: 23_700,
      thoughtDurationMs: 5_000,
    }),
    "(13m 27s · ↑ 23.7k tokens · thought for 5s)",
  );
});

test("formatWaitingStatsSuffix shows active thinking before duration is available", () => {
  assert.equal(
    formatWaitingStatsSuffix({
      elapsedMs: 13 * 60_000 + 27_000,
      tokenEstimate: 23_700,
      thinkingActive: true,
    }),
    "(13m 27s · ↑ 23.7k tokens · thinking)",
  );
});

test("formatWaitingStatsSuffix prefers active thinking over thought duration", () => {
  assert.equal(
    formatWaitingStatsSuffix({
      elapsedMs: 13 * 60_000 + 27_000,
      tokenEstimate: 23_700,
      thoughtDurationMs: 5_000,
      thinkingActive: true,
    }),
    "(13m 27s · ↑ 23.7k tokens · thinking)",
  );
});

test("formatWaitingStatsSuffix omits lower priority metrics to fit", () => {
  const stats = { elapsedMs: 12_400, tokenEstimate: 420, metrics: { ttftMs: 800, tokensPerSecond: 64.2 } };
  assert.equal(formatWaitingStatsSuffix(stats), "(12.4s · TTFT 0.8s · 64.2 t/s · ↑ 420 tokens)");
  assert.equal(formatWaitingStatsSuffix({ ...stats, maxWidth: 19 }), "(12.4s · TTFT 0.8s)");
  assert.equal(formatWaitingStatsSuffix({ ...stats, maxWidth: 4 }), "");
});
