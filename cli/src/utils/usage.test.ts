import assert from "node:assert/strict";
import test from "node:test";
import { formatCacheHitRate } from "../../../shared/chat-protocol/usage.js";
import {
  formatCompactNumber,
  formatUsageRowLabel,
  resolveUsageTimeRange,
  summarizeUsageRows,
} from "./usage.js";

test("cache hit rate uses the full input count and handles requests with no input", () => {
  assert.equal(formatCacheHitRate(799200, 993200, "en-US"), "80.5%");
  assert.equal(formatCacheHitRate(0, 100, "en-US"), "0%");
  assert.equal(formatCacheHitRate(0, 0, "en-US"), "—");
});

test("resolveUsageTimeRange returns empty object for all and ISO since for windows", () => {
  const now = new Date("2026-11-27T12:00:00.000Z");
  assert.deepEqual(resolveUsageTimeRange("all", now), {});
  const today = resolveUsageTimeRange("today", now);
  const week = resolveUsageTimeRange("7d", now);
  const month = resolveUsageTimeRange("30d", now);
  assert.ok(today.since && week.since && month.since);
  assert.ok(Date.parse(month.since) < Date.parse(week.since));
  assert.ok(Date.parse(week.since) < Date.parse(today.since));
});

test("formatCompactNumber formats small, thousand, and million values", () => {
  assert.equal(formatCompactNumber(0), "0");
  assert.equal(formatCompactNumber(842), "842");
  assert.equal(formatCompactNumber(12_460), "12.5k");
  assert.equal(formatCompactNumber(2_340_000), "2.34m");
});

test("summarizeUsageRows aggregates totals and formatUsageRowLabel handles deleted sessions", () => {
  const rows = [
    {
      groupKey: "s1",
      rootSessionId: "s1",
      sessionName: "Fix Bug",
      sessionExists: true,
      requestCount: 3,
      inputTokens: 1000,
      totalInputTokens: 1000,
      outputTokens: 400,
      cacheCreationInputTokens: 0,
      cacheReadInputTokens: 200,
      totalTokens: 1400,
    },
    {
      groupKey: "s2",
      rootSessionId: "s2",
      sessionName: "Old Chat",
      sessionExists: false,
      requestCount: 2,
      inputTokens: 500,
      totalInputTokens: 550,
      outputTokens: 100,
      cacheCreationInputTokens: 0,
      cacheReadInputTokens: 50,
      totalTokens: 650,
    },
  ];

  assert.deepEqual(summarizeUsageRows(rows), {
    requests: 5,
    input: 1550,
    output: 500,
    cacheRead: 250,
    totalInput: 1550,
  });
  assert.equal(formatUsageRowLabel("session", rows[0]), "Fix Bug");
  assert.equal(formatUsageRowLabel("session", rows[1]), "Old Chat (deleted)");
});
