const platformIconColors = {
  feishu: '#3370ff',
  dingtalk: '#1677ff',
  wecom: '#2787f5',
  wecom_callback: '#2787f5',
  weixin: '#07a64d',
  qqbot: '#1688e8',
  yuanbao: null,
  telegram: null,
  discord: null,
  slack: null,
  whatsapp_cloud: null,
  whatsapp: null,
  teams: null,
  line: '#00a84f',
  google_chat: '#168847',
  mattermost: '#3983ee',
  matrix: 'currentColor',
  signal: '#3a76f0',
  bluebubbles: null,
  email: 'currentColor',
  sms: '#e72f45',
  irc: 'currentColor',
  ntfy: 'currentColor',
  simplex: 'currentColor',
  homeassistant: '#18a7d4',
  webhook: 'currentColor',
}

export const messagePlatformIds = Object.keys(platformIconColors)

export function resolvePlatformIcon(platform?: string): { path: string; maskColor: string | null } | undefined {
  const normalized = platform?.trim().toLowerCase()
  const id = normalized === 'wechat' ? 'weixin' : normalized === 'googlechat' ? 'google_chat' : normalized
  if (!id || !Object.prototype.hasOwnProperty.call(platformIconColors, id)) return undefined
  return { path: `/im_icon/${id}.svg`, maskColor: platformIconColors[id as keyof typeof platformIconColors] }
}
