import { REPLAY_STAGES, type ObserveReplayBundle, type ReplayEdge, type ReplayNode, type ReplayStageKey } from './types'

export type ReplayOrientation = 'horizontal' | 'vertical'
export interface Point { x: number; y: number }
export interface ChipBox extends Point {
  w: number
  h: number
  r: number
}
export type Orbit = ReplayStageKey | 'self'

export interface ReplayColumnMeta {
  key: ReplayStageKey
  index: number
  title: string
  x: number
  width: number
}

export interface ReplayLayout {
  orientation: ReplayOrientation
  width: number
  height: number
  origin: Point
  pitch: number
  columns: ReplayColumnMeta[]
  nodes: Record<string, ChipBox>
  clusters: Partial<Record<Orbit, ChipBox>>
  overflow: Partial<Record<Orbit, ReplayNode[]>>
  selfRail: { x: number; y: number; width: number; height: number } | null
}

const COLUMN_TITLES: Record<ReplayStageKey, string> = {
  origin: '01 触发输入',
  expand: '02 图谱与记忆召回',
  guard: '03 隐私与自我闸门',
  sieve: '04 证据快筛',
  assemble: '05 四段前缀总线',
  rounds: '06 多轮工具回路',
}

export function orientationFor(containerWidth: number): ReplayOrientation {
  return containerWidth >= 600 ? 'horizontal' : 'vertical'
}

function chipDimensions(node: ReplayNode, mobile: boolean): { w: number; h: number } {
  const w = mobile ? 268 : node.stage === 'assemble' ? 202 : node.stage === 'guard' ? 204 : node.stage === 'origin' ? 182 : 196
  const h = node.stage === 'origin' ? 48 : node.stage === 'assemble' ? 46 : node.kind === 'round' ? 44 : 38
  return { w, h }
}

/** Deterministic 5/6-column Apple-Silicon-style left-to-right causal circuit layout.
 *  Every node is a structured module card inside its stage column — zero radial circles,
 *  zero overlapping labels, and a dedicated bottom violet rail for 1-hop system_self notes. */
export function layoutReplay(
  bundle: ObserveReplayBundle,
  orientation: ReplayOrientation,
  available = 1120,
): ReplayLayout {
  const mobile = orientation === 'vertical'
  const groups: Record<Orbit, ReplayNode[]> = {
    origin: [],
    expand: [],
    guard: [],
    sieve: [],
    assemble: [],
    rounds: [],
    self: [],
  }
  for (const n of bundle.nodes) {
    groups[n.lane === 'self' ? 'self' : n.stage].push(n)
  }
  for (const key of Object.keys(groups) as Orbit[]) {
    if (key === 'rounds') {
      groups.rounds.sort((a, b) => {
        const ra = Number(a.attrs?.round ?? 0)
        const rb = Number(b.attrs?.round ?? 0)
        if (ra !== rb) return ra - rb
        if (a.kind !== b.kind) return a.kind === 'round' ? -1 : 1
        return a.atMs - b.atMs
      })
    } else if (key !== 'assemble') {
      groups[key].sort((a, b) => a.atMs - b.atMs)
    }
  }

  const hasRounds = groups.rounds.length > 0 || bundle.stages.some((s) => s.key === 'rounds')
  const activeStages: ReplayStageKey[] = hasRounds
    ? REPLAY_STAGES
    : REPLAY_STAGES.filter((s) => s !== 'rounds')

  const nodes: Record<string, ChipBox> = Object.create(null)
  const clusters: ReplayLayout['clusters'] = {}
  const overflow: ReplayLayout['overflow'] = {}
  const maxPerCol: Record<Orbit, number> = {
    origin: 3,
    expand: 7,
    guard: 5,
    sieve: 6,
    assemble: 6,
    rounds: 8,
    self: 4,
  }

  if (mobile) {
    const width = 380
    const cx = width / 2
    let cursorY = 34
    const columns: ReplayColumnMeta[] = []

    for (let idx = 0; idx < activeStages.length; idx++) {
      const stage = activeStages[idx]
      columns.push({ key: stage, index: idx + 1, title: COLUMN_TITLES[stage], x: cx, width: width - 32 })
      cursorY += 26
      const list = groups[stage]
      const cap = maxPerCol[stage]
      const shown = list.slice(0, cap)
      const rest = list.slice(cap)
      for (const n of shown) {
        const { w, h } = chipDimensions(n, true)
        nodes[n.id] = { x: cx, y: cursorY + h / 2, w, h, r: h / 2 }
        cursorY += h + 10
      }
      if (rest.length > 0) {
        overflow[stage] = rest
        clusters[stage] = { x: cx, y: cursorY + 17, w: 268, h: 34, r: 17 }
        cursorY += 44
      }
      cursorY += 14
    }

    let selfRail: ReplayLayout['selfRail'] = null
    if (groups.self.length > 0) {
      const railTop = cursorY + 4
      cursorY += 34
      const shown = groups.self.slice(0, maxPerCol.self)
      const rest = groups.self.slice(maxPerCol.self)
      for (const n of shown) {
        nodes[n.id] = { x: cx, y: cursorY + 19, w: 268, h: 38, r: 19 }
        cursorY += 48
      }
      if (rest.length > 0) {
        overflow.self = rest
        clusters.self = { x: cx, y: cursorY + 17, w: 268, h: 34, r: 17 }
        cursorY += 44
      }
      selfRail = { x: 18, y: railTop, width: width - 36, height: cursorY - railTop + 8 }
      cursorY += 16
    }

    const firstOrigin = groups.origin[0] ? nodes[groups.origin[0].id] : { x: cx, y: 68 }
    return {
      orientation,
      width,
      height: Math.max(420, cursorY + 20),
      origin: { x: firstOrigin.x, y: firstOrigin.y },
      pitch: 48,
      columns,
      nodes,
      clusters,
      overflow,
      selfRail,
    }
  }

  // Desktop horizontal 5/6-column silicon pipeline
  const colCount = activeStages.length
  const baseWidth = hasRounds ? 1420 : 1200
  const width = Math.max(baseWidth, Math.min(1480, Math.round(available)))
  const padX = 20
  const colSpan = (width - padX * 2) / colCount
  const headerH = 42
  const rowGap = 11

  const columns: ReplayColumnMeta[] = activeStages.map((key, idx) => ({
    key,
    index: idx + 1,
    title: COLUMN_TITLES[key],
    x: Math.round(padX + colSpan * idx + colSpan / 2),
    width: Math.round(colSpan),
  }))

  // Measure tallest column so every column centers cleanly along a unified horizontal bus axis
  let maxColBodyH = 260
  const colSlices = new Map<ReplayStageKey, { shown: ReplayNode[]; rest: ReplayNode[]; bodyH: number }>()
  for (const col of columns) {
    const list = groups[col.key]
    const cap = maxPerCol[col.key]
    const shown = list.slice(0, cap)
    const rest = list.slice(cap)
    let hSum = 0
    for (const n of shown) {
      hSum += chipDimensions(n, false).h + rowGap
    }
    if (rest.length > 0) hSum += 34 + rowGap
    if (hSum > 0) hSum -= rowGap
    colSlices.set(col.key, { shown, rest, bodyH: hSum })
    if (hSum > maxColBodyH) maxColBodyH = hSum
  }

  const mainTop = headerH + 20
  const mainHeight = Math.max(296, maxColBodyH + 28)
  const busCenterY = mainTop + mainHeight / 2

  for (const col of columns) {
    const slice = colSlices.get(col.key)!
    let y = busCenterY - slice.bodyH / 2
    for (const n of slice.shown) {
      const { w, h } = chipDimensions(n, false)
      nodes[n.id] = { x: col.x, y: Math.round(y + h / 2), w, h, r: h / 2 }
      y += h + rowGap
    }
    if (slice.rest.length > 0) {
      overflow[col.key] = slice.rest
      clusters[col.key] = { x: col.x, y: Math.round(y + 17), w: 174, h: 34, r: 17 }
    }
  }

  // Dedicated bottom violet consciousness sub-rail positioned cleanly below main columns
  let selfRail: ReplayLayout['selfRail'] = null
  let totalHeight = mainTop + mainHeight + 22
  if (groups.self.length > 0) {
    const shown = groups.self.slice(0, maxPerCol.self)
    const rest = groups.self.slice(maxPerCol.self)
    const slotCount = shown.length + (rest.length > 0 ? 1 : 0)
    const railW = Math.min(width - padX * 2, Math.max(Math.round(colSpan * 2.5), slotCount * 226))
    const preferredX = Math.round(padX + colSpan * 0.72)
    const railX = Math.max(padX, Math.min(preferredX, width - padX - railW))
    const railY = mainTop + mainHeight + 16
    const railH = 96
    const slotSpan = railW / Math.max(1, slotCount)
    shown.forEach((n, idx) => {
      const x = Math.round(railX + slotSpan * idx + slotSpan / 2)
      nodes[n.id] = { x, y: railY + 64, w: Math.min(208, Math.round(slotSpan - 18)), h: 36, r: 18 }
    })
    if (rest.length > 0) {
      overflow.self = rest
      const x = Math.round(railX + slotSpan * shown.length + slotSpan / 2)
      clusters.self = { x, y: railY + 64, w: Math.min(172, Math.round(slotSpan - 18)), h: 34, r: 17 }
    }
    selfRail = { x: railX, y: railY, width: railW, height: railH }
    totalHeight = railY + railH + 18
  }

  const firstOrigin = groups.origin[0] ? nodes[groups.origin[0].id] : { x: columns[0].x, y: Math.round(busCenterY) }
  return {
    orientation,
    width,
    height: Math.round(totalHeight),
    origin: { x: firstOrigin.x, y: firstOrigin.y },
    pitch: Math.round(colSpan),
    columns,
    nodes,
    clusters,
    overflow,
    selfRail,
  }
}

/** Pin-to-pin silicon bus geometry:
 *  Exits the right I/O pad of source chip `a` and enters the left I/O pad of destination chip `b`
 *  with a smooth horizontal cubic-bezier S-curve. Terminal edges stop short with a crisp barrier cap. */
export function edgeCurve(layout: ReplayLayout, edge: ReplayEdge) {
  const a = layout.nodes[edge.from]
  const b = layout.nodes[edge.to]
  if (!a || !b) return null

  const mobile = layout.orientation === 'vertical'
  if (mobile) {
    const x1 = a.x
    const y1 = a.y + a.h / 2
    const x2 = b.x
    const fullY2 = b.y - b.h / 2
    const stopShort = Boolean(edge.blocked)
    const y2 = stopShort ? fullY2 - 14 : fullY2
    const my = (y1 + y2) / 2
    return {
      d: `M ${x1} ${y1} C ${x1} ${my}, ${x2} ${my}, ${x2} ${y2}`,
      p1: { x: x2, y: y2 },
      angle: 90,
    }
  }

  const intoSelfRail = Boolean(layout.selfRail && b.y >= layout.selfRail.y && a.y < layout.selfRail.y)
  if (intoSelfRail) {
    // Exit source chip's right I/O pin into the clean inter-column gutter,
    // then land vertically above the self chip cleanly below the rail header text.
    const x1 = a.x + a.w / 2
    const y1 = a.y
    const x2 = b.x
    const y2 = b.y - b.h / 2 - (edge.blocked ? 12 : 0)
    const cx1 = x1 + 30
    const cy1 = y1 + Math.max(24, Math.round((y2 - y1) * 0.35))
    const cx2 = x2
    const cy2 = y2 - 34
    return {
      d: `M ${x1} ${y1} C ${cx1} ${cy1}, ${cx2} ${cy2}, ${x2} ${y2}`,
      p1: { x: x2, y: y2 },
      angle: 90,
    }
  }

  const forward = b.x >= a.x
  const x1 = forward ? a.x + a.w / 2 : a.x - a.w / 2
  const y1 = a.y
  const targetPinX = forward ? b.x - b.w / 2 : b.x + b.w / 2
  const stopOffset = edge.blocked ? (forward ? -16 : 16) : 0
  const x2 = targetPinX + stopOffset
  const y2 = b.y
  const span = Math.max(36, Math.abs(x2 - x1) * 0.48)
  const cx1 = forward ? x1 + span : x1 - span
  const cx2 = forward ? x2 - span : x2 + span
  return {
    d: `M ${x1} ${y1} C ${cx1} ${y1}, ${cx2} ${y2}, ${x2} ${y2}`,
    p1: { x: x2, y: y2 },
    angle: forward ? 0 : 180,
  }
}
