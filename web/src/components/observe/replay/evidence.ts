import { masked } from './contextEvents'
import { toolContext } from './signal'
import type { ReplayFrame } from './replayFrame'
import type { ObserveReplayBundle as Bundle, ReplayNode } from './types'

export function usable(n: ReplayNode) {
  return n.lane === 'main' && !masked(n)
}

// A repeated tool name cannot identify a dispatch. Use the recorded one-based
// index, then the canonical node ID used by older recordings.
export function toolIndex(n: ReplayNode, round: number) {
  const key = n.id.match(/^tool-(\d+)-(\d+)$/)
  const index = n.attrs?.toolIndex ?? (key && Number(key[1]) === round ? Number(key[2]) : undefined)
  return typeof index === 'number' && Number.isSafeInteger(index) && index > 0 ? index : undefined
}

const bindingCache = new WeakMap<Bundle, Map<ReplayNode, string[]>>()
export function boundTools(b: Bundle) {
  const hit = bindingCache.get(b)
  if (hit) return hit
  const bindings = new Map<ReplayNode, string[]>()
  for (const r of b.rounds ?? []) {
    if (b.rounds?.some((other) => r !== other && r.round === other.round)) continue
    const tools = b.nodes.filter((n) => n.kind === 'tool' && n.stage === 'rounds' && n.attrs?.round === r.round)
    const slots = new Map<number, ReplayNode | null>()
    for (const n of tools) {
      const index =
        toolIndex(n, r.round) ?? (tools.length === 1 && r.tools.length === 1 && n.attrs?.toolIndex === undefined ? 1 : 0)
      if (index) slots.set(index, slots.has(index) ? null : n)
    }
    for (const [index, tool] of slots) {
      const ids = r.tools[index - 1]?.memoryIds
      if (tool && usable(tool) && ids) bindings.set(tool, ids)
    }
  }
  bindingCache.set(b, bindings)
  return bindings
}

const cache = new WeakMap<Bundle, Map<string, ReplayNode[]>>()
function evidence(b: Bundle) {
  const known = cache.get(b)
  if (known) return known
  const refs = new Map(
    b.nodes.filter((n) => n.memoryId && n.memoryStatus === 'visible' && usable(n)).map((n) => [n.memoryId, n]),
  )
  const links = new Map<string, ReplayNode[]>()
  for (const [tool, ids] of boundTools(b)) {
    links.set(
      tool.id,
      ids.flatMap((id) => refs.get(id) ?? []),
    )
  }
  cache.set(b, links)
  return links
}

function shown(n: ReplayNode, frame?: ReplayFrame) {
  return usable(n) && (!frame || frame.visibleNodes.has(n.id))
}

export function toolMemories(b: Bundle, tool: ReplayNode, frame?: ReplayFrame) {
  if (tool.kind !== 'tool' || !shown(tool, frame)) return []
  return (evidence(b).get(tool.id) ?? []).filter((n) => shown(n, frame))
}

// Keep the local branch inside its dispatch. A reused memory keeps its
// independent first-discovery link from the main request.
export function toolBranch(b: Bundle, tool: ReplayNode, memory: ReplayNode, frame?: ReplayFrame) {
  if (!memory.memoryId) return
  const link = toolContext(tool, b).tool?.memoryLinks?.find((l) => l.to === memory.memoryId)
  if (!link) return
  const hits = toolMemories(b, tool, frame)
  if (!hits.includes(memory)) return
  if (link.via === 'vector') return { via: 'vector' as const, parent: undefined }
  const parent = hits.find((m) => m.memoryId === link.from)
  if (parent && parent !== memory) return { via: 'hop' as const, parent }
}

export function roundMemories(b: Bundle, round: number, frame?: ReplayFrame) {
  const tools = b.nodes.filter((n) => n.kind === 'tool' && n.attrs?.round === round)
  return [...new Set(tools.flatMap((n) => toolMemories(b, n, frame)))]
}

export function memoryTools(b: Bundle, memory: ReplayNode, frame?: ReplayFrame) {
  if (!shown(memory, frame)) return []
  const links = evidence(b)
  return b.nodes.filter((n) => n.kind === 'tool' && shown(n, frame) && links.get(n.id)?.some((m) => m.id === memory.id))
}

/** Output bytes, hits and the presence of a later turn do not prove delivery. */
export function toolReturns(b: Bundle, tool: ReplayNode, frame?: ReplayFrame) {
  if (tool.kind !== 'tool' || !shown(tool, frame)) return []
  const destination = new Set(
    b.edges
      .filter(
        (e) =>
          e.from === tool.id &&
          e.via === 'append' &&
          e.basis === 'recorded' &&
          !e.blocked &&
          (!frame || frame.visibleEdges.has(e.id)),
      )
      .map((e) => e.to),
  )
  return b.nodes.filter((n) => n.kind === 'round' && destination.has(n.id) && shown(n, frame))
}
