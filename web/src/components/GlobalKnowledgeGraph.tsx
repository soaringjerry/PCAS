import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import {
  ArrowUpRight,
  Download,
  EyeOff,
  FolderGit2,
  GitBranch,
  ListFilter,
  Maximize2,
  Minimize2,
  Minus,
  Plus,
  RotateCcw,
  Scissors,
  Search,
  SlidersHorizontal,
  Sparkles,
  X,
} from 'lucide-react'
import { api } from '../store/api'
import { Button, Spinner, Tag } from './ui'
import type { KnowledgeTreeEntry } from './KnowledgeRepoView'
import { OntologyCuratorModal } from './OntologyCuratorModal'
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
  parentKey?: string
  parentName?: string
  childrenCount?: number
  hidden?: boolean
}

export interface KnowledgeGraphEdge {
  source: string
  target: string
  weight: number
  kind?: 'hierarchy' | 'claim' | 'conversation'
  relationType?: string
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
  hiddenCount?: number
  orphanCount?: number
  hierarchyEdgeCount?: number
  pendingProposalCount?: number
}

interface NodeDossier {
  node: KnowledgeTreeEntry
  parent?: { key: string; kind: string; name: string; sharedCount: number }
  children?: { key: string; kind: string; name: string; sharedCount: number }[]
  hidden?: boolean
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

const VB_W = 1440
const VB_H = 720

const KIND_META: Record<string, { label: string; color: string; sector: number }> = {
  area: { label: '领域', color: '#16a34a', sector: 0 },
  project: { label: '工作室', color: '#0071e3', sector: 1.25 },
  person: { label: '人物', color: '#7c3aed', sector: 2.5 },
  place: { label: '地点', color: '#ea580c', sector: 3.75 },
  topic: { label: '话题', color: '#0891b2', sector: 5.0 },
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

/** Extract a sparse, structurally clear backbone (Max Spanning Forest + top-2 strong links per node). */
function computeBackboneEdges(nodes: KnowledgeGraphNode[], edges: KnowledgeGraphEdge[]): KnowledgeGraphEdge[] {
  if (edges.length <= Math.max(24, nodes.length)) return edges
  const sorted = [...edges].sort((a, b) => b.weight - a.weight)
  const parent = new Map<string, string>()
  const find = (x: string): string => {
    let cur = x
    while (parent.get(cur) && parent.get(cur) !== cur) {
      cur = parent.get(cur)!
    }
    let p = x
    while (parent.get(p) && parent.get(p) !== cur) {
      const next = parent.get(p)!
      parent.set(p, cur)
      p = next
    }
    return cur
  }
  for (const n of nodes) parent.set(n.key, n.key)

  const picked = new Set<string>()
  const out: KnowledgeGraphEdge[] = []
  const deg = new Map<string, number>()

  // Pass 0: Always preserve explicit parent-child hierarchy edges as the structural skeleton!
  for (const e of sorted) {
    if (e.kind !== 'hierarchy') continue
    const k = `${e.source}|${e.target}`
    if (picked.has(k)) continue
    picked.add(k)
    out.push(e)
    const ra = find(e.source)
    const rb = find(e.target)
    if (ra !== rb) parent.set(ra, rb)
    deg.set(e.source, (deg.get(e.source) ?? 0) + 1)
    deg.set(e.target, (deg.get(e.target) ?? 0) + 1)
  }

  // Pass 1: Maximum Spanning Forest keeps every connected cluster intact without hairball loops.
  for (const e of sorted) {
    const k = `${e.source}|${e.target}`
    if (picked.has(k)) continue
    const ra = find(e.source)
    const rb = find(e.target)
    if (ra !== rb) {
      parent.set(ra, rb)
      picked.add(k)
      out.push(e)
      deg.set(e.source, (deg.get(e.source) ?? 0) + 1)
      deg.set(e.target, (deg.get(e.target) ?? 0) + 1)
    }
  }

  // Pass 2: Add top strong secondary bridges (up to degree 2 per node, weight >= 2) for true cross-hub context.
  const maxEdges = Math.max(nodes.length * 1.45, 45)
  for (const e of sorted) {
    if (out.length >= maxEdges) break
    if (e.weight < 2) break
    const k = `${e.source}|${e.target}`
    if (picked.has(k)) continue
    const da = deg.get(e.source) ?? 0
    const db = deg.get(e.target) ?? 0
    if (da < 2 || db < 2) {
      picked.add(k)
      out.push(e)
      deg.set(e.source, da + 1)
      deg.set(e.target, db + 1)
    }
  }
  return out
}

/** Deterministic wide-screen cluster-aware constellation layout settled in ~14ms. */
function computeLayout(nodes: KnowledgeGraphNode[], edges: KnowledgeGraphEdge[]): PositionedNode[] {
  if (nodes.length === 0) return []
  const maxCount = Math.max(1, ...nodes.map((n) => n.count))
  const cx = VB_W / 2
  const cy = VB_H / 2

  // Use backbone edges for physics so weak noisy co-occurrences don't collapse clusters into a central hairball.
  const layoutEdges = computeBackboneEdges(nodes, edges)
  const maxWeight = Math.max(1, ...layoutEdges.map((e) => e.weight))

  // Identify up to 8 macro-anchors (major areas/hubs) and spread them harmoniously across a wide 2:1 stage.
  const sortedByHub = [...nodes].sort((a, b) => {
    const sa = a.count * (a.kind === 'area' ? 1.6 : a.kind === 'project' ? 1.2 : 1)
    const sb = b.count * (b.kind === 'area' ? 1.6 : b.kind === 'project' ? 1.2 : 1)
    return sb - sa
  })
  const anchorCount = Math.min(8, Math.max(1, Math.ceil(nodes.length / 8)))
  const anchorPos = new Map<string, { x: number; y: number }>()
  sortedByHub.slice(0, anchorCount).forEach((a, i) => {
    if (anchorCount === 1) {
      anchorPos.set(a.key, { x: cx, y: cy })
      return
    }
    const angle = (i / anchorCount) * Math.PI * 2 + 0.35
    const rx = anchorCount <= 3 ? 340 : 470
    const ry = anchorCount <= 3 ? 130 : 195
    anchorPos.set(a.key, {
      x: cx + Math.cos(angle) * rx,
      y: cy + Math.sin(angle) * ry,
    })
  })

  // Map each node to its strongest connected anchor so related topics naturally seed together.
  const bestAnchor = new Map<string, { key: string; weight: number }>()
  for (const e of edges) {
    if (anchorPos.has(e.source) && !anchorPos.has(e.target)) {
      const prev = bestAnchor.get(e.target)
      if (!prev || e.weight > prev.weight) bestAnchor.set(e.target, { key: e.source, weight: e.weight })
    } else if (anchorPos.has(e.target) && !anchorPos.has(e.source)) {
      const prev = bestAnchor.get(e.source)
      if (!prev || e.weight > prev.weight) bestAnchor.set(e.source, { key: e.target, weight: e.weight })
    }
  }

  const positioned: PositionedNode[] = nodes.map((n, idx) => {
    const meta = KIND_META[n.kind] ?? KIND_META.topic
    const norm = Math.log1p(n.count) / Math.log1p(maxCount)
    // Sleek, jewel-like radii (5px..15px) so clusters breathe cleanly without giant overlapping balls.
    const r = 5 + Math.pow(norm, 0.85) * 8.5 + (n.kind === 'area' ? 1.5 : n.kind === 'project' ? 0.8 : 0)
    const anchor = anchorPos.get(n.key)
    if (anchor) {
      return { ...n, x: anchor.x, y: anchor.y, r }
    }
    const parentAnchor = bestAnchor.get(n.key)
    const seedAngle = idx * 2.399963229728653 + hashSeed(n.key) * 0.5
    if (parentAnchor) {
      const base = anchorPos.get(parentAnchor.key)!
      const dist = 105 + hashSeed(n.key + ':d') * 110
      return {
        ...n,
        x: base.x + Math.cos(seedAngle) * dist * 1.18,
        y: base.y + Math.sin(seedAngle) * dist * 0.86,
        r,
      }
    }
    // Unanchored satellites gently spread around the outer wide ellipse by kind sector.
    const sectorAngle = meta.sector + (hashSeed(n.key) - 0.5) * 1.15
    const spread = 0.72 + hashSeed(n.key + ':r') * 0.34
    return {
      ...n,
      x: cx + Math.cos(sectorAngle) * 540 * spread,
      y: cy + Math.sin(sectorAngle) * 245 * spread,
      r,
    }
  })

  const indexByKey = new Map<string, number>()
  positioned.forEach((n, i) => indexByKey.set(n.key, i))

  const vx = new Float64Array(positioned.length)
  const vy = new Float64Array(positioned.length)
  const iterations = positioned.length > 100 ? 150 : 190

  for (let step = 0; step < iterations; step++) {
    const cool = 1 - step / (iterations + 24)
    // 1. Generous repulsion + wide collision buffer so nodes and labels have ample breathing space
    for (let i = 0; i < positioned.length; i++) {
      const a = positioned[i]
      for (let j = i + 1; j < positioned.length; j++) {
        const b = positioned[j]
        let dx = b.x - a.x
        let dy = b.y - a.y
        const distSq = dx * dx + dy * dy + 0.01
        const dist = Math.sqrt(distSq)
        const minGap = a.r + b.r + 74
        let repulse = 12800 / distSq
        if (dist < minGap) {
          repulse += (minGap - dist) * 0.56
        }
        dx /= dist
        dy /= dist
        vx[i] -= dx * repulse
        vy[i] -= dy * repulse
        vx[j] += dx * repulse
        vy[j] += dy * repulse
      }
    }

    // 2. Backbone spring attraction (tighter satellite orbit for explicit hierarchy edges!)
    for (const e of layoutEdges) {
      const si = indexByKey.get(e.source)
      const ti = indexByKey.get(e.target)
      if (si === undefined || ti === undefined) continue
      const a = positioned[si]
      const b = positioned[ti]
      const dx = b.x - a.x
      const dy = b.y - a.y
      const dist = Math.sqrt(dx * dx + dy * dy) + 0.01
      const wNorm = Math.log1p(e.weight) / Math.log1p(maxWeight)
      const isHierarchy = e.kind === 'hierarchy'
      const ideal = isHierarchy ? 104 : 164 - wNorm * 46
      const strength = isHierarchy ? 0.036 : 0.015 + wNorm * 0.022
      const force = (dist - ideal) * strength
      const fx = (dx / dist) * force
      const fy = (dy / dist) * force
      vx[si] += fx
      vy[si] += fy
      vx[ti] -= fx
      vy[ti] -= fy
    }

    // 3. Landscape-aware center gravity (wide horizontal spread, tidy vertical balance)
    for (let i = 0; i < positioned.length; i++) {
      const n = positioned[i]
      const pull = n.kind === 'area' ? 0.008 : n.kind === 'project' ? 0.0065 : 0.005
      vx[i] += (cx - n.x) * pull * 0.44
      vy[i] += (cy - n.y) * pull * 1.25
      vx[i] *= 0.82
      vy[i] *= 0.82
      const maxStep = 30 * cool + 1.5
      const spd = Math.sqrt(vx[i] * vx[i] + vy[i] * vy[i])
      if (spd > maxStep) {
        vx[i] = (vx[i] / spd) * maxStep
        vy[i] = (vy[i] / spd) * maxStep
      }
      n.x += vx[i]
      n.y += vy[i]
    }
  }

  // 4. Wide-screen auto-fit into 1440x720 with gentle horizontal breathing so the whole canvas shines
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
  const padX = 112
  const padTop = 76
  const padBottom = 72
  const availW = VB_W - padX * 2
  const availH = VB_H - padTop - padBottom
  const rawFitX = availW / spanX
  const rawFitY = availH / spanY
  const fitY = Math.min(1.16, rawFitY)
  const fitX = Math.min(1.32, rawFitX, fitY * 1.48)
  const midX = (minX + maxX) / 2
  const midY = (minY + maxY) / 2
  const targetMidY = padTop + availH / 2
  for (const n of positioned) {
    n.x = cx + (n.x - midX) * fitX
    n.y = targetMidY + (n.y - midY) * fitY
  }

  return positioned
}

function estimateTextWidth(text: string, fontSize: number): number {
  let w = 0
  for (let i = 0; i < text.length; i++) {
    w += text.charCodeAt(i) > 255 ? fontSize * 1.04 : fontSize * 0.62
  }
  return w
}

function curvedEdgePath(ax: number, ay: number, bx: number, by: number, seed: number): string {
  const dx = bx - ax
  const dy = by - ay
  const dist = Math.hypot(dx, dy) || 1
  const dir = seed > 0.5 ? 1 : -1
  const bend = Math.min(34, dist * 0.11) * dir
  const mx = (ax + bx) / 2 - (dy / dist) * bend
  const my = (ay + by) / 2 + (dx / dist) * bend
  return `M ${ax.toFixed(1)} ${ay.toFixed(1)} Q ${mx.toFixed(1)} ${my.toFixed(1)} ${bx.toFixed(1)} ${by.toFixed(1)}`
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
  const [limit, setLimit] = useState<50 | 90 | 150>(50)
  const [data, setData] = useState<KnowledgeGraphData | null>(null)
  const [reloadTick, setReloadTick] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [kindFilter, setKindFilter] = useState<string>('all')
  const [showAllEdges, setShowAllEdges] = useState(false)
  const [hideOrphans, setHideOrphans] = useState(false)
  const [collapseChildren, setCollapseChildren] = useState(false)
  const [curatorOpen, setCuratorOpen] = useState(false)
  const [search, setSearch] = useState('')
  const [hoveredKey, setHoveredKey] = useState<string>('')
  const [fullscreen, setFullscreen] = useState(false)
  const [zoom, setZoom] = useState(1)
  const [pan, setPan] = useState({ x: 0, y: 0 })
  const [dragOverrides, setDragOverrides] = useState<Record<string, { x: number; y: number }>>({})

  // Selected node dossier & inline governance editor
  const [dossier, setDossier] = useState<NodeDossier | null>(null)
  const [dossierLoading, setDossierLoading] = useState(false)
  const [layerFilter, setLayerFilter] = useState<'all' | 'semantic' | 'episodic' | 'reference'>('all')
  const [editOpen, setEditOpen] = useState(false)
  const [govBusy, setGovBusy] = useState(false)
  const [govMsg, setGovMsg] = useState('')
  const [parentTargetId, setParentTargetId] = useState('')
  const [mergeTargetId, setMergeTargetId] = useState('')

  const stageRef = useRef<HTMLDivElement | null>(null)
  const svgRef = useRef<SVGSVGElement | null>(null)
  const panState = useRef<{ mode: 'none' | 'pan' | 'node'; key?: string; startX: number; startY: number; origX: number; origY: number; scale: number; moved: boolean }>({
    mode: 'none',
    startX: 0,
    startY: 0,
    origX: 0,
    origY: 0,
    scale: 1,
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
  }, [limit, reloadTick])

  const [dossierError, setDossierError] = useState<{ key: string; msg: string } | null>(null)
  const zoomRef = useRef(zoom)
  useEffect(() => {
    zoomRef.current = zoom
  }, [zoom])

  useEffect(() => {
    if (!selectedKey) return
    let alive = true
    api<NodeDossier>(`/v1/workspace/knowledge/node?key=${encodeURIComponent(selectedKey)}&limit=30`)
      .then((res) => {
        if (!alive) return
        setDossier(res)
        setDossierError(null)
        setDossierLoading(false)
      })
      .catch((e: Error) => {
        if (!alive) return
        setDossierError({ key: selectedKey, msg: e.message || '节点档案加载失败' })
        setDossierLoading(false)
      })
    return () => {
      alive = false
    }
  }, [selectedKey, reloadTick])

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

  const baseKeySet = useMemo(() => new Set(baseLayout.map((n) => n.key)), [baseLayout])

  const baseVisibleNodes = useMemo(() => {
    return baseLayout.filter((n) => {
      if (kindFilter !== 'all' && n.kind !== kindFilter) return false
      if (hideOrphans && n.degree === 0 && !n.parentKey && !(n.childrenCount && n.childrenCount > 0)) return false
      if (collapseChildren && n.parentKey && baseKeySet.has(n.parentKey) && n.key !== selectedKey) return false
      return true
    })
  }, [baseLayout, kindFilter, hideOrphans, collapseChildren, baseKeySet, selectedKey])

  const visibleKeySet = useMemo(() => new Set(baseVisibleNodes.map((n) => n.key)), [baseVisibleNodes])

  const visibleNodes = useMemo(() => {
    return positioned.filter((n) => visibleKeySet.has(n.key))
  }, [positioned, visibleKeySet])

  const allVisibleEdges = useMemo(() => {
    if (!data) return []
    return data.edges.filter((e) => visibleKeySet.has(e.source) && visibleKeySet.has(e.target))
  }, [data, visibleKeySet])

  // Decoupled from dragOverrides so dragging a node never recomputes Union-Find + full edge sort at 60fps.
  const backboneEdges = useMemo(() => {
    return computeBackboneEdges(baseVisibleNodes, allVisibleEdges)
  }, [baseVisibleNodes, allVisibleEdges])

  // Active focus key for 1-hop illumination: hover takes priority, then selected node.
  const focusKey = hoveredKey || selectedKey

  // Default shows the airy sparse backbone; hovering/selecting reveals 100% of the focused node's real edges.
  const visibleEdges = useMemo(() => {
    if (showAllEdges) return allVisibleEdges
    if (!focusKey) return backboneEdges
    const out: KnowledgeGraphEdge[] = []
    const seen = new Set<string>()
    for (const e of backboneEdges) {
      const k = `${e.source}|${e.target}`
      seen.add(k)
      out.push(e)
    }
    for (const e of allVisibleEdges) {
      if (e.source === focusKey || e.target === focusKey) {
        const k = `${e.source}|${e.target}`
        if (!seen.has(k)) {
          seen.add(k)
          out.push(e)
        }
      }
    }
    return out
  }, [showAllEdges, allVisibleEdges, backboneEdges, focusKey])

  const focusNeighbors = useMemo(() => {
    const s = new Set<string>()
    if (!focusKey) return s
    s.add(focusKey)
    for (const e of allVisibleEdges) {
      if (e.source === focusKey) s.add(e.target)
      if (e.target === focusKey) s.add(e.source)
    }
    return s
  }, [focusKey, allVisibleEdges])

  // Collision-free 2D label placement so text NEVER overlaps another label or node dot.
  const visibleLabelMap = useMemo(() => {
    const placed: { x1: number; y1: number; x2: number; y2: number }[] = []
    const shown = new Map<string, { text: string; fontSize: number }>()
    const padX = 11 / Math.max(0.7, zoom)
    const padY = 5 / Math.max(0.7, zoom)

    const ranked = [...visibleNodes].sort((a, b) => {
      const pA =
        (a.key === selectedKey ? 1e9 : 0) +
        (a.key === hoveredKey ? 5e8 : 0) +
        (focusKey && focusNeighbors.has(a.key) ? 1e7 : 0) +
        a.count * (a.kind === 'area' ? 1.5 : a.kind === 'project' ? 1.2 : 1)
      const pB =
        (b.key === selectedKey ? 1e9 : 0) +
        (b.key === hoveredKey ? 5e8 : 0) +
        (focusKey && focusNeighbors.has(b.key) ? 1e7 : 0) +
        b.count * (b.kind === 'area' ? 1.5 : b.kind === 'project' ? 1.2 : 1)
      return pB - pA
    })

    for (const n of ranked) {
      const isPinned = n.key === selectedKey || n.key === hoveredKey
      const isFocusNeighbor = focusKey !== '' && focusNeighbors.has(n.key)
      // At 100% zoom, keep dense graphs airy while letting spacious 50-node graphs label every non-colliding node.
      const maxIdleLabels =
        zoom >= 1.5 ? 130 : zoom >= 1.15 ? 64 : visibleNodes.length <= 60 ? 52 : 38
      if (!isPinned && !isFocusNeighbor && shown.size >= maxIdleLabels) continue

      const baseSize = 10.5 + (n.r - 5) * 0.24
      const fontSize = Math.max(9.5, Math.min(13.5, baseSize / Math.pow(zoom, 0.45)))
      const text = n.name.length > 12 && !isPinned ? n.name.slice(0, 11) + '…' : n.name
      const w = estimateTextWidth(text, fontSize)
      const h = fontSize * 1.22
      const box = {
        x1: n.x - w / 2 - padX,
        y1: n.y + n.r + 3,
        x2: n.x + w / 2 + padX,
        y2: n.y + n.r + 3 + h + padY,
      }

      if (!isPinned) {
        let collides = false
        for (const p of placed) {
          if (box.x1 < p.x2 && box.x2 > p.x1 && box.y1 < p.y2 && box.y2 > p.y1) {
            collides = true
            break
          }
        }
        if (!collides) {
          // Ensure label doesn't paint directly over another node's dot.
          for (const other of visibleNodes) {
            if (other.key === n.key) continue
            const ox1 = other.x - other.r - 3
            const ox2 = other.x + other.r + 3
            const oy1 = other.y - other.r - 3
            const oy2 = other.y + other.r + 3
            if (box.x1 < ox2 && box.x2 > ox1 && box.y1 < oy2 && box.y2 > oy1) {
              collides = true
              break
            }
          }
        }
        if (collides) continue
      }

      placed.push(box)
      shown.set(n.key, { text, fontSize })
    }
    return shown
  }, [visibleNodes, selectedKey, hoveredKey, focusKey, focusNeighbors, zoom])

  const hoveredNode = hoveredKey ? nodeByKey.get(hoveredKey) ?? null : null

  const searchHits = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q || !data) return []
    return positioned.filter((n) => n.name.toLowerCase().includes(q)).slice(0, 8)
  }, [search, data, positioned])

  const getSvgScale = () => {
    const rect = svgRef.current?.getBoundingClientRect()
    if (!rect || rect.width === 0 || rect.height === 0) return 1
    return Math.max(VB_W / rect.width, VB_H / rect.height)
  }

  const flyToNode = (key: string) => {
    const target = nodeByKey.get(key)
    if (target) {
      const stageW = stageRef.current?.clientWidth ?? 1200
      const nextZoom = Math.max(zoom, 1.45)
      // Shift slightly left in SVG user space when right drawer opens on desktop.
      const xOffset = stageW > 760 ? -185 : 0
      setZoom(nextZoom)
      setPan({
        x: VB_W / 2 + xOffset - target.x * nextZoom,
        y: VB_H / 2 - target.y * nextZoom,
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

  // Native non-passive wheel listener so zooming never scrolls the surrounding page.
  useEffect(() => {
    const svg = svgRef.current
    if (!svg) return
    const handleWheel = (e: WheelEvent) => {
      e.preventDefault()
      const rect = svg.getBoundingClientRect()
      const svgScale = Math.max(VB_W / Math.max(1, rect.width), VB_H / Math.max(1, rect.height))
      const offsetX = (rect.width - VB_W / svgScale) / 2
      const offsetY = (rect.height - VB_H / svgScale) / 2
      const mx = (e.clientX - rect.left - offsetX) * svgScale
      const my = (e.clientY - rect.top - offsetY) * svgScale
      const curZoom = zoomRef.current
      const factor = e.deltaY < 0 ? 1.13 : 0.88
      const nextZoom = Math.min(3.4, Math.max(0.45, curZoom * factor))
      const scaleRatio = nextZoom / curZoom
      zoomRef.current = nextZoom
      setZoom(nextZoom)
      setPan((prev) => ({
        x: mx - (mx - prev.x) * scaleRatio,
        y: my - (my - prev.y) * scaleRatio,
      }))
    }
    svg.addEventListener('wheel', handleWheel, { passive: false })
    return () => svg.removeEventListener('wheel', handleWheel)
  }, [loading, error, visibleNodes.length])

  const onCanvasPointerDown = (e: React.PointerEvent<SVGSVGElement>) => {
    if ((e.target as Element).closest('.gkg-node')) return
    e.currentTarget.setPointerCapture(e.pointerId)
    panState.current = {
      mode: 'pan',
      startX: e.clientX,
      startY: e.clientY,
      origX: pan.x,
      origY: pan.y,
      scale: getSvgScale(),
      moved: false,
    }
  }

  const onNodePointerDown = (e: React.PointerEvent<SVGGElement>, n: PositionedNode) => {
    e.stopPropagation()
    e.currentTarget.ownerSVGElement?.setPointerCapture(e.pointerId)
    panState.current = {
      mode: 'node',
      key: n.key,
      startX: e.clientX,
      startY: e.clientY,
      origX: n.x,
      origY: n.y,
      scale: getSvgScale(),
      moved: false,
    }
  }

  const onPointerMove = (e: React.PointerEvent<SVGSVGElement>) => {
    const st = panState.current
    if (st.mode === 'none') return
    const dx = (e.clientX - st.startX) * st.scale
    const dy = (e.clientY - st.startY) * st.scale
    if (Math.abs(e.clientX - st.startX) > 3 || Math.abs(e.clientY - st.startY) > 3) st.moved = true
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
    panState.current = { mode: 'none', startX: 0, startY: 0, origX: 0, origY: 0, scale: 1, moved: false }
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

  const refreshGraph = () => setReloadTick((v) => v + 1)

  const runEntityAction = async (fn: () => Promise<void>, successText: string, clearSelection = false) => {
    setGovBusy(true)
    setGovMsg('')
    try {
      await fn()
      setGovMsg(successText)
      if (clearSelection) {
        onSelectKey('')
        setDossier(null)
        setEditOpen(false)
      }
      refreshGraph()
    } catch (e) {
      setGovMsg(`操作未完成：${(e as Error).message}`)
    } finally {
      setGovBusy(false)
    }
  }

  const otherGraphEntities = useMemo(() => {
    if (!data || !activeDossier?.node.entityId) return []
    return data.nodes
      .filter((n) => n.entityId && n.entityId !== activeDossier.node.entityId)
      .sort((a, b) => b.count - a.count)
  }, [data, activeDossier])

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
            {([50, 90, 150] as const).map((n) => (
              <button
                key={n}
                type="button"
                className={limit === n ? 'active' : ''}
                onClick={() => {
                  setLoading(true)
                  setLimit(n)
                }}
              >
                {n === 50 ? '精简' : n === 90 ? '标准' : '全景'} {n}
              </button>
            ))}
          </div>
          <button
            type="button"
            className={`gkg-pill${showAllEdges ? ' active' : ''}`}
            title="默认仅展示主干脉络连线；点击可切换展示全部共现边"
            onClick={() => setShowAllEdges((v) => !v)}
          >
            {showAllEdges ? '全部连线' : '主干脉络'}
          </button>
          {(data?.hierarchyEdgeCount ?? 0) > 0 && (
            <button
              type="button"
              className={`gkg-pill${collapseChildren ? ' active' : ''}`}
              title="折叠已归属上级的子节点，仅看顶层主干结构"
              onClick={() => setCollapseChildren((v) => !v)}
            >
              <GitBranch size={12} /> {collapseChildren ? '展开子项' : '层级聚合'}
            </button>
          )}
          {(data?.orphanCount ?? 0) > 0 && (
            <button
              type="button"
              className={`gkg-pill${hideOrphans ? ' active' : ''}`}
              title="隐藏当前无连线的孤立长尾节点"
              onClick={() => setHideOrphans((v) => !v)}
            >
              <EyeOff size={12} /> {hideOrphans ? '显示孤立' : `隐藏孤立 (${data?.orphanCount})`}
            </button>
          )}
          <button
            type="button"
            className="gkg-pill gkg-curator-btn"
            onClick={() => setCuratorOpen(true)}
          >
            <Sparkles size={13} /> 智能整理
            {(data?.pendingProposalCount ?? 0) > 0 && (
              <span className="gkg-badge">{data?.pendingProposalCount}</span>
            )}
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
              <strong>{visibleEdges.length}</strong> 条{showAllEdges ? '全部' : '主干'}连线
            </span>
            {(data.hierarchyEdgeCount ?? 0) > 0 && (
              <span>
                层级 <strong>{data.hierarchyEdgeCount}</strong>
              </span>
            )}
            <span>
              语义 <strong>{data.stats.semanticCount}</strong> · 情节 <strong>{data.stats.episodicCount}</strong>
            </span>
          </div>
        )}

        {hoveredNode && !selectedKey && (
          <div className="gkg-hover-pill" aria-live="polite">
            <span className="gkg-dot" style={{ background: (KIND_META[hoveredNode.kind] ?? KIND_META.topic).color }} />
            <strong>{hoveredNode.name}</strong>
            <span className="muted">
              {(KIND_META[hoveredNode.kind] ?? KIND_META.topic).label}
              {hoveredNode.parentName ? ` · 属于 ${hoveredNode.parentName}` : ''}
              {` · ${hoveredNode.count} 条记忆 · ${hoveredNode.degree} 条关联`}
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
            ref={svgRef}
            className="gkg-svg"
            viewBox={`0 0 ${VB_W} ${VB_H}`}
            preserveAspectRatio="xMidYMid meet"
            role="img"
            aria-label="全景交互知识图谱"
            onPointerDown={onCanvasPointerDown}
            onPointerMove={onPointerMove}
            onPointerUp={onPointerUp}
            onPointerCancel={onPointerUp}
          >
            <g transform={`translate(${pan.x}, ${pan.y}) scale(${zoom})`}>
              {/* Curved Multi-Signal Constellation Arcs (Hierarchy / Claim / Conversation) */}
              {visibleEdges.map((edge) => {
                const a = nodeByKey.get(edge.source)
                const b = nodeByKey.get(edge.target)
                if (!a || !b) return null
                const isLit = focusKey !== '' && (edge.source === focusKey || edge.target === focusKey)
                const isDim = focusKey !== '' && !isLit
                const isHierarchy = edge.kind === 'hierarchy'
                const isConversation = edge.kind === 'conversation'
                const wRatio = Math.log1p(edge.weight) / Math.log1p(Math.max(1, data?.maxWeight ?? 1))
                const strokeWidth = (isHierarchy ? 1.55 : 0.75 + wRatio * 1.8) / Math.sqrt(Math.max(0.65, zoom))
                const opacity = isLit
                  ? 0.86
                  : isHierarchy
                    ? 0.44
                    : showAllEdges
                      ? 0.1 + wRatio * 0.22
                      : isConversation
                        ? 0.16 + wRatio * 0.18
                        : 0.18 + wRatio * 0.24
                const d = curvedEdgePath(a.x, a.y, b.x, b.y, hashSeed(`${edge.source}|${edge.target}`))
                return (
                  <path
                    key={`${edge.source}-${edge.target}`}
                    d={d}
                    fill="none"
                    className={`gkg-edge${isHierarchy ? ' hierarchy' : isConversation ? ' conversation' : ''}${isLit ? ' lit' : isDim ? ' dim' : ''}`}
                    strokeWidth={strokeWidth}
                    strokeDasharray={isConversation ? '3 4' : undefined}
                    opacity={opacity}
                  />
                )
              })}

              {/* Refined Jewel Entity Nodes */}
              {visibleNodes.map((n) => {
                const meta = KIND_META[n.kind] ?? KIND_META.topic
                const isSelected = n.key === selectedKey
                const isHovered = n.key === hoveredKey
                const isNeighbor = focusKey !== '' && focusNeighbors.has(n.key)
                const isDim = focusKey !== '' && !isNeighbor
                const labelSpec = visibleLabelMap.get(n.key)
                return (
                  <g
                    key={n.key}
                    className={`gkg-node${isSelected ? ' selected' : ''}${isDim ? ' dim' : ''}`}
                    transform={`translate(${n.x}, ${n.y})`}
                    onPointerDown={(e) => onNodePointerDown(e, n)}
                    onMouseEnter={() => setHoveredKey(n.key)}
                    onMouseLeave={() => setHoveredKey('')}
                  >
                    <title>{`${n.name}（${meta.label}${n.parentName ? ' · 属于 ' + n.parentName : ''} · ${n.count} 条记忆 · ${n.degree} 条关联）`}</title>
                    {(isSelected || isHovered || n.r >= 10.5) && (
                      <circle
                        r={n.r + (isSelected ? 6.5 : isHovered ? 5.5 : 4.2)}
                        fill={meta.color}
                        opacity={isSelected ? 0.22 : isHovered ? 0.18 : 0.11}
                      />
                    )}
                    <circle
                      className="gkg-node-circle"
                      r={n.r}
                      fill={meta.color}
                      stroke={isSelected ? '#ffffff' : 'var(--elevated)'}
                      strokeWidth={isSelected ? 2.4 : 1.5}
                    />
                    {n.projectId && (
                      <circle cx={n.r * 0.78} cy={-n.r * 0.78} r={2.7} fill="#22c55e" stroke="var(--elevated)" strokeWidth={1.1} />
                    )}
                    {collapseChildren && (n.childrenCount ?? 0) > 0 && (
                      <g transform={`translate(${n.r + 3}, ${-n.r + 2})`}>
                        <circle r={7} fill="var(--label)" stroke="var(--elevated)" strokeWidth={1.2} />
                        <text textAnchor="middle" dominantBaseline="central" fontSize={8.5} fontWeight={700} fill="var(--bg)">
                          +{n.childrenCount}
                        </text>
                      </g>
                    )}
                    {labelSpec && (
                      <text
                        className={`gkg-node-label${isSelected || isHovered ? ' emphasized' : ''}`}
                        y={n.r + labelSpec.fontSize + 3}
                        textAnchor="middle"
                        fontSize={labelSpec.fontSize}
                      >
                        {labelSpec.text}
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
                  ) : dossierError && dossierError.key === selectedKey ? (
                    <span>加载失败</span>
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
              {dossierError && dossierError.key === selectedKey && !activeDossier ? (
                <div className="stack-sm" style={{ padding: 16 }}>
                  <p className="form-error" role="alert">{dossierError.msg}</p>
                  <Button size="sm" onClick={() => setReloadTick((n) => n + 1)}>重试加载</Button>
                </div>
              ) : (dossierLoading || !activeDossier) ? (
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
                    {activeDossier.node.entityId && (
                      <Button size="sm" onClick={() => { setEditOpen((v) => !v); setGovMsg('') }}>
                        <SlidersHorizontal size={13} /> {editOpen ? '收起整理' : '整理此节点'}
                      </Button>
                    )}
                  </div>

                  {/* Explicit Hierarchy Breadcrumb (Parent & Children) */}
                  {(activeDossier.parent || (activeDossier.children && activeDossier.children.length > 0)) && (
                    <div className="gkg-hier-box">
                      {activeDossier.parent && (
                        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                          <span className="small muted">所属上级：</span>
                          <button type="button" className="gkg-neighbor-btn" onClick={() => flyToNode(activeDossier.parent!.key)}>
                            <span className="gkg-dot" style={{ background: (KIND_META[activeDossier.parent.kind] ?? KIND_META.topic).color }} />
                            {activeDossier.parent.name}
                          </button>
                          {activeDossier.node.entityId && (
                            <button
                              type="button"
                              className="gkg-mini-clear"
                              title="解除上级归属"
                              disabled={govBusy}
                              onClick={() =>
                                void runEntityAction(async () => {
                                  await api(`/v1/workspace/knowledge/entities/${activeDossier.node.entityId}/reparent`, {
                                    parentEntityId: '',
                                  })
                                }, '已解除上级归属')
                              }
                            >
                              解除
                            </button>
                          )}
                        </div>
                      )}
                      {activeDossier.children && activeDossier.children.length > 0 && (
                        <div>
                          <div className="small muted" style={{ marginBottom: 5 }}>
                            下属子节点（{activeDossier.children.length}）：
                          </div>
                          <div className="gkg-neighbors">
                            {activeDossier.children.map((ch) => (
                              <button key={ch.key} type="button" className="gkg-neighbor-btn" onClick={() => flyToNode(ch.key)}>
                                <span className="gkg-dot" style={{ background: (KIND_META[ch.kind] ?? KIND_META.topic).color }} />
                                {ch.name}
                              </button>
                            ))}
                          </div>
                        </div>
                      )}
                    </div>
                  )}

                  {/* Inline Direct Entity Governance Editor */}
                  {editOpen && activeDossier.node.entityId && (
                    <div className="gkg-gov-box">
                      {govMsg && <div className="gkg-gov-msg">{govMsg}</div>}
                      <div className="gkg-gov-row">
                        <label className="small muted" htmlFor="gkg-reparent-sel">归属到上级节点</label>
                        <div style={{ display: 'flex', gap: 6 }}>
                          <select
                            id="gkg-reparent-sel"
                            className="gkg-select"
                            value={parentTargetId}
                            onChange={(e) => setParentTargetId(e.target.value)}
                          >
                            <option value="">选择上级（课程 / 工作室 / 领域）…</option>
                            {otherGraphEntities.map((n) => (
                              <option key={n.entityId} value={n.entityId}>
                                [{(KIND_META[n.kind] ?? KIND_META.topic).label}] {n.name} ({n.count})
                              </option>
                            ))}
                          </select>
                          <Button
                            size="sm"
                            variant="primary"
                            disabled={!parentTargetId || govBusy}
                            onClick={() =>
                              void runEntityAction(async () => {
                                await api(`/v1/workspace/knowledge/entities/${activeDossier.node.entityId}/reparent`, {
                                  parentEntityId: parentTargetId,
                                  relationType: 'belongs_to',
                                })
                                setParentTargetId('')
                              }, '已建立父子层级归属')
                            }
                          >
                            挂载
                          </Button>
                        </div>
                      </div>

                      <div className="gkg-gov-row">
                        <label className="small muted" htmlFor="gkg-merge-sel">合并到另一个实体（可跨类型，支持撤销）</label>
                        <div style={{ display: 'flex', gap: 6 }}>
                          <select
                            id="gkg-merge-sel"
                            className="gkg-select"
                            value={mergeTargetId}
                            onChange={(e) => setMergeTargetId(e.target.value)}
                          >
                            <option value="">选择保留的目标实体…</option>
                            {otherGraphEntities.map((n) => (
                              <option key={n.entityId} value={n.entityId}>
                                [{(KIND_META[n.kind] ?? KIND_META.topic).label}] {n.name} ({n.count})
                              </option>
                            ))}
                          </select>
                          <Button
                            size="sm"
                            disabled={!mergeTargetId || govBusy}
                            onClick={() =>
                              void runEntityAction(
                                async () => {
                                  await api(`/v1/workspace/knowledge/entities/${activeDossier.node.entityId}/merge`, {
                                    targetEntityId: mergeTargetId,
                                  })
                                  setMergeTargetId('')
                                },
                                '已合并实体（可在智能整理台随时撤销）',
                                true,
                              )
                            }
                          >
                            合并
                          </Button>
                        </div>
                      </div>

                      <div className="gkg-gov-row">
                        <span className="small muted">更改实体类型</span>
                        <div style={{ display: 'flex', gap: 4, flexWrap: 'wrap' }}>
                          {(['area', 'project', 'person', 'place', 'topic'] as const).map((k) => (
                            <button
                              key={k}
                              type="button"
                              disabled={govBusy || activeDossier.node.kind === k}
                              className={`gkg-pill${activeDossier.node.kind === k ? ' active' : ''}`}
                              style={{ padding: '3px 8px', fontSize: 11.5 }}
                              onClick={() =>
                                void runEntityAction(async () => {
                                  await api(`/v1/workspace/knowledge/entities/${activeDossier.node.entityId}/retype`, {
                                    entityType: k,
                                  })
                                }, `已将类型修改为「${KIND_META[k].label}」`)
                              }
                            >
                              {KIND_META[k].label}
                            </button>
                          ))}
                        </div>
                      </div>

                      <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', paddingTop: 2 }}>
                        <Button
                          size="sm"
                          disabled={govBusy}
                          onClick={() =>
                            void runEntityAction(
                              async () => {
                                await api(`/v1/workspace/knowledge/entities/${activeDossier.node.entityId}/split-by-source`, undefined, 'POST')
                              },
                              '已按原始对话来源拆分归位至对应课程/项目',
                              true,
                            )
                          }
                        >
                          <Scissors size={12} /> 按对话拆回对应课程
                        </Button>
                        <Button
                          size="sm"
                          disabled={govBusy}
                          onClick={() =>
                            void runEntityAction(
                              async () => {
                                await api(`/v1/workspace/knowledge/entities/${activeDossier.node.entityId}/visibility`, {
                                  hidden: true,
                                })
                              },
                              '已从图谱折叠隐藏（原记忆 100% 保留）',
                              true,
                            )
                          }
                        >
                          <EyeOff size={12} /> 从图谱隐藏
                        </Button>
                      </div>
                    </div>
                  )}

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

      <OntologyCuratorModal
        open={curatorOpen}
        onClose={() => setCuratorOpen(false)}
        onMutated={refreshGraph}
      />
    </div>
  )
}
