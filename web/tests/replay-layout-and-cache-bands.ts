import { expect, test } from '@playwright/test'
import { cacheBands, normalizeCacheXRay, segmentsFromSizes } from '../src/components/observe/cache/types'
import { edgeCurve, layoutReplay, orientationFor } from '../src/components/observe/replay/layoutReplay'
import { deriveFrame } from '../src/components/observe/replay/replayFrame'
import { parseReplayBundle, REPLAY_SCHEMA, REPLAY_STAGES } from '../src/components/observe/replay/types'

test('dense replay keeps every record reachable without overlapping cards', () => {
  const parsed = parseReplayBundle({
    schema: REPLAY_SCHEMA, id: 'dense',
    stages: REPLAY_STAGES.map((key, i) => ({ key, startMs: i * 100, endMs: i * 100 + 99 })),
    nodes: [
      ...REPLAY_STAGES.flatMap((stage) => Array.from({ length: 40 }, (_, i) => ({ stage, id: stage + i }))),
      ...Array.from({ length: 9 }, (_, i) => ({ stage: 'guard', id: 'self' + i, lane: 'system_self' })),
    ],
  })
  if (!parsed.ok) throw new Error(parsed.error)
  for (const width of [360, 600, 960, 1440]) {
    const layout = layoutReplay(parsed.bundle, orientationFor(width), width)
    if (width >= 600) {
      expect(layout.height).toBeGreaterThanOrEqual(360)
      expect(layout.height).toBeLessThanOrEqual(520)
    }
    expect(layout.overflow.expand).toHaveLength(32)
    const points = Object.values(layout.nodes)
    const ids = [...Object.keys(layout.nodes), ...Object.values(layout.overflow).flat().map((n) => n.id)]
    expect(ids.sort()).toEqual(parsed.bundle.nodes.map((n) => n.id).sort())
    for (const [i, p] of points.entries()) {
      expect(p.x - layout.cardWidth / 2).toBeGreaterThanOrEqual(0)
      expect(p.x + layout.cardWidth / 2).toBeLessThanOrEqual(layout.width)
      expect(p.y + 18).toBeLessThanOrEqual(layout.height)
      expect(points.slice(i + 1).some((q) => Math.abs(q.x - p.x) < layout.cardWidth && Math.abs(q.y - p.y) < 36)).toBe(false)
    }
  }
})

test('cache bands and fracture align for legacy and unified byte coordinates', () => {
  const parts = ['bp1', 'bp2', 'bp2', 'bp2', 'bp3', 'bp3', 'tail', 'tail', 'tail'] as const
  const unified = segmentsFromSizes(parts.map((bp, i) => ({ bp, id: String(i), label: String(i), bytes: 1000 })))
  for (const shift of [0, 1000]) {
    const track = unified.map((s) => s.bp === 'bp1' ? s : {
      ...s, startByte: s.startByte - shift, endByte: s.endByte - shift,
    })
    const report = normalizeCacheXRay({
      baseline: { callId: 'previous' }, segments: { current: track, baseline: track },
      commonPrefixBytes: 4132 - shift, rawMismatchByte: 4132 - shift,
      divergence: { target: 'model_input', byteOffset: 4132 - shift, line: 16, column: 4 },
    })!
    for (const segments of Object.values(report.segments)) {
      expect(cacheBands(segments).map((s) => [s.bp, s.startByte, s.endByte])).toEqual([
        ['bp1', 0, 1000], ['bp2', 1000, 4000], ['bp3', 4000, 6000], ['tail', 6000, 9000],
      ])
    }
    expect(report.commonPrefixBytes).toBe(4132)
    expect(report.rawMismatchByte).toBe(4132)
    expect(report.divergence).toMatchObject({ byteOffset: 4132, line: 16, column: 4 })
    expect(report.verdict.wastedUsd).toBeNull()
  }
})

test('production events reveal blocked edges at their recorded time and stop outside destination cards', () => {
  const parsed = parseReplayBundle({
    schema: REPLAY_SCHEMA, id: 'privacy',
    stages: REPLAY_STAGES.map((id, i) => ({ id, startMs: i * 100, endMs: i * 100 + 99 })),
    nodes: [
      { id: 'request', stage: 'origin' },
      { id: 'memory', stage: 'expand', sieve: 'keep' },
      { id: 'hidden', stage: 'guard', privacy: 'vault' },
      { id: 'note', stage: 'guard', lane: 'self' },
    ],
    edges: [
      { id: 'shield', from: 'request', to: 'hidden', blocked: { reason: 'vault' } },
      { id: 'stop', from: 'request', to: 'note', blocked: { reason: 'self_terminal' } },
    ],
    events: [
      { t: 221, kind: 'node_on', nodeId: 'hidden' },
      { t: 225, kind: 'edge_block', edgeId: 'shield' },
    ],
  })
  if (!parsed.ok) throw new Error(parsed.error)
  const { bundle } = parsed
  expect(deriveFrame(bundle, 220).visibleNodes.has('hidden')).toBe(false)
  expect(deriveFrame(bundle, 222).visibleNodes.has('hidden')).toBe(true)
  expect(deriveFrame(bundle, 222).visibleEdges.has('shield')).toBe(false)
  expect(deriveFrame(bundle, 225).liveEdges.has('shield')).toBe(true)
  expect(deriveFrame(bundle, 301).jev.get('memory')).toBe('keep')
  const layout = layoutReplay(bundle, 'horizontal', 960)
  const shield = edgeCurve(layout, bundle.edges[0])!.p1
  const stop = edgeCurve(layout, bundle.edges[1])!.p1
  expect(shield.x + 10).toBeLessThan(layout.nodes.hidden.x - layout.cardWidth / 2)
  expect(shield.x - 10).toBeGreaterThan(layout.nodes.memory.x + layout.cardWidth / 2)
  expect(stop.y).toBeGreaterThan(layout.selfBand!.y)
  expect(stop.y).toBeLessThan(layout.nodes.note.y - 18)
})
