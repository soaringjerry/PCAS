import { ArrowRight, CalendarClock, Link2, Radar, ShieldCheck, X } from 'lucide-react'
import type { KnowledgeGraphEdge, KnowledgeGraphNode } from './GlobalKnowledgeGraph'
import { Button, Tag } from './ui'

const TIER_META: Record<string, { label: string; tone: 'success' | 'info' | 'warning' | 'neutral' }> = {
  fact: { label: '实证事实边', tone: 'success' },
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
}: {
  edge: KnowledgeGraphEdge
  sourceNode?: KnowledgeGraphNode
  targetNode?: KnowledgeGraphNode
  onClose: () => void
  onFocusNode: (key: string) => void
  onFindPath: (fromKey: string, toKey: string) => void
  onOpenInsights: () => void
}) {
  const tier = TIER_META[edge.epistemicTier ?? ''] ?? {
    label: edge.kind === 'hierarchy' ? '显式层级边' : edge.kind === 'conversation' ? '同对话共现' : '记忆共现关联',
    tone: 'neutral' as const,
  }
  const verb = edge.label || edge.relationType || (edge.kind === 'hierarchy' ? '归属于' : '共同出现')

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

      <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
        <Button size="sm" onClick={() => onFindPath(edge.source, edge.target)}>
          查这两点全库链路
        </Button>
        {edge.epistemicTier === 'hypothesis' && (
          <Button size="sm" variant="primary" onClick={onOpenInsights}>
            <Radar size={12} /> 核实 / 屏蔽此推测
          </Button>
        )}
      </div>
    </div>
  )
}
