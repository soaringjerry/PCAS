import { expect, test } from '@playwright/test'
import { cacheBands, normalizeCacheXRay, segmentsFromSizes } from '../src/components/observe/cache/types'
import { edgeCurve, layoutReplay, orientationFor } from '../src/components/observe/replay/layoutReplay'
import { replayBundle, roundReplay, SECRET_LABEL } from './support/observe-replay'
import { redactReplay } from '../src/components/observe/replay/exportReplay'
import { deriveFrame, withAssemblyBands } from '../src/components/observe/replay/replayFrame'
import { parseReplayBundle, REPLAY_SCHEMA, REPLAY_STAGES } from '../src/components/observe/replay/types'

test('dense replay keeps every record reachable without overlapping stars, labels or clusters', () => {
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
    expect(layout).toEqual(layoutReplay(parsed.bundle, orientationFor(width), width))
    expect(layout.orientation).toBe(width < 600 ? 'vertical' : 'horizontal')
    for (const stage of REPLAY_STAGES) expect(layout.overflow[stage]).toHaveLength(30)
    const points = [...Object.values(layout.nodes), ...Object.values(layout.clusters)]
    const ids = [...Object.keys(layout.nodes), ...Object.values(layout.overflow).flat().map((n) => n.id)]
    expect(ids.sort()).toEqual(parsed.bundle.nodes.map((n) => n.id).sort())
    for (const [i, p] of points.entries()) {
      expect(p.x - layout.pitch / 2).toBeGreaterThanOrEqual(0)
      expect(p.x + layout.pitch / 2).toBeLessThanOrEqual(layout.width)
      expect(p.y + 48).toBeLessThanOrEqual(layout.height)
      expect(points.slice(i + 1).some((q) => Math.abs(q.x - p.x) < layout.pitch && Math.abs(q.y - p.y) < 74)).toBe(false)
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

test('production events reveal blocked edges at their recorded time and stop outside destination stars', () => {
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
  for (const p of [shield, stop]) {
    for (const n of Object.values(layout.nodes)) {
      expect(Math.hypot(p.x - n.x, p.y - n.y)).toBeGreaterThan(n.r + 12)
    }
  }
  expect(stop.y).toBeLessThan(layout.nodes.note.y - 18)
  expect(shield.x).toBeLessThan(layout.nodes.hidden.x)
})

test('radial expansion surrounds the query and the assembly arcs toward the outer edge', () => {
  const parsed = parseReplayBundle({
    schema: REPLAY_SCHEMA, id: 'orbits',
    stages: REPLAY_STAGES.map((key, i) => ({ key, startMs: i * 100, endMs: i * 100 + 99 })),
    nodes: [
      { stage: 'origin', id: 'query' },
      ...Array.from({ length: 40 }, (_, i) => ({ stage: 'expand', id: 'ref' + i, score: i / 40 })),
      ...['bp1', 'bp2', 'bp3', 'tail'].map((id) => ({ id, stage: 'assemble' })),
    ],
  })
  if (!parsed.ok) throw new Error(parsed.error)
  const { nodes, overflow } = layoutReplay(parsed.bundle, 'horizontal', 960)
  const refs = Object.entries(nodes).filter(([id]) => id.startsWith('ref')).map(([, p]) => p)
  expect(refs).toHaveLength(10)
  expect(overflow.expand).toHaveLength(30)
  expect(nodes.query).toMatchObject({ x: 230, y: 260 })
  for (const axis of ['x', 'y'] as const) {
    expect(refs.some((p) => p[axis] < nodes.query[axis])).toBe(true)
    expect(refs.some((p) => p[axis] > nodes.query[axis])).toBe(true)
  }
  expect(nodes.bp2.x).toBeGreaterThan(nodes.bp1.x)
  expect(nodes.bp3.x).toBeGreaterThan(nodes.tail.x)
  expect(nodes.bp1.y).toBeLessThan(nodes.tail.y)
})

test('Go diff marks retain line numbers and span whole Unicode characters', () => {
  const report = normalizeCacheXRay({
    divergence: { window: { curr: [{ n: 38, text: '👍🌟中', mark: [1, 2] }] } },
  })!
  const line = report.divergence!.window.curr[0]
  expect(line.no).toBe(38)
  expect(line.text.slice(...line.mark!)).toBe('🌟')
})

test('a single legacy prompt exposes its measured bands without changing the redacted export', () => {
  const raw = replayBundle()
  raw.edges.find((e) => e.id === 'x3')!.blocked!.label = SECRET_LABEL
  raw.privacyBlocks[0].label = SECRET_LABEL
  const parsed = parseReplayBundle(raw)
  if (!parsed.ok) throw new Error(parsed.error)
  const display = withAssemblyBands(parsed.bundle)
  const bands = display.nodes.filter((n) => n.kind === 'segment')
  expect(bands.map((n) => n.attrs?.bytes)).toEqual([4000, 3000, 2000, 1000])
  for (const width of [390, 960]) {
    const { nodes } = layoutReplay(display, orientationFor(width), width)
    const axis = width >= 600 ? 'x' : 'y'
    expect(bands.every((n) => nodes[n.id][axis] > nodes.a1[axis])).toBe(true)
  }
  const exported = redactReplay(parsed.bundle)
  expect(exported.nodes).toHaveLength(raw.nodes.length)
  expect(JSON.stringify(exported)).not.toContain(SECRET_LABEL)
  expect(exported.nodes.find((n) => n.drawer === 'vault')?.label).toBe('〔已脱敏〕')
})

test('round hubs and parallel tool fans stay clear of labels, clusters and the diary lane', () => {
  const raw = roundReplay()
  const parsed = parseReplayBundle({
    ...raw,
    nodes: [
      ...raw.nodes,
      ...Array.from({ length: 13 }, (_, i) => ({ stage: 'expand', id: 'ref-' + i })),
      ...Array.from({ length: 8 }, (_, i) => ({
        id: 'sat-' + i, stage: 'rounds', kind: 'tool', attrs: { round: 1 + i % 2, query: SECRET_LABEL },
      })),
    ],
  })
  if (!parsed.ok) throw new Error(parsed.error)
  const { bundle } = parsed
  expect(bundle.stages).toHaveLength(6)
  expect(deriveFrame(bundle, 5000).liveEdges.has('flight-2')).toBe(true)
  expect(deriveFrame(bundle, 5299).visibleNodes.has('round-2')).toBe(false)
  expect(deriveFrame(bundle, 5300).visibleNodes.has('round-2')).toBe(true)
  const exported = redactReplay(bundle)
  expect(exported.rounds?.[1].cachedInputTokens).toEqual(1600)
  expect(JSON.stringify(exported)).not.toContain(SECRET_LABEL)
  for (const width of [360, 390, 600, 960, 1440]) {
    const layout = layoutReplay(bundle, orientationFor(width), width)
    const points = [...Object.values(layout.nodes), ...Object.values(layout.clusters)]
    expect(Object.keys(layout.nodes).filter((id) => /^(round|tool|sat)-/.test(id))).toHaveLength(13)
    for (const [i, star] of points.entries()) {
      expect(star.x).toBeGreaterThanOrEqual(layout.pitch / 2)
      expect(star.x).toBeLessThanOrEqual(layout.width - layout.pitch / 2)
      expect(star.y + 48).toBeLessThanOrEqual(layout.height)
      expect(points.slice(i + 1).some((b) => Math.abs(b.x - star.x) < layout.pitch && Math.abs(b.y - star.y) < 74)).toBe(false)
    }
    const axis = width < 600 ? 'y' : 'x'
    expect(layout.nodes['round-1'][axis]).toBeGreaterThan(layout.nodes.tail[axis])
    expect(layout.nodes['round-3'].y).toBeLessThan(layout.nodes.s1.y)
  }
})
