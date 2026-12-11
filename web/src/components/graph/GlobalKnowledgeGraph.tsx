import { useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../../store/api'
import { OntologyCuratorModal } from '../OntologyCuratorModal'
import { GraphInsightsDrawer } from '../GraphInsightsDrawer'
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
  const [search, setSearch] = useState('')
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

  const [dossier, setDossier] = useState<NodeDossier | null>(null)
  const [dossierLoading, setDossierLoading] = useState(false)
  const [dossierError, setDossierError] = useState<{ key: string; msg: string } | null>(null)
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
    searchHits,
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
    setSearch('')
    void expandSubgraph(key, 2)
  }

  const resetCamera = () => {
    setZoom(1)
    setPan({ x: 0, y: 0 })
    setDragOverrides({})
  }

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
      <GraphToolbar
        data={data}
        subgraph={subgraph}
        activeNodesRaw={activeNodesRaw}
        search={search}
        searchHits={searchHits}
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
              setDossier(null)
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
        onMutated={refreshGraph}
      />
    </div>
  )
}
