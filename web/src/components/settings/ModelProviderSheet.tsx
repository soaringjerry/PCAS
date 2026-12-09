import { useMemo, useState } from 'react'
import { Check, Cpu, Globe, KeyRound, Server, Sparkles } from 'lucide-react'
import type { PoolProviderView, PoolStatus } from '../../domain/inputs'
import { api } from '../../store/api'
import { useToast } from '../../store/toast'
import { SideSheet } from '../Overlay'
import { Button, Fold, Tag } from '../ui'

interface ProviderPreset {
  key: string
  label: string
  desc: string
  name: string
  protocol: 'openai' | 'responses' | 'anthropic'
  baseURL: string
  models: string[]
  tier: 'local' | 'fast' | 'balanced' | 'reasoning'
  local: boolean
  vision: boolean
  uncensored?: boolean
  inputPrice: number
  outputPrice: number
  free?: boolean
}

const PRESETS: ProviderPreset[] = [
  {
    key: 'deepseek',
    label: 'DeepSeek',
    desc: '高性价比主力 / 推理',
    name: 'DeepSeek',
    protocol: 'openai',
    baseURL: 'https://api.deepseek.com/v1',
    models: ['deepseek-chat', 'deepseek-reasoner'],
    tier: 'balanced',
    local: false,
    vision: false,
    inputPrice: 2,
    outputPrice: 8,
  },
  {
    key: 'openai',
    label: 'OpenAI',
    desc: 'GPT-4.1 / o4 系列',
    name: 'OpenAI',
    protocol: 'openai',
    baseURL: 'https://api.openai.com/v1',
    models: ['gpt-4.1', 'gpt-4.1-mini', 'o4-mini'],
    tier: 'balanced',
    local: false,
    vision: true,
    inputPrice: 14,
    outputPrice: 56,
  },
  {
    key: 'anthropic',
    label: 'Claude',
    desc: 'Anthropic 官方接口',
    name: 'Anthropic Claude',
    protocol: 'anthropic',
    baseURL: 'https://api.anthropic.com/v1',
    models: ['claude-sonnet-4-20250514', 'claude-opus-4-20250514', 'claude-3-5-haiku-20241022'],
    tier: 'reasoning',
    local: false,
    vision: true,
    inputPrice: 22,
    outputPrice: 110,
  },
  {
    key: 'gemini',
    label: 'Gemini',
    desc: 'Google 兼容接口',
    name: 'Google Gemini',
    protocol: 'openai',
    baseURL: 'https://generativelanguage.googleapis.com/v1beta/openai',
    models: ['gemini-2.5-flash', 'gemini-2.5-pro'],
    tier: 'fast',
    local: false,
    vision: true,
    inputPrice: 2,
    outputPrice: 18,
  },
  {
    key: 'openrouter',
    label: 'OpenRouter',
    desc: '一站式聚合多家模型',
    name: 'OpenRouter',
    protocol: 'openai',
    baseURL: 'https://openrouter.ai/api/v1',
    models: ['openai/gpt-4.1-mini', 'anthropic/claude-sonnet-4', 'google/gemini-2.5-flash'],
    tier: 'balanced',
    local: false,
    vision: true,
    inputPrice: 3,
    outputPrice: 12,
  },
  {
    key: 'siliconflow',
    label: '硅基流动',
    desc: '国内直连开源模型',
    name: '硅基流动',
    protocol: 'openai',
    baseURL: 'https://api.siliconflow.cn/v1',
    models: ['Qwen/Qwen2.5-72B-Instruct', 'deepseek-ai/DeepSeek-V3', 'deepseek-ai/DeepSeek-R1'],
    tier: 'fast',
    local: false,
    vision: false,
    inputPrice: 4,
    outputPrice: 4,
  },
  {
    key: 'ollama',
    label: '本地 Ollama',
    desc: '本地零费 · 隐私优先',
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
    key: 'custom',
    label: '自定义兼容',
    desc: '中转站 / 自建服务',
    name: '',
    protocol: 'openai',
    baseURL: '',
    models: [],
    tier: 'balanced',
    local: false,
    vision: false,
    inputPrice: 2,
    outputPrice: 8,
  },
]

const RESERVED_IDS = new Set(['manual', 'auto', 'chatgpt', 'chatgpt-direct', 'openai-api', 'openai-embedding'])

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
  onSaved,
  onClose,
}: {
  editing: PoolProviderView | null
  existingIds: string[]
  onSaved: (updated: PoolStatus) => void
  onClose: () => void
}) {
  const toast = useToast()
  const isEdit = Boolean(editing)
  const existingSet = useMemo(() => new Set(existingIds.map((x) => x.toLowerCase())), [existingIds])

  const initialPreset = PRESETS[0]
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
  const [uncensored, setUncensored] = useState(editing ? editing.uncensored : Boolean(initialPreset.uncensored))
  const [isFree, setIsFree] = useState(editing ? editing.cost_mode === 'free' : Boolean(initialPreset.free))
  const [inputPrice, setInputPrice] = useState(String(editing ? editing.input_cny_per_million : initialPreset.inputPrice))
  const [outputPrice, setOutputPrice] = useState(String(editing ? editing.output_cny_per_million : initialPreset.outputPrice))
  const [customId, setCustomId] = useState(editing?.id ?? '')
  const [idTouched, setIdTouched] = useState(isEdit)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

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
    if (!local && !trimmedKey && (!isEdit || urlChangedOnEdit)) {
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
        input_cny_per_million: inNum,
        output_cny_per_million: outNum,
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
            <div className="tiny muted">第一步：选一个常用供应商（自动填好地址、协议与参考单价）</div>
            <div className="provider-preset-grid" role="group" aria-label="常用模型供应商模板">
              {PRESETS.map((preset) => {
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
              placeholder="例如 DeepSeek、公司中转站、本地 Ollama"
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
              placeholder="例如 deepseek-chat / gpt-4.1 / qwen2.5:14b"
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
                  onClick={() => setModel(m)}
                >
                  {m}
                </button>
              ))}
            </div>
          )}

          <label className="field">
            <span className="small row" style={{ gap: 5 }}>
              <KeyRound size={13} aria-hidden />
              <span>API Key</span>
              {local ? (
                <Tag tone="success">本地免填</Tag>
              ) : isEdit ? (
                <span className="tiny muted">（留空保留当前密钥）</span>
              ) : null}
            </span>
            <input
              className="input"
              aria-label="供应商 API Key"
              type="password"
              autoComplete="new-password"
              placeholder={local ? '本地 Ollama 可留空' : isEdit ? '留空保留原密钥，改地址时需重填' : 'sk-...'}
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
            summary={`${protocol} · ${isFree ? '免费' : `¥${inputPrice}/¥${outputPrice} /1M`} · ID: ${resolvedId || '自动生成'}`}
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
                  <span className="tiny muted">输入预算单价 (¥ / 1M token)</span>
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
                  <span className="tiny muted">输出预算单价 (¥ / 1M token)</span>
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
