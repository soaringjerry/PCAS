import { useMemo, useState, type CSSProperties, type KeyboardEvent, type ReactNode } from 'react'
import { LockKeyhole, Maximize2, Minimize2, Minus, Plus, RotateCcw, Sparkles, X } from 'lucide-react'
import '../../../styles/graph/canvas.css'
import { COMMUNITY_PALETTE, estimateTextWidth } from '../../graph/layout'
import { edgeCurve, layoutReplay, orientationFor, type Orbit, type Star } from './layoutReplay'
import type { ReplayFrame } from './replayFrame'
import { canvasLabel, STAGE_LABEL, type ObserveReplayBundle, type ReplayNode, type JevVerdict } from './types'
import { useReplayCamera } from './useReplayCamera'
import type { ReplaySpeed } from './useReplayClock'

const BLOCK_LABEL = { vault: '保险箱拦截', private: '私人抽屉拦截', self_terminal: '自我泳道终止' }
const verdictLabels = { keep: '保留', open: '翻原文', dropped: '筛掉' }
const [royal, violet, teal, amber, crimson, sky] = COMMUNITY_PALETTE

function color(n: ReplayNode) {
  if (n.drawer === 'vault') return crimson
  if (n.drawer === 'private') return amber
  if (n.lane === 'self') return violet
  if (n.kind === 'round') return '#4f46e5'
  if (n.kind === 'tool') return n.attrs?.error === 1 ? '#e11d48' : n.attrs?.count ? '#0d9488' : '#d97706'
  if (n.stage === 'origin') return '#4338ca'
  if (n.stage === 'guard') return '#0891b2'
  if (n.stage === 'assemble') return teal
  if (n.kind === 'entity') return '#6366f1'
  if (n.kind === 'source') return teal
  return n.drawer === 'work' ? sky : royal
}

function short(text: string, width: number, fontSize: number) {
  if (estimateTextWidth(text, fontSize) <= width) return text
  let label = ''
  for (const char of text) {
    if (estimateTextWidth(label + char + '…', fontSize) > width) break
    label += char
  }
  return label + '…'
}

function activate(e: KeyboardEvent, action: () => void) {
  if (e.key !== 'Enter' && e.key !== ' ') return
  e.preventDefault()
  e.stopPropagation()
  action()
}

interface Props {
  bundle: ObserveReplayBundle
  frame: ReplayFrame
  playing: boolean
  speed: ReplaySpeed
  selectedId: string | null
  onSelect: (id: string) => void
  fullscreen: boolean
  onFullscreen: () => void
  children: ReactNode
}

function NodeGlyph({ node, point, pitch, verdict, dim, selected, onSelect, onHover }: {
  node: ReplayNode; point: Star; pitch: number; verdict?: JevVerdict; dim: boolean; selected: boolean
  onSelect: () => void; onHover: (id: string) => void
}) {
  const { x, y, r } = point
  const locked = node.drawer === 'vault' || node.drawer === 'private'
  const shown = canvasLabel(node)
  const bytes = node.attrs?.bytes
  const size = typeof bytes === 'number' ? (bytes >= 1024 ? Math.round(bytes / 1024) + ' KB' : bytes + ' B') : ''
  const badge = verdict && verdictLabels[verdict]
  const width = badge ? badge.length * 11 + 10 : 0
  const fontSize = pitch < 100 && node.kind === 'segment' ? 11 : 13
  const hub = node.kind === 'round'
  const satellite = node.kind === 'tool'
  const origin = node.stage === 'origin'
  const cls = [
    'rp-node', hub && 'rp-hub', satellite && 'rp-satellite', satellite && node.attrs?.error === 1 && 'failed', selected && 'selected', dim && 'dim', locked && 'locked',
    verdict && `rp-jev-${verdict}`, node.lane === 'self' && 'rp-node-self',
  ].filter(Boolean).join(' ')
  return (
    <g className={cls} transform={`translate(${x} ${y})`} style={{ '--star': color(node) } as CSSProperties}
      role="button" tabIndex={0} aria-label={`节点：${shown}`} aria-pressed={selected} data-node-id={node.id}
      onMouseEnter={() => onHover(node.id)} onMouseLeave={() => onHover('')}
      onClick={onSelect} onKeyDown={(e) => activate(e, onSelect)}>
      <title>{shown}</title>
      <circle r={r + 7} className="rp-halo" />
      <circle r={r + 3} className="rp-ring" />
      {satellite ? (
        <>
          <path className="rp-star" d="M0 -16 L14 0 L0 16 L-14 0 Z" />
          <path fill="white" opacity=".5" d="M0 -13 L0 0 L-11 0 Z M0 0 L11 0 L0 13 Z" />
        </>
      ) : <circle r={r} className="rp-star" />}
      {hub ? (
        <>
          <circle r={r + 6} className="rp-orbital-ring" />
          <text textAnchor="middle" y={4} className="rp-core">R{node.attrs?.round}</text>
          {node.attrs?.movingBreakpoint === 1 && (
            <g transform="translate(23 -18)" className="rp-badge rp-bp">
              <rect x={-13} y={-8} width={26} height={16} rx={8} />
              <text textAnchor="middle" y={4}>BP+</text>
            </g>
          )}
        </>
      ) : locked ? <LockKeyhole x={-7} y={-7} size={14} color="white" /> :
        origin ? <Sparkles x={-10} y={-10} size={20} color="white" /> :
          <circle r={3.3} fill="white" opacity=".92" />}
      <text className="gkg-node-label rp-node-label" textAnchor="middle" fontSize={fontSize} y={r + 19}>
        {short(shown, pitch - 6, fontSize)}
      </text>
      {size && !locked && <text className="gkg-node-label rp-size" textAnchor="middle" y={r + 34}>{size}</text>}
      {badge && (
        <g className="rp-badge" transform={`translate(${pitch / 2 - width / 2 - 3} -17)`}>
          <rect x={-width / 2} width={width} y={-9} height={18} rx={9} />
          <text textAnchor="middle" y={4}>{badge}</text>
        </g>
      )}
    </g>
  )
}

export function ReplayCanvas({ bundle, frame, speed, playing, selectedId, onSelect, fullscreen, onFullscreen, children }: Props) {
  const { width, camera, zoom, reset, bindings } = useReplayCamera()
  const [hover, setHover] = useState('')
  const [more, setMore] = useState<Orbit>()
  const orientation = orientationFor(width)
  const layout = useMemo(() => layoutReplay(bundle, orientation, width), [bundle, orientation, width])
  const edges = useMemo(() => {
    const byId = new Map(bundle.nodes.map((n) => [n.id, n]))
    return bundle.edges.flatMap((e) => {
      const from = byId.get(e.from)!
      const to = byId.get(e.to)!
      const curve = edgeCurve(layout, e)
      if (!curve || (from.lane === 'self' && !e.blocked)) return []
      return [{ e, curve, ink: to.stage === 'assemble' ? teal : color(to) }]
    })
  }, [bundle, layout])
  const focus = hover && frame.visibleNodes.has(hover) ? hover : selectedId
  const neighbors = new Set([focus])
  for (const e of bundle.edges) {
    if (!frame.visibleEdges.has(e.id) || (e.from !== focus && e.to !== focus)) continue
    neighbors.add(e.from)
    neighbors.add(e.to)
  }
  const extras = (Object.keys(layout.clusters) as Orbit[]).map((key) => ({
    key, point: layout.clusters[key]!, label: key === 'self' ? '自我泳道' : STAGE_LABEL[key],
    nodes: layout.overflow[key]!.filter((n) => frame.visibleNodes.has(n.id)),
  })).filter((entry) => entry.nodes.length)
  const expanded = extras.find(({ key }) => key === more)
  const select = (id: string) => {
    setMore(undefined)
    setHover('')
    onSelect(id)
  }
  const { origin, selfBand } = layout
  const fullLabel = fullscreen ? '退出全屏' : '全屏'
  return (
    <div className="rp-canvas gkg-stage" data-orientation={orientation} data-rounds={bundle.stages.some((s) => s.key === 'rounds')} style={{ '--speed': speed } as CSSProperties}
      onKeyDown={(e) => {
        if (e.key === 'Escape' && expanded && !selectedId) {
          e.stopPropagation()
          setMore(undefined)
        }
      }}>
      <svg {...bindings} className="rp-svg gkg-svg" viewBox={`0 0 ${layout.width} ${layout.height}`}
        tabIndex={-1} role="group" aria-label="局部图慢动作回放画布" preserveAspectRatio="xMidYMid meet">
        <g className="rp-camera" transform={`translate(${camera.x} ${camera.y}) scale(${camera.zoom})`}>
          <g className="rp-orbits" aria-hidden="true">
            {[0.45, 1, 1.75, 2.6, 3.55].map((k) => (
              <circle key={k} cx={origin.x} cy={origin.y} r={k * (orientation === 'vertical' ? 102 : 166)} />
            ))}
          </g>
          {selfBand && (
            <g className="rp-self-band">
              <path d={selfBand.path} className="rp-crescent" />
              <path d={selfBand.path} strokeDasharray="5 5" />
              <text className="gkg-node-label" x={15} y={layout.height - 19}>system_self 自我泳道</text>
            </g>
          )}
          <g className="rp-edges">
            {edges.map(({ e, curve: { d, p1, angle }, ink }) => {
              if (!frame.visibleEdges.has(e.id)) return null
              const fresh = playing && frame.liveEdges.has(e.id)
              const lit = focus && (e.from === focus || e.to === focus)
              const dropped = frame.jev.get(e.to) === 'dropped' || frame.jev.get(e.from) === 'dropped'
              const reason = e.blocked?.reason
              const cls = ['rp-edge', focus ? (lit ? 'lit' : 'dim') : dropped && 'faded', fresh && 'fresh'].filter(Boolean).join(' ')
              return (
                <g key={e.id} className={cls} data-edge-id={e.id} data-via={e.via} data-blocked={reason}
                  style={{ color: reason ? (reason === 'self_terminal' ? violet : crimson) : ink }}
                  role={reason ? 'img' : undefined} aria-label={reason && BLOCK_LABEL[reason]}>
                  <path d={d} className="rp-edge-line" />
                  {fresh && <path d={d} className="rp-pulse" pathLength={100} />}
                  {reason === 'self_terminal' ? (
                    <g className="rp-barrier" transform={`translate(${p1.x} ${p1.y}) rotate(${angle})`}>
                      <line x1={-4} x2={-4} y1={-11} y2={11} />
                      <line y1={-11} y2={11} />
                    </g>
                  ) : reason && (
                    <g className="rp-shield" transform={`translate(${p1.x} ${p1.y})`}>
                      <circle className="rp-burst" r={16} />
                      <circle r={11} />
                      <path d="M0 -6 L5 -4 L5 0 C5 3.5 2.6 5.6 0 6.6 C-2.6 5.6 -5 3.5 -5 0 L-5 -4 Z" />
                    </g>
                  )}
                </g>
              )
            })}
          </g>
          {bundle.nodes.map((n) => {
            const point = layout.nodes[n.id]
            if (!point || !frame.visibleNodes.has(n.id)) return null
            return <NodeGlyph key={n.id} node={n} point={point} pitch={layout.pitch} verdict={frame.jev.get(n.id)}
              dim={Boolean(focus && !neighbors.has(n.id))} selected={selectedId === n.id}
              onSelect={() => select(n.id)} onHover={setHover} />
          })}
          {extras.map(({ key, point, label, nodes }) => {
            const toggle = () => setMore(more === key ? undefined : key)
            return (
              <g key={key} className="rp-more" role="button" tabIndex={0} aria-expanded={more === key}
                aria-label={`${label} +${nodes.length} 更多`} transform={`translate(${point.x} ${point.y})`}
                onClick={toggle} onKeyDown={(e) => activate(e, toggle)}>
                <rect x={-42} y={-14} width={84} height={28} rx={14} />
                <text textAnchor="middle" y={4}>{more === key ? '收起' : `+${nodes.length} 更多`}</text>
              </g>
            )
          })}
        </g>
      </svg>
      <div className="rp-camera-tools gkg-hud-controls" role="group" aria-label="星图缩放与全屏控制">
        <button type="button" className="gkg-ctrl-btn" aria-label="缩小" onClick={() => zoom(1 / 1.2)}><Minus size={15} /></button>
        <span className="gkg-zoom-pct">{Math.round(camera.zoom * 100)}%</span>
        <button type="button" className="gkg-ctrl-btn" aria-label="放大" onClick={() => zoom(1.2)}><Plus size={15} /></button>
        <button type="button" className="gkg-ctrl-btn" aria-label="适应画布" title="适应画布" onClick={reset}><RotateCcw size={15} /></button>
        <button type="button" className="gkg-ctrl-btn" aria-label={fullLabel} title={fullLabel} onClick={onFullscreen}>
          {fullscreen ? <Minimize2 size={15} /> : <Maximize2 size={15} />}
        </button>
      </div>
      {expanded && !selectedId && <div className="rp-overflow" role="group" aria-label={expanded.label}>
        <div className="rp-inspector-head">
          <strong>{expanded.label} · {expanded.nodes.length}</strong>
          <button type="button" className="obs-clear-btn" aria-label="关闭列表" onClick={() => setMore(undefined)}><X size={15} /></button>
        </div>
        {expanded.nodes.map((n) => (
          <button type="button" key={n.id} className="link-btn" onClick={() => select(n.id)}>{canvasLabel(n)}</button>
        ))}
      </div>}
      {children}
    </div>
  )
}
