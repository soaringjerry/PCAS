import { masked } from './contextEvents'
import { computeLayout, computeBackboneEdges, estimateTextWidth } from '../../graph/layout'
import { fitMap, type MapSize } from '../../graph/graphFocus'
import type { KnowledgeGraphNode, KnowledgeGraphEdge } from '../../graph/types'
import type { ObserveReplayBundle, ReplayNode } from './types'

export type ReplayGraph = { nodes: KnowledgeGraphNode[]; edges: KnowledgeGraphEdge[] }
type Pin = {
  id: string
  x: number
  y: number
  radius: number
  node?: ReplayNode
  context?: KnowledgeGraphNode
  match?: 'entity' | 'evidence'
  caption?: string
}
type Link = { from: Pin; to: Pin; proof?: string }
export type MapScene = { points: Pin[]; lines: Link[]; idleCount: number; unmatched: number; omitted: number }

export function isMemory(n: ReplayNode) {
  return n.stage === 'expand' && n.lane === 'main' && !masked(n)
}

function graphIndex(graph: ReplayGraph | null) {
  const entries = (graph?.nodes ?? []).filter((n) => n.key && n.name && !n.hidden)
  const keys = new Set(entries.map((n) => n.key))
  const edges = (graph?.edges ?? []).filter((e) => keys.has(e.source) && keys.has(e.target) && e.source !== e.target)
  const sources = new Map<string, KnowledgeGraphEdge | null>()
  for (const e of edges) {
    const ids = [
      ...(e.evidenceClaimIds ?? []).map((id) => 'claim:' + id),
      ...(e.evidenceSourceIds ?? []).map((id) => 'source:' + id),
    ]
    for (const key of new Set(ids)) sources.set(key, sources.has(key) ? null : e)
  }

  return { entries, edges, keys, sources }
}

export function matchLabel(n: ReplayNode, graph: ReplayGraph | null) {
  if (!isMemory(n)) return ''
  const { keys, sources } = graphIndex(graph)
  if (n.graphKey && keys.has(n.graphKey)) return '实体匹配'
  if (n.graphKey && sources.get(n.graphKey)) return '关系证据匹配'
  return '本次引用，星图未定位'
}

/** Position the current graph once per call. A memory cited on an edge is a
 * point on that edge, never permission to mark either endpoint as recalled. */
export function memoryScene(bundle: ObserveReplayBundle, graph: ReplayGraph | null, size: MapSize): MapScene {
  const { width: w, height: h } = size
  const { entries, edges, keys, sources } = graphIndex(graph)
  const memories = bundle.nodes.filter(isMemory)
  const visible = memories
  const byKey = new Map<string, Pin>()
  const positions = fitMap(computeLayout(entries, edges), size)
  for (const n of positions) byKey.set(n.key, { id: n.key, context: n, x: n.x, y: n.y, radius: Math.max(2.3, n.r * 0.57) })
  const evidence = new Map<KnowledgeGraphEdge, Pin[]>()
  const pins: Pin[] = []
  const cx = w * 0.5,
    cy = h * 0.46
  const distanceX = Math.min(w * 0.24, 250),
    distanceY = Math.min(h * 0.31, 156)
  const free = visible.filter((n) => !n.graphKey || (!keys.has(n.graphKey) && !sources.get(n.graphKey)))
  let i = 0
  for (const n of visible) {
    const entry = n.graphKey ? byKey.get(n.graphKey) : undefined
    const edge = n.graphKey ? sources.get(n.graphKey) : undefined
    if (entry && !entry.node) {
      entry.match = 'entity'
      entry.node = n
      entry.radius = 7
      pins.push(entry)
    } else if (edge) {
      const a = byKey.get(edge.source)!,
        b = byKey.get(edge.target)!
      const pin: Pin = { id: n.id, node: n, match: 'evidence', x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, radius: 6.5 }
      const hits = evidence.get(edge) ?? []
      hits.push(pin)
      evidence.set(edge, hits)
      pins.push(pin)
    } else {
      // Standalone citations have no graph identity. They have no topology edges.
      const count = Math.max(1, free.length)
      const angle = -0.74 * Math.PI + i * ((Math.PI * 2) / count)
      const radius = count === 1 ? 0 : 1 + (i % 2) * 0.21
      pins.push({
        id: n.id,
        node: n,
        x: cx + distanceX * radius * Math.cos(angle),
        y: cy + distanceY * radius * Math.sin(angle),
        radius: 7,
      })
      i++
    }
  }
  const idle = [...byKey.values()].filter((n) => !n.node)
  const points = [...pins, ...idle]
  const lines: Link[] = []
  const backbone = new Set(computeBackboneEdges(entries, edges))
  for (const e of edges) {
    const attached = evidence.get(e)
    if (!attached && !backbone.has(e)) continue
    const a = byKey.get(e.source)!,
      b = byKey.get(e.target)!
    if (attached) {
      for (const [index, pin] of attached.entries()) {
        // Several distinct pieces of evidence can share the same edge.

        const u = (index + 1) / (attached.length + 1)
        pin.x = a.x + (b.x - a.x) * u
        pin.y = a.y + (b.y - a.y) * u
        lines.push({ from: a, to: pin, proof: pin.node?.id }, { from: pin, to: b, proof: pin.node?.id })
      }
    } else lines.push({ from: a, to: b })
  }

  return {
    points,
    lines,
    idleCount: idle.length,
    unmatched: pins.filter((n) => !n.match).length,
    omitted: memories.length - visible.length,
  }
}

export function truncateName(s: string, limit: number, font = 14) {
  if (estimateTextWidth(s, font) <= limit) return s
  let result = ''
  for (const ch of s) {
    if (estimateTextWidth(result + ch + '…', font) > limit) break
    result += ch
  }
  return result + '…'
}
