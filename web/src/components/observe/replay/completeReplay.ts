import { masked } from './contextEvents'
import { toolContext } from './signal'
import { contextInventory, applyContextTimeline } from './contextTimeline'
import { boundTools } from './evidence'
import { restoredRounds } from './restoredRounds'
import type {
  ObserveReplayBundle,
  ReplayEdge,
  ReplayEvent,
  ReplayJevDecision,
  ReplayMemoryDetail,
  ReplayNode,
  ReplayStage,
} from './types'

const aliasPattern = /^[MS]\d+$/
const publicNode = (n: ReplayNode) => n.lane === 'main' && !masked(n)

// Place logical events inside the existing chapter. Preserve fractional offsets
// when a short chapter contains more events than milliseconds.
function slot(stage: ReplayStage, index: number, count: number, after = stage.startMs) {
  const last = Math.max(stage.startMs, stage.endMs - 1)
  const first = Math.min(last, Math.max(stage.startMs, after))
  return first + ((last - first) * (index + 1)) / (count + 1)
}

function placeholder(d: ReplayMemoryDetail) {
  const prefix = d.alias ? d.alias + ' · ' : ''
  return prefix + (d.status === 'unlinked' ? '候选未关联' : '记忆不可用')
}

/**
 * Build a rendering projection. Never use this as the export source. Inventory
 * identities, inspected previews and interpolated times belong to this view.
 * Only the owner inventory may bind a reference. Text similarity is not evidence.
 */
export function completeReplay(b: ObserveReplayBundle): ObserveReplayBundle {
  const expand = b.stages.find((s) => s.key === 'expand')
  const sieve = b.stages.find((s) => s.key === 'sieve' && s.status !== 'skipped')
  const assemble = b.stages.find((s) => s.key === 'assemble' && s.status !== 'skipped')
  const nodes = b.nodes.map((n) => ({ ...n }))
  const edges = b.edges.map((e) => ({ ...e }))
  const events = b.events.map((e) => ({ ...e }))
  const decisions = b.jevDecisions.map((d) => ({ ...d }))
  const byId = new Map(nodes.map((n) => [n.id, n]))
  const byDecision = new Map(decisions.map((d) => [d.nodeId, d]))
  const edgeIds = new Set(edges.map((e) => e.id))
  const linked = new Set(edges.map((e) => JSON.stringify([e.from, e.to])))
  const inventory = contextInventory(b)
  for (const d of inventory) {
    if (d.drawer !== 'private' || d.status !== 'visible' || !d.nodeId) continue
    const n = byId.get(d.nodeId)
    if (n && n.drawer !== 'vault') {
      n.drawer = 'private'
      n.ownerVisible = !!d.detailKey
      n.privatePlaceholder = !d.detailKey
      delete n.graphKey
    }
  }
  const hidden = new Set(nodes.filter((n) => !publicNode(n)).map((n) => n.id))
  for (const e of edges) if (e.blocked && e.blocked.reason !== 'self_terminal') hidden.add(e.to)
  for (const p of b.privacyBlocks) if (p.nodeId && p.reason !== 'self_terminal') hidden.add(p.nodeId)
  const safeMemory = (id: string | undefined) => {
    const n = id && !hidden.has(id) ? byId.get(id) : undefined
    return n?.stage === 'expand' ? n : undefined
  }

  const refs = new Map<string, ReplayNode>()
  const candidates = new Map<string, ReplayNode>()
  const added = new Set<string>()
  const deferred = new Set<string>()
  const add = (n: ReplayNode) => {
    byId.set(n.id, n)
    added.add(n.id)
    nodes.push(n)
  }
  const signal = (stage: ReplayStage, type: string, atMs: number, label: string, nodeId?: string, edgeId?: string) => {
    const event: ReplayEvent = { stage: stage.key, type, atMs, label, logicalOrder: true }
    if (nodeId) event.nodeId = nodeId
    if (edgeId) event.edgeId = edgeId
    events.push(event)
  }
  const connect = (stage: ReplayStage, from: ReplayNode, to: ReplayNode, via: ReplayEdge['via'], atMs: number) => {
    if (!via || from === to || hidden.has(from.id) || hidden.has(to.id)) return
    const id = 'detail-' + from.id + '-' + to.id
    const pair = JSON.stringify([from.id, to.id])
    if (edgeIds.has(id) || linked.has(pair)) return
    edgeIds.add(id)
    linked.add(pair)
    edges.push({
      id,
      from: from.id,
      to: to.id,
      kind: via,
      via,
      stage: stage.key,
      basis: 'recorded',
      atMs,
      logicalOrder: true,
    })
    signal(stage, 'edge_run', atMs, '记录的关联', undefined, id)
    return id
  }

  // The first ten refs already have graph positions, timings and owner keys.
  // A verified candidate may also be a retrieved ref. Only an unlinked review
  // or missing candidate has to wait until screening.
  for (const d of inventory) {
    if (d.status === 'hidden' || d.drawer === 'vault' || d.source === 'tool' || (d.alias && hidden.has(d.alias)))
      continue
    const existing = safeMemory(d.nodeId)
    if (d.nodeId && !existing) continue
    const late = d.status === 'unlinked' || (!existing && d.status === 'unavailable' && d.source === 'candidate')
    const phase = late ? sieve : expand
    if (!phase || (!existing && byId.has(d.id))) continue
    const node: ReplayNode = existing ?? {
      id: d.id,
      kind: d.kind ?? 'memory',
      label: d.label || d.alias || '召回条目',
      stage: 'expand',
      lane: 'main',
      atMs: phase.startMs,
      logicalOrder: true,
    }
    if (d.drawer === 'private') {
      node.ownerVisible = !!d.detailKey
      node.privatePlaceholder = !d.detailKey
      if (!d.detailKey) node.label = '私人记忆已脱敏'
      node.drawer = 'private'
      if (d.label) node.label = d.label
    }
    node.memoryId = d.id
    node.memorySource = d.source
    node.memoryStatus = d.status
    if (d.status === 'visible') {
      node.reviewPath = d.source === 'plan' ? 'plan' : d.reviewPath
      if (!existing && d.graphKey && !node.ownerVisible) node.graphKey = d.graphKey
      if (d.preview) node.preview = d.preview
      if (node.score === undefined && d.score !== undefined) node.score = d.score
    } else {
      node.label = placeholder(d)
      delete node.preview
      delete node.graphKey
      delete node.score
    }
    if (d.alias) {
      node.alias ??= d.alias
      candidates.set(d.alias, node)
      if (d.decision && !byDecision.has(d.alias) && sieve) {
        const decision: ReplayJevDecision = { nodeId: d.alias, verdict: d.decision, reason: '' }
        decisions.push(decision)
        byDecision.set(d.alias, decision)
      }
      const review = byDecision.get(d.alias)
      if (
        review &&
        review.verdict !== 'dropped' &&
        d.segmentId &&
        !review.segmentId &&
        b.assembly?.segments.some((s) => s.id === d.segmentId && s.bp === 'tail')
      )
        review.segmentId = d.segmentId
    }
    if (!existing) add(node)
    if (late) deferred.add(node.id)
    refs.set(d.id, node)
  }

  // Only vector records start at the request. A hop requires two visible
  // references and an explicit local parent. Never infer a hop from rank.
  if (expand) {
    const origin = nodes.find((n) => n.stage === 'origin' && !hidden.has(n.id))
    const parents = new Map(
      edges.filter((e) => e.stage === 'expand' && e.basis === 'recorded' && !e.blocked).map((e) => [e.to, e.from]),
    )
    for (const d of inventory) {
      const target = refs.get(d.id)
      if (!target || d.status !== 'visible' || parents.has(target.id)) continue
      const parent = d.via === 'vector' ? origin : d.via === 'hop' && d.parentId ? refs.get(d.parentId) : undefined
      if (!parent || (parent !== origin && parent.memoryStatus !== 'visible')) continue
      // The owner journal orders parents first. Reject cycles and forward
      // claims instead of choosing an arbitrary root for them.
      if (parent !== origin && Number(d.parentId?.slice(7)) >= Number(d.id.slice(7))) continue
      if (connect(expand, parent, target, d.via, target.atMs)) parents.set(target.id, parent.id)
    }
    if ([...refs.values()].some((n) => added.has(n.id) && !deferred.has(n.id))) {
      const ordered = new Set<ReplayNode>()
      const append = (n: ReplayNode) => {
        const chain = new Set<ReplayNode>()
        let cursor: ReplayNode | undefined = n
        while (cursor && !ordered.has(cursor) && !chain.has(cursor) && !deferred.has(cursor.id)) {
          chain.add(cursor)
          cursor = safeMemory(parents.get(cursor.id))
        }
        for (const item of [...chain].reverse()) ordered.add(item)
      }
      for (const n of refs.values()) append(n)
      for (const n of nodes) if (safeMemory(n.id)) append(n)
      let index = 0
      for (const n of ordered) {
        n.atMs = slot(expand, index++, ordered.size)
        n.logicalOrder = true
        if (added.has(n.id)) signal(expand, 'node_on', n.atMs, '记忆展开', n.id)
      }
      const moved = new Map<string, number>()
      for (const edge of edges) {
        if (edge.stage !== 'expand' || edge.blocked || !ordered.has(byId.get(edge.to)!)) continue
        edge.atMs = byId.get(edge.to)!.atMs
        edge.logicalOrder = true
        moved.set(edge.id, edge.atMs)
      }
      for (const e of events) {
        if (e.stage !== 'expand') continue
        const n = e.nodeId ? byId.get(e.nodeId) : undefined
        const at = e.edgeId ? moved.get(e.edgeId) : n && ordered.has(n) ? n.atMs : undefined
        if (at !== undefined) {
          e.atMs = at
          e.logicalOrder = true
        }
      }
    }
  }

  if (sieve) {
    // Recover an explicit v1 binding when refNodeId was omitted. An alias or
    // a matching label alone is insufficient to pair a legacy decision.
    for (const e of b.edges) {
      if (e.stage !== 'sieve' || e.basis !== 'recorded' || e.blocked) continue
      const ref = safeMemory(e.from)
      if (ref && !candidates.has(e.to)) candidates.set(e.to, ref)
    }
    // Some v1 bundles have a sieve node without an inventory or decision row.
    for (const n of b.nodes) {
      if (n.stage !== 'sieve' || hidden.has(n.id) || byDecision.has(n.id)) continue
      if (!n.jev) {
        const alias = n.alias ?? n.id
        const id = 'candidate-' + alias
        if (aliasPattern.test(alias) && !hidden.has(alias) && !byId.has(id) && !candidates.has(alias)) {
          const atMs = Math.max(sieve.startMs, n.atMs)
          add({
            id,
            label: n.label,
            alias,
            kind: 'memory',
            lane: 'main',
            stage: 'expand',
            atMs,
            memorySource: 'candidate',
            memoryStatus: 'unlinked',
            logicalOrder: true,
          })
          signal(sieve, 'node_on', atMs, '筛选候选', id)
        }
        continue
      }
      const d: ReplayJevDecision = { nodeId: n.id, verdict: n.jev, reason: '' }
      decisions.push(d)
      byDecision.set(n.id, d)
    }
    const times = new Map(events.filter((e) => e.type === 'sieve' && e.nodeId).map((e) => [e.nodeId!, e.atMs]))
    const pending = new Set(deferred)
    const restored: ReplayJevDecision[] = []
    for (const d of decisions) {
      const key = d.nodeId
      if (hidden.has(key) || (d.refNodeId && hidden.has(d.refNodeId))) continue
      const verdictNode = byId.get(key)
      if (verdictNode && verdictNode.stage !== 'sieve' && verdictNode.stage !== 'expand') continue
      // A legacy decision may be attached directly to an expand node.
      const ref = safeMemory(d.refNodeId) ?? safeMemory(key) ?? candidates.get(key)
      const oldTime = times.get(key)
      if (ref && !added.has(ref.id) && verdictNode) {
        if (ref.id !== key && !d.refNodeId) d.refNodeId = ref.id
        continue
      }
      if (!ref && !verdictNode && !aliasPattern.test(key)) continue
      const at = Math.max(sieve.startMs, verdictNode?.atMs ?? 0, oldTime ?? 0)
      const memory: ReplayNode = ref ?? {
        id: 'candidate-' + key,
        label: verdictNode?.label || key + ' · 候选未关联',
        stage: 'expand',
        kind: 'memory',
        lane: 'main',
        atMs: at,
        logicalOrder: true,
        memorySource: 'candidate',
        memoryStatus: 'unlinked',
        ...(aliasPattern.test(key) ? { alias: key } : {}),
      }
      if (!ref) {
        if (byId.has(memory.id)) continue
        add(memory)
        deferred.add(memory.id)
      }
      d.refNodeId = memory.id
      if (!verdictNode) {
        add({
          id: key,
          alias: key,
          stage: 'sieve',
          lane: 'main',
          kind: 'memory',
          label: key,
          atMs: at,
          jev: d.verdict,
          logicalOrder: true,
        })
      }
      if (deferred.has(memory.id) && verdictNode) {
        memory.atMs = Math.max(sieve.startMs, verdictNode.atMs)
        signal(sieve, 'node_on', memory.atMs, '筛选候选', memory.id)
        pending.delete(memory.id)
      }
      restored.push(d)
    }

    // Existing verdict timestamps are authoritative. Schedule clipped decisions
    // only after those timestamps, never at the beginning of the review.
    const latest = Math.max(
      sieve.startMs,
      ...times.values(),
      ...b.nodes.filter((n) => n.stage === 'sieve').map((n) => n.atMs),
    )
    const clipped = restored.filter((d) => !times.has(d.nodeId))
    let index = 0
    for (const d of restored) {
      const review = byId.get(d.nodeId)!
      const ref = byId.get(d.refNodeId!)!
      const time = times.get(d.nodeId) ?? Math.max(review.atMs, slot(sieve, index++, clipped.length, latest))
      if (added.has(review.id)) {
        review.atMs = time
        signal(sieve, 'node_on', time, '筛选候选', review.id)
      }
      if (pending.delete(ref.id)) {
        ref.atMs = time
        signal(sieve, 'node_on', time, '筛选候选', ref.id)
      }
      if (ref.memoryStatus === 'visible') connect(sieve, ref, review, 'hop', review.atMs)
      if (!times.has(d.nodeId)) signal(sieve, 'sieve', time, '证据筛选', review.id)
    }
    let next = 0
    for (const key of pending) {
      const n = byId.get(key)!
      n.atMs = slot(sieve, next++, pending.size)
      signal(sieve, 'node_on', n.atMs, '筛选候选', n.id)
    }
    if (assemble) {
      const tail = nodes.find((n) => n.stage === 'assemble' && n.id === 'tail' && !hidden.has(n.id))
      const sent = restored.filter(
        (d) =>
          d.verdict !== 'dropped' &&
          d.segmentId &&
          b.assembly?.segments.some((s) => s.id === d.segmentId && s.bp === 'tail') &&
          !edges.some((e) => e.from === d.nodeId && e.stage === 'assemble' && e.basis === 'recorded'),
      )
      const after = Math.max(
        assemble.startMs,
        tail?.atMs ?? 0,
        ...events.filter((e) => e.stage === 'assemble').map((e) => e.atMs),
      )
      sent.forEach((d, i) => {
        const at = slot(assemble, i, sent.length, after)
        const edge = tail && connect(assemble, byId.get(d.nodeId)!, tail, 'assemble', at)
        signal(assemble, 'assemble', at, '提示词组装', d.nodeId, edge)
      })
    }
  }

  // Membership is known before the first verdict. Do not project the verdict early.
  for (const d of decisions) {
    const n = safeMemory(d.refNodeId)
    if (n && n.memoryStatus === 'visible' && n.memoryId) n.reviewPath = 'candidate'
  }

  const rounds = b.stages.find((s) => s.key === 'rounds' && s.status !== 'skipped')
  if (rounds && b.rounds?.length) {
    for (const [node, from] of restoredRounds(b, rounds)) {
      add(node)
      signal(rounds, 'node_on', node.atMs, node.kind === 'tool' ? '工具调用' : '模型调用', node.id)
      if (from) connect(rounds, from, node, 'tool', node.atMs)
    }
    // Only references first seen in tool results are delayed. A repeated
    // hit reuses the existing memory without moving its original activation.
    const pending = new Map(
      inventory.filter((d) => d.source === 'tool' && d.status === 'visible').map((d) => [d.id, d]),
    )
    const bindings = boundTools({ ...b, nodes })
    const happenings = [
      ...nodes.filter((n) => n.stage === 'rounds').map((n) => n.atMs),
      ...edges.filter((e) => e.stage === 'rounds' && e.via === 'append').map((e) => e.atMs),
    ].sort((a, c) => a - c)
    for (const [tool, ids] of [...bindings].sort(([a], [c]) => a.atMs - c.atMs)) {
      if (!pending.size) break
      if (hidden.has(tool.id)) continue
      const next = happenings.find((t) => t > tool.atMs) ?? rounds.endMs - 1
      const incoming = toolContext(tool, b).tool?.memoryLinks
      const ordered = incoming?.length
        ? [...new Set([...incoming.flatMap((l) => (l.via === 'hop' ? [l.from, l.to] : [l.to])), ...ids])]
        : ids
      const hits = ordered.flatMap((id) => pending.get(id) ?? [])
      hits.forEach((d, i) => {
        pending.delete(d.id)
        if (byId.has(d.id)) return
        const atMs = tool.atMs + (Math.max(0, next - tool.atMs) * (i + 1)) / (hits.length + 1)
        add({
          id: d.id,
          memoryId: d.id,
          memorySource: 'tool',
          ...(d.drawer === 'private'
            ? { drawer: 'private', ownerVisible: !!d.detailKey, privatePlaceholder: !d.detailKey }
            : {}),
          memoryStatus: 'visible',
          stage: 'expand',
          lane: 'main',
          kind: d.kind ?? 'memory',
          atMs,
          logicalOrder: true,
          label: d.drawer === 'private' && !d.detailKey ? '私人记忆已脱敏' : d.label || '工具来源',
          preview: d.preview,
          graphKey: d.graphKey,
          score: d.score,
        })
        signal(rounds, 'node_on', atMs, '工具查到记忆', d.id)
      })
    }
  }
  return applyContextTimeline({
    ...b,
    nodes,
    edges,
    events: events.sort((a, c) => a.atMs - c.atMs),
    jevDecisions: decisions,
  })
}
