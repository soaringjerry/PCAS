import { useCallback, useEffect, useState } from 'react'
import { ArrowLeftRight, CircleAlert, Play, RotateCw, Undo2 } from 'lucide-react'
import { APIError, api } from '../../store/api'
import { readProblem } from '../../store/memories'
import { Button, Sheet, Spinner, Tag } from '../ui'

type Store = 'legacy_1536' | 'halfvec_3072'

/** `GET /v1/models/embeddings/shadow`: the 3072-dim shadow index rebuilt beside the live one. */
interface ShadowStatus {
  activeStore: Store
  status: 'idle' | 'running' | 'ready' | 'failed' | string
  total: number
  done: number
  failed?: number
  model?: string
  error?: string
}

const STORE_LABEL: Record<Store, string> = { legacy_1536: 'legacy 1536', halfvec_3072: 'halfvec(3072)' }
const PATH = '/v1/models/embeddings/shadow'

function normalize(raw: Partial<ShadowStatus> | null | undefined): ShadowStatus {
  const n = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) && v >= 0 ? v : 0)
  return {
    activeStore: raw?.activeStore === 'halfvec_3072' ? 'halfvec_3072' : 'legacy_1536',
    status: typeof raw?.status === 'string' ? raw.status : 'idle',
    total: n(raw?.total),
    done: n(raw?.done),
    failed: n(raw?.failed),
    model: typeof raw?.model === 'string' ? raw.model : undefined,
    error: typeof raw?.error === 'string' ? raw.error : undefined,
  }
}

/** Gemini Embedding 2 shadow backfill: progress, start, cut over and roll back. */
export function EmbeddingShadowCard() {
  const [state, setState] = useState<{ phase: 'loading' | 'ready' | 'failed' | 'absent'; data: ShadowStatus | null; problem: string }>({
    phase: 'loading',
    data: null,
    problem: '',
  })
  const [busy, setBusy] = useState(false)
  const [actionError, setActionError] = useState('')
  const [tick, setTick] = useState(0)
  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    let alive = true
    api<Partial<ShadowStatus>>(PATH)
      .then((d) => { if (alive) setState({ phase: 'ready', data: normalize(d), problem: '' }) })
      .catch((e: unknown) => {
        if (!alive) return
        if (e instanceof APIError && (e.status === 404 || e.status === 405 || e.status === 501)) setState({ phase: 'absent', data: null, problem: '' })
        else setState({ phase: 'failed', data: null, problem: readProblem(e) })
      })
    return () => { alive = false }
  }, [tick])

  // Follow a running backfill without a manual refresh.
  const running = state.data?.status === 'running'
  useEffect(() => {
    if (!running) return
    const t = window.setInterval(reload, 5000)
    return () => window.clearInterval(t)
  }, [reload, running])

  const act = async (path: string, body: object) => {
    setBusy(true)
    setActionError('')
    try {
      const next = await api<Partial<ShadowStatus>>(path, body)
      setState({ phase: 'ready', data: normalize(next), problem: '' })
    } catch (e) {
      setActionError(e instanceof Error ? e.message : '操作没成功，请重试。')
    } finally {
      setBusy(false)
    }
  }

  if (state.phase === 'absent') return null
  const d = state.data
  const pct = d && d.total > 0 ? Math.min(100, Math.round((d.done / d.total) * 100)) : 0
  const on3072 = d?.activeStore === 'halfvec_3072'
  const ready = d?.status === 'ready' || (d !== null && d.total > 0 && d.done >= d.total)

  return (
    <Sheet title="Gemini Embedding 2 · 3072 维影子向量" pad>
      <div className="stack-sm emb-shadow" aria-label="3072 维影子向量重算">
        {state.phase === 'loading' && <p className="row muted" role="status"><Spinner />读取中…</p>}
        {state.phase === 'failed' && (
          <p className="form-error" role="alert">
            <CircleAlert size={14} />影子向量状态没读出来：{state.problem}{' '}
            <Button size="sm" icon={<RotateCw size={13} />} onClick={reload}>重试</Button>
          </p>
        )}
        {d && (
          <>
            <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
              <span className="small muted">当前在用</span>
              <Tag tone={on3072 ? 'success' : 'neutral'}>{STORE_LABEL[d.activeStore]}</Tag>
              {d.model && <span className="small muted obs-mono">{d.model}</span>}
              {d.status === 'failed' && <Tag tone="danger">重算失败</Tag>}
            </div>
            <div className="emb-progress" role="progressbar" aria-label="3072 影子重算进度" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct}>
              <span style={{ width: `${pct}%` }} />
            </div>
            <p className="small muted emb-progress-text">
              已重算 {d.done.toLocaleString('en-US')} / {d.total.toLocaleString('en-US')} 条（{pct}%）
              {(d.failed ?? 0) > 0 && `，${d.failed} 条失败`}。走 Gemini Batch API，费用约为实时调用的一半；重算期间旧向量照常服务。
            </p>
            {d.error && <p className="form-error" role="alert"><CircleAlert size={14} />{d.error}</p>}
            <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
              <Button size="sm" icon={<Play size={13} />} disabled={busy || running} onClick={() => void act(`${PATH}/start`, {})}>
                {running ? '重算进行中…' : '启动 3072 影子重算'}
              </Button>
              {!on3072 && (
                <Button size="sm" variant="primary" icon={<ArrowLeftRight size={13} />} disabled={busy || !ready} onClick={() => void act(`${PATH}/cutover`, { target: 'halfvec_3072' })}>
                  切换至满血 3072 向量
                </Button>
              )}
              {on3072 && (
                <Button size="sm" variant="quiet" icon={<Undo2 size={13} />} disabled={busy} onClick={() => void act(`${PATH}/cutover`, { target: 'legacy_1536' })}>
                  回退旧向量
                </Button>
              )}
            </div>
            {actionError && <p className="form-error" role="alert"><CircleAlert size={14} />{actionError}</p>}
          </>
        )}
      </div>
    </Sheet>
  )
}
