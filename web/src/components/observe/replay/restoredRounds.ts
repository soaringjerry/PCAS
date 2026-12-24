import { toolActionLabel } from '../../../domain/observeTraceLabels'
import { toolIndex, usable } from './evidence'
import type { ObserveReplayBundle as Bundle, ReplayNode, ReplayStage } from './types'

/** The compact recording may run out of slots. Keep every recorded timestamp
 * and place missing calls between its neighbours. No inferred return edges. */
export function restoredRounds(b: Bundle, stage: ReplayStage) {
  const turns = [...(b.rounds ?? [])].sort((a, b) => a.round - b.round)
  const used = new Set(b.nodes.map((n) => n.id))
  const timeline: ReplayNode[] = []
  const additions = new Map<ReplayNode, ReplayNode | undefined>()
  function add(n: ReplayNode, from?: ReplayNode) {
    if (used.has(n.id)) return false
    used.add(n.id)
    additions.set(n, from)
    return true
  }
  for (const turn of turns) {
    const { round, tools } = turn
    if (!Number.isSafeInteger(round) || round < 1 || turns.some((t) => t !== turn && t.round === round)) continue
    const peers = b.nodes.filter((n) => n.stage === 'rounds' && n.attrs?.round === round)
    const hubs = peers.filter((n) => n.kind === 'round')
    if (hubs.length > 1) continue
    let hub = hubs[0]
    if (!hub) {
      // A bare turn number or toolCount is insufficient.
      if (
        !tools.some((t) => t.tool !== 'unknown') &&
        !turn.toolsDisabledWhy &&
        !turn.inputTokens &&
        !turn.outputTokens &&
        !turn.durationMs &&
        !turn.appendedBytes
      )
        continue
      hub = {
        id: 'round-' + round,
        stage: 'rounds',
        kind: 'round',
        attrs: { round, toolCount: turn.toolCount },
        label: '第 ' + round + ' 轮 · ' + (tools.length ? '工具调用' : '模型调用'),
        lane: 'main',
        atMs: 0,
        logicalOrder: true,
      }
      if (!add(hub)) continue
    }
    if (!usable(hub)) continue
    timeline.push(hub)
    const existing = peers.filter((n) => n.kind === 'tool')
    if (existing.some((n) => !toolIndex(n, round))) {
      timeline.push(...existing)
      continue
    }
    tools.forEach((t, i) => {
      const index = i + 1
      const found = existing.find((n) => toolIndex(n, round) === index)
      if (found) {
        timeline.push(found)
        return
      }
      if (t.tool === 'unknown') return
      const n: ReplayNode = {
        id: 'tool-' + round + '-' + index,
        stage: 'rounds',
        kind: 'tool',
        lane: 'main',
        atMs: 0,
        label: toolActionLabel(t.tool),
        logicalOrder: true,
        attrs: {
          round,
          toolIndex: index,
          count: t.count,
          countKnown: Number(!!t.countKnown),
          durationMs: t.durationMs,
          outputBytes: t.outputBytes,
          outputKnown: Number(!!t.outputKnown),
          error: Number(t.error),
        },
      }
      if (add(n, hub)) timeline.push(n)
    })
  }
  for (let i = 0; i < timeline.length; ) {
    if (!additions.has(timeline[i])) {
      i++
      continue
    }
    const start = i
    while (i < timeline.length && additions.has(timeline[i])) i++
    const from = timeline[start - 1]?.atMs ?? stage.startMs
    const to = Math.max(from, timeline[i]?.atMs ?? stage.endMs - 1)
    for (let j = start; j < i; j++) timeline[j].atMs = from + ((to - from) * (j - start + 1)) / (i - start + 1)
  }
  return additions
}
