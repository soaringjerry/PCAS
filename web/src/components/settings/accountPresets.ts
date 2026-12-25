export interface AccountPreset {
  key: string
  name: string
  badge: string
  desc: string
  kind: 'openai_compat' | 'anthropic' | 'gemini' | 'openrouter' | 'local'
  defaultProtocol: 'openai' | 'responses' | 'anthropic' | 'gemini'
  baseURL: string
  local: boolean
  defaultTrustTier: 'local' | 'trusted_cloud' | 'restricted'
  suggestedModels?: Array<{
    id: string
    name: string
    modality: 'chat' | 'embedding' | 'transcription' | 'decision'
    protocol?: string
    tier?: 'fast' | 'balanced' | 'reasoning' | 'local'
    vision?: boolean
    free?: boolean
    inputPrice?: number
    outputPrice?: number
    audioPrice?: number
    dimensions?: number
  }>
}

export const ACCOUNT_PRESETS: AccountPreset[] = [
  {
    key: 'google-gemini',
    name: 'Google Gemini',
    badge: '多模态 + 3072 向量',
    desc: '一把 Key 同时跑 Gemini 对话与 3072 维多模态向量',
    kind: 'gemini',
    defaultProtocol: 'gemini',
    baseURL: 'https://generativelanguage.googleapis.com/v1beta',
    local: false,
    defaultTrustTier: 'trusted_cloud',
    suggestedModels: [
      { id: 'gemini-embedding-2-preview', name: 'Gemini Embedding 2（3072 维）', modality: 'embedding', protocol: 'gemini', inputPrice: 0.15, dimensions: 3072 },
      { id: 'gemini-2.5-flash', name: 'Gemini 2.5 Flash', modality: 'chat', protocol: 'openai', tier: 'fast', vision: true, inputPrice: 0.15, outputPrice: 0.6 },
      { id: 'gemini-2.5-pro', name: 'Gemini 2.5 Pro', modality: 'chat', protocol: 'openai', tier: 'reasoning', vision: true, inputPrice: 1.25, outputPrice: 10 },
    ],
  },
  {
    key: 'openai',
    name: 'OpenAI 官方',
    badge: '对话 · 向量 · 语音',
    desc: 'OpenAI API（GPT、Embedding、Whisper）',
    kind: 'openai_compat',
    defaultProtocol: 'responses',
    baseURL: 'https://api.openai.com/v1',
    local: false,
    defaultTrustTier: 'trusted_cloud',
    suggestedModels: [
      { id: 'gpt-5.4-mini', name: 'GPT-5.4 Mini', modality: 'chat', protocol: 'responses', tier: 'fast', vision: true, inputPrice: 0.25, outputPrice: 2 },
      { id: 'text-embedding-3-small', name: 'OpenAI Embedding 3 Small', modality: 'embedding', protocol: 'openai', inputPrice: 0.02 },
      { id: 'gpt-4o-mini-transcribe', name: 'GPT-4o Mini Transcribe', modality: 'transcription', protocol: 'openai', audioPrice: 0.003 },
    ],
  },
  {
    key: 'anthropic',
    name: 'Anthropic 官方',
    badge: '原生缓存',
    desc: 'Claude 原生 Messages 接口，支持自动 Prompt 缓存',
    kind: 'anthropic',
    defaultProtocol: 'anthropic',
    baseURL: 'https://api.anthropic.com',
    local: false,
    defaultTrustTier: 'trusted_cloud',
    suggestedModels: [
      { id: 'claude-sonnet-4-5', name: 'Claude Sonnet 4.5', modality: 'chat', protocol: 'anthropic', tier: 'balanced', vision: true, inputPrice: 3, outputPrice: 15 },
      { id: 'claude-haiku-4-5', name: 'Claude Haiku 4.5', modality: 'chat', protocol: 'anthropic', tier: 'fast', vision: true, inputPrice: 0.8, outputPrice: 4 },
    ],
  },
  {
    key: 'relay-aggregator',
    name: '聚合中转站（OneAPI / NewAPI）',
    badge: '自定义聚合',
    desc: '任意 OpenAI 兼容聚合站，自动拉取 /models 清单',
    kind: 'openai_compat',
    defaultProtocol: 'openai',
    baseURL: 'https://your-relay.example.com/v1',
    local: false,
    defaultTrustTier: 'restricted',
  },
  {
    key: 'siliconflow',
    name: '硅基流动 SiliconFlow',
    badge: '国内全模态',
    desc: 'DeepSeek / Qwen / BGE-M3 向量 / SenseVoice 免费语音',
    kind: 'openai_compat',
    defaultProtocol: 'openai',
    baseURL: 'https://api.siliconflow.cn/v1',
    local: false,
    defaultTrustTier: 'trusted_cloud',
    suggestedModels: [
      { id: 'deepseek-ai/DeepSeek-V3', name: 'DeepSeek V3', modality: 'chat', protocol: 'openai', tier: 'balanced', inputPrice: 0.27, outputPrice: 1.1 },
      { id: 'BAAI/bge-m3', name: 'BGE-M3 向量', modality: 'embedding', protocol: 'openai', inputPrice: 0.01 },
      { id: 'FunAudioLLM/SenseVoiceSmall', name: 'SenseVoiceSmall 语音', modality: 'transcription', protocol: 'openai', free: true, audioPrice: 0 },
    ],
  },
  {
    key: 'deepseek',
    name: 'DeepSeek 官方',
    badge: '高性价比',
    desc: 'DeepSeek Chat / Reasoner',
    kind: 'openai_compat',
    defaultProtocol: 'openai',
    baseURL: 'https://api.deepseek.com/v1',
    local: false,
    defaultTrustTier: 'trusted_cloud',
    suggestedModels: [
      { id: 'deepseek-chat', name: 'DeepSeek Chat', modality: 'chat', protocol: 'openai', tier: 'balanced', inputPrice: 0.28, outputPrice: 0.42 },
      { id: 'deepseek-reasoner', name: 'DeepSeek Reasoner', modality: 'chat', protocol: 'openai', tier: 'reasoning', inputPrice: 0.55, outputPrice: 2.19 },
    ],
  },
  {
    key: 'dashscope',
    name: '阿里百炼 DashScope',
    badge: '国内直连',
    desc: '通义千问 Qwen 对话与 Embedding',
    kind: 'openai_compat',
    defaultProtocol: 'openai',
    baseURL: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
    local: false,
    defaultTrustTier: 'trusted_cloud',
    suggestedModels: [
      { id: 'qwen-plus', name: 'Qwen Plus', modality: 'chat', protocol: 'openai', tier: 'balanced', inputPrice: 0.12, outputPrice: 0.35 },
      { id: 'text-embedding-v3', name: '百炼 Embedding v3', modality: 'embedding', protocol: 'openai', inputPrice: 0.1 },
    ],
  },
  {
    key: 'groq',
    name: 'Groq',
    badge: '极速语音/推理',
    desc: '超低延迟 Whisper 语音与开源模型推理',
    kind: 'openai_compat',
    defaultProtocol: 'openai',
    baseURL: 'https://api.groq.com/openai/v1',
    local: false,
    defaultTrustTier: 'trusted_cloud',
    suggestedModels: [
      { id: 'whisper-large-v3-turbo', name: 'Groq Whisper V3 Turbo', modality: 'transcription', protocol: 'openai', audioPrice: 0.0007 },
    ],
  },
  {
    key: 'ollama',
    name: '本地 Ollama',
    badge: '本地最高信任',
    desc: '本机/局域网模型，支持自动发现本地对话与向量模型，保险箱数据可用',
    kind: 'local',
    defaultProtocol: 'openai',
    baseURL: 'http://127.0.0.1:11434/v1',
    local: true,
    defaultTrustTier: 'local',
    suggestedModels: [
      { id: 'qwen3:14b', name: '本地 Qwen3 14B', modality: 'chat', protocol: 'openai', tier: 'local', free: true, inputPrice: 0, outputPrice: 0 },
      { id: 'bge-m3', name: '本地 BGE-M3 向量', modality: 'embedding', protocol: 'openai', free: true, inputPrice: 0 },
    ],
  },
  {
    key: 'local-whisper',
    name: '本地 Whisper / vLLM',
    badge: '本地最高信任',
    desc: '本机 faster-whisper / speaches / vLLM 兼容服务，免 Key 免费',
    kind: 'local',
    defaultProtocol: 'openai',
    baseURL: 'http://127.0.0.1:8000/v1',
    local: true,
    defaultTrustTier: 'local',
    suggestedModels: [
      { id: 'Systran/faster-whisper-small', name: '本地 Whisper Small', modality: 'transcription', protocol: 'openai', free: true, audioPrice: 0 },
    ],
  },
]

export const ACCOUNT_KIND_LABELS: Record<string, string> = {
  codex: '订阅通道',
  siwc: '官方授权',
  openrouter: '聚合商',
  openai_compat: 'API / 聚合',
  anthropic: 'Anthropic',
  gemini: 'Google Gemini',
  local: '本地服务',
}

export const MODALITY_LABELS: Record<string, string> = {
  chat: '对话',
  embedding: '向量',
  transcription: '语音',
  decision: '快筛',
}

export const TRUST_TIER_LABELS: Record<string, string> = {
  local: '本地最高信任',
  trusted_cloud: '云端主力',
  restricted: '受限外部',
}
