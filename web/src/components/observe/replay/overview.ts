import { estimateTextWidth } from '../../graph/layout'
import type { Caption, MapLayout } from './skyLayout'
import type { Point } from './routes'

export const needsOverview = (count: number, scale: number, detailed: boolean) =>
  count >= 48 && scale < (detailed ? 0.84 : 0.94)

type Site = MapLayout['sites'][number] & {
  delivery?: string
  placement?: { layer?: string }
  context?: { source?: string; reason?: string }
  route: string
}

// Text must remain readable on screen even when the map is fitted at 30–50%.
// This pass chooses captions only. It never changes coordinates, hit targets,
// identities, edges or which stations have appeared at the current cursor.
export function overviewLabels(
  map: MapLayout,
  visible: Site[],
  zoom: number,
  detailed: boolean,
  focus: string | undefined,
  priority: Set<string>,
) {
  const scale = Math.min(4, 0.94 / zoom)
  const labels = new Map<string, Caption>()
  const limit = Math.max(5, Math.floor((map.width * map.height * zoom ** 2) / (detailed ? 26500 : 47000)))
  const points = [map.hub, ...map.probes, map.guard, map.diary, ...map.sites]
  const clamp = (x: number, edge: number, end: number) => Math.max(edge, Math.min(x, end - edge))
  const local = (p: Point, id: string, width: number, height: number, pinned = false) => {
    const w = width * scale,
      h = height * scale
    const gap = (id === 'hub' ? 26 : 15) * scale
    const xSign = p.x < map.hub.x ? -1 : 1
    const ySign = p.y < map.hub.y ? -1 : 1
    let best: Caption | undefined
    let least = Infinity
    // Prefer the outside of each branch, then its flanks. Text may cross a
    // faint wire, but shouldn't cover another station or another caption.
    const directions = [
      [xSign, 0],
      [0, ySign],
      [0, -ySign],
      [-xSign, 0],
      [xSign, ySign],
      [xSign, -ySign],
      [-xSign, ySign],
      [-xSign, -ySign],
    ]
    // At high density the nearest gap may be slightly off-axis.
    if (pinned)
      for (const ratio of [0.45, 0.7, 1.4, 1.8, 2.3]) {
        for (const sign of [1, -1])
          directions.push([1, ratio * sign], [-1, ratio * sign], [ratio * sign, 1], [ratio * sign, -1])
      }
    // A three-line tool caption needs a larger gap than a memory name.
    // Sweep outward along the branch before accepting a covered station.
    const tool = pinned && map.probes.some((probe) => probe === p)
    if (tool)
      for (const reach of [1.4, 1.8, 2.2, 2.6, 3, 3.4])
        for (const shift of [0, 0.5, -0.5, 1, -1, 1.5, -1.5, 2, -2, 3, -3])
          directions.push(
            [xSign * reach, shift],
            [shift, ySign * reach],
            [-xSign * reach, shift],
            [shift, -ySign * reach],
          )
    for (const [dx, dy] of directions) {
      const x = clamp(p.x + dx * (w / 2 + gap), w / 2 + 6 * scale, map.width)
      const y = clamp(p.y + dy * (h / 2 + gap), h / 2 + 6 * scale, map.height)
      let loss = 0
      for (const a of labels.values()) {
        const ix = (w + a.width) / 2 + 7 * scale - Math.abs(x - a.x)
        const iy = (h + a.height) / 2 + 5 * scale - Math.abs(y - a.y)
        if (ix > 0 && iy > 0) loss += ix * iy + 10000
      }
      if (loss >= least) continue
      for (const a of points) {
        const dx = Math.max(0, Math.abs(x - a.x) - w / 2)
        const dy = Math.max(0, Math.abs(y - a.y) - h / 2)
        const r = (a === map.hub ? 19 : 8) * scale
        if (dx * dx + dy * dy < r * r) {
          loss += a === p ? 5000 : (r * r - dx * dx - dy * dy) / (r * r)
          // If there is no clear spot, keep collisions at the margin.
          if (tool) loss += Math.max(0, Math.min(w / 2 - Math.abs(x - a.x), h / 2 - Math.abs(y - a.y))) / scale
          if (!pinned || loss >= least) break
        }
      }
      if (loss < least) {
        least = loss
        best = { x, y, width: w, height: h }
        if (!loss) break
      }
    }
    if (best && (pinned || least === 0)) labels.set(id, best)
  }
  local(map.hub, 'hub', 111, 39, true)
  for (const [i, probe] of map.probes.entries()) local(probe, map.tools[i].id, 142, 56, true)
  if (map.labels.has('vault')) local(map.guard, 'vault', 120, 40, true)
  if (map.labels.has('diary')) local(map.diary, 'diary', 122, 40, true)
  // Interleave different observed outcomes instead of choosing the first N
  // records, which are often all entity lookups. Favor the inspected path.
  const counts = new Map<string, number>()
  const ranked = visible
    .map((s) => {
      const family =
        s.delivery === 'sent'
          ? 'sent-' + s.placement?.layer
          : s.delivery === 'dropped'
            ? 'out-' + s.context?.reason
            : (s.n.reviewPath ?? s.context?.source ?? s.route)
      const index = counts.get(family) ?? 0
      counts.set(family, index + 1)
      const weight = s.delivery === 'sent' ? 3 : s.delivery === 'dropped' ? 2 : 1
      const score = s.n.id === focus ? -3 : priority.has(s.n.id) ? -2 : (index + 1) / weight
      return { s, score }
    })
    .sort((a, b) => a.score - b.score)
  const max = limit + labels.size
  for (const { s } of ranked) {
    if (labels.size >= max) break
    const width = Math.min(135, Math.max(detailed ? 117 : 104, estimateTextWidth(s.n.label, 14) + 6))
    local(s, s.n.id, width, detailed ? 54 : 37, s.n.id === focus)
  }
  return { labels, scale }
}
