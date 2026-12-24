import { recordedRelations } from './recordedRelations'
import { masked } from './contextEvents'
import { toolMemories, toolReturns } from './evidence'
import { delivered } from './delivery'
import { useLayoutEffect, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import {
  Search,
  ChevronDown,
  ChevronUp,
  ArrowUpRight,
  BookOpen,
  ChevronRight,
  SlidersHorizontal,
  LockKeyhole,
  ShieldCheck,
  X,
} from 'lucide-react'
import { Link } from 'react-router'
import { useReplayCamera } from './useReplayCamera'
import { activeRoundAt, toolContext } from './signal'
import { canvasLabel, type ObserveReplayBundle, type ReplayNode } from './types'
import type { ReplayFrame } from './replayFrame'
import { truncateName, type ReplayGraph } from './memoryMap'

import { SignalKey, type Lens } from './SignalKey'
import { lensInfo, routeStory, retrievals, reviewStory } from './retrieval'
import { needsOverview } from './overview'
import { skyLayout } from './skyLayout'
import { rail } from './routes'
import { Synapses } from './Synapses'
import { storyAt } from './story'
export interface ReplayCameraHandle {
  zoomPct: number
  zoomIn: () => void
  zoomOut: () => void
  reset: () => void
}

interface Props {
  bundle: ObserveReplayBundle
  frame: ReplayFrame
  answer?: string
  cache?: ReactNode
  expanded: boolean
  onExpand: () => void
  playing: boolean
  selectedId: string | null
  onSelect: (id: string) => void
  onClearSelection: () => void
  graph: ReplayGraph | null
  usageId: string | null
  onCameraChange: (ctrl: ReplayCameraHandle) => void
  lens: Lens | null
  setLens: (v: Lens | null) => void
  children?: ReactNode
}
type RailProps = Pick<Props, 'bundle' | 'frame' | 'onSelect' | 'selectedId'>

/** Safety decisions and tool calls are events, not additional memories. */
function CallTrack({ bundle, frame, selectedId, onSelect }: RailProps) {
  const track = useRef<HTMLDivElement>(null)
  const notes = bundle.nodes.filter((n) => n.lane === 'self' || masked(n))
  const turns = bundle.nodes.filter((n) => n.kind === 'round')
  const active = activeRoundAt(
    bundle,
    frame.cursorMs,
    bundle.nodes.find((n) => n.id === selectedId),
  )
  useEffect(() => {
    const rail = track.current,
      el = rail?.querySelector<HTMLElement>('[aria-current=step]')
    if (!rail || !el || rail.scrollWidth <= rail.clientWidth) return
    rail.scrollLeft = Math.max(0, el.offsetLeft - rail.clientWidth * 0.4)
  }, [active])
  const props = (n: ReplayNode) => ({
    'aria-label': '节点：' + canvasLabel(n),
    'data-node-id': n.id,
    'aria-pressed': selectedId === n.id,
    title: canvasLabel(n),
    onClick: () => onSelect(n.id),
    'data-reached': frame.visibleNodes.has(n.id),
  })
  if (!notes.length && !turns.length) return null
  return (
    <div className="rp-track" data-phase={frame.stage}>
      {notes.length > 0 && (
        <div className="rp-safeguards">
          {notes.map((n) => {
            const note = bundle.selfNotes.find((s) => s.id === n.id)
            const vault = n.drawer === 'vault'
            const recorded = vault && Number(n.attrs?.recordedCount) > 0
            const label = vault
              ? recorded
                ? '保险箱拦截'
                : n.attrs?.recordedCount === 0
                  ? '回看隐藏'
                  : '保险箱'
              : n.drawer === 'private'
                ? '私人脱敏'
                : note?.source === 'related'
                  ? '回看关联'
                  : note?.source === 'tool'
                    ? 'R' + note.round + ' 日记'
                    : '自我记忆'
            const Icon = vault ? LockKeyhole : n.drawer === 'private' ? ShieldCheck : BookOpen
            return (
              <button
                key={n.id}
                type="button"
                {...props(n)}
                className={recorded ? 'rp-blocked' : n.lane === 'self' ? 'rp-self' : ''}
                data-flash={
                  recorded &&
                  frame.visibleNodes.has(n.id) &&
                  frame.cursorMs - n.atMs < Math.min(frame.durationMs * 0.055, 200)
                }
              >
                <Icon size={14} />
                <span>{label}</span>
              </button>
            )
          })}
        </div>
      )}
      <div className="rp-rounds" ref={track}>
        {turns.map((n, i) => {
          if (!frame.visibleNodes.has(n.id)) return null
          const round = Number(n.attrs?.round)
          const tools = bundle.nodes.filter((t) => t.kind === 'tool' && t.attrs?.round === round)
          const output =
            !tools.length &&
            frame.cursorMs >= frame.durationMs &&
            i === turns.length - 1 &&
            bundle.summary.status === 'returned' &&
            !bundle.coverage.missing.includes('incomplete_trace') &&
            !bundle.selfNotes.some((t) => t.source === 'tool' && t.round === round)
          return (
            <span
              className="rp-turn sn-round"
              data-round={round}
              key={n.id}
              aria-current={active === round ? 'step' : undefined}
            >
              {i > 0 && <ChevronRight size={12} />}
              <button type="button" {...props(n)}>
                第 {round} 轮{output ? ' · 输出' : ''}
              </button>
              {tools
                .filter((t) => frame.visibleNodes.has(t.id))
                .map((t) => {
                  const { role } = toolContext(t, bundle)
                  return (
                    <button key={t.id} type="button" {...props(t)} className="rp-probe">
                      {role || t.label}
                    </button>
                  )
                })}
            </span>
          )
        })}
      </div>
    </div>
  )
}

const access = (fn: () => void) => ({
  onClick: fn,
  onKeyDown: (e: React.KeyboardEvent<SVGGElement>) => {
    if (e.key === ' ' || e.key === 'Enter') {
      e.preventDefault()
      e.stopPropagation()
      fn()
    }
  },
})

export function ReplayCanvas({
  answer,
  expanded,
  onExpand,
  cache,
  bundle,
  frame,
  playing,
  selectedId,
  onSelect,
  onClearSelection,
  onCameraChange,
  lens,
  setLens,
  graph,
  usageId,
  children,
}: Props) {
  const { width, height, camera, center, pan, zoom, reset, bindings } = useReplayCamera()
  const [idle, setIdle] = useState('')
  const [preview, setPreview] = useState('')
  const [query, setQuery] = useState('')
  const [index, setIndex] = useState(0)
  const portrait = width < 660
  const { layout, scene } = useMemo(() => skyLayout(bundle, graph, width, height), [bundle, graph, width, height])
  const relations = recordedRelations(bundle, frame)
  const directory = relations.filter((e) => e.source === 'plan_entity').length
  const hopCount = relations.filter((e) => e.source === 'graph_hop').length
  const inputs = lens === 'input' && !selectedId ? layout.sites.filter(({ n }) => delivered(bundle, frame, n)) : []
  // Keep both ends of a focused route in the phone viewport without re-laying out the map.
  const inputYs: number[] = []
  const traceLens = lens === 'input' || lens === 'hop' || lens === 'vector'
  if (portrait && !playing && !selectedId && traceLens) {
    const points = new Set(inputs.map((p) => p.n.id))
    if (lens === 'hop')
      for (const edge of relations) {
        points.add(edge.from)
        points.add(edge.to)
      }
    if (lens !== 'input') {
      const routes = retrievals(bundle)
      for (const { n } of layout.sites) {
        const link = routes.get(n.id)
        if (link?.route !== lens || !frame.visibleNodes.has(n.id) || !frame.visibleEdges.has(link.edge.id)) continue
        points.add(link.edge.from)
        points.add(n.id)
      }
    }
    if (points.size) {
      inputYs.push(layout.hub.y)
      const hub = layout.labels.get('hub')
      if (hub) inputYs.push(hub.y - hub.height / 2, hub.y + hub.height / 2)
    }
    // Caption placement can extend well past its point on a crowded map.
    for (const p of layout.sites) {
      if (!points.has(p.n.id)) continue
      inputYs.push(p.y)
      const label = layout.labels.get(p.n.id)
      if (label) inputYs.push(label.y - label.height / 2, label.y + label.height / 2)
    }
  }
  if (portrait && !playing && (lens === 'agent' || selectedId)) {
    const selected = bundle.nodes.find((n) => n.id === selectedId)
    const refs = new Set<string>()
    layout.tools.forEach((tool, i) => {
      if (!frame.visibleNodes.has(tool.id)) return
      if (
        selected &&
        selected !== tool &&
        !(
          selected.kind === 'round' &&
          (selected.attrs?.round === tool.attrs?.round || toolReturns(bundle, tool, frame).includes(selected))
        )
      )
        return
      inputYs.push(layout.hub.y, layout.probes[i].y)
      for (const m of toolMemories(bundle, tool, frame)) refs.add(m.id)
    })
    for (const p of layout.sites) if (refs.has(p.n.id)) inputYs.push(p.y)
  }
  const low = Math.min(...inputYs)
  const high = Math.max(...inputYs)
  const focusY = inputYs.length ? (low + high) * 0.5 : undefined
  const fitHeight = portrait
    ? inputYs.length
      ? Math.max(
          lens === 'agent' || lens === 'hop' || lens === 'vector' ? 0.38 : 0.55,
          height / (high - low + (traceLens ? 54 : 144)),
        )
      : 1
    : height / layout.height
  const fit = Math.min(1, width / layout.width, fitHeight)
  const offsetX = (width - layout.width * fit) / 2
  const mapHeight = portrait ? Math.max(height, Math.ceil(layout.height * fit), !graph ? 740 : 0) : height
  const offsetY = Math.max(0, (mapHeight - layout.height * fit) / 2)
  const viewport = useRef<HTMLDivElement>(null)
  const visible = frame.visibleNodes
  const selectedRef = bundle.jevDecisions.find((d) => d.nodeId === selectedId)?.refNodeId ?? selectedId
  const current = layout.sites.find((p) => p.n.id === selectedRef)
  const peek = !selectedId && !playing && scene.points.find((p) => !p.node && p.id === idle)
  const hover = !playing && scene.points.find((p) => !p.node && p.id === preview)
  const reveal = hover || peek
  // The current graph may have thousands of quiet nodes. Its JSX and
  // geometry do not depend on the per-frame cursor or camera transform.
  const backdrop = useMemo(
    () => (
      <>
        {' '}
        <g className="sn-rest" fill="none" pointerEvents="none">
          {scene.lines.map(({ from, to }, i) => (
            <path
              d={rail(from, to, i % 2 ? 1 : -1).line}
              key={i}
              stroke="currentColor"
              strokeWidth={0.9}
              opacity={reveal && (reveal === from || reveal === to) ? 0.92 : 0.22}
            />
          ))}
        </g>
        <g className="sn-rest">
          {scene.points
            .filter((p) => !p.node)
            .map((p) => {
              const name = p.context!.name
              return (
                <g
                  key={p.id}
                  transform={'translate(' + p.x + ' ' + p.y + ')'}
                  role="button"
                  tabIndex={0}
                  className={'rp-idle' + (p.radius < 3.9 ? ' sn-far' : '')}
                  aria-label={'星图背景：' + name}
                  data-map-key={p.id}
                  aria-pressed={peek === p}
                  onPointerEnter={(e) => {
                    if (e.pointerType !== 'touch') setPreview(p.id)
                  }}
                  onPointerLeave={() => setPreview('')}
                  onFocus={() => setPreview(p.id)}
                  onBlur={() => setPreview('')}
                  {...access(() => {
                    setPreview('')
                    setIdle(p.id === idle ? '' : p.id)
                  })}
                >
                  <circle r={Math.max(p.radius + 5, 10)} fill="transparent" />
                  <circle className="rp-seed" r={p.radius} />
                </g>
              )
            })}
        </g>
      </>
    ),
    [scene, reveal, idle, peek],
  )
  const needle = query.trim().toLocaleLowerCase()
  const matches = needle
    ? layout.sites.filter(
        ({ n }) =>
          visible.has(n.id) && [n.alias, n.label, n.preview, n.id].some((t) => t?.toLocaleLowerCase().includes(needle)),
      )
    : []
  const found = matches.length ? matches[index % matches.length] : undefined
  const zoomPct = Math.round(camera.zoom * fit * 100)
  const overview = needsOverview(layout.sites.length, fit * camera.zoom)
  const highlight = selectedId || (needle && lens !== 'input') ? null : lens
  const names = inputs
    .slice(0, 2)
    .map(({ n }) => '「' + truncateName(canvasLabel(n), 150) + '」')
    .join(' 和 ')
  const pickedInputs = inputs.length
    ? names + (inputs.length > 2 ? ' 等 ' + inputs.length + ' 条记忆' : '') + ' 已进入首轮提示词'
    : '当前还没有可逐条确认的主脑输入'
  const say =
    highlight && !playing
      ? highlight === 'input'
        ? { heading: '送入主脑', text: pickedInputs, nodeId: undefined }
        : highlight === 'vector' || highlight === 'hop'
          ? { ...routeStory(bundle, frame, highlight, relations), nodeId: undefined }
          : highlight === 'jev'
            ? { ...reviewStory(bundle, frame), nodeId: undefined }
            : { heading: lensInfo[highlight].name, text: lensInfo[highlight].description, nodeId: undefined }
      : storyAt(bundle, frame, { answer, selectedId: selectedId ?? found?.n.id })
  const pick = (id: string) => {
    setIdle('')
    setLens(null)
    onSelect(id)
  }
  const clearSearch = () => {
    setQuery('')
    setIndex(0)
    reset()
  }
  const advance = (step: number) => setIndex((i) => (matches.length ? (i + matches.length + step) % matches.length : 0))
  useEffect(() => {
    onCameraChange({ zoomPct, zoomIn: () => zoom(1.22), zoomOut: () => zoom(1 / 1.22), reset })
  }, [zoomPct, onCameraChange, zoom, reset])
  useLayoutEffect(() => {
    if (!viewport.current) return
    if (found || current) {
      const site = current ?? found!
      if (found || (fit < 0.65 && layout.sites.length > 16) || portrait)
        center({ x: offsetX + site.x * fit, y: offsetY + site.y * fit }, 1 / fit)
      return
    }
    reset()
  }, [found, current, center, fit, offsetX, offsetY, portrait, reset, layout.sites.length])
  const activeStep = frame.stage
  useEffect(() => {
    const el = viewport.current
    if (!el || !portrait || current || found) return
    if (focusY !== undefined) {
      el.scrollTop = offsetY + focusY * fit - el.clientHeight / 2
      return
    }
    const target =
      activeStep === 'origin'
        ? layout.input
        : activeStep === 'guard'
          ? layout.guard
          : activeStep === 'rounds' || activeStep === 'assemble'
            ? layout.hub
            : undefined
    if (target) el.scrollTop = Math.max(0, offsetY + target.y * fit - el.clientHeight * 0.48)
  }, [portrait, activeStep, mapHeight, current, found, layout, offsetY, fit, focusY])
  useEffect(() => {
    const el = viewport.current
    if (!el || !portrait || !playing || camera.zoom !== 1 || found) return
    const key = frame.event?.nodeId
    const ref = bundle.jevDecisions.find((d) => d.nodeId === key)?.refNodeId ?? key
    const probe = bundle.nodes
      .filter((n) => n.kind === 'tool' && n.lane === 'main' && n.drawer !== 'private' && n.drawer !== 'vault')
      .findIndex((n) => n.id === key)
    const recent =
      probe >= 0
        ? layout.probes[probe]
        : activeStep === 'guard'
          ? layout.guard
          : layout.sites.find((p) => p.n.id === ref)
    if (recent) {
      const y = offsetY + recent.y * fit
      if (y < el.scrollTop + 35 || y > el.scrollTop + el.clientHeight - 90)
        el.scrollTop = Math.max(y - el.clientHeight / 2, 0)
    }
  }, [frame.event, bundle, activeStep, layout, portrait, playing, camera.zoom, found, offsetY, fit])
  return (
    <>
      <div className="sn-options">
        <SignalKey
          directoryOnly={
            !!directory &&
            !hopCount &&
            !Array.from(retrievals(bundle).values()).some((r) => r.route === 'hop' && frame.visibleEdges.has(r.edge.id))
          }
          lens={highlight}
          onChange={(v) => {
            onClearSelection()
            setLens(v)
            if (needle) clearSearch()
          }}
        />
        {needsOverview(layout.sites.length, fit) && (
          <button
            className="sn-read"
            type="button"
            onClick={() => (overview ? zoom(1 / (fit * camera.zoom)) : reset())}
            title={overview ? '悬停查看单条记忆，放大展开全部标签' : '恢复全图比例'}
          >
            {overview ? '放大看标签' : '回到全图'}
          </button>
        )}
        {
          <div className="sn-find">
            <Search size={14} />
            <input
              type="text"
              placeholder="定位已亮记忆"
              aria-label="图内定位记忆"
              value={query}
              onChange={(e) => {
                onClearSelection()
                setQuery(e.target.value)
                setIndex(0)
                setLens(null)
              }}
              onKeyDown={(e) => {
                e.stopPropagation()
                if (e.key === 'Enter') {
                  e.preventDefault()
                  advance(e.shiftKey ? -1 : 1)
                }
                if (e.key === 'Escape') clearSearch()
              }}
            />
            {needle && (
              <>
                <span aria-live="polite">
                  {found ? 1 + (index % matches.length) : 0}/{matches.length}
                </span>
                <button type="button" aria-label="上一个匹配" onClick={() => advance(-1)} disabled={matches.length < 2}>
                  <ChevronUp size={13} />
                </button>
                <button type="button" aria-label="下一个匹配" onClick={() => advance(1)} disabled={matches.length < 2}>
                  <ChevronDown size={13} />
                </button>
                <button type="button" aria-label="清空定位" onClick={clearSearch}>
                  <X size={13} />
                </button>
              </>
            )}
          </div>
        }
      </div>
      <div
        className="rp-canvas"
        data-lens={highlight ?? undefined}
        data-orientation={portrait ? 'vertical' : 'horizontal'}
        data-dock={current && current.x > layout.width * 0.6 ? 'left' : 'right'}
        onKeyDown={(e) => {
          if (e.key === 'Escape' && lens && !selectedId) {
            setLens(null)
            e.stopPropagation()
            return
          }
          if (e.key === 'Escape' && idle) {
            setIdle('')
            setPreview('')
            e.stopPropagation()
            return
          }
          if (e.metaKey || e.ctrlKey || e.altKey) return
          const delta: Record<string, [number, number]> = { w: [0, 35], a: [35, 0], s: [0, -35], d: [-35, 0] }
          if (delta[e.key]) pan(...delta[e.key])
          else if (e.key === '+' || e.key === '=') zoom(1.22)
          else if (e.key === '-') zoom(1 / 1.22)
          else if (e.key === '0') reset()
        }}
      >
        <div className="sn-scene">
          <div className="rp-view" ref={viewport} data-zoomed={camera.zoom !== 1}>
            <svg
              className="rp-svg"
              {...bindings}
              role="group"
              aria-label="记忆星图"
              tabIndex={-1}
              viewBox={'0 0 ' + width + ' ' + mapHeight}
              style={portrait ? { height: mapHeight } : undefined}
              onClick={(e) => {
                if (!(e.target as Element).closest('[role=button]')) {
                  setIdle('')
                  setLens(null)
                }
              }}
            >
              <g transform={'translate(' + camera.x + ' ' + camera.y + ') scale(' + camera.zoom + ')'}>
                <g transform={'translate(' + offsetX + ' ' + offsetY + ') scale(' + fit + ')'}>
                  {backdrop}
                  <g className="sn-rest">
                    {layout.sites
                      .filter((p) => !visible.has(p.n.id))
                      .map((p) => (
                        <circle
                          key={'rest-' + p.n.id}
                          data-rest-id={p.n.id}
                          cx={p.x}
                          cy={p.y}
                          fill="currentColor"
                          r={p.size * 0.28}
                          pointerEvents="none"
                        />
                      ))}
                  </g>
                  <Synapses
                    scene={scene}
                    bundle={bundle}
                    frame={frame}
                    playing={playing}
                    selectedId={selectedId}
                    scale={camera.zoom * fit}
                    lens={highlight}
                    foundId={found?.n.id}
                    onSelect={pick}
                    width={width}
                    layout={layout}
                  />
                  {reveal && (
                    <text
                      className="rp-map-name"
                      x={Math.max(66, Math.min(layout.width - 66, reveal.x))}
                      y={reveal.y < 38 ? reveal.y + 22 : reveal.y - 13}
                    >
                      {truncateName(reveal.context!.name, 115, 13)}
                    </text>
                  )}
                </g>
              </g>
            </svg>
          </div>
          {peek && usageId && (
            <div className="rp-glance" role="group" aria-label="星图背景详情">
              <span>
                <strong>{peek.context!.name}</strong> · 当前星图，未在本次回放中点亮
              </span>
              <Link
                to={
                  '/library?tab=repo&view=graph&q=' +
                  encodeURIComponent(peek.context!.name) +
                  '&replayUsageId=' +
                  encodeURIComponent(usageId)
                }
              >
                查看图谱 <ArrowUpRight size={13} />
              </Link>
              <button type="button" aria-label="关闭星图背景详情" onClick={() => setIdle('')}>
                <X size={14} />
              </button>
            </div>
          )}
          {children}
        </div>
        <div className="sn-phrase" aria-live={playing ? 'off' : 'polite'}>
          <small>{say.heading}</small>
          {say.nodeId ? (
            <button type="button" title={say.text} onClick={() => pick(say.nodeId!)}>
              <strong>{say.text}</strong>
            </button>
          ) : (
            <strong>{say.text}</strong>
          )}
        </div>
        <div className="sn-lens" data-many={!!bundle.rounds?.length}>
          <CallTrack bundle={bundle} frame={frame} selectedId={selectedId} onSelect={pick} />
          <button
            type="button"
            className="sn-details"
            aria-expanded={expanded}
            onClick={onExpand}
            aria-label={expanded ? '收起调试信息' : '展开调试信息'}
            title={expanded ? '收起调试信息' : '展开调试信息'}
          >
            <SlidersHorizontal size={14} />
            {expanded ? '收起' : '调试'}
          </button>
          {cache}
        </div>
      </div>
    </>
  )
}
