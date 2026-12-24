import { useCallback, useEffect, useState } from 'react'
import { Database } from 'lucide-react'
import { api } from '../store/api'
import { useStore } from '../store/context'
import { DAppChannelCard } from './settings/DAppChannelCard'
import { Button, Progress, Switch, Tag } from './ui'

interface ShadowStatusView {
  activeVectorStore?: 'legacy' | 'halfvec3072'
  activeModel?: string
  shadowModel?: string
  legacyCount?: number
  halfvec3072Count?: number
  totalRecords?: number
  completedRecords?: number
  ready?: boolean
}

interface Connection {
  base_url: string
  model: string
  input_usd_per_million?: number
  output_usd_per_million?: number
  input_cny_per_million?: number
  output_cny_per_million?: number
  default: boolean
  key_configured: boolean
}
interface Configuration { editable: boolean; text: Connection; embedding: Connection }

function readInputPrice(c: Connection): number {
  return c.input_usd_per_million ?? c.input_cny_per_million ?? 0
}

function readOutputPrice(c: Connection): number {
  return c.output_usd_per_million ?? c.output_cny_per_million ?? 0
}

function isOpenRouterEndpoint(raw: string): boolean {
  try {
    const h = new URL(raw).hostname.toLowerCase()
    return h === 'openrouter.ai' || h.endsWith('.openrouter.ai')
  } catch {
    return false
  }
}

const EMBEDDING_QUICK_PRESETS = [
  { label: 'OpenRouter · Qwen3 8B', base_url: 'https://openrouter.ai/api/v1', model: 'qwen/qwen3-embedding-8b', input: 0.01 },
  { label: 'OpenRouter · OpenAI Small', base_url: 'https://openrouter.ai/api/v1', model: 'openai/text-embedding-3-small', input: 0.02 },
  { label: 'OpenRouter · BGE-M3', base_url: 'https://openrouter.ai/api/v1', model: 'baai/bge-m3', input: 0.01 },
  { label: 'OpenRouter · Nemotron 免费', base_url: 'https://openrouter.ai/api/v1', model: 'nvidia/nemotron-3.5-embed-8b:free', input: 0 },
  { label: 'OpenAI', base_url: 'https://api.openai.com/v1', model: 'text-embedding-3-small', input: 0.02 },
  { label: '硅基流动 BGE-M3', base_url: 'https://api.siliconflow.cn/v1', model: 'BAAI/bge-m3', input: 0.01 },
  { label: '阿里百炼', base_url: 'https://dashscope.aliyuncs.com/compatible-mode/v1', model: 'text-embedding-v3', input: 0.1 },
  { label: '智谱 Embedding', base_url: 'https://open.bigmodel.cn/api/paas/v4', model: 'embedding-3', input: 0.07 },
  { label: 'Jina AI', base_url: 'https://api.jina.ai/v1', model: 'jina-embeddings-v3', input: 0.02 },
  { label: 'Voyage AI', base_url: 'https://api.voyageai.com/v1', model: 'voyage-3-lite', input: 0.02 },
  { label: '本地 Ollama', base_url: 'http://127.0.0.1:11434/v1', model: 'bge-m3', input: 0.000001 },
]

function ConnectionForm({
  role,
  value,
  editable,
  openRouterKeyAvailable,
  onSaved,
}: {
  role: 'text' | 'embedding'
  value: Connection
  editable: boolean
  openRouterKeyAvailable: boolean
  onSaved: () => Promise<void>
}) {
  const { refresh: refreshWorkspace } = useStore()
  const [prevValue, setPrevValue] = useState(value)
  const [draft, setDraft] = useState<Connection>({
    ...value,
    input_usd_per_million: readInputPrice(value),
    output_usd_per_million: readOutputPrice(value),
  })
  const [key, setKey] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  if (prevValue !== value) {
    setPrevValue(value)
    setDraft({
      ...value,
      input_usd_per_million: readInputPrice(value),
      output_usd_per_million: readOutputPrice(value),
    })
  }

  const embedding = role === 'embedding'
  const label = embedding ? '向量' : '文本 API'
  const isOR = isOpenRouterEndpoint(draft.base_url)
  const canInheritORKey = isOR && openRouterKeyAvailable
  const isFreeModel = draft.model.trim().toLowerCase().endsWith(':free')

  async function save() {
    setBusy(true); setError(''); setNotice('')
    try {
      const saved = await api<Connection>(`/v1/models/openai/${role}`, {
        base_url: draft.base_url,
        model: draft.model,
        api_key: key,
        input_usd_per_million: readInputPrice(draft),
        output_usd_per_million: readOutputPrice(draft),
        default: draft.default,
      })
      setDraft({
        ...saved,
        input_usd_per_million: readInputPrice(saved),
        output_usd_per_million: readOutputPrice(saved),
      })
      setKey('')
      setNotice(embedding ? '向量接入已保存，可补建现有资料的向量。' : 'API 接入已保存，可在副手中使用。')
      await onSaved(); await refreshWorkspace()
    } catch (e) { setError(e instanceof Error ? e.message : '保存失败') }
    finally { setBusy(false) }
  }
  async function clearConnection() {
    setBusy(true); setError(''); setNotice('')
    try {
      await api(`/v1/models/openai/${role}`, undefined, 'DELETE')
      setKey('')
      setNotice(embedding ? '已清除向量接入。' : '已清除内置文本 API 接入。')
      await onSaved(); await refreshWorkspace()
    } catch (e) { setError(e instanceof Error ? e.message : '清除失败') }
    finally { setBusy(false) }
  }
  async function rebuild() {
    setBusy(true); setError(''); setNotice('')
    try {
      const result = await api<{ queued: number }>('/v1/models/embeddings/rebuild', {})
      setNotice(`已排队 ${result.queued} 项资料，后台按每日预算补建缺失向量。`)
    } catch (e) { setError(e instanceof Error ? e.message : '重建失败') }
    finally { setBusy(false) }
  }
  return <form className="stack-sm conn-form" onSubmit={e => { e.preventDefault(); void save() }}>
      <div className="spread"><h4>{embedding ? '向量模型：按意思搜索资料用' : '内置默认按量对话接口（openai-api）'}</h4>
        <Tag tone={draft.key_configured ? 'info' : undefined}>{draft.key_configured ? '已填密钥' : '还没填密钥'}</Tag>
      </div>
      <p className="small muted">{embedding ? 'OpenAI / OpenRouter 兼容的向量接口。没有它，资料仍能按原文搜到；换模型后需补建现有资料的向量。' : '仅用于配置内置兜底的 openai-api 通道；添加 DeepSeek、Gemini、Claude、OpenRouter、Ollama 等厂家请统一使用上方「+ 添加模型供应商」，保存后可在上方行内直接点「测试连通」。'}</p>
      {embedding && (
        <div className="row" role="group" style={{ gap: 6, flexWrap: 'wrap' }} aria-label="常用向量模型厂家预设">
          <span className="tiny muted">快速预设：</span>
          {EMBEDDING_QUICK_PRESETS.map((p) => (
            <button
              key={p.label}
              type="button"
              className={`provider-model-chip${draft.base_url === p.base_url && draft.model === p.model ? ' on' : ''}`}
              disabled={!editable || busy}
              onClick={() => setDraft({ ...draft, base_url: p.base_url, model: p.model, input_usd_per_million: p.input, output_usd_per_million: 0 })}
            >
              {p.label}
            </button>
          ))}
        </div>
      )}
      <label className="stack-sm small">{label} Base URL
        <input className="input" aria-label={`${label} Base URL`} value={draft.base_url} onChange={e => setDraft({ ...draft, base_url: e.target.value })} type="url" required disabled={!editable || busy} />
      </label>
      <label className="stack-sm small">{label} API Key
        <input
          className="input"
          aria-label={`${label} API Key`}
          value={key}
          onChange={e => setKey(e.target.value)}
          type="password"
          autoComplete="new-password"
          placeholder={
            canInheritORKey
              ? '留空自动复用 OpenRouter 主密钥，也可单独覆盖'
              : draft.key_configured
                ? '留空保留当前密钥'
                : '填写 API Key'
          }
          required={!draft.key_configured && !canInheritORKey}
          disabled={!editable || busy}
        />
      </label>
      <label className="stack-sm small">{label}模型
        <input className="input" aria-label={`${label}模型`} value={draft.model} onChange={e => setDraft({ ...draft, model: e.target.value })} required disabled={!editable || busy} />
      </label>
      <div className="row">
        <label className="stack-sm small">输入预算单价（$ / 百万 token）
          <input
            className="input"
            aria-label={`${label}输入单价`}
            type="number"
            min={isFreeModel ? '0' : '0.000001'}
            step="any"
            required
            value={readInputPrice(draft)}
            onChange={e => setDraft({ ...draft, input_usd_per_million: Number(e.target.value) })}
            disabled={!editable || busy}
          />
        </label>
        {!embedding && <label className="stack-sm small">输出预算单价（$ / 百万 token）
          <input
            className="input"
            aria-label="文本 API输出单价"
            type="number"
            min="0"
            step="any"
            required
            value={readOutputPrice(draft)}
            onChange={e => setDraft({ ...draft, output_usd_per_million: Number(e.target.value) })}
            disabled={!editable || busy}
          />
        </label>}
      </div>
      {!embedding && <div className="spread small"><span>默认用它来做副手的活和读新资料<span className="muted aside">点「保存」后才生效</span></span><Switch label="API 作为默认入口" checked={draft.default} onChange={v => setDraft({ ...draft, default: v })} /></div>}
      <p className="tiny muted">单价以美元估算每日花费，请按供应商实际价格填。密钥只存在服务端；换地址要重新填密钥（OpenRouter 共享主密钥可自动复用）。</p>
      {error && <p className="form-error" role="alert">{error}</p>}
      {notice && <p className="callout" role="status">{notice}</p>}
      {!editable && <p className="callout">服务端需配置 PCAS_MODEL_SETTINGS_FILE 后才能在此保存接入信息。</p>}
      <div className="row" style={{ flexWrap: 'wrap' }}>
        <Button type="submit" variant="primary" size="sm" disabled={!editable || busy}>{busy ? '处理中…' : `保存${label}接入`}</Button>
        {embedding && <Button type="button" size="sm" disabled={!draft.key_configured || busy} onClick={() => void rebuild()}>补建现有资料向量</Button>}
        {draft.key_configured && (
          <Button type="button" variant="quiet" size="sm" disabled={!editable || busy} onClick={() => void clearConnection()}>
            清除{label}接入
          </Button>
        )}
      </div>
    </form>
}

export function OpenAIConnection({
  refreshSignal = 0,
  openRouterKeyAvailable = false,
}: {
  refreshSignal?: number
  openRouterKeyAvailable?: boolean
}) {
  const [configuration, setConfiguration] = useState<Configuration | null>(null)
  const [shadow, setShadow] = useState<ShadowStatusView | null>(null)
  const [shadowBusy, setShadowBusy] = useState(false)
  const [shadowMsg, setShadowMsg] = useState('')
  const [error, setError] = useState('')
  const refresh = useCallback(async () => {
    try { setConfiguration(await api<Configuration>('/v1/models/openai')); setError('') }
    catch (e) { setError(e instanceof Error ? e.message : '读取 API 配置失败') }
    try {
      const st = await api<ShadowStatusView>('/v1/models/embeddings/shadow')
      if (st && typeof st.activeVectorStore === 'string') setShadow(st)
    } catch {
      // Shadow endpoint is optional when Gemini embedding provider is unconfigured.
    }
  }, [])
  // Hydrate connection metadata after the server request completes.
  // eslint-disable-next-line react-hooks/set-state-in-effect
  useEffect(() => { void refresh() }, [refresh, refreshSignal])

  const startShadow = async () => {
    setShadowBusy(true); setShadowMsg(''); setError('')
    try {
      const st = await api<ShadowStatusView>('/v1/models/embeddings/shadow/start', {})
      setShadow(st)
      setShadowMsg('已启动 Gemini Embedding 2 五折 Batch API 后台影子回填。')
    } catch (e) {
      setError(e instanceof Error ? e.message : '启动 3072 维影子回填失败')
    } finally {
      setShadowBusy(false)
    }
  }

  const cutoverShadow = async (target: 'halfvec3072' | 'legacy') => {
    setShadowBusy(true); setShadowMsg(''); setError('')
    try {
      const st = await api<ShadowStatusView>('/v1/models/embeddings/shadow/cutover', { target })
      setShadow(st)
      setShadowMsg(target === 'halfvec3072' ? '已无感切换至 3072 维半精度多模态向量索引。' : '已切回传统向量索引。')
    } catch (e) {
      setError(e instanceof Error ? e.message : '切换向量索引失败')
    } finally {
      setShadowBusy(false)
    }
  }

  const text = configuration?.text
  const emb = configuration?.embedding
  const halfActive = shadow?.activeVectorStore === 'halfvec3072'
  const totalRec = shadow?.totalRecords ?? 0
  const doneRec = shadow?.completedRecords ?? 0
  const shadowPct = totalRec > 0 ? Math.round((doneRec / totalRec) * 100) : 0
  const anyConfigured = Boolean(halfActive || emb?.key_configured || text?.key_configured)
  const summary = error
    ? '读取失败'
    : !configuration
      ? '正在读取…'
      : halfActive
        ? `3072 维半精度已生效 · ${shadow?.activeModel || 'Gemini Embedding 2'}`
        : text?.key_configured
          ? `已填密钥 · ${text.model}${emb?.key_configured ? '' : ' · 向量还没填'}`
          : emb?.key_configured
            ? `已配向量 · ${emb.model}`
            : '还没填密钥'
  const badgeLabel = error
    ? '异常'
    : halfActive
      ? '3072 维已生效'
      : shadow?.shadowModel && totalRec > 0 && !shadow.ready
        ? `回填 ${shadowPct}%`
        : anyConfigured
          ? '已配置'
          : '待配置'

  return (
    <DAppChannelCard
      icon={<Database size={16} />}
      title="语义向量与接口"
      statusLabel={badgeLabel}
      statusTone={error ? 'danger' : halfActive || emb?.key_configured ? 'success' : anyConfigured ? 'info' : 'neutral'}
      summary={summary}
      actionLabel="配置向量与密钥"
      triggerAriaLabel={`按量计费接口 · ${summary}`}
      sheetTitle="语义向量与按量接口"
    >
      <div className="stack-sm">
        <div className="conn-form stack-sm">
          <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
            <strong>Gemini Embedding 2 · 3072 维半精度影子索引</strong>
            <Tag tone={halfActive ? 'success' : shadow?.ready ? 'info' : 'neutral'}>
              {halfActive ? '当前生效：halfvec(3072)' : shadow?.ready ? '回填完成，可切流' : '当前生效：传统向量'}
            </Tag>
          </div>
          <p className="tiny muted">
            基于 Postgres <code>halfvec(3072)</code> HNSW 索引保留满血 3072 维且省一半内存；纯文本自动附检索任务头，照片与原声录音零文字头直传；存量记忆走官方五折 Batch API 后台静默重算。
          </p>
          {shadow && totalRec > 0 && (
            <div className="stack-sm" style={{ gap: 4 }}>
              <div className="spread tiny muted">
                <span>影子回填进度（{doneRec} / {totalRec}）</span>
                <span>{shadowPct}%</span>
              </div>
              <Progress value={Math.min(1, doneRec / totalRec)} />
            </div>
          )}
          {shadowMsg && <p className="callout tiny" role="status">{shadowMsg}</p>}
          <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
            {!halfActive && (
              <Button type="button" size="sm" disabled={shadowBusy} onClick={() => void startShadow()}>
                启动五折影子回填
              </Button>
            )}
            {!halfActive && shadow?.ready && (
              <Button type="button" size="sm" variant="primary" disabled={shadowBusy} onClick={() => void cutoverShadow('halfvec3072')}>
                切换至 3072 维索引
              </Button>
            )}
            {halfActive && (
              <Button type="button" size="sm" variant="quiet" disabled={shadowBusy} onClick={() => void cutoverShadow('legacy')}>
                退回传统向量索引
              </Button>
            )}
          </div>
        </div>

        <h3 className="fold-name">API 与向量接入</h3>
        <p className="tiny muted">主要在此配置语义搜索用的向量模型；添加任意对话模型厂家请使用页面右上角「添加模型供应商」。</p>
        {error && <p className="form-error" role="alert">{error}</p>}
        {configuration && (
          <>
            <ConnectionForm role="embedding" value={configuration.embedding} editable={configuration.editable} openRouterKeyAvailable={openRouterKeyAvailable} onSaved={refresh} />
            <ConnectionForm role="text" value={configuration.text} editable={configuration.editable} openRouterKeyAvailable={openRouterKeyAvailable} onSaved={refresh} />
          </>
        )}
      </div>
    </DAppChannelCard>
  )
}
