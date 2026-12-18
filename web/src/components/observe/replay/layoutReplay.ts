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
  cardWidth: number
  overflow: Partial<Record<Band['key'], ReplayNode[]>>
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

export function layoutReplay(bundle: ObserveReplayBundle, orientation: ReplayOrientation, available = 1000): ReplayLayout {
  const horizontal = orientation === 'horizontal'
  const width = horizontal ? Math.max(600, available) : 360
  const colW = width / REPLAY_STAGES.length
  const cardWidth = horizontal ? Math.min(164, colW - 32) : 156
  const main = groupByStage(bundle.nodes.filter((n) => n.lane !== 'self'))
  const self = bundle.nodes.filter((n) => n.lane === 'self').sort(byTime)
  const nodes: Record<string, Point> = Object.create(null)
  const overflow: ReplayLayout['overflow'] = {}
  const bands: Band[] = []
  const rows = Math.min(8, Math.max(...REPLAY_STAGES.map((k) => main[k].length)))
  const mainH = Math.max(self.length ? 280 : 360, 70 + rows * 41)
  let y = 0

  function place(band: Band, list: ReplayNode[], columns: number, limit: number) {
    const shown = list.slice(0, limit)
    if (list.length > limit) overflow[band.key] = list.slice(limit)
    if (!shown.length) return
    const lines = Math.ceil(shown.length / columns)
    const step = Math.min(68, (band.h - 38 - (overflow[band.key] ? 32 : 4)) / lines)
    const top = 34 + (band.h - 38 - (overflow[band.key] ? 32 : 4) - step * lines) / 2
    shown.forEach((n, i) => {
      const line = Math.floor(i / columns)
      const count = Math.min(columns, shown.length - line * columns)
      nodes[n.id] = {
        x: band.x + ((i % columns + 0.5) * band.w) / count,
        y: band.y + top + step * (line + 0.5),
      }
    })
  }

  REPLAY_STAGES.forEach((key, i) => {
    const list = main[key]
    const label = bundle.stages.find((s) => s.key === key)?.label || STAGE_LABEL[key]
    const h = horizontal ? mainH : 44 + Math.max(1, Math.ceil(Math.min(8, list.length) / 2)) * 48 + (list.length > 8 ? 32 : 0)
    const band = { key, label, x: horizontal ? i * colW : 0, y, w: horizontal ? colW : width, h }
    bands.push(band)
    place(band, list, horizontal ? 1 : 2, 8)
    if (!horizontal) y += h + 8
  })

  if (horizontal) y = mainH
  let selfBand: Band | null = null
  if (self.length) {
    const columns = horizontal ? 5 : 2
    const h = 84 + (self.length > columns ? 32 : 0)
    selfBand = { key: 'self', label: 'system_self 自我泳道', x: 0, y: y + 6, w: width, h }
    place(selfBand, self, columns, columns)
    y += h + 6
  }
  return { orientation, width, height: y, cardWidth, nodes, bands, selfBand, overflow }
}

export interface Bezier {
  p0: Point
  c1: Point
  c2: Point
  p1: Point
}

// Anchor curves on the edges of the cards, keeping pulses and stop markers visible.
export function edgeCurve(layout: ReplayLayout, edge: ReplayEdge): Bezier | null {
  const a = layout.nodes[edge.from]
  const b = layout.nodes[edge.to]
  if (!a || !b) return null
  // Stop in the gutter next to the destination. A midpoint marker can be
  // covered by an intermediate card when a connection skips a stage.
  const self = layout.selfBand
  const acrossLanes = self && (a.y >= self.y) !== (b.y >= self.y)
  const horizontal = !acrossLanes && (layout.orientation === 'horizontal' ? a.x !== b.x : a.y === b.y)
  const gap = edge.blocked ? 13 : 0
  if (horizontal) {
    const sign = Math.sign(b.x - a.x)
    const p0 = { x: a.x + sign * layout.cardWidth / 2, y: a.y }
    const p1 = { x: b.x - sign * (layout.cardWidth / 2 + gap), y: b.y }
    const x = (p0.x + p1.x) / 2
    return { p0, c1: { x, y: a.y }, c2: { x, y: b.y }, p1 }
  }
  const sign = Math.sign(b.y - a.y)
  const p0 = { x: a.x, y: a.y + sign * 18 }
  const p1 = { x: b.x, y: b.y - sign * (18 + gap) }
  if (acrossLanes && edge.blocked?.reason === 'self_terminal') {
    p1.x = sign > 0 ? b.x : a.x
    p1.y = self.y + 30
  }
  const y = (p0.y + p1.y) / 2
  return { p0, c1: { x: p0.x, y }, c2: { x: p1.x, y }, p1 }
}

const f = (n: number) => Math.round(n * 10) / 10

export function pathOf(c: Bezier): string {
  return `M${f(c.p0.x)} ${f(c.p0.y)} C${f(c.c1.x)} ${f(c.c1.y)} ${f(c.c2.x)} ${f(c.c2.y)} ${f(c.p1.x)} ${f(c.p1.y)}`
}
