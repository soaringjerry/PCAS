import { deliveryTime } from './delivery'
import { toolMemories } from './evidence'
import { recordedRelations } from './recordedRelations'
import { retrievals } from './retrieval'
import type { Point } from './routes'
import type { ObserveReplayBundle, ReplayNode } from './types'
import type { MapScene } from './memoryMap'

type Pin = MapScene['points'][number]
type Clear = (target: Point, spacing: number, seed: number, spread?: number) => Point

// Only place call-local items. An atlas match always wins over the layout
// hint. These hints never contribute to retrieval, receipt or tool bindings.
export function metroPositions(
  b: ObserveReplayBundle,
  pins: Pin[],
  tools: ReplayNode[],
  width: number,
  height: number,
  center: Point,
  clear: Clear,
) {
  const hub = clear(center, 160, 2, 3)
  const occupied = new Set(pins.filter((p) => p.match).map((p) => p.node!.id))
  const vacant = (p: Pin) => !occupied.has(p.node!.id)
  const byId = new Map(pins.map((p) => [p.node!.id, p]))
  const put = (p: Pin, target: Point, spacing = 132) => {
    if (!vacant(p)) return
    Object.assign(p, clear(target, spacing, occupied.size * 2.39996))
    occupied.add(p.node!.id)
  }
  const point = (x: number, y: number) => ({ x: hub.x + x * width, y: hub.y + y * height })
  const rounds = [...new Set(tools.map((t) => t.attrs?.round))]
  const probes = tools.map((n, i) => {
    const batch = tools.filter((t) => t.attrs?.round === n.attrs?.round)
    const slot = batch.indexOf(n)
    const x =
      rounds.length === 1
        ? (i + 1) / (tools.length + 1) - 0.5
        : ((rounds.indexOf(n.attrs?.round) + (slot + 0.65) / (batch.length + 0.3)) / rounds.length - 0.5) * 0.94
    const target = point(x, -0.305 - 0.016 * Math.sin(slot * 2.3))
    const p = clear(target, 176, i, 3)
    return { ...p, above: p.y < hub.y }
  })
  // Alternate short feeder branches on either side of the input corridor.
  const sent = pins.filter((p) => vacant(p) && Number.isFinite(deliveryTime(b, p.node!.id)))
  const wing = Math.ceil(sent.length / 4)
  sent.forEach((p, i) => {
    const side = i % 2 ? 1 : -1
    const sign = p.node?.alias ? 1 : i % 4 > 1 ? 1 : -1
    const x = 0.115 + (0.335 * (Math.floor(i / 4) + (sign > 0 ? 0.42 : 0))) / wing
    const y = 0.065 + (0.075 * (1 + Math.sin(i * 1.567 + Math.floor(i / 4) * 3.8))) / 2
    put(p, point(side * x, sign * y), 132)
  })
  for (const [i, n] of tools.entries()) {
    const hits = toolMemories(b, n)
    hits.forEach((hit, j) => {
      const child = byId.get(hit.id)
      if (!child) return
      const angle = (j - (hits.length - 1) / 2) * 0.58 + (probes[i].x < hub.x ? -1.43 : 1.43)
      const reach = 147 + (j % 2) * 112
      const y = probes[i].y - reach * Math.cos(angle)
      const ceiling = hub.y - 0.24 * height
      put(child, { x: probes[i].x + reach * Math.sin(angle), y: Math.min(y, ceiling) }, 112)
    })
  }
  // The directory is a many-to-many index. Order its two sides by their
  // recorded neighbours so that common evidence can meet at an entity
  // without dragging unrelated items or moving library anchors.
  const directory = recordedRelations(b).filter((e) => e.source === 'plan_entity')
  if (directory.length >= 8) {
    const neighbors = new Map<string, string[]>()
    for (const { from, to } of directory) {
      neighbors.set(from, [...(neighbors.get(from) ?? []), to])
      neighbors.set(to, [...(neighbors.get(to) ?? []), from])
    }
    const layer = (ids: string[]) => [...new Set(ids)].map((id) => byId.get(id)!).filter(vacant)
    const claims = layer(directory.map((e) => e.from)),
      entities = layer(directory.map((e) => e.to))
    const x = new Map([...byId].filter(([, p]) => !vacant(p)).map(([id, p]) => [id, p.x]))
    const rank = (group: Pin[]) => {
      const weight = (p: Pin) => {
        const values = neighbors.get(p.node!.id)!.map((id) => x.get(id) ?? hub.x)
        return values.reduce((a, b) => a + b, 0) / values.length
      }
      group.sort((a, b) => weight(a) - weight(b))
      group.forEach((p, i) => x.set(p.node!.id, point(0.89 * ((i + 0.5) / group.length - 0.5), 0).x))
    }
    for (let i = 0; i < 5; i++) {
      rank(claims)
      rank(entities)
    }
    for (const group of [claims, entities])
      group.forEach((p, i) => {
        const y = (group === claims ? 0.25 : 0.398) + 0.054 * Math.sin(i * 2.39)
        put(p, { x: x.get(p.node!.id)!, y: hub.y + height * y }, 114)
      })
  }
  const routes = retrievals(b)
  const parents = new Map<string, string[]>()
  const connect = (a: string, b: string) => {
    parents.set(a, [...(parents.get(a) ?? []), b])
    parents.set(b, [...(parents.get(b) ?? []), a])
  }
  for (const { from, to } of recordedRelations(b)) connect(from, to)
  for (const { route, edge } of routes.values()) if (route === 'hop') connect(edge.from, edge.to)
  const active = pins
    .filter((p) => {
      const n = p.node!
      return vacant(p) && (parents.has(n.id) || routes.get(n.id)?.route === 'vector')
    })
    .sort((a, b) => (parents.get(b.node!.id)?.length ?? 0) - (parents.get(a.node!.id)?.length ?? 0))
  const walk = (start: Pin) => {
    const queue = [start]
    for (const p of queue) {
      const neighbors = parents.get(p.node!.id) ?? []
      for (const [index, id] of neighbors.entries()) {
        const child = byId.get(id)
        if (!child || !vacant(child)) continue
        const angle = index * 2.39996 + occupied.size * 0.33
        put(child, { x: p.x + Math.cos(angle) * 157, y: p.y + Math.sin(angle) * 142 }, 108)
        queue.push(child)
      }
    }
  }
  for (const p of pins) if (!vacant(p)) walk(p)
  let slot = 0
  for (const p of active) {
    if (!vacant(p)) continue
    put(p, point((((slot * 0.618034) % 1) - 0.5) * 0.8, 0.28 + 0.07 * Math.sin(slot * 2.39)), 177)
    walk(p)
    slot++
  }
  return { hub, probes, occupied }
}
