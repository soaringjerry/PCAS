import { useMemo } from 'react'
import {
  COMMUNITY_PALETTE,
  computeBackboneEdges,
  computeLayout,
  edgePairKey,
  edgeUniqueKey,
  estimateTextWidth,
} from './layout'
import type {
  CommunityBadge,
  KnowledgeGraphData,
  KnowledgeGraphEdge,
  KnowledgePathData,
  KnowledgeSubgraphData,
  LabelSpec,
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
}: UseGraphLayoutInput) {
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
    const badges: CommunityBadge[] = []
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

  const visibleLabelMap = useMemo(() => {
    const placed: { x1: number; y1: number; x2: number; y2: number }[] = []
    const shown = new Map<string, LabelSpec>()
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

  return {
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
  }
}
