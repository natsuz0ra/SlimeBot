import hljs from 'highlight.js/lib/common'

self.onmessage = ({ data }: MessageEvent<{ code: string, language: string }>) => {
  const { code, language } = data
  try {
    const result = language && hljs.getLanguage(language)
      ? hljs.highlight(code, { language, ignoreIllegals: true })
      : hljs.highlightAuto(code)
    self.postMessage(result.value)
  } catch {
    self.postMessage(null)
  }
}
