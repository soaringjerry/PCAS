import { useCallback, useEffect, useState } from 'react'
import { Check, FlaskConical, Globe, KeyRound, Pencil, Plus, Search, Server, Trash2 } from 'lucide-react'
import { api } from '../../store/api'
import { useToast } from '../../store/toast'
import { Button, Switch, Tag } from '../ui'
import { DAppChannelCard } from './DAppChannelCard'

interface SearchProviderItem {
  id: string
  provider: string
  name: string
  base_url: string
  local: boolean
  enabled: boolean
  key_configured: boolean
}

interface SearchConfigStatus {
  editable: boolean
  provider: string
  name: string
  base_url: string
  local: boolean
  enabled: boolean
  key_configured: boolean
  providers?: SearchProviderItem[]
  active_count?: number
}

interface SearchTestFeedback {
  ok: boolean
  message: string
}

interface SearchPreset {
  id: string
  label: string
  desc: string
  baseURL: string
  local?: boolean
  keyOptional?: boolean
  placeholder: string
}

const SEARCH_PRESETS: SearchPreset[] = [
  {
    id: 'tavily',
    label: 'Tavily',
    desc: 'AI 搜索首选 · 每月免费额度',
    baseURL: 'https://api.tavily.com/search',
    placeholder: 'tvly-...',
  },
  {
    id: 'parallel',
    label: 'Parallel Search',
    desc: 'Agent 专用 · 高密度网页摘录',
    baseURL: 'https://api.parallel.ai/v1/search',
    placeholder: 'Parallel API Key',
  },
  {
    id: 'bocha',
    label: '博查 Bocha',
    desc: '中文联网搜索 · 国内直连',
    baseURL: 'https://api.bochaai.com/v1/web-search',
    placeholder: 'sk-...',
  },
  {
    id: 'brave',
    label: 'Brave Search',
    desc: '独立隐私索引 · 免费额度',
    baseURL: 'https://api.search.brave.com/res/v1/web/search',
    placeholder: 'BSA...',
  },
  {
    id: 'serper',
    label: 'Serper (Google)',
    desc: 'Google 实时搜索结果',
    baseURL: 'https://google.serper.dev/search',
    placeholder: 'Serper API Key',
  },
  {
    id: 'exa',
    label: 'Exa',
    desc: '神经语义深度网页检索',
    baseURL: 'https://api.exa.ai/search',
    placeholder: 'Exa API Key',
  },
  {
    id: 'jina',
    label: 'Jina Search',
    desc: '网页搜索并直接提取正文',
    baseURL: 'https://s.jina.ai',
    keyOptional: true,
    placeholder: 'jina_...（可选）',
  },
  {
    id: 'searxng',
    label: 'SearXNG（自建）',
    desc: '本地开源元搜索 · 免 Key',
    baseURL: 'http://127.0.0.1:8080/search',
    local: true,
    keyOptional: true,
    placeholder: '自建免填（如设鉴权可填 Bearer）',
  },
  {
    id: 'custom',
    label: '自定义搜索接口',
    desc: '兼容 POST JSON 搜索网关',
    baseURL: '',
    placeholder: 'API Key',
  },
]

function normalizeProviders(st: SearchConfigStatus | null): SearchProviderItem[] {
  if (!st) return []
  if (Array.isArray(st.providers)) return st.providers
  if (st.provider && (st.enabled || st.key_configured)) {
    return [
      {
        id: st.provider,
        provider: st.provider,
        name: st.name || st.provider,
        base_url: st.base_url || '',
        local: Boolean(st.local),
        enabled: Boolean(st.enabled),
        key_configured: Boolean(st.key_configured),
      },
    ]
  }
  return []
}

export function SearchProviderCard() {
  const toast = useToast()
  const [status, setStatus] = useState<SearchConfigStatus | null>(null)
  const [formOpen, setFormOpen] = useState(false)
  const [editingId, setEditingId] = useState('')
  const [provider, setProvider] = useState('tavily')
  const [name, setName] = useState('Tavily')
  const [baseURL, setBaseURL] = useState('https://api.tavily.com/search')
  const [apiKey, setApiKey] = useState('')
  const [local, setLocal] = useState(false)
  const [enabled, setEnabled] = useState(true)
  const [busy, setBusy] = useState(false)
  const [testingId, setTestingId] = useState('')
  const [testingAll, setTestingAll] = useState(false)
  const [rowFeedback, setRowFeedback] = useState<Record<string, SearchTestFeedback>>({})
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const providers = normalizeProviders(status)
  const activeProviders = providers.filter((p) => p.enabled)
  const editable = status ? status.editable : true

  const hydrate = useCallback((next: SearchConfigStatus) => {
    setStatus(next)
    const list = normalizeProviders(next)
    if (list.length === 0) {
      setFormOpen(true)
    }
  }, [])

  useEffect(() => {
    let alive = true
    api<SearchConfigStatus>('/v1/models/search')
      .then((next) => {
        if (!alive || !next || typeof next.provider !== 'string') return
        hydrate(next)
      })
      .catch(() => {
        setFormOpen(true)
      })
    return () => {
      alive = false
    }
  }, [hydrate])

  const activePreset = SEARCH_PRESETS.find((p) => p.id === provider) ?? SEARCH_PRESETS[0]
  const editingItem = editingId ? providers.find((p) => p.id === editingId) ?? null : null

  const applyPreset = (p: SearchPreset) => {
    setProvider(p.id)
    setName(p.label)
    setBaseURL(p.baseURL)
    setLocal(Boolean(p.local))
    setApiKey('')
    setError('')
    setNotice('')
  }

  const startAdd = () => {
    setEditingId('')
    applyPreset(SEARCH_PRESETS[0])
    setEnabled(true)
    setFormOpen(true)
  }

  const startEdit = (item: SearchProviderItem) => {
    setEditingId(item.id)
    setProvider(item.provider)
    setName(item.name)
    setBaseURL(item.base_url)
    setLocal(item.local)
    setEnabled(item.enabled)
    setApiKey('')
    setError('')
    setNotice('')
    setFormOpen(true)
  }

  const save = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    setNotice('')
    const trimmedURL = baseURL.trim().replace(/\/+$/, '')
    if (!trimmedURL) {
      setError('请填写搜索接口地址')
      return
    }
    const keyOptional = local || Boolean(activePreset.keyOptional)
    const canKeepExistingKey =
      Boolean(editingItem?.key_configured) &&
      editingItem?.provider === provider &&
      (editingItem?.base_url ?? '').replace(/\/+$/, '') === trimmedURL
    if (enabled && !keyOptional && !apiKey.trim() && !canKeepExistingKey) {
      setError(`启用 ${name} 需要先填写 API Key`)
      return
    }
    setBusy(true)
    try {
      const saved = await api<SearchConfigStatus>('/v1/models/search/providers', {
        id: editingId || undefined,
        provider,
        name: name.trim() || activePreset.label,
        base_url: trimmedURL,
        api_key: apiKey.trim(),
        local,
        enabled,
      })
      hydrate(saved)
      setApiKey('')
      setEditingId('')
      setFormOpen(false)
      const label = name.trim() || activePreset.label
      const msg = enabled ? `联网搜索供应商「${label}」已保存并启用` : `联网搜索供应商「${label}」已保存（暂未启用）`
      setNotice(msg)
      toast.show(msg)
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存搜索供应商失败，请检查地址与密钥')
    } finally {
      setBusy(false)
    }
  }

  const toggleEnabled = async (item: SearchProviderItem) => {
    setBusy(true)
    setError('')
    try {
      const saved = await api<SearchConfigStatus>('/v1/models/search/providers', {
        id: item.id,
        provider: item.provider,
        name: item.name,
        base_url: item.base_url,
        local: item.local,
        enabled: !item.enabled,
      })
      hydrate(saved)
      toast.show(item.enabled ? `已停用「${item.name}」` : `已启用「${item.name}」`)
    } catch (err) {
      setError(err instanceof Error ? err.message : '切换状态失败')
    } finally {
      setBusy(false)
    }
  }

  const removeProvider = async (item: SearchProviderItem) => {
    setBusy(true)
    setError('')
    try {
      const saved = await api<SearchConfigStatus>(`/v1/models/search/providers/${encodeURIComponent(item.id)}`, undefined, 'DELETE')
      hydrate(saved)
      setRowFeedback((prev) => {
        const next = { ...prev }
        delete next[item.id]
        return next
      })
      if (editingId === item.id) {
        setEditingId('')
        setFormOpen(normalizeProviders(saved).length === 0)
      }
      toast.show(`已移除「${item.name}」`)
    } catch (err) {
      setError(err instanceof Error ? err.message : '移除搜索供应商失败')
    } finally {
      setBusy(false)
    }
  }

  const testOne = async (item: SearchProviderItem) => {
    setTestingId(item.id)
    setError('')
    try {
      const res = await api<{ ok: boolean; latency_ms?: number; count: number; hits?: Array<{ title: string }> }>(
        `/v1/models/search/providers/${encodeURIComponent(item.id)}/test`,
        { query: 'OpenAI' },
      )
      const first = res.hits?.[0]?.title ? `（首条：${res.hits[0].title}）` : ''
      const ms = res.latency_ms ? ` · ${res.latency_ms} ms` : ''
      setRowFeedback((prev) => ({
        ...prev,
        [item.id]: { ok: true, message: `连通正常${ms}，返回 ${res.count} 条结果${first}` },
      }))
    } catch (err) {
      setRowFeedback((prev) => ({
        ...prev,
        [item.id]: { ok: false, message: err instanceof Error ? err.message : '测试失败，请检查地址与密钥' },
      }))
    } finally {
      setTestingId('')
    }
  }

  const testAggregated = async () => {
    setTestingAll(true)
    setError('')
    setNotice('')
    try {
      const res = await api<{ ok: boolean; count: number; hits?: Array<{ title: string; source?: string }> }>('/v1/models/search/test', {
        query: 'OpenAI',
      })
      const first = res.hits?.[0]?.title ? `（首条：${res.hits[0].title}）` : ''
      setNotice(`聚合搜索正常，返回 ${res.count} 条结果${first}`)
    } catch (err) {
      setError(err instanceof Error ? err.message : '聚合搜索测试失败，请确认至少启用一家搜索服务且密钥有效')
    } finally {
      setTestingAll(false)
    }
  }

  const summary =
    activeProviders.length > 1
      ? `${activeProviders.slice(0, 2).map((p) => p.name).join(' + ')}${activeProviders.length > 2 ? '…' : ''}`
      : activeProviders.length === 1
        ? activeProviders[0].name
        : providers.length > 0
          ? `已添加 ${providers.length} 家（均未启用）`
          : '支持同时接入多家搜索引擎并发检索'

  return (
    <DAppChannelCard
      icon={<Globe size={16} />}
      title="联网搜索池"
      statusLabel={activeProviders.length > 0 ? `已启用 ${activeProviders.length} 家` : '待配置'}
      statusTone={activeProviders.length > 0 ? 'success' : 'neutral'}
      summary={summary}
      actionLabel="管理搜索源"
      triggerAriaLabel={`联网搜索供应商 · ${summary}`}
      sheetTitle="联网搜索供应商"
    >
      <div className="stack-sm">
        <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
          <h3 className="fold-name" style={{ margin: 0 }}>
            外部联网搜索池（已启用 {activeProviders.length} / {providers.length}）
          </h3>
          <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
            {activeProviders.length > 0 && (
              <Button type="button" size="sm" variant="quiet" disabled={testingAll || busy} onClick={() => void testAggregated()}>
                <Search size={13} /> {testingAll ? '测试中…' : '测试聚合搜索'}
              </Button>
            )}
            <Button type="button" size="sm" variant="primary" disabled={!editable || busy} onClick={startAdd}>
              <Plus size={13} /> 添加搜索供应商
            </Button>
          </div>
        </div>
        <p className="tiny muted" style={{ margin: 0 }}>
          已启用的搜索服务会自动通过工具调用接入秘书与副手（Gemini、Claude、DeepSeek、OpenAI、Ollama 等全部生效）；同时启用多家时自动并行聚合去重并互为容错。密钥仅存于服务端 <code>0600</code> 私有文件。
        </p>

        {/* Configured search providers list */}
        {providers.length > 0 && (
          <div className="stack-sm" role="list" aria-label="已配置的联网搜索供应商">
            {providers.map((item, idx) => {
              const fb = rowFeedback[item.id]
              const testingThis = testingId === item.id
              return (
                <div key={item.id} className="custom-provider-row" role="listitem">
                  <div className="custom-provider-head">
                    <div className="grow" style={{ minWidth: 0 }}>
                      <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                        <strong>{item.name}</strong>
                        <Tag tone={item.enabled ? 'success' : 'neutral'}>{item.enabled ? '已启用' : '已停用'}</Tag>
                        {item.enabled && <Tag tone="info">{idx < 2 ? '主力并行' : '自动备援'}</Tag>}
                        {item.local && <Tag tone="neutral">本地</Tag>}
                      </div>
                      <div className="tiny muted" style={{ marginTop: 3, overflowWrap: 'anywhere' }}>
                        {item.base_url}
                      </div>
                    </div>
                    <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                      <Button
                        type="button"
                        size="sm"
                        variant="quiet"
                        disabled={busy || testingThis}
                        aria-label={`测试搜索 ${item.name}`}
                        onClick={() => void testOne(item)}
                      >
                        <FlaskConical size={12} /> {testingThis ? '测试中…' : '测试连通'}
                      </Button>
                      <Button
                        type="button"
                        size="sm"
                        variant="quiet"
                        disabled={!editable || busy}
                        onClick={() => void toggleEnabled(item)}
                      >
                        {item.enabled ? '停用' : '启用'}
                      </Button>
                      <Button
                        type="button"
                        size="sm"
                        variant="quiet"
                        disabled={!editable || busy}
                        aria-label={`编辑搜索 ${item.name}`}
                        onClick={() => startEdit(item)}
                      >
                        <Pencil size={12} /> 编辑
                      </Button>
                      <Button
                        type="button"
                        size="sm"
                        variant="quiet"
                        disabled={!editable || busy}
                        aria-label={`移除搜索 ${item.name}`}
                        onClick={() => void removeProvider(item)}
                      >
                        <Trash2 size={12} />
                      </Button>
                    </div>
                  </div>
                  {fb && (
                    <div className={fb.ok ? 'callout tiny' : 'form-error tiny'} role="status" style={{ margin: '6px 0 0' }}>
                      {fb.message}
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        )}

        {/* Add / Edit form */}
        {formOpen && (
          <form className="stack-sm conn-form" style={{ paddingTop: 6, borderTop: providers.length > 0 ? '1px solid var(--sep)' : undefined }} onSubmit={(e) => void save(e)}>
            <div className="spread" style={{ gap: 8 }}>
              <strong className="small">{editingId ? `编辑搜索供应商 · ${editingItem?.name ?? ''}` : '添加新的联网搜索供应商'}</strong>
              {providers.length > 0 && (
                <button
                  type="button"
                  className="link-btn tiny"
                  onClick={() => {
                    setFormOpen(false)
                    setEditingId('')
                  }}
                >
                  收起
                </button>
              )}
            </div>

            <div className="provider-preset-grid" role="group" aria-label="常用联网搜索供应商预设">
              {SEARCH_PRESETS.map((p) => {
                const selected = p.id === provider
                return (
                  <button
                    key={p.id}
                    type="button"
                    className={`provider-preset-card${selected ? ' active' : ''}`}
                    aria-pressed={selected}
                    onClick={() => applyPreset(p)}
                  >
                    <div className="spread" style={{ gap: 6 }}>
                      <strong className="small">{p.label}</strong>
                      {selected ? (
                        <Check size={14} className="provider-preset-check" aria-hidden />
                      ) : p.local ? (
                        <Server size={13} className="muted" aria-hidden />
                      ) : (
                        <Globe size={13} className="muted" aria-hidden />
                      )}
                    </div>
                    <span className="tiny muted">{p.desc}</span>
                  </button>
                )
              })}
            </div>

            <div className="spread small" style={{ paddingTop: 4 }}>
              <span>启用此搜索供应商</span>
              <Switch label="启用联网搜索供应商" checked={enabled} disabled={!editable || busy} onChange={setEnabled} />
            </div>

            <label className="stack-sm small">
              显示名称
              <input
                className="input"
                aria-label="搜索供应商名称"
                type="text"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={activePreset.label}
                maxLength={80}
                disabled={!editable || busy}
              />
            </label>

            <label className="stack-sm small">
              搜索接口地址（Base URL）
              <input
                className="input"
                aria-label="搜索接口地址"
                type="url"
                value={baseURL}
                onChange={(e) => setBaseURL(e.target.value)}
                placeholder="https://api.tavily.com/search"
                required
                disabled={!editable || busy}
              />
            </label>

            <label className="stack-sm small">
              <span className="row" style={{ gap: 5 }}>
                <KeyRound size={13} aria-hidden />
                <span>搜索 API Key</span>
                {local ? (
                  <Tag tone="success">本地免填</Tag>
                ) : editingItem?.key_configured && editingItem.provider === provider ? (
                  <span className="tiny muted">（留空保留当前密钥）</span>
                ) : null}
              </span>
              <input
                className="input"
                aria-label="搜索 API Key"
                type="password"
                autoComplete="new-password"
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                placeholder={activePreset.placeholder}
                disabled={!editable || busy}
              />
            </label>

            {provider === 'custom' && (
              <label className="hub-check-inline">
                <input type="checkbox" checked={local} onChange={(e) => setLocal(e.target.checked)} disabled={!editable || busy} />
                <span className="small">允许本机 / 内网地址</span>
              </label>
            )}

            <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
              <Button type="submit" variant="primary" size="sm" disabled={!editable || busy}>
                {busy ? '保存中…' : editingId ? '保存修改' : '保存搜索供应商'}
              </Button>
              {providers.length > 0 && (
                <Button
                  type="button"
                  size="sm"
                  variant="quiet"
                  onClick={() => {
                    setFormOpen(false)
                    setEditingId('')
                  }}
                >
                  取消
                </Button>
              )}
            </div>
          </form>
        )}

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
        {!editable && <p className="callout">服务端需配置 PCAS_MODEL_SETTINGS_FILE 后才能在此保存搜索供应商。</p>}
      </div>
    </DAppChannelCard>
  )
}
