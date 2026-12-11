import { useEffect, useState } from 'react'
import { ArrowLeftRight, ArrowRight, CalendarClock, Check, Link2, Radar, ShieldCheck, Trash2, X } from 'lucide-react'
import { api } from '../store/api'
import type { EdgeEvidenceItem, KnowledgeGraphEdge, KnowledgeGraphNode } from './graph/types'
import { Button, Spinner, Tag } from './ui'

const TIER_META: Record<string, { label: string; tone: 'success' | 'info' | 'warning' | 'neutral' }> = {
  fact: { label: '实证事实边', tone: 'success' },
  inferred: { label: 'AI 推演关系边', tone: 'info' },
  selector: { label: '硬标识符关联', tone: 'info' },
  hypothesis: { label: '侦探推测边（虚线）', tone: 'warning' },
}

export function GraphEdgeSheet({
  edge,
  sourceNode,
  targetNode,
  onClose,
  onFocusNode,
  onFindPath,
  onOpenInsights,
  onOpenMemory,
  onMutated,
}: {
  edge: KnowledgeGraphEdge
  sourceNode?: KnowledgeGraphNode
  targetNode?: KnowledgeGraphNode
  onClose: () => void
  onFocusNode: (key: string) => void
  onFindPath: (fromKey: string, toKey: string) => void
  onOpenInsights: () => void
  onOpenMemory?: (claimId: string) => void
  onMutated?: () => void
}) {
  const claimIdsKey = (edge.evidenceClaimIds ?? []).join(',')
  const sourceIdsKey = (edge.evidenceSourceIds ?? []).join(',')
  const hasEvidenceIds = Boolean(claimIdsKey || sourceIdsKey)
  const evidenceKey = `${claimIdsKey}|${sourceIdsKey}`
  const edgeKey = `${edge.id ?? ''}|${edge.source}|${edge.target}|${edge.relationType ?? ''}`

  const [evidenceState, setEvidenceState] = useState<{ key: string; items: EdgeEvidenceItem[] }>({ key: '', items: [] })
  const [actionBusy, setActionBusy] = useState(false)
  const [actionErrState, setActionErrState] = useState<{ key: string; msg: string }>({ key: '', msg: '' })

  const evidenceLoading = hasEvidenceIds && evidenceState.key !== evidenceKey
  const evidenceItems = hasEvidenceIds && evidenceState.key === evidenceKey ? evidenceState.items : []
  const actionError = actionErrState.key === edgeKey ? actionErrState.msg : ''

  useEffect(() => {
    if (!hasEvidenceIds) return
    const ctrl = new AbortController()
    api<{ items: EdgeEvidenceItem[] }>(
      '/v1/workspace/knowledge/edge-evidence',
      {
        claimIds: edge.evidenceClaimIds ?? [],
        sourceIds: edge.evidenceSourceIds ?? [],
      },
      'POST',
      { signal: ctrl.signal },
    )
      .then((res) => {
        setEvidenceState({ key: evidenceKey, items: res.items ?? [] })
      })
      .catch((e: Error) => {
        if (e.name === 'AbortError') return
        setEvidenceState({ key: evidenceKey, items: [] })
      })
    return () => ctrl.abort()
  }, [hasEvidenceIds, evidenceKey, edge.evidenceClaimIds, edge.evidenceSourceIds])

  const runCorrection = async (action: 'confirm' | 'reverse' | 'delete') => {
    if (!edge.id) return
    setActionBusy(true)
    setActionErrState({ key: edgeKey, msg: '' })
    try {
      await api(`/v1/workspace/knowledge/relations/${encodeURIComponent(edge.id)}`, { action })
      onMutated?.()
      onClose()
    } catch (e) {
      setActionErrState({ key: edgeKey, msg: (e as Error).message || '关系边操作失败' })
    } finally {
      setActionBusy(false)
    }
  }

  const tier = TIER_META[edge.epistemicTier ?? ''] ?? {
    label: edge.kind === 'hierarchy' ? '显式层级边' : edge.kind === 'conversation' ? '同对话共现' : '记忆共现关联',
    tone: 'neutral' as const,
  }
  const verb = edge.label || edge.relationType || (edge.kind === 'hierarchy' ? '包含' : '共同出现')
  const canConfirm = Boolean(edge.id) && (edge.epistemicTier === 'inferred' || edge.epistemicTier === 'hypothesis')
  const canReverse = Boolean(edge.id) && edge.kind === 'relation'
  const canDelete = Boolean(edge.id)

  return (
    <div className="gkg-edge-sheet" role="region" aria-label="关系边证据卡片">
      <div className="gkg-edge-sheet-head">
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
          <Link2 size={14} aria-hidden />
          <Tag tone={tier.tone}>{tier.label}</Tag>
          {edge.relationType && <span className="small muted">{edge.relationType}</span>}
        </div>
        <button type="button" className="gkg-ctrl-btn" aria-label="关闭关系详情" onClick={onClose}>
          <X size={15} />
        </button>
      </div>

      <div className="gkg-edge-endpoints">
        <button type="button" className="gkg-neighbor-btn" onClick={() => onFocusNode(edge.source)}>
          {sourceNode?.name ?? edge.source}
        </button>
        <span className="gkg-edge-verb-pill">
          <ArrowRight size={12} aria-hidden />
          {verb}
        </span>
        <button type="button" className="gkg-neighbor-btn" onClick={() => onFocusNode(edge.target)}>
          {targetNode?.name ?? edge.target}
        </button>
      </div>

      <div className="gkg-proof-strip">
        {(edge.evidenceCount ?? 0) > 0 && (
          <span className="gkg-proof-chip">
            <ShieldCheck size={11} /> 证据 <b>{edge.evidenceCount}</b> 条
          </span>
        )}
        <span className="gkg-proof-chip">
          权重 <b>{edge.weight}</b>
        </span>
        {typeof edge.pmi === 'number' && edge.pmi > 0 && (
          <span className="gkg-proof-chip">
            PMI <b>{edge.pmi.toFixed(2)}</b>
          </span>
        )}
        {(edge.channelCount ?? 0) > 1 && (
          <span className="gkg-proof-chip">
            跨 <b>{edge.channelCount}</b> 个渠道
          </span>
        )}
        {typeof edge.confidence === 'number' && edge.confidence > 0 && (
          <span className="gkg-proof-chip">
            置信度 <b>{Math.round(edge.confidence * 100)}%</b>
          </span>
        )}
        {(edge.validFrom || edge.validTo) && (
          <span className="gkg-proof-chip warn">
            <CalendarClock size={11} />
            {edge.validFrom || '起'} ~ {edge.validTo || '至今'}
          </span>
        )}
      </div>

      {edge.evidenceQuote && (
        <div className="gkg-edge-quote">“{edge.evidenceQuote}”</div>
      )}

      {hasEvidenceIds && (
        <div className="gkg-edge-evidence">
          <div className="small muted" style={{ fontWeight: 600 }}>
            原始依据（点击记忆可直达全文）
          </div>
          {evidenceLoading ? (
            <div style={{ display: 'flex', alignItems: 'center', gap: 6, padding: '6px 0' }}>
              <Spinner /> <span className="small muted">正在调取原始记忆证据…</span>
            </div>
          ) : evidenceItems.length > 0 ? (
            <div className="gkg-edge-evidence-list">
              {evidenceItems.slice(0, 4).map((item, idx) => (
                <button
                  key={`${item.claimId || item.sourceId || idx}`}
                  type="button"
                  className="gkg-edge-evidence-item"
                  disabled={!item.claimId || !onOpenMemory}
                  onClick={() => {
                    if (item.claimId && onOpenMemory) onOpenMemory(item.claimId)
                  }}
                >
                  <span className="gkg-edge-evidence-text">{item.text}</span>
                  <span className="gkg-evidence-meta">
                    {item.expressedAt && <span>{item.expressedAt.slice(0, 10)}</span>}
                    {item.connector && <span>{item.connector}</span>}
                    {item.sourceTitle && <span>{item.sourceTitle}</span>}
                  </span>
                </button>
              ))}
            </div>
          ) : (
            <span className="small muted">暂未找到可展示的活跃证据片段。</span>
          )}
        </div>
      )}

      {actionError && <div className="small" style={{ color: 'var(--red)' }} role="alert">{actionError}</div>}

      <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
        <Button size="sm" onClick={() => onFindPath(edge.source, edge.target)}>
          查这两点全库链路
        </Button>
        {canConfirm && (
          <Button size="sm" variant="primary" disabled={actionBusy} onClick={() => void runCorrection('confirm')}>
            <Check size={12} /> 确认为事实
          </Button>
        )}
        {canReverse && (
          <Button size="sm" disabled={actionBusy} onClick={() => void runCorrection('reverse')}>
            <ArrowLeftRight size={12} /> 反转方向
          </Button>
        )}
        {canDelete && (
          <Button size="sm" disabled={actionBusy} onClick={() => void runCorrection('delete')}>
            <Trash2 size={12} /> 删除此边
          </Button>
        )}
        {edge.epistemicTier === 'hypothesis' && (
          <Button size="sm" variant="primary" onClick={onOpenInsights}>
            <Radar size={12} /> 核实 / 屏蔽此推测
          </Button>
        )}
      </div>
    </div>
  )
}
