import { metroPositions } from './metroPositions'
import { recordedRelations } from './recordedRelations'
import { estimateTextWidth } from '../../graph/layout'
import { memoryScene, isMemory, type ReplayGraph } from './memoryMap'
import { routePlanner } from './routes'
import { deliveryTime } from './delivery'
import { retrievals } from './retrieval'
import { toolMemories, toolBranch } from './evidence'
import type { ObserveReplayBundle, ReplayNode } from './types'
import type { Point } from './routes'

export type Caption = Point & { width: number; height: number }
export type MapLayout = ReturnType<typeof skyLayout>['layout']
const distance = (a: Point, b: Point) => Math.hypot(a.x - b.x, a.y - b.y)
const limit = (x: number, min: number, max: number) => Math.max(min, Math.min(max, x))
const angle = Math.PI * (3 - Math.sqrt(5))
const unit = (key: string) =>
  Array.from(key).reduce((h, x) => (Math.imul(h, 31) + x.charCodeAt(0)) >>> 0, 193) / 4294967296
function average(points: Point[], fallback: Point) {
  if (!points.length) return fallback
  return {
    x: points.reduce((s, p) => s + p.x, 0) / points.length,
    y: points.reduce((s, p) => s + p.y, 0) / points.length,
  }
}

// The library determines where the stars are. These samples place only things
// without coordinates in that map (call-only references, tools and the request).
export function skyLayout(b: ObserveReplayBundle, graph: ReplayGraph | null, viewportW: number, viewportH: number) {
  const tools = b.nodes.filter(
    (n) => n.kind === 'tool' && n.lane === 'main' && n.drawer !== 'private' && n.drawer !== 'vault',
  )
  const count = b.nodes.filter(isMemory).length + tools.length + 3
  const mobile = viewportW < 660
  const w0 = Math.max(mobile ? 380 : 800, viewportW),
    h0 = Math.max(mobile ? 824 : 430, viewportH)
  const area = Math.max(1, (count * 19500) / (w0 * h0))
  const width = Math.ceil(w0 * area ** (mobile ? 0.15 : 0.5)),
    height = Math.ceil(h0 * area ** (mobile ? 0.85 : 0.5))
  const scene = memoryScene(b, graph, { width, height })
  const pins = scene.points.filter((p) => p.node)
  const center = { x: width * 0.5, y: height * (mobile ? 0.4 : 0.497) }
  const placed: Point[] = pins.filter((p) => p.match)
  const routes = retrievals(b)
  const byId = new Map(pins.map((p) => [p.node!.id, p]))

  const clear = (target: Point, spacing: number, seed: number, spread = 1) => {
    let best = target,
      least = Infinity
    const tries = count > 150 ? 45 : 170
    for (let i = 0; i <= tries; i++) {
      const radius = Math.sqrt(i) * spacing * 0.26
      const x = limit(target.x + Math.cos(seed + i * angle) * radius, 42, width - 42)
      const y = limit(target.y + Math.sin(seed + i * angle) * radius, 34, height - 38)
      const p = { x, y }
      let score = distance(target, p) * spread
      if (score >= least) continue
      for (const other of placed) {
        const d = distance(p, other)
        score += Math.max(0, spacing - d) ** 2 * 0.075 + Math.max(0, 42 - d) ** 2 * 3
        if (score >= least) break
      }
      if (score < least) {
        least = score
        best = p
      }
    }
    placed.push(best)
    return best
  }
  const metro = !mobile && count >= 48 ? metroPositions(b, pins, tools, width, height, center, clear) : undefined
  for (const p of pins) {
    const n = p.node!
    if (p.match || metro?.occupied.has(n.id)) continue
    const link = routes.get(n.id)
    const home = link?.route === 'hop' ? byId.get(link.edge.from) : undefined
    const seed = unit(n.graphKey || n.label) * Math.PI * 2 + unit(n.id) * angle * 3
    const origin = home ?? center
    const a = seed + unit(n.id + n.label) * Math.PI * 2
    const prior = home ? Math.min(165, width * 0.25) : width * (0.16 + unit(n.label + n.id) * 0.23)
    const reach = home ? Math.min(135, height * 0.31) : height * (0.15 + unit(n.id + 'sky') * 0.235)
    const spot = clear(
      { x: origin.x + Math.cos(a) * prior, y: origin.y + Math.sin(a) * reach },
      mobile ? 100 : 147,
      seed,
    )
    p.x = spot.x
    p.y = spot.y
  }
  const vectors = pins.filter((p) => routes.get(p.node!.id)?.route === 'vector')
  const centroid = average(vectors.length ? vectors : pins, center)
  const input =
    metro?.hub ??
    clear({ x: centroid.x * 0.24 + center.x * 0.76, y: centroid.y * 0.24 + center.y * 0.76 }, mobile ? 98 : 148, 2, 1.9)
  const hub = input
  const sites = pins.map((p) => ({
    n: p.node!,
    x: p.x,
    y: p.y,
    above: p.y < hub.y,
    size: routes.get(p.node!.id)?.route === 'vector' ? 15 : 11,
  }))
  const probes =
    metro?.probes ??
    tools.map((n, i) => {
      const found = toolMemories(b, n).flatMap((m) => byId.get(m.id) ?? [])
      const c = average(found, hub)
      const phase = found.length ? Math.atan2(c.y - hub.y, c.x - hub.x) : i * angle - 0.86
      const dest = { x: hub.x + Math.cos(phase) * width * 0.29, y: hub.y + Math.sin(phase) * height * 0.35 }
      const target = found.length ? { x: dest.x * 0.6 + c.x * 0.4, y: dest.y * 0.6 + c.y * 0.4 } : dest
      if (!mobile && Math.abs(target.y - hub.y) < height * 0.22) target.y = hub.y
      const p = clear(target, mobile ? 86 : 110, i + 0.45, 2.3)
      return { ...p, above: p.y < hub.y }
    })
  const guard = clear({ x: hub.x + width * (mobile ? 0 : 0.085), y: hub.y + height * 0.29 }, 90, 4, 3)
  const diary = clear({ x: hub.x, y: hub.y - height * 0.32 }, mobile ? 90 : 130, 3)
  const labels = new Map<string, Caption>()
  const items: { id: string; p: Point; w: number; h: number }[] = [
    { id: 'hub', p: hub, w: 98, h: 38 },
    ...probes.map((p, i) => ({ id: tools[i].id, p, w: 134, h: 54 })),
  ]
  if (b.nodes.some((n) => n.drawer === 'vault' && Number(n.attrs?.recordedCount) > 0))
    items.push({ id: 'vault', p: guard, w: 102, h: 40 })
  if (b.nodes.some((n) => n.lane === 'self' && n.attrs?.fromTool)) items.push({ id: 'diary', p: diary, w: 100, h: 42 })
  for (const p of sites) {
    const n = p.n,
      detail = dimensions(n, Number.isFinite(deliveryTime(b, n.id)))
    items.push({ id: n.id, p, w: detail.width, h: detail.height })
  }
  const stations = new Map(sites.map((site) => [site.n.id, site]))
  const { add, sections, tracks, finish } = routePlanner(items.map((item) => item.p))
  for (const [i, n] of tools.entries()) {
    add(hub, probes[i], 'out-' + n.id, metro ? 'dispatch' : 'tool-' + (n.attrs?.round ?? i), 'back-' + n.id)
  }
  if (items.some((item) => item.id === 'diary')) add(hub, diary, 'diary', 'diary')
  for (const s of sites) {
    const link = routes.get(s.n.id)
    if (link) add(stations.get(link.edge.from) ?? input, s, link.edge.id, link.route + ':' + link.edge.from)
  }
  for (const [i, n] of tools.entries()) {
    for (const ref of toolMemories(b, n)) {
      const site = stations.get(ref.id)
      const parent = toolBranch(b, n, ref)?.parent
      if (site)
        add(
          parent ? (stations.get(parent.id) ?? probes[i]) : probes[i],
          site,
          'source-' + n.id + '-' + ref.id,
          'sources-' + i,
        )
    }
  }
  for (const edge of recordedRelations(b)) {
    const from = stations.get(edge.from),
      to = stations.get(edge.to)
    if (!from || !to) continue
    if (edge.source === 'plan_entity') add(from, to, edge.id, 'directory')
    else add(from, to, edge.id, edge.source + ':' + edge.from)
  }
  const lock = b.nodes.find((n) => n.drawer === 'vault' && Number(n.attrs?.recordedCount) > 0)
  const block = lock && b.edges.find((e) => e.basis === 'recorded' && e.to === lock.id && e.blocked?.reason === 'vault')
  if (block) add(stations.get(block.from) ?? input, guard, 'vault', 'vault')
  for (const s of sites) {
    if (Number.isFinite(deliveryTime(b, s.n.id))) add(s, hub, 'sent-' + s.n.id, 'assembly')
  }
  finish()
  const blockers = items.map(({ p, id }) => ({ ...p, width: id === 'hub' ? 46 : 26, height: id === 'hub' ? 46 : 26 }))
  // Caption placement is independent of the cursor and includes future verdicts.
  const samples: Point[] = []
  for (const { a, b: z } of sections) {
    const steps = Math.min(items.length > 150 ? 5 : 64, Math.ceil(distance(a, z) / 9))
    for (let i = 1; i <= steps; i++)
      samples.push({ x: a.x + ((z.x - a.x) * i) / steps, y: a.y + ((z.y - a.y) * i) / steps })
  }
  for (const { p, id, w, h } of items) {
    const field = { width, height, blockers, samples, center: hub }
    const caption = placeCaption(p, id === 'hub' ? 27 : 18, w, h, field)
    labels.set(id, caption)
    blockers.push(caption)
  }
  return { scene, layout: { width, height, input, hub, tools, probes, sites, guard, diary, labels, tracks } }
}

function dimensions(n: ReplayNode, sent: boolean) {
  const name = estimateTextWidth(n.label, 14)
  if (n.context?.length) return { width: 158, height: 54 }
  const verdict = sent || !!n.alias || !!n.reviewPath || n.memorySource === 'tool'
  return { width: Math.ceil(Math.min(155, Math.max(name, sent ? 119 : verdict ? 101 : 66))) + 6, height: 54 }
}
function placeCaption(
  p: Point,
  gap: number,
  w: number,
  h: number,
  field: { width: number; height: number; blockers: Caption[]; samples: Point[]; center: Point },
) {
  const { width, height, blockers, samples, center } = field
  let best: Caption = { ...p, width: w, height: h },
    loss = Infinity
  const vertical = p.y < center.y ? -1 : 1,
    horizontal = p.x < center.x ? -1 : 1
  const candidates = [
    [0, vertical],
    [horizontal, 0],
    [-horizontal, 0],
    [0, -vertical],
    [horizontal, vertical],
    [-horizontal, vertical],
    [horizontal, -vertical],
    [-horizontal, -vertical],
  ]
  function test(x: number, y: number, preference: number) {
    const box = {
      x: limit(x, w / 2 + 5, width - w / 2 - 5),
      y: limit(y, h / 2 + 4, height - h / 2 - 4),
      width: w,
      height: h,
    }
    let cost = preference + distance(p, box) * 0.15
    if (cost >= loss) return
    for (const other of blockers) {
      const dx = (w + other.width) * 0.5 + 5 - Math.abs(box.x - other.x)
      if (dx <= 0) continue
      const dy = (h + other.height) * 0.5 + 4 - Math.abs(box.y - other.y)
      if (dy > 0) cost += 200 + dx * dy
      if (cost >= loss) return
    }
    for (const s of samples) {
      if (Math.abs(box.x - s.x) < w / 2 + 2 && Math.abs(box.y - s.y) < h / 2 + 2) cost += 14
      if (cost >= loss) return
    }
    best = box
    loss = cost
  }
  if (p === center) {
    for (const offset of [53, 67, 81, 95]) test(p.x, p.y + offset, -12)
  }
  candidates.forEach(([dx, dy], i) => test(p.x + dx * (w / 2 + gap), p.y + dy * (h / 2 + gap), i * 1.4))
  if (loss > 38) {
    for (let i = 0; i < (blockers.length > 160 ? 65 : 230); i++) {
      const radius = 45 + Math.sqrt(i) * 15
      test(p.x + radius * Math.cos(i * angle), p.y + radius * Math.sin(i * angle), 20 + radius * 0.15)
      if (loss < 53) break
    }
  }
  return best
}
