import { useEffect, useMemo, useState } from 'react'
import { KeyRound, Plus, RefreshCw, Search, Sparkles } from 'lucide-react'
import {
  providerInputPrice,
  providerOutputPrice,
  type AccountModelsResult,
  type AccountView,
  type DiscoveredModel,
  type ModelModality,
  type PoolProviderView,
  type PoolStatus,
} from '../../domain/inputs'
import { api } from '../../store/api'
import { useToast } from '../../store/toast'
import { SideSheet } from '../Overlay'
import { Button, Fold, Spinner, Tag } from '../ui'
import { ACCOUNT_KIND_LABELS, MODALITY_LABELS } from './accountPresets'
import { RESERVED_IDS, buildUniqueId, isOpenRouterHost, looksLocalHost, slugifyId } from './providerIds'
import { PRESETS, type PresetCategory, type ProviderPreset } from './providerPresets'
import { ProviderPresetPicker } from './ProviderPresetPicker'

const MODALITY_OPTIONS: Array<{ key: ModelModality; label: string }> = [
  { key: 'chat', label: '对话 / 思考' },
  { key: 'embedding', label: '记忆向量' },
  { key: 'transcription', label: '语音识别' },
  { key: 'decision', label: '证据快筛' },
]

export function ModelProviderSheet({
  editing,
  accounts = [],
  initialAccountId,
  initialModality,
  existingIds,
  openRouterKeyAvailable = false,
  onOpenAddAccount,
  onSaved,
  onClose,
}: {
  editing: PoolProviderView | null
  accounts?: AccountView[]
  initialAccountId?: string
  initialModality?: ModelModality
  existingIds: string[]
  openRouterKeyAvailable?: boolean
  onOpenAddAccount?: () => void
  onSaved: (updated: PoolStatus) => void
  onClose: () => void
}) {
  const toast = useToast()
  const isEdit = Boolean(editing)
  const isBuiltInSubEdit = isEdit && (editing?.id === 'chatgpt' || editing?.id === 'chatgpt-direct')
  const existingSet = useMemo(() => new Set(existingIds.map((x) => x.toLowerCase())), [existingIds])

  const initialAcc = editing?.account_id
    ? editing.account_id
    : editing?.protocol === 'codex'
      ? 'codex'
      : editing?.protocol === 'siwc'
        ? 'siwc'
        : initialAccountId
          ? initialAccountId
          : isEdit
            ? ''
            : (accounts.find((a) => a.available)?.id ?? accounts[0]?.id ?? '')

  const [accountId, setAccountId] = useState<string>(initialAcc)
  const selectedAccount = useMemo(
    () => accounts.find((a) => a.id === accountId) ?? null,
    [accounts, accountId],
  )
  const isSubscriptionAccount = selectedAccount?.kind === 'codex' || selectedAccount?.kind === 'siwc'

  const [modality, setModality] = useState<ModelModality>(
    (editing?.modality === 'embedding' || editing?.modality === 'transcription' || editing?.modality === 'decision'
      ? editing.modality
      : initialModality ?? 'chat') as ModelModality,
  )

  // Standalone / legacy preset fallback when user picks "独立配置（不绑定供应商）"
  const initialPreset = PRESETS[0]
  const [category, setCategory] = useState<PresetCategory>('all')
  const [presetQuery, setPresetQuery] = useState('')
  const [presetKey, setPresetKey] = useState<string>(isEdit ? 'custom' : initialPreset.key)

  const [name, setName] = useState(editing?.name ?? '')
  const [model, setModel] = useState(editing?.model ?? '')
  const [baseURL, setBaseURL] = useState(editing?.base_url ?? (initialAcc ? '' : initialPreset.baseURL))
  const [apiKey, setApiKey] = useState('')
  const [protocol, setProtocol] = useState<string>(
    editing?.protocol ?? (selectedAccount?.default_protocol || 'openai'),
  )
  const [tier, setTier] = useState<'local' | 'fast' | 'balanced' | 'reasoning'>(
    (editing?.tier === 'local' || editing?.tier === 'fast' || editing?.tier === 'reasoning'
      ? editing.tier
      : selectedAccount?.local
        ? 'local'
        : 'balanced') as 'local' | 'fast' | 'balanced' | 'reasoning',
  )
  const [local, setLocal] = useState(editing ? editing.local : Boolean(selectedAccount?.local))
  const [vision, setVision] = useState(editing ? editing.vision : true)
  const [searchCapable, setSearchCapable] = useState(editing ? editing.search : false)
  const [uncensored, setUncensored] = useState(editing ? editing.uncensored : false)
  const [isFree, setIsFree] = useState(
    editing ? editing.cost_mode === 'free' : Boolean(selectedAccount?.local),
  )
  const [inputPrice, setInputPrice] = useState(
    String(editing ? providerInputPrice(editing) : modality === 'embedding' ? 0.02 : modality === 'decision' ? 0.042 : 0.25),
  )
  const [outputPrice, setOutputPrice] = useState(String(editing ? providerOutputPrice(editing) : 1))
  const [audioPrice, setAudioPrice] = useState(String(editing?.audio_usd_per_minute ?? 0.0015))
  const [language, setLanguage] = useState(editing?.language ?? '')
  const [dimensions, setDimensions] = useState(editing?.dimensions ?? 0)
  const [enabled, setEnabled] = useState(editing ? editing.enabled : true)
  const [customId, setCustomId] = useState(editing?.id ?? '')
  const [idTouched, setIdTouched] = useState(isEdit)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  // Live model discovery for the chosen Tier-3 account
  const [discQuery, setDiscQuery] = useState('')
  const [discOnlyFree, setDiscOnlyFree] = useState(false)
  const [discLoading, setDiscLoading] = useState(false)
  const [discResult, setDiscResult] = useState<AccountModelsResult | null>(null)
  const [discTick, setDiscTick] = useState(0)

  const effectiveModality: ModelModality = isSubscriptionAccount ? 'chat' : modality

  useEffect(() => {
    if (!accountId || !selectedAccount?.supports_discovery) {
      return
    }
    let alive = true
    const timer = window.setTimeout(() => {
      setDiscLoading(true)
      const qs = new URLSearchParams({ modality: effectiveModality, limit: '50' })
      if (discQuery.trim()) qs.set('q', discQuery.trim())
      api<AccountModelsResult>(`/v1/models/accounts/${encodeURIComponent(accountId)}/models?${qs.toString()}`)
        .then((res) => {
          if (alive) setDiscResult(res)
        })
        .catch(() => {
          if (alive) setDiscResult({ account_id: accountId, source: 'curated', warning: '暂未拉取到远端列表，可直接手动输入模型 ID', models: [] })
        })
        .finally(() => {
          if (alive) setDiscLoading(false)
        })
    }, 160)
    return () => {
      alive = false
      window.clearTimeout(timer)
    }
  }, [accountId, selectedAccount?.supports_discovery, effectiveModality, discQuery, discTick])

  const selectAccount = (nextAccId: string) => {
    setAccountId(nextAccId)
    setError('')
    const acc = accounts.find((a) => a.id === nextAccId)
    if (!acc) {
      setBaseURL(initialPreset.baseURL)
      setProtocol(initialPreset.protocol)
      setLocal(initialPreset.local)
      return
    }
    setLocal(acc.local)
    setBaseURL('')
    if (acc.kind === 'codex' || acc.kind === 'siwc') {
      setModality('chat')
      setProtocol(acc.kind)
      setIsFree(false)
      setVision(true)
    } else if (acc.kind === 'gemini' && effectiveModality === 'embedding') {
      setProtocol('gemini')
    } else if (effectiveModality === 'decision') {
      setProtocol('openrouter_decisions')
    } else {
      setProtocol(acc.default_protocol === 'gemini' ? 'openai' : acc.default_protocol || 'openai')
    }
    if (acc.local) {
      setTier('local')
      setIsFree(true)
      setInputPrice('0')
      setOutputPrice('0')
      setAudioPrice('0')
    }
  }

  const pickDiscovered = (item: DiscoveredModel) => {
    setModel(item.id)
    if (!isEdit || !name.trim()) {
      const shortName = item.name.replace(/^[^:]+:\s*/, '').slice(0, 56) || item.id
      const prefix = selectedAccount ? `${selectedAccount.name} · ` : ''
      setName(`${prefix}${shortName}`.slice(0, 72))
    }
    if (item.protocol) setProtocol(item.protocol)
    else if (selectedAccount?.kind === 'gemini' && effectiveModality === 'embedding') setProtocol('gemini')
    if (item.tier === 'local' || item.tier === 'fast' || item.tier === 'balanced' || item.tier === 'reasoning') {
      setTier(item.tier)
    }
    if (item.vision !== undefined) setVision(Boolean(item.vision))
    if (item.search !== undefined) setSearchCapable(Boolean(item.search))
    if (item.dimensions) setDimensions(item.dimensions)
    if (item.free || selectedAccount?.local) {
      setIsFree(true)
      setInputPrice('0')
      setOutputPrice('0')
      setAudioPrice('0')
    } else if (!isSubscriptionAccount) {
      setIsFree(false)
      if (item.input_usd_per_million) setInputPrice(String(item.input_usd_per_million))
      if (item.output_usd_per_million) setOutputPrice(String(item.output_usd_per_million))
      if (item.audio_usd_per_minute) setAudioPrice(String(item.audio_usd_per_minute))
    }
    if (!isEdit) setIdTouched(false)
  }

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

  const resolvedId = useMemo(() => {
    if (isEdit && editing) return editing.id
    if (idTouched) return slugifyId(customId)
    return buildUniqueId(accountId || presetKey, model, name, existingSet)
  }, [accountId, customId, editing, existingSet, idTouched, isEdit, model, name, presetKey])

  const activeDiscResult =
    accountId && selectedAccount?.supports_discovery && discResult?.account_id === accountId ? discResult : null

  const visibleDiscovered = useMemo(() => {
    const list = activeDiscResult?.models ?? []
    return discOnlyFree ? list.filter((m) => m.free) : list
  }, [activeDiscResult, discOnlyFree])

  const usingOpenRouter = !accountId && isOpenRouterHost(baseURL)
  const canInheritOpenRouterKey = usingOpenRouter && openRouterKeyAvailable

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    const trimmedModel = model.trim()
    const trimmedName = (name.trim() || `${selectedAccount?.name ? selectedAccount.name + ' · ' : ''}${trimmedModel}`).slice(0, 72)
    const trimmedURL = baseURL.trim().replace(/\/+$/, '')
    const trimmedKey = apiKey.trim()
    const id = resolvedId

    if (!trimmedModel) {
      setError('请从列表挑选或手动填写模型 ID')
      return
    }
    if (!accountId && !trimmedURL) {
      setError('请选择所属供应商，或在独立配置里填写接口地址')
      return
    }
    if (!id || (!isEdit && (existingSet.has(id) || RESERVED_IDS.has(id)))) {
      setError('模型标识冲突或无效，请在高级选项里修改标识')
      return
    }
    if (!accountId && !local && !trimmedKey && !canInheritOpenRouterKey && !(isEdit && editing?.key_configured && trimmedURL === editing.base_url)) {
      setError('请填写 API Key')
      return
    }

    const parsedIn = isSubscriptionAccount ? (editing?.input_usd_per_million ?? 0) : isFree ? 0 : Number(inputPrice)
    const parsedOut = isSubscriptionAccount
      ? (editing?.output_usd_per_million ?? 0)
      : isFree || effectiveModality !== 'chat'
        ? 0
        : Number(outputPrice)
    const parsedAudio = isFree || effectiveModality !== 'transcription' ? 0 : Number(audioPrice)
    if (Number.isNaN(parsedIn) || parsedIn < 0 || Number.isNaN(parsedOut) || parsedOut < 0 || Number.isNaN(parsedAudio) || parsedAudio < 0) {
      setError('单价不能为负数')
      return
    }

    const effectiveProtocol =
      isSubscriptionAccount
        ? selectedAccount!.kind
        : effectiveModality === 'decision'
          ? 'openrouter_decisions'
          : effectiveModality === 'transcription'
            ? 'openai'
            : protocol || 'openai'

    setBusy(true)
    try {
      const updated = await api<PoolStatus>('/v1/models/pool', {
        id,
        account_id: accountId || '',
        modality: effectiveModality,
        name: trimmedName,
        protocol: effectiveProtocol,
        base_url: accountId ? '' : trimmedURL,
        api_key: accountId ? '' : trimmedKey,
        model: trimmedModel,
        tier: effectiveModality === 'chat' ? (local ? 'local' : tier) : 'balanced',
        local,
        uncensored: effectiveModality === 'chat' ? uncensored : false,
        vision: effectiveModality === 'chat' ? vision : false,
        search: effectiveModality === 'chat' ? searchCapable : false,
        input_usd_per_million: parsedIn,
        output_usd_per_million: parsedOut,
        audio_usd_per_minute: parsedAudio,
        language: effectiveModality === 'transcription' ? language.trim() : '',
        dimensions: effectiveModality === 'embedding' ? dimensions : 0,
        cost_mode: isSubscriptionAccount ? 'subscription' : isFree || (local && parsedIn + parsedOut + parsedAudio === 0) ? 'free' : 'paid',
        enabled,
      })
      toast.show(isEdit ? `已更新模型「${trimmedName}」` : `已将「${trimmedName}」加入模型库`)
      onSaved(updated)
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存模型失败')
    } finally {
      setBusy(false)
    }
  }

  return (
    <SideSheet title={isEdit ? `编辑模型 · ${editing?.name}` : '添加模型到模型库'} onClose={onClose}>
      <form className="stack" onSubmit={(e) => void submit(e)}>
        {/* Step 1: Choose Tier-3 Supplier / Subscription */}
        <div className="stack-sm">
          <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
            <strong className="small">1. {isBuiltInSubEdit ? '所属订阅通道' : '选择所属供应商 / 订阅'}</strong>
            {onOpenAddAccount && !isEdit && (
              <button
                type="button"
                className="link-btn tiny"
                onClick={() => {
                  onClose()
                  onOpenAddAccount()
                }}
              >
                + 先接入新供应商
              </button>
            )}
          </div>
          {!isBuiltInSubEdit && (
            <div className="row" style={{ gap: 6, flexWrap: 'wrap' }} role="group" aria-label="选择所属供应商">
              {accounts.map((acc) => {
                const active = accountId === acc.id
                return (
                  <button
                    key={acc.id}
                    type="button"
                    className={`provider-model-chip${active ? ' on' : ''}`}
                    aria-pressed={active}
                    onClick={() => selectAccount(acc.id)}
                  >
                    {acc.name}
                    {!acc.available ? '（未连接）' : ''}
                  </button>
                )
              })}
              <button
                type="button"
                className={`provider-model-chip${accountId === '' ? ' on' : ''}`}
                aria-pressed={accountId === ''}
                onClick={() => selectAccount('')}
              >
                独立配置（自定义 Key）
              </button>
            </div>
          )}
          {selectedAccount ? (
            <div className="tiny muted">
              {isBuiltInSubEdit ? `${selectedAccount.name} · ` : ''}
              {ACCOUNT_KIND_LABELS[selectedAccount.kind] ?? selectedAccount.kind}
              {selectedAccount.base_url ? ` · ${selectedAccount.base_url}` : ''}
              {selectedAccount.available ? ' · 自动共享该供应商凭据，无需重填密钥' : ' · 提示：请确保已在第三级完成该供应商的连接'}
            </div>
          ) : (
            <div className="tiny muted">
              填好新厂家地址与 Key 后，保存时会自动收录到下方「第三级 · 供应商与订阅」仓库，后续添加同厂家模型自动共享密钥。
            </div>
          )}
        </div>

        {/* Step 2: Choose Modality */}
        {!isSubscriptionAccount && (
          <div className="stack-sm">
            <strong className="small">2. 选择模型用途（模态）</strong>
            <div className="row" style={{ gap: 6, flexWrap: 'wrap' }} role="group" aria-label="模型用途模态">
              {MODALITY_OPTIONS.map((opt) => {
                const active = effectiveModality === opt.key
                return (
                  <button
                    key={opt.key}
                    type="button"
                    className={`provider-model-chip${active ? ' on' : ''}`}
                    aria-pressed={active}
                    onClick={() => {
                      setModality(opt.key)
                      if (opt.key === 'embedding') {
                        setProtocol(selectedAccount?.kind === 'gemini' ? 'gemini' : 'openai')
                        if (!isFree) setInputPrice(selectedAccount?.kind === 'gemini' ? '0.15' : '0.02')
                      } else if (opt.key === 'transcription') {
                        setProtocol('openai')
                      } else if (opt.key === 'decision') {
                        setProtocol('openrouter_decisions')
                        if (!isFree) setInputPrice('0.042')
                      } else {
                        setProtocol(selectedAccount?.default_protocol === 'gemini' ? 'openai' : selectedAccount?.default_protocol || 'openai')
                      }
                    }}
                  >
                    {opt.label}
                  </button>
                )
              })}
            </div>
          </div>
        )}

        {/* Step 3: Live Model Picker from Selected Tier-3 Account */}
        {accountId && selectedAccount && (
          <div className="stack-sm" style={{ padding: 10, border: '1px solid var(--sep)', borderRadius: 'var(--r)', background: 'var(--elevated-2)' }}>
            <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
              <strong className="small">
                <Sparkles size={13} style={{ verticalAlign: '-2px', marginRight: 4 }} aria-hidden />
                从「{selectedAccount.name}」挑选{MODALITY_LABELS[effectiveModality]}模型
              </strong>
              <div className="row" style={{ gap: 6 }}>
                {selectedAccount.kind === 'openrouter' && (
                  <button
                    type="button"
                    className={`provider-model-chip${discOnlyFree ? ' on' : ''}`}
                    aria-pressed={discOnlyFree}
                    onClick={() => setDiscOnlyFree((v) => !v)}
                  >
                    仅看免费
                  </button>
                )}
                <Button type="button" size="sm" variant="quiet" onClick={() => setDiscTick((n) => n + 1)}>
                  <RefreshCw size={12} /> 刷新列表
                </Button>
              </div>
            </div>

            <div className="provider-search-wrap">
              <Search size={13} className="muted" aria-hidden />
              <input
                className="input provider-search-input"
                aria-label="搜索供应商模型列表"
                placeholder="搜模型名（如 gpt / claude / gemini / qwen / whisper / embed…）"
                value={discQuery}
                onChange={(e) => setDiscQuery(e.target.value)}
              />
            </div>

            {discLoading ? (
              <div className="tiny muted row" style={{ gap: 6, padding: 6 }}>
                <Spinner /> 正在拉取可用模型…
              </div>
            ) : (
              <>
                {activeDiscResult?.warning && <div className="tiny muted">{activeDiscResult.warning}</div>}
                {visibleDiscovered.length > 0 && (
                  <div className="stack-sm" style={{ gap: 5, maxHeight: 200, overflowY: 'auto' }}>
                    {visibleDiscovered.map((item) => {
                      const picked = model === item.id
                      return (
                        <button
                          key={`${item.modality}:${item.id}`}
                          type="button"
                          className={`provider-preset-card${picked ? ' active' : ''}`}
                          style={{ padding: '7px 10px' }}
                          onClick={() => pickDiscovered(item)}
                        >
                          <div className="spread" style={{ gap: 6 }}>
                            <code className="tiny" style={{ fontWeight: 600 }}>
                              {item.id}
                            </code>
                            <div className="row" style={{ gap: 4 }}>
                              {item.recommended && <Tag tone="info">推荐</Tag>}
                              {item.free && <Tag tone="success">免费</Tag>}
                              {item.dimensions ? <Tag tone="neutral">{item.dimensions}d</Tag> : null}
                            </div>
                          </div>
                          {item.name && item.name !== item.id && (
                            <span className="tiny muted">{item.name}</span>
                          )}
                        </button>
                      )
                    })}
                  </div>
                )}
              </>
            )}
          </div>
        )}

        {/* Standalone fallback preset picker (when not linked to a Tier-3 account) */}
        {!accountId && !isEdit && (
          <ProviderPresetPicker
            category={category}
            setCategory={setCategory}
            presetQuery={presetQuery}
            setPresetQuery={setPresetQuery}
            presetKey={presetKey}
            applyPreset={applyPreset}
          />
        )}

        {/* Step 4: Model Form Fields */}
        <div className="stack-sm conn-form">
          <div className="hub-form-grid">
            <label className="stack-sm small">
              模型 ID（可直接手填任意新模型）
              <input
                className="input"
                aria-label="模型名称"
                value={model}
                onChange={(e) => setModel(e.target.value)}
                placeholder={effectiveModality === 'embedding' ? '例如 gemini-embedding-2-preview' : effectiveModality === 'transcription' ? '例如 qwen/qwen-audio-3.1-asr-flash' : '例如 gpt-6.1-sol'}
                required
              />
            </label>
            <label className="stack-sm small">
              显示名称
              <input
                className="input"
                aria-label="模型显示名称"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="例如：Codex 轻量后台 / Gemini 3072 向量"
              />
            </label>
          </div>

          {!accountId && (
            <>
              <label className="stack-sm small">
                接口地址（Base URL）
                <input
                  className="input"
                  aria-label="接口地址"
                  type="url"
                  value={baseURL}
                  onChange={(e) => {
                    setBaseURL(e.target.value)
                    if (!isEdit && looksLocalHost(e.target.value)) {
                      setLocal(true)
                      setTier('local')
                      setIsFree(true)
                    }
                  }}
                  required
                />
              </label>
              <label className="stack-sm small">
                <span className="row" style={{ gap: 5 }}>
                  <KeyRound size={12} aria-hidden />
                  <span>API Key{canInheritOpenRouterKey ? '（可留空自动复用 OpenRouter 主密钥）' : ''}</span>
                </span>
                <input
                  className="input"
                  aria-label="API Key"
                  type="password"
                  autoComplete="new-password"
                  value={apiKey}
                  onChange={(e) => setApiKey(e.target.value)}
                  placeholder={isEdit && editing?.key_configured ? '留空保留原密钥' : canInheritOpenRouterKey ? '留空自动复用' : 'sk-...'}
                />
              </label>
            </>
          )}

          {effectiveModality === 'chat' && (
            <div className="hub-form-grid">
              {isEdit && !isBuiltInSubEdit && (
              <label className="row tiny" style={{ gap: 5, cursor: 'pointer' }}>
                <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
                <span>启用此模型</span>
              </label>
            )}
            {!isSubscriptionAccount && (
                <label className="stack-sm small">
                  接口协议（聚合站可按模型覆盖）
                  <select className="input" aria-label="接口协议" value={protocol} onChange={(e) => setProtocol(e.target.value)}>
                    <option value="openai">OpenAI Chat 兼容</option>
                    <option value="responses">OpenAI Responses</option>
                    <option value="anthropic">Anthropic Messages（支持缓存）</option>
                  </select>
                </label>
              )}
              <label className="stack-sm small">
                能力档位
                <select className="input" aria-label="能力档位" value={tier} onChange={(e) => setTier(e.target.value as typeof tier)}>
                  <option value="fast">极速 / 轻量（适合后台）</option>
                  <option value="balanced">均衡主力（日常对话）</option>
                  <option value="reasoning">深度推理（复杂任务）</option>
                  <option value="local">本地模型</option>
                </select>
              </label>
            </div>
          )}

          {effectiveModality === 'embedding' && (
            <div className="hub-form-grid">
              <label className="stack-sm small">
                向量协议
                <select className="input" aria-label="向量协议" value={protocol} onChange={(e) => setProtocol(e.target.value)}>
                  <option value="openai">OpenAI Embeddings 兼容</option>
                  <option value="gemini">Google Gemini 原生（3072 维多模态）</option>
                </select>
              </label>
              <label className="stack-sm small">
                输入单价（$ / 1M tokens）
                <input
                  className="input"
                  type="number"
                  step="any"
                  min={0}
                  disabled={isFree}
                  value={isFree ? '0' : inputPrice}
                  onChange={(e) => setInputPrice(e.target.value)}
                />
              </label>
            </div>
          )}

          {effectiveModality === 'transcription' && (
            <div className="hub-form-grid">
              <label className="stack-sm small">
                转写单价（$ / 分钟）
                <input
                  className="input"
                  type="number"
                  step="any"
                  min={0}
                  disabled={isFree}
                  value={isFree ? '0' : audioPrice}
                  onChange={(e) => setAudioPrice(e.target.value)}
                />
              </label>
              <label className="stack-sm small">
                默认语言（可选）
                <select className="input" aria-label="语音识别语言" value={language} onChange={(e) => setLanguage(e.target.value)}>
                  <option value="">自动识别</option>
                  <option value="zh">中文（zh）</option>
                  <option value="en">英文（en）</option>
                  <option value="ja">日文（ja）</option>
                  <option value="ko">韩文（ko）</option>
                </select>
              </label>
            </div>
          )}

          {effectiveModality === 'decision' && (
            <label className="stack-sm small">
              输入单价（$ / 1M tokens）
              <input
                className="input"
                type="number"
                step="any"
                min={0}
                disabled={isFree}
                value={isFree ? '0' : inputPrice}
                onChange={(e) => setInputPrice(e.target.value)}
              />
            </label>
          )}

          {effectiveModality === 'chat' && !isSubscriptionAccount && (
            <div className="hub-form-grid">
              <label className="stack-sm small">
                输入单价（$ / 1M tokens）
                <input
                  className="input"
                  aria-label="输入单价"
                  type="number"
                  step="any"
                  min={0}
                  disabled={isFree}
                  value={isFree ? '0' : inputPrice}
                  onChange={(e) => setInputPrice(e.target.value)}
                />
              </label>
              <label className="stack-sm small">
                输出单价（$ / 1M tokens）
                <input
                  className="input"
                  aria-label="输出单价"
                  type="number"
                  step="any"
                  min={0}
                  disabled={isFree}
                  value={isFree ? '0' : outputPrice}
                  onChange={(e) => setOutputPrice(e.target.value)}
                />
              </label>
            </div>
          )}

          <div className="row" style={{ gap: 12, flexWrap: 'wrap' }}>
            {isEdit && !isBuiltInSubEdit && (
              <label className="row tiny" style={{ gap: 5, cursor: 'pointer' }}>
                <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
                <span>启用此模型</span>
              </label>
            )}
            {!isSubscriptionAccount && (
              <label className="row tiny" style={{ gap: 5, cursor: 'pointer' }}>
                <input type="checkbox" checked={isFree} onChange={(e) => setIsFree(e.target.checked)} />
                <span>免费模型（$0）</span>
              </label>
            )}
            {effectiveModality === 'chat' && (
              <>
                <label className="row tiny" style={{ gap: 5, cursor: 'pointer' }}>
                  <input type="checkbox" checked={vision} onChange={(e) => setVision(e.target.checked)} />
                  <span>支持看图（视觉）</span>
                </label>
                <label className="row tiny" style={{ gap: 5, cursor: 'pointer' }}>
                  <input type="checkbox" checked={searchCapable} onChange={(e) => setSearchCapable(e.target.checked)} />
                  <span>原生联网</span>
                </label>
              </>
            )}
          </div>

          <Fold title="高级选项（模型唯一标识）" summary={resolvedId}>
            <label className="stack-sm small">
              模型 ID 标识（路由与统计用）
              <input
                className="input"
                aria-label="模型唯一标识"
                value={idTouched ? customId : resolvedId}
                disabled={isEdit}
                onChange={(e) => {
                  setIdTouched(true)
                  setCustomId(e.target.value)
                }}
              />
            </label>
          </Fold>
        </div>

        {error && (
          <p className="form-error" role="alert">
            {error}
          </p>
        )}

        <div className="row" style={{ gap: 8, justifyContent: 'flex-end' }}>
          <Button type="button" variant="quiet" onClick={onClose}>
            取消
          </Button>
          <Button type="submit" variant="primary" disabled={busy}>
            <Plus size={13} /> {busy ? '保存中…' : isEdit ? '保存修改' : '加入模型库'}
          </Button>
        </div>
      </form>
    </SideSheet>
  )
}
