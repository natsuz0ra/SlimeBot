import type { SpeechLocalModel } from '../types/desktopSpeech'

function matches(query: string, ...fields: (string | undefined)[]) {
  return query.toLowerCase().trim().split(/\s+/).every(term =>
    fields.some(value => (value ?? '').toLowerCase().includes(term)),
  )
}

export function localVoiceModels(models: SpeechLocalModel[], query: string, language: string, preferred: string, sort: string) {
  const accuracy = (model: SpeechLocalModel) => model.benchmark?.accuracy?.[language === 'auto' ? preferred : language]?.errorPercent ?? Infinity
  const speed = (model: SpeechLocalModel) => model.benchmark?.secondsPer30s?.cpu ?? Infinity
  const rank = (model: SpeechLocalModel) => Number(Boolean(model.recommended)) * 2 + Number(model.languages.includes(preferred))
  return models.filter(model => (language === 'auto' || model.languages.includes(language)) &&
    matches(query, model.id, model.name, model.description),
  ).sort((a, b) => {
    switch (sort) {
      case 'size': return a.size - b.size
      case 'accuracy': return accuracy(a) - accuracy(b) || a.name.localeCompare(b.name)
      case 'speed': return speed(a) - speed(b) || a.name.localeCompare(b.name)
      default: return rank(b) - rank(a) || accuracy(a) - accuracy(b) || a.name.localeCompare(b.name)
    }
  })
}
