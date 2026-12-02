import { useI18n } from 'vue-i18n'
import { useToast } from '@/composables/useToast'
import { openImageLightbox } from '@/composables/useImageLightbox'
import { copyTextToClipboard } from '@/utils/clipboard'
import { inject } from 'vue'
import { CHAT_CONTEXT_KEY } from './useChatContext'

export function useMarkdownCodeCopy() {
  const { t } = useI18n()
  const toast = useToast()
  const ctx = inject(CHAT_CONTEXT_KEY, undefined)
  const sendToTerminal = ctx?.sendToTerminal

  async function handleMarkdownClick(event: MouseEvent) {
    const target = event.target instanceof Element ? event.target : null
    const localFileLink = target?.closest<HTMLAnchorElement>('a.markdown-file-link[data-local-file-path]')
    if (localFileLink) {
      event.preventDefault()
      const { localFilePath, lineStart, lineEnd } = localFileLink.dataset
      if (localFilePath) ctx?.openWorkspaceFile?.(localFilePath, lineStart ? Number(lineStart) : undefined, lineEnd ? Number(lineEnd) : undefined)
      return
    }
    const image = target?.closest<HTMLImageElement>('img.markdown-image')
    if (image) {
      const frame = image.closest<HTMLElement>('.markdown-image-frame')
      if (!frame?.classList.contains('markdown-image-frame--error')) {
        event.preventDefault()
        openImageLightbox({
          src: frame?.dataset.imageSrc || image.currentSrc || image.src,
          alt: frame?.dataset.imageAlt || image.alt || '',
          originalSrc: frame?.dataset.imageOriginal || image.src,
        })
        return
      }
    }

    const button = target?.closest<HTMLButtonElement>('.markdown-code-copy-btn, .markdown-code-terminal-btn')
    if (!button) return
    const codeBlock = button.closest('.markdown-code-block')
    const code = (codeBlock?.querySelector('pre code')?.textContent ?? '').replace(/\n+$/, '')
    if (!code) return
    if (button.dataset.codeLang) {
      sendToTerminal?.(code, button.dataset.codeLang)
      return
    }
    const copied = await copyTextToClipboard(code)
    if (copied) {
      toast.success(t('messageCopySuccess'))
    } else {
      toast.error(t('messageCopyFailed'))
    }
  }

  function handleMarkdownError(event: Event) {
    const img = event.target instanceof HTMLImageElement ? event.target : null
    if (!img || !img.classList.contains('markdown-image')) return
    const frame = img.closest<HTMLElement>('.markdown-image-frame')
    if (!frame || frame.classList.contains('markdown-image-frame--error')) return
    frame.classList.add('markdown-image-frame--error')
    const label = frame.dataset.imageAlt || frame.dataset.imageOriginal || ''
    const fallback = document.createElement('span')
    fallback.className = 'markdown-image-fallback'
    fallback.textContent = label && label !== 'image' ? `${t('imageLoadFailed')}: ${label}` : t('imageLoadFailed')
    frame.appendChild(fallback)
  }

  return { handleMarkdownClick, handleMarkdownError, sendToTerminal }
}
