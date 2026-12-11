import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import {
  ArrowLeft,
  ArrowRight,
  ArrowUpRight,
  Brain,
  CalendarClock,
  Compass,
  Download,
  EyeOff,
  FolderGit2,
  GitBranch,
  Link2,
  ListFilter,
  Maximize2,
  Minimize2,
  Minus,
  Plus,
  Radar,
  RotateCcw,
  Route,
  Scissors,
  Search,
  SlidersHorizontal,
  Sparkles,
  UserCheck,
  UserX,
  X,
} from 'lucide-react'
import { api } from '../store/api'
import { Button, Spinner, Tag } from './ui'
import type { KnowledgeTreeEntry } from './KnowledgeRepoView'
import { OntologyCuratorModal } from './OntologyCuratorModal'
import { GraphInsightsDrawer } from './GraphInsightsDrawer'
import { GraphEdgeSheet } from './GraphEdgeSheet'
import '../styles/graph.css'

export interface KnowledgeGraphNode {
  key: string
  kind: 'project' | 'area' | 'organization' | 'person' | 'place' | 'topic'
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
  communityId?: number
  communityName?: string
  betweenness?: number
  hasAlert?: boolean
  woven?: boolean
}

export interface KnowledgeGraphEdge {
  source: string
  target: string
  weight: number
  score?: number
  pmi?: number
  channelCount?: number
  kind?: 'hierarchy' | 'relation' | 'selector' | 'hypothesis' | 'claim' | 'conversation'
  relationType?: string
  epistemicTier?: 'fact' | 'selector' | 'hypothesis' | string
  label?: string
  confidence?: number
  validFrom?: string
  validTo?: string
  evidenceCount?: number
  evidenceClaimIds?: string[]
  evidenceSourceIds?: string[]
  metrics?: Record<string, unknown>
}

export interface KnowledgeCommunity {
  id: number
  name: string
  colorIndex: number
  nodeCount: number
}

export interface KnowledgeGraphData {
  stats: {
    totalMemories: number
    semanticCount: number
    episodicCount: number
    referenceCount: number
    entityCount: number
    projectCount: number
    organizationCount?: number
    peopleCount: number
    placeCount: number
    areaCount: number
    topicCount: number
    sourceCount: number
  }
  nodes: KnowledgeGraphNode[]
  edges: KnowledgeGraphEdge[]
  communities?: KnowledgeCommunity[]
  months?: string[]
  totalNodes: number
  totalEdges: number
  maxWeight: number
  truncated: boolean
  hiddenCount?: number
  orphanCount?: number
  hierarchyEdgeCount?: number
  typedEdgeCount?: number
  selectorEdgeCount?: number
  hypothesisEdgeCount?: number
  pendingProposalCount?: number
  activeInsightCount?: number
  wovenEntityCount?: number
  selfNodeHidden?: boolean
  selfNodeName?: string
}

interface KnowledgeSubgraphData {
  centerKey: string
  centerName: string
  hops: number
  nodes: KnowledgeGraphNode[]
  edges: KnowledgeGraphEdge[]
  communities?: KnowledgeCommunity[]
}

interface KnowledgePathData {
  fromKey: string
  toKey: string
  found: boolean
  hops: number
  nodes: KnowledgeGraphNode[]
  edges: KnowledgeGraphEdge[]
  semanticSimilarity?: number
  semanticBridge?: boolean
}

interface TypedRelationItem {
  key: string
  kind: string
  name: string
  sharedCount: number
  relationType?: string
  epistemicTier?: string
  label?: string
  direction?: 'out' | 'in' | 'co' | string
  validFrom?: string
  validTo?: string
  evidenceCount?: number
}

interface SelectorBadge {
  kind: string
  value: string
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
  typedRelations?: TypedRelationItem[]
  selectors?: SelectorBadge[]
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
  project: { label: '工作室', color: '#0071e3', sector: 1.05 },
  organization: { label: '机构', color: '#d97706', sector: 2.1 },
  person: { label: '人物', color: '#7c3aed', sector: 3.15 },
  place: { label: '地点', color: '#ea580c', sector: 4.2 },
  topic: { label: '话题', color: '#0891b2', sector: 5.25 },
}

const LAYER_LABELS: Record<string, string> = {
  semantic: '语义状态',
  episodic: '情节经历',
  reference: '参考资料',
}

const SELECTOR_LABELS: Record<string, string> = {
  email_address: '邮箱',
  email_domain: '域名',
  gmail_thread: '邮件线程',
  calendar_uid: '日程',
  course_code: '课程号',
  url_host: '站点',
  work_item_id: '事项',
}

const COMMUNITY_PALETTE = ['#2563eb', '#7c3aed', '#0d9488', '#d97706', '#e11d48', '#0284c7', '#16a34a', '#9333ea']

function hashSeed(str: string): number {
  let h = 2166136261
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i)
    h = Math.imul(h, 16777619)
  }
  return (h >>> 0) / 4294967295
}

function edgePairKey(a: string, b: string): string {
  return a < b ? `${a}|${b}` : `${b}|${a}`
}

function edgeUniqueKey(e: KnowledgeGraphEdge): string {
  return `${e.source}|${e.target}|${e.kind ?? ''}|${e.relationType ?? ''}`
}

function isExplicitEdge(e: KnowledgeGraphEdge): boolean {
  return e.kind === 'hierarchy' || e.kind === 'relation' || e.kind === 'selector' || e.kind === 'hypothesis'
}

/** Preserve ALL explicit typed/selector/hierarchy/hypothesis edges + MSF + per-node connectivity floor. */
function computeBackboneEdges(nodes: KnowledgeGraphNode[], edges: KnowledgeGraphEdge[]): KnowledgeGraphEdge[] {
  if (edges.length <= Math.max(32, nodes.length * 1.4)) return edges
  const rankScore = (e: KnowledgeGraphEdge) => (e.score && e.score > 0 ? e.score : e.weight)
  const sorted = [...edges].sort((a, b) => rankScore(b) - rankScore(a))
  const parent = new Map<string, string>()
  const find = (x: string): string => {
    let cur = x
    while (parent.get(cur) && parent.get(cur) !== cur) cur = parent.get(cur)!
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

  const take = (e: KnowledgeGraphEdge) => {
    const k = edgeUniqueKey(e)
    if (picked.has(k)) return false
    picked.add(k)
    out.push(e)
    const ra = find(e.source)
    const rb = find(e.target)
    if (ra !== rb) parent.set(ra, rb)
    deg.set(e.source, (deg.get(e.source) ?? 0) + 1)
    deg.set(e.target, (deg.get(e.target) ?? 0) + 1)
    return true
  }

  // Pass 0: Always preserve explicit typed, hierarchy, selector, and detective hypothesis edges!
  for (const e of sorted) {
    if (isExplicitEdge(e)) take(e)
  }

  // Pass 1: Maximum Spanning Forest keeps every connected component intact.
  for (const e of sorted) {
    if (picked.has(edgeUniqueKey(e))) continue
    if (find(e.source) !== find(e.target)) take(e)
  }

  // Pass 2: Per-node connectivity floor (every node with edges keeps at least 2 strong links — zero false orphans!).
  for (const e of sorted) {
    if (picked.has(edgeUniqueKey(e))) continue
    const da = deg.get(e.source) ?? 0
    const db = deg.get(e.target) ?? 0
    if (da < 2 || db < 2) take(e)
  }

  // Pass 3: Strong secondary cross-cluster bridges.
  const maxEdges = Math.max(nodes.length * 1.9, 60)
  for (const e of sorted) {
    if (out.length >= maxEdges) break
    if (e.weight < 2 && (e.score ?? 0) < 1.5) break
    if (picked.has(edgeUniqueKey(e))) continue
    const da = deg.get(e.source) ?? 0
    const db = deg.get(e.target) ?? 0
    if (da < 3 || db < 3) take(e)
  }
  return out
}

/** Deterministic community-island + force-directed layout settled in ~14ms. */
function computeLayout(
  nodes: KnowledgeGraphNode[],
  edges: KnowledgeGraphEdge[],
  centerKey?: string,
): PositionedNode[] {
  if (nodes.length === 0) return []
  const maxCount = Math.max(1, ...nodes.map((n) => n.count))
  const cx = VB_W / 2
  const cy = VB_H / 2

  const layoutEdges = computeBackboneEdges(nodes, edges)
  const maxWeight = Math.max(1, ...layoutEdges.map((e) => e.weight))

  // Build community island anchors when Louvain communities are available.
  const commCounts = new Map<number, number>()
  for (const n of nodes) {
    if (n.communityId && n.communityId > 0) {
      commCounts.set(n.communityId, (commCounts.get(n.communityId) ?? 0) + 1)
    }
  }
  const commIds = [...commCounts.entries()]
    .sort((a, b) => b[1] - a[1] || a[0] - b[0])
    .slice(0, 10)
    .map(([id]) => id)
  const commCenter = new Map<number, { x: number; y: number }>()
  commIds.forEach((cid, i) => {
    if (commIds.length === 1) {
      commCenter.set(cid, { x: cx, y: cy })
      return
    }
    const angle = (i / commIds.length) * Math.PI * 2 + 0.3
    const rx = commIds.length <= 3 ? 330 : 480
    const ry = commIds.length <= 3 ? 130 : 205
    commCenter.set(cid, {
      x: cx + Math.cos(angle) * rx,
      y: cy + Math.sin(angle) * ry,
    })
  })

  // Fallback hub anchors when communities aren't populated (e.g. legacy fixtures).
  const sortedByHub = [...nodes].sort((a, b) => {
    const sa = a.count * (a.kind === 'area' ? 1.6 : a.kind === 'project' || a.kind === 'organization' ? 1.25 : 1)
    const sb = b.count * (b.kind === 'area' ? 1.6 : b.kind === 'project' || b.kind === 'organization' ? 1.25 : 1)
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
    anchorPos.set(a.key, {
      x: cx + Math.cos(angle) * (anchorCount <= 3 ? 340 : 470),
      y: cy + Math.sin(angle) * (anchorCount <= 3 ? 130 : 195),
    })
  })

  const positioned: PositionedNode[] = nodes.map((n, idx) => {
    const meta = KIND_META[n.kind] ?? KIND_META.topic
    const norm = Math.log1p(n.count) / Math.log1p(maxCount)
    const bridgeBoost = n.betweenness && n.betweenness > 0.15 ? 1.4 : 0
    const r =
      5.2 +
      Math.pow(norm, 0.85) * 8.4 +
      (n.kind === 'area' ? 1.5 : n.kind === 'project' || n.kind === 'organization' ? 0.9 : 0) +
      bridgeBoost
    if (centerKey && n.key === centerKey) {
      return { ...n, x: cx, y: cy, r: Math.max(r, 11.5) }
    }
    const seedAngle = idx * 2.399963229728653 + hashSeed(n.key) * 0.55
    if (n.communityId && commCenter.has(n.communityId)) {
      const base = commCenter.get(n.communityId)!
      const dist = 56 + hashSeed(n.key + ':cd') * 124
      return {
        ...n,
        x: base.x + Math.cos(seedAngle) * dist * 1.15,
        y: base.y + Math.sin(seedAngle) * dist * 0.85,
        r,
      }
    }
    const anchor = anchorPos.get(n.key)
    if (anchor) {
      return { ...n, x: anchor.x, y: anchor.y, r }
    }
    const sectorAngle = meta.sector + (hashSeed(n.key) - 0.5) * 1.1
    const spread = 0.72 + hashSeed(n.key + ':r') * 0.34
    return {
      ...n,
      x: cx + Math.cos(sectorAngle) * 530 * spread,
      y: cy + Math.sin(sectorAngle) * 240 * spread,
      r,
    }
  })

  const indexByKey = new Map<string, number>()
  positioned.forEach((n, i) => indexByKey.set(n.key, i))

  const vx = new Float64Array(positioned.length)
  const vy = new Float64Array(positioned.length)
  const iterations = positioned.length > 100 ? 145 : 185

  for (let step = 0; step < iterations; step++) {
    const cool = 1 - step / (iterations + 24)
    for (let i = 0; i < positioned.length; i++) {
      const a = positioned[i]
      for (let j = i + 1; j < positioned.length; j++) {
        const b = positioned[j]
        let dx = b.x - a.x
        let dy = b.y - a.y
        const distSq = dx * dx + dy * dy + 0.01
        const dist = Math.sqrt(distSq)
        const sameComm = a.communityId && a.communityId === b.communityId
        const minGap = a.r + b.r + (sameComm ? 64 : 84)
        let repulse = (sameComm ? 11000 : 14200) / distSq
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
      const isStrong = e.kind === 'hierarchy' || e.kind === 'relation' || e.kind === 'selector'
      const ideal = isStrong ? 108 : 162 - wNorm * 44
      const strength = isStrong ? 0.036 : 0.016 + wNorm * 0.02
      const force = (dist - ideal) * strength
      const fx = (dx / dist) * force
      const fy = (dy / dist) * force
      vx[si] += fx
      vy[si] += fy
      vx[ti] -= fx
      vy[ti] -= fy
    }

    for (let i = 0; i < positioned.length; i++) {
      const n = positioned[i]
      if (centerKey && n.key === centerKey) {
        n.x = cx
        n.y = cy
        vx[i] = 0
        vy[i] = 0
        continue
      }
      const target = n.communityId && commCenter.has(n.communityId) ? commCenter.get(n.communityId)! : { x: cx, y: cy }
      const pull = n.communityId && commCenter.has(n.communityId) ? 0.011 : 0.006
      vx[i] += (target.x - n.x) * pull * 0.52 + (cx - n.x) * 0.002
      vy[i] += (target.y - n.y) * pull * 1.15 + (cy - n.y) * 0.003
      vx[i] *= 0.82
      vy[i] *= 0.82
      const maxStep = 28 * cool + 1.4
      const spd = Math.sqrt(vx[i] * vx[i] + vy[i] * vy[i])
      if (spd > maxStep) {
        vx[i] = (vx[i] / spd) * maxStep
        vy[i] = (vy[i] / spd) * maxStep
      }
      n.x += vx[i]
      n.y += vy[i]
    }
  }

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
  const padTop = 84
  const padBottom = 80
  const availW = VB_W - padX * 2
  const availH = VB_H - padTop - padBottom
  const fitY = Math.min(1.16, availH / spanY)
  const fitX = Math.min(1.32, availW / spanX, fitY * 1.48)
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

function curvedEdgeGeometry(
  ax: number,
  ay: number,
  bx: number,
  by: number,
  targetRadius: number,
  seed: number,
  shortenEnd: boolean,
): { d: string; lx: number; ly: number } {
  const dx = bx - ax
  const dy = by - ay
  const dist = Math.hypot(dx, dy) || 1
  const dir = seed > 0.5 ? 1 : -1
  const bend = Math.min(34, dist * 0.11) * dir
  const mx = (ax + bx) / 2 - (dy / dist) * bend
  const my = (ay + by) / 2 + (dx / dist) * bend

  let ex = bx
  let ey = by
  if (shortenEnd && dist > targetRadius + 10) {
    const tdx = bx - mx
    const tdy = by - my
    const td = Math.hypot(tdx, tdy) || 1
    const pull = targetRadius + 5
    ex = bx - (tdx / td) * pull
    ey = by - (tdy / td) * pull
  }
  // Point on quadratic Bezier at t=0.5: 0.25*A + 0.5*M + 0.25*E
  const lx = 0.25 * ax + 0.5 * mx + 0.25 * ex
  const ly = 0.25 * ay + 0.5 * my + 0.25 * ey
  return {
    d: `M ${ax.toFixed(1)} ${ay.toFixed(1)} Q ${mx.toFixed(1)} ${my.toFixed(1)} ${ex.toFixed(1)} ${ey.toFixed(1)}`,
    lx,
    ly,
  }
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
  const [includeSelf, setIncludeSelf] = useState(false)
  const [untilMonth, setUntilMonth] = useState('')
  const [data, setData] = useState<KnowledgeGraphData | null>(null)
  const [reloadTick, setReloadTick] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [kindFilter, setKindFilter] = useState<string>('all')
  const [showAllEdges, setShowAllEdges] = useState(false)
  const [hideOrphans, setHideOrphans] = useState(false)
  const [collapseChildren, setCollapseChildren] = useState(false)
  const [curatorOpen, setCuratorOpen] = useState(false)
  const [insightsOpen, setInsightsOpen] = useState(false)
  const [search, setSearch] = useState('')
  const [hoveredKey, setHoveredKey] = useState<string>('')
  const [selectedEdge, setSelectedEdge] = useState<KnowledgeGraphEdge | null>(null)
  const [fullscreen, setFullscreen] = useState(false)
  const [zoom, setZoom] = useState(1)
  const [pan, setPan] = useState({ x: 0, y: 0 })
  const [dragOverrides, setDragOverrides] = useState<Record<string, { x: number; y: number }>>({})

  // Investigation Board Mode (full-DB 1-2 hop subgraph around any entity)
  const [subgraph, setSubgraph] = useState<KnowledgeSubgraphData | null>(null)
  const [subgraphBusy, setSubgraphBusy] = useState(false)
  const [subgraphError, setSubgraphError] = useState('')

  // Find Hidden Path Mode (shortest link chain + semantic dark bridge)
  const [pathBarOpen, setPathBarOpen] = useState(false)
  const [pathFromKey, setPathFromKey] = useState('')
  const [pathToKey, setPathToKey] = useState('')
  const [pathResult, setPathResult] = useState<KnowledgePathData | null>(null)
  const [pathBusy, setPathBusy] = useState(false)
  const [pathError, setPathError] = useState('')

  // Selected node dossier & inline governance / AI weave
  const [dossier, setDossier] = useState<NodeDossier | null>(null)
  const [dossierLoading, setDossierLoading] = useState(false)
  const [layerFilter, setLayerFilter] = useState<'all' | 'semantic' | 'episodic' | 'reference'>('all')
  const [editOpen, setEditOpen] = useState(false)
  const [govBusy, setGovBusy] = useState(false)
  const [govMsg, setGovMsg] = useState('')
  const [parentTargetId, setParentTargetId] = useState('')
  const [mergeTargetId, setMergeTargetId] = useState('')
  const [nodeWeaving, setNodeWeaving] = useState(false)

  const stageRef = useRef<HTMLDivElement | null>(null)
  const svgRef = useRef<SVGSVGElement | null>(null)
  const panState = useRef<{
    mode: 'none' | 'pan' | 'node'
    key?: string
    startX: number
    startY: number
    origX: number
    origY: number
    scale: number
    moved: boolean
  }>({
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
    const params = new URLSearchParams({ limit: String(limit) })
    if (includeSelf) params.set('includeSelf', '1')
    if (untilMonth) params.set('until', untilMonth)
    api<KnowledgeGraphData>(`/v1/workspace/knowledge/graph?${params.toString()}`)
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
  }, [limit, includeSelf, untilMonth, reloadTick])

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

  useEffect(() => {
    if (!fullscreen) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setFullscreen(false)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [fullscreen])

  // Choose active graph dataset: Investigation Subgraph if active, else Global Map
  const activeNodesRaw = useMemo(() => {
    if (subgraph) return subgraph.nodes ?? []
    return data?.nodes ?? []
  }, [subgraph, data])

  const activeEdgesRaw = useMemo(() => {
    if (subgraph) return subgraph.edges ?? []
    return data?.edges ?? []
  }, [subgraph, data])

  const activeMaxWeight = useMemo(() => {
    if (subgraph) return Math.max(1, ...(subgraph.edges ?? []).map((e) => e.weight))
    return Math.max(1, data?.maxWeight ?? 1)
  }, [subgraph, data])

  const baseLayout = useMemo(() => {
    return computeLayout(activeNodesRaw, activeEdgesRaw, subgraph?.centerKey)
  }, [activeNodesRaw, activeEdgesRaw, subgraph?.centerKey])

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
    return activeEdgesRaw.filter((e) => visibleKeySet.has(e.source) && visibleKeySet.has(e.target))
  }, [activeEdgesRaw, visibleKeySet])

  const backboneEdges = useMemo(() => {
    return computeBackboneEdges(baseVisibleNodes, allVisibleEdges)
  }, [baseVisibleNodes, allVisibleEdges])

  // Highlighted path sets (when Find Hidden Path returns a chain)
  const pathNodeKeys = useMemo(() => {
    const s = new Set<string>()
    if (!pathResult?.found) return s
    for (const n of pathResult.nodes) s.add(n.key)
    return s
  }, [pathResult])

  const pathEdgePairs = useMemo(() => {
    const s = new Set<string>()
    if (!pathResult?.found) return s
    for (const e of pathResult.edges) s.add(edgePairKey(e.source, e.target))
    return s
  }, [pathResult])

  const focusKey = hoveredKey || selectedKey

  const visibleEdges = useMemo(() => {
    if (showAllEdges || subgraph) return allVisibleEdges
    const out: KnowledgeGraphEdge[] = []
    const seen = new Set<string>()
    const push = (e: KnowledgeGraphEdge) => {
      const k = edgeUniqueKey(e)
      if (!seen.has(k)) {
        seen.add(k)
        out.push(e)
      }
    }
    for (const e of backboneEdges) push(e)
    if (focusKey) {
      for (const e of allVisibleEdges) {
        if (e.source === focusKey || e.target === focusKey) push(e)
      }
    }
    if (pathResult?.found) {
      for (const e of allVisibleEdges) {
        if (pathEdgePairs.has(edgePairKey(e.source, e.target))) push(e)
      }
    }
    return out
  }, [showAllEdges, subgraph, allVisibleEdges, backboneEdges, focusKey, pathResult, pathEdgePairs])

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

  // Subtle community island centroids for cluster pills when not zoomed tightly
  const communityBadges = useMemo(() => {
    if (visibleNodes.length < 8) return []
    const groups = new Map<number, { name: string; xs: number[]; ys: number[] }>()
    for (const n of visibleNodes) {
      if (!n.communityId || !n.communityName) continue
      const g = groups.get(n.communityId) ?? { name: n.communityName, xs: [], ys: [] }
      g.xs.push(n.x)
      g.ys.push(n.y)
      groups.set(n.communityId, g)
    }
    const badges: { id: number; name: string; x: number; y: number; color: string }[] = []
    for (const [id, g] of groups.entries()) {
      if (g.xs.length < 3) continue
      const ax = g.xs.reduce((a, b) => a + b, 0) / g.xs.length
      const minY = Math.min(...g.ys)
      badges.push({
        id,
        name: g.name,
        x: ax,
        y: minY - 26,
        color: COMMUNITY_PALETTE[(id - 1) % COMMUNITY_PALETTE.length],
      })
    }
    return badges.slice(0, 7)
  }, [visibleNodes])

  // Collision-free 2D label placement
  const visibleLabelMap = useMemo(() => {
    const placed: { x1: number; y1: number; x2: number; y2: number }[] = []
    const shown = new Map<string, { text: string; fontSize: number }>()
    const padX = 11 / Math.max(0.7, zoom)
    const padY = 5 / Math.max(0.7, zoom)

    const ranked = [...visibleNodes].sort((a, b) => {
      const pA =
        (a.key === selectedKey ? 1e9 : 0) +
        (a.key === hoveredKey ? 5e8 : 0) +
        (pathNodeKeys.has(a.key) ? 2e8 : 0) +
        (subgraph?.centerKey === a.key ? 1.5e8 : 0) +
        (focusKey && focusNeighbors.has(a.key) ? 1e7 : 0) +
        a.count * (a.kind === 'area' ? 1.5 : a.kind === 'project' || a.kind === 'organization' ? 1.25 : 1)
      const pB =
        (b.key === selectedKey ? 1e9 : 0) +
        (b.key === hoveredKey ? 5e8 : 0) +
        (pathNodeKeys.has(b.key) ? 2e8 : 0) +
        (subgraph?.centerKey === b.key ? 1.5e8 : 0) +
        (focusKey && focusNeighbors.has(b.key) ? 1e7 : 0) +
        b.count * (b.kind === 'area' ? 1.5 : b.kind === 'project' || b.kind === 'organization' ? 1.25 : 1)
      return pB - pA
    })

    for (const n of ranked) {
      const isPinned =
        n.key === selectedKey ||
        n.key === hoveredKey ||
        pathNodeKeys.has(n.key) ||
        subgraph?.centerKey === n.key
      const isFocusNeighbor = focusKey !== '' && focusNeighbors.has(n.key)
      const maxIdleLabels =
        subgraph || zoom >= 1.5 ? 130 : zoom >= 1.15 ? 68 : visibleNodes.length <= 60 ? 54 : 40
      if (!isPinned && !isFocusNeighbor && shown.size >= maxIdleLabels) continue

      const baseSize = 10.5 + (n.r - 5) * 0.24
      const fontSize = Math.max(9.5, Math.min(13.5, baseSize / Math.pow(zoom, 0.45)))
      const text = n.name.length > 13 && !isPinned ? n.name.slice(0, 12) + '…' : n.name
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
  }, [visibleNodes, selectedKey, hoveredKey, focusKey, focusNeighbors, pathNodeKeys, subgraph, zoom])

  const hoveredNode = hoveredKey ? nodeByKey.get(hoveredKey) ?? null : null

  const searchHits = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return []
    return positioned.filter((n) => n.name.toLowerCase().includes(q)).slice(0, 8)
  }, [search, positioned])

  const getSvgScale = () => {
    const rect = svgRef.current?.getBoundingClientRect()
    if (!rect || rect.width === 0 || rect.height === 0) return 1
    return Math.max(VB_W / rect.width, VB_H / rect.height)
  }

  const expandSubgraph = async (key: string, hops: 1 | 2 = 2) => {
    setSubgraphBusy(true)
    setSubgraphError('')
    setSelectedEdge(null)
    try {
      const res = await api<KnowledgeSubgraphData>(
        `/v1/workspace/knowledge/subgraph?key=${encodeURIComponent(key)}&hops=${hops}&limit=60`,
      )
      setSubgraph(res)
      setKindFilter('all')
      setHideOrphans(false)
      setCollapseChildren(false)
      setDragOverrides({})
      setZoom(1)
      setPan({ x: 0, y: 0 })
      setDossierLoading(true)
      setLayerFilter('all')
      onSelectKey(key)
    } catch (e) {
      setSubgraphError((e as Error).message || '全库案板展开失败')
    } finally {
      setSubgraphBusy(false)
    }
  }

  const exitSubgraph = () => {
    setSubgraph(null)
    setSubgraphError('')
    setDragOverrides({})
    setZoom(1)
    setPan({ x: 0, y: 0 })
  }

  const runPathSearch = async (fromKey: string, toKey: string) => {
    if (!fromKey || !toKey || fromKey === toKey) return
    setPathBarOpen(true)
    setPathFromKey(fromKey)
    setPathToKey(toKey)
    setPathBusy(true)
    setPathError('')
    try {
      const res = await api<KnowledgePathData>(
        `/v1/workspace/knowledge/path?from=${encodeURIComponent(fromKey)}&to=${encodeURIComponent(toKey)}`,
      )
      setPathResult(res)
      // If endpoints aren't all visible on the current Top-N canvas, show them seamlessly as a subgraph overlay!
      if (res.nodes.length > 0 && res.nodes.some((n) => !nodeByKey.has(n.key))) {
        setSubgraph({
          centerKey: fromKey,
          centerName: `${res.nodes[0]?.name ?? fromKey} ↔ ${res.nodes[res.nodes.length - 1]?.name ?? toKey}`,
          hops: Math.min(2, Math.max(1, res.hops || 1)),
          nodes: res.nodes,
          edges: res.edges,
        })
        setZoom(1)
        setPan({ x: 0, y: 0 })
      }
    } catch (e) {
      setPathError((e as Error).message || '路径查询失败')
    } finally {
      setPathBusy(false)
    }
  }

  const flyToNode = (key: string) => {
    setSelectedEdge(null)
    const target = nodeByKey.get(key)
    if (target) {
      const stageW = stageRef.current?.clientWidth ?? 1200
      const nextZoom = Math.max(zoom, 1.4)
      const xOffset = stageW > 760 ? -185 : 0
      setZoom(nextZoom)
      setPan({
        x: VB_W / 2 + xOffset - target.x * nextZoom,
        y: VB_H / 2 - target.y * nextZoom,
      })
      setDossierLoading(true)
      setLayerFilter('all')
      onSelectKey(key)
      setSearch('')
      return
    }
    // Off-canvas node clicked (e.g., an organization or neighbor outside global Top-N):
    // seamlessly open its full-DB 2-hop Investigation Board!
    setSearch('')
    void expandSubgraph(key, 2)
  }

  const resetCamera = () => {
    setZoom(1)
    setPan({ x: 0, y: 0 })
    setDragOverrides({})
  }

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
    if ((e.target as Element).closest('.gkg-node') || (e.target as Element).closest('.gkg-edge-hit')) return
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
    } else if (st.mode === 'pan' && !st.moved) {
      if (selectedEdge) {
        setSelectedEdge(null)
      } else if (selectedKey) {
        onSelectKey('')
        setDossier(null)
      }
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

  const refreshGraph = () => {
    setReloadTick((v) => v + 1)
    if (subgraph) {
      void expandSubgraph(subgraph.centerKey, subgraph.hops === 1 ? 1 : 2)
    }
  }

  const runNodeWeave = async (key: string) => {
    setNodeWeaving(true)
    setGovMsg('')
    try {
      const res = await api<{ relationsAdded: number; selectorsSynced: number }>('/v1/workspace/knowledge/weave', {
        focusKey: key,
      })
      setGovMsg(`AI 编织完成：新增 ${res.relationsAdded} 条有向关系、同步 ${res.selectorsSynced} 条硬标识`)
      refreshGraph()
    } catch (e) {
      setGovMsg(`AI 编织未完成：${(e as Error).message}`)
    } finally {
      setNodeWeaving(false)
    }
  }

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
    if (!activeDossier?.node.entityId) return []
    return activeNodesRaw
      .filter((n) => n.entityId && n.entityId !== activeDossier.node.entityId)
      .sort((a, b) => b.count - a.count)
  }, [activeNodesRaw, activeDossier])

  const months = data?.months ?? []
  const monthIndex = untilMonth ? months.indexOf(untilMonth) : months.length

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
              placeholder="定位节点：项目、机构、领域、人、地点…"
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
                      <span style={{ fontSize: 11.5, color: 'var(--label-3)' }}>
                        {meta.label} · {hit.count}
                      </span>
                    </button>
                  )
                })}
              </div>
            )}
          </div>

          <div className="gkg-filter-pills" role="group" aria-label="按节点类型筛选">
            <button type="button" className={`gkg-pill${kindFilter === 'all' ? ' active' : ''}`} onClick={() => setKindFilter('all')}>
              全部 {activeNodesRaw.length}
            </button>
            {(['area', 'project', 'organization', 'person', 'place', 'topic'] as const).map((k) => {
              const meta = KIND_META[k]
              const cnt = activeNodesRaw.filter((n) => n.kind === k).length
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
          {!subgraph && (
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
          )}
          <button
            type="button"
            className={`gkg-pill${showAllEdges ? ' active' : ''}`}
            title="默认展示显式关系边 + 主干脉络；点击可切换全部共现边"
            onClick={() => setShowAllEdges((v) => !v)}
          >
            {showAllEdges ? '全部连线' : '主干脉络'}
          </button>
          {(data?.selfNodeHidden || includeSelf) && !subgraph && (
            <button
              type="button"
              className={`gkg-pill${!includeSelf ? ' active' : ''}`}
              title={
                includeSelf
                  ? '点击隐藏本人节点，防止所有实体都被吸向“本人”黑洞'
                  : `已隐藏本人中心节点（${data?.selfNodeName || '我'}），点击可重新显示`
              }
              onClick={() => setIncludeSelf((v) => !v)}
            >
              {includeSelf ? <UserCheck size={12} /> : <UserX size={12} />}
              {includeSelf ? '显示本人' : '已去中心'}
            </button>
          )}
          {(data?.hierarchyEdgeCount ?? 0) > 0 && !subgraph && (
            <button
              type="button"
              className={`gkg-pill${collapseChildren ? ' active' : ''}`}
              title="折叠已归属上级的子节点，仅看顶层主干结构"
              onClick={() => setCollapseChildren((v) => !v)}
            >
              <GitBranch size={12} /> {collapseChildren ? '展开子项' : '层级聚合'}
            </button>
          )}
          {(data?.orphanCount ?? 0) > 0 && !subgraph && (
            <button
              type="button"
              className={`gkg-pill${hideOrphans ? ' active' : ''}`}
              title="隐藏全库确实零关联的孤立节点"
              onClick={() => setHideOrphans((v) => !v)}
            >
              <EyeOff size={12} /> {hideOrphans ? '显示孤立' : `隐藏孤立 (${data?.orphanCount})`}
            </button>
          )}
          <button
            type="button"
            className={`gkg-pill${pathBarOpen ? ' active' : ''}`}
            onClick={() => {
              setPathBarOpen((v) => !v)
              if (pathBarOpen) {
                setPathResult(null)
                setPathError('')
              }
            }}
          >
            <Route size={13} /> 查暗线
          </button>
          <button
            type="button"
            className="gkg-pill gkg-intel-btn"
            onClick={() => setInsightsOpen(true)}
          >
            <Radar size={13} /> 情报洞察
            {(data?.activeInsightCount ?? 0) > 0 && (
              <span className="gkg-badge gkg-badge-intel">{data?.activeInsightCount}</span>
            )}
          </button>
          <button type="button" className="gkg-pill gkg-curator-btn" onClick={() => setCuratorOpen(true)}>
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

      {/* Find Hidden Path Floating Bar */}
      {pathBarOpen && (
        <div className="gkg-path-bar" role="region" aria-label="查两点暗线工具栏">
          <div className="gkg-path-controls">
            <Route size={14} aria-hidden />
            <select
              aria-label="暗线起点实体"
              className="gkg-select"
              value={pathFromKey}
              onChange={(e) => setPathFromKey(e.target.value)}
            >
              <option value="">选择起点实体…</option>
              {activeNodesRaw.map((n) => (
                <option key={`from-${n.key}`} value={n.key}>
                  [{(KIND_META[n.kind] ?? KIND_META.topic).label}] {n.name}
                </option>
              ))}
            </select>
            <ArrowRight size={14} className="muted" aria-hidden />
            <select
              aria-label="暗线终点实体"
              className="gkg-select"
              value={pathToKey}
              onChange={(e) => setPathToKey(e.target.value)}
            >
              <option value="">选择终点实体…</option>
              {activeNodesRaw.map((n) => (
                <option key={`to-${n.key}`} value={n.key}>
                  [{(KIND_META[n.kind] ?? KIND_META.topic).label}] {n.name}
                </option>
              ))}
            </select>
            <Button
              size="sm"
              variant="primary"
              disabled={!pathFromKey || !pathToKey || pathFromKey === pathToKey || pathBusy}
              onClick={() => void runPathSearch(pathFromKey, pathToKey)}
            >
              {pathBusy ? '检索中…' : '查找关系链'}
            </Button>
            {pathResult && (
              <Button
                size="sm"
                onClick={() => {
                  setPathResult(null)
                  setPathError('')
                }}
              >
                清除高亮
              </Button>
            )}
          </div>
          {pathError && <span className="small" style={{ color: 'var(--red)' }}>{pathError}</span>}
          {pathResult && (
            <div className="gkg-path-result">
              {pathResult.found ? (
                <span>
                  找到 <strong>{pathResult.hops} 跳</strong>关系链：
                  {pathResult.nodes.map((n, i) => (
                    <span key={n.key}>
                      {i > 0 && ' → '}
                      <strong>{n.name}</strong>
                    </span>
                  ))}
                </span>
              ) : (
                <span>这两点在全库中暂无直接图谱路径。</span>
              )}
              {typeof pathResult.semanticSimilarity === 'number' && pathResult.semanticSimilarity > 0 && (
                <Tag tone={pathResult.semanticBridge ? 'warning' : 'info'}>
                  pgvector 语义相似度 {Math.round(pathResult.semanticSimilarity * 100)}%
                  {pathResult.semanticBridge ? ' · 跨界语义暗桥' : ''}
                </Tag>
              )}
            </div>
          )}
        </div>
      )}

      {/* Giant Interactive Investigation Canvas Stage */}
      <div className="gkg-stage" ref={stageRef}>
        {/* Subgraph Investigation Banner OR Global Stats HUD */}
        {subgraph ? (
          <div className="gkg-subgraph-banner" role="status">
            <button type="button" className="gkg-pill active" onClick={exitSubgraph}>
              <ArrowLeft size={12} /> 返回全景星图
            </button>
            <span>
              <Compass size={13} style={{ verticalAlign: -2, marginRight: 4 }} />
              案板侦查：<strong>{subgraph.centerName}</strong>（全库 {subgraph.hops} 跳 ·{' '}
              <strong>{subgraph.nodes.length}</strong> 节点 · <strong>{subgraph.edges.length}</strong> 边）
            </span>
            <div className="gkg-density">
              <button
                type="button"
                className={subgraph.hops === 1 ? 'active' : ''}
                disabled={subgraphBusy}
                onClick={() => void expandSubgraph(subgraph.centerKey, 1)}
              >
                1 跳
              </button>
              <button
                type="button"
                className={subgraph.hops === 2 ? 'active' : ''}
                disabled={subgraphBusy}
                onClick={() => void expandSubgraph(subgraph.centerKey, 2)}
              >
                2 跳
              </button>
            </div>
          </div>
        ) : data ? (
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
            {((data.typedEdgeCount ?? 0) + (data.selectorEdgeCount ?? 0)) > 0 && (
              <span>
                实证关系 <strong>{(data.typedEdgeCount ?? 0) + (data.selectorEdgeCount ?? 0)}</strong>
              </span>
            )}
            {(data.hypothesisEdgeCount ?? 0) > 0 && (
              <span style={{ color: '#7c3aed' }}>
                侦探暗线 <strong>{data.hypothesisEdgeCount}</strong>
              </span>
            )}
            {(data.hierarchyEdgeCount ?? 0) > 0 && (
              <span>
                层级 <strong>{data.hierarchyEdgeCount}</strong>
              </span>
            )}
            <span>
              语义 <strong>{data.stats.semanticCount}</strong> · 情节 <strong>{data.stats.episodicCount}</strong>
            </span>
          </div>
        ) : null}

        {subgraphError && (
          <div className="gkg-hover-pill" style={{ borderColor: 'var(--red)', color: 'var(--red)' }}>
            {subgraphError}
          </div>
        )}

        {hoveredNode && !selectedKey && !subgraphError && (
          <div className="gkg-hover-pill" aria-live="polite">
            <span className="gkg-dot" style={{ background: (KIND_META[hoveredNode.kind] ?? KIND_META.topic).color }} />
            <strong>{hoveredNode.name}</strong>
            <span className="muted">
              {(KIND_META[hoveredNode.kind] ?? KIND_META.topic).label}
              {hoveredNode.communityName ? ` · ${hoveredNode.communityName}` : ''}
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
            <span className="small muted">随着你和秘书对话或导入资料，人物、机构、项目、领域和地点会自动在这里连成网。</span>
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
            <defs>
              <marker id="gkg-arrow-rel" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                <path d="M 0 1 L 10 5 L 0 9 z" fill="#2563eb" />
              </marker>
              <marker id="gkg-arrow-sel" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                <path d="M 0 1 L 10 5 L 0 9 z" fill="#0d9488" />
              </marker>
              <marker id="gkg-arrow-hyp" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                <path d="M 0 1 L 10 5 L 0 9 z" fill="#7c3aed" />
              </marker>
              <marker id="gkg-arrow-path" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                <path d="M 0 1 L 10 5 L 0 9 z" fill="#f59e0b" />
              </marker>
            </defs>

            <g transform={`translate(${pan.x}, ${pan.y}) scale(${zoom})`}>
              {/* Subtle Louvain Community Island Labels */}
              {!subgraph &&
                zoom <= 1.3 &&
                communityBadges.map((cb) => (
                  <g key={`comm-${cb.id}`} transform={`translate(${cb.x}, ${cb.y})`} opacity={focusKey ? 0.25 : 0.72}>
                    <text
                      textAnchor="middle"
                      fontSize={10.5}
                      fontWeight={600}
                      fill={cb.color}
                      className="gkg-comm-label"
                    >
                      {cb.name}
                    </text>
                  </g>
                ))}

              {/* Multi-Tier Property-Graph Edges (Fact Solid / Selector Teal / Hypothesis Dashed / Co-Occurrence) */}
              {visibleEdges.map((edge) => {
                const a = nodeByKey.get(edge.source)
                const b = nodeByKey.get(edge.target)
                if (!a || !b) return null
                const isPathEdge = pathEdgePairs.has(edgePairKey(edge.source, edge.target))
                const isEdgeSelected = selectedEdge !== null && edgeUniqueKey(selectedEdge) === edgeUniqueKey(edge)
                const isLit = isPathEdge || isEdgeSelected || (focusKey !== '' && (edge.source === focusKey || edge.target === focusKey))
                const isDim = (pathResult?.found && !isPathEdge) || (!pathResult?.found && focusKey !== '' && !isLit)
                const isHierarchy = edge.kind === 'hierarchy'
                const isRelation = edge.kind === 'relation'
                const isSelector = edge.kind === 'selector'
                const isHypothesis = edge.kind === 'hypothesis' || edge.epistemicTier === 'hypothesis'
                const isConversation = edge.kind === 'conversation'
                const isDirectional = isRelation || isSelector || isHypothesis || isPathEdge
                const wRatio = Math.log1p(edge.weight) / Math.log1p(activeMaxWeight)
                const baseWidth = isPathEdge
                  ? 2.8
                  : isRelation || isSelector
                    ? 1.9
                    : isHypothesis
                      ? 1.85
                      : isHierarchy
                        ? 1.6
                        : 0.75 + wRatio * 1.6
                const strokeWidth = baseWidth / Math.sqrt(Math.max(0.65, zoom))
                const opacity = isPathEdge || isEdgeSelected
                  ? 0.96
                  : isLit
                    ? 0.88
                    : isHypothesis
                      ? 0.76
                      : isRelation || isSelector
                        ? 0.68
                        : isHierarchy
                          ? 0.46
                          : showAllEdges
                            ? 0.12 + wRatio * 0.22
                            : isConversation
                              ? 0.16 + wRatio * 0.18
                              : 0.2 + wRatio * 0.24

                const geom = curvedEdgeGeometry(
                  a.x,
                  a.y,
                  b.x,
                  b.y,
                  b.r,
                  hashSeed(edgeUniqueKey(edge)),
                  isDirectional,
                )
                const markerEnd = isPathEdge
                  ? 'url(#gkg-arrow-path)'
                  : isHypothesis
                    ? 'url(#gkg-arrow-hyp)'
                    : isSelector
                      ? 'url(#gkg-arrow-sel)'
                      : isRelation
                        ? 'url(#gkg-arrow-rel)'
                        : undefined

                const showVerbPill =
                  Boolean(edge.label) &&
                  (isPathEdge || isEdgeSelected || isLit || Boolean(subgraph) || isHypothesis)

                return (
                  <g key={edgeUniqueKey(edge)}>
                    <path
                      d={geom.d}
                      fill="none"
                      className={`gkg-edge${isHierarchy ? ' hierarchy' : ''}${isRelation ? ' relation' : ''}${isSelector ? ' selector' : ''}${isHypothesis ? ' hypothesis' : ''}${isConversation ? ' conversation' : ''}${isPathEdge ? ' path-lit' : ''}${isLit ? ' lit' : isDim ? ' dim' : ''}`}
                      strokeWidth={strokeWidth}
                      strokeDasharray={isHypothesis ? '6 4' : isConversation ? '3 4' : undefined}
                      markerEnd={markerEnd}
                      opacity={opacity}
                    />
                    {/* Wide invisible hit target so clicking any edge opens the evidence sheet */}
                    <path
                      d={geom.d}
                      fill="none"
                      stroke="transparent"
                      strokeWidth={Math.max(10, 12 / Math.sqrt(Math.max(0.6, zoom)))}
                      className="gkg-edge-hit"
                      onClick={(ev) => {
                        ev.stopPropagation()
                        setSelectedEdge(edge)
                      }}
                    >
                      <title>{`${a.name} — ${edge.label || edge.relationType || '关联'} → ${b.name}`}</title>
                    </path>
                    {showVerbPill && edge.label && (
                      <g
                        transform={`translate(${geom.lx.toFixed(1)}, ${geom.ly.toFixed(1)})`}
                        className="gkg-edge-pill-g"
                        onClick={(ev) => {
                          ev.stopPropagation()
                          setSelectedEdge(edge)
                        }}
                      >
                        <rect
                          x={-(estimateTextWidth(edge.label, 9.5) + 12) / 2}
                          y={-9}
                          width={estimateTextWidth(edge.label, 9.5) + 12}
                          height={18}
                          rx={9}
                          className={`gkg-edge-pill-bg${isHypothesis ? ' hypothesis' : isSelector ? ' selector' : isPathEdge ? ' path' : ''}`}
                        />
                        <text
                          textAnchor="middle"
                          dominantBaseline="central"
                          fontSize={9.5}
                          fontWeight={600}
                          className={`gkg-edge-pill-txt${isHypothesis ? ' hypothesis' : ''}`}
                        >
                          {edge.label}
                        </text>
                      </g>
                    )}
                  </g>
                )
              })}

              {/* Refined Jewel Entity Nodes */}
              {visibleNodes.map((n) => {
                const meta = KIND_META[n.kind] ?? KIND_META.topic
                const isSelected = n.key === selectedKey
                const isHovered = n.key === hoveredKey
                const isPathNode = pathNodeKeys.has(n.key)
                const isNeighbor = focusKey !== '' && focusNeighbors.has(n.key)
                const isDim =
                  (pathResult?.found && !isPathNode) || (!pathResult?.found && focusKey !== '' && !isNeighbor)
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
                    {/* Detective Alert Ring */}
                    {n.hasAlert && (
                      <circle
                        r={n.r + 5.2}
                        fill="none"
                        stroke="#f59e0b"
                        strokeWidth={1.8}
                        strokeDasharray="3.5 2.5"
                        opacity={0.9}
                      />
                    )}
                    {(isSelected || isHovered || isPathNode || n.r >= 10.5) && (
                      <circle
                        r={n.r + (isSelected || isPathNode ? 7 : isHovered ? 5.5 : 4.2)}
                        fill={isPathNode ? '#f59e0b' : meta.color}
                        opacity={isSelected || isPathNode ? 0.24 : isHovered ? 0.18 : 0.11}
                      />
                    )}
                    <circle
                      className="gkg-node-circle"
                      r={n.r}
                      fill={meta.color}
                      stroke={isSelected || isPathNode ? '#ffffff' : 'var(--elevated)'}
                      strokeWidth={isSelected || isPathNode ? 2.4 : 1.5}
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
                        className={`gkg-node-label${isSelected || isHovered || isPathNode ? ' emphasized' : ''}`}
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

        {/* Clickable Edge Evidence Card */}
        {selectedEdge && (
          <GraphEdgeSheet
            edge={selectedEdge}
            sourceNode={nodeByKey.get(selectedEdge.source)}
            targetNode={nodeByKey.get(selectedEdge.target)}
            onClose={() => setSelectedEdge(null)}
            onFocusNode={(k) => flyToNode(k)}
            onFindPath={(a, b) => {
              setSelectedEdge(null)
              void runPathSearch(a, b)
            }}
            onOpenInsights={() => {
              setSelectedEdge(null)
              setInsightsOpen(true)
            }}
          />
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

        {/* Temporal Evolution Time Scrubber (Global Mode) */}
        {!subgraph && months.length >= 2 && !selectedEdge && (
          <div className="gkg-time-scrubber" role="group" aria-label="知识图谱时间演化回放">
            <CalendarClock size={13} aria-hidden />
            <span className="gkg-time-lbl">{untilMonth ? `截至 ${untilMonth}` : '全时段'}</span>
            <input
              type="range"
              aria-label="选择截止月份"
              min={0}
              max={months.length}
              value={monthIndex < 0 ? months.length : monthIndex}
              onChange={(e) => {
                const idx = Number(e.target.value)
                setUntilMonth(idx >= months.length ? '' : months[idx])
              }}
            />
            {untilMonth && (
              <button type="button" className="gkg-mini-clear" onClick={() => setUntilMonth('')}>
                全部
              </button>
            )}
          </div>
        )}

        <div className="gkg-hint">点击节点展开档案 · 点击连线看证据 · 展开全库案板看 1–2 跳关联</div>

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
              ) : dossierLoading || !activeDossier ? (
                <div style={{ display: 'flex', justifyContent: 'center', padding: 28 }}>
                  <Spinner />
                </div>
              ) : (
                <>
                  {/* Quick Investigation & Navigation Buttons */}
                  <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                    <Button
                      size="sm"
                      variant="primary"
                      disabled={subgraphBusy}
                      onClick={() => void expandSubgraph(activeDossier.node.key, 2)}
                    >
                      <Compass size={13} /> {subgraphBusy ? '展开中…' : '展开全库案板'}
                    </Button>
                    <Button
                      size="sm"
                      disabled={nodeWeaving}
                      onClick={() => void runNodeWeave(activeDossier.node.key)}
                    >
                      <Brain size={13} /> {nodeWeaving ? 'AI 编织中…' : 'AI 编织此节点'}
                    </Button>
                    <Button
                      size="sm"
                      onClick={() => {
                        setPathBarOpen(true)
                        if (!pathFromKey || pathFromKey === activeDossier.node.key) {
                          setPathFromKey(activeDossier.node.key)
                        } else {
                          void runPathSearch(pathFromKey, activeDossier.node.key)
                        }
                      }}
                    >
                      <Route size={13} /> {pathFromKey && pathFromKey !== activeDossier.node.key ? '查到此点暗线' : '设为暗线起点'}
                    </Button>
                    {activeDossier.node.projectId && (
                      <Link className="btn btn-sm" to={`/t/${activeDossier.node.projectId}`}>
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

                  {govMsg && !editOpen && <div className="gkg-gov-msg">{govMsg}</div>}

                  {/* Hard Selectors (Email / Domain / Thread / Course Code) */}
                  {(activeDossier.selectors?.length ?? 0) > 0 && (
                    <div className="gkg-hier-box">
                      <div className="small muted" style={{ fontWeight: 600 }}>
                        硬标识符（跨渠道关联指纹）
                      </div>
                      <div className="gkg-neighbors">
                        {activeDossier.selectors!.map((sel, i) => (
                          <span key={`${sel.kind}-${sel.value}-${i}`} className="gkg-selector-chip">
                            <span className="gkg-selector-kind">{SELECTOR_LABELS[sel.kind] ?? sel.kind}</span>
                            <span>{sel.value}</span>
                          </span>
                        ))}
                      </div>
                    </div>
                  )}

                  {/* Explicit Typed Directional Relations */}
                  {(activeDossier.typedRelations?.length ?? 0) > 0 && (
                    <div>
                      <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--label-2)', marginBottom: 6, display: 'flex', alignItems: 'center', gap: 5 }}>
                        <Link2 size={12} /> 已识别关系边（{activeDossier.typedRelations!.length}）
                      </div>
                      <div className="gkg-typed-rel-list">
                        {activeDossier.typedRelations!.slice(0, 12).map((rel, idx) => {
                          const rm = KIND_META[rel.kind] ?? KIND_META.topic
                          const isHyp = rel.epistemicTier === 'hypothesis'
                          return (
                            <button
                              key={`${rel.key}-${rel.relationType}-${idx}`}
                              type="button"
                              className={`gkg-typed-rel-row${isHyp ? ' hypothesis' : ''}`}
                              onClick={() => flyToNode(rel.key)}
                            >
                              <span className="gkg-typed-rel-verb">
                                {rel.direction === 'in' ? '←' : '→'} {rel.label || rel.relationType}
                              </span>
                              <span className="gkg-typed-rel-target">
                                <span className="gkg-dot" style={{ background: rm.color }} />
                                {rel.name}
                              </span>
                              {rel.validTo && <span className="gkg-typed-rel-exp">至 {rel.validTo}</span>}
                              {isHyp && <span className="gkg-typed-rel-tier">推测</span>}
                            </button>
                          )
                        })}
                      </div>
                    </div>
                  )}

                  {/* Explicit Hierarchy Breadcrumb */}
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
                            <option value="">选择上级（机构 / 工作室 / 领域）…</option>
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
                          {(['area', 'project', 'organization', 'person', 'place', 'topic'] as const).map((k) => (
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

                  {/* Clickable 1-Hop Neighbors (auto-expands full-DB board if off-canvas!) */}
                  {activeDossier.relatedNodes.length > 0 && (
                    <div>
                      <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--label-2)', marginBottom: 6 }}>
                        强关联节点（点击飞跃或展开案板）
                      </div>
                      <div className="gkg-neighbors">
                        {activeDossier.relatedNodes.slice(0, 12).map((rel) => {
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
              )}
            </div>
          </aside>
        )}
      </div>

      <OntologyCuratorModal
        open={curatorOpen}
        onClose={() => setCuratorOpen(false)}
        onMutated={refreshGraph}
      />

      <GraphInsightsDrawer
        open={insightsOpen}
        wovenCount={data?.wovenEntityCount ?? 0}
        totalNodes={data?.totalNodes ?? 0}
        focusKey={selectedKey}
        onClose={() => setInsightsOpen(false)}
        onFocusNode={(k) => flyToNode(k)}
        onExpandSubgraph={(k) => void expandSubgraph(k, 2)}
        onMutated={refreshGraph}
      />
    </div>
  )
}
