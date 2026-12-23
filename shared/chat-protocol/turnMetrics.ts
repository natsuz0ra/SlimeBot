import type { TurnMetrics } from './events.js'

const windowMs = 2500

interface Sample {
  at: number
  tokens: number
}

export interface TurnMetricsTracker {
  startedAt: number
  activeSince?: number
  elapsed: number
  ttftMs?: number
  tokens: number
  rate?: number
  samples: Sample[]
}

export function startTurnMetrics(startedAt: number): TurnMetricsTracker {
  return { startedAt, elapsed: 0, tokens: 0, samples: [] }
}

function activeTime(tracker: TurnMetricsTracker, now: number) {
  return tracker.elapsed + (tracker.activeSince === undefined ? 0 : Math.max(0, now - tracker.activeSince))
}

export function pauseTurnMetrics(tracker: TurnMetricsTracker, now: number): TurnMetricsTracker {
  if (tracker.activeSince === undefined) return tracker
  return { ...tracker, elapsed: activeTime(tracker, now), activeSince: undefined }
}

export function trackTurnOutput(tracker: TurnMetricsTracker, text: string, now: number): TurnMetricsTracker {
  if (!text) return tracker
  // Fractional estimates keep the count independent of how the stream is chunked.
  let tokens = 0
  for (const char of text) tokens += char.codePointAt(0)! > 0x7ff ? 1 : 0.25
  const at = activeTime(tracker, now)
  let samples = tracker.samples.filter(sample => sample.at >= at - windowMs)
  const total = tracker.tokens + tokens
  const previous = samples[samples.length - 1]
  if (previous && at - previous.at < 100) {
    samples[samples.length - 1] = { ...previous, tokens: total }
  } else {
    samples.push({ at, tokens: total })
  }
  const first = samples[0]!
  const span = at - first.at
  let rate = tracker.rate
  if (span >= 250 && samples.length > 1) {
    const observed = (total - first.tokens) * 1000 / span
    rate = rate === undefined ? observed : rate * 0.7 + observed * 0.3
  }
  return {
    ...tracker, samples, rate, tokens: total, activeSince: tracker.activeSince ?? now,
    ttftMs: tracker.ttftMs ?? Math.max(0, now - tracker.startedAt),
  }
}

export function liveTurnMetrics(tracker: TurnMetricsTracker | undefined): TurnMetrics {
  return { ttftMs: tracker?.ttftMs, tokensPerSecond: tracker?.rate }
}

export function finishTurnMetrics(tracker: TurnMetricsTracker | undefined, now: number, exact?: TurnMetrics): TurnMetrics | undefined {
  if (tracker?.ttftMs === undefined && !exact) return undefined
  const duration = tracker ? activeTime(tracker, now) : 0
  const generationMs = exact?.generationMs ?? duration
  const outputTokens = exact?.outputTokens ?? (tracker?.tokens ? Math.ceil(tracker.tokens) : undefined)
  const tokensPerSecond = exact?.tokensPerSecond ?? (outputTokens && generationMs > 0
    ? outputTokens * 1000 / generationMs : tracker?.rate)
  return { ttftMs: exact?.ttftMs ?? tracker?.ttftMs, generationMs, outputTokens, tokensPerSecond }
}

export function turnMetricLabels(metrics?: TurnMetrics): string[] {
  return [
    metrics?.ttftMs !== undefined ? `TTFT ${(metrics.ttftMs / 1000).toFixed(1)}s` : '',
    metrics?.tokensPerSecond !== undefined ? `${metrics.tokensPerSecond.toFixed(1)} t/s` : '',
    metrics?.outputTokens !== undefined ? `${metrics.outputTokens} tok` : '',
  ].filter(Boolean)
}
