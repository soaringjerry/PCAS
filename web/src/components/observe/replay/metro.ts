import type { Point } from './routes'

const distance = (a: Point, b: Point) => Math.hypot(b.x - a.x, b.y - a.y)
const delta = (a: Point, b: Point) => ({ x: b.x - a.x, y: b.y - a.y })
const dot = (a: Point, b: Point) => a.x * b.x + a.y * b.y
const cross = (a: Point, b: Point) => a.x * b.y - a.y * b.x
const directions = [
  { x: 1, y: 0 },
  { x: 0, y: 1 },
  { x: 1, y: 1 },
  { x: 1, y: -1 },
]

export type Branch = { key: string; tip: Point; reverseKey?: string }
type Run = { prefix: Point[]; end: Point; cost: number }

// A tree is local to one operation at one common endpoint. Its forks are
// geometric bends only. Every returned path still has the two recorded ends.
export function metroTree(root: Point, leaves: Branch[], obstacles: Point[]) {
  const tracks = new Map<string, Point[]>()
  const runs: Run[] = []
  const clearance = (start: Point, end: Point, tip: Point) => {
    const d = delta(start, end)
    const size = dot(d, d)
    let penalty = 0
    for (const p of obstacles) {
      if (p === root || p === tip) continue
      if (
        p.x < Math.min(start.x, end.x) - 24 ||
        p.x > Math.max(start.x, end.x) + 24 ||
        p.y < Math.min(start.y, end.y) - 24 ||
        p.y > Math.max(start.y, end.y) + 24
      )
        continue
      const t = Math.min(1, Math.max(0, dot(delta(start, p), d) / (size || 1)))
      const r = Math.hypot(p.x - start.x - d.x * t, p.y - start.y - d.y * t)
      if (r < 22) penalty += (22 - r) ** 2 * 2
    }
    return penalty
  }
  const sorted = leaves.slice().sort((a, b) => distance(root, b.tip) - distance(root, a.tip))
  for (const { key, tip } of sorted) {
    const dx = tip.x - root.x,
      dy = tip.y - root.y
    const vertical = Math.abs(dy) > Math.abs(dx)
    const u = Math.abs(vertical ? dy : dx),
      v = Math.abs(vertical ? dx : dy)
    const point = (x: number, y: number) => ({
      x: root.x + Math.sign(dx) * (vertical ? y : x),
      y: root.y + Math.sign(dy) * (vertical ? x : y),
    })
    const direct = distance(root, tip)
    let best: Point[] = [],
      score = Infinity,
      split = 0,
      prior = 0
    // Prefer long cardinal runs to the hub over a diagonal starburst.
    const consider = (prefix: Point[], cost: number, suffix: Point[], startPenalty = 0) => {
      let value = startPenalty + cost * 0.19 + (suffix.length - 1) * 16
      let a = prefix[prefix.length - 1]
      for (const b of suffix) {
        const length = distance(a, b)
        value += length + Math.max(0, 26 - length) * 0.8
        if (value >= score) return
        value += clearance(a, b, tip)
        a = b
      }
      if (value < score) {
        score = value
        split = prefix.length - 1
        prior = cost
        best = [...prefix, ...suffix]
      }
    }
    for (const reach of [v, v * 0.58, v * 0.3, 0]) {
      const lead = u - reach
      if (lead < Math.min(60, u * 0.36)) continue
      consider([root], 0, [...(v ? [point(lead, 0)] : []), ...(reach && reach < v ? [point(u, reach)] : []), tip], 90)
    }
    // Project a new leaf onto the existing runs in all eight directions.
    // Never join at a station or route through a sibling as a transfer.
    for (const { prefix, end, cost } of runs) {
      const start = prefix[prefix.length - 1]
      const d = delta(start, end)
      const len = distance(start, end)
      if (len < 58 || cost > direct * 1.28) continue
      for (const axis of directions) {
        const det = cross(d, axis)
        if (!det) continue
        const t = cross(delta(start, tip), axis) / det
        if (t * len < 30 || (1 - t) * len < 28) continue
        const join = { x: start.x + t * d.x, y: start.y + t * d.y }
        const branch = delta(join, tip)
        const length = distance(join, tip)
        const shared = cost + t * len
        if (length < 28 || dot(branch, d) < -0.01 || shared + length > direct * 1.47) continue
        const turn = dot(branch, d) < 0.1 ? 34 : 0
        if (shared * 0.19 + length + turn < score) consider([...prefix, join], shared, [tip], turn)
      }
    }
    if (!best.length) best = [root, tip]
    tracks.set(key, best)
    for (let i = split + 1; i < best.length; i++) {
      runs.push({ prefix: best.slice(0, i), end: best[i], cost: prior })
      prior += distance(best[i - 1], best[i])
    }
  }
  return tracks
}
