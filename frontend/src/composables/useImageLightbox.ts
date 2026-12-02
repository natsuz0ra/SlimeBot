import { reactive } from 'vue'

export interface ImageLightboxPayload {
  src: string
  alt?: string
  originalSrc?: string
}

export const imageLightboxState = reactive<{
  visible: boolean
  src: string
  alt: string
  originalSrc: string
}>({
  visible: false,
  src: '',
  alt: '',
  originalSrc: '',
})

export function openImageLightbox(payload: ImageLightboxPayload) {
  if (!payload.src) return
  imageLightboxState.src = payload.src
  imageLightboxState.alt = payload.alt?.trim() || ''
  imageLightboxState.originalSrc = payload.originalSrc?.trim() || payload.src
  imageLightboxState.visible = true
}

export function closeImageLightbox() {
  imageLightboxState.visible = false
}
