import { useEffect, useState } from 'react'
import {
  AlertTriangle,
  Brain,
  Check,
  ChevronDown,
  ChevronUp,
  Compass,
  ListTodo,
  Radar,
  RefreshCw,
  Sparkles,
  ThumbsDown,
  X,
} from 'lucide-react'
import { api } from '../store/api'
import { Button, Spinner, Tag } from './ui'

export interface InsightSource {
  claimId?: string
  sourceId?: string
  at?: string
  date?: string
  connector?: string
  title?: string
  excerpt: string
}

export interface GraphInsight {
  id: string
  kind: string
  kindLabel: string
  title: string
  summary: string
  actionHint?: string
  entityId?: string
  entityKey?: string
  entityName?: string
  entityKind?: string
  secondaryEntityId?: string
  secondaryEntityKey?: string
  secondaryEntityName?: string
  secondaryEntityKind?: string
  sampleCount: number
  counterexampleCount: number
  windowDays: number
  confidence: number
  state: 'active' | 'confirmed' | 'dismissed' | 'resolved' | 'expired' | string
  resolvedAt?: string
  resolvedReason?: string
  actionItemId?: string
  metrics?: Record<string, unknown>
  evidence: InsightSource[]
  createdAt: string
  updatedAt: string
}

interface WeaveResult {
  entitiesWoven: number
  relationsSaved?: number
  curationsSaved?: number
  relationsAdded?: number
  curationsAdded?: number
  selectorsSynced: number
  coverageWoven: number
  coverageTotal: number
  provider?: string
  model?: string
  inputTokens?: number
  outputTokens?: number
  durationMs?: number
}

interface DetectiveKindFunnel {
  mined: number
  sent: number
  passed: number
}

interface DetectiveRunResponse {
  candidatesMined: number
  insightsSaved: number
  hypothesesLinked: number
  funnel?: Record<string, DetectiveKindFunnel>
  provider?: string
  model?: string
  inputTokens?: number
  outputTokens?: number
  durationMs?: number
  insights: GraphInsight[]
}

const KIND_TONE: Record<string, { label: string; color: string; bg: string }> = {
  say_do_gap: { label: '言行背离', color: '#dc2626', bg: 'color-mix(in srgb, #dc2626 11%, var(--elevated))' },
  silence_cliff: { label: '断联 / 到期', color: '#d97706', bg: 'color-mix(in srgb, #d97706 12%, var(--elevated))' },
  semantic_bridge: { label: '跨界暗桥', color: '#7c3aed', bg: 'color-mix(in srgb, #7c3aed 12%, var(--elevated))' },
  temporal_resonance: { label: '时间共振', color: '#0284c7', bg: 'color-mix(in srgb, #0284c7 12%, var(--elevated))' },
  structural_hub: { label: '隐藏枢纽', color: '#0d9488', bg: 'color-mix(in srgb, #0d9488 12%, var(--elevated))' },
  conflict_double_bind: { label: '认知矛盾', color: '#be185d', bg: 'color-mix(in srgb, #be185d 11%, var(--elevated))' },
}

export function GraphInsightsDrawer({
  open,
  wovenCount,
  totalNodes,
  focusKey,
  onClose,
  onFocusNode,
  onExpandSubgraph,
  onOpenMemory,
  onMutated,
}: {
  open: boolean
  wovenCount: number
  totalNodes: number
  focusKey: string
  onClose: () => void
  onFocusNode: (key: string) => void
  onExpandSubgraph: (key: string) => void
  onOpenMemory?: (claimId: string) => void
  onMutated: () => void
}) {
  const [stateTab, setStateTab] = useState<'active' | 'confirmed' | 'dismissed' | 'resolved'>('active')
  const [insights, setInsights] = useState<GraphInsight[]>([])
  const [loadedKey, setLoadedKey] = useState('')
  const [refreshTick, setRefreshTick] = useState(0)
  const [error, setError] = useState('')
  const [banner, setBanner] = useState<{ tone: 'success' | 'error'; text: string } | null>(null)
  const [weaving, setWeaving] = useState(false)
  const [scanning, setScanning] = useState(false)
  const [busyId, setBusyId] = useState('')
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})

  const requestKey = `${stateTab}:${refreshTick}`
  const loading = open && loadedKey !== requestKey

  useEffect(() => {
    if (!open) return
    let alive = true
    api<{ insights: GraphInsight[] }>(`/v1/workspace/knowledge/insights?state=${stateTab}`)
      .then((res) => {
        if (!alive) return
        setInsights((res.insights ?? []).filter((i) => i.state === stateTab))
        setError('')
        setLoadedKey(requestKey)
      })
      .catch((e: Error) => {
        if (!alive) return
        setError(e.message || '洞察列表加载失败')
        setLoadedKey(requestKey)
      })
    return () => {
      alive = false
    }
  }, [open, stateTab, requestKey])

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open, onClose])

  if (!open) return null

  const runWeave = async () => {
    setWeaving(true)
    setBanner(null)
    try {
      const res = await api<WeaveResult>('/v1/workspace/knowledge/weave', focusKey ? { focusKey } : {})
      const rels = res.relationsSaved ?? res.relationsAdded ?? 0
      const curations = res.curationsSaved ?? res.curationsAdded ?? 0
      const cov = res.coverageTotal > 0 ? `（全库覆盖 ${res.coverageWoven}/${res.coverageTotal}）` : ''
      const meta = res.model ? ` · ${res.model}` : ''
      setBanner({
        tone: 'success',
        text: `AI 关系编织完成：同步 ${res.selectorsSynced} 条硬标识边，新织入 ${rels} 条有向关系边、${curations} 条整理建议${cov}${meta}`,
      })
      onMutated()
    } catch (e) {
      setBanner({ tone: 'error', text: (e as Error).message || 'AI 编织暂不可用' })
    } finally {
      setWeaving(false)
    }
  }

  const runDetective = async () => {
    setScanning(true)
    setBanner(null)
    try {
      const res = await api<DetectiveRunResponse>('/v1/workspace/knowledge/detective/run', {}, 'POST')
      const meta = res.model ? ` · ${res.model}` : ''
      const funnelParts = res.funnel
        ? Object.entries(res.funnel)
            .filter(([, f]) => f.mined > 0)
            .map(([k, f]) => `${KIND_TONE[k]?.label ?? k} ${f.passed}/${f.sent}`)
        : []
      const funnelText = funnelParts.length > 0 ? `（漏斗：${funnelParts.join('、')}）` : ''
      setBanner({
        tone: 'success',
        text: `侦探扫描完成：统计筛选出 ${res.candidatesMined} 条候选线索，经 AI 反证核验后保留 ${res.insightsSaved} 条证据链洞察、挂接 ${res.hypothesesLinked} 条虚线暗线${funnelText}${meta}`,
      })
      setStateTab('active')
      setInsights((res.insights ?? []).filter((i) => i.state === 'active'))
      onMutated()
    } catch (e) {
      setBanner({ tone: 'error', text: (e as Error).message || '侦探扫描暂不可用' })
    } finally {
      setScanning(false)
    }
  }

  const promoteToTask = async (id: string) => {
    setBusyId(id)
    setBanner(null)
    try {
      const res = await api<{ insight: GraphInsight }>(`/v1/workspace/knowledge/insights/${encodeURIComponent(id)}/act`, {}, 'POST')
      setInsights((prev) => prev.map((item) => (item.id === id ? { ...item, actionItemId: res.insight?.actionItemId || item.actionItemId } : item)))
      setBanner({
        tone: 'success',
        text: '已将该洞察转为工作室待办事项，可在「此刻 / 行动」中跟进',
      })
      onMutated()
    } catch (e) {
      setBanner({ tone: 'error', text: (e as Error).message || '转为待办失败' })
    } finally {
      setBusyId('')
    }
  }

  const submitVerdict = async (id: string, action: 'confirm' | 'dismiss') => {
    setBusyId(id)
    setBanner(null)
    try {
      await api<GraphInsight>(`/v1/workspace/knowledge/insights/${encodeURIComponent(id)}/feedback`, { action })
      setInsights((prev) => prev.filter((item) => item.id !== id))
      setBanner({
        tone: 'success',
        text:
          action === 'confirm'
            ? '已认同为真实认知：对应推测边已晋升为实线事实边'
            : '已标为纯属巧合：系统已永久屏蔽同类误报并移除虚线',
      })
      onMutated()
    } catch (e) {
      setBanner({ tone: 'error', text: (e as Error).message || '反馈提交失败' })
    } finally {
      setBusyId('')
    }
  }

  const coveragePct = totalNodes > 0 ? Math.min(100, Math.round((wovenCount / totalNodes) * 100)) : 0

  return (
    <div className="gkg-modal-backdrop" role="dialog" aria-modal="true" aria-label="图谱情报洞察与 AI 编织">
      <div className="gkg-modal gkg-intel-modal">
        <div className="gkg-modal-head">
          <div style={{ display: 'flex', alignItems: 'center', gap: 11 }}>
            <div className="gkg-modal-icon gkg-intel-icon">
              <Radar size={18} />
            </div>
            <div>
              <h2 style={{ margin: 0, fontSize: 17 }}>图谱侦探情报中心 & AI 编织台</h2>
              <p className="small muted" style={{ margin: '3px 0 0' }}>
                事实实线与侦探虚线严格隔离：每条推测均须附带跨时间原始证据链与反例统计，认同才晋升、否定即永久屏蔽。
              </p>
            </div>
          </div>
          <button type="button" className="gkg-ctrl-btn" aria-label="关闭情报中心" onClick={onClose}>
            <X size={17} />
          </button>
        </div>

        {/* AI Weaver & Detective Action Bar */}
        <div className="gkg-health-strip">
          <div className="gkg-health-kpis">
            <div className="gkg-kpi">
              <span>AI 关系编织覆盖</span>
              <strong>
                {wovenCount} / {totalNodes} <span className="small muted">({coveragePct}%)</span>
              </strong>
            </div>
            <div className="gkg-kpi">
              <span>当前视图洞察</span>
              <strong>{insights.length} 条</strong>
            </div>
          </div>

          <div className="gkg-health-actions">
            <Button size="sm" disabled={weaving || scanning} onClick={() => void runWeave()}>
              <Brain size={13} />
              {weaving ? '编织中…' : focusKey ? 'AI 编织当前邻域' : 'AI 编织图谱关系'}
            </Button>
            <Button size="sm" variant="primary" disabled={scanning || weaving} onClick={() => void runDetective()}>
              <Sparkles size={13} />
              {scanning ? '侦探研判中…' : '运行侦探扫描'}
            </Button>
          </div>
        </div>

        {banner && <div className={`gkg-banner ${banner.tone}`} role="status">{banner.text}</div>}

        <div className="gkg-modal-tabs">
          <div className="gkg-filter-pills" role="tablist" aria-label="洞察核实状态">
            {(
              [
                { id: 'active', label: '待核实推测' },
                { id: 'confirmed', label: '已认同规律' },
                { id: 'resolved', label: '已消解' },
                { id: 'dismissed', label: '已屏蔽巧合' },
              ] as const
            ).map((t) => (
              <button
                key={t.id}
                type="button"
                role="tab"
                aria-selected={stateTab === t.id}
                className={`gkg-pill${stateTab === t.id ? ' active' : ''}`}
                onClick={() => setStateTab(t.id)}
              >
                {t.label}
              </button>
            ))}
          </div>
          <button type="button" className="gkg-pill" onClick={() => setRefreshTick((v) => v + 1)} disabled={loading}>
            <RefreshCw size={12} /> 刷新
          </button>
        </div>

        <div className="gkg-modal-body">
          {loading ? (
            <div style={{ display: 'flex', justifyContent: 'center', padding: 36 }}>
              <Spinner />
            </div>
          ) : error ? (
            <div className="gkg-banner error" role="alert">{error}</div>
          ) : insights.length === 0 ? (
            <div className="gkg-empty" style={{ minHeight: 220 }}>
              <AlertTriangle size={24} />
              <strong>
                {stateTab === 'active'
                  ? '暂无待核实的隐性关联洞察'
                  : stateTab === 'confirmed'
                    ? '还没有已认同的长期模式'
                    : stateTab === 'resolved'
                      ? '还没有已自动消解的线索'
                      : '还没有已屏蔽的巧合记录'}
              </strong>
              <span className="small muted">
                {stateTab === 'active'
                  ? '点击右上角「运行侦探扫描」，系统会对全库记忆做 0-LLM 统计挖掘并经 AI 反证审查，只呈报有充分证据链的发现。'
                  : '在「待核实推测」中点击「一针见血」或「纯属巧合」即可训练你的专属侦探引擎。'}
              </span>
            </div>
          ) : (
            <div className="gkg-prop-list">
              {insights.map((ins) => {
                const tone = KIND_TONE[ins.kind] ?? { label: ins.kindLabel || ins.kind, color: 'var(--blue)', bg: 'var(--elevated)' }
                const isOpen = Boolean(expanded[ins.id])
                const m = ins.metrics ?? {}
                return (
                  <article key={ins.id} className="gkg-insight-card">
                    <div className="gkg-prop-top">
                      <div style={{ display: 'flex', alignItems: 'center', gap: 7, flexWrap: 'wrap' }}>
                        <span className="gkg-insight-kind" style={{ color: tone.color, background: tone.bg }}>
                          {ins.kindLabel || tone.label}
                        </span>
                        <strong style={{ fontSize: 14.5 }}>{ins.title}</strong>
                      </div>
                      <span className="gkg-conf-badge">
                        可信度 {Math.round((ins.confidence || 0) * 100)}%
                      </span>
                    </div>

                    <p className="gkg-prop-reason">{ins.summary}</p>

                    {/* Statistical Proof Strip */}
                    <div className="gkg-proof-strip">
                      <span className="gkg-proof-chip">
                        支持样本 <b>{ins.sampleCount}</b>
                      </span>
                      {ins.counterexampleCount > 0 && (
                        <span className="gkg-proof-chip warn">
                          反例 <b>{ins.counterexampleCount}</b>
                        </span>
                      )}
                      {typeof m.lift === 'number' && m.lift > 0 && (
                        <span className="gkg-proof-chip">
                          Lift <b>{m.lift.toFixed(2)}×</b>
                        </span>
                      )}
                      {typeof m.q_value === 'number' && (
                        <span className="gkg-proof-chip">
                          FDR q=<b>{m.q_value < 0.001 ? '<0.001' : m.q_value.toFixed(3)}</b>
                        </span>
                      )}
                      {typeof m.cosine === 'number' && m.cosine > 0 && (
                        <span className="gkg-proof-chip">
                          语义相似 <b>{Math.round(m.cosine * 100)}%</b>
                        </span>
                      )}
                      {typeof m.mention_count === 'number' && m.mention_count > 0 && (
                        <span className="gkg-proof-chip">
                          提及 <b>{m.mention_count}</b> 次 · 完成 <b>{typeof m.done_count === 'number' ? m.done_count : 0}</b>
                        </span>
                      )}
                      {typeof m.days_since_last === 'number' && m.days_since_last > 0 && (
                        <span className="gkg-proof-chip">
                          已静默 <b>{Math.round(m.days_since_last)}</b> 天
                        </span>
                      )}
                      {typeof m.days_until === 'number' && (
                        <span className="gkg-proof-chip warn">
                          距到期 <b>{Math.round(m.days_until)}</b> 天
                        </span>
                      )}
                      {ins.actionItemId && (
                        <Tag tone="success">已转为待办</Tag>
                      )}
                    </div>

                    {/* Linked Entities (Jump to Graph or 2-Hop Investigation Board) */}
                    {(ins.entityName || ins.secondaryEntityName) && (
                      <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                        {ins.entityKey && ins.entityName && (
                          <button
                            type="button"
                            className="gkg-neighbor-btn"
                            onClick={() => {
                              onClose()
                              onExpandSubgraph(ins.entityKey!)
                            }}
                          >
                            <Compass size={12} /> 案板展开：{ins.entityName}
                          </button>
                        )}
                        {ins.secondaryEntityKey && ins.secondaryEntityName && (
                          <button
                            type="button"
                            className="gkg-neighbor-btn"
                            onClick={() => {
                              onClose()
                              onFocusNode(ins.secondaryEntityKey!)
                            }}
                          >
                            关联实体：{ins.secondaryEntityName}
                          </button>
                        )}
                      </div>
                    )}

                    {ins.actionHint && (
                      <div className="gkg-action-hint">
                        <Tag tone="info">建议</Tag>
                        <span>{ins.actionHint}</span>
                      </div>
                    )}

                    {/* Expandable Source Evidence Timeline */}
                    <div className="gkg-insight-foot">
                      <button
                        type="button"
                        className="gkg-evidence-toggle"
                        onClick={() => setExpanded((prev) => ({ ...prev, [ins.id]: !prev[ins.id] }))}
                      >
                        {isOpen ? <ChevronUp size={13} /> : <ChevronDown size={13} />}
                        原始证据链（{ins.evidence?.length ?? 0} 条）
                      </button>

                      {(stateTab === 'active' || stateTab === 'confirmed') && (
                        <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                          {!ins.actionItemId && (
                            <Button
                              size="sm"
                              disabled={busyId === ins.id}
                              onClick={() => void promoteToTask(ins.id)}
                            >
                              <ListTodo size={13} /> 转为待办
                            </Button>
                          )}
                          {stateTab === 'active' && (
                            <>
                              <Button
                                size="sm"
                                variant="primary"
                                disabled={busyId === ins.id}
                                onClick={() => void submitVerdict(ins.id, 'confirm')}
                              >
                                <Check size={13} /> 一针见血
                              </Button>
                              <Button
                                size="sm"
                                disabled={busyId === ins.id}
                                onClick={() => void submitVerdict(ins.id, 'dismiss')}
                              >
                                <ThumbsDown size={13} /> 纯属巧合
                              </Button>
                            </>
                          )}
                        </div>
                      )}
                    </div>

                    {isOpen && (ins.evidence?.length ?? 0) > 0 && (
                      <ul className="gkg-evidence-list">
                        {ins.evidence.map((ev, idx) => (
                          <li key={`${ins.id}-ev-${idx}`} className="gkg-evidence-item">
                            <div className="gkg-evidence-meta">
                              {(ev.at || ev.date) && <span>{(ev.at || ev.date || '').slice(0, 10)}</span>}
                              {ev.connector && <span>{ev.connector}</span>}
                              {ev.title && <span>{ev.title}</span>}
                            </div>
                            <p>
                              {ev.claimId && onOpenMemory ? (
                                <button
                                  type="button"
                                  className="gkg-evidence-link"
                                  onClick={() => {
                                    onClose()
                                    onOpenMemory(ev.claimId!)
                                  }}
                                >
                                  {ev.excerpt}
                                </button>
                              ) : (
                                ev.excerpt
                              )}
                            </p>
                          </li>
                        ))}
                      </ul>
                    )}
                  </article>
                )
              })}
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
