import { useCallback, useEffect, useMemo, useState } from 'react'
import { CheckCircle2, Coins, Database, KeyRound, Mic, Plus, RefreshCw, Search, Sparkles, Trash2, XCircle } from 'lucide-react'
import type {
  OpenRouterCatalogItem,
  OpenRouterCatalogResult,
  OpenRouterStatus,
  PoolStatus,
  TranscriptionConfigStatus,
} from '../../domain/inputs'
import { api } from '../../store/api'
import { useToast } from '../../store/toast'
import { Button, Spinner, Tag } from '../ui'
import { DAppChannelCard } from './DAppChannelCard'

type CatalogKind = 'chat' | 'transcription' | 'embedding'

function slugFromModelId(modelId: string, existingIds: Set<string>): string {
  const base =
    'or-' +
    modelId
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, '-')
      .replace(/^-+|-+$/g, '')
      .slice(0, 48)
  if (!existingIds.has(base)) return base
  for (let i = 2; i < 100; i++) {
    const cand = `${base.slice(0, 56)}-${i}`
    if (!existingIds.has(cand)) return cand
  }
  return `${base.slice(0, 52)}-${Date.now().toString(36)}`
}

function fmtUSD(v: number | null | undefined): string {
  if (v === null || v === undefined || Number.isNaN(v)) return '无上限'
  if (v === 0) return '$0.00'
  if (Math.abs(v) < 0.01) return `$${v.toFixed(4)}`
  return `$${v.toFixed(2)}`
}

export function OpenRouterHubCard({
  refreshSignal,
  existingProviderIds,
  onPoolUpdated,
  onModalityUpdated,
  onAddModel,
}: {
  refreshSignal: number
  existingProviderIds: string[]
  onPoolUpdated: (updated: PoolStatus) => void
  onModalityUpdated: () => void
  onAddModel?: () => void
}) {
  const toast = useToast()
  const [status, setStatus] = useState<OpenRouterStatus | null>(null)
  const [apiKey, setApiKey] = useState('')
  const [baseURL, setBaseURL] = useState('https://openrouter.ai/api/v1')
  const [appName, setAppName] = useState('PCAS')
  const [siteURL, setSiteURL] = useState('')
  const [saving, setSaving] = useState(false)
  const [checking, setChecking] = useState(false)
  const [quickBusy, setQuickBusy] = useState('')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  // Live catalog browser
  const [catalogOpen, setCatalogOpen] = useState(false)
  const [catalogKind, setCatalogKind] = useState<CatalogKind>('chat')
  const [catalogQuery, setCatalogQuery] = useState('')
  const [onlyFree, setOnlyFree] = useState(false)
  const [catalogLoading, setCatalogLoading] = useState(false)
  const [catalog, setCatalog] = useState<OpenRouterCatalogResult | null>(null)
  const [catalogError, setCatalogError] = useState('')
  const [addingId, setAddingId] = useState('')

  const existingSet = useMemo(() => new Set(existingProviderIds), [existingProviderIds])

  const loadStatus = useCallback(async (check = false) => {
    if (check) setChecking(true)
    try {
      const next = await api<OpenRouterStatus>(`/v1/models/openrouter${check ? '?check=1' : ''}`)
      if (next && typeof next.base_url === 'string') {
        setStatus(next)
        setBaseURL(next.base_url || 'https://openrouter.ai/api/v1')
        setAppName(next.app_name || 'PCAS')
        setSiteURL(next.site_url || '')
      }
    } catch (e) {
      if (check) setError(e instanceof Error ? e.message : '检查 OpenRouter 密钥状态失败')
    } finally {
      if (check) setChecking(false)
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    void (async () => {
      try {
        const next = await api<OpenRouterStatus>('/v1/models/openrouter')
        if (!cancelled && next && typeof next.base_url === 'string') {
          setStatus(next)
          setBaseURL(next.base_url || 'https://openrouter.ai/api/v1')
          setAppName(next.app_name || 'PCAS')
          setSiteURL(next.site_url || '')
        }
      } catch {
        // Ignore initial load failure when endpoint is absent or unauthorized.
      }
    })()
    return () => { cancelled = true }
  }, [refreshSignal])

  const loadCatalog = useCallback(async (kind: CatalogKind, q: string) => {
    setCatalogLoading(true)
    setCatalogError('')
    try {
      const qs = new URLSearchParams({ kind, limit: '60' })
      if (q.trim()) qs.set('q', q.trim())
      const res = await api<OpenRouterCatalogResult>(`/v1/models/openrouter/catalog?${qs.toString()}`)
      setCatalog(res)
    } catch (e) {
      setCatalogError(e instanceof Error ? e.message : '拉取 OpenRouter 实时目录失败')
    } finally {
      setCatalogLoading(false)
    }
  }, [])

  useEffect(() => {
    if (!catalogOpen) return
    const timer = window.setTimeout(() => void loadCatalog(catalogKind, catalogQuery), 180)
    return () => window.clearTimeout(timer)
  }, [catalogOpen, catalogKind, catalogQuery, loadCatalog])

  const saveAccount = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    setNotice('')
    if (!apiKey.trim() && !status?.configured) {
      setError('请填写 OpenRouter API Key（以 sk-or-v1- 开头）')
      return
    }
    setSaving(true)
    try {
      const saved = await api<OpenRouterStatus>(
        '/v1/models/openrouter',
        {
          base_url: baseURL.trim().replace(/\/+$/, '') || 'https://openrouter.ai/api/v1',
          api_key: apiKey.trim(),
          site_url: siteURL.trim(),
          app_name: appName.trim() || 'PCAS',
        },
        'PUT',
      )
      setStatus(saved)
      setApiKey('')
      setNotice('OpenRouter 主密钥已保存：添加任意 OpenRouter 对话、视觉、向量或语音模型时均可自动复用，无需重复填 Key。')
      toast.show('OpenRouter 主密钥已保存')
      onModalityUpdated()
      void loadStatus(true)
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存 OpenRouter 配置失败')
    } finally {
      setSaving(false)
    }
  }

  const clearAccount = async () => {
    setSaving(true)
    setError('')
    setNotice('')
    try {
      const next = await api<OpenRouterStatus>('/v1/models/openrouter', undefined, 'DELETE')
      setStatus(next)
      setApiKey('')
      toast.show('已移除 OpenRouter 共享主密钥')
      onModalityUpdated()
    } catch (err) {
      setError(err instanceof Error ? err.message : '移除失败')
    } finally {
      setSaving(false)
    }
  }

  const quickEnableQwenASR = async () => {
    if (!status?.configured) {
      setError('请先在上方保存 OpenRouter API Key')
      return
    }
    setQuickBusy('asr')
    setError('')
    setNotice('')
    try {
      const saved = await api<TranscriptionConfigStatus>(
        '/v1/models/transcription',
        {
          provider: 'openrouter',
          name: 'OpenRouter · Qwen-Audio-3.1-ASR Flash',
          base_url: status.base_url || 'https://openrouter.ai/api/v1',
          model: 'qwen/qwen-audio-3.1-asr-flash',
          audio_usd_per_minute: 0.0015,
          cost_mode: 'paid',
          enabled: true,
        },
        'PUT',
      )
      const msg = `已一键启用 ${saved.model} 语音识别（Web 麦克风、Telegram 语音、音频附件即时可用）`
      setNotice(msg)
      toast.show(msg)
      onModalityUpdated()
      void loadStatus(false)
    } catch (err) {
      setError(err instanceof Error ? err.message : '启用 Qwen-Audio-3.1-ASR Flash 失败')
    } finally {
      setQuickBusy('')
    }
  }

  const quickEnableEmbedding = async (modelId = 'qwen/qwen3-embedding-8b', inputUSD = 0.01) => {
    if (!status?.configured) {
      setError('请先在上方保存 OpenRouter API Key')
      return
    }
    setQuickBusy(`emb:${modelId}`)
    setError('')
    setNotice('')
    try {
      await api('/v1/models/openai/embedding', {
        base_url: status.base_url || 'https://openrouter.ai/api/v1',
        model: modelId,
        api_key: '',
        input_usd_per_million: inputUSD,
        output_usd_per_million: 0,
        default: false,
      })
      const msg = `已启用 OpenRouter 向量模型 ${modelId}（可在下方点击补建缺失向量）`
      setNotice(msg)
      toast.show(msg)
      onModalityUpdated()
      void loadStatus(false)
    } catch (err) {
      setError(err instanceof Error ? err.message : `启用向量模型 ${modelId} 失败`)
    } finally {
      setQuickBusy('')
    }
  }

  const applyCatalogItem = async (item: OpenRouterCatalogItem) => {
    if (!status?.configured) {
      setError('请先在上方保存 OpenRouter API Key，再一键添加模型')
      return
    }
    setAddingId(item.id)
    setError('')
    setNotice('')
    const orBase = status.base_url || 'https://openrouter.ai/api/v1'
    try {
      if (item.kind === 'transcription') {
        await api<TranscriptionConfigStatus>(
          '/v1/models/transcription',
          {
            provider: 'openrouter',
            name: `OpenRouter · ${item.name.replace(/^[^:]+:\s*/, '')}`,
            base_url: orBase,
            model: item.id,
            audio_usd_per_minute: item.audio_usd_per_minute ?? 0.004,
            cost_mode: (item.audio_usd_per_minute ?? 0.004) === 0 ? 'free' : 'paid',
            enabled: true,
          },
          'PUT',
        )
        const msg = `已将语音识别模型切换为 ${item.id}`
        setNotice(msg)
        toast.show(msg)
        onModalityUpdated()
        void loadStatus(false)
      } else if (item.kind === 'embedding') {
        await quickEnableEmbedding(item.id, item.free ? 0 : Math.max(item.input_usd_per_million, 0.0001))
      } else {
        const id = slugFromModelId(item.id, existingSet)
        const shortName = item.name.replace(/^[^:]+:\s*/, '').slice(0, 60) || item.id
        const updated = await api<PoolStatus>('/v1/models/pool', {
          id,
          name: `OR · ${shortName}`,
          protocol: 'openai',
          base_url: orBase,
          api_key: '',
          model: item.id,
          tier: item.tier || 'balanced',
          local: false,
          uncensored: false,
          vision: Boolean(item.vision),
          search: Boolean(item.search),
          input_usd_per_million: item.free ? 0 : item.input_usd_per_million,
          output_usd_per_million: item.free ? 0 : item.output_usd_per_million,
          cost_mode: item.free || (item.input_usd_per_million === 0 && item.output_usd_per_million === 0) ? 'free' : 'paid',
          enabled: true,
        })
        onPoolUpdated(updated)
        const msg = `已将 ${item.id} 加入 PCAS 模型池`
        setNotice(msg)
        toast.show(msg)
        void loadStatus(false)
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : `接入 ${item.id} 失败`)
    } finally {
      setAddingId('')
    }
  }

  const visibleCatalogItems = useMemo(() => {
    const list = catalog?.items ?? []
    if (!onlyFree) return list
    return list.filter((it) => it.free)
  }, [catalog, onlyFree])

  const editable = status ? status.editable : true
  const activeParts: string[] = []
  if (status?.chat_models_count) activeParts.push(`${status.chat_models_count} 个对话模型`)
  if (status?.decision_using_openrouter) activeParts.push(`决策 ${status.decision_model}`)
  if (status?.transcription_using_openrouter) activeParts.push(`语音 ${status.transcription_model}`)
  if (status?.embedding_using_openrouter) activeParts.push(`向量 ${status.embedding_model}`)

  const summary = status?.configured || status?.decision_using_openrouter
    ? activeParts.length > 0
      ? `已连接 · ${activeParts.join(' · ')}`
      : '已填主密钥 · 可一键接入全部对话、视觉、向量与语音模型'
    : '一把 Key 接管全球 475+ 对话/视觉/推理、42+ 向量、36+ 语音识别模型'

  return (
    <DAppChannelCard
      icon={<KeyRound size={16} />}
      title="OpenRouter 聚合目录"
      statusLabel={status?.configured ? '已连接' : '待配置'}
      statusTone={status?.configured ? 'success' : 'neutral'}
      summary={summary}
      actionLabel="密钥与模型目录"
      triggerAriaLabel={`OpenRouter 全量接入中心 · ${summary}`}
      sheetTitle="OpenRouter 全量接入中心"
      extraActions={
        onAddModel && status?.configured ? (
          <Button type="button" size="sm" variant="quiet" onClick={onAddModel}>
            <Plus size={12} /> 添加模型
          </Button>
        ) : undefined
      }
    >
      <div className="stack-sm">
        <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
          <h3 className="fold-name" style={{ margin: 0 }}>
            <Sparkles size={15} style={{ verticalAlign: '-2px', marginRight: 5 }} aria-hidden />
            OpenRouter 统一账号与全模态模型库
          </h3>
          <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
            {status?.configured && (
              <Button type="button" size="sm" variant="quiet" disabled={checking} onClick={() => void loadStatus(true)}>
                <RefreshCw size={12} /> {checking ? '查询中…' : '检查密钥与余额'}
              </Button>
            )}
            {status?.configured && editable && (
              <Button type="button" size="sm" variant="quiet" disabled={saving} onClick={() => void clearAccount()}>
                <Trash2 size={12} /> 移除主密钥
              </Button>
            )}
          </div>
        </div>

        <p className="tiny muted" style={{ margin: 0 }}>
          保存 OpenRouter API Key 后，默认启用 JEV 证据筛选。请求自动附加 <code>HTTP-Referer</code> / <code>X-Title</code>、支持 Chat / Responses / Anthropic 三协议、自动透传 Claude/Gemini Prompt 缓存断点、直接读取 OpenRouter 实时美元账单（<code>usage.cost</code>），并支持一键接入全部对话、识图、联网（<code>:online</code> / <code>web</code> 插件）、向量与语音识别（含 <code>qwen/qwen-audio-3.1-asr-flash</code>）。
        </p>

        {/* Live OpenRouter Key & Credit Telemetry */}
        {status?.key_checked && (
          <div className={`provider-test-result ${status.key_valid ? 'ok' : 'err'}`} role={status.key_valid ? 'status' : 'alert'}>
            {status.key_valid ? <CheckCircle2 size={13} aria-hidden /> : <XCircle size={13} aria-hidden />}
            <span>
              {status.key_valid ? (
                <>
                  密钥有效{status.key_label ? `（${status.key_label}）` : ''}
                  {status.is_free_tier ? ' · Free Tier' : ''} · 累计已用 {fmtUSD(status.usage_usd)} · 今日{' '}
                  {fmtUSD(status.usage_daily_usd)}
                  {status.limit_remaining_usd !== undefined && status.limit_remaining_usd !== null
                    ? ` · 剩余额度 ${fmtUSD(status.limit_remaining_usd)}`
                    : ''}
                </>
              ) : (
                status.key_error || 'OpenRouter 密钥检查失败'
              )}
            </span>
          </div>
        )}

        {/* Shared Key Form */}
        <form className="stack-sm conn-form" onSubmit={(e) => void saveAccount(e)}>
          <label className="stack-sm small">
            <span className="row" style={{ gap: 5 }}>
              <KeyRound size={13} aria-hidden />
              <span>OpenRouter API Key</span>
              {status?.configured && <Tag tone="success">已保存（全局复用）</Tag>}
            </span>
            <input
              className="input"
              aria-label="OpenRouter 主 API Key"
              type="password"
              autoComplete="new-password"
              value={apiKey}
              onChange={(e) => setApiKey(e.target.value)}
              placeholder={status?.configured ? '留空保留当前密钥，填新值可轮换' : 'sk-or-v1-...'}
              disabled={!editable || saving}
            />
          </label>

          <div className="hub-form-grid">
            <label className="stack-sm small">
              接口地址（Base URL）
              <input
                className="input"
                aria-label="OpenRouter Base URL"
                type="url"
                value={baseURL}
                onChange={(e) => setBaseURL(e.target.value)}
                disabled={!editable || saving}
              />
            </label>
            <label className="stack-sm small">
              应用名称（X-Title）
              <input
                className="input"
                aria-label="OpenRouter 应用名"
                value={appName}
                onChange={(e) => setAppName(e.target.value)}
                placeholder="PCAS"
                disabled={!editable || saving}
              />
            </label>
          </div>

          <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
            <Button type="submit" variant="primary" size="sm" disabled={!editable || saving}>
              {saving ? '保存中…' : status?.configured ? '更新 OpenRouter 配置' : '保存 OpenRouter 主密钥'}
            </Button>
            {status?.configured && (
              <>
                <Button
                  type="button"
                  size="sm"
                  variant="quiet"
                  disabled={Boolean(quickBusy)}
                  onClick={() => void quickEnableQwenASR()}
                >
                  <Mic size={13} />{' '}
                  {quickBusy === 'asr' ? '正在配置…' : '一键启用 Qwen-Audio-3.1-ASR Flash 语音识别'}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="quiet"
                  disabled={Boolean(quickBusy)}
                  onClick={() => void quickEnableEmbedding()}
                >
                  <Database size={13} />{' '}
                  {quickBusy.startsWith('emb:') ? '正在配置…' : '一键启用 Qwen3 Embedding 8B 向量'}
                </Button>
              </>
            )}
          </div>
        </form>

        {/* Full Live Catalog Explorer */}
        <div className="stack-sm" style={{ paddingTop: 6, borderTop: '1px solid var(--sep)' }}>
          <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
            <div className="row" style={{ gap: 6 }}>
              <Coins size={14} className="muted" aria-hidden />
              <strong className="small">OpenRouter 实时全量模型库（美元原价）</strong>
            </div>
            <Button type="button" size="sm" variant="quiet" onClick={() => setCatalogOpen((v) => !v)}>
              <Search size={12} /> {catalogOpen ? '收起模型库' : '浏览并一键添加全部模型'}
            </Button>
          </div>

          {catalogOpen && (
            <div className="stack-sm" style={{ padding: 10, border: '1px solid var(--sep)', borderRadius: 'var(--r)', background: 'var(--elevated-2)' }}>
              <div className="provider-filter-bar">
                <div className="provider-cat-row" role="group" aria-label="按模态切换 OpenRouter 目录">
                  {(
                    [
                      { key: 'chat', label: '对话 / 视觉 / 推理' },
                      { key: 'transcription', label: '语音识别 (ASR)' },
                      { key: 'embedding', label: '向量模型' },
                    ] as const
                  ).map((tab) => (
                    <button
                      key={tab.key}
                      type="button"
                      className={`provider-model-chip${catalogKind === tab.key ? ' on' : ''}`}
                      aria-pressed={catalogKind === tab.key}
                      onClick={() => setCatalogKind(tab.key)}
                    >
                      {tab.label}
                    </button>
                  ))}
                  {catalogKind !== 'transcription' && (
                    <button
                      type="button"
                      className={`provider-model-chip${onlyFree ? ' on' : ''}`}
                      aria-pressed={onlyFree}
                      onClick={() => setOnlyFree((v) => !v)}
                    >
                      仅看免费
                    </button>
                  )}
                </div>
                <div className="provider-search-wrap">
                  <Search size={13} className="muted" aria-hidden />
                  <input
                    className="input provider-search-input"
                    aria-label="搜索 OpenRouter 实时模型"
                    placeholder="搜模型名或厂商，如 qwen / claude / gemini / gpt / whisper / :free / :online…"
                    value={catalogQuery}
                    onChange={(e) => setCatalogQuery(e.target.value)}
                  />
                </div>
              </div>

              {catalogLoading ? (
                <div className="tiny muted row" style={{ gap: 6, padding: '8px 4px' }}>
                  <Spinner /> 正在实时同步 OpenRouter 模型目录…
                </div>
              ) : catalogError ? (
                <div className="tiny form-error" role="alert">
                  {catalogError}
                </div>
              ) : (
                <>
                  <div className="tiny muted">
                    匹配 {catalog?.total ?? 0} 个模型（显示前 {visibleCatalogItems.length} 个）
                    {catalog?.cached ? ' · 本地缓存 15 分钟' : ' · 刚刚同步'}
                  </div>
                  <div className="provider-preset-scroll stack-sm" style={{ gap: 6, maxHeight: 320 }}>
                    {visibleCatalogItems.map((item) => {
                      const isAdding = addingId === item.id
                      const priceText =
                        item.kind === 'transcription'
                          ? `~$${item.audio_usd_per_minute ?? 0.004}/分`
                          : item.free
                            ? '免费'
                            : item.kind === 'embedding'
                              ? `$${item.input_usd_per_million} /1M`
                              : `$${item.input_usd_per_million}/$${item.output_usd_per_million} /1M`
                      const actionLabel =
                        item.kind === 'transcription'
                          ? '设为语音模型'
                          : item.kind === 'embedding'
                            ? '设为向量模型'
                            : '加入模型池'
                      return (
                        <div key={item.id} className="custom-provider-row" style={{ padding: '8px 10px' }}>
                          <div className="custom-provider-head" style={{ gap: 8 }}>
                            <div className="grow" style={{ minWidth: 0 }}>
                              <div className="row" style={{ gap: 5, flexWrap: 'wrap' }}>
                                <code className="small" style={{ fontWeight: 600 }}>
                                  {item.id}
                                </code>
                                {item.recommended && <Tag tone="info">推荐</Tag>}
                                {item.free && <Tag tone="success">免费</Tag>}
                                {item.vision && <Tag tone="neutral">视觉</Tag>}
                                {item.audio_input && item.kind === 'chat' && <Tag tone="neutral">音频</Tag>}
                                {item.reasoning && <Tag tone="neutral">推理</Tag>}
                                {item.search && <Tag tone="neutral">联网</Tag>}
                                <span className="tiny muted">{priceText}</span>
                                {item.context_length ? (
                                  <span className="tiny muted">· {Math.round(item.context_length / 1000)}k ctx</span>
                                ) : null}
                              </div>
                              <div className="tiny muted" style={{ marginTop: 2 }}>
                                {item.name}
                                {item.description ? ` — ${item.description}` : ''}
                              </div>
                            </div>
                            <Button
                              type="button"
                              size="sm"
                              variant="quiet"
                              disabled={!editable || isAdding || !status?.configured}
                              onClick={() => void applyCatalogItem(item)}
                            >
                              <Plus size={12} /> {isAdding ? '接入中…' : actionLabel}
                            </Button>
                          </div>
                        </div>
                      )
                    })}
                    {visibleCatalogItems.length === 0 && (
                      <div className="tiny muted" style={{ padding: 8 }}>
                        没有匹配的模型，可清空筛选词重试。
                      </div>
                    )}
                  </div>
                </>
              )}
            </div>
          )}
        </div>

        {error && (
          <p className="form-error" role="alert">
            {error}
          </p>
        )}
        {notice && (
          <p className="callout" role="status">
            {notice}
          </p>
        )}
      </div>
    </DAppChannelCard>
  )
}
