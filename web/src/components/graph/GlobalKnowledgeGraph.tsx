import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Compass, ListTodo, Radar } from 'lucide-react'
import { api } from '../../store/api'
import { OntologyCuratorModal } from '../OntologyCuratorModal'
import { GraphInsightsDrawer, type GraphInsight } from '../GraphInsightsDrawer'
import { GraphCanvas } from './GraphCanvas'
import { GraphNodeDossier } from './GraphNodeDossier'
import { GraphToolbar } from './GraphToolbar'
import { useGraphTheme } from './useGraphTheme'
import { useMapCamera } from './useMapCamera'
import { useGraphLayout } from './useGraphLayout'
import type {
  GlobalKnowledgeGraphProps,
  KnowledgeGraphData,
  KnowledgeGraphEdge,
  KnowledgePathData,
  KnowledgeSearchHit,
  KnowledgeSubgraphData,
  NodeDossier,
} from './types'
import '../../styles/graph.css'
import '../../styles/graph/focus.css'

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
  const [params] = useState(() => new URLSearchParams(window.location.search))
  const replayUsageId = params.get('replayUsageId') || ''
  const returnToReplay = replayUsageId && /^[a-zA-Z0-9_-]+$/.test(replayUsageId)
    ? '/observe/trace/' + encodeURIComponent(replayUsageId) + '?tab=replay' : ''
  const [typedSearch, setSearch] = useState<string | null>(null)
  const search = typedSearch ?? (selectedKey ? '' : params.get('q') ?? '')
  const initialLookup = useRef(false)
  const [remoteSearchState, setRemoteSearchState] = useState<{ q: string; items: KnowledgeSearchHit[] }>({ q: '', items: [] })
  const [hoveredKey, setHoveredKey] = useState<string>('')
  const [selectedEdge, setSelectedEdge] = useState<KnowledgeGraphEdge | null>(null)
  const [fullscreen, setFullscreen] = useState(false)
  const theme = useGraphTheme()
  const [twoHops, setTwoHops] = useState(true)
  const { plotRef, size, zoom, offset, resetCamera, zoomBy, nudge, dragOverrides, setDragOverrides,
    onCanvasPointerDown, onNodePointerDown, onPointerMove, finishPointer } = useMapCamera()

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

  const svgRef = useRef<SVGSVGElement | null>(null)
  const subgraphCtrlRef = useRef<AbortController | null>(null)
  const pathCtrlRef = useRef<AbortController | null>(null)
  const autoExpandedKeyRef = useRef('')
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
  }, [limit, includeSelf, untilMonth, reloadTick, setDragOverrides])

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
        .catch(() => { if (!ctrl.signal.aborted) setRemoteSearchState({ q, items: [] }) })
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
    pathEdgeKeys,
    focusKey,
    focusNeighbors,
    secondNeighbors,
    showSecond,
    secondEdges,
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
    size,
    twoHops,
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
    const normalized = q.toLowerCase()
    return out.sort((a, b) => Number(b.name.toLowerCase() === normalized) - Number(a.name.toLowerCase() === normalized)).slice(0, 10)
  }, [search, localSearchHits, remoteSearchState, nodeByKey])

  // The replay carries a display label, not an entity ID. Ambiguous matches stay in the picker.
  useEffect(() => {
    if (initialLookup.current || !returnToReplay || selectedKey || typedSearch !== null || !search || loading) return
    if (remoteSearchState.q !== search.trim()) return
    initialLookup.current = true
    const exact = mergedSearchHits.filter(n => n.name.toLowerCase() === search.trim().toLowerCase())
    if (exact.length === 1) onSelectKey(exact[0].key)
  }, [loading, returnToReplay, selectedKey, typedSearch, search, remoteSearchState.q, mergedSearchHits, onSelectKey])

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
      resetCamera()
      setTwoHops(hops === 2)
      setLayerFilter('all')
      if (!silent) onSelectKey(key)
    } catch (e) {
      if ((e as Error).name === 'AbortError') return
      if (!silent) setSubgraphError((e as Error).message || '全库案板展开失败')
    } finally {
      if (subgraphCtrlRef.current === ctrl) setSubgraphBusy(false)
    }
  }, [onSelectKey, resetCamera])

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

  const exitSubgraph = () => {
    subgraphCtrlRef.current?.abort()
    setSubgraph(null)
    setSubgraphError('')
    resetCamera()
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
      resetCamera()
      setKindFilter('all')
      setHideOrphans(false)
      setCollapseChildren(false)
      setPathResult(res)
      if (res.nodes.length > 0 && res.nodes.some((n) => !nodeByKey.has(n.key))) {
        setSubgraph({
          centerKey: fromKey,
          centerName: `${res.nodes[0]?.name ?? fromKey} ↔ ${res.nodes[res.nodes.length - 1]?.name ?? toKey}`,
          hops: Math.min(2, Math.max(1, res.hops || 1)),
          nodes: res.nodes,
          edges: res.edges,
        })
        resetCamera()
      }
    } catch (e) {
      if ((e as Error).name === 'AbortError') return
      setPathError((e as Error).message || '路径查询失败')
    } finally {
      if (pathCtrlRef.current === ctrl) setPathBusy(false)
    }
  }

  const flyToNode = (key: string) => {
    resetCamera()
    setSelectedEdge(null)
    setSearch('')
    setHoveredKey('')
    setEditOpen(false)
    setGovMsg('')
    if (!nodeByKey.has(key)) {
      void expandSubgraph(key, 2)
      return
    }
    if (!visibleNodes.some(n => n.key === key)) {
      setKindFilter('all')
      setHideOrphans(false)
      setCollapseChildren(false)
    }
    setLayerFilter('all')
    onSelectKey(key)
  }

  const closeDossier = () => {
    onSelectKey('')
    setSearch('')
    setHoveredKey('')
    setEditOpen(false)
    setGovMsg('')
    resetCamera()
  }

  const onPointerUp = (e: React.PointerEvent<SVGSVGElement>) => {
    const key = finishPointer(e)
    if (key === undefined) return
    if (key) flyToNode(key)
    else if (selectedEdge) setSelectedEdge(null)
    else if (selectedKey) closeDossier()
  }

  const pan = {
    x: size.width / 2 * (1 - zoom) + offset.x,
    y: size.height / 2 * (1 - zoom) + offset.y,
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
    <div data-theme={theme.dark ? 'dark' : 'light'} className={`gkg-shell${fullscreen ? ' fullscreen' : ''}`}>
      <GraphToolbar
        returnToReplay={returnToReplay}
        searchReady={remoteSearchState.q === search.trim()}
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
        onKindFilterChange={(kind) => {
          if (selectedKey && kind !== 'all' && nodeByKey.get(selectedKey)?.kind !== kind) closeDossier()
          setSelectedEdge(null)
          setPathResult(null)
          setKindFilter(kind)
        }}
        onLimitChange={(n) => {
          if (limit === n) return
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

      <div className="gkg-stage" data-stage={theme.dark ? 'dark' : 'light'} data-inspecting={Boolean(selectedKey)}>
        <GraphCanvas
          svgRef={svgRef}
          plotRef={plotRef}
          size={size}
          onNudge={nudge}
          secondNeighbors={secondNeighbors}
          showSecond={showSecond}
          secondEdges={secondEdges}
          onToggleTwoHops={() => { resetCamera(); setTwoHops(v => !v) }}
          onClearSelection={closeDossier}
          darkStage={theme.dark}
          onToggleDarkStage={theme.toggle}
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
          pathEdgeKeys={pathEdgeKeys}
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
          onZoomIn={() => zoomBy(1.22)}
          onZoomOut={() => zoomBy(1 / 1.22)}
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
            onClose={closeDossier}
            returnToReplay={returnToReplay}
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
