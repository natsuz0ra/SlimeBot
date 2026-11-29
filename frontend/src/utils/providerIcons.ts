import type { ModelProvider, ProviderPresetCatalog } from '@/types/settings'

const pngIcons = new Set(['aigocode', 'gpustack', 'mlx-serve'])
const tileIcons = new Set([
  'aihubmix-color', 'cherryin-color', 'codebuddy-color', 'hunyuan-color', 'kilo',
  'mlx-serve', 'monica-color', 'phala-color', 'pipellm-color', 'targon-color', 'yuanbao-color',
])
const protocolIcons: Partial<Record<ModelProvider, string>> = {
  openai: 'openai',
  anthropic: 'claude-color',
  deepseek: 'deepseek-color',
  gemini: 'gemini-color',
}

export function allProviderIcons(catalog: ProviderPresetCatalog): string[] {
  return [...new Set([...catalog.presets.map(preset => preset.icon), ...catalog.moreIcons])].sort()
}

export function resolveProviderIcon(icon: string | undefined, protocol: ModelProvider | undefined, failed: ReadonlySet<string>) {
  for (const name of [icon, protocol && protocolIcons[protocol]]) {
    if (!name || !/^[a-z0-9-]+$/.test(name) || failed.has(name)) continue
    const png = pngIcons.has(name)
    return {
      name,
      path: `/provider-icons/${name}.${png ? 'png' : 'svg'}`,
      mask: !png && !name.endsWith('-color'),
      tile: tileIcons.has(name),
    }
  }
}
