export const WAITING_PHRASES = [
  "Bubbling up ideas…",
  "Wiggling into gear…",
  "Brewing a reply…",
  "Shaping a response…",
  "Connecting the dots…",
  "Gathering the threads…",
  "Crystallizing thoughts…",
  "Sketching an answer…",
  "Sorting through clues…",
  "Tuning the signal…",
  "Piecing it together…",
  "Charting the next move…",
] as const;

function isPhraseIndex(index: number | undefined): index is number {
  return index !== undefined && Number.isInteger(index) && index >= 0 && index < WAITING_PHRASES.length;
}

export function pickWaitingPhraseIndex(previousIndex?: number, random = Math.random): number {
  if (!isPhraseIndex(previousIndex)) return Math.floor(random() * WAITING_PHRASES.length);
  const index = Math.floor(random() * (WAITING_PHRASES.length - 1));
  return index < previousIndex ? index : index + 1;
}

export function getWaitingPhrase(index?: number): string {
  return WAITING_PHRASES[isPhraseIndex(index) ? index : 0]!;
}
