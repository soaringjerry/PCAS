import { metroTree, type Branch } from './metro'
export type Point = { x: number; y: number }
const pair = ({ x, y }: Point) => x + ',' + y
const length = (a: Point, b: Point) => Math.hypot(a.x - b.x, a.y - b.y)
const towards = (a: Point, b: Point, d: number) => {
  const t = d / (length(a, b) || 1)
  return { x: a.x + (b.x - a.x) * t, y: a.y + (b.y - a.y) * t }
}

function draw(stops: Point[], toBrain = false, trunk?: string) {
  let d = 'M' + pair(stops[0]),
    start = stops[0],
    best = 0,
    arrow = ''
  for (let i = 1; i < stops.length; i++) {
    const prev = stops[i - 1],
      p = stops[i],
      next = stops[i + 1]
    const radius = next ? Math.min(22, length(prev, p) * 0.44, length(p, next) * 0.44) : 0
    const end = towards(p, prev, radius)
    d += ' L' + pair(end)
    const dist = length(start, end)
    // Place an input arrow on the first long branch before two returns merge.
    const tip = toBrain && best < 43 && dist > 43
    if ((dist > best && (!toBrain || best < 43)) || tip) {
      best = dist
      arrow =
        'translate(' +
        pair(tip ? towards(start, end, Math.min(44, dist * 0.56)) : towards(start, end, dist * 0.5)) +
        ') rotate(' +
        (Math.atan2(end.y - start.y, end.x - start.x) * 180) / Math.PI +
        ')'
    }
    if (next) {
      start = towards(p, next, radius)
      d += ' Q' + pair(p) + ' ' + pair(start)
    }
  }
  return { trunk, line: d, arrow: best > 17 ? arrow : '' }
}

// Walk each link with axis-aligned and 45° segments. The control points
// round a junction without changing the tangent of either straight segment.
function turns(a: Point, b: Point, lead: number, diagonalFirst: boolean) {
  const dx = b.x - a.x,
    dy = b.y - a.y
  const d = Math.min(Math.abs(dx), Math.abs(dy))
  const x = Math.sign(dx) * d,
    y = Math.sign(dy) * d
  const u = diagonalFirst ? x : dx - x,
    v = diagonalFirst ? y : dy - y
  const p = { x: a.x + u * lead, y: a.y + v * lead },
    q = { x: b.x - u * (1 - lead), y: b.y - v * (1 - lead) }
  if (!d || Math.abs(dx) === Math.abs(dy)) return [a, b]
  return [a, p, q, b].filter((s, i, all) => !i || length(all[i - 1], s) > 1e-6)
}

export function rail(a: Point, b: Point, bend: number) {
  return draw(turns(a, b, bend > 0 ? 0.62 : 0.38, false))
}

type Section = { a: Point; b: Point; family: string }
const cross = (a: Point, b: Point, p: Point) => (b.x - a.x) * (p.y - a.y) - (b.y - a.y) * (p.x - a.x)
function penalty(a: Point, b: Point, other: Section, family: string) {
  const { a: c, b: d } = other
  const u = cross(a, b, c),
    v = cross(a, b, d),
    w = cross(c, d, a),
    z = cross(c, d, b)
  if (u * v < -0.001 && w * z < -0.001) return 36
  if (Math.abs(u - v) > 0.001) return 0
  const len = length(a, b)
  const distance = Math.abs(u) / len
  if (distance > 9) return 0
  const along = (p: Point) => ((b.x - a.x) * (p.x - a.x) + (b.y - a.y) * (p.y - a.y)) / len
  const left = along(c),
    right = along(d)
  const overlap = Math.min(len, Math.max(left, right)) - Math.max(0, Math.min(left, right))
  if (overlap < 1) return 0
  // Branches of the same operation share a straight trunk. Unrelated
  // overlapping tracks would suggest a causal link where none was logged.
  if (distance < 0.001 && family === other.family && left < right) return -Math.min(14, overlap * 0.17)
  return 80 + overlap * 1.8
}

function nearStation(a: Point, b: Point, stations: Point[], from: Point, to: Point) {
  const dx = b.x - a.x,
    dy = b.y - a.y
  const l2 = dx * dx + dy * dy
  let loss = 0
  for (const p of stations) {
    if (p === from || p === to) continue
    const t = Math.max(0, Math.min(1, ((p.x - a.x) * dx + (p.y - a.y) * dy) / l2))
    const d = Math.hypot(p.x - a.x - dx * t, p.y - a.y - dy * t)
    if (d < 24) loss += (24 - d) ** 2
  }
  return loss
}

export function routePlanner(stations: Point[]) {
  const tracks = new Map<string, ReturnType<typeof rail>>()
  const sections: Section[] = []
  // Costs depend only on static world coordinates. Rewinding and filtering
  // use the same path, including the outbound and return legs of each call.
  function single(start: Point, end: Point, key: string, family: string, reverseKey?: string) {
    const count = stations.length
    let best = turns(start, end, 0.5, false),
      least = Infinity
    const attempt = (ps: Point[]) => {
      let score = (ps.length - 2) * 7
      for (let i = 1; i < ps.length; i++) {
        const a = ps[i - 1],
          b = ps[i]
        const l = length(a, b)
        if (l < 0.000001) return
        score += l * 0.095 + Math.max(0, 23 - l) * 0.25
        score += nearStation(a, b, stations, start, end)
        for (const s of sections) score += penalty(a, b, s, family)
      }
      if (score < least) {
        best = ps
        least = score
      }
    }
    if (count < 155) {
      for (const lead of [0, 1, 0.5, 0.33, 0.67, 0.2, 0.8]) {
        attempt(turns(start, end, lead, false))
        attempt(turns(start, end, lead, true))
      }
      // Shift the shared straight part when a third station occupies the
      // shortest route. Detours still use only the same eight directions.
      if (least > length(start, end) * 0.1 + 28) {
        const vertical = Math.abs(end.y - start.y) > Math.abs(end.x - start.x)
        const pt = (u: number, v: number) => (vertical ? { x: v, y: u } : { x: u, y: v })
        const [a, b] = vertical ? [start.y, end.y] : [start.x, end.x]
        const [p, q] = vertical ? [start.x, end.x] : [start.y, end.y]
        const sign = Math.sign(b - a)
        for (const offset of [-64, -36, -24, -13, 13, 24, 36, 64]) {
          for (const mid of [p + offset, q + offset]) {
            const m = Math.abs(mid - p),
              n = Math.abs(mid - q)
            if (m + n + 22 > Math.abs(b - a) || mid < 12 || !m || !n) continue
            attempt([start, pt(a + m * sign, mid), pt(b - n * sign, mid), end])
          }
        }
      }
    }
    for (let i = 1; i < best.length; i++) sections.push({ a: best[i - 1], b: best[i], family })
    tracks.set(key, draw(best, family === 'assembly'))
    if (reverseKey) tracks.set(reverseKey, draw(best.slice().reverse()))
  }
  const groups = new Map<Point, Map<string, Branch[]>>()
  function add(start: Point, end: Point, key: string, family: string, reverseKey?: string) {
    const root = family === 'assembly' || family === 'directory' ? end : start
    const group = groups.get(root) ?? new Map<string, Branch[]>()
    const leaves = group.get(family) ?? []
    leaves.push({ key, tip: root === start ? end : start, reverseKey })
    group.set(family, leaves)
    groups.set(root, group)
  }
  function finish() {
    for (const [root, group] of groups) {
      for (const [family, leaves] of group) {
        const incoming = family === 'assembly' || family === 'directory'
        if (family === 'dispatch' && leaves.length >= 2 && leaves.every((leaf) => leaf.tip.y < root.y - 80)) {
          const lift = Math.min(...leaves.map(({ tip }) => root.y - tip.y)) * 0.68
          for (const { key, tip, reverseKey } of leaves) {
            const offset = tip.x - root.x
            const run = Math.min(Math.abs(offset), lift * 0.68)
            const points = [
              root,
              { x: root.x, y: root.y - lift + run },
              { x: root.x + Math.sign(offset) * run, y: root.y - lift },
              { x: tip.x, y: root.y - lift },
              tip,
            ].filter((p, i, all) => !i || length(all[i - 1], p) > 0.001)
            for (let i = 1; i < points.length; i++) sections.push({ a: points[i - 1], b: points[i], family })
            tracks.set(key, draw(points, false, family))
            if (reverseKey) tracks.set(reverseKey, draw([...points].reverse(), true, family))
          }
          continue
        }
        if (leaves.length < 3) {
          for (const { key, tip, reverseKey } of leaves)
            single(incoming ? tip : root, incoming ? root : tip, key, family, reverseKey)
          continue
        }
        const paths = metroTree(root, leaves, stations)
        for (const { key, reverseKey } of leaves) {
          const points = paths.get(key)!
          const trunk =
            family + ':' + pair(root) + ':' + Math.sign(points[1].x - root.x) + ',' + Math.sign(points[1].y - root.y)
          for (let i = 1; i < points.length; i++) sections.push({ a: points[i - 1], b: points[i], family })
          tracks.set(key, draw(incoming ? [...points].reverse() : points, incoming, trunk))
          if (reverseKey) tracks.set(reverseKey, draw([...points].reverse(), true, trunk))
        }
      }
    }
  }
  return { tracks, sections, add, finish }
}
