import { contextPath, currentContext, keptAfterReview, lastAdmission, rejected, reasonLabel } from './contextTimeline'
import { reviewPath } from './review'
import type { ObserveReplayBundle as Bundle, ReplayMemoryDetail, ReplayNode, ReplaySegment } from './types'
import type { ReplayFrame } from './replayFrame'
import { isMemory } from './memoryMap'

// Retrieval, JEV review and inclusion in the first prompt have different
// populations. Round-trip evidence is separate and cannot prove inclusion.
type Placement = { layer?: string; at: number; segment?: ReplaySegment; form?: ReplayMemoryDetail['inputForm'] }
const placed = new WeakMap<Bundle, Map<string, Placement>>()

function placements(b: Bundle) {
  const cached = placed.get(b)
  if (cached) return cached
  const result = new Map<string, Placement>()
  placed.set(b, result)
  const stage = b.stages.find((s) => s.key === 'assemble')
  if (!stage || stage.status === 'skipped') return result
  const reviews = new Map(b.jevDecisions.map((d) => [d.refNodeId ?? d.nodeId, d]))
  const inventory = new Map(b.memoryDetails?.map((d) => [d.id, d]))
  const segments = new Map(b.assembly?.segments.map((s) => [s.id, s]))
  const links = new Map(
    b.edges.filter((e) => e.stage === 'assemble' && e.basis === 'recorded' && !e.blocked).map((e) => [e.from, e]),
  )
  const events = b.events.filter((e) => e.type === 'assemble')
  const direct: [string, Placement][] = []
  for (const n of b.nodes) {
    if (!isMemory(n) || n.memorySource === 'tool' || rejected(lastAdmission(n))) continue
    const d = reviews.get(n.id)
    const item = n.memoryId ? inventory.get(n.memoryId) : undefined
    const alias = d?.nodeId ?? n.id
    const dropped = d?.verdict === 'dropped' || n.jev === 'dropped' || item?.decision === 'dropped'
    const exact = item?.status === 'visible' && item.inputSegmentId ? segments.get(item.inputSegmentId) : undefined
    // An evicted candidate cannot use a JEV link as proof of delivery. A
    // retained independent copy must have its own placement receipt.
    if (dropped && (!keptAfterReview(n) || !exact)) continue
    const link = dropped ? undefined : (links.get(alias) ?? links.get(n.id))
    const segment = exact ?? (d?.segmentId ? segments.get(d.segmentId) : undefined)
    if (!link && !segment) continue
    const event = events.find(
      (e) => (!dropped && e.nodeId === alias) || e.nodeId === n.id || (!!link && e.edgeId === link.id),
    )
    const recorded = event?.atMs ?? link?.atMs
    const value = {
      at: Math.max(n.atMs, stage.startMs, recorded ?? stage.endMs - 1),
      segment,
      layer:
        segment?.bp === 'bp2'
          ? 'BP2'
          : segment?.id.startsWith('vector-')
            ? 'L4a'
            : segment?.id.startsWith('sources-')
              ? 'L4b'
              : lastAdmission(n)?.layer,
      form: exact ? item?.inputForm : undefined,
    }
    result.set(n.id, value)
    if (recorded === undefined && exact) direct.push([n.id, value])
  }
  // Section identity is recorded, the playback order within its loading
  // interval is illustrative. Never announce a direct item during review.
  direct.forEach(([id, v], i) => {
    const band = b.nodes.find((n) => n.stage === 'assemble' && n.id === v.segment?.bp)
    const last = Math.max(stage.startMs, stage.endMs - 1)
    const start = Math.min(last, Math.max(stage.startMs, band?.atMs ?? 0))
    const at = start + ((last - start) * (i + 1)) / (direct.length + 1)
    result.set(id, { ...v, at: Math.max(b.nodes.find((n) => n.id === id)!.atMs, at) })
  })
  return result
}

export function deliveryTime(b: Bundle, id: string) {
  return placements(b).get(id)?.at ?? Infinity
}
export function delivered(b: Bundle, f: ReplayFrame, n: ReplayNode) {
  const item = placements(b).get(n.id)
  return item && item.at <= f.cursorMs && f.visibleNodes.has(n.id) ? item : undefined
}
export function inputComplete(b: Bundle, f: ReplayFrame) {
  return (
    f.stage === 'rounds' ||
    f.cursorMs >= f.durationMs ||
    (f.stage === 'assemble' && f.cursorMs >= (b.stages.find((s) => s.key === 'assemble')?.endMs ?? Infinity) - 1)
  )
}
export function inputState(b: Bundle, f: ReplayFrame, n: ReplayNode, key: string) {
  const last = currentContext(n, f)
  if (rejected(last) && !delivered(b, f, n)) return 'dropped'
  if (n.memorySource === 'tool') return 'tool'
  const verdict = f.jev.get(key)
  if (delivered(b, f, n)) return 'sent'
  if (verdict === 'dropped' && !contextPath(n, f).some((e) => e.actor === 'jev_sieve' && e.retained)) return 'dropped'
  if (inputComplete(b, f)) return 'unknown'
  if (verdict) return 'pending'
}
export function formLabel(value?: Placement) {
  return value?.form === 'summary' ? '摘要' : value?.form === 'source' ? '原文片段' : ''
}
export function inputStatus(b: Bundle, f: ReplayFrame, n: ReplayNode, key: string) {
  const state = inputState(b, f, n, key)
  const verdict = f.jev.get(key)
  if (state === 'sent') {
    const item = delivered(b, f, n)
    const via = formLabel(item)
    const part = item?.segment?.label
    return ['送入主脑', item?.layer, part, via].filter(Boolean).join(' · ')
  }
  if (state === 'dropped') {
    const e = currentContext(n, f)
    return e && rejected(e)
      ? (e.action === 'block' ? '已拦截' : '已筛除') + ' · ' + reasonLabel(e)
      : '已筛除，未通过这次筛选'
  }
  if (state === 'pending') return '等待组装首轮输入'
  if (state === 'tool') return '由工具查到，查看回流轮次'
  if (state === 'unknown') {
    if (verdict) return '有筛选结论，未确认送入主脑'
    const path = reviewPath(n, f)
    if (path === 'plan') return '用于定位，未确认正文送入主脑'
    if (path === 'budget') return '未进入 JEV 候选集'
    return path ? '未确认送入主脑' : '有引用记录，未确认送入主脑'
  }
  return ''
}
