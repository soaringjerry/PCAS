import { useCallback, useEffect, useState } from 'react'
import { Check, CheckCircle2, FlaskConical, Globe, KeyRound, Mic, Search, Server, Trash2, XCircle } from 'lucide-react'
import type { OpenRouterCatalogItem, OpenRouterCatalogResult, TranscriptionConfigStatus, TranscriptionTestResult } from '../../domain/inputs'
import { api } from '../../store/api'
import { useToast } from '../../store/toast'
import { Button, Spinner, Switch, Tag } from '../ui'
import { DAppChannelCard } from './DAppChannelCard'

interface ASRPreset {
  key: string
  provider: 'openrouter' | 'openai' | 'groq' | 'siliconflow' | 'local' | 'custom'
  label: string
  desc: string
  name: string
  baseURL: string
  model: string
  priceUSDPerMin: number
  free?: boolean
  local?: boolean
  badge?: string
}

const ASR_PRESETS: ASRPreset[] = [
  {
    key: 'or-qwen-asr-flash',
    provider: 'openrouter',
    label: 'OpenRouter · Qwen-Audio-3.1-ASR Flash',
    desc: '推荐 · 中文/方言/多语极速低价（阿里云国际）',
    name: 'OpenRouter · Qwen-Audio-3.1-ASR Flash',
    baseURL: 'https://openrouter.ai/api/v1',
    model: 'qwen/qwen-audio-3.1-asr-flash',
    priceUSDPerMin: 0.0015,
    badge: '推荐',
  },
  {
    key: 'or-qwen-asr-filetrans',
    provider: 'openrouter',
    label: 'OpenRouter · Qwen-Audio-3.1 Filetrans',
    desc: '长录音 / 会议大附件异步转写版',
    name: 'OpenRouter · Qwen-Audio-3.1 Filetrans',
    baseURL: 'https://openrouter.ai/api/v1',
    model: 'qwen/qwen-audio-3.1-asr-flash-filetrans',
    priceUSDPerMin: 0.0015,
  },
  {
    key: 'or-whisper-turbo',
    provider: 'openrouter',
    label: 'OpenRouter · Whisper Large V3 Turbo',
    desc: '多语言通用高速 Whisper（OpenRouter 统一计费）',
    name: 'OpenRouter · Whisper V3 Turbo',
    baseURL: 'https://openrouter.ai/api/v1',
    model: 'openai/whisper-large-v3-turbo',
    priceUSDPerMin: 0.002,
  },
  {
    key: 'or-gpt4o-mini-asr',
    provider: 'openrouter',
    label: 'OpenRouter · GPT-4o Mini Transcribe',
    desc: '高准确率中英混杂语音识别',
    name: 'OpenRouter · GPT-4o Mini Transcribe',
    baseURL: 'https://openrouter.ai/api/v1',
    model: 'openai/gpt-4o-mini-transcribe',
    priceUSDPerMin: 0.003,
  },
  {
    key: 'openai-asr',
    provider: 'openai',
    label: 'OpenAI 官方',
    desc: 'gpt-4o-mini-transcribe / whisper-1',
    name: 'OpenAI 语音转写',
    baseURL: 'https://api.openai.com/v1',
    model: 'gpt-4o-mini-transcribe',
    priceUSDPerMin: 0.003,
  },
  {
    key: 'groq-asr',
    provider: 'groq',
    label: 'Groq Whisper',
    desc: 'whisper-large-v3-turbo 极速转写',
    name: 'Groq Whisper',
    baseURL: 'https://api.groq.com/openai/v1',
    model: 'whisper-large-v3-turbo',
    priceUSDPerMin: 0.0007,
  },
  {
    key: 'siliconflow-asr',
    provider: 'siliconflow',
    label: '硅基流动 SenseVoice',
    desc: '国内直连 · FunAudioLLM/SenseVoiceSmall',
    name: '硅基流动 SenseVoice',
    baseURL: 'https://api.siliconflow.cn/v1',
    model: 'FunAudioLLM/SenseVoiceSmall',
    priceUSDPerMin: 0,
    free: true,
  },
  {
    key: 'local-whisper',
    provider: 'local',
    label: '本地 Whisper',
    desc: 'faster-whisper / speaches · 免费免 Key',
    name: '本地 Whisper',
    baseURL: 'http://127.0.0.1:8000/v1',
    model: 'Systran/faster-whisper-small',
    priceUSDPerMin: 0,
    free: true,
    local: true,
  },
  {
    key: 'custom-asr',
    provider: 'custom',
    label: '自定义兼容接口',
    desc: '任意 OpenAI /audio/transcriptions 接口',
    name: '自定义语音识别',
    baseURL: '',
    model: '',
    priceUSDPerMin: 0.003,
  },
]

const LANGUAGE_OPTIONS = [
  { value: '', label: '自动识别语言（推荐）' },
  { value: 'zh', label: '中文 (zh)' },
  { value: 'en', label: '英文 (en)' },
  { value: 'ja', label: '日文 (ja)' },
  { value: 'ko', label: '韩文 (ko)' },
]

function isOpenRouterEndpoint(raw: string): boolean {
  try {
    const host = new URL(raw).hostname.toLowerCase()
    return host === 'openrouter.ai' || host.endsWith('.openrouter.ai')
  } catch {
    return false
  }
}

export function TranscriptionProviderCard({
  refreshSignal = 0,
  onChanged,
  open,
  onOpenChange,
}: {
  refreshSignal?: number
  onChanged?: () => void
  open?: boolean
  onOpenChange?: (open: boolean) => void
}) {
  const toast = useToast()
  const [status, setStatus] = useState<TranscriptionConfigStatus | null>(null)
  const [provider, setProvider] = useState<'openrouter' | 'openai' | 'groq' | 'siliconflow' | 'local' | 'custom'>('openrouter')
  const [name, setName] = useState('OpenRouter · Qwen-Audio-3.1-ASR Flash')
  const [baseURL, setBaseURL] = useState('https://openrouter.ai/api/v1')
  const [model, setModel] = useState('qwen/qwen-audio-3.1-asr-flash')
  const [language, setLanguage] = useState('')
  const [apiKey, setApiKey] = useState('')
  const [pricePerMin, setPricePerMin] = useState('0.0015')
  const [isFree, setIsFree] = useState(false)
  const [local, setLocal] = useState(false)
  const [enabled, setEnabled] = useState(true)
  const [busy, setBusy] = useState(false)
  const [testing, setTesting] = useState(false)
  const [testResult, setTestResult] = useState<TranscriptionTestResult | null>(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  // Live OpenRouter STT catalog picker
  const [catalogOpen, setCatalogOpen] = useState(false)
  const [catalogQuery, setCatalogQuery] = useState('')
  const [catalogLoading, setCatalogLoading] = useState(false)
  const [catalogItems, setCatalogItems] = useState<OpenRouterCatalogItem[]>([])
  const [catalogError, setCatalogError] = useState('')

  const hydrate = useCallback((st: TranscriptionConfigStatus) => {
    setStatus(st)
    const p = (['openrouter', 'openai', 'groq', 'siliconflow', 'local', 'custom'].includes(st.provider)
      ? st.provider
      : 'openrouter') as ASRPreset['provider']
    setProvider(p)
    setName(st.name || 'OpenRouter · Qwen-Audio-3.1-ASR Flash')
    setBaseURL(st.base_url || 'https://openrouter.ai/api/v1')
    setModel(st.model || 'qwen/qwen-audio-3.1-asr-flash')
    setLanguage(st.language || '')
    setPricePerMin(String(st.audio_usd_per_minute ?? 0.0015))
    setIsFree(st.cost_mode === 'free' || (st.local && (st.audio_usd_per_minute ?? 0) === 0))
    setLocal(Boolean(st.local))
    setEnabled(st.configured ? Boolean(st.enabled) : true)
  }, [])

  useEffect(() => {
    let alive = true
    api<TranscriptionConfigStatus>('/v1/models/transcription')
      .then((next) => {
        if (alive && next && typeof next.base_url === 'string') hydrate(next)
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [hydrate, refreshSignal])

  const loadORCatalog = useCallback(async (q: string) => {
    setCatalogLoading(true)
    setCatalogError('')
    try {
      const qs = new URLSearchParams({ kind: 'transcription', limit: '50' })
      if (q.trim()) qs.set('q', q.trim())
      const res = await api<OpenRouterCatalogResult>(`/v1/models/openrouter/catalog?${qs.toString()}`)
      setCatalogItems(Array.isArray(res?.items) ? res.items : [])
    } catch (e) {
      setCatalogError(e instanceof Error ? e.message : '加载 OpenRouter 语音模型列表失败')
    } finally {
      setCatalogLoading(false)
    }
  }, [])

  useEffect(() => {
    if (!catalogOpen) return
    const timer = window.setTimeout(() => void loadORCatalog(catalogQuery), 180)
    return () => window.clearTimeout(timer)
  }, [catalogOpen, catalogQuery, loadORCatalog])

  const editable = status ? status.editable : true
  const usingOpenRouter = isOpenRouterEndpoint(baseURL)
  const canInheritORKey = usingOpenRouter && Boolean(status?.openrouter_key_available)
  const canKeepExistingKey =
    Boolean(status?.key_configured) && (status?.base_url ?? '').replace(/\/+$/, '') === baseURL.trim().replace(/\/+$/, '')

  const applyPreset = (p: ASRPreset) => {
    setProvider(p.provider)
    setName(p.name)
    setBaseURL(p.baseURL)
    setModel(p.model)
    setPricePerMin(String(p.priceUSDPerMin))
    setIsFree(Boolean(p.free))
    setLocal(Boolean(p.local))
    setEnabled(true)
    setApiKey('')
    setError('')
    setNotice('')
    setTestResult(null)
  }

  const save = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    setNotice('')
    setTestResult(null)
    const trimmedURL = baseURL.trim().replace(/\/+$/, '')
    const trimmedModel = model.trim()
    if (!trimmedURL || !trimmedModel) {
      setError('请填写接口地址和语音识别模型名')
      return
    }
    const priceNum = isFree ? 0 : Number(pricePerMin)
    if (Number.isNaN(priceNum) || priceNum < 0) {
      setError('单价必须为不小于 0 的数字')
      return
    }
    if (!isFree && !local && priceNum === 0) {
      setError('请填写每分钟估算单价（美元），或勾选「免费 / 不计费」')
      return
    }
    if (enabled && !local && !apiKey.trim() && !canKeepExistingKey && !canInheritORKey) {
      setError(
        usingOpenRouter
          ? '请填写 OpenRouter API Key（或先在上方「OpenRouter 全量接入中心」保存主密钥）'
          : '启用云端语音识别需要填写 API Key',
      )
      return
    }

    setBusy(true)
    try {
      const saved = await api<TranscriptionConfigStatus>(
        '/v1/models/transcription',
        {
          provider,
          name: name.trim() || trimmedModel,
          base_url: trimmedURL,
          api_key: apiKey.trim(),
          model: trimmedModel,
          language,
          audio_usd_per_minute: priceNum,
          cost_mode: isFree || (local && priceNum === 0) ? 'free' : 'paid',
          local,
          enabled,
        },
        'PUT',
      )
      hydrate(saved)
      setApiKey('')
      const msg = saved.enabled
        ? `语音识别已保存并启用（${saved.model}），Web 麦克风、Telegram 语音与音频附件立即生效`
        : '语音识别配置已保存（当前已停用）'
      setNotice(msg)
      toast.show(msg)
      onChanged?.()
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存语音识别配置失败，请检查地址与密钥')
    } finally {
      setBusy(false)
    }
  }

  const runTest = async () => {
    setTesting(true)
    setError('')
    setTestResult(null)
    try {
      const res = await api<TranscriptionTestResult>('/v1/models/transcription/test', {})
      setTestResult(res)
    } catch (err) {
      setTestResult({
        ok: false,
        provider: name,
        model,
        protocol: usingOpenRouter ? 'openrouter_json' : 'openai_multipart',
        latency_ms: 0,
        error: err instanceof Error ? err.message : '语音识别连通测试失败',
      })
    } finally {
      setTesting(false)
    }
  }

  const remove = async () => {
    setBusy(true)
    setError('')
    setNotice('')
    setTestResult(null)
    try {
      const next = await api<TranscriptionConfigStatus>('/v1/models/transcription', undefined, 'DELETE')
      hydrate(next)
      setApiKey('')
      toast.show('已清除页面保存的语音识别配置')
      onChanged?.()
    } catch (err) {
      setError(err instanceof Error ? err.message : '移除语音识别配置失败')
    } finally {
      setBusy(false)
    }
  }

  const summary = status?.available
    ? `${status.model}${status.cost_mode === 'free' ? ' · 免费' : ` · $${status.audio_usd_per_minute}/分钟`}`
    : status?.configured && !status.enabled
      ? `已停用 · ${status.model}`
      : '支持 Web 麦克风、Telegram 语音与音频附件'

  return (
    <DAppChannelCard
      icon={<Mic size={16} />}
      title="语音识别（ASR）"
      statusLabel={status?.available ? '已启用' : status?.configured ? '已停用' : '待配置'}
      statusTone={status?.available ? 'success' : 'neutral'}
      summary={summary}
      actionLabel="语音设置"
      triggerAriaLabel={`语音识别（ASR） · ${summary}`}
      sheetTitle="语音识别（ASR）"
      open={open}
      onOpenChange={onOpenChange}
    >
      <form className="stack-sm conn-form" onSubmit={(e) => void save(e)}>
        <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
          <h3 className="fold-name" style={{ margin: 0 }}>
            <Mic size={15} style={{ verticalAlign: '-2px', marginRight: 5 }} aria-hidden />
            语音转文字（Web 麦克风 · Telegram · 音频附件）
          </h3>
          <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
            {status?.available && (
              <Button type="button" size="sm" variant="quiet" disabled={busy || testing} onClick={() => void runTest()}>
                <FlaskConical size={13} /> {testing ? '测试中…' : '测试语音转写'}
              </Button>
            )}
            {status?.managed && (
              <Button type="button" size="sm" variant="quiet" disabled={!editable || busy} onClick={() => void remove()}>
                <Trash2 size={13} /> 清除配置
              </Button>
            )}
          </div>
        </div>

        <p className="tiny muted" style={{ margin: 0 }}>
          原生支持 OpenRouter 语音 API（JSON <code>input_audio</code>，首选 <code>qwen/qwen-audio-3.1-asr-flash</code>，遇 WebM/OGG 兼容问题自动经 <code>ffmpeg</code> 转 WAV 重试）及所有 OpenAI Whisper 兼容服务。
        </p>

        {testResult && (
          <div className={`provider-test-result ${testResult.ok ? 'ok' : 'err'}`} role={testResult.ok ? 'status' : 'alert'}>
            {testResult.ok ? <CheckCircle2 size={13} aria-hidden /> : <XCircle size={13} aria-hidden />}
            <span>
              {testResult.ok
                ? `语音接口连通正常 · ${testResult.latency_ms}ms · ${testResult.model}（${testResult.protocol === 'openrouter_json' ? 'OpenRouter JSON' : 'OpenAI Multipart'}）${testResult.text_preview ? ` · ${testResult.text_preview}` : ''}`
                : `${testResult.error || '测试失败'}${testResult.latency_ms > 0 ? `（${testResult.latency_ms}ms）` : ''}`}
            </span>
          </div>
        )}

        <div className="provider-preset-grid" role="group" aria-label="常用语音识别模型预设">
          {ASR_PRESETS.map((p) => {
            const selected =
              p.provider === provider &&
              (p.provider === 'custom' || (p.model === model && p.baseURL === baseURL.trim().replace(/\/+$/, '')))
            return (
              <button
                key={p.key}
                type="button"
                className={`provider-preset-card${selected ? ' active' : ''}`}
                aria-pressed={selected}
                disabled={!editable || busy}
                onClick={() => applyPreset(p)}
              >
                <div className="spread" style={{ gap: 6 }}>
                  <strong className="small">{p.label}</strong>
                  {selected ? (
                    <Check size={14} className="provider-preset-check" aria-hidden />
                  ) : p.badge ? (
                    <Tag tone="info">{p.badge}</Tag>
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

        {/* Optional live OpenRouter 36+ ASR model catalog picker */}
        {usingOpenRouter && (
          <div className="stack-sm">
            <div className="spread" style={{ gap: 8 }}>
              <span className="tiny muted">想换其他 OpenRouter 语音模型？（支持 Qwen / Whisper / GPT-4o / Gemini / Voxtral / Deepgram / Scribe 等 36+ 款）</span>
              <Button
                type="button"
                size="sm"
                variant="quiet"
                onClick={() => setCatalogOpen((v) => !v)}
              >
                <Search size={12} /> {catalogOpen ? '收起目录' : '浏览全部 OpenRouter 语音模型'}
              </Button>
            </div>
            {catalogOpen && (
              <div className="stack-sm" style={{ padding: '10px', border: '1px solid var(--sep)', borderRadius: 'var(--r)', background: 'var(--elevated-2)' }}>
                <input
                  className="input"
                  aria-label="筛选 OpenRouter 语音模型"
                  placeholder="搜索语音模型，如 qwen / whisper / gemini / nova / scribe…"
                  value={catalogQuery}
                  onChange={(e) => setCatalogQuery(e.target.value)}
                />
                {catalogLoading ? (
                  <div className="tiny muted row" style={{ gap: 6 }}>
                    <Spinner /> 正在拉取 OpenRouter 实时语音模型目录…
                  </div>
                ) : catalogError ? (
                  <div className="tiny form-error">{catalogError}</div>
                ) : (
                  <div className="provider-preset-scroll stack-sm" style={{ gap: 6 }}>
                    {catalogItems.map((item) => (
                      <button
                        key={item.id}
                        type="button"
                        className={`provider-preset-card${model === item.id ? ' active' : ''}`}
                        onClick={() => {
                          setProvider('openrouter')
                          setBaseURL('https://openrouter.ai/api/v1')
                          setModel(item.id)
                          setName(`OpenRouter · ${item.name.replace(/^[^:]+:\s*/, '')}`)
                          if (item.audio_usd_per_minute !== undefined) {
                            setPricePerMin(String(item.audio_usd_per_minute))
                            setIsFree(item.audio_usd_per_minute === 0)
                          }
                          setCatalogOpen(false)
                        }}
                      >
                        <div className="spread" style={{ gap: 6 }}>
                          <strong className="small">{item.id}</strong>
                          <div className="row" style={{ gap: 4 }}>
                            {item.recommended && <Tag tone="info">推荐</Tag>}
                            <Tag tone="neutral">${item.audio_usd_per_minute ?? 0.004}/分</Tag>
                          </div>
                        </div>
                        <span className="tiny muted">{item.description || item.name}</span>
                      </button>
                    ))}
                  </div>
                )}
              </div>
            )}
          </div>
        )}

        <div className="spread small" style={{ paddingTop: 4 }}>
          <span>启用语音识别</span>
          <Switch label="启用语音识别" checked={enabled} disabled={!editable || busy} onChange={setEnabled} />
        </div>

        <div className="hub-form-grid">
          <label className="stack-sm small">
            语音模型名
            <input
              className="input"
              aria-label="语音识别模型名"
              value={model}
              onChange={(e) => setModel(e.target.value)}
              placeholder="qwen/qwen-audio-3.1-asr-flash"
              required
              disabled={!editable || busy}
            />
          </label>
          <label className="stack-sm small">
            识别语言提示
            <select
              className="input"
              aria-label="语音识别语言"
              value={language}
              onChange={(e) => setLanguage(e.target.value)}
              disabled={!editable || busy}
            >
              {LANGUAGE_OPTIONS.map((opt) => (
                <option key={opt.value} value={opt.value}>
                  {opt.label}
                </option>
              ))}
            </select>
          </label>
        </div>

        <label className="stack-sm small">
          语音接口地址（Base URL）
          <input
            className="input"
            aria-label="语音识别 Base URL"
            type="url"
            value={baseURL}
            onChange={(e) => setBaseURL(e.target.value)}
            placeholder="https://openrouter.ai/api/v1"
            required
            disabled={!editable || busy}
          />
        </label>

        <label className="stack-sm small">
          <span className="row" style={{ gap: 5 }}>
            <KeyRound size={13} aria-hidden />
            <span>语音 API Key</span>
            {local ? (
              <Tag tone="success">本地免填</Tag>
            ) : canInheritORKey && !canKeepExistingKey ? (
              <Tag tone="success">已自动关联 OpenRouter 主密钥，可留空</Tag>
            ) : canKeepExistingKey ? (
              <span className="tiny muted">（留空保留当前密钥）</span>
            ) : null}
          </span>
          <input
            className="input"
            aria-label="语音识别 API Key"
            type="password"
            autoComplete="new-password"
            value={apiKey}
            onChange={(e) => setApiKey(e.target.value)}
            placeholder={
              local
                ? '本地服务可留空'
                : canInheritORKey
                  ? '留空自动复用 OpenRouter 主密钥，也可单独覆盖'
                  : canKeepExistingKey
                    ? '留空保留当前密钥'
                    : usingOpenRouter
                      ? 'sk-or-v1-...'
                      : 'sk-...'
            }
            disabled={!editable || busy}
          />
        </label>

        <div className="row" style={{ gap: 12, alignItems: 'flex-end', flexWrap: 'wrap' }}>
          <label className="stack-sm small grow">
            估算单价（$ / 分钟）
            <input
              className="input"
              aria-label="语音识别单价"
              type="number"
              min="0"
              step="any"
              value={isFree ? '0' : pricePerMin}
              onChange={(e) => setPricePerMin(e.target.value)}
              disabled={!editable || busy || isFree}
            />
          </label>
          <label className="hub-check-inline" style={{ paddingBottom: 8 }}>
            <input
              type="checkbox"
              checked={isFree}
              onChange={(e) => {
                setIsFree(e.target.checked)
                if (e.target.checked) setPricePerMin('0')
              }}
              disabled={!editable || busy}
            />
            <span className="small">免费 / 不计费</span>
          </label>
          {provider === 'custom' && (
            <label className="hub-check-inline" style={{ paddingBottom: 8 }}>
              <input
                type="checkbox"
                checked={local}
                onChange={(e) => setLocal(e.target.checked)}
                disabled={!editable || busy}
              />
              <span className="small">本机 / 内网地址</span>
            </label>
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
        {!editable && <p className="callout">服务端需配置 PCAS_MODEL_SETTINGS_FILE 后才能在此保存语音识别配置。</p>}

        <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
          <Button type="submit" variant="primary" size="sm" disabled={!editable || busy}>
            {busy ? '保存中…' : '保存语音识别配置'}
          </Button>
          {status?.available && (
            <Button type="button" size="sm" variant="quiet" disabled={busy || testing} onClick={() => void runTest()}>
              <FlaskConical size={13} /> {testing ? '测试中…' : '保存后测连通'}
            </Button>
          )}
        </div>
      </form>
    </DAppChannelCard>
  )
}
