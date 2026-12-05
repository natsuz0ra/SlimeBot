import type { DeliverablePlatformTarget } from '../api/schedule'

export function recentDeliveryRoutes(platforms: DeliverablePlatformTarget[]) {
  return platforms.flatMap(platform => platform.recentChats.map(chat => {
    const target = `${platform.platform}:${chat.chatId}`
    const thread = chat.threadId ?? ''
    const name = chat.name || chat.chatId
    return {
      value: `recent:${JSON.stringify([target, thread])}`,
      target,
      thread,
      label: thread && !name.endsWith(` / ${thread}`) ? `${name} · ${thread}` : name,
    }
  }))
}

export function deliveryChoice(routes: ReturnType<typeof recentDeliveryRoutes>, target: string, thread: string) {
  if (!target.includes(':')) return target || 'local'
  return routes.find(route => route.target === target && route.thread === thread)?.value ?? 'custom'
}

export function deliveryFields(choice: string, routes: ReturnType<typeof recentDeliveryRoutes>, target: string) {
  const route = routes.find(item => item.value === choice)
  if (route) return { deliveryTarget: route.target, deliveryThreadId: route.thread }
  if (choice === 'custom') return { deliveryTarget: target.includes(':') ? target : '', deliveryThreadId: '' }
  return { deliveryTarget: choice, deliveryThreadId: '' }
}
