import type { ContextEvent } from './contextEvents'
import { rejected } from './contextTimeline'
import { boundTools, toolBranch, toolMemories } from './evidence'
import { isMemory } from './memoryMap'
import type { ReplayFrame } from './replayFrame'
import { retrievals } from './retrieval'
import type { ObserveReplayBundle as Bundle, ReplayNode } from './types'

export type RecordedRelation = {
  id: string
  from: string
  to: string
  atMs: number
  seq: number
  source: 'graph_hop' | 'plan_entity' | 'retrieval' | 'agent_probe' | 'jev_open'
}

function recordedSource(e: ContextEvent): RecordedRelation['source'] | undefined {
  if (e.actor === 'privacy_guard' || e.reason) return
  if (e.action === 'upgrade' && e.source === 'jev_open') return e.source
  if (e.action !== 'admit') return
  if (e.source === 'agent_probe' && e.toolIndex && e.round) return e.source
  if (e.source === 'graph_hop' || e.source === 'plan_entity' || e.source === 'retrieval') return e.source
}

// Directory and context observations describe dependencies. They do not
// restore an evicted working copy (ContextGateway.apply).
function activates(e: ContextEvent) {
  return (
    (e.action === 'admit' || e.action === 'upgrade') && e.source !== 'plan_entity' && e.source !== 'context_dependency'
  )
}

const pair = (from: string, to: string, source: RecordedRelation['source'], round?: number) =>
  JSON.stringify([from, to, source, round])
const cache = new WeakMap<Bundle, readonly RecordedRelation[]>()

function collect(b: Bundle) {
  if (!b.contextEvents?.length) return []
  const seen = new Set<string>()
  for (const { edge, route } of retrievals(b).values())
    if (route === 'hop') seen.add(pair(edge.from, edge.to, 'graph_hop'))
  for (const tool of boundTools(b).keys()) {
    for (const memory of toolMemories(b, tool)) {
      const parent = toolBranch(b, tool, memory)?.parent
      if (parent) seen.add(pair(parent.id, memory.id, 'agent_probe', Number(tool.attrs?.round)))
    }
  }

  // Self events are projected onto the diary lane, so check the original
  // ledger too. A redacted private placeholder cannot authorize a new path.
  const excluded = new Set<string>()
  const available = new Map<string, number>()
  for (const e of b.contextEvents) {
    if (e.source === 'self_leaf' || e.drawer === 'system_self' || e.role === 'self' || e.drawer === 'vault')
      excluded.add(e.memoryId)
    if (activates(e)) available.set(e.memoryId, Infinity)
  }
  const nodes = new Map<string, ReplayNode>()
  const times = new Map<number, number>()
  for (const n of b.nodes) {
    if (!isMemory(n) || !n.memoryId || n.memoryStatus !== 'visible' || excluded.has(n.memoryId)) continue
    if (n.drawer === 'private' && !n.ownerVisible) continue
    nodes.set(n.memoryId, n)
    for (const step of n.context ?? []) if (step.memoryId === n.memoryId) times.set(step.seq, step.atMs)
  }

  // Sequence, not the inventory number, identifies the parent's state when
  // the path was recorded. A later eviction does not erase an earlier visit.
  const links: RecordedRelation[] = []
  for (const event of b.contextEvents) {
    const { memoryId, parentId, seq } = event
    const time = times.get(seq)
    if (rejected(event)) available.set(memoryId, Infinity)
    if (time === undefined) continue
    if (activates(event) && available.get(memoryId) === Infinity) available.set(memoryId, time)
    if (!parentId || memoryId === parentId) continue
    const source = recordedSource(event)
    const from = nodes.get(parentId)
    const to = nodes.get(memoryId)
    if (!source || !from || !to || from.id === to.id) continue
    const key = pair(from.id, to.id, source, source === 'agent_probe' ? event.round : undefined)
    if (seen.has(key)) continue
    const atMs = Math.max(time, available.get(parentId) ?? 0, from.atMs, to.atMs)
    if (!Number.isFinite(atMs)) continue
    seen.add(key)
    links.push({ id: 'relation-' + seq, from: from.id, to: to.id, seq, source, atMs })
  }
  return links
}

/** Supplemental ancestry in a completed replay. IDs refer to canvas nodes.
 * Without a frame this returns the full layout, including later disclosures. */
export function recordedRelations(b: Bundle, frame?: ReplayFrame): readonly RecordedRelation[] {
  let links = cache.get(b)
  if (!links) {
    links = collect(b)
    cache.set(b, links)
  }
  if (!frame) return links
  return links.filter(
    (link) => link.atMs <= frame.cursorMs && frame.visibleNodes.has(link.from) && frame.visibleNodes.has(link.to),
  )
}
