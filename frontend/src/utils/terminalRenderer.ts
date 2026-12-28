import type { Terminal } from '@xterm/xterm'
import type { WebglAddon } from '@xterm/addon-webgl'

export async function enableTerminalWebGL(terminal: Terminal, isCurrent: () => boolean) {
  let addon: WebglAddon | undefined
  try {
    const { WebglAddon } = await import('@xterm/addon-webgl')
    if (!isCurrent()) return
    addon = new WebglAddon()
    addon.onContextLoss(() => addon?.dispose())
    terminal.loadAddon(addon)
  } catch {
    // xterm owns loaded addons and restores its DOM renderer on disposal.
    addon?.dispose()
  }
}
