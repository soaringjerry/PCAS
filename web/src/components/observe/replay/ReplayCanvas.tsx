import { useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent, type RefObject } from 'react'
import { edgeCurve, layoutReplay, orientationFor, pathOf } from './layoutReplay'
import type { ReplayFrame } from './replayFrame'
import type { ReplaySpeed } from './useReplayClock'
import { REPLAY_STAGES, type ObserveReplayBundle, type ReplayEdge, type ReplayNode, type JevVerdict } from './types'

const BLOCK_LABEL = { vault: '保险箱拦截', private: '私人抽屉拦截', self_terminal: '自我泳道终止' } as const

const verdictLabels = { keep: '保留', open: '翻原文', dropped: '筛掉' }

function short(text: string, width: number) {
  const chars = Array.from(text)
  let used = 0
  for (let i = 0; i < chars.length; i++) {
    used += /[a-z0-9 ._-]/.test(chars[i]) ? 9 : 14
    if (used > width || i === 13) return chars.slice(0, Math.max(1, i - 1)).join('') + '…'
  }
  return text
}

interface Props {
  bundle: ObserveReplayBundle
  frame: ReplayFrame
  playing: boolean
  speed: ReplaySpeed
  selectedId: string | null
  onSelect: (id: string) => void
}

function useCanvasWidth(): [RefObject<HTMLDivElement | null>, number] {
  const ref = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(1000)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const apply = (w: number) => w > 0 && setWidth(Math.floor(w))
    apply(el.getBoundingClientRect().width)
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver((entries) => {
      for (const entry of entries) apply(entry.contentRect.width)
    })
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  return [ref, width]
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

function NodeGlyph({ node, x, y, width, verdict, selected, onSelect }: { node: ReplayNode; x: number; y: number; width: number; verdict?: JevVerdict; selected: boolean; onSelect: (id: string) => void }) {
  const locked = node.drawer === 'vault' || node.drawer === 'private'
  // Vault text never reaches the canvas, its tooltip or its accessible name; the inspector shows it on request.
  const shown = node.drawer === 'vault' ? '保险箱条目' : node.label
  const bytes = node.attrs?.bytes
  const size = typeof bytes === 'number' ? (bytes >= 1024 ? Math.round(bytes / 1024) + ' KB' : bytes + ' B') : ''
  const badge = verdict ? verdictLabels[verdict] : size
  const badgeWidth = badge ? (verdict ? badge.length * 12 : badge.length * 7) + 10 : 0
  const showBadge = badgeWidth > 0 && badgeWidth <= width - 22
  const stacked = showBadge && width - badgeWidth < 78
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
      <rect className="rp-card" x={-width / 2} y={-18} width={width} height={36} rx={10} />
      <rect className="rp-stripe" x={7 - width / 2} y={-9} width={4} height={18} rx={2} />
      <text className="rp-node-label" x={17 - width / 2} y={stacked ? -3 : 5}>
        {short(shown, width - 25 - (showBadge && !stacked ? badgeWidth : 0))}
      </text>
      {showBadge && (
        <g className="rp-badge" transform={`translate(${stacked ? 16 - width / 2 : width / 2 - badgeWidth - 6} ${stacked ? 8 : 0})`}>
          <rect width={badgeWidth} y={stacked ? -7 : -11} height={stacked ? 15 : 22} rx={6} />
          <text x={badgeWidth / 2} y={4} textAnchor="middle">{badge}</text>
        </g>
      )}
      <title>{shown}</title>
    </g>
  )
}

/** Crisp pure-SVG local graph replay with CSS-animated pulse packets. */
export function ReplayCanvas({ bundle, frame, speed, playing, selectedId, onSelect }: Props) {
  const [ref, width] = useCanvasWidth()
  const [more, setMore] = useState<string>()
  const orientation = orientationFor(width)
  const layout = useMemo(() => layoutReplay(bundle, orientation, width), [bundle, orientation, width])
  const nodesById = useMemo(() => new Map(bundle.nodes.map((n) => [n.id, n])), [bundle])
  const bands = layout.selfBand ? [...layout.bands, layout.selfBand] : layout.bands
  const extras = bands.map((band) => ({
    band, nodes: layout.overflow[band.key]?.filter((n) => frame.visibleNodes.has(n.id)) ?? [],
  })).filter((entry) => entry.nodes.length)
  const expanded = extras.find(({ band }) => more === band.key)
  const verdicts = [...frame.jev.values()]
  const style = { '--speed': speed } as CSSProperties
  return (
    <div ref={ref} className={`rp-canvas rp-${orientation}`} data-orientation={orientation} style={style}>
      <svg className="rp-svg" viewBox={`0 0 ${layout.width} ${layout.height}`} role="group" aria-label="局部图慢动作回放画布" preserveAspectRatio="xMidYMin meet">
        {layout.bands.map((b, i) => (
          <g key={b.key} className={`rp-band${frame.stageIndex === i ? ' active' : ''}${frame.stageIndex > i ? ' done' : ''}`}>
            <rect x={b.x + 2} y={b.y + 2} width={b.w - 4} height={b.h - 4} rx={10} />
            <text x={orientation === 'horizontal' ? b.x + b.w / 2 : b.x + 12} y={b.y + 21} textAnchor={orientation === 'horizontal' ? 'middle' : 'start'}>
              {i + 1} · {short(b.label, b.w - 58)}
            </text>
          </g>
        ))}
        {layout.selfBand && (
          <g className="rp-self-band">
            <rect x={layout.selfBand.x + 2} y={layout.selfBand.y} width={layout.selfBand.w - 4} height={layout.selfBand.h} rx={10} />
            <text x={layout.selfBand.x + 14} y={layout.selfBand.y + 20}>{layout.selfBand.label}</text>
          </g>
        )}
        {orientation === 'horizontal' && layout.bands.slice(1).map((b, i) => (
          <g key={b.key} className="rp-flow">
            <path className="rp-edge-line" d={`M${b.x - 16} 19 c12 -6 20 6 32 0`} />
            {playing && frame.stageIndex === i + 1 && <path className="rp-pulse" d={`M${b.x - 16} 19 c12 -6 20 6 32 0`} pathLength={100} />}
          </g>
        ))}
        <g className="rp-edges">
          {bundle.edges.map((e) => {
            if (!frame.visibleEdges.has(e.id)) return null
            const curve = edgeCurve(layout, e)
            if (!curve) return null
            const fresh = playing && frame.liveEdges.has(e.id)
            if (e.blocked) {
              const tangent = { x: Math.sign(curve.p1.x - curve.c2.x), y: Math.sign(curve.p1.y - curve.c2.y) }
              return <BlockedEdge key={e.id} edge={e} d={pathOf(curve)} point={curve.p1} tangent={tangent} fresh={fresh} />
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
        {layout.bands.filter((b) => b.key === 'sieve' && !bundle.nodes.some((n) => n.stage === b.key)).map((b) => (
          <g key={b.key} className="rp-summary" transform={`translate(${b.x + b.w / 2} ${b.y + 46})`}>
            {(Object.keys(verdictLabels) as JevVerdict[]).map((v, i) => (
              <text key={v} textAnchor="middle" x={orientation === 'vertical' ? (i - 1) * 96 : 0}
                y={orientation === 'vertical' ? 18 : i * 25 + 10}>
                {verdictLabels[v]} · {verdicts.filter((x) => x === v).length}
              </text>
            ))}
          </g>
        ))}
        <g className="rp-nodes">
          {REPLAY_STAGES.flatMap((k) => bundle.nodes.filter((n) => n.stage === k)).map((n) => {
            if (!frame.visibleNodes.has(n.id)) return null
            const p = layout.nodes[n.id]
            if (!p) return null
            return <NodeGlyph key={n.id} node={n} x={p.x} y={p.y} width={layout.cardWidth} verdict={frame.jev.get(n.id)} selected={selectedId === n.id} onSelect={onSelect} />
          })}
        </g>
        {extras.map(({ band, nodes }) => (
          <g key={band.key} className="rp-more" role="button" tabIndex={0} aria-expanded={more === band.key}
            aria-label={`${band.label} +${nodes.length} 更多`}
            transform={`translate(${band.x + band.w / 2} ${band.y + band.h - 19})`}
            onClick={() => setMore(more === band.key ? undefined : band.key)}
            onKeyDown={(e) => {
              if (e.key !== 'Enter' && e.key !== ' ') return
              e.preventDefault()
              e.stopPropagation()
              setMore(more === band.key ? undefined : band.key)
            }}>
            <rect x={-42} y={-12} width={84} height={24} rx={12} />
            <text textAnchor="middle" y={4}>{more === band.key ? '收起' : `+${nodes.length} 更多`}</text>
          </g>
        ))}
      </svg>
      {expanded && <div className="rp-overflow" role="group" aria-label={expanded.band.label}>
        {expanded.nodes.map((n) => (
          <button type="button" key={n.id} className="link-btn" onClick={() => onSelect(n.id)}>
            {n.drawer === 'vault' ? '保险箱条目' : n.label}
          </button>
        ))}
      </div>}
    </div>
  )
}
