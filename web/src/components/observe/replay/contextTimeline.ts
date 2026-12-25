import { boundTools } from './evidence'
import type { ContextEvent } from './contextEvents'
import { contextActions, contextReasons } from './contextEvents'
import type { ReplayFrame } from './replayFrame'
import { reviewPath } from './review'
import type { ObserveReplayBundle as Bundle, ReplayMemoryDetail, ReplayNode, ReplayStageKey } from './types'

export type ContextStep = ContextEvent & { atMs: number }
export const rejected = (e?: ContextEvent) =>
  (e?.action === 'evict' && !e.retained) || (e?.action === 'block' && !e.retained && e.reason !== 'parent_denied')
export const lastAdmission = (n: ReplayNode) =>
  n.context?.findLast((e) => !e.toolIndex && (e.round ?? 1) <= 1 && !e.retained && e.reason !== 'parent_denied')
export const reasonLabel = (e: ContextEvent) => (e.reason ? contextReasons[e.reason] : contextActions[e.action])
export const currentContext = (n: ReplayNode, f: ReplayFrame) => n.context?.findLast((e) => e.atMs <= f.cursorMs)
export const contextPath = (n: ReplayNode, f: ReplayFrame) => n.context?.filter((e) => e.atMs <= f.cursorMs) ?? []

export const keptAfterReview = (n: ReplayNode) =>
  n.context?.some((e) => e.actor === 'jev_sieve' && e.action === 'evict' && e.retained)

export interface PreJevExclusionSummary {
  trimmed: number
  overBudget: number
  duplicate: number
  outdated: number
  unavailable: number
  blocked: number
  unconfirmed: number
  reasonByNode: Map<string, string>
  summaryText: string
}

/**
 * Summarize recalled nodes that neither entered JEV nor were delivered to the
 * main brain, separating recorded pre-JEV budget trims and privacy blocks from
 * genuinely unconfirmed references.
 */
export function summarizePreJevExclusions(
  nodes: ReplayNode[],
  frame: ReplayFrame,
  jevNodeIds: ReadonlySet<string>,
  isDelivered: (n: ReplayNode) => boolean,
  options?: { includeBudgetPath?: boolean; ignoreCursor?: boolean },
): PreJevExclusionSummary {
  const out: PreJevExclusionSummary = {
    trimmed: 0,
    overBudget: 0,
    duplicate: 0,
    outdated: 0,
    unavailable: 0,
    blocked: 0,
    unconfirmed: 0,
    reasonByNode: new Map<string, string>(),
    summaryText: '',
  }
  const seen = new Set<string>()
  for (const n of nodes) {
    if (seen.has(n.id)) continue
    seen.add(n.id)
    if (isDelivered(n) || jevNodeIds.has(n.id)) continue
    const path = reviewPath(n, frame)
    const rej = n.context?.findLast((e) => (options?.ignoreCursor || e.atMs <= frame.cursorMs) && rejected(e))
    if (rej) {
      if (rej.actor === 'budget_trim') {
        if (!path || (options?.includeBudgetPath && path === 'budget')) {
          out.trimmed++
          if (rej.reason === 'over_budget') out.overBudget++
          else if (rej.reason === 'duplicate') out.duplicate++
          else if (rej.reason === 'outdated') out.outdated++
          else if (rej.reason === 'source_unavailable') out.unavailable++
          out.reasonByNode.set(n.id, `前置裁剪 · ${reasonLabel(rej)}`)
        }
      } else if (rej.actor === 'privacy_guard') {
        if (!path) {
          out.blocked++
          out.reasonByNode.set(n.id, `前置拦截 · ${reasonLabel(rej)}`)
        }
      }
      continue
    }
    if (path === 'budget' && options?.includeBudgetPath) {
      out.trimmed++
      out.overBudget++
      out.reasonByNode.set(n.id, '前置裁剪 · 超出候选上限')
      continue
    }
    if (!path) {
      out.unconfirmed++
    }
  }
  const segments: string[] = []
  if (out.trimmed > 0) {
    const details = [
      out.overBudget > 0 ? `超预算 ${out.overBudget}` : '',
      out.duplicate > 0 ? `重复 ${out.duplicate}` : '',
      out.outdated > 0 ? `过时 ${out.outdated}` : '',
      out.unavailable > 0 ? `不可用 ${out.unavailable}` : '',
    ].filter(Boolean)
    segments.push(
      details.length > 0
        ? `前置裁剪 ${out.trimmed} 条，未进入 JEV 审阅（${details.join(' · ')}）。`
        : `前置裁剪 ${out.trimmed} 条，未进入 JEV 审阅。`,
    )
  }
  if (out.blocked > 0) {
    segments.push(`权限或隐私前置拦截 ${out.blocked} 条。`)
  }
  out.summaryText = segments.join(' ')
  return out
}

// A target layer describes where an admitted candidate would go. It never
// vouches for delivery. Keep the reader's own segment and inclusion evidence.
export function contextInventory(b: Bundle) {
  const inventory = b.memoryDetails ?? []
  if (!b.contextEvents?.length) return inventory
  const first = new Map<string, ContextEvent>()
  for (const e of b.contextEvents) {
    if (e.action === 'admit' && !first.has(e.memoryId)) first.set(e.memoryId, e)
  }
  return inventory.map((d): ReplayMemoryDetail => {
    const event = first.get(d.id)
    if (!event || d.status !== 'visible' || d.source === 'tool' || d.via || event.toolIndex) return d
    if (event.source === 'vector_seed' && !event.parentId) return { ...d, via: 'vector' }
    if (event.source === 'graph_hop' && event.parentId && (first.get(event.parentId)?.seq ?? -1) < event.seq)
      return { ...d, via: 'hop', parentId: event.parentId }
    return d
  })
}

// Event sequence is measured. The playback offsets inside each stage are
// illustrative and must never reveal a later review or a future tool read.
export function applyContextTimeline(b: Bundle) {
  if (!b.contextEvents?.length) return b
  const memories = new Map(b.nodes.filter((n) => n.memoryId).map((n) => [n.memoryId!, n]))
  const dispatches = boundTools(b)
  const opened = new Map<string, number>()
  const stages = new Map(b.stages.map((s) => [s.key, s]))
  const decisions = new Map(b.jevDecisions.map((d) => [d.refNodeId ?? d.nodeId, d.nodeId]))
  const reviews = new Map(b.events.filter((e) => e.type === 'sieve' && e.nodeId).map((e) => [e.nodeId!, e.atMs]))
  const blocks = b.contextEvents.filter(
    (e) => e.action === 'block' && e.drawer === 'vault' && e.reason === 'vault_blocked',
  )
  const guard = stages.get('guard')
  let lock = b.nodes.find((n) => n.drawer === 'vault' && n.stage === 'guard')
  if (blocks.length && guard && guard.status !== 'skipped') {
    if (!lock && !b.nodes.some((n) => n.id === 'guard-vault')) {
      lock = {
        id: 'guard-vault',
        label: '保险箱拦截',
        drawer: 'vault',
        lane: 'main',
        kind: 'memory',
        stage: 'guard',
        atMs: guard.startMs,
        logicalOrder: true,
      }
      b.nodes.push(lock)
    }
    if (lock)
      lock.attrs = { ...lock.attrs, recordedCount: Math.max(blocks.length, Number(lock.attrs?.recordedCount) || 0) }
  }
  for (const e of b.contextEvents) {
    let n = e.drawer === 'vault' ? (blocks.includes(e) ? lock : undefined) : memories.get(e.memoryId)
    if (e.source === 'self_leaf' || e.drawer === 'system_self') {
      if (!e.toolIndex) {
        n = b.nodes.find((node) => node.lane === 'self' && node.stage === 'guard')
      } else {
        const reads = b.nodes.filter(
          (node) => node.lane === 'self' && node.attrs?.fromTool === 1 && node.attrs.round === e.round,
        )
        n =
          reads.find((node) => e.toolIndex && node.attrs?.toolIndex === e.toolIndex) ??
          (reads.length === 1 ? reads[0] : undefined)
      }
    }
    if (!n) continue
    const round = e.round ? b.nodes.find((x) => x.kind === 'round' && x.attrs?.round === e.round) : undefined
    // Gateway toolIndex counts dispatches across rounds, including self
    // reads. UI tool indices restart each round. Use verified memory IDs;
    // for ambiguous timing wait until the last possible dispatch.
    const batch = round && e.toolIndex ? b.nodes.filter((x) => x.kind === 'tool' && x.attrs?.round === e.round) : []
    const matches = batch.filter((tool) => dispatches.get(tool)?.includes(e.memoryId))
    const toolTime = Math.max(...(matches.length ? matches : batch).map((tool) => tool.atMs))
    // An anchor may have existed before the reader opened its source.
    // Its neighbouring messages still have to wait for that open.
    const anchor = e.parentId && e.source === 'retrieval' && e.layer === 'L4b' ? opened.get(e.parentId) : undefined
    const time = anchor ?? reviews.get(decisions.get(n.id) ?? n.id)
    let key: ReplayStageKey = 'expand'
    if (n.lane === 'self' && !e.toolIndex) key = 'guard'
    else if (
      n.lane === 'self' ||
      n.memorySource === 'tool' ||
      (e.round && e.round > 1) ||
      e.toolIndex ||
      e.source === 'agent_probe'
    )
      key = 'rounds'
    else if (e.action === 'block' || e.actor === 'privacy_guard') key = 'guard'
    else if (
      anchor !== undefined ||
      e.action === 'upgrade' ||
      e.actor === 'jev_sieve' ||
      e.actor === 'reader' ||
      e.source === 'jev_open' ||
      (e.action === 'evict' && e.actor !== 'budget_trim')
    )
      key = 'sieve'
    else if (e.actor === 'budget_trim') key = 'assemble'
    const stage = stages.get(key)
    if (!stage || stage.status === 'skipped') continue
    let atMs = Math.max(n.atMs, stage.startMs, n.context?.at(-1)?.atMs ?? 0)
    if (key === 'sieve') atMs = Math.max(atMs, time ?? stage.endMs - 1)
    if (key === 'rounds') {
      if (n.lane !== 'self' && ((e.round && !round) || (e.toolIndex && !batch.length))) continue
      if (n.lane !== 'self') atMs = Math.max(atMs, toolTime, round?.atMs ?? 0)
    }
    if (e.action === 'upgrade' && e.source === 'jev_open') opened.set(e.memoryId, atMs)
    if (n.context === undefined) n.context = []
    n.context.push({ ...e, atMs })
    b.events.push({
      type: 'context',
      nodeId: n.id,
      atMs,
      stage: key,
      logicalOrder: true,
      label: contextActions[e.action],
    })
  }
  b.events.sort((a, c) => a.atMs - c.atMs)
  return b
}
