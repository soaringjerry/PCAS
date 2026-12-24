import { curvedEdgeGeometry, hashSeed } from '../../graph/layout'
import { REPLAY_STAGES, type ObserveReplayBundle, type ReplayEdge, type ReplayNode, type ReplayStageKey } from './types'

export type ReplayOrientation = 'horizontal' | 'vertical'
export interface Point { x: number; y: number }
export interface Star extends Point { r: number }
export type Orbit = ReplayStageKey | 'self'

export interface ReplayLayout {
  orientation: ReplayOrientation
  width: number
  height: number
  origin: Point
  pitch: number
  nodes: Record<string, Star>
  clusters: Partial<Record<Orbit, Point>>
  overflow: Partial<Record<Orbit, ReplayNode[]>>
  selfBand: { y: number; path: string } | null
}

export function orientationFor(containerWidth: number): ReplayOrientation {
  return containerWidth >= 600 ? 'horizontal' : 'vertical'
}

function radius(n: ReplayNode) {
  if (n.kind === 'round') return 18
  if (n.kind === 'tool') return 13
  if (n.stage === 'origin') return 20
  if (n.stage === 'assemble' || n.kind === 'entity') return 15
  return 11 + 4 * (n.score ?? 0.35)
}

/** Stable slots for the whole recording. Seeking never moves an existing star.
 * Reserve space for each label, verdict and overflow pill before drawing edges. */
export function layoutReplay(bundle: ObserveReplayBundle, orientation: ReplayOrientation, available = 1000): ReplayLayout {
  const mobile = orientation === 'vertical'
  const groups: Record<Orbit, ReplayNode[]> = { origin: [], expand: [], guard: [], sieve: [], assemble: [], rounds: [], self: [] }
  for (const n of bundle.nodes) groups[n.lane === 'self' ? 'self' : n.stage].push(n)
  for (const group of Object.values(groups)) group.sort((a, b) => a.atMs - b.atMs)
  const count = REPLAY_STAGES.filter((key) => key !== 'rounds').reduce((sum, k) => sum + Math.min(11, groups[k].length), 0)
  const pitch = mobile ? 94 : 116
  const density = Math.max(1, Math.sqrt(count / (mobile ? 16 : 26)))
  let width = Math.round((mobile ? 400 : Math.max(960, Math.min(1280, available))) * density)
  const aggregate = groups.assemble.length > 1 && groups.assemble[0].kind === 'prompt'
  const guardY = 165 + 83 * Math.ceil(Math.max(0, Math.min(11, groups.expand.length) - 2) / 4)
  const sieveY = guardY + (groups.guard.length ? 88 : 0)
  const outerY = sieveY + (groups.sieve.length || aggregate ? 88 : 0)
  const selfCount = groups.self.length
  const gap = mobile ? 75 : 80
  // Expand the virtual bounds for unusually dense imports, keeping the CSS stage fixed.
  let height = mobile
    ? Math.max(Math.round(496 * density), outerY + (selfCount ? 194 : 138))
    : Math.round(520 * density)
  let floor = height - (selfCount ? 146 : 58)
  const origin = mobile ? { x: width / 2, y: 62 } : { x: 230, y: 260 }
  const nodes: ReplayLayout['nodes'] = Object.create(null)
  const clusters: ReplayLayout['clusters'] = {}
  const overflow: ReplayLayout['overflow'] = {}
  const occupied: Point[] = []
  const selfBand = () => selfCount ? {
    y: height - 110,
    path: mobile
      ? `M 8 ${height - 118} Q ${width / 2} ${height - 45} ${width - 6} ${height - 115}`
      : `M 48 ${height - 126} Q ${width * 0.34} ${height + 14} ${width * 0.72} ${height - 105}`,
  } : null

  function ideal(k: Orbit, i: number, size: number): Point {
    if (k === 'assemble' && aggregate) {
      if (!i) return mobile ? { x: width / 2, y: sieveY } : { x: width * 0.69, y: 231 }
      i--
      size--
    }
    const t = size === 1 ? 0.5 : i / (size - 1)
    const arc = Math.sin(Math.PI * t)
    if (k === 'origin' && !i) return origin
    if (k === 'self') {
      const x = mobile ? 53 + t * (width - 106) : 65 + t * (width - 370)
      return { x, y: height - 95 + 12 * arc }
    }
    if (k === 'expand' || k === 'origin') {
      if (mobile) {
        if (i < 2) return { x: i ? width - 57 : 57, y: 83 }
        const col = (i - 2) % 4
        const row = Math.floor((i - 2) / 4)
        const columns = Math.min(4, size - 2 - row * 4)
        const x = width / 2 + (col - (columns - 1) / 2) * 98
        return { x, y: 145 + row * 78 + Math.abs(x - width / 2) / 10 }
      }
      const a = -2.62 + 5.04 * t
      return { x: origin.x + Math.cos(a) * 168, y: origin.y + Math.sin(a) * 154 }
    }
    if (k === 'guard' && !i) {
      return mobile ? { x: width / 2, y: guardY } : { x: width * 0.51, y: 221 }
    }
    if (k === 'guard') {
      return mobile
        ? { x: i % 2 ? 60 : width - 60, y: guardY - 2 }
        : { x: width * 0.46, y: i % 2 ? 72 : 363 }
    }
    const outer = k === 'assemble'
    return mobile
      ? { x: 52 + t * (width - 104), y: (outer ? outerY : sieveY) + arc * 12 }
      : { x: width * ((outer ? 0.83 : 0.64) + 0.09 * arc), y: 61 + t * (floor - 95) }
  }

  function reserve(target: Point): Point | undefined {
    const left = pitch / 2 + 3
    const right = width - left
    const top = 31
    const bottom = floor - 30
    const x = Math.max(left, Math.min(right, target.x))
    const y = Math.max(top, Math.min(bottom, target.y))
    const free = (x: number, y: number) =>
      !occupied.some((p) => Math.abs(p.x - x) < pitch && Math.abs(p.y - y) < gap)
    if (free(x, y)) return { x, y }
    // Find the nearest clear space in the same orbit's region, including the perimeter.
    let best: Point | undefined
    let distance = Infinity
    for (let py = top; py <= bottom; py += 5) {
      for (let px = left; px <= right; px += 5) {
        const d = (x - px) ** 2 + (y - py) ** 2
        if (d < distance && free(px, py)) {
          best = { x: px, y: py }
          distance = d
        }
      }
    }
    return best
  }

  // Protect the end points and privacy markers before filling the intermediate orbits.
  const order: Orbit[] = ['origin', 'assemble', 'guard', 'expand', 'sieve', 'rounds', 'self']
  for (const k of order) {
    const list = groups[k]
    if (k === 'rounds' && list.length) {
      // Keep the first five orbits stable. Sweep up from Tail on desktop,
      // down on narrow screens. Each fan owns its rows, including labels.
      const hubs = list.filter((n) => n.kind === 'round').sort((a, b) => Number(a.attrs?.round) - Number(b.attrs?.round))
      const rows: ReplayNode[][] = []
      const columns = mobile ? Math.floor((width - 4) / pitch) : 3
      const fan = (stars: ReplayNode[]) => {
        for (let i = 0; i < stars.length; i += columns) rows.push(stars.slice(i, i + columns))
      }
      const pending = new Set(list.filter((n) => n.kind !== 'round'))
      for (const hub of hubs) {
        rows.push([hub])
        const tools = [...pending].filter((n) => n.attrs?.round === hub.attrs?.round)
        for (const n of tools) pending.delete(n)
        fan(tools)
      }
      // Older imports may carry ungrouped nodes. Keep their overflow reachable.
      const loose = [...pending]
      fan(loose.slice(0, 10))
      if (loose.length > 10) {
        overflow.rounds = loose.slice(10)
        rows.push([loose[10]])
      }
      const span = Math.max(2, ...rows.map((row) => row.length)) * pitch + 24
      const left = mobile ? 0 : width
      if (!mobile) width += span
      const middle = (left + width) / 2
      const firstY = mobile ? floor + 65 : 42
      const step = mobile ? 88 : Math.max(88, (floor - 76) / Math.max(1, rows.length - 1))
      const lastY = firstY + (rows.length - 1) * step
      height += Math.max(0, Math.ceil(lastY + 42 - floor))
      rows.forEach((row, i) => {
        const t = i / Math.max(1, rows.length - 1)
        const arc = mobile ? Math.cos(t * Math.PI) : -Math.cos(t * Math.PI * 2)
        const slack = (width - left - row.length * pitch) / 2 - 3
        const cx = middle + arc * Math.min(slack, pitch * 0.52)
        row.forEach((star, j) => {
          const offset = j - (row.length - 1) / 2
          const x = Math.round(cx) + offset * pitch
          const y = (mobile ? firstY + i * step : lastY - i * step) + Math.abs(offset) * 6
          if (star === loose[10]) clusters.rounds = { x, y }
          else nodes[star.id] = { x, y, r: radius(star) }
        })
      })
      continue
    }
    const limit = k === 'self' ? (mobile ? 3 : Math.min(10, Math.floor((width - 370) / pitch))) : 10
    const slots = Math.min(limit + 1, list.length)
    for (let i = 0; i < slots; i++) {
      const target = ideal(k, i, slots)
      let point = k === 'self' ? target : reserve(target)
      if (!point) {
        // A packed import can need an extra row to keep the last labels readable.
        height += gap
        floor += gap
        point = { x: width / 2, y: floor - 30 }
      }
      occupied.push(point)
      if (i === limit) {
        clusters[k] = point
        overflow[k] = list.slice(i)
        break
      }
      nodes[list[i].id] = { ...point, r: radius(list[i]) }
    }
  }
  return { orientation, width, height, origin, pitch, nodes, clusters, overflow, selfBand: selfBand() }
}

/** Use the Knowledge Graph quadratic curves. Terminals stop short of the
 * destination, or just outside the self star for outgoing diary edges. */
export function edgeCurve(layout: ReplayLayout, edge: ReplayEdge) {
  const a = layout.nodes[edge.from]
  const b = layout.nodes[edge.to]
  if (!a || !b) return null
  const seed = hashSeed(edge.id)
  const curve = curvedEdgeGeometry(a.x, a.y, b.x, b.y, b.r, seed, true)
  if (!edge.blocked) return { d: curve.d, p1: b, angle: 0 }
  const self = edge.blocked.reason === 'self_terminal'
  const outgoing = self && layout.selfBand && a.y >= layout.selfBand.y
  const length = Math.hypot(b.x - a.x, b.y - a.y) || 1
  const clearance = Math.min(0.45, 40 / length)
  const t = outgoing ? clearance : 1 - clearance
  const p1 = { x: a.x + (b.x - a.x) * t, y: a.y + (b.y - a.y) * t }
  const { d, lx, ly } = curvedEdgeGeometry(a.x, a.y, p1.x, p1.y, 0, seed, false)
  // Recover the quadratic control point from the midpoint for the terminal tangent.
  const angle = Math.atan2(3 * p1.y + a.y - 4 * ly, 3 * p1.x + a.x - 4 * lx) * 180 / Math.PI
  return { d, p1, angle }
}
