import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Compass, ListTodo, Radar } from 'lucide-react'
import { api } from '../../store/api'
import { OntologyCuratorModal } from '../OntologyCuratorModal'
import { GraphInsightsDrawer, type GraphInsight } from '../GraphInsightsDrawer'
import { GraphCanvas } from './GraphCanvas'
import { GraphNodeDossier } from './GraphNodeDossier'
import { GraphToolbar } from './GraphToolbar'
import { VB_H, VB_W } from './layout'
import { useGraphLayout } from './useGraphLayout'
import type {
  GlobalKnowledgeGraphProps,
  KnowledgeGraphData,
  KnowledgeGraphEdge,
  KnowledgePathData,
  KnowledgeSearchHit,
  KnowledgeSubgraphData,
  NodeDossier,
  PositionedNode,
} from './types'
import '../../styles/graph.css'

export function GlobalKnowledgeGraph({
  selectedKey,
  onSelectKey,
  onOpenRepoNode,
  onFilterInList,
  onOpenMemory,
}: GlobalKnowledgeGraphProps) {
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
  const [topLead, setTopLead] = useState<GraphInsight | null>(null)
  const [leadBusy, setLeadBusy] = useState(false)
  const [search, setSearch] = useState(() =>
    typeof window !== 'undefined' ? (new URLSearchParams(window.location.search).get('q') ?? '') : '',
  )
  const [remoteSearchState, setRemoteSearchState] = useState<{ q: string; items: KnowledgeSearchHit[] }>({ q: '', items: [] })
  const [hoveredKey, setHoveredKey] = useState<string>('')
  const [selectedEdge, setSelectedEdge] = useState<KnowledgeGraphEdge | null>(null)
  const [fullscreen, setFullscreen] = useState(false)
  const [zoom, setZoom] = useState(1)
  const [pan, setPan] = useState({ x: 0, y: 0 })
  const [dragOverrides, setDragOverrides] = useState<Record<string, { x: number; y: number }>>({})

  const [subgraph, setSubgraph] = useState<KnowledgeSubgraphData | null>(null)
  const [subgraphBusy, setSubgraphBusy] = useState(false)
  const [subgraphError, setSubgraphError] = useState('')

  const [pathBarOpen, setPathBarOpen] = useState(false)
  const [pathFromKey, setPathFromKey] = useState('')
  const [pathToKey, setPathToKey] = useState('')
  const [pathResult, setPathResult] = useState<KnowledgePathData | null>(null)
  const [pathBusy, setPathBusy] = useState(false)
  const [pathError, setPathError] = useState('')

  const [dossierState, setDossierState] = useState<{
    key: string
    tick: number
    data: NodeDossier | null
    error: string
  } | null>(null)
  const [layerFilter, setLayerFilter] = useState<'all' | 'semantic' | 'episodic' | 'reference'>('all')
  const [editOpen, setEditOpen] = useState(false)
  const [govBusy, setGovBusy] = useState(false)
  const [govMsg, setGovMsg] = useState('')
  const [parentTargetId, setParentTargetId] = useState('')
  const [mergeTargetId, setMergeTargetId] = useState('')
  const [nodeWeaving, setNodeWeaving] = useState(false)

  const stageRef = useRef<HTMLDivElement | null>(null)
  const svgRef = useRef<SVGSVGElement | null>(null)
  const zoomRef = useRef(zoom)
  const subgraphCtrlRef = useRef<AbortController | null>(null)
  const pathCtrlRef = useRef<AbortController | null>(null)
  const autoExpandedKeyRef = useRef('')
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
    zoomRef.current = zoom
  }, [zoom])

  useEffect(() => {
    const ctrl = new AbortController()
    const params = new URLSearchParams({ limit: String(limit) })
    if (includeSelf) params.set('includeSelf', '1')
    if (untilMonth) params.set('until', untilMonth)
    api<KnowledgeGraphData>(`/v1/workspace/knowledge/graph?${params.toString()}`, undefined, 'GET', { signal: ctrl.signal })
      .then((res) => {
        setData(res)
        setError('')
        setDragOverrides({})
        setLoading(false)
      })
      .catch((e: Error) => {
        if (e.name === 'AbortError') return
        setError(e.message)
        setLoading(false)
      })
    return () => ctrl.abort()
  }, [limit, includeSelf, untilMonth, reloadTick])

  useEffect(() => {
    const activeCount = data?.activeInsightCount ?? 0
    if (activeCount <= 0) return
    const ctrl = new AbortController()
    api<{ insights: GraphInsight[] }>('/v1/workspace/knowledge/insights?state=active', undefined, 'GET', { signal: ctrl.signal })
      .then((res) => {
        const first = (res.insights ?? [])[0] ?? null
        setTopLead(first)
      })
      .catch(() => {})
    return () => ctrl.abort()
  }, [data?.activeInsightCount, reloadTick])

  useEffect(() => {
    if (!selectedKey) return
    const ctrl = new AbortController()
    api<NodeDossier>(
      `/v1/workspace/knowledge/node?key=${encodeURIComponent(selectedKey)}&limit=30`,
      undefined,
      'GET',
      { signal: ctrl.signal },
    )
      .then((res) => {
        setDossierState({ key: selectedKey, tick: reloadTick, data: res, error: '' })
      })
      .catch((e: Error) => {
        if (e.name === 'AbortError') return
        setDossierState({ key: selectedKey, tick: reloadTick, data: null, error: e.message || '节点档案加载失败' })
      })
    return () => ctrl.abort()
  }, [selectedKey, reloadTick])

  useEffect(() => {
    const q = search.trim()
    if (!q) return
    const ctrl = new AbortController()
    const timer = window.setTimeout(() => {
      api<{ items: KnowledgeSearchHit[] }>(
        `/v1/workspace/knowledge/search?q=${encodeURIComponent(q)}&limit=10`,
        undefined,
        'GET',
        { signal: ctrl.signal },
      )
        .then((res) => setRemoteSearchState({ q, items: res.items ?? [] }))
        .catch(() => {})
    }, 180)
    return () => {
      window.clearTimeout(timer)
      ctrl.abort()
    }
  }, [search])

  useEffect(() => {
    if (!fullscreen) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setFullscreen(false)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [fullscreen])

  useEffect(() => {
    return () => {
      subgraphCtrlRef.current?.abort()
      pathCtrlRef.current?.abort()
    }
  }, [])

  const {
    activeNodesRaw,
    activeMaxWeight,
    nodeByKey,
    visibleNodes,
    visibleEdges,
    pathNodeKeys,
    pathEdgePairs,
    focusKey,
    focusNeighbors,
    communityBadges,
    visibleLabelMap,
    hoveredNode,
    searchHits: localSearchHits,
  } = useGraphLayout({
    data,
    subgraph,
    dragOverrides,
    kindFilter,
    hideOrphans,
    collapseChildren,
    showAllEdges,
    selectedKey,
    hoveredKey,
    pathResult,
    search,
    zoom,
  })

  const mergedSearchHits = useMemo<KnowledgeSearchHit[]>(() => {
    const q = search.trim()
    if (!q) return []
    const seen = new Set<string>()
    const out: KnowledgeSearchHit[] = []
    for (const n of localSearchHits) {
      seen.add(n.key)
      out.push({
        key: n.key,
        entityId: n.entityId ?? '',
        kind: n.kind,
        name: n.name,
        count: n.count,
        latestAt: n.latestAt,
        onCanvas: true,
      })
    }
    const remoteItems = remoteSearchState.q === q ? remoteSearchState.items : []
    for (const r of remoteItems) {
      if (seen.has(r.key)) continue
      seen.add(r.key)
      out.push({ ...r, onCanvas: nodeByKey.has(r.key) })
    }
    return out.slice(0, 10)
  }, [search, localSearchHits, remoteSearchState, nodeByKey])

  const expandSubgraph = useCallback(async (key: string, hops: 1 | 2 = 2, silent = false) => {
    subgraphCtrlRef.current?.abort()
    const ctrl = new AbortController()
    subgraphCtrlRef.current = ctrl
    setSubgraphBusy(true)
    if (!silent) setSubgraphError('')
    setSelectedEdge(null)
    try {
      const res = await api<KnowledgeSubgraphData>(
        `/v1/workspace/knowledge/subgraph?key=${encodeURIComponent(key)}&hops=${hops}&limit=60`,
        undefined,
        'GET',
        { signal: ctrl.signal },
      )
      setSubgraph(res)
      setKindFilter('all')
      setHideOrphans(false)
      setCollapseChildren(false)
      setDragOverrides({})
      setZoom(1)
      setPan({ x: 0, y: 0 })
      setLayerFilter('all')
      if (!silent) onSelectKey(key)
    } catch (e) {
      if ((e as Error).name === 'AbortError') return
      if (!silent) setSubgraphError((e as Error).message || '全库案板展开失败')
    } finally {
      if (subgraphCtrlRef.current === ctrl) setSubgraphBusy(false)
    }
  }, [onSelectKey])

  // Auto-expand off-canvas nodes selected from the Directory Tree when the overview is truncated.
  useEffect(() => {
    if (!selectedKey) {
      autoExpandedKeyRef.current = ''
      return
    }
    if (loading || !data || subgraphBusy) return
    if (nodeByKey.has(selectedKey)) return
    if (subgraph?.centerKey === selectedKey) return
    if (data.totalNodes <= data.nodes.length) return
    if (autoExpandedKeyRef.current === selectedKey) return
    autoExpandedKeyRef.current = selectedKey
    void expandSubgraph(selectedKey, 2, true)
  }, [selectedKey, loading, data, subgraphBusy, nodeByKey, subgraph?.centerKey, expandSubgraph])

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

  const getSvgScale = () => {
    const rect = svgRef.current?.getBoundingClientRect()
    if (!rect || rect.width === 0 || rect.height === 0) return 1
    return Math.max(VB_W / rect.width, VB_H / rect.height)
  }

  const exitSubgraph = () => {
    subgraphCtrlRef.current?.abort()
    setSubgraph(null)
    setSubgraphError('')
    setDragOverrides({})
    setZoom(1)
    setPan({ x: 0, y: 0 })
  }

  const runPathSearch = async (fromKey: string, toKey: string) => {
    if (!fromKey || !toKey || fromKey === toKey) return
    pathCtrlRef.current?.abort()
    const ctrl = new AbortController()
    pathCtrlRef.current = ctrl
    setPathBarOpen(true)
    setPathFromKey(fromKey)
    setPathToKey(toKey)
    setPathBusy(true)
    setPathError('')
    try {
      const res = await api<KnowledgePathData>(
        `/v1/workspace/knowledge/path?from=${encodeURIComponent(fromKey)}&to=${encodeURIComponent(toKey)}`,
        undefined,
        'GET',
        { signal: ctrl.signal },
      )
      setPathResult(res)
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
      if ((e as Error).name === 'AbortError') return
      setPathError((e as Error).message || '路径查询失败')
    } finally {
      if (pathCtrlRef.current === ctrl) setPathBusy(false)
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
      setLayerFilter('all')
      onSelectKey(key)
      setSearch('')
      return
    }
    setSearch('')
    void expandSubgraph(key, 2)
  }

  const resetCamera = () => {
    setZoom(1)
    setPan({ x: 0, y: 0 })
    setDragOverrides({})
  }

  const onCanvasPointerDown = (e: React.PointerEvent<SVGSVGElement>) => {
    if (
      (e.target as Element).closest('.gkg-node') ||
      (e.target as Element).closest('.gkg-edge-hit') ||
      (e.target as Element).closest('.gkg-edge-pill-g')
    ) {
      return
    }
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

  const onNodePointerDown = useCallback((e: React.PointerEvent<SVGGElement>, n: PositionedNode) => {
    e.stopPropagation()
    e.currentTarget.ownerSVGElement?.setPointerCapture(e.pointerId)
    const rect = svgRef.current?.getBoundingClientRect()
    const scale = !rect || rect.width === 0 || rect.height === 0 ? 1 : Math.max(VB_W / rect.width, VB_H / rect.height)
    panState.current = {
      mode: 'node',
      key: n.key,
      startX: e.clientX,
      startY: e.clientY,
      origX: n.x,
      origY: n.y,
      scale,
      moved: false,
    }
  }, [])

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
      }
    }
    panState.current = { mode: 'none', startX: 0, startY: 0, origX: 0, origY: 0, scale: 1, moved: false }
    try {
      e.currentTarget.releasePointerCapture(e.pointerId)
    } catch {
      // ignore
    }
  }

  const activeDossier = selectedKey && dossierState?.key === selectedKey ? dossierState.data : null
  const dossierLoading = Boolean(selectedKey) && (!dossierState || dossierState.key !== selectedKey || dossierState.tick !== reloadTick)
  const dossierError =
    selectedKey && dossierState?.key === selectedKey && dossierState.error
      ? { key: selectedKey, msg: dossierState.error }
      : null
  const visibleTopLead = (data?.activeInsightCount ?? 0) > 0 ? topLead : null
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

  const promoteTopLead = async () => {
    if (!visibleTopLead || visibleTopLead.actionItemId) return
    setLeadBusy(true)
    try {
      const res = await api<{ insight: GraphInsight }>(`/v1/workspace/knowledge/insights/${encodeURIComponent(visibleTopLead.id)}/act`, {}, 'POST')
      setTopLead((prev) => (prev ? { ...prev, actionItemId: res.insight?.actionItemId || 'created' } : prev))
      refreshGraph()
    } catch {
      setInsightsOpen(true)
    } finally {
      setLeadBusy(false)
    }
  }

  const runNodeWeave = async (key: string) => {
    setNodeWeaving(true)
    setGovMsg('')
    try {
      const res = await api<{ relationsSaved?: number; relationsAdded?: number; selectorsSynced?: number }>('/v1/workspace/knowledge/weave', {
        focusKey: key,
      })
      const rels = res.relationsSaved ?? res.relationsAdded ?? 0
      const sels = res.selectorsSynced ?? 0
      setGovMsg(`AI 编织完成：新增 ${rels} 条有向关系、同步 ${sels} 条硬标识`)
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
      <GraphToolbar
        data={data}
        subgraph={subgraph}
        activeNodesRaw={activeNodesRaw}
        search={search}
        searchHits={mergedSearchHits}
        kindFilter={kindFilter}
        limit={limit}
        showAllEdges={showAllEdges}
        includeSelf={includeSelf}
        collapseChildren={collapseChildren}
        hideOrphans={hideOrphans}
        pathBarOpen={pathBarOpen}
        pathFromKey={pathFromKey}
        pathToKey={pathToKey}
        pathResult={pathResult}
        pathBusy={pathBusy}
        pathError={pathError}
        onSearchChange={setSearch}
        onFlyToNode={flyToNode}
        onKindFilterChange={setKindFilter}
        onLimitChange={(n) => {
          setLoading(true)
          setLimit(n)
        }}
        onToggleShowAllEdges={() => setShowAllEdges((v) => !v)}
        onToggleIncludeSelf={() => setIncludeSelf((v) => !v)}
        onToggleCollapseChildren={() => setCollapseChildren((v) => !v)}
        onToggleHideOrphans={() => setHideOrphans((v) => !v)}
        onTogglePathBar={() => {
          setPathBarOpen((v) => !v)
          if (pathBarOpen) {
            setPathResult(null)
            setPathError('')
          }
        }}
        onPathFromChange={setPathFromKey}
        onPathToChange={setPathToKey}
        onRunPathSearch={(a, b) => void runPathSearch(a, b)}
        onClearPath={() => {
          setPathResult(null)
          setPathError('')
        }}
        onOpenInsights={() => setInsightsOpen(true)}
        onOpenCurator={() => setCuratorOpen(true)}
      />

      {visibleTopLead && !subgraph && (
        <div className="gkg-lead-strip" role="region" aria-label="首要侦探线索">
          <div className="gkg-lead-main">
            <span className="gkg-lead-badge">
              <Radar size={12} /> {visibleTopLead.kindLabel || '侦探线索'}
            </span>
            <strong className="gkg-lead-title">{visibleTopLead.title}</strong>
            <span className="gkg-lead-summary">{visibleTopLead.summary}</span>
          </div>
          <div className="gkg-lead-actions">
            {visibleTopLead.entityKey && (
              <button
                type="button"
                className="gkg-pill"
                onClick={() => void expandSubgraph(visibleTopLead.entityKey!, 2)}
              >
                <Compass size={12} /> 定位案板
              </button>
            )}
            {!visibleTopLead.actionItemId && (
              <button
                type="button"
                className="gkg-pill"
                disabled={leadBusy}
                onClick={() => void promoteTopLead()}
              >
                <ListTodo size={12} /> {leadBusy ? '创建中…' : '一键转待办'}
              </button>
            )}
            <button type="button" className="gkg-pill gkg-intel-btn" onClick={() => setInsightsOpen(true)}>
              全部洞察 ({data?.activeInsightCount ?? 1})
            </button>
          </div>
        </div>
      )}

      <div className="gkg-stage" ref={stageRef}>
        <GraphCanvas
          svgRef={svgRef}
          data={data}
          subgraph={subgraph}
          subgraphBusy={subgraphBusy}
          subgraphError={subgraphError}
          loading={loading}
          error={error}
          visibleNodes={visibleNodes}
          visibleEdges={visibleEdges}
          nodeByKey={nodeByKey}
          activeMaxWeight={activeMaxWeight}
          showAllEdges={showAllEdges}
          collapseChildren={collapseChildren}
          selectedKey={selectedKey}
          hoveredKey={hoveredKey}
          focusKey={focusKey}
          hoveredNode={hoveredNode}
          focusNeighbors={focusNeighbors}
          pathResult={pathResult}
          pathNodeKeys={pathNodeKeys}
          pathEdgePairs={pathEdgePairs}
          selectedEdge={selectedEdge}
          communityBadges={communityBadges}
          visibleLabelMap={visibleLabelMap}
          zoom={zoom}
          pan={pan}
          fullscreen={fullscreen}
          months={months}
          untilMonth={untilMonth}
          monthIndex={monthIndex}
          onExitSubgraph={exitSubgraph}
          onExpandSubgraph={(k, h) => void expandSubgraph(k, h)}
          onCanvasPointerDown={onCanvasPointerDown}
          onNodePointerDown={onNodePointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerUp}
          onHoverKey={setHoveredKey}
          onSelectEdge={setSelectedEdge}
          onFlyToNode={flyToNode}
          onRunPathSearch={(a, b) => void runPathSearch(a, b)}
          onOpenInsights={() => setInsightsOpen(true)}
          onOpenMemory={onOpenMemory}
          onMutated={refreshGraph}
          onZoomIn={() => setZoom((z) => Math.min(3.2, z * 1.22))}
          onZoomOut={() => setZoom((z) => Math.max(0.35, z * 0.82))}
          onResetCamera={resetCamera}
          onToggleFullscreen={() => setFullscreen((v) => !v)}
          onUntilMonthChange={setUntilMonth}
        />

        {selectedKey && (
          <GraphNodeDossier
            selectedKey={selectedKey}
            activeDossier={activeDossier}
            dossierLoading={dossierLoading}
            dossierError={dossierError}
            filteredDossierMemories={filteredDossierMemories}
            layerFilter={layerFilter}
            maxMonthCount={maxMonthCount}
            totalLayers={totalLayers}
            subgraphBusy={subgraphBusy}
            nodeWeaving={nodeWeaving}
            pathFromKey={pathFromKey}
            editOpen={editOpen}
            govBusy={govBusy}
            govMsg={govMsg}
            parentTargetId={parentTargetId}
            mergeTargetId={mergeTargetId}
            otherGraphEntities={otherGraphEntities}
            onClose={() => {
              onSelectKey('')
            }}
            onRetry={() => setReloadTick((n) => n + 1)}
            onExpandSubgraph={(k, h) => void expandSubgraph(k, h)}
            onRunNodeWeave={(k) => void runNodeWeave(k)}
            onStartOrRunPath={(k) => {
              setPathBarOpen(true)
              if (!pathFromKey || pathFromKey === k) {
                setPathFromKey(k)
              } else {
                void runPathSearch(pathFromKey, k)
              }
            }}
            onOpenRepoNode={onOpenRepoNode}
            onFilterInList={onFilterInList}
            onToggleEdit={() => {
              setEditOpen((v) => !v)
              setGovMsg('')
            }}
            onFlyToNode={flyToNode}
            onLayerFilterChange={setLayerFilter}
            onOpenMemory={onOpenMemory}
            onParentTargetChange={setParentTargetId}
            onMergeTargetChange={setMergeTargetId}
            onRunEntityAction={runEntityAction}
          />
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
        onOpenMemory={onOpenMemory}
        onMutated={refreshGraph}
      />
    </div>
  )
}
