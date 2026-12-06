import assert from "node:assert/strict";
import test from "node:test";
import { getWaitingPhrase, pickWaitingPhraseIndex, WAITING_PHRASES } from "./waitingPhrases.js";

test("waiting phrases match the 12 turn messages", () => {
  assert.deepEqual(WAITING_PHRASES, [
    "Bubbling up ideas…", "Wiggling into gear…", "Brewing a reply…", "Shaping a response…",
    "Connecting the dots…", "Gathering the threads…", "Crystallizing thoughts…", "Sketching an answer…",
    "Sorting through clues…", "Tuning the signal…", "Piecing it together…", "Charting the next move…",
  ]);
});

test("waiting phrase selection reaches every index except the previous one", () => {
  const indices = WAITING_PHRASES.map((_, index) => index);
  for (const previous of [undefined, ...indices]) {
    const expected = indices.filter(index => index !== previous);
    const selected = expected.map((_, slot) => pickWaitingPhraseIndex(previous, () => (slot + 0.5) / expected.length));
    assert.deepEqual(selected, expected);
  }
});

test("waiting phrase helpers handle missing and invalid indices", () => {
  for (const invalid of [undefined, -1, 1.5, NaN, WAITING_PHRASES.length]) {
    assert.equal(getWaitingPhrase(invalid), WAITING_PHRASES[0]);
    assert.equal(pickWaitingPhraseIndex(invalid, () => 0.99), WAITING_PHRASES.length - 1);
  }
  assert.equal(getWaitingPhrase(4), WAITING_PHRASES[4]);
});
