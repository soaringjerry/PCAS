import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import {
  ArrowUpRight,
  Download,
  FolderGit2,
  ListFilter,
  Maximize2,
  Minimize2,
  Minus,
  Plus,
  RotateCcw,
  Search,
  Sparkles,
  X,
} from 'lucide-react'
import { api } from '../store/api'
import { Button, Spinner, Tag } from './ui'
import type { KnowledgeTreeEntry } from './KnowledgeRepoView'
import '../styles/graph.css'

export interface KnowledgeGraphNode {
  key: string
  kind: 'project' | 'area' | 'person' | 'place' | 'topic'
  name: string
  count: number
  degree: number
  entityId?: string
  projectId?: string
  openTasks?: number
  latestAt?: string
}

export interface KnowledgeGraphEdge {
  source: string
  target: string
  weight: number
}

export interface KnowledgeGraphData {
  stats: {
    totalMemories: number
    semanticCount: number
    episodicCount: number
    referenceCount: number
    entityCount: number
    projectCount: number
    peopleCount: number
    placeCount: number
    areaCount: number
    topicCount: number
    sourceCount: number
  }
  nodes: KnowledgeGraphNode[]
  edges: KnowledgeGraphEdge[]
  totalNodes: number
  totalEdges: number
  maxWeight: number
  truncated: boolean
}

interface NodeDossier {
  node: KnowledgeTreeEntry
  earliestAt?: string
  latestAt?: string
  layerBreakdown: { semantic: number; episodic: number; reference: number }
  monthlyActivity: { month: string; count: number }[]
  relatedNodes: { key: string; kind: string; name: string; sharedCount: number }[]
  memories: {
    id: string
    text: string
    kind: string
    category: string
    memoryLayer: string
    expressedAt?: string
    sourceCount: number
    pinned?: boolean
  }[]
  totalMemories: number
}

interface PositionedNode extends KnowledgeGraphNode {
  x: number
  y: number
  r: number
}

const KIND_META: Record<string, { label: string; color: string; orbit: number }> = {
  area: { label: '领域', color: '#16a34a', orbit: 120 },
  project: { label: '工作室', color: '#0071e3', orbit: 215 },
  person: { label: '人物', color: '#7c3aed', orbit: 285 },
  place: { label: '地点', color: '#ea580c', orbit: 325 },
  topic: { label: '话题', color: '#0891b2', orbit: 375 },
}

const LAYER_LABELS: Record<string, string> = {
  semantic: '语义状态',
  episodic: '情节经历',
  reference: '参考资料',
}

function hashSeed(str: string): number {
  let h = 2166136261
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i)
    h = Math.imul(h, 16777619)
  }
  return (h >>> 0) / 4294967295
}

/** Deterministic force-directed constellation layout settled in ~12ms with zero external physics deps. */
function computeLayout(nodes: KnowledgeGraphNode[], edges: KnowledgeGraphEdge[]): PositionedNode[] {
  if (nodes.length === 0) return []
  const maxCount = Math.max(1, ...nodes.map((n) => n.count))
  const maxWeight = Math.max(1, ...edges.map((e) => e.weight))
  const cx = 600
  const cy = 360

  const positioned: PositionedNode[] = nodes.map((n, idx) => {
    const meta = KIND_META[n.kind] ?? KIND_META.topic
    const angle = idx * 2.399963229728653 + hashSeed(n.key) * 0.4
    const spread = meta.orbit * (0.65 + 0.55 * hashSeed(n.key + ':r'))
    const norm = Math.log1p(n.count) / Math.log1p(maxCount)
    const r = 9 + norm * 17 + (n.kind === 'area' ? 3 : n.kind === 'project' ? 2 : 0)
    return {
      ...n,
      x: cx + Math.cos(angle) * spread,
      y: cy + Math.sin(angle) * spread * 0.78,
      r,
    }
  })

  const indexByKey = new Map<string, number>()
  positioned.forEach((n, i) => indexByKey.set(n.key, i))

  const vx = new Float64Array(positioned.length)
  const vy = new Float64Array(positioned.length)
  const iterations = positioned.length > 110 ? 140 : 180

  for (let step = 0; step < iterations; step++) {
    const cool = 1 - step / (iterations + 20)
    // 1. Repulsion + generous collision avoidance so labels breathe at 100% zoom
    for (let i = 0; i < positioned.length; i++) {
      const a = positioned[i]
      for (let j = i + 1; j < positioned.length; j++) {
        const b = positioned[j]
        let dx = b.x - a.x
        let dy = b.y - a.y
        const distSq = dx * dx + dy * dy + 0.01
        const dist = Math.sqrt(distSq)
        const minGap = a.r + b.r + 50
        let repulse = 6800 / distSq
        if (dist < minGap) {
          repulse += (minGap - dist) * 0.52
        }
        dx /= dist
        dy /= dist
        vx[i] -= dx * repulse
        vy[i] -= dy * repulse
        vx[j] += dx * repulse
        vy[j] += dy * repulse
      }
    }

    // 2. Co-occurrence spring attraction along real edges
    for (const e of edges) {
      const si = indexByKey.get(e.source)
      const ti = indexByKey.get(e.target)
      if (si === undefined || ti === undefined) continue
      const a = positioned[si]
      const b = positioned[ti]
      const dx = b.x - a.x
      const dy = b.y - a.y
      const dist = Math.sqrt(dx * dx + dy * dy) + 0.01
      const wNorm = Math.log1p(e.weight) / Math.log1p(maxWeight)
      const ideal = 148 - wNorm * 48
      const force = (dist - ideal) * (0.016 + wNorm * 0.028)
      const fx = (dx / dist) * force
      const fy = (dy / dist) * force
      vx[si] += fx
      vy[si] += fy
      vx[ti] -= fx
      vy[ti] -= fy
    }

    // 3. Gentle center gravity favoring wide 16:9 horizontal spread
    for (let i = 0; i < positioned.length; i++) {
      const n = positioned[i]
      const pull = n.kind === 'area' ? 0.012 : n.kind === 'project' ? 0.0085 : 0.006
      vx[i] += (cx - n.x) * pull * 0.72
      vy[i] += (cy - n.y) * pull * 1.25
      vx[i] *= 0.82
      vy[i] *= 0.82
      const maxStep = 28 * cool + 2
      const spd = Math.sqrt(vx[i] * vx[i] + vy[i] * vy[i])
      if (spd > maxStep) {
        vx[i] = (vx[i] / spd) * maxStep
        vy[i] = (vy[i] / spd) * maxStep
      }
      n.x += vx[i]
      n.y += vy[i]
    }
  }

  // 4. Auto-fit constellation cleanly inside the 1200x720 viewport with generous padding
  let minX = Infinity
  let maxX = -Infinity
  let minY = Infinity
  let maxY = -Infinity
  for (const n of positioned) {
    if (n.x - n.r < minX) minX = n.x - n.r
    if (n.x + n.r > maxX) maxX = n.x + n.r
    if (n.y - n.r < minY) minY = n.y - n.r
    if (n.y + n.r > maxY) maxY = n.y + n.r
  }
  const spanX = Math.max(1, maxX - minX)
  const spanY = Math.max(1, maxY - minY)
  const padX = 95
  const padTop = 76
  const padBottom = 68
  const availW = 1200 - padX * 2
  const availH = 720 - padTop - padBottom
  const fit = Math.min(1.08, availW / spanX, availH / spanY)
  const midX = (minX + maxX) / 2
  const midY = (minY + maxY) / 2
  const targetMidY = padTop + availH / 2
  for (const n of positioned) {
    n.x = 600 + (n.x - midX) * fit
    n.y = targetMidY + (n.y - midY) * fit
  }

  return positioned
}

export function GlobalKnowledgeGraph({
  selectedKey,
  onSelectKey,
  onOpenRepoNode,
  onOpenMemory,
  onFilterInList,
}: {
  selectedKey: string
  onSelectKey: (key: string) => void
  onOpenRepoNode: (key: string) => void
  onOpenMemory: (memoryId: string) => void
  onFilterInList: (entry: KnowledgeTreeEntry) => void
}) {
  const [limit, setLimit] = useState<50 | 95 | 150>(95)
  const [data, setData] = useState<KnowledgeGraphData | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [kindFilter, setKindFilter] = useState<string>('all')
  const [strongOnly, setStrongOnly] = useState(false)
  const [search, setSearch] = useState('')
  const [hoveredKey, setHoveredKey] = useState<string>('')
  const [fullscreen, setFullscreen] = useState(false)
  const [zoom, setZoom] = useState(1)
  const [pan, setPan] = useState({ x: 0, y: 0 })
  const [dragOverrides, setDragOverrides] = useState<Record<string, { x: number; y: number }>>({})

  // Selected node dossier
  const [dossier, setDossier] = useState<NodeDossier | null>(null)
  const [dossierLoading, setDossierLoading] = useState(false)
  const [layerFilter, setLayerFilter] = useState<'all' | 'semantic' | 'episodic' | 'reference'>('all')

  const stageRef = useRef<HTMLDivElement | null>(null)
  const panState = useRef<{ mode: 'none' | 'pan' | 'node'; key?: string; startX: number; startY: number; origX: number; origY: number; moved: boolean }>({
    mode: 'none',
    startX: 0,
    startY: 0,
    origX: 0,
    origY: 0,
    moved: false,
  })

  useEffect(() => {
    let alive = true
    api<KnowledgeGraphData>(`/v1/workspace/knowledge/graph?limit=${limit}`)
      .then((res) => {
        if (!alive) return
        setData(res)
        setError('')
        setDragOverrides({})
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
  }, [limit])

  useEffect(() => {
    if (!selectedKey) return
    let alive = true
    api<NodeDossier>(`/v1/workspace/knowledge/node?key=${encodeURIComponent(selectedKey)}&limit=30`)
      .then((res) => {
        if (!alive) return
        setDossier(res)
        setDossierLoading(false)
      })
      .catch(() => {
        if (alive) setDossierLoading(false)
      })
    return () => {
      alive = false
    }
  }, [selectedKey])

  // Escape exits fullscreen cleanly.
  useEffect(() => {
    if (!fullscreen) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setFullscreen(false)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [fullscreen])

  const baseLayout = useMemo(() => {
    if (!data) return []
    return computeLayout(data.nodes, data.edges)
  }, [data])

  const positioned = useMemo(() => {
    return baseLayout.map((n) => {
      const ov = dragOverrides[n.key]
      return ov ? { ...n, x: ov.x, y: ov.y } : n
    })
  }, [baseLayout, dragOverrides])

  const nodeByKey = useMemo(() => {
    const m = new Map<string, PositionedNode>()
    for (const n of positioned) m.set(n.key, n)
    return m
  }, [positioned])

  const visibleNodes = useMemo(() => {
    return positioned.filter((n) => kindFilter === 'all' || n.kind === kindFilter)
  }, [positioned, kindFilter])

  const visibleKeySet = useMemo(() => new Set(visibleNodes.map((n) => n.key)), [visibleNodes])

  const visibleEdges = useMemo(() => {
    if (!data) return []
    return data.edges.filter(
      (e) => visibleKeySet.has(e.source) && visibleKeySet.has(e.target) && (!strongOnly || e.weight >= 2),
    )
  }, [data, visibleKeySet, strongOnly])

  // Active focus key for 1-hop illumination: hover takes priority, then selected node.
  const focusKey = hoveredKey || selectedKey
  const focusNeighbors = useMemo(() => {
    const s = new Set<string>()
    if (!focusKey) return s
    s.add(focusKey)
    for (const e of visibleEdges) {
      if (e.source === focusKey) s.add(e.target)
      if (e.target === focusKey) s.add(e.source)
    }
    return s
  }, [focusKey, visibleEdges])

  const searchHits = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q || !data) return []
    return positioned.filter((n) => n.name.toLowerCase().includes(q)).slice(0, 8)
  }, [search, data, positioned])

  const flyToNode = (key: string) => {
    const target = nodeByKey.get(key)
    if (target) {
      const stageW = stageRef.current?.clientWidth ?? 1200
      const stageH = stageRef.current?.clientHeight ?? 640
      const nextZoom = Math.max(zoom, 1.35)
      // Shift slightly left when drawer opens on desktop so selected node sits in clear view.
      const xOffset = stageW > 760 ? -150 : 0
      setZoom(nextZoom)
      setPan({
        x: stageW / 2 + xOffset - target.x * nextZoom,
        y: stageH / 2 - target.y * nextZoom,
      })
    }
    setDossierLoading(true)
    setLayerFilter('all')
    onSelectKey(key)
    setSearch('')
  }

  const resetCamera = () => {
    setZoom(1)
    setPan({ x: 0, y: 0 })
    setDragOverrides({})
  }

  const onWheel = (e: React.WheelEvent<SVGSVGElement>) => {
    e.preventDefault()
    const rect = e.currentTarget.getBoundingClientRect()
    const mx = e.clientX - rect.left
    const my = e.clientY - rect.top
    const factor = e.deltaY < 0 ? 1.12 : 0.89
    const nextZoom = Math.min(3.2, Math.max(0.35, zoom * factor))
    const scaleRatio = nextZoom / zoom
    setZoom(nextZoom)
    setPan((prev) => ({
      x: mx - (mx - prev.x) * scaleRatio,
      y: my - (my - prev.y) * scaleRatio,
    }))
  }

  const onCanvasPointerDown = (e: React.PointerEvent<SVGSVGElement>) => {
    if ((e.target as Element).closest('.gkg-node')) return
    e.currentTarget.setPointerCapture(e.pointerId)
    panState.current = { mode: 'pan', startX: e.clientX, startY: e.clientY, origX: pan.x, origY: pan.y, moved: false }
  }

  const onNodePointerDown = (e: React.PointerEvent<SVGGElement>, n: PositionedNode) => {
    e.stopPropagation()
    e.currentTarget.ownerSVGElement?.setPointerCapture(e.pointerId)
    panState.current = { mode: 'node', key: n.key, startX: e.clientX, startY: e.clientY, origX: n.x, origY: n.y, moved: false }
  }

  const onPointerMove = (e: React.PointerEvent<SVGSVGElement>) => {
    const st = panState.current
    if (st.mode === 'none') return
    const dx = e.clientX - st.startX
    const dy = e.clientY - st.startY
    if (Math.abs(dx) > 3 || Math.abs(dy) > 3) st.moved = true
    if (st.mode === 'pan') {
      setPan({ x: st.origX + dx, y: st.origY + dy })
    } else if (st.mode === 'node' && st.key) {
      const nx = st.origX + dx / zoom
      const ny = st.origY + dy / zoom
      setDragOverrides((prev) => ({ ...prev, [st.key!]: { x: nx, y: ny } }))
    }
  }

  const onPointerUp = (e: React.PointerEvent<SVGSVGElement>) => {
    const st = panState.current
    if (st.mode === 'node' && st.key && !st.moved) {
      flyToNode(st.key)
    } else if (st.mode === 'pan' && !st.moved && selectedKey) {
      onSelectKey('')
      setDossier(null)
    }
    panState.current = { mode: 'none', startX: 0, startY: 0, origX: 0, origY: 0, moved: false }
    try {
      e.currentTarget.releasePointerCapture(e.pointerId)
    } catch {
      // ignore
    }
  }

  const activeDossier = selectedKey && dossier?.node.key === selectedKey ? dossier : null
  const filteredDossierMemories = useMemo(() => {
    if (!activeDossier) return []
    if (layerFilter === 'all') return activeDossier.memories
    return activeDossier.memories.filter((m) => m.memoryLayer === layerFilter)
  }, [activeDossier, layerFilter])

  const maxMonthCount = Math.max(1, ...(activeDossier?.monthlyActivity.map((m) => m.count) ?? [1]))
  const totalLayers = activeDossier
    ? Math.max(1, activeDossier.layerBreakdown.semantic + activeDossier.layerBreakdown.episodic + activeDossier.layerBreakdown.reference)
    : 1

  return (
    <div className={`gkg-shell${fullscreen ? ' fullscreen' : ''}`}>
      {/* Top Interactive Glass Toolbar */}
      <div className="gkg-toolbar">
        <div className="gkg-toolbar-left">
          <div className="gkg-search-wrap">
            <Search size={14} className="gkg-search-icon" aria-hidden />
            <input
              className="gkg-search"
              aria-label="搜索图谱节点"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && searchHits.length > 0) {
                  flyToNode(searchHits[0].key)
                }
              }}
              placeholder="定位节点：项目、领域、人、地点…"
            />
            {searchHits.length > 0 && (
              <div className="gkg-search-hits" role="listbox">
                {searchHits.map((hit) => {
                  const meta = KIND_META[hit.kind] ?? KIND_META.topic
                  return (
                    <button key={hit.key} type="button" className="gkg-search-hit" onClick={() => flyToNode(hit.key)}>
                      <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7 }}>
                        <span className="gkg-dot" style={{ background: meta.color }} />
                        {hit.name}
                      </span>
                      <span style={{ fontSize: 11.5, color: 'var(--label-3)' }}>{meta.label} · {hit.count}</span>
                    </button>
                  )
                })}
              </div>
            )}
          </div>

          <div className="gkg-filter-pills" role="group" aria-label="按节点类型筛选">
            <button type="button" className={`gkg-pill${kindFilter === 'all' ? ' active' : ''}`} onClick={() => setKindFilter('all')}>
              全部 {data?.nodes.length ?? 0}
            </button>
            {(['area', 'project', 'person', 'place', 'topic'] as const).map((k) => {
              const meta = KIND_META[k]
              const cnt = data?.nodes.filter((n) => n.kind === k).length ?? 0
              return (
                <button
                  key={k}
                  type="button"
                  className={`gkg-pill${kindFilter === k ? ' active' : ''}`}
                  onClick={() => setKindFilter(kindFilter === k ? 'all' : k)}
                >
                  <span className="gkg-dot" style={{ background: meta.color }} />
                  {meta.label} {cnt}
                </button>
              )
            })}
          </div>
        </div>

        <div className="gkg-toolbar-right">
          <div className="gkg-density" role="group" aria-label="图谱节点密度">
            {([50, 95, 150] as const).map((n) => (
              <button
                key={n}
                type="button"
                className={limit === n ? 'active' : ''}
                onClick={() => {
                  setLoading(true)
                  setLimit(n)
                }}
              >
                {n === 50 ? '精简' : n === 95 ? '标准' : '全景'} {n}
              </button>
            ))}
          </div>
          <button
            type="button"
            className={`gkg-pill${strongOnly ? ' active' : ''}`}
            onClick={() => setStrongOnly((v) => !v)}
          >
            仅强关联
          </button>
          <a className="btn btn-sm" href="/v1/workspace/knowledge/export.zip" download="pcas-knowledge-repo.zip">
            <Download size={13} /> 导出仓库
          </a>
        </div>
      </div>

      {/* Giant Interactive Constellation Stage */}
      <div className="gkg-stage" ref={stageRef}>
        {data && (
          <div className="gkg-hud-stats">
            <span>
              <strong>{data.stats.totalMemories}</strong> 条结构化记忆
            </span>
            <span>
              <strong>{visibleNodes.length}</strong> / {data.totalNodes} 节点
            </span>
            <span>
              <strong>{visibleEdges.length}</strong> 条真实共现边
            </span>
            <span>
              语义 <strong>{data.stats.semanticCount}</strong> · 情节 <strong>{data.stats.episodicCount}</strong>
            </span>
          </div>
        )}

        {loading && !data ? (
          <div className="gkg-empty">
            <Spinner />
            <span>正在从记忆核心实时编织全景知识图谱…</span>
          </div>
        ) : error ? (
          <div className="gkg-empty">
            <span>图谱暂时没读出来：{error}</span>
          </div>
        ) : visibleNodes.length === 0 ? (
          <div className="gkg-empty">
            <Sparkles size={26} />
            <strong>图谱还没有可展示的节点</strong>
            <span className="small muted">随着你和秘书对话或导入资料，人物、项目、领域和地点会自动在这里连成网。</span>
          </div>
        ) : (
          <svg
            className="gkg-svg"
            viewBox="0 0 1200 720"
            preserveAspectRatio="xMidYMid meet"
            role="img"
            aria-label="全景交互知识图谱"
            onWheel={onWheel}
            onPointerDown={onCanvasPointerDown}
            onPointerMove={onPointerMove}
            onPointerUp={onPointerUp}
          >
            <g transform={`translate(${pan.x}, ${pan.y}) scale(${zoom})`}>
              {/* Co-occurrence Edges */}
              {visibleEdges.map((edge) => {
                const a = nodeByKey.get(edge.source)
                const b = nodeByKey.get(edge.target)
                if (!a || !b) return null
                const isLit = focusKey !== '' && (edge.source === focusKey || edge.target === focusKey)
                const isDim = focusKey !== '' && !isLit
                const wRatio = Math.log1p(edge.weight) / Math.log1p(Math.max(1, data?.maxWeight ?? 1))
                const strokeWidth = (0.7 + wRatio * 2.6) / Math.sqrt(Math.max(0.6, zoom))
                const opacity = isLit ? 0.85 : 0.16 + wRatio * 0.34
                return (
                  <line
                    key={`${edge.source}-${edge.target}`}
                    x1={a.x}
                    y1={a.y}
                    x2={b.x}
                    y2={b.y}
                    className={`gkg-edge${isLit ? ' lit' : isDim ? ' dim' : ''}`}
                    strokeWidth={strokeWidth}
                    opacity={opacity}
                  />
                )
              })}

              {/* Interactive Entity Nodes */}
              {visibleNodes.map((n, idx) => {
                const meta = KIND_META[n.kind] ?? KIND_META.topic
                const isSelected = n.key === selectedKey
                const isHovered = n.key === hoveredKey
                const isNeighbor = focusKey !== '' && focusNeighbors.has(n.key)
                const isDim = focusKey !== '' && !isNeighbor
                const showLabel =
                  isSelected ||
                  isHovered ||
                  isNeighbor ||
                  zoom >= 1.25 ||
                  idx < 28 ||
                  n.kind === 'area' ||
                  (n.kind === 'project' && idx < 45)
                const labelFont = Math.max(9.5, Math.min(13.5, (10.5 + (n.r - 9) * 0.16) / Math.pow(zoom, 0.35)))
                const displayName = n.name.length > 14 && !isHovered && !isSelected ? n.name.slice(0, 13) + '…' : n.name
                return (
                  <g
                    key={n.key}
                    className={`gkg-node${isSelected ? ' selected' : ''}${isDim ? ' dim' : ''}`}
                    transform={`translate(${n.x}, ${n.y})`}
                    onPointerDown={(e) => onNodePointerDown(e, n)}
                    onMouseEnter={() => setHoveredKey(n.key)}
                    onMouseLeave={() => setHoveredKey('')}
                  >
                    <title>{`${n.name}（${meta.label} · ${n.count} 条记忆 · ${n.degree} 条关联）`}</title>
                    {(isSelected || isHovered || n.r >= 18) && (
                      <circle
                        r={n.r + (isSelected ? 7 : 5)}
                        fill={meta.color}
                        opacity={isSelected ? 0.24 : 0.13}
                      />
                    )}
                    <circle
                      className="gkg-node-circle"
                      r={n.r}
                      fill={meta.color}
                      stroke={isSelected ? '#ffffff' : 'var(--elevated)'}
                      strokeWidth={isSelected ? 2.5 : 1.5}
                    />
                    {n.r >= 15 && (
                      <text className="gkg-node-count" fontSize={Math.max(9, n.r * 0.54)}>
                        {n.count}
                      </text>
                    )}
                    {n.projectId && (
                      <circle cx={n.r * 0.72} cy={-n.r * 0.72} r={3.5} fill="#22c55e" stroke="var(--elevated)" strokeWidth={1.2} />
                    )}
                    {showLabel && (
                      <text
                        className="gkg-node-label"
                        y={n.r + labelFont + 2}
                        textAnchor="middle"
                        fontSize={labelFont}
                      >
                        {displayName}
                      </text>
                    )}
                  </g>
                )
              })}
            </g>
          </svg>
        )}

        {/* Zoom / Reset / Fullscreen Floating HUD */}
        <div className="gkg-hud-controls" role="group" aria-label="图谱缩放与全屏控制">
          <button type="button" className="gkg-ctrl-btn" aria-label="缩小图谱" onClick={() => setZoom((z) => Math.max(0.35, z * 0.82))}>
            <Minus size={15} />
          </button>
          <span className="gkg-zoom-pct">{Math.round(zoom * 100)}%</span>
          <button type="button" className="gkg-ctrl-btn" aria-label="放大图谱" onClick={() => setZoom((z) => Math.min(3.2, z * 1.22))}>
            <Plus size={15} />
          </button>
          <button type="button" className="gkg-ctrl-btn" aria-label="重置视角" title="重置视角" onClick={resetCamera}>
            <RotateCcw size={14} />
          </button>
          <button
            type="button"
            className="gkg-ctrl-btn"
            aria-label={fullscreen ? '退出全屏' : '沉浸全屏'}
            title={fullscreen ? '退出全屏' : '沉浸全屏'}
            onClick={() => setFullscreen((v) => !v)}
          >
            {fullscreen ? <Minimize2 size={14} /> : <Maximize2 size={14} />}
          </button>
        </div>

        <div className="gkg-hint">滚轮缩放 · 拖动画布平移 · 拖动节点排布 · 点击节点展开档案</div>

        {/* Right Slide-Over Node Dossier Drawer */}
        {selectedKey && (
          <aside className="gkg-drawer" aria-label="节点知识档案">
            <div className="gkg-drawer-head">
              <div>
                <h2 className="gkg-drawer-title">
                  {activeDossier ? (
                    <>
                      <span className="gkg-dot" style={{ background: (KIND_META[activeDossier.node.kind] ?? KIND_META.topic).color }} />
                      {activeDossier.node.name}
                      <Tag tone="info">{(KIND_META[activeDossier.node.kind] ?? KIND_META.topic).label}</Tag>
                    </>
                  ) : (
                    <span>正在加载节点档案…</span>
                  )}
                </h2>
                {activeDossier && (
                  <p className="small muted" style={{ margin: '4px 0 0' }}>
                    共 {activeDossier.totalMemories} 条记忆
                    {activeDossier.latestAt ? ` · 最近 ${activeDossier.latestAt.slice(0, 10)}` : ''}
                  </p>
                )}
              </div>
              <button
                type="button"
                className="gkg-ctrl-btn"
                aria-label="关闭节点档案"
                onClick={() => {
                  onSelectKey('')
                  setDossier(null)
                }}
              >
                <X size={16} />
              </button>
            </div>

            <div className="gkg-drawer-body">
              {dossierLoading && !activeDossier ? (
                <div style={{ display: 'flex', justifyContent: 'center', padding: 28 }}>
                  <Spinner />
                </div>
              ) : activeDossier ? (
                <>
                  {/* Quick Action Buttons */}
                  <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                    {activeDossier.node.projectId && (
                      <Link className="btn btn-primary btn-sm" to={`/t/${activeDossier.node.projectId}`}>
                        打开工作室 <ArrowUpRight size={13} />
                      </Link>
                    )}
                    <Button size="sm" onClick={() => onOpenRepoNode(activeDossier.node.key)}>
                      <FolderGit2 size={13} /> 目录树视图
                    </Button>
                    <Button size="sm" onClick={() => onFilterInList(activeDossier.node)}>
                      <ListFilter size={13} /> 记忆列表
                    </Button>
                  </div>

                  {/* Layer Breakdown Bar */}
                  <div>
                    <div className="gkg-layer-bar">
                      <span className="gkg-layer-seg sem" style={{ width: `${(activeDossier.layerBreakdown.semantic / totalLayers) * 100}%` }} />
                      <span className="gkg-layer-seg epi" style={{ width: `${(activeDossier.layerBreakdown.episodic / totalLayers) * 100}%` }} />
                      <span className="gkg-layer-seg ref" style={{ width: `${(activeDossier.layerBreakdown.reference / totalLayers) * 100}%` }} />
                    </div>
                    <div style={{ display: 'flex', gap: 10, marginTop: 6, fontSize: 11.5, color: 'var(--label-2)' }}>
                      <span>语义 {activeDossier.layerBreakdown.semantic}</span>
                      <span>情节 {activeDossier.layerBreakdown.episodic}</span>
                      <span>参考 {activeDossier.layerBreakdown.reference}</span>
                    </div>
                  </div>

                  {/* Mini 12-Month Activity Sparkbar */}
                  {activeDossier.monthlyActivity.length > 0 && (
                    <div>
                      <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--label-2)', marginBottom: 6 }}>近期活跃节律</div>
                      <div className="gkg-mini-bars">
                        {activeDossier.monthlyActivity.map((m) => (
                          <div key={m.month} className="gkg-mini-bar-col" title={`${m.month}：${m.count} 条`}>
                            <div className="gkg-mini-bar" style={{ height: `${Math.max(10, (m.count / maxMonthCount) * 100)}%` }} />
                          </div>
                        ))}
                      </div>
                    </div>
                  )}

                  {/* Clickable 1-Hop Neighbors */}
                  {activeDossier.relatedNodes.length > 0 && (
                    <div>
                      <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--label-2)', marginBottom: 6 }}>
                        强关联节点（点击飞跃聚焦）
                      </div>
                      <div className="gkg-neighbors">
                        {activeDossier.relatedNodes.slice(0, 10).map((rel) => {
                          const rm = KIND_META[rel.kind] ?? KIND_META.topic
                          return (
                            <button
                              key={rel.key}
                              type="button"
                              className="gkg-neighbor-btn"
                              onClick={() => flyToNode(rel.key)}
                            >
                              <span className="gkg-dot" style={{ background: rm.color }} />
                              {rel.name}
                              <span style={{ color: 'var(--label-3)' }}>{rel.sharedCount}</span>
                            </button>
                          )
                        })}
                      </div>
                    </div>
                  )}

                  {/* Layer-filterable Memory Cards */}
                  <div>
                    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 8, gap: 6 }}>
                      <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--label-2)' }}>
                        关联记忆（{filteredDossierMemories.length}）
                      </span>
                      <div style={{ display: 'flex', gap: 4 }}>
                        {(['all', 'semantic', 'episodic'] as const).map((lv) => (
                          <button
                            key={lv}
                            type="button"
                            className={`gkg-pill${layerFilter === lv ? ' active' : ''}`}
                            style={{ padding: '2px 7px', fontSize: 11 }}
                            onClick={() => setLayerFilter(lv)}
                          >
                            {lv === 'all' ? '全部' : LAYER_LABELS[lv]}
                          </button>
                        ))}
                      </div>
                    </div>
                    <div className="gkg-mem-list">
                      {filteredDossierMemories.slice(0, 18).map((mem) => (
                        <button key={mem.id} type="button" className="gkg-mem-card" onClick={() => onOpenMemory(mem.id)}>
                          <span className="gkg-mem-text">{mem.text}</span>
                          <span className="gkg-mem-meta">
                            <span>{LAYER_LABELS[mem.memoryLayer] ?? mem.memoryLayer}</span>
                            {mem.expressedAt && <span>{mem.expressedAt.slice(0, 10)}</span>}
                            {mem.sourceCount > 0 && <span>{mem.sourceCount} 份来源</span>}
                          </span>
                        </button>
                      ))}
                    </div>
                  </div>
                </>
              ) : null}
            </div>
          </aside>
        )}
      </div>
    </div>
  )
}
