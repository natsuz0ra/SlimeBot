import type { ThinkingCapability } from '../types/settings'
import { buildThinkingOptions } from './thinkingLevels'

type Translate = (key: string) => string

export function createMessagePlatformThinkingOptions(t: Translate, capability?: ThinkingCapability) {
  return buildThinkingOptions(capability, t)
}
