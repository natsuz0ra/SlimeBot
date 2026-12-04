export const USER_MESSAGE_COLLAPSED_MAX_HEIGHT_PX = 160
export const USER_MESSAGE_COLLAPSE_THRESHOLD_PX = 210
export const USER_MESSAGE_VISIBILITY_CHANGE_EVENT = 'user-message-visibility-change'

const LIKELY_LONG_MESSAGE_LENGTH = 500
const LIKELY_LONG_MESSAGE_LINES = 10

export function isLikelyLongUserMessage(content: string): boolean {
  return content.length >= LIKELY_LONG_MESSAGE_LENGTH
    || content.split(/\r\n?|\n/, LIKELY_LONG_MESSAGE_LINES).length >= LIKELY_LONG_MESSAGE_LINES
}

export function shouldCollapseUserMessageHeight(scrollHeight: number): boolean {
  return scrollHeight > USER_MESSAGE_COLLAPSE_THRESHOLD_PX
}
