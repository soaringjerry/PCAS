import { useEffect, useMemo, useState, type CSSProperties, type KeyboardEvent, type ReactNode } from 'react'
import { CheckCircle2, LockKeyhole, ShieldCheck, Sparkles, X } from 'lucide-react'
import { estimateTextWidth } from '../../graph/layout'
import { edgeCurve, layoutReplay, orientationFor, type ChipBox, type Orbit } from './layoutReplay'
import type { ReplayFrame } from './replayFrame'
import { canvasLabel, STAGE_LABEL, type JevVerdict, type ObserveReplayBundle, type ReplayNode } from './types'
import { useReplayCamera } from './useReplayCamera'
import type { ReplaySpeed } from './useReplayClock'

const BLOCK_LABEL = {
  vault: '保险箱物理隔离',
  private: '私人记忆脱敏放行',
  self_terminal: '┤ 一跳即止（自我泳道）',
} as const

const VERDICT_META: Record<JevVerdict, { text: string; color: string }> = {
  keep: { text: '保留', color: '#059669' },
  open: { text: '翻原文', color: '#d97706' },
  dropped: { text: '筛除', color: '#64748b' },
}

function moduleAccent(n: ReplayNode): string {
  if (n.drawer === 'vault') return '#e11d48'
  if (n.lane === 'self') return '#7c3aed'
  if (n.drawer === 'private') return '#0d9488'
  if (n.kind === 'round') return '#4f46e5'
  if (n.kind === 'tool') return n.attrs?.error === 1 ? '#e11d48' : '#0284c7'
  if (n.stage === 'origin') return '#2563eb'
  if (n.stage === 'guard') return '#059669'
  if (n.stage === 'assemble') {
    if (n.id.startsWith('bp1')) return '#4f46e5'
    if (n.id.startsWith('bp2')) return '#0284c7'
    if (n.id.startsWith('bp3')) return '#0d9488'
    return '#64748b'
  }
  if (n.kind === 'entity') return '#4f46e5'
  if (n.kind === 'source') return '#0d9488'
  return '#3b82f6'
}

function moduleBadgeText(n: ReplayNode, verdict?: JevVerdict): string {
  if (verdict) return VERDICT_META[verdict].text
  const bytes = n.attrs?.bytes
  if (typeof bytes === 'number' && bytes > 0) {
    return bytes >= 1024 ? `${(bytes / 1024).toFixed(1)} KB` : `${bytes} B`
  }
  if (n.kind === 'round') return n.attrs?.movingBreakpoint === 1 ? 'BP+' : `R${n.attrs?.round ?? ''}`
  if (n.kind === 'tool') return n.attrs?.error === 1 ? '异常' : `${n.attrs?.count ?? 0} 条`
  if (n.lane === 'self') return '┤ 叶子'
  if (n.drawer === 'vault') return '已隔离'
  if (n.drawer === 'private') return '已脱敏'
  if (n.kind === 'entity') return '实体'
  if (n.kind === 'source') return '原文'
  return ''
}

function clipText(text: string, maxPx: number, fontSize = 12.5): string {
  if (estimateTextWidth(text, fontSize) <= maxPx) return text
  let acc = ''
  for (const ch of text) {
    if (estimateTextWidth(acc + ch + '…', fontSize) > maxPx) break
    acc += ch
  }
  return acc + '…'
}

function onKeyActivate(e: KeyboardEvent, fn: () => void) {
  if (e.key !== 'Enter' && e.key !== ' ') return
  e.preventDefault()
  e.stopPropagation()
  fn()
}

export interface ReplayCameraHandle {
  zoomPct: number
  zoomIn: () => void
  zoomOut: () => void
  reset: () => void
}

interface ReplayCanvasProps {
  bundle: ObserveReplayBundle
  frame: ReplayFrame
  playing: boolean
  speed: ReplaySpeed
  selectedId: string | null
  onSelect: (id: string) => void
  onCameraChange?: (handle: ReplayCameraHandle) => void
  children?: ReactNode
}

function SiliconModule({
  node,
  box,
  totalAssemblyBytes,
  verdict,
  dim,
  selected,
  hasLeftPin,
  hasRightPin,
  onSelect,
  onHover,
}: {
  node: ReplayNode
  box: ChipBox
  totalAssemblyBytes: number
  verdict?: JevVerdict
  dim: boolean
  selected: boolean
  hasLeftPin: boolean
  hasRightPin: boolean
  onSelect: () => void
  onHover: (id: string) => void
}) {
  const { x, y, w, h } = box
  const left = -w / 2
  const top = -h / 2
  const accent = verdict ? VERDICT_META[verdict].color : moduleAccent(node)
  const shown = canvasLabel(node)
  const badge = moduleBadgeText(node, verdict)
  const badgeW = badge ? Math.max(34, Math.round(estimateTextWidth(badge, 10) + 10)) : 0
  const maxTitlePx = w - 28 - (badgeW ? badgeW + 6 : 0)
  const title = clipText(shown, maxTitlePx, 12)
  const isVault = node.drawer === 'vault'
  const isPrivateMask = node.drawer === 'private'
  const isOrigin = node.stage === 'origin'
  const isGuard = node.id === 'guard'
  const bytes = typeof node.attrs?.bytes === 'number' ? node.attrs.bytes : 0
  const byteShare = node.stage === 'assemble' && totalAssemblyBytes > 0 ? Math.min(1, bytes / totalAssemblyBytes) : 0

  const cls = [
    'rp-chip',
    `rp-chip-${node.stage}`,
    node.lane === 'self' && 'rp-chip-self',
    isVault && 'rp-chip-vault',
    verdict && `rp-jev-${verdict}`,
    selected && 'selected',
    dim && 'dim',
  ]
    .filter(Boolean)
    .join(' ')

  return (
    <g
      className={cls}
      transform={`translate(${x} ${y})`}
      style={{ '--chip-accent': accent } as CSSProperties}
      role="button"
      tabIndex={0}
      aria-label={`节点：${shown}`}
      aria-pressed={selected}
      data-node-id={node.id}
      onMouseEnter={() => onHover(node.id)}
      onMouseLeave={() => onHover('')}
      onClick={onSelect}
      onKeyDown={(e) => onKeyActivate(e, onSelect)}
    >
      <title>{shown}</title>

      {/* Outer selection glow */}
      {selected && <rect x={left - 3} y={top - 3} width={w + 6} height={h + 6} rx={12} className="rp-chip-focus" />}

      {/* Module silicon body */}
      <rect x={left} y={top} width={w} height={h} rx={9.5} className="rp-chip-body" />

      {/* Left accent stripe */}
      <rect x={left + 1} y={top + 6} width={3.2} height={h - 12} rx={1.6} fill={accent} opacity={0.92} />

      {/* Proportional byte gauge inside BP1..Tail bus modules */}
      {byteShare > 0 && (
        <rect
          x={left + 10}
          y={top + h - 5.5}
          width={Math.max(8, (w - 20) * byteShare)}
          height={2.5}
          rx={1.25}
          fill={accent}
          opacity={0.55}
        />
      )}

      {/* Left & Right metallic I/O solder pins */}
      {hasLeftPin && <circle cx={left} cy={0} r={3.2} className="rp-pin" />}
      {hasRightPin && <circle cx={w / 2} cy={0} r={3.2} className="rp-pin" />}

      {/* Status glyph */}
      <g transform={`translate(${left + 10} -7)`}>
        {isVault ? (
          <LockKeyhole size={13} color={accent} />
        ) : isPrivateMask ? (
          <ShieldCheck size={13} color={accent} />
        ) : isGuard ? (
          <CheckCircle2 size={13} color={accent} />
        ) : isOrigin ? (
          <Sparkles size={13} color={accent} />
        ) : (
          <circle cx={5} cy={7} r={3.4} fill={accent} />
        )}
      </g>

      {/* Crisp module label */}
      <text x={left + 26} y={badge && byteShare > 0 ? -1 : 1} dominantBaseline="central" className="rp-chip-title">
        {title}
      </text>

      {/* Right micro-pill */}
      {badge && (
        <g transform={`translate(${w / 2 - badgeW - 7} -9)`} className="rp-chip-tag">
          <rect width={badgeW} height={18} rx={5.5} />
          <text x={badgeW / 2} y={9.5} textAnchor="middle" dominantBaseline="central">
            {badge}
          </text>
        </g>
      )}
    </g>
  )
}

export function ReplayCanvas({
  bundle,
  frame,
  playing,
  speed,
  selectedId,
  onSelect,
  onCameraChange,
  children,
}: ReplayCanvasProps) {
  const [hover, setHover] = useState('')
  const [more, setMore] = useState<Orbit>()
  const { width, camera, pan, zoom, reset, bindings } = useReplayCamera()
  const orientation = orientationFor(width)
  const layout = useMemo(() => layoutReplay(bundle, orientation, width), [bundle, orientation, width])
  const zoomPct = Math.round(camera.zoom * 100)

  useEffect(() => {
    if (!onCameraChange) return
    onCameraChange({
      zoomPct,
      zoomIn: () => zoom(1.18),
      zoomOut: () => zoom(1 / 1.18),
      reset,
    })
  }, [onCameraChange, reset, zoom, zoomPct])

  const totalAssemblyBytes = useMemo(
    () =>
      bundle.nodes
        .filter((n) => n.stage === 'assemble')
        .reduce((sum, n) => sum + (typeof n.attrs?.bytes === 'number' ? n.attrs.bytes : 0), 0),
    [bundle.nodes],
  )

  const focus = hover && frame.visibleNodes.has(hover) ? hover : selectedId
  const { incomingSet, outgoingSet } = useMemo(() => {
    const inc = new Set<string>()
    const out = new Set<string>()
    for (const e of bundle.edges) {
      inc.add(e.to)
      out.add(e.from)
    }
    return { incomingSet: inc, outgoingSet: out }
  }, [bundle.edges])

  const traced = useMemo(() => {
    const paths = bundle.edges.flatMap((e) => {
      const curve = edgeCurve(layout, e)
      return curve ? [{ e, curve }] : []
    })
    const neighbors = new Set<string>(focus ? [focus] : [])
    if (focus) {
      for (const e of bundle.edges) {
        if (!frame.visibleEdges.has(e.id)) continue
        if (e.from === focus) neighbors.add(e.to)
        if (e.to === focus) neighbors.add(e.from)
      }
    }
    return { paths, neighbors }
  }, [bundle.edges, focus, frame.visibleEdges, layout])

  const extras = (Object.entries(layout.clusters) as [Orbit, ChipBox][]).flatMap(([key, box]) => {
    const hidden = layout.overflow[key]?.filter((n) => frame.visibleNodes.has(n.id)) ?? []
    if (hidden.length === 0) return []
    const label = key === 'self' ? '自我意识' : STAGE_LABEL[key]
    return [{ key, box, label, nodes: hidden }]
  })
  const expanded = extras.find((item) => item.key === more)

  const select = (id: string) => {
    setMore(undefined)
    onSelect(id)
  }

  return (
    <div
      data-orientation={orientation}
      className="rp-canvas"
      style={{ '--rp-pulse-ms': `${Math.round(920 / speed)}ms` } as CSSProperties}
      onKeyDown={(e) => {
        const move: Record<string, [number, number]> = {
          w: [0, 32],
          a: [32, 0],
          s: [0, -32],
          d: [-32, 0],
        }
        const delta = move[e.key.toLowerCase()]
        if (delta) {
          e.preventDefault()
          pan(...delta)
        } else if (e.key === '+' || e.key === '=') {
          e.preventDefault()
          zoom(1.18)
        } else if (e.key === '-') {
          e.preventDefault()
          zoom(1 / 1.18)
        } else if (e.key === '0') {
          e.preventDefault()
          reset()
        }
      }}
    >
      <svg
        {...bindings}
        className="rp-svg"
        viewBox={`0 0 ${layout.width} ${layout.height}`}
        tabIndex={-1}
        role="group"
        aria-label="苹果芯片电流五列因果流向画布"
        preserveAspectRatio="xMidYMid meet"
      >
        <g className="rp-camera" transform={`translate(${camera.x} ${camera.y}) scale(${camera.zoom})`}>
          {/* Column architectural headers & hair-thin vertical die dividers */}
          {orientation === 'horizontal' && (
            <g className="rp-col-guides" aria-hidden="true">
              {layout.columns.map((col, idx) => (
                <g key={col.key}>
                  {idx > 0 && (
                    <line
                      x1={col.x - col.width / 2}
                      y1={14}
                      x2={col.x - col.width / 2}
                      y2={layout.height - 14}
                      className="rp-col-divider"
                    />
                  )}
                  <text x={col.x - col.width / 2 + 16} y={28} className="rp-col-header">
                    {col.title}
                  </text>
                </g>
              ))}
            </g>
          )}

          {/* Dedicated bottom violet consciousness sub-rail */}
          {layout.selfRail && (
            <g className="rp-self-rail">
              <rect
                x={layout.selfRail.x}
                y={layout.selfRail.y}
                width={layout.selfRail.width}
                height={layout.selfRail.height}
                rx={12}
                className="rp-self-rail-bg"
              />
              <text x={layout.selfRail.x + 14} y={layout.selfRail.y + 18} className="rp-self-rail-title">
                system_self 自我意识轨道 · ┤ 一跳即止（绝不向外多跳或导出）
              </text>
            </g>
          )}

          {/* Pin-to-pin silicon bus traces + animated electric current packets */}
          <g className="rp-traces">
            {traced.paths.map(({ e, curve: { d, p1, angle } }) => {
              if (!frame.visibleEdges.has(e.id)) return null
              const isVaultBlock = e.blocked?.reason === 'vault'
              const isPrivateMask = e.blocked?.reason === 'private'
              const isSelfStop = e.blocked?.reason === 'self_terminal'
              const isDropped = frame.jev.get(e.to) === 'dropped' || frame.jev.get(e.from) === 'dropped'
              const isLit = Boolean(focus && (e.from === focus || e.to === focus))
              const isDim = Boolean(focus && !isLit)
              const hasCurrent =
                !isDropped &&
                !isVaultBlock &&
                (isLit || (playing && frame.liveEdges.has(e.id)) || (!playing && !focus && !e.blocked))

              const strokeColor = isVaultBlock
                ? '#e11d48'
                : isSelfStop
                  ? '#7c3aed'
                  : isPrivateMask
                    ? '#0d9488'
                    : isLit
                      ? '#2563eb'
                      : undefined

              const cls = [
                'rp-trace',
                isLit && 'lit',
                isDim && 'dim',
                isDropped && 'faded',
                isVaultBlock && 'vault-blocked',
                isSelfStop && 'self-stop',
              ]
                .filter(Boolean)
                .join(' ')

              return (
                <g
                  key={e.id}
                  className={cls}
                  data-edge-id={e.id}
                  data-blocked={e.blocked?.reason}
                  style={strokeColor ? ({ '--trace-color': strokeColor } as CSSProperties) : undefined}
                  role={e.blocked ? 'img' : undefined}
                  aria-label={e.blocked ? BLOCK_LABEL[e.blocked.reason] : undefined}
                >
                  <path d={d} className="rp-trace-base" />
                  {hasCurrent && (
                    <path
                      d={d}
                      className={`rp-trace-current${isSelfStop ? ' violet' : isLit ? ' bright' : ''}`}
                      pathLength={100}
                    />
                  )}
                  {isSelfStop && (
                    <g className="rp-terminal-cap" transform={`translate(${p1.x} ${p1.y}) rotate(${angle})`}>
                      <line x1={-4} y1={-7} x2={-4} y2={7} />
                      <line x1={0} y1={-9} x2={0} y2={9} />
                    </g>
                  )}
                  {isVaultBlock && (
                    <g className="rp-vault-breaker" transform={`translate(${p1.x} ${p1.y})`}>
                      <circle r={8.5} />
                      <line x1={-3.5} y1={-3.5} x2={3.5} y2={3.5} />
                      <line x1={3.5} y1={-3.5} x2={-3.5} y2={3.5} />
                    </g>
                  )}
                </g>
              )
            })}
          </g>

          {/* Silicon chip modules */}
          {bundle.nodes.map((n) => {
            const box = layout.nodes[n.id]
            if (!box || !frame.visibleNodes.has(n.id)) return null
            return (
              <SiliconModule
                key={n.id}
                node={n}
                box={box}
                totalAssemblyBytes={totalAssemblyBytes}
                verdict={frame.jev.get(n.id)}
                dim={Boolean(focus && !traced.neighbors.has(n.id))}
                selected={selectedId === n.id}
                hasLeftPin={n.stage !== 'origin' && incomingSet.has(n.id)}
                hasRightPin={n.lane !== 'self' && n.drawer !== 'vault' && outgoingSet.has(n.id)}
                onSelect={() => select(n.id)}
                onHover={setHover}
              />
            )
          })}

          {/* Folded overflow module chips */}
          {extras.map(({ key, box, label, nodes }) => {
            const toggle = () => setMore(more === key ? undefined : key)
            return (
              <g
                key={key}
                className="rp-more-chip"
                role="button"
                tabIndex={0}
                aria-expanded={more === key}
                aria-label={`${label} +${nodes.length} 更多`}
                transform={`translate(${box.x} ${box.y})`}
                onClick={toggle}
                onKeyDown={(e) => onKeyActivate(e, toggle)}
              >
                <rect x={-box.w / 2} y={-box.h / 2} width={box.w} height={box.h} rx={8} />
                <text textAnchor="middle" dominantBaseline="central">
                  {more === key ? '收起折叠项' : `+${nodes.length} 条其余${label}`}
                </text>
              </g>
            )
          })}
        </g>
      </svg>

      {expanded && !selectedId && (
        <div className="rp-overflow" role="group" aria-label={expanded.label}>
          <div className="rp-inspector-head">
            <strong>
              {expanded.label}（其余 {expanded.nodes.length} 条）
            </strong>
            <button type="button" className="obs-clear-btn" aria-label="关闭列表" onClick={() => setMore(undefined)}>
              <X size={15} />
            </button>
          </div>
          {expanded.nodes.map((n) => (
            <button type="button" key={n.id} className="link-btn" onClick={() => select(n.id)}>
              {canvasLabel(n)}
            </button>
          ))}
        </div>
      )}

      {children}
    </div>
  )
}
