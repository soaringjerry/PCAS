import { useCallback, useEffect, useState } from 'react'
import {
  Check,
  EyeOff,
  GitBranch,
  GitMerge,
  RefreshCw,
  RotateCcw,
  Scissors,
  Sparkles,
  Tag as TagIcon,
  X,
} from 'lucide-react'
import { api } from '../store/api'
import { Button, Spinner, Tag } from './ui'

export interface OntologyHealthMetrics {
  score: number
  totalEntities: number
  connectedEntities: number
  orphanEntities: number
  hierarchyLinks: number
  crossTypeDuplicates: number
  genericLabels: number
  hiddenEntities: number
  unknownEntities: number
}

export interface SplitTargetPreview {
  targetEntityId: string
  targetName: string
  targetKind: string
  claimCount: number
  conversationTitles?: string[]
}

export interface OntologyProposal {
  id: string
  action: 'merge' | 'reparent' | 'split_by_source' | 'retype' | 'hide'
  sourceEntityId: string
  sourceName: string
  sourceKind: string
  sourceCount: number
  targetEntityId?: string
  targetName?: string
  targetKind?: string
  targetCount?: number
  payload: {
    relationType?: string
    newType?: string
    hidden?: boolean
    splitTargets?: SplitTargetPreview[]
    unmatchedCount?: number
    sharedConvs?: number
    totalConvs?: number
  }
  reason: string
  confidence: number
  origin: string
  state: 'pending' | 'applied' | 'dismissed' | 'undone'
  createdAt: string
  appliedAt?: string
  undoneAt?: string
}

export interface OntologyAuditReport {
  metrics: OntologyHealthMetrics
  pending: OntologyProposal[]
  applied: OntologyProposal[]
  dismissed: number
}

interface OntologyAIAuditResult {
  report: OntologyAuditReport
  added: number
  provider: string
  model: string
  inputTokens: number
  outputTokens: number
  cost: number
  durationMs: number
}

interface UnknownSweepResult {
  report: OntologyAuditReport
  scannedUnknowns: number
  proposedRetypes: number
  proposedMerges: number
  autoApplied: number
  appliedProposalIds: string[]
  remainingUnknowns: number
  sampleProposals?: OntologyProposal[]
  cost: number
  inputTokens: number
  outputTokens: number
  aiIncomplete?: boolean
  skipped?: number
}

const KIND_LABELS: Record<string, { label: string; color: string }> = {
  unknown: { label: '待定型', color: '#94a3b8' },
  area: { label: '领域', color: '#16a34a' },
  project: { label: '工作室', color: '#0071e3' },
  person: { label: '人物', color: '#7c3aed' },
  place: { label: '地点', color: '#ea580c' },
  topic: { label: '话题', color: '#0891b2' },
  organization: { label: '机构', color: '#64748b' },
}

const ACTION_META: Record<string, { label: string; tone: 'info' | 'success' | 'warning' | 'neutral' }> = {
  split_by_source: { label: '按对话拆分归位', tone: 'warning' },
  merge: { label: '合并同名重复', tone: 'info' },
  reparent: { label: '建立父子层级', tone: 'success' },
  retype: { label: '修正类型', tone: 'info' },
  hide: { label: '折叠孤立长尾', tone: 'neutral' },
}

function ActionIcon({ action }: { action: OntologyProposal['action'] }) {
  switch (action) {
    case 'split_by_source':
      return <Scissors size={14} />
    case 'merge':
      return <GitMerge size={14} />
    case 'reparent':
      return <GitBranch size={14} />
    case 'retype':
      return <TagIcon size={14} />
    default:
      return <EyeOff size={14} />
  }
}

export function OntologyCuratorModal({
  open,
  onClose,
  onMutated,
}: {
  open: boolean
  onClose: () => void
  onMutated: () => void
}) {
  const [report, setReport] = useState<OntologyAuditReport | null>(null)
  const [loading, setLoading] = useState(false)
  const [aiBusy, setAiBusy] = useState(false)
  const [busyId, setBusyId] = useState('')
  const [batchBusy, setBatchBusy] = useState(false)
  const [sweepBusy, setSweepBusy] = useState<'preview' | 'apply' | 'undo' | null>(null)
  const [sweepIds, setSweepIds] = useState<string[]>([])
  const [samples, setSamples] = useState<OntologyProposal[]>([])
  const [useAI, setUseAI] = useState(true)
  const busy = loading || aiBusy || batchBusy || !!busyId || !!sweepBusy
  const [tab, setTab] = useState<'pending' | 'applied'>('pending')
  const [actionFilter, setActionFilter] = useState<string>('all')
  const [error, setError] = useState('')
  const [toast, setToast] = useState('')

  const loadAudit = useCallback(async (refresh: boolean) => {
    setSamples([])
    setLoading(true)
    setError('')
    try {
      const res = await api<OntologyAuditReport>(`/v1/workspace/knowledge/audit${refresh ? '?refresh=true' : ''}`)
      setReport(res)
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    if (!open) return
    let alive = true
    api<OntologyAuditReport>('/v1/workspace/knowledge/audit?refresh=true')
      .then((res) => {
        if (!alive) return
        setReport(res)
        setError('')
        setSamples([])
        setToast('')
        setLoading(false)
      })
      .catch((e: Error) => {
        if (!alive) return
        setError(e.message)
        setLoading(false)
      })
    return () => {
      alive = false
    }
  }, [open])

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open, onClose])

  if (!open) return null

  const applyOne = async (p: OntologyProposal) => {
    setBusyId(p.id)
    setError('')
    setToast('')
    try {
      await api(`/v1/workspace/knowledge/proposals/${p.id}/apply`, undefined, 'POST')
      setToast(`已应用「${p.sourceName}」的结构整理（随时可在已执行记录一键撤销）`)
      await loadAudit(false)
      onMutated()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusyId('')
    }
  }

  const dismissOne = async (p: OntologyProposal) => {
    setBusyId(p.id)
    setError('')
    try {
      await api(`/v1/workspace/knowledge/proposals/${p.id}/dismiss`, undefined, 'POST')
      await loadAudit(false)
      onMutated()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusyId('')
    }
  }

  const undoOne = async (p: OntologyProposal) => {
    setBusyId(p.id)
    setError('')
    setToast('')
    try {
      await api(`/v1/workspace/knowledge/proposals/${p.id}/undo`, undefined, 'POST')
      setSweepIds((ids) => ids.filter((id) => id !== p.id))
      setToast(`已完整撤销「${p.sourceName}」的整理操作`)
      await loadAudit(false)
      onMutated()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusyId('')
    }
  }

  const applyHighConfidence = async () => {
    setBatchBusy(true)
    setError('')
    setToast('')
    try {
      const res = await api<{ applied: number; skipped: number }>('/v1/workspace/knowledge/proposals/apply-batch', {
        minConfidence: 0.88,
        actions: ['split_by_source', 'merge', 'reparent', 'retype'],
      })
      setToast(`已一键应用 ${res.applied} 条高置信度结构整理，图谱已实时刷新（均支持随时撤销）`)
      await loadAudit(true)
      onMutated()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBatchBusy(false)
    }
  }

  const runAIDeepAudit = async () => {
    setSamples([])
    setAiBusy(true)
    setError('')
    setToast('')
    try {
      const res = await api<OntologyAIAuditResult>('/v1/workspace/knowledge/audit/ai', undefined, 'POST')
      setReport(res.report)
      const tok = res.inputTokens + res.outputTokens
      const costStr = res.cost > 0 ? ` · $${res.cost.toFixed(4)}` : ''
      const tokStr = tok > 0 ? ` · ${tok} tokens` : ''
      setToast(
        res.added > 0
          ? `AI 深度巡检完成（${res.model || res.provider}${tokStr}${costStr}）：新发现 ${res.added} 条语义层级/同义合并建议，请按需勾选应用`
          : `AI 深度巡检完成（${res.model || res.provider}${tokStr}${costStr}）：当前语义结构已非常规整，未发现新的高置信度结构问题`,
      )
      onMutated()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setAiBusy(false)
    }
  }

  const runSweep = async (dryRun: boolean) => {
    setSweepBusy(dryRun ? 'preview' : 'apply')
    setError('')
    setToast('')
    setSamples([])
    try {
      const res = await api<UnknownSweepResult>('/v1/workspace/knowledge/audit/unknowns', {
        dryRun, autoApply: !dryRun, useAI,
      })
      setReport(res.report)
      setSamples(res.sampleProposals ?? [])
      const tokens = res.inputTokens + res.outputTokens
      const summary = [
        dryRun ? '预览完成，未保存提案或修改图谱' : `已自动应用 ${res.autoApplied} 条`,
        `扫描 ${res.scannedUnknowns} 个待定型，建议定型 ${res.proposedRetypes} 个、合并 ${res.proposedMerges} 个`,
        `剩余待定型 ${res.remainingUnknowns} 个`,
        res.skipped && `跳过 ${res.skipped} 条`,
        res.aiIncomplete && 'AI 未完成全部扫描',
        tokens > 0 && `${tokens} tokens`,
        res.cost > 0 && `$${res.cost.toFixed(4)}`,
      ]
      setToast(summary.filter(Boolean).join(' · '))
      if (!dryRun) {
        if (res.appliedProposalIds.length > 0) {
          setSweepIds(res.appliedProposalIds)
          setTab('applied')
        } else {
          setTab('pending')
          setActionFilter('all')
        }
        onMutated()
      }
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setSweepBusy(null)
    }
  }

  const undoSweep = async () => {
    setSweepBusy('undo')
    setToast('')
    setError('')
    let undone = 0
    try {
      // Merges can depend on an earlier retype or share the same keeper.
      for (const id of [...sweepIds].reverse()) {
        await api(`/v1/workspace/knowledge/proposals/${id}/undo`, undefined, 'POST')
        undone++
      }
      setToast(`已撤销本次清洗的 ${undone} 条改动`)
    } catch (e) {
      await loadAudit(false)
      setError(`已撤销 ${undone} 条，剩余 ${sweepIds.length - undone} 条可重试。${(e as Error).message}`)
    } finally {
      setSweepIds(sweepIds.slice(0, sweepIds.length - undone))
      if (undone === sweepIds.length) await loadAudit(false)
      if (undone > 0) onMutated()
      setSweepBusy(null)
    }
  }

  const pendingList = (report?.pending ?? []).filter((p) => actionFilter === 'all' || p.action === actionFilter)
  const highConfCount = (report?.pending ?? []).filter(
    (p) =>
      p.confidence >= 0.88 &&
      (p.action === 'split_by_source' || p.action === 'merge' || p.action === 'reparent' || p.action === 'retype'),
  ).length

  const metrics = report?.metrics
  const scoreTone = !metrics ? 'info' : metrics.score >= 82 ? 'success' : metrics.score >= 62 ? 'info' : 'warning'

  return (
    <div className="gkg-modal-backdrop" role="dialog" aria-modal="true" aria-label="图谱智能整理台" onClick={onClose}>
      <div className="gkg-modal" onClick={(e) => e.stopPropagation()}>
        <div className="gkg-modal-head">
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <div className="gkg-modal-icon">
              <Sparkles size={18} />
            </div>
            <div>
              <h2 style={{ margin: 0, fontSize: 18, fontWeight: 700 }}>记忆图谱智能整理台</h2>
              <p className="small muted" style={{ margin: '2px 0 0' }}>
                扫描待定型与重复实体，整理层级和记忆归属。可在「已执行」中撤销改动。
              </p>
            </div>
          </div>
          <button type="button" className="gkg-ctrl-btn" aria-label="关闭整理台" onClick={onClose}>
            <X size={18} />
          </button>
        </div>

        {/* Health Score & Metrics Bar */}
        {metrics && (
          <div className="gkg-health-strip">
            <div className={`gkg-score-badge ${scoreTone}`}>
              <span className="gkg-score-num">{metrics.score}</span>
              <span className="gkg-score-lbl">图谱健康分</span>
            </div>
            <div className="gkg-health-kpis">
              <div className="gkg-kpi">
                <strong>{metrics.connectedEntities}</strong> / {metrics.totalEntities}
                <span>已连通节点</span>
              </div>
              <div className="gkg-kpi">
                <strong>{metrics.hierarchyLinks}</strong>
                <span>父子层级边</span>
              </div>
              <div className="gkg-kpi">
                <strong>{metrics.unknownEntities ?? 0}</strong>
                <span>待定型</span>
              </div>
              <div className="gkg-kpi">
                <strong>{metrics.crossTypeDuplicates}</strong>
                <span>跨类型重复</span>
              </div>
              <div className="gkg-kpi">
                <strong>{metrics.genericLabels}</strong>
                <span>泛化子标签</span>
              </div>
            </div>
            <div className="gkg-health-actions">
              <Button size="sm" onClick={() => void loadAudit(true)} disabled={busy}>
                <RefreshCw size={13} /> 快速扫描
              </Button>
              <Button
                size="sm"
                onClick={() => void runAIDeepAudit()}
                disabled={busy}
                title="消耗约 1 次轻量调用，用线上生产 AI 深度识别课程子作业归属、语义同义词与错放类型"
              >
                <Sparkles size={13} /> {aiBusy ? 'AI 巡检中…' : 'AI 深度巡检'}
              </Button>
              {highConfCount > 0 && (
                <Button size="sm" variant="primary" onClick={() => void applyHighConfidence()} disabled={busy}>
                  <Check size={13} /> 一键应用高置信度 ({highConfCount})
                </Button>
              )}
            </div>
          </div>
        )}

        {metrics && (
          <div className="gkg-sweep">
            <div className="gkg-health-actions">
              <Button size="sm" variant="primary" disabled={busy} onClick={() => void runSweep(false)}>
                <GitMerge size={13} /> {sweepBusy === 'apply' ? '清洗中…' : '一键清洗待定型与双胞胎'}
              </Button>
              <Button size="sm" disabled={busy} onClick={() => void runSweep(true)}>
                {sweepBusy === 'preview' ? '扫描中…' : '仅扫描预览'}
              </Button>
              <label className="small">
                <input type="checkbox" checked={useAI} disabled={busy} onChange={(e) => setUseAI(e.target.checked)} /> AI 辅助
              </label>
              {sweepIds.length > 0 && (
                <Button size="sm" disabled={busy} onClick={() => void undoSweep()}>
                  <RotateCcw size={13} /> {sweepBusy === 'undo' ? '撤销中…' : '批量撤销本次自动清洗'} ({sweepIds.length})
                </Button>
              )}
            </div>
            <span className="small muted">
              仅自动应用置信度 ≥ 90% 的定型和合并建议。{useAI ? '预览和清洗分别最多调用 AI 12 次，可能产生费用。' : '仅使用规则，不调用 AI。'}
            </span>
          </div>
        )}
        {toast && <div role="status" className="gkg-banner success">{toast}</div>}
        {samples.length > 0 && (
          <details className="gkg-samples">
            <summary>查看预览示例（{samples.length} 条）</summary>
            {samples.map((p) => (
              <div key={p.sourceEntityId}>
                {p.sourceName} → {p.targetName ?? KIND_LABELS[p.payload.newType ?? '']?.label} · {Math.round(p.confidence * 100)}% · {p.reason}
              </div>
            ))}
          </details>
        )}
        {error && <div className="gkg-banner error">{error}</div>}

        {/* Tabs & Action Filter */}
        <div className="gkg-modal-tabs">
          <div style={{ display: 'flex', gap: 6 }}>
            <button
              type="button"
              className={`gkg-pill${tab === 'pending' ? ' active' : ''}`}
              onClick={() => setTab('pending')}
            >
              待处理提案 ({report?.pending.length ?? 0})
            </button>
            <button
              type="button"
              className={`gkg-pill${tab === 'applied' ? ' active' : ''}`}
              onClick={() => setTab('applied')}
            >
              已执行 · 可撤销 ({report?.applied.length ?? 0})
            </button>
          </div>
          {tab === 'pending' && (
            <div style={{ display: 'flex', gap: 4, flexWrap: 'wrap' }}>
              {[
                { key: 'all', label: '全部' },
                { key: 'split_by_source', label: '拆分归位' },
                { key: 'merge', label: '合并去重' },
                { key: 'retype', label: '修正类型' },
                { key: 'reparent', label: '父子层级' },
                { key: 'hide', label: '折叠孤立' },
              ].map((f) => (
                <button
                  key={f.key}
                  type="button"
                  className={`gkg-pill${actionFilter === f.key ? ' active' : ''}`}
                  style={{ fontSize: 11.5, padding: '3px 9px' }}
                  onClick={() => setActionFilter(f.key)}
                >
                  {f.label}
                </button>
              ))}
            </div>
          )}
        </div>

        {/* Proposal Cards List */}
        <div className="gkg-modal-body">
          {loading && !report ? (
            <div style={{ display: 'flex', justifyContent: 'center', padding: 48 }}>
              <Spinner />
            </div>
          ) : tab === 'pending' ? (
            pendingList.length === 0 ? (
              <div className="gkg-empty" style={{ minHeight: 200 }}>
                <Sparkles size={24} />
                <strong>当前没有待处理的结构问题</strong>
                <span className="small muted">你的知识图谱结构非常干净；新记忆入库后可随时点右上角「重新扫描」。</span>
              </div>
            ) : (
              <div className="gkg-prop-list">
                {pendingList.map((p) => {
                  const am = ACTION_META[p.action] ?? ACTION_META.reparent
                  const sm = KIND_LABELS[p.sourceKind] ?? KIND_LABELS.topic
                  const tm = p.targetKind ? KIND_LABELS[p.targetKind] ?? KIND_LABELS.topic : null
                  return (
                    <div key={p.id} className="gkg-prop-card">
                      <div className="gkg-prop-top">
                        <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                          <Tag tone={am.tone}>
                            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                              <ActionIcon action={p.action} /> {am.label}
                            </span>
                          </Tag>
                          <span className="gkg-entity-chip">
                            <span className="gkg-dot" style={{ background: sm.color }} />
                            <strong>{p.sourceName}</strong>
                            <span className="muted">{sm.label} · {p.sourceCount}条</span>
                          </span>
                          {p.payload.newType && <strong>→ {KIND_LABELS[p.payload.newType]?.label}</strong>}
                          {p.targetName && tm && (
                            <>
                              <span className="muted">→</span>
                              <span className="gkg-entity-chip">
                                <span className="gkg-dot" style={{ background: tm.color }} />
                                <strong>{p.targetName}</strong>
                                <span className="muted">{tm.label} · {p.targetCount ?? 0}条</span>
                              </span>
                            </>
                          )}
                          <span className="gkg-conf-badge">{Math.round(p.confidence * 100)}% 置信</span>
                          {p.origin === 'llm_curator' && <span className="gkg-ai-badge">AI 深度发现</span>}
                        </div>
                        <div style={{ display: 'flex', gap: 6, flexShrink: 0 }}>
                          <Button size="sm" variant="primary" disabled={busy} onClick={() => void applyOne(p)}>
                            应用
                          </Button>
                          <Button size="sm" disabled={busy} onClick={() => void dismissOne(p)}>
                            忽略
                          </Button>
                        </div>
                      </div>
                      <p className="gkg-prop-reason">{p.reason}</p>
                      {p.action === 'split_by_source' && p.payload.splitTargets && p.payload.splitTargets.length > 0 && (
                        <div className="gkg-split-preview">
                          {p.payload.splitTargets.map((st) => (
                            <div key={st.targetEntityId} className="gkg-split-chip">
                              <span className="gkg-dot" style={{ background: (KIND_LABELS[st.targetKind] ?? KIND_LABELS.project).color }} />
                              <strong>{st.targetName}</strong>
                              <span className="muted">{st.claimCount} 条记忆</span>
                            </div>
                          ))}
                          {(p.payload.unmatchedCount ?? 0) > 0 && (
                            <span className="small muted">另有 {p.payload.unmatchedCount} 条保持原位</span>
                          )}
                        </div>
                      )}
                    </div>
                  )
                })}
              </div>
            )
          ) : (report?.applied ?? []).length === 0 ? (
            <div className="gkg-empty" style={{ minHeight: 180 }}>
              <span className="muted">还没有已执行的整理记录。</span>
            </div>
          ) : (
            <div className="gkg-prop-list">
              {(report?.applied ?? []).map((p) => {
                const am = ACTION_META[p.action] ?? ACTION_META.reparent
                return (
                  <div key={p.id} className="gkg-prop-card applied">
                    <div className="gkg-prop-top">
                      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                        <Tag tone="neutral">{am.label}</Tag>
                        <strong>{p.sourceName}</strong>
                        {p.payload.newType && <strong>→ {KIND_LABELS[p.payload.newType]?.label}</strong>}
                        {p.targetName && (
                          <>
                            <span className="muted">→</span>
                            <strong>{p.targetName}</strong>
                          </>
                        )}
                        {p.appliedAt && <span className="small muted">{p.appliedAt.slice(0, 16).replace('T', ' ')}</span>}
                      </div>
                      <Button size="sm" disabled={busy} onClick={() => void undoOne(p)}>
                        <RotateCcw size={13} /> 一键撤销
                      </Button>
                    </div>
                    <p className="gkg-prop-reason">{p.reason}</p>
                  </div>
                )
              })}
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
