import { useEffect, useMemo, useState } from 'react'
import { Cpu, KeyRound, Sparkles } from 'lucide-react'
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
import { type PresetCategory, type ProviderPreset, PRESETS } from './providerPresets'
import { RESERVED_IDS, isOpenRouterHost, slugifyId, buildUniqueId, looksLocalHost } from './providerIds'
import { ProviderPresetPicker } from './ProviderPresetPicker'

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
          <ProviderPresetPicker
            category={category}
            setCategory={setCategory}
            presetQuery={presetQuery}
            setPresetQuery={setPresetQuery}
            presetKey={presetKey}
            applyPreset={applyPreset}
          />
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
