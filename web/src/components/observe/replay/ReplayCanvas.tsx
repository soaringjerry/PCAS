import { useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent, type RefObject } from 'react'
import { BLOCK_STOP, edgeCurve, layoutReplay, orientationFor, pathOf, splitAt, type ReplayOrientation } from './layoutReplay'
import type { ReplayFrame } from './replayFrame'
import type { ReplaySpeed } from './useReplayClock'
import { REPLAY_STAGES, type ObserveReplayBundle, type ReplayEdge, type ReplayNode } from './types'

const BLOCK_LABEL = { vault: '保险箱拦截', private: '私人抽屉拦截', self_terminal: '自我泳道终止' } as const

const short = (s: string, n = 9) => (s.length > n ? `${s.slice(0, n - 1)}…` : s)

interface Props {
  bundle: ObserveReplayBundle
  frame: ReplayFrame
  speed: ReplaySpeed
  selectedId: string | null
  onSelect: (id: string) => void
}

function useContainerOrientation(): [RefObject<HTMLDivElement | null>, ReplayOrientation] {
  const ref = useRef<HTMLDivElement>(null)
  const [orientation, setOrientation] = useState<ReplayOrientation>('horizontal')
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const apply = (w: number) => setOrientation((cur) => (w > 0 && orientationFor(w) !== cur ? orientationFor(w) : cur))
    apply(el.getBoundingClientRect().width)
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver((entries) => {
      for (const entry of entries) apply(entry.contentRect.width)
    })
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  return [ref, orientation]
}

function BlockedEdge({ edge, d, point, tangent, fresh }: { edge: ReplayEdge; d: string; point: { x: number; y: number }; tangent: { x: number; y: number }; fresh: boolean }) {
  const reason = edge.blocked!.reason
  const self = reason === 'self_terminal'
  const label = `${BLOCK_LABEL[reason]}${edge.blocked!.label ? `：${edge.blocked!.label}` : ''}`
  const nx = -tangent.y
  const ny = tangent.x
  return (
    <g className={`rp-edge rp-blocked rp-blocked-${reason}${fresh ? ' fresh' : ''}`} data-edge-id={edge.id} data-blocked={reason} role="img" aria-label={label}>
      <path d={d} className="rp-edge-line" />
      {fresh && <path d={d} className="rp-pulse" pathLength={100} />}
      {self ? (
        <g className="rp-barrier">
          <line x1={point.x + nx * 12} y1={point.y + ny * 12} x2={point.x - nx * 12} y2={point.y - ny * 12} />
          <line x1={point.x + nx * 12 - tangent.x * 4} y1={point.y + ny * 12 - tangent.y * 4} x2={point.x - nx * 12 - tangent.x * 4} y2={point.y - ny * 12 - tangent.y * 4} />
        </g>
      ) : (
        <g className="rp-shield" transform={`translate(${point.x} ${point.y})`}>
          {fresh && <circle className="rp-burst" r={16} />}
          <circle className="rp-shield-bg" r={10} />
          <path d="M0 -6 L5 -4 L5 0 C5 3.5 2.6 5.6 0 6.6 C-2.6 5.6 -5 3.5 -5 0 L-5 -4 Z" className="rp-shield-glyph" />
        </g>
      )}
      <title>{label}</title>
    </g>
  )
}

function NodeGlyph({ node, x, y, r, verdict, selected, onSelect }: { node: ReplayNode; x: number; y: number; r: number; verdict?: string; selected: boolean; onSelect: (id: string) => void }) {
  const locked = node.drawer === 'vault' || node.drawer === 'private'
  // Vault text never reaches the canvas, its tooltip or its accessible name; the inspector shows it on request.
  const shown = node.drawer === 'vault' ? '保险箱条目' : node.label
  const onKey = (e: KeyboardEvent) => {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault()
      e.stopPropagation()
      onSelect(node.id)
    }
  }
  const cls = [
    'rp-node',
    `rp-kind-${node.kind.replace(/[^a-z0-9_-]/gi, '')}`,
    node.lane === 'self' ? 'rp-node-self' : '',
    verdict ? `rp-jev-${verdict}` : '',
    locked ? `rp-node-${node.drawer}` : '',
    selected ? 'selected' : '',
  ].filter(Boolean).join(' ')
  return (
    <g className={cls} transform={`translate(${x} ${y})`} role="button" tabIndex={0} aria-label={`节点：${shown}`} aria-pressed={selected} data-node-id={node.id} onClick={() => onSelect(node.id)} onKeyDown={onKey}>
      <circle className="rp-node-hit" r={r + 8} />
      {verdict === 'open' && <circle className="rp-ring-open" r={r + 5} />}
      {verdict === 'keep' && <circle className="rp-ring-keep" r={r + 5} />}
      <circle className="rp-node-dot" r={r} />
      {locked && <text className="rp-node-lock" y={4} textAnchor="middle" aria-hidden="true">🔒</text>}
      <text className="rp-node-label" y={r + 15} textAnchor="middle">{short(shown)}</text>
      <title>{shown}</title>
    </g>
  )
}

/** Crisp pure-SVG local graph replay with CSS-animated pulse packets. */
export function ReplayCanvas({ bundle, frame, speed, selectedId, onSelect }: Props) {
  const [ref, orientation] = useContainerOrientation()
  const layout = useMemo(() => layoutReplay(bundle, orientation), [bundle, orientation])
  const nodesById = useMemo(() => new Map(bundle.nodes.map((n) => [n.id, n])), [bundle])
  const style = { '--speed': speed } as CSSProperties
  return (
    <div ref={ref} className={`rp-canvas rp-${orientation}`} data-orientation={orientation} style={style}>
      <svg className="rp-svg" viewBox={`0 0 ${layout.width} ${layout.height}`} role="group" aria-label="局部图慢动作回放画布" preserveAspectRatio="xMidYMin meet">
        {layout.bands.map((b, i) => (
          <g key={b.key} className={`rp-band${frame.stageIndex === i ? ' active' : ''}${frame.stageIndex > i ? ' done' : ''}`}>
            <rect x={b.x + 2} y={b.y + 2} width={b.w - 4} height={b.h - 4} rx={10} />
            <text x={orientation === 'horizontal' ? b.x + b.w / 2 : b.x + 12} y={b.y + 21} textAnchor={orientation === 'horizontal' ? 'middle' : 'start'}>
              {i + 1} · {b.label}
            </text>
          </g>
        ))}
        {layout.selfBand && (
          <g className="rp-self-band">
            <rect x={layout.selfBand.x + 2} y={layout.selfBand.y} width={layout.selfBand.w - 4} height={layout.selfBand.h} rx={10} />
            <text x={layout.selfBand.x + 14} y={layout.selfBand.y + 20}>{layout.selfBand.label}</text>
          </g>
        )}
        <g className="rp-edges">
          {bundle.edges.map((e) => {
            if (!frame.visibleEdges.has(e.id)) return null
            const curve = edgeCurve(layout, e)
            if (!curve) return null
            const fresh = frame.liveEdges.has(e.id)
            if (e.blocked) {
              const part = splitAt(curve, BLOCK_STOP)
              return <BlockedEdge key={e.id} edge={e} d={pathOf(part.head)} point={part.point} tangent={part.tangent} fresh={fresh} />
            }
            const to = nodesById.get(e.to)
            const dropped = to && frame.jev.get(to.id) === 'dropped'
            const d = pathOf(curve)
            return (
              <g key={e.id} className={`rp-edge${dropped ? ' rp-edge-dropped' : ''}`} data-edge-id={e.id}>
                <path d={d} className="rp-edge-line" />
                {fresh && frame.visibleNodes.has(e.to) && <path d={d} className="rp-pulse" pathLength={100} />}
              </g>
            )
          })}
        </g>
        <g className="rp-nodes">
          {REPLAY_STAGES.flatMap((k) => bundle.nodes.filter((n) => n.stage === k)).map((n) => {
            if (!frame.visibleNodes.has(n.id)) return null
            const p = layout.nodes[n.id]
            if (!p) return null
            return <NodeGlyph key={n.id} node={n} x={p.x} y={p.y} r={layout.nodeR} verdict={frame.jev.get(n.id)} selected={selectedId === n.id} onSelect={onSelect} />
          })}
        </g>
      </svg>
    </div>
  )
}
