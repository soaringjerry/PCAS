import { fitMap, frameNetwork, overlaps, graphNeighborhood, placeLabels, type MapSize } from './graphFocus'
import { useMemo } from 'react'
import {
  communityColor,
  computeBackboneEdges,
  computeLayout,
  estimateTextWidth,
  edgeUniqueKey,
  hasCommunityId,
} from './layout'
import type {
  CommunityBadge,
  KnowledgeGraphData,
  KnowledgeGraphEdge,
  KnowledgePathData,
  KnowledgeSubgraphData,
  PositionedNode,
} from './types'

interface UseGraphLayoutInput {
  data: KnowledgeGraphData | null
  subgraph: KnowledgeSubgraphData | null
  dragOverrides: Record<string, { x: number; y: number }>
  kindFilter: string
  hideOrphans: boolean
  collapseChildren: boolean
  showAllEdges: boolean
  selectedKey: string
  hoveredKey: string
  pathResult: KnowledgePathData | null
  search: string
  zoom: number
  size: MapSize
  twoHops: boolean
}

export function useGraphLayout({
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
}: UseGraphLayoutInput) {
  const activeNodesRaw = useMemo(() => {
    if (subgraph) return subgraph.nodes ?? []
    return data?.nodes ?? []
  }, [subgraph, data])

  const activeEdgesRaw = useMemo(() => {
    const edges = (subgraph ?? data)?.edges ?? []
    if (!pathResult?.found) return edges
    // A path can include links pruned from a dense overview.
    const included = new Set(edges.map(edgeUniqueKey))
    return edges.concat(pathResult.edges.filter(e => !included.has(edgeUniqueKey(e))))
  }, [subgraph, data, pathResult])

  const activeMaxWeight = useMemo(() => {
    if (subgraph) return Math.max(1, ...(subgraph.edges ?? []).map((e) => e.weight))
    return Math.max(1, data?.maxWeight ?? 1)
  }, [subgraph, data])

  const baseLayout = useMemo(() => {
    return computeLayout(activeNodesRaw, activeEdgesRaw, subgraph?.centerKey)
  }, [activeNodesRaw, activeEdgesRaw, subgraph?.centerKey])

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

  const allVisibleEdges = useMemo(() => {
    return activeEdgesRaw.filter((e) => visibleKeySet.has(e.source) && visibleKeySet.has(e.target))
  }, [activeEdgesRaw, visibleKeySet])

  const backboneEdges = useMemo(() => {
    return computeBackboneEdges(baseVisibleNodes, allVisibleEdges)
  }, [baseVisibleNodes, allVisibleEdges])

  const pathNodeKeys = useMemo(() => {
    const s = new Set<string>()
    if (!pathResult?.found) return s
    for (const n of pathResult.nodes) s.add(n.key)
    return s
  }, [pathResult])

  const pathEdgeKeys = useMemo(() => {
    const s = new Set<string>()
    if (!pathResult?.found) return s
    for (const e of pathResult.edges) s.add(edgeUniqueKey(e))
    return s
  }, [pathResult])

  const overview = useMemo(() => fitMap(baseLayout, size), [baseLayout, size])
  const fitted = useMemo(() => {
    if (pathNodeKeys.size) return frameNetwork(overview, pathNodeKeys, size)
    if (!selectedKey) return overview
    const local = graphNeighborhood(selectedKey, allVisibleEdges)
    return frameNetwork(overview, new Set([...local.near, ...(twoHops ? local.outer : [])]), size)
  }, [pathNodeKeys, selectedKey, overview, allVisibleEdges, size, twoHops])
  const positioned = useMemo(() => {
    return fitted.map((n) => {
      const ov = dragOverrides[n.key]
      return ov ? { ...n, x: ov.x, y: ov.y } : n
    })
  }, [fitted, dragOverrides])

  const nodeByKey = useMemo(() => {
    const m = new Map<string, PositionedNode>()
    for (const n of positioned) m.set(n.key, n)
    return m
  }, [positioned])

  const visibleNodes = useMemo(() => {
    return positioned.filter((n) => visibleKeySet.has(n.key))
  }, [positioned, visibleKeySet])

  const focusKey = [selectedKey, hoveredKey, subgraph?.centerKey].find(k => k && visibleKeySet.has(k)) ?? ''
  const { near: focusNeighbors, outer: secondNeighbors, secondEdges } = useMemo(
    () => graphNeighborhood(focusKey, allVisibleEdges), [focusKey, allVisibleEdges])
  const showSecond = Boolean(twoHops && (selectedKey || subgraph) && !pathResult?.found)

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
        if (e.source === focusKey || e.target === focusKey || (showSecond && secondEdges.has(edgeUniqueKey(e)))) push(e)
      }
    }
    if (pathResult?.found) {
      for (const e of allVisibleEdges) {
        if (pathEdgeKeys.has(edgeUniqueKey(e))) push(e)
      }
    }
    return out
  }, [showAllEdges, subgraph, allVisibleEdges, backboneEdges, focusKey, pathResult, pathEdgeKeys, showSecond, secondEdges])

  const visibleLabelMap = useMemo(
    () => placeLabels(visibleNodes, focusKey, hoveredKey, pathNodeKeys, focusNeighbors,
      showSecond ? secondNeighbors : new Set(), zoom, size),
    [visibleNodes, hoveredKey, focusKey, focusNeighbors, pathNodeKeys, zoom, size, showSecond, secondNeighbors],
  )

  const communityBadges = useMemo(() => {
    if (visibleNodes.length < 8) return []
    const groups = new Map<number, { name: string; xs: number[]; ys: number[] }>()
    for (const n of visibleNodes) {
      if (!hasCommunityId(n.communityId) || !n.communityName) continue
      const g = groups.get(n.communityId) ?? { name: n.communityName, xs: [], ys: [] }
      g.xs.push(n.x)
      g.ys.push(n.y)
      groups.set(n.communityId, g)
    }
    const badges: CommunityBadge[] = []
    const occupied = visibleNodes.flatMap(n => {
      const label = visibleLabelMap.get(n.key)
      const boxes = [{ x: n.x, y: n.y, w: n.r * 2 + 8, h: n.r * 2 + 8 }]
      if (label) boxes.push({ x: n.x + label.x, y: n.y + label.y, w: estimateTextWidth(label.text, label.fontSize) + 7, h: label.fontSize * 1.4 })
      return boxes
    })
    for (const [id, g] of groups.entries()) {
      if (g.xs.length < 3) continue
      const ax = g.xs.reduce((a, b) => a + b, 0) / g.xs.length
      const minY = Math.min(...g.ys)
      const w = estimateTextWidth(g.name, 12) + 8
      const point = [[0, -29], [0, -50], [-54, -30], [54, -30], [0, -70]]
        .map(([dx, dy]) => ({ x: ax + dx, y: minY + dy, w, h: 18 }))
        .find(b => b.x > w / 2 && b.x < size.width - w / 2 && b.y > 10 && !occupied.some(o => overlaps(b, o)))
      if (point) {
        occupied.push(point)
        badges.push({ id, name: g.name, x: point.x, y: point.y, color: communityColor(id) })
      }
    }
    return badges.slice(0, 7)
  }, [visibleNodes, size, visibleLabelMap])

  const hoveredNode = hoveredKey ? nodeByKey.get(hoveredKey) ?? null : null

  const searchHits = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return []
    return positioned.filter((n) => n.name.toLowerCase().includes(q))
      .sort((a, b) => Number(b.name.toLowerCase() === q) - Number(a.name.toLowerCase() === q))
      .slice(0, 8)
  }, [search, positioned])

  return {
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
    searchHits,
  }
}
