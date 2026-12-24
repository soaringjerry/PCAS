import { cacheBands, segmentsFromSizes } from '../cache/types'
import {
  REPLAY_STAGES,
  type JevVerdict,
  type ObserveReplayBundle,
  type ReplayEdge,
  type ReplayEvent,
  type ReplaySelfNote,
  type ReplayStage,
  type ReplayStageKey,
} from './types'

/** Time-sorted indexes of one bundle, computed once and reused for every frame. */
export interface PreparedReplay {
  durationMs: number
  nodeTimes: number[]
  nodeIds: string[]
  edgeTimes: number[]
  edges: ReplayEdge[]
  eventTimes: number[]
  events: ReplayEvent[]
  /** Distinct instants the step buttons move between. */
  stops: number[]
  stages: ReplayStage[]
  sieveStartMs: number
  decisionTimes: Map<string, number>
  jev: Map<string, JevVerdict>
}

export interface ReplayFrame {
  cursorMs: number
  durationMs: number
  stage: ReplayStageKey
  stageIndex: number
  visibleNodes: Set<string>
  visibleEdges: Set<string>
  /** Edges whose packet is still travelling at this instant. */
  liveEdges: Set<string>
  blocked: ReplayEdge[]
  event: ReplayEvent | null
  eventIndex: number
  jev: Map<string, JevVerdict>
  selfNotes: ReplaySelfNote[]
}

export const PULSE_WINDOW_MS = 900

/** Number of entries in a sorted array that are <= x (binary search). */
export function countAtOrBefore(sorted: number[], x: number): number {
  let lo = 0
  let hi = sorted.length
  while (lo < hi) {
    const mid = (lo + hi) >>> 1
    if (sorted[mid] <= x) lo = mid + 1
    else hi = mid
  }
  return lo
}

const cache = new WeakMap<ObserveReplayBundle, PreparedReplay>()

export function prepareReplay(bundle: ObserveReplayBundle): PreparedReplay {
  const hit = cache.get(bundle)
  if (hit) return hit
  const nodes = [...bundle.nodes].sort((a, b) => a.atMs - b.atMs || a.id.localeCompare(b.id))
  const edges = [...bundle.edges].sort((a, b) => a.atMs - b.atMs || a.id.localeCompare(b.id))
  const events = [...bundle.events].sort((a, b) => a.atMs - b.atMs)
  const durationMs = Math.max(
    1,
    bundle.summary.durationMs,
    ...bundle.stages.map((s) => s.endMs),
    ...events.map((e) => e.atMs),
    ...nodes.map((n) => n.atMs),
    ...edges.map((e) => e.atMs),
  )
  const stopSource =
    events.length > 0 ? events.map((e) => e.atMs) : [...nodes.map((n) => n.atMs), ...edges.map((e) => e.atMs)]
  const stops = [...new Set([0, ...stopSource, durationMs])].sort((a, b) => a - b)
  const jev = new Map<string, JevVerdict>()
  for (const n of bundle.nodes) if (n.jev) jev.set(n.id, n.jev)
  for (const d of bundle.jevDecisions) jev.set(d.nodeId, d.verdict)
  const sieve = bundle.stages.find((s) => s.key === 'sieve')
  const prepared: PreparedReplay = {
    durationMs,
    nodeTimes: nodes.map((n) => n.atMs),
    nodeIds: nodes.map((n) => n.id),
    edgeTimes: edges.map((e) => e.atMs),
    edges,
    eventTimes: events.map((e) => e.atMs),
    events,
    stops,
    stages: bundle.stages,
    sieveStartMs: sieve ? sieve.startMs : 0,
    decisionTimes: new Map(events.filter((e) => e.type === 'sieve' && e.nodeId).map((e) => [e.nodeId!, e.atMs])),
    jev,
  }
  cache.set(bundle, prepared)
  return prepared
}

export function stageIndexAt(stages: ReplayStage[], cursorMs: number): number {
  let idx = 0
  stages.forEach((s, i) => {
    if (s.startMs <= cursorMs) idx = i
  })
  return idx
}

/** Pure frame derivation: everything visible at `cursorMs`. */
export function deriveFrame(bundle: ObserveReplayBundle, cursorMs: number): ReplayFrame {
  const p = prepareReplay(bundle)
  const t = Math.min(Math.max(0, cursorMs), p.durationMs)
  const nodeCount = countAtOrBefore(p.nodeTimes, t)
  const edgeCount = countAtOrBefore(p.edgeTimes, t)
  const visibleNodes = new Set(p.nodeIds.slice(0, nodeCount))
  const visibleEdges = new Set<string>()
  const liveEdges = new Set<string>()
  const blocked: ReplayEdge[] = []
  for (let i = 0; i < edgeCount; i++) {
    const e = p.edges[i]
    if (!visibleNodes.has(e.from)) continue
    visibleEdges.add(e.id)
    if (t - e.atMs < PULSE_WINDOW_MS) liveEdges.add(e.id)
    if (e.blocked) blocked.push(e)
  }
  const eventIndex = countAtOrBefore(p.eventTimes, t) - 1
  const stageIndex = stageIndexAt(p.stages, t)
  const stage = p.stages[stageIndex]?.key ?? REPLAY_STAGES[0]
  const jev =
    t >= p.sieveStartMs
      ? new Map([...p.jev].filter(([id]) => visibleNodes.has(id) && t >= (p.decisionTimes.get(id) ?? 0)))
      : new Map<string, JevVerdict>()
  return {
    cursorMs: t,
    durationMs: p.durationMs,
    stage,
    stageIndex,
    visibleNodes,
    visibleEdges,
    liveEdges,
    blocked,
    event: eventIndex >= 0 ? p.events[eventIndex] : null,
    eventIndex,
    jev,
    selfNotes: bundle.selfNotes.filter((n) => n.atMs <= t),
  }
}

export function formatReplayMs(ms: number): string {
  return `${(ms / 1000).toFixed(ms < 10000 ? 2 : 1)}s`
}

/** Older recordings represent the assembled prompt with a single node.
 * Expose its measured parts for inspection without changing the exported graph. */
export function withAssemblyBands(bundle: ObserveReplayBundle): ObserveReplayBundle {
  const assembly = bundle.nodes.filter((n) => n.stage === 'assemble')
  const prompt = assembly[0]
  if (
    assembly.length !== 1 ||
    prompt.kind !== 'prompt' ||
    prompt.lane !== 'main' ||
    prompt.drawer === 'vault' ||
    prompt.drawer === 'private'
  )
    return bundle
  const segments = bundle.assembly?.segments.length
    ? segmentsFromSizes(bundle.assembly.segments)
    : (bundle.cacheXRay?.segments.current ?? [])
  const bands = cacheBands(segments)
  if (!bands.length) return bundle
  const nodes = [...bundle.nodes]
  const edges = [...bundle.edges]
  for (const band of bands) {
    const id = `${prompt.id}/${band.bp}/${band.startByte}`
    if (nodes.some((n) => n.id === id) || edges.some((e) => e.id === id)) continue
    nodes.push({
      id,
      kind: 'segment',
      label: band.label,
      stage: 'assemble',
      lane: 'main',
      atMs: prompt.atMs,
      attrs: { bytes: band.endByte - band.startByte },
    })
    edges.push({ id, from: prompt.id, to: id, kind: 'assemble', basis: 'logical', stage: 'assemble', atMs: prompt.atMs })
  }
  return { ...bundle, nodes, edges }
}
