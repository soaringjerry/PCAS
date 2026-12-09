import { useEffect, useMemo, useState } from 'react'
import { Check, Cpu, Globe, KeyRound, Search, Server, Sparkles } from 'lucide-react'
import {
  providerInputPrice,
  providerOutputPrice,
  type OpenRouterCatalogItem,
  type OpenRouterCatalogResult,
  type PoolProviderView,
  type PoolStatus,
} from '../../domain/inputs'
import { api } from '../../store/api'
import { useToast } from '../../store/toast'
import { SideSheet } from '../Overlay'
import { Button, Fold, Spinner, Tag } from '../ui'

type PresetCategory = 'all' | 'cn' | 'global' | 'search' | 'aggregator' | 'local'

interface ProviderPreset {
  key: string
  category: Exclude<PresetCategory, 'all'>
  label: string
  desc: string
  keywords: string
  name: string
  protocol: 'openai' | 'responses' | 'anthropic'
  baseURL: string
  models: string[]
  tier: 'local' | 'fast' | 'balanced' | 'reasoning'
  local: boolean
  vision: boolean
  search?: boolean
  uncensored?: boolean
  inputPrice: number
  outputPrice: number
  free?: boolean
}

const CATEGORY_TABS: Array<{ key: PresetCategory; label: string }> = [
  { key: 'all', label: '全部' },
  { key: 'cn', label: '国内' },
  { key: 'global', label: '国际' },
  { key: 'search', label: '联网' },
  { key: 'aggregator', label: '聚合' },
  { key: 'local', label: '本地' },
]

const PRESETS: ProviderPreset[] = [
  // 国内主流大模型
  {
    key: 'deepseek',
    category: 'cn',
    label: 'DeepSeek',
    desc: '高性价比主力 / R1 推理',
    keywords: 'deepseek 深度求索 r1 v3 chat reasoner',
    name: 'DeepSeek',
    protocol: 'openai',
    baseURL: 'https://api.deepseek.com/v1',
    models: ['deepseek-chat', 'deepseek-reasoner'],
    tier: 'balanced',
    local: false,
    vision: false,
    inputPrice: 0.28,
    outputPrice: 1.1,
  },
  {
    key: 'qwen',
    category: 'cn',
    label: '阿里通义千问',
    desc: '阿里云百炼 DashScope',
    keywords: 'alibaba aliyun qwen dashscope 通义 千问 百炼 qwq',
    name: '阿里通义千问',
    protocol: 'openai',
    baseURL: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
    models: ['qwen-plus', 'qwen-max', 'qwen-turbo', 'qwq-plus'],
    tier: 'balanced',
    local: false,
    vision: true,
    inputPrice: 0.12,
    outputPrice: 0.3,
  },
  {
    key: 'volcengine',
    category: 'cn',
    label: '火山引擎豆包',
    desc: '字节方舟 Ark / 豆包',
    keywords: 'bytedance volcengine ark doubao 豆包 火山 方舟',
    name: '火山引擎豆包',
    protocol: 'openai',
    baseURL: 'https://ark.cn-beijing.volces.com/api/v3',
    models: ['doubao-1-5-pro-32k-250115', 'doubao-1-5-thinking-pro-250415', 'deepseek-v3-250324'],
    tier: 'balanced',
    local: false,
    vision: true,
    inputPrice: 0.12,
    outputPrice: 0.3,
  },
  {
    key: 'moonshot',
    category: 'cn',
    label: '月之暗面 Kimi',
    desc: 'Kimi K2 / 长上下文',
    keywords: 'moonshot kimi 月之暗面 k2',
    name: '月之暗面 Kimi',
    protocol: 'openai',
    baseURL: 'https://api.moonshot.cn/v1',
    models: ['kimi-k2-0711-preview', 'moonshot-v1-auto', 'moonshot-v1-32k'],
    tier: 'balanced',
    local: false,
    vision: false,
    inputPrice: 0.6,
    outputPrice: 2.5,
  },
  {
    key: 'zhipu',
    category: 'cn',
    label: '智谱 GLM',
    desc: 'BigModel / GLM-4 / Z1',
    keywords: 'zhipu bigmodel glm 智谱 清言',
    name: '智谱 GLM',
    protocol: 'openai',
    baseURL: 'https://open.bigmodel.cn/api/paas/v4',
    models: ['glm-4-plus', 'glm-4-air', 'glm-z1-air'],
    tier: 'balanced',
    local: false,
    vision: true,
    inputPrice: 0.7,
    outputPrice: 0.7,
  },
  {
    key: 'minimax',
    category: 'cn',
    label: 'MiniMax',
    desc: 'MiniMax-M1 / Text-01',
    keywords: 'minimax 海螺 稀宇',
    name: 'MiniMax',
    protocol: 'openai',
    baseURL: 'https://api.minimax.chat/v1',
    models: ['MiniMax-M1', 'MiniMax-Text-01'],
    tier: 'balanced',
    local: false,
    vision: false,
    inputPrice: 0.15,
    outputPrice: 1.1,
  },
  {
    key: 'hunyuan',
    category: 'cn',
    label: '腾讯混元',
    desc: 'Hunyuan TurboS / T1',
    keywords: 'tencent hunyuan 腾讯 混元',
    name: '腾讯混元',
    protocol: 'openai',
    baseURL: 'https://api.hunyuan.cloud.tencent.com/v1',
    models: ['hunyuan-turbos-latest', 'hunyuan-t1-latest'],
    tier: 'fast',
    local: false,
    vision: false,
    inputPrice: 0.12,
    outputPrice: 0.3,
  },
  {
    key: 'qianfan',
    category: 'cn',
    label: '百度千帆',
    desc: '文心 ERNIE 4.5 / X1',
    keywords: 'baidu qianfan ernie 百度 千帆 文心',
    name: '百度千帆',
    protocol: 'openai',
    baseURL: 'https://qianfan.baidubce.com/v2',
    models: ['ernie-4.5-turbo-128k', 'ernie-x1-turbo-32k'],
    tier: 'fast',
    local: false,
    vision: false,
    inputPrice: 0.12,
    outputPrice: 0.45,
  },

  // 国际主流大模型
  {
    key: 'openai',
    category: 'global',
    label: 'OpenAI',
    desc: 'GPT-4.1 / o4 / 联网版',
    keywords: 'openai gpt chatgpt o4 o3',
    name: 'OpenAI',
    protocol: 'openai',
    baseURL: 'https://api.openai.com/v1',
    models: ['gpt-4.1', 'gpt-4.1-mini', 'o4-mini', 'gpt-4o-search-preview'],
    tier: 'balanced',
    local: false,
    vision: true,
    inputPrice: 2,
    outputPrice: 8,
  },
  {
    key: 'anthropic',
    category: 'global',
    label: 'Anthropic Claude',
    desc: 'Claude 4 Sonnet / Opus',
    keywords: 'anthropic claude sonnet opus haiku',
    name: 'Anthropic Claude',
    protocol: 'anthropic',
    baseURL: 'https://api.anthropic.com/v1',
    models: ['claude-sonnet-4-20250514', 'claude-opus-4-20250514', 'claude-3-5-haiku-20241022'],
    tier: 'reasoning',
    local: false,
    vision: true,
    inputPrice: 3,
    outputPrice: 15,
  },
  {
    key: 'gemini',
    category: 'global',
    label: 'Google Gemini',
    desc: 'Gemini 2.5 Flash / Pro',
    keywords: 'google gemini flash pro',
    name: 'Google Gemini',
    protocol: 'openai',
    baseURL: 'https://generativelanguage.googleapis.com/v1beta/openai',
    models: ['gemini-2.5-flash', 'gemini-2.5-pro', 'gemini-2.5-flash-lite'],
    tier: 'fast',
    local: false,
    vision: true,
    inputPrice: 0.3,
    outputPrice: 2.5,
  },
  {
    key: 'xai',
    category: 'global',
    label: 'xAI Grok',
    desc: 'Grok 3 / Grok 3 Mini',
    keywords: 'xai grok 马斯克',
    name: 'xAI Grok',
    protocol: 'openai',
    baseURL: 'https://api.x.ai/v1',
    models: ['grok-3', 'grok-3-mini', 'grok-3-fast'],
    tier: 'reasoning',
    local: false,
    vision: true,
    inputPrice: 3,
    outputPrice: 15,
  },
  {
    key: 'mistral',
    category: 'global',
    label: 'Mistral AI',
    desc: 'Mistral Large / Small',
    keywords: 'mistral codestral pixtral',
    name: 'Mistral AI',
    protocol: 'openai',
    baseURL: 'https://api.mistral.ai/v1',
    models: ['mistral-large-latest', 'mistral-small-latest'],
    tier: 'balanced',
    local: false,
    vision: false,
    inputPrice: 2,
    outputPrice: 6,
  },
  {
    key: 'groq',
    category: 'global',
    label: 'Groq',
    desc: '极速推理 Llama / R1',
    keywords: 'groq llama 极速',
    name: 'Groq',
    protocol: 'openai',
    baseURL: 'https://api.groq.com/openai/v1',
    models: ['llama-3.3-70b-versatile', 'deepseek-r1-distill-llama-70b'],
    tier: 'fast',
    local: false,
    vision: false,
    inputPrice: 0.59,
    outputPrice: 0.79,
  },

  // 联网搜索大模型
  {
    key: 'perplexity',
    category: 'search',
    label: 'Perplexity Sonar',
    desc: '自带实时联网搜索引用',
    keywords: 'perplexity sonar 联网 搜索 search',
    name: 'Perplexity Sonar',
    protocol: 'openai',
    baseURL: 'https://api.perplexity.ai',
    models: ['sonar', 'sonar-pro', 'sonar-reasoning-pro'],
    tier: 'balanced',
    local: false,
    vision: false,
    search: true,
    inputPrice: 1,
    outputPrice: 1,
  },

  // 聚合与中转平台
  {
    key: 'openrouter',
    category: 'aggregator',
    label: 'OpenRouter',
    desc: '全量 475+ 模型 · 自动美元计费与缓存',
    keywords: 'openrouter 聚合 中转 online free claude gemini gpt qwen',
    name: 'OpenRouter',
    protocol: 'openai',
    baseURL: 'https://openrouter.ai/api/v1',
    models: ['openai/gpt-4.1-mini', 'anthropic/claude-sonnet-4', 'google/gemini-2.5-flash', 'perplexity/sonar-pro', 'openai/gpt-4.1-mini:online', 'deepseek/deepseek-r1'],
    tier: 'balanced',
    local: false,
    vision: true,
    inputPrice: 0.4,
    outputPrice: 1.6,
  },
  {
    key: 'siliconflow',
    category: 'aggregator',
    label: '硅基流动',
    desc: '国内直连开源 / 免费额度',
    keywords: 'siliconflow 硅基流动 开源 qwen deepseek',
    name: '硅基流动',
    protocol: 'openai',
    baseURL: 'https://api.siliconflow.cn/v1',
    models: ['Qwen/Qwen2.5-72B-Instruct', 'deepseek-ai/DeepSeek-V3', 'deepseek-ai/DeepSeek-R1'],
    tier: 'fast',
    local: false,
    vision: false,
    inputPrice: 0.55,
    outputPrice: 0.55,
  },
  {
    key: 'together',
    category: 'aggregator',
    label: 'Together AI',
    desc: '海外开源模型推理云',
    keywords: 'together llama qwen deepseek',
    name: 'Together AI',
    protocol: 'openai',
    baseURL: 'https://api.together.xyz/v1',
    models: ['meta-llama/Llama-3.3-70B-Instruct-Turbo', 'deepseek-ai/DeepSeek-R1'],
    tier: 'fast',
    local: false,
    vision: false,
    inputPrice: 0.88,
    outputPrice: 0.88,
  },

  // 本地私有
  {
    key: 'ollama',
    category: 'local',
    label: '本地 Ollama',
    desc: '本机零费 · 隐私优先',
    keywords: 'ollama 本地 local 免费 私有',
    name: '本地 Ollama',
    protocol: 'openai',
    baseURL: 'http://127.0.0.1:11434/v1',
    models: ['qwen2.5:14b', 'deepseek-r1:14b', 'llama3.3'],
    tier: 'local',
    local: true,
    vision: false,
    uncensored: true,
    inputPrice: 0,
    outputPrice: 0,
    free: true,
  },
  {
    key: 'lmstudio',
    category: 'local',
    label: 'LM Studio',
    desc: '桌面本地模型服务',
    keywords: 'lmstudio lm studio 本地 桌面',
    name: 'LM Studio',
    protocol: 'openai',
    baseURL: 'http://127.0.0.1:1234/v1',
    models: ['local-model'],
    tier: 'local',
    local: true,
    vision: false,
    uncensored: true,
    inputPrice: 0,
    outputPrice: 0,
    free: true,
  },
  {
    key: 'vllm',
    category: 'local',
    label: '本地 vLLM',
    desc: '自建 GPU 推理集群',
    keywords: 'vllm sglang localai 自建 本地',
    name: '本地 vLLM',
    protocol: 'openai',
    baseURL: 'http://127.0.0.1:8000/v1',
    models: ['Qwen/Qwen2.5-14B-Instruct'],
    tier: 'local',
    local: true,
    vision: false,
    uncensored: true,
    inputPrice: 0,
    outputPrice: 0,
    free: true,
  },

  // 自定义兼容
  {
    key: 'custom',
    category: 'aggregator',
    label: '自定义兼容',
    desc: '任意 OpenAI / Claude 中转',
    keywords: 'custom 自定义 中转 代理 oneapi newapi',
    name: '',
    protocol: 'openai',
    baseURL: '',
    models: [],
    tier: 'balanced',
    local: false,
    vision: false,
    inputPrice: 0.3,
    outputPrice: 1.2,
  },
]

const RESERVED_IDS = new Set(['manual', 'auto', 'chatgpt', 'chatgpt-direct', 'openai-api', 'openai-embedding', 'transcription-api'])

function isOpenRouterHost(rawURL: string): boolean {
  try {
    const h = new URL(rawURL).hostname.toLowerCase()
    return h === 'openrouter.ai' || h.endsWith('.openrouter.ai')
  } catch {
    return false
  }
}

function slugifyId(raw: string): string {
  return raw
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .replace(/-{2,}/g, '-')
    .slice(0, 48)
}

function buildUniqueId(presetKey: string, model: string, name: string, existingIds: Set<string>): string {
  const modelPart = slugifyId(model.split('/').pop() ?? model)
  const prefix = presetKey && presetKey !== 'custom' ? slugifyId(presetKey) : ''
  const combined =
    prefix && modelPart
      ? modelPart === prefix || modelPart.startsWith(`${prefix}-`)
        ? modelPart
        : `${prefix}-${modelPart}`
      : modelPart || slugifyId(name) || 'custom-model'
  const baseCandidate = slugifyId(combined) || 'custom-model'
  const id = RESERVED_IDS.has(baseCandidate) ? `${baseCandidate}-custom` : baseCandidate
  if (!existingIds.has(id) && !RESERVED_IDS.has(id)) return id
  for (let i = 2; i <= 99; i++) {
    const next = `${id.slice(0, 56)}-${i}`
    if (!existingIds.has(next) && !RESERVED_IDS.has(next)) return next
  }
  return `${id.slice(0, 52)}-${Date.now().toString(36).slice(-4)}`
}

function looksLocalHost(rawURL: string): boolean {
  try {
    const h = new URL(rawURL).hostname.toLowerCase()
    return (
      h === 'localhost' ||
      h === '127.0.0.1' ||
      h === '::1' ||
      h.endsWith('.local') ||
      h.endsWith('.internal') ||
      /^10\./.test(h) ||
      /^192\.168\./.test(h) ||
      /^172\.(1[6-9]|2\d|3[01])\./.test(h)
    )
  } catch {
    return false
  }
}

export function ModelProviderSheet({
  editing,
  existingIds,
  openRouterKeyAvailable = false,
  onSaved,
  onClose,
}: {
  editing: PoolProviderView | null
  existingIds: string[]
  openRouterKeyAvailable?: boolean
  onSaved: (updated: PoolStatus) => void
  onClose: () => void
}) {
  const toast = useToast()
  const isEdit = Boolean(editing)
  const existingSet = useMemo(() => new Set(existingIds.map((x) => x.toLowerCase())), [existingIds])

  const initialPreset = PRESETS[0]
  const [category, setCategory] = useState<PresetCategory>('all')
  const [presetQuery, setPresetQuery] = useState('')
  const [presetKey, setPresetKey] = useState<string>(isEdit ? 'custom' : initialPreset.key)
  const [name, setName] = useState(editing?.name ?? initialPreset.name)
  const [model, setModel] = useState(editing?.model ?? initialPreset.models[0])
  const [baseURL, setBaseURL] = useState(editing?.base_url ?? initialPreset.baseURL)
  const [apiKey, setApiKey] = useState('')
  const [protocol, setProtocol] = useState<'openai' | 'responses' | 'anthropic'>(
    (editing?.protocol === 'responses' || editing?.protocol === 'anthropic' ? editing.protocol : 'openai') as
      | 'openai'
      | 'responses'
      | 'anthropic',
  )
  const [tier, setTier] = useState<'local' | 'fast' | 'balanced' | 'reasoning'>(
    (editing?.tier === 'local' || editing?.tier === 'fast' || editing?.tier === 'reasoning' ? editing.tier : editing ? 'balanced' : initialPreset.tier) as
      | 'local'
      | 'fast'
      | 'balanced'
      | 'reasoning',
  )
  const [local, setLocal] = useState(editing ? editing.local : initialPreset.local)
  const [vision, setVision] = useState(editing ? editing.vision : initialPreset.vision)
  const [searchCapable, setSearchCapable] = useState(editing ? editing.search : Boolean(initialPreset.search))
  const [uncensored, setUncensored] = useState(editing ? editing.uncensored : Boolean(initialPreset.uncensored))
  const [isFree, setIsFree] = useState(editing ? editing.cost_mode === 'free' : Boolean(initialPreset.free))
  const [inputPrice, setInputPrice] = useState(String(editing ? providerInputPrice(editing) : initialPreset.inputPrice))
  const [outputPrice, setOutputPrice] = useState(String(editing ? providerOutputPrice(editing) : initialPreset.outputPrice))
  const [customId, setCustomId] = useState(editing?.id ?? '')
  const [idTouched, setIdTouched] = useState(isEdit)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [orSearch, setOrSearch] = useState('')
  const [orPickerOpen, setOrPickerOpen] = useState(false)
  const [orLoading, setOrLoading] = useState(false)
  const [orItems, setOrItems] = useState<OpenRouterCatalogItem[]>([])

  const usingOpenRouter = isOpenRouterHost(baseURL)
  const canInheritOpenRouterKey = usingOpenRouter && openRouterKeyAvailable

  useEffect(() => {
    if (!orPickerOpen || !usingOpenRouter) return
    let alive = true
    const timer = window.setTimeout(() => {
      setOrLoading(true)
      const qs = new URLSearchParams({ kind: 'chat', limit: '30' })
      if (orSearch.trim()) qs.set('q', orSearch.trim())
      api<OpenRouterCatalogResult>(`/v1/models/openrouter/catalog?${qs.toString()}`)
        .then((res) => {
          if (alive) setOrItems(Array.isArray(res?.items) ? res.items : [])
        })
        .catch(() => {
          if (alive) setOrItems([])
        })
        .finally(() => {
          if (alive) setOrLoading(false)
        })
    }, 180)
    return () => {
      alive = false
      window.clearTimeout(timer)
    }
  }, [orPickerOpen, orSearch, usingOpenRouter])

  const filteredPresets = useMemo(() => {
    const q = presetQuery.trim().toLowerCase()
    return PRESETS.filter((p) => {
      if (category !== 'all' && p.category !== category && p.key !== 'custom') return false
      if (!q) return true
      return (
        p.label.toLowerCase().includes(q) ||
        p.desc.toLowerCase().includes(q) ||
        p.keywords.toLowerCase().includes(q) ||
        p.models.some((m) => m.toLowerCase().includes(q))
      )
    })
  }, [category, presetQuery])

  const activePreset = useMemo(() => PRESETS.find((p) => p.key === presetKey) ?? null, [presetKey])
  const resolvedId = useMemo(() => {
    if (isEdit && editing) return editing.id
    if (idTouched) return slugifyId(customId)
    return buildUniqueId(presetKey, model, name, existingSet)
  }, [customId, editing, existingSet, idTouched, isEdit, model, name, presetKey])

  const applyPreset = (preset: ProviderPreset) => {
    setPresetKey(preset.key)
    setName(preset.name)
    setProtocol(preset.protocol)
    setBaseURL(preset.baseURL)
    setModel(preset.models[0] ?? '')
    setTier(preset.tier)
    setLocal(preset.local)
    setVision(preset.vision)
    setSearchCapable(Boolean(preset.search))
    setUncensored(Boolean(preset.uncensored))
    setIsFree(Boolean(preset.free))
    setInputPrice(String(preset.inputPrice))
    setOutputPrice(String(preset.outputPrice))
    setIdTouched(false)
    setCustomId('')
    setError('')
  }

  const handleBaseURLChange = (nextURL: string) => {
    setBaseURL(nextURL)
    if (!isEdit && looksLocalHost(nextURL) && !local) {
      setLocal(true)
      setTier('local')
      setIsFree(true)
      setInputPrice('0')
      setOutputPrice('0')
    }
  }

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')

    const trimmedName = name.trim()
    const trimmedModel = model.trim()
    const trimmedURL = baseURL.trim().replace(/\/+$/, '')
    const trimmedKey = apiKey.trim()
    const id = resolvedId

    if (!trimmedName || !trimmedModel || !trimmedURL) {
      setError('请填写显示名称、接口地址与模型名')
      return
    }
    try {
      const parsed = new URL(trimmedURL)
      if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
        setError('接口地址必须以 http:// 或 https:// 开头')
        return
      }
    } catch {
      setError('接口地址格式无效，请输入完整的 http(s):// 地址')
      return
    }
    if (!local && looksLocalHost(trimmedURL)) {
      setError('检测到本机/内网地址，请在下方「高级选项」中勾选「本地私有模型」')
      return
    }
    if (!id || RESERVED_IDS.has(id) || !/^[a-z0-9_-]{1,64}$/.test(id)) {
      setError('标识 ID 需由小写英文、数字、短横线或下划线组成，且不能与系统内置 ID 重名')
      return
    }
    if (!isEdit && existingSet.has(id)) {
      setError(`标识 ID「${id}」已存在，请在高级选项中更换或直接编辑原模型`)
      return
    }
    const urlChangedOnEdit = isEdit && editing && trimmedURL !== (editing.base_url ?? '').replace(/\/+$/, '')
    if (!local && !trimmedKey && !canInheritOpenRouterKey && (!isEdit || urlChangedOnEdit)) {
      setError(
        urlChangedOnEdit
          ? '更换了接口地址，需要重新填写对应的 API Key'
          : '云端模型需要填写 API Key（如果是本地模型，请选「本地 Ollama」或勾选「本地私有模型」）',
      )
      return
    }
    const inNum = isFree ? 0 : Number(inputPrice)
    const outNum = isFree ? 0 : Number(outputPrice)
    if (Number.isNaN(inNum) || Number.isNaN(outNum) || inNum < 0 || outNum < 0) {
      setError('单价必须为不小于 0 的数字')
      return
    }
    if (!isFree && !local && inNum + outNum === 0) {
      setError('按量付费模型请填写输入或输出单价，或勾选「免费 / 不计费」')
      return
    }

    setBusy(true)
    try {
      const updated = await api<PoolStatus>('/v1/models/pool', {
        id,
        name: trimmedName,
        protocol,
        base_url: trimmedURL,
        api_key: trimmedKey,
        model: trimmedModel,
        tier,
        local,
        uncensored,
        vision,
        search: searchCapable,
        input_usd_per_million: inNum,
        output_usd_per_million: outNum,
        cost_mode: isFree || (local && inNum + outNum === 0) ? 'free' : 'paid',
        enabled: true,
      })
      toast.show(isEdit ? `已更新「${trimmedName}」配置` : `已添加「${trimmedName}」，可立即参与调度`)
      onSaved(updated)
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存失败，请检查地址、密钥与配置项')
    } finally {
      setBusy(false)
    }
  }

  return (
    <SideSheet
      title={isEdit ? `编辑模型供应商 · ${editing?.name}` : '添加模型供应商'}
      onClose={onClose}
    >
      <form className="stack" onSubmit={(e) => void submit(e)}>
        {!isEdit && (
          <div className="stack-sm">
            <div className="tiny muted">第一步：选一个常用厂家（已内置 {PRESETS.length - 1} 个海内外与本地模板，点选自动填好地址与协议）</div>

            <div className="provider-filter-bar">
              <div className="provider-cat-row" role="group" aria-label="按类别筛选厂家">
                {CATEGORY_TABS.map((tab) => (
                  <button
                    key={tab.key}
                    type="button"
                    className={`provider-model-chip${category === tab.key ? ' on' : ''}`}
                    aria-pressed={category === tab.key}
                    onClick={() => setCategory(tab.key)}
                  >
                    {tab.label}
                  </button>
                ))}
              </div>
              <div className="provider-search-wrap">
                <Search size={13} className="muted" aria-hidden />
                <input
                  className="input provider-search-input"
                  aria-label="筛选模型厂家"
                  placeholder="搜厂家或模型，如 通义 / Kimi / Claude / Perplexity…"
                  value={presetQuery}
                  onChange={(e) => setPresetQuery(e.target.value)}
                />
              </div>
            </div>

            <div className="provider-preset-grid provider-preset-scroll" role="group" aria-label="常用模型供应商模板">
              {filteredPresets.map((preset) => {
                const selected = preset.key === presetKey
                return (
                  <button
                    key={preset.key}
                    type="button"
                    className={`provider-preset-card${selected ? ' active' : ''}`}
                    aria-pressed={selected}
                    onClick={() => applyPreset(preset)}
                  >
                    <div className="spread" style={{ gap: 6 }}>
                      <strong className="small">{preset.label}</strong>
                      {selected ? (
                        <Check size={14} className="provider-preset-check" aria-hidden />
                      ) : preset.search ? (
                        <Tag tone="info">联网</Tag>
                      ) : preset.local ? (
                        <Server size={13} className="muted" aria-hidden />
                      ) : (
                        <Globe size={13} className="muted" aria-hidden />
                      )}
                    </div>
                    <span className="tiny muted">{preset.desc}</span>
                  </button>
                )
              })}
              {filteredPresets.length === 0 && (
                <div className="tiny muted" style={{ gridColumn: '1 / -1', padding: '8px 4px' }}>
                  没找到匹配的预设，可清空搜索词或选「自定义兼容」。
                </div>
              )}
            </div>
          </div>
        )}

        <div className="stack-sm">
          <div className="tiny muted">{isEdit ? '修改连接与模型参数' : '第二步：填上密钥与模型名即可保存'}</div>

          <label className="field">
            <span className="small">显示名称</span>
            <input
              className="input"
              aria-label="供应商显示名称"
              placeholder="例如 DeepSeek、阿里通义千问、本地 Ollama"
              value={name}
              onChange={(e) => setName(e.target.value)}
              required
              disabled={busy}
            />
          </label>

          <label className="field">
            <span className="small">模型名</span>
            <input
              className="input"
              aria-label="供应商模型名"
              placeholder="例如 deepseek-chat / qwen-plus / sonar-pro"
              value={model}
              onChange={(e) => setModel(e.target.value)}
              required
              disabled={busy}
            />
          </label>

          {activePreset && activePreset.models.length > 0 && (
            <div className="row" style={{ gap: 6, flexWrap: 'wrap' }} aria-label="推荐模型快捷填充">
              {activePreset.models.map((m) => (
                <button
                  key={m}
                  type="button"
                  className={`provider-model-chip${model === m ? ' on' : ''}`}
                  onClick={() => {
                    setModel(m)
                    if (m.includes('search') || m.includes('sonar') || m.endsWith(':online')) setSearchCapable(true)
                  }}
                >
                  {m}
                </button>
              ))}
            </div>
          )}

          {usingOpenRouter && (
            <div className="stack-sm">
              <div className="spread" style={{ gap: 6 }}>
                <span className="tiny muted">OpenRouter 支持 475+ 全球实时模型（自动带入美元原价、视觉与联网标记）</span>
                <button type="button" className="link-btn tiny" onClick={() => setOrPickerOpen((v) => !v)}>
                  {orPickerOpen ? '收起实时目录' : '搜索全部 OpenRouter 模型'}
                </button>
              </div>
              {orPickerOpen && (
                <div className="stack-sm" style={{ padding: 8, border: '1px solid var(--sep)', borderRadius: 'var(--r)', background: 'var(--elevated-2)' }}>
                  <input
                    className="input"
                    aria-label="在抽屉中搜索 OpenRouter 模型"
                    placeholder="搜索如 claude / gemini / qwen / deepseek / :free / :online…"
                    value={orSearch}
                    onChange={(e) => setOrSearch(e.target.value)}
                  />
                  {orLoading ? (
                    <div className="tiny muted row" style={{ gap: 6 }}>
                      <Spinner /> 正在搜索…
                    </div>
                  ) : (
                    <div className="provider-preset-scroll stack-sm" style={{ gap: 5, maxHeight: 180 }}>
                      {orItems.map((it) => (
                        <button
                          key={it.id}
                          type="button"
                          className={`provider-preset-card${model === it.id ? ' active' : ''}`}
                          onClick={() => {
                            setModel(it.id)
                            if (!isEdit) setName(`OR · ${it.name.replace(/^[^:]+:\s*/, '').slice(0, 48)}`)
                            setVision(Boolean(it.vision))
                            setSearchCapable(Boolean(it.search))
                            if (it.tier === 'fast' || it.tier === 'balanced' || it.tier === 'reasoning') setTier(it.tier)
                            setIsFree(it.free)
                            setInputPrice(String(it.free ? 0 : it.input_usd_per_million))
                            setOutputPrice(String(it.free ? 0 : it.output_usd_per_million))
                            setOrPickerOpen(false)
                          }}
                        >
                          <div className="spread" style={{ gap: 6 }}>
                            <strong className="tiny">{it.id}</strong>
                            <span className="tiny muted">
                              {it.free ? '免费' : `$${it.input_usd_per_million}/$${it.output_usd_per_million}`}
                            </span>
                          </div>
                        </button>
                      ))}
                    </div>
                  )}
                </div>
              )}
            </div>
          )}

          <label className="field">
            <span className="small row" style={{ gap: 5 }}>
              <KeyRound size={13} aria-hidden />
              <span>API Key</span>
              {local ? (
                <Tag tone="success">本地免填</Tag>
              ) : canInheritOpenRouterKey ? (
                <Tag tone="success">已自动关联 OpenRouter 主密钥，可留空</Tag>
              ) : isEdit ? (
                <span className="tiny muted">（留空保留当前密钥）</span>
              ) : null}
            </span>
            <input
              className="input"
              aria-label="供应商 API Key"
              type="password"
              autoComplete="new-password"
              placeholder={
                local
                  ? '本地模型可留空'
                  : canInheritOpenRouterKey
                    ? '留空自动复用 OpenRouter 主密钥，也可单独覆盖'
                    : isEdit
                      ? '留空保留原密钥，改地址时需重填'
                      : usingOpenRouter
                        ? 'sk-or-v1-...'
                        : 'sk-...'
              }
              value={apiKey}
              onChange={(e) => setApiKey(e.target.value)}
              disabled={busy}
            />
          </label>

          <label className="field">
            <span className="small">接口地址（Base URL）</span>
            <input
              className="input"
              aria-label="供应商接口地址"
              type="url"
              placeholder="https://api.deepseek.com/v1"
              value={baseURL}
              onChange={(e) => handleBaseURLChange(e.target.value)}
              required
              disabled={busy}
            />
          </label>

          <label className="field">
            <span className="small row" style={{ gap: 5 }}>
              <Cpu size={13} aria-hidden />
              <span>默认能力档位（用于自动调度）</span>
            </span>
            <select
              className="input"
              aria-label="供应商能力档位"
              value={tier}
              onChange={(e) => setTier(e.target.value as 'local' | 'fast' | 'balanced' | 'reasoning')}
              disabled={busy}
            >
              <option value="local">本地零费 (local) — 后台整理与隐私优先</option>
              <option value="fast">轻量高速 (fast) — 便宜快速、适合高频整理</option>
              <option value="balanced">均衡主力 (balanced) — 日常秘书与通用任务</option>
              <option value="reasoning">深度推理 (reasoning) — 复杂方案与副手深度执行</option>
            </select>
          </label>
        </div>

        <div className="sheet">
          <Fold
            title="高级选项（协议、参考单价、标识 ID 与能力标签）"
            summary={`${protocol} · ${isFree ? '免费' : `$${inputPrice}/$${outputPrice} /1M`} · ID: ${resolvedId || '自动生成'}`}
            defaultOpen={presetKey === 'custom' || isEdit}
          >
            <div className="stack-sm" style={{ paddingTop: 4 }}>
              <div className="hub-form-grid">
                <label className="field">
                  <span className="tiny muted">接口协议</span>
                  <select
                    className="input"
                    aria-label="供应商接口协议"
                    value={protocol}
                    onChange={(e) => setProtocol(e.target.value as 'openai' | 'responses' | 'anthropic')}
                    disabled={busy}
                  >
                    <option value="openai">OpenAI Chat Completions</option>
                    <option value="responses">OpenAI Responses</option>
                    <option value="anthropic">Anthropic Messages</option>
                  </select>
                </label>

                <label className="field">
                  <span className="tiny muted">内部标识 ID（自动生成）</span>
                  <input
                    className="input"
                    aria-label="供应商标识 ID"
                    value={idTouched || isEdit ? (isEdit ? editing!.id : customId) : resolvedId}
                    onChange={(e) => {
                      setIdTouched(true)
                      setCustomId(e.target.value)
                    }}
                    disabled={busy || isEdit}
                  />
                </label>
              </div>

              <div className="row" style={{ gap: 10, alignItems: 'flex-end', flexWrap: 'wrap' }}>
                <label className="field grow">
                  <span className="tiny muted">输入预算单价 ($ / 1M token)</span>
                  <input
                    className="input"
                    aria-label="供应商输入单价"
                    type="number"
                    min={0}
                    step="any"
                    value={isFree ? '0' : inputPrice}
                    onChange={(e) => setInputPrice(e.target.value)}
                    disabled={busy || isFree}
                  />
                </label>
                <label className="field grow">
                  <span className="tiny muted">输出预算单价 ($ / 1M token)</span>
                  <input
                    className="input"
                    aria-label="供应商输出单价"
                    type="number"
                    min={0}
                    step="any"
                    value={isFree ? '0' : outputPrice}
                    onChange={(e) => setOutputPrice(e.target.value)}
                    disabled={busy || isFree}
                  />
                </label>
              </div>

              <div className="row" style={{ gap: 14, flexWrap: 'wrap', paddingTop: 4 }}>
                <label className="hub-check-inline">
                  <input
                    type="checkbox"
                    checked={isFree}
                    onChange={(e) => {
                      setIsFree(e.target.checked)
                      if (e.target.checked) {
                        setInputPrice('0')
                        setOutputPrice('0')
                      }
                    }}
                    disabled={busy}
                  />
                  <span className="small">免费 / 不计入预算</span>
                </label>
                <label className="hub-check-inline">
                  <input
                    type="checkbox"
                    checked={local}
                    onChange={(e) => {
                      setLocal(e.target.checked)
                      if (e.target.checked) {
                        setTier('local')
                        setIsFree(true)
                        setInputPrice('0')
                        setOutputPrice('0')
                      }
                    }}
                    disabled={busy}
                  />
                  <span className="small">本地私有模型</span>
                </label>
                <label className="hub-check-inline">
                  <input type="checkbox" checked={searchCapable} onChange={(e) => setSearchCapable(e.target.checked)} disabled={busy} />
                  <span className="small">支持联网搜索 (Search)</span>
                </label>
                <label className="hub-check-inline">
                  <input type="checkbox" checked={vision} onChange={(e) => setVision(e.target.checked)} disabled={busy} />
                  <span className="small">支持识图 (Vision)</span>
                </label>
                <label className="hub-check-inline">
                  <input type="checkbox" checked={uncensored} onChange={(e) => setUncensored(e.target.checked)} disabled={busy} />
                  <span className="small">隐私 / 无审查对话</span>
                </label>
              </div>
            </div>
          </Fold>
        </div>

        {error && (
          <p className="form-error" role="alert">
            {error}
          </p>
        )}

        <div className="row" style={{ gap: 8, justifyContent: 'flex-end' }}>
          <Button type="button" variant="quiet" onClick={onClose} disabled={busy}>
            取消
          </Button>
          <Button type="submit" variant="primary" disabled={busy}>
            <Sparkles size={14} /> {busy ? '正在保存…' : isEdit ? '保存修改' : '保存并加入模型池'}
          </Button>
        </div>
      </form>
    </SideSheet>
  )
}
