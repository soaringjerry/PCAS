import { REPLAY_STAGES, STAGE_LABEL, type ObserveReplayBundle, type ReplayEdge, type ReplayNode, type ReplayStageKey } from './types'

/** Pure, deterministic 5-stage layout (origin → expand → guard → sieve → assemble)
 *  plus a bottom `self` swimlane. Horizontal columns at >= 600px container width,
 *  stacked rows below that. Coordinates live in a virtual viewBox that the SVG
 *  scales to its container width, so the canvas never overflows sideways. */

export type ReplayOrientation = 'horizontal' | 'vertical'

export interface Point {
  x: number
  y: number
}

export interface Band {
  key: ReplayStageKey | 'self'
  label: string
  x: number
  y: number
  w: number
  h: number
}

export interface ReplayLayout {
  orientation: ReplayOrientation
  width: number
  height: number
  nodeR: number
  nodes: Record<string, Point>
  bands: Band[]
  selfBand: Band | null
}

export const ORIENTATION_BREAKPOINT = 600

export function orientationFor(containerWidth: number): ReplayOrientation {
  return containerWidth >= ORIENTATION_BREAKPOINT ? 'horizontal' : 'vertical'
}

const byTime = (a: ReplayNode, b: ReplayNode) => a.atMs - b.atMs || a.id.localeCompare(b.id)

function groupByStage(nodes: ReplayNode[]): Record<ReplayStageKey, ReplayNode[]> {
  const out = { origin: [], expand: [], guard: [], sieve: [], assemble: [] } as Record<ReplayStageKey, ReplayNode[]>
  for (const n of nodes) out[n.stage].push(n)
  for (const k of REPLAY_STAGES) out[k].sort(byTime)
  return out
}

export function layoutReplay(bundle: ObserveReplayBundle, orientation: ReplayOrientation): ReplayLayout {
  const main = groupByStage(bundle.nodes.filter((n) => n.lane !== 'self'))
  const self = groupByStage(bundle.nodes.filter((n) => n.lane === 'self'))
  const hasSelf = REPLAY_STAGES.some((k) => self[k].length > 0)
  const stageLabel = (k: ReplayStageKey) => bundle.stages.find((s) => s.key === k)?.label || STAGE_LABEL[k]
  const nodes: Record<string, Point> = {}
  const bands: Band[] = []

  if (orientation === 'horizontal') {
    const width = 1000
    const colW = width / REPLAY_STAGES.length
    const rowH = 66
    const headH = 34
    const maxCount = Math.max(1, ...REPLAY_STAGES.map((k) => main[k].length))
    const mainH = Math.max(240, maxCount * rowH + headH + 16)
    const selfH = hasSelf ? 104 : 0
    REPLAY_STAGES.forEach((k, i) => {
      const x = i * colW
      bands.push({ key: k, label: stageLabel(k), x, y: 0, w: colW, h: mainH })
      const list = main[k]
      const span = mainH - headH - 8
      list.forEach((n, j) => {
        nodes[n.id] = { x: x + colW / 2, y: headH + ((j + 0.5) * span) / list.length }
      })
      const lane = self[k]
      lane.forEach((n, j) => {
        nodes[n.id] = { x: x + ((j + 1) * colW) / (lane.length + 1), y: mainH + 22 + selfH / 2 }
      })
    })
    const selfBand = hasSelf ? { key: 'self' as const, label: 'system_self 自我泳道', x: 0, y: mainH + 12, w: width, h: selfH } : null
    return { orientation, width, height: mainH + (hasSelf ? selfH + 20 : 0), nodeR: 15, nodes, bands, selfBand }
  }

  const width = 360
  const perRow = 3
  const lineH = 64
  const headH = 30
  let y = 0
  REPLAY_STAGES.forEach((k) => {
    const list = main[k]
    const lines = Math.max(1, Math.ceil(list.length / perRow))
    const h = headH + lines * lineH + 6
    bands.push({ key: k, label: stageLabel(k), x: 0, y, w: width, h })
    list.forEach((n, j) => {
      const line = Math.floor(j / perRow)
      const inLine = Math.min(perRow, list.length - line * perRow)
      const col = j % perRow
      nodes[n.id] = { x: ((col + 1) * width) / (inLine + 1), y: y + headH + line * lineH + lineH / 2 }
    })
    y += h
  })
  let selfBand: Band | null = null
  if (hasSelf) {
    const all = REPLAY_STAGES.flatMap((k) => self[k])
    const lines = Math.max(1, Math.ceil(all.length / perRow))
    const h = 34 + lines * lineH
    selfBand = { key: 'self', label: 'system_self 自我泳道', x: 0, y: y + 10, w: width, h }
    all.forEach((n, j) => {
      const line = Math.floor(j / perRow)
      const inLine = Math.min(perRow, all.length - line * perRow)
      nodes[n.id] = { x: (((j % perRow) + 1) * width) / (inLine + 1), y: y + 10 + 34 + line * lineH + lineH / 2 - 8 }
    })
    y += h + 10
  }
  return { orientation, width, height: y, nodeR: 14, nodes, bands, selfBand }
}

export interface Bezier {
  p0: Point
  c1: Point
  c2: Point
  p1: Point
}

/** Curved edge between two node centres; bulges sideways when both share a column/row. */
export function edgeCurve(layout: ReplayLayout, edge: ReplayEdge): Bezier | null {
  const a = layout.nodes[edge.from]
  const b = layout.nodes[edge.to]
  if (!a || !b) return null
  const horizontal = layout.orientation === 'horizontal'
  const main = horizontal ? b.x - a.x : b.y - a.y
  if (Math.abs(main) < 1) {
    const bulge = 46
    return horizontal
      ? { p0: a, c1: { x: a.x + bulge, y: a.y }, c2: { x: b.x + bulge, y: b.y }, p1: b }
      : { p0: a, c1: { x: a.x, y: a.y + bulge }, c2: { x: b.x, y: b.y + bulge }, p1: b }
  }
  const k = main / 2
  return horizontal
    ? { p0: a, c1: { x: a.x + k, y: a.y }, c2: { x: b.x - k, y: b.y }, p1: b }
    : { p0: a, c1: { x: a.x, y: a.y + k }, c2: { x: b.x, y: b.y - k }, p1: b }
}

const lerp = (a: Point, b: Point, t: number): Point => ({ x: a.x + (b.x - a.x) * t, y: a.y + (b.y - a.y) * t })

/** De Casteljau split: the part of the curve from 0 to t, its end point and tangent there. */
export function splitAt(c: Bezier, t: number): { head: Bezier; point: Point; tangent: Point } {
  const p01 = lerp(c.p0, c.c1, t)
  const p12 = lerp(c.c1, c.c2, t)
  const p23 = lerp(c.c2, c.p1, t)
  const p012 = lerp(p01, p12, t)
  const p123 = lerp(p12, p23, t)
  const point = lerp(p012, p123, t)
  const dx = p123.x - p012.x
  const dy = p123.y - p012.y
  const len = Math.hypot(dx, dy) || 1
  return { head: { p0: c.p0, c1: p01, c2: p012, p1: point }, point, tangent: { x: dx / len, y: dy / len } }
}

const f = (n: number) => Math.round(n * 10) / 10

export function pathOf(c: Bezier): string {
  return `M${f(c.p0.x)} ${f(c.p0.y)} C${f(c.c1.x)} ${f(c.c1.y)} ${f(c.c2.x)} ${f(c.c2.y)} ${f(c.p1.x)} ${f(c.p1.y)}`
}

/** Fraction of an edge drawn before a privacy or self-terminal block stops it. */
export const BLOCK_STOP = 0.55
