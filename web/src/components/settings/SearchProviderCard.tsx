import { useCallback, useEffect, useState } from 'react'
import { Check, Globe, KeyRound, Search, Server } from 'lucide-react'
import { api } from '../../store/api'
import { useToast } from '../../store/toast'
import { Button, Fold, Switch, Tag } from '../ui'

interface SearchConfigStatus {
  editable: boolean
  provider: string
  name: string
  base_url: string
  local: boolean
  enabled: boolean
  key_configured: boolean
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

export function SearchProviderCard() {
  const toast = useToast()
  const [status, setStatus] = useState<SearchConfigStatus | null>(null)
  const [provider, setProvider] = useState('tavily')
  const [name, setName] = useState('Tavily')
  const [baseURL, setBaseURL] = useState('https://api.tavily.com/search')
  const [apiKey, setApiKey] = useState('')
  const [local, setLocal] = useState(false)
  const [enabled, setEnabled] = useState(false)
  const [busy, setBusy] = useState(false)
  const [testing, setTesting] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const hydrate = useCallback((next: SearchConfigStatus) => {
    setStatus(next)
    setProvider(next.provider || 'tavily')
    setName(next.name || 'Tavily')
    setBaseURL(next.base_url || '')
    setLocal(Boolean(next.local))
    setEnabled(Boolean(next.enabled))
  }, [])

  useEffect(() => {
    let alive = true
    api<SearchConfigStatus>('/v1/models/search')
      .then((next) => {
        if (!alive || !next || typeof next.provider !== 'string') return
        hydrate(next)
      })
      .catch(() => {
        // Older backends or minimal test mocks may not expose /v1/models/search.
      })
    return () => {
      alive = false
    }
  }, [hydrate])

  const activePreset = SEARCH_PRESETS.find((p) => p.id === provider) ?? SEARCH_PRESETS[0]
  const editable = status ? status.editable : true

  const applyPreset = (p: SearchPreset) => {
    setProvider(p.id)
    setName(p.label)
    setBaseURL(p.baseURL)
    setLocal(Boolean(p.local))
    setApiKey('')
    setError('')
    setNotice('')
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
      Boolean(status?.key_configured) && status?.provider === provider && (status?.base_url ?? '').replace(/\/+$/, '') === trimmedURL
    if (enabled && !keyOptional && !apiKey.trim() && !canKeepExistingKey) {
      setError(`启用 ${name} 需要先填写 API Key`)
      return
    }
    setBusy(true)
    try {
      const saved = await api<SearchConfigStatus>(
        '/v1/models/search',
        {
          provider,
          name: name.trim() || activePreset.label,
          base_url: trimmedURL,
          api_key: apiKey.trim(),
          local,
          enabled,
        },
        'PUT',
      )
      hydrate(saved)
      setApiKey('')
      const msg = saved.enabled ? `联网搜索供应商「${saved.name}」已保存并启用` : `联网搜索供应商「${saved.name}」已保存（暂未启用）`
      setNotice(msg)
      toast.show(msg)
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存搜索供应商失败，请检查地址与密钥')
    } finally {
      setBusy(false)
    }
  }

  const testSearch = async () => {
    setTesting(true)
    setError('')
    setNotice('')
    try {
      const res = await api<{ ok: boolean; count: number; hits?: Array<{ title: string }> }>('/v1/models/search/test', {
        query: 'OpenAI',
      })
      const first = res.hits?.[0]?.title ? `（首条：${res.hits[0].title}）` : ''
      setNotice(`连通正常，返回 ${res.count} 条结果${first}`)
    } catch (err) {
      setError(err instanceof Error ? err.message : '搜索测试失败，请确认已保存并启用且密钥有效')
    } finally {
      setTesting(false)
    }
  }

  const summary = status?.enabled
    ? `已启用 · ${status.name}`
    : status?.key_configured
      ? `已配置 ${status.name}（未开启）`
      : '未配置 · 内置 8 家主流搜索预设'

  return (
    <Fold title="联网搜索供应商" summary={summary} tone={status?.enabled ? 'ok' : undefined}>
      <form className="stack-sm conn-form" onSubmit={(e) => void save(e)}>
        <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
          <h3 className="fold-name" style={{ margin: 0 }}>
            外部联网搜索 API
          </h3>
          {status?.enabled ? <Tag tone="success">已启用 · {status.name}</Tag> : <Tag tone="neutral">未启用</Tag>}
        </div>
        <p className="tiny muted">
          使用非 ChatGPT 订阅模型（如 DeepSeek、Claude、本地 Ollama）时，可配置独立联网搜索供应商（支持 Tavily、Parallel、博查、Brave、Serper、Exa、Jina、自建 SearXNG）。密钥仅保存在服务端 <code>0600</code> 私有文件。
        </p>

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
          <span>启用联网搜索供应商</span>
          <Switch label="启用联网搜索供应商" checked={enabled} disabled={!editable || busy} onChange={setEnabled} />
        </div>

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
            ) : status?.key_configured && status.provider === provider ? (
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

        <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
          <Button type="submit" variant="primary" size="sm" disabled={!editable || busy}>
            {busy ? '保存中…' : '保存搜索供应商'}
          </Button>
          <Button
            type="button"
            size="sm"
            variant="quiet"
            disabled={!status?.enabled || testing || busy}
            onClick={() => void testSearch()}
          >
            <Search size={13} /> {testing ? '测试中…' : '测试搜索'}
          </Button>
        </div>
      </form>
    </Fold>
  )
}
