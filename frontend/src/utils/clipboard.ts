export async function copyTextToClipboard(text: string): Promise<boolean> {
  if (typeof window !== 'undefined' && window.slimebotDesktop?.writeClipboard) {
    try {
      await window.slimebotDesktop.writeClipboard(text)
      return true
    } catch {
      // Fall through to browser clipboard APIs.
    }
  }

  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      // Fall through to execCommand fallback (e.g. non-secure loopback or denied permission).
    }
  }

  if (typeof document !== 'undefined' && document.body) {
    const textarea = document.createElement('textarea')
    textarea.value = text
    textarea.setAttribute('readonly', '')
    textarea.style.position = 'fixed'
    textarea.style.top = '-9999px'
    textarea.style.left = '-9999px'
    textarea.style.opacity = '0'
    document.body.appendChild(textarea)

    const selection = document.getSelection()
    const previousRange = selection && selection.rangeCount > 0 ? selection.getRangeAt(0) : null
    const activeElement = document.activeElement instanceof HTMLElement ? document.activeElement : null

    textarea.focus()
    textarea.select()
    textarea.setSelectionRange(0, textarea.value.length)

    let copied = false
    try {
      copied = document.execCommand('copy')
    } catch {
      copied = false
    }

    document.body.removeChild(textarea)
    if (previousRange && selection) {
      selection.removeAllRanges()
      selection.addRange(previousRange)
    }
    activeElement?.focus?.()
    if (copied) return true
  }

  return false
}
