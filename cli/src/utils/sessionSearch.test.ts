import assert from "node:assert/strict";
import test from "node:test";
import { formatSessionSearchResults } from "./sessionSearch.js";

test("formatSessionSearchResults renders usage, empty state, and truncated match list", () => {
  assert.match(formatSessionSearchResults("", { matches: [], total: 0 }), /Usage: \/search/);
  assert.equal(formatSessionSearchResults("needle", { matches: [], total: 0 }), 'No matches for "needle" in this session.');

  const output = formatSessionSearchResults("token", {
    total: 3,
    matches: [
      { messageId: "m1", seq: 1, role: "user", snippet: "check token budget\nnow", createdAt: "2026-12-25T00:00:00Z", matchCount: 1 },
      { messageId: "m2", seq: 2, role: "assistant", snippet: "token budget and token calibration", createdAt: "2026-12-25T00:01:00Z", matchCount: 2 },
    ],
  }, 1);
  assert.match(output, /3 occurrences across 2 messages/);
  assert.match(output, /\[1\/2\] You: check token budget now/);
  assert.match(output, /and 1 more matching message/);
});
