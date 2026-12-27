import { useI18n } from 'vue-i18n'
import { useToast } from '@/composables/useToast'
import { openImageLightbox } from '@/composables/useImageLightbox'
import { copyTextToClipboard } from '@/utils/clipboard'
import { recordImageDimensions } from '@/utils/imageDimensions'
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

  function handleMarkdownLoad(event: Event) {
    const img = event.target instanceof HTMLImageElement ? event.target : null
    if (!img || !img.classList.contains('markdown-image')) return
    const frame = img.closest<HTMLElement>('.markdown-image-frame')
    if (!frame || frame.classList.contains('markdown-image-frame--error')) return
    if (img.naturalWidth > 0 && img.naturalHeight > 0) {
      recordImageDimensions(frame.dataset.imageSrc || img.src, img.naturalWidth, img.naturalHeight)
    }
    frame.classList.add('markdown-image-frame--loaded')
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
    fallback.setAttribute('role', 'status')
    fallback.innerHTML = '<svg class="markdown-image-fallback-icon" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><line x1="2" y1="2" x2="22" y2="22"/><path d="M10.41 10.41a2 2 0 1 1-2.83-2.83"/><line x1="13.5" y1="13.5" x2="6" y2="21"/><line x1="18" y1="12" x2="21" y2="15"/><path d="M3.59 3.59A1.99 1.99 0 0 0 3 5v14a2 2 0 0 0 2 2h14c.55 0 1.052-.22 1.41-.59"/><path d="M21 15V5a2 2 0 0 0-2-2H9"/></svg>'
    const text = document.createElement('span')
    text.textContent = label && label !== 'image' ? `${t('imageLoadFailed')}: ${label}` : t('imageLoadFailed')
    fallback.appendChild(text)
    frame.appendChild(fallback)
  }

  return { handleMarkdownClick, handleMarkdownLoad, handleMarkdownError, sendToTerminal }
}
