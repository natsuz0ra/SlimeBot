import type { ModelProvider, ProviderForm, ProviderPreset } from '@/types/settings'

export const providerProtocols: ModelProvider[] = ['openai', 'anthropic', 'deepseek', 'gemini']
export const customProviderProtocols: ModelProvider[] = ['openai', 'anthropic', 'gemini']

export const providerProtocolLabels: Record<ModelProvider, string> = {
  openai: 'providerOpenAI',
  anthropic: 'providerAnthropic',
  deepseek: 'providerDeepSeek',
  gemini: 'providerGemini',
}

export function createProviderForm(preset?: ProviderPreset): ProviderForm {
  const form: ProviderForm = {
    name: '', protocol: 'openai', baseUrl: '', apiKey: '', clearApiKey: false,
    presetId: '', icon: '', regionId: '', authHeader: '', headers: {},
  }
  if (!preset) return form
  return {
    ...form, ...providerConnection(preset, preset.regions?.[0]?.id ?? '', preset.protocol),
    name: preset.name, presetId: preset.id, icon: preset.icon,
  }
}

export function providerConnection(preset: ProviderPreset, regionId: string, protocol: ModelProvider) {
  const endpoint = preset.regions?.find(region => region.id === regionId) ?? preset
  const selected = protocol in endpoint.endpoints ? protocol : providerProtocols.find(value => value in endpoint.endpoints) ?? preset.protocol
  return { regionId, protocol: selected, baseUrl: endpoint.endpoints[selected] ?? '' }
}

const searchAliases: Record<string, string> = {
  anthropic: '克劳德', google: '谷歌', 'google-vertex': '谷歌', deepseek: '深度求索',
  moonshot: '月之暗面', 'moonshot-cn': '月之暗面', 'kimi-code': '月之暗面', 'kimi-code-cn': '月之暗面',
  zhipu: '智谱', zai: '智谱', minimax: '稀宇', 'minimax-cn': '稀宇', stepfun: '阶跃星辰',
  'stepfun-cn': '阶跃星辰', xiaomi: '小米', longcat: '美团', 'baidu-qianfan': '百度千帆',
  'tencent-cloud': '腾讯云混元', huaweicloud: '华为云', volcengine: '火山引擎方舟字节豆包',
  qwen: '通义千问阿里云', 'qwen-cn': '通义千问阿里云', qwencloud: '通义千问阿里云',
  'qwen-token-plan': '通义千问阿里云', 'qwencloud-token-plan': '通义千问阿里云',
  'bailian-token-plan': '百炼阿里云', 'alibaba-token-plan': '百炼阿里云', bedrock: '亚马逊',
  'bedrock-mantle': '亚马逊', azure: '微软', siliconflow: '硅基流动', nvidia: '英伟达', modelscope: '魔搭',
}

const categoryTerms = { vendor: '模型厂商 model vendor', relay: '聚合中转 relay gateway', local: '本地服务 local server' }

export function matchesProviderPreset(preset: ProviderPreset, query: string) {
  const searchable = [preset.name, preset.id, preset.note, searchAliases[preset.id], categoryTerms[preset.kind]]
    .join(' ').toLowerCase()
  return query.trim().toLowerCase().split(/\s+/).every(term => searchable.includes(term))
}

export function hasFixedAnthropicAuth(presetId: string, baseUrl: string) {
  if (['bedrock', 'bedrock-mantle', 'azure'].includes(presetId)) return true
  try {
    const { hostname } = new URL(baseUrl)
    return /(^|\.)anthropic\.com$|\.(openai|cognitiveservices|services\.ai)\.azure\.com$|^bedrock-(runtime\..+\.amazonaws\.com|mantle\..+\.api\.aws)$/.test(hostname)
  } catch {
    return false
  }
}
