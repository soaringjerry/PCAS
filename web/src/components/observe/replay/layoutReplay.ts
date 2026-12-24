import { REPLAY_STAGES, type ObserveReplayBundle, type ReplayEdge, type ReplayNode, type ReplayStageKey } from './types'

export type ReplayOrientation = 'horizontal' | 'vertical'
export interface Point {
  x: number
  y: number
}
export interface ChipBox extends Point {
  w: number
  h: number
  r: number
  isFinalOutput?: boolean
  plate?: boolean
}
export type Orbit = ReplayStageKey | 'self'
export interface ReplayLayout {
  orientation: ReplayOrientation
  width: number
  height: number
  zones: { x: number; title: string }[]
  nodes: Record<string, ChipBox>
  clusters: Partial<Record<Orbit, ChipBox>>
  overflow: Partial<Record<Orbit, ReplayNode[]>>
}
export function orientationFor(width: number): ReplayOrientation {
  return width >= 600 ? 'horizontal' : 'vertical'
}
const ordered: Orbit[] = [...REPLAY_STAGES, 'self']
const box = (x: number, y: number, w = 94, h = 54, r = 7): ChipBox => ({ x, y, w, h, r })
const offset = (i: number, n: number) => i - (n - 1) / 2

/** The layout never adds memory associations. Clusters retain the original node IDs. */
export function layoutReplay(bundle: ObserveReplayBundle, orientation: ReplayOrientation, available = 1320): ReplayLayout {
  const groups: Record<Orbit, ReplayNode[]> = {
    origin: [],
    expand: [],
    guard: [],
    sieve: [],
    assemble: [],
    rounds: [],
    self: [],
  }
  const nodes: ReplayLayout['nodes'] = Object.create(null)
  const clusters: ReplayLayout['clusters'] = {}
  const overflow: ReplayLayout['overflow'] = {}
  for (const n of bundle.nodes) {
    const key = n.lane === 'self' ? 'self' : n.drawer === 'vault' || n.drawer === 'private' ? 'guard' : n.stage
    groups[key].push(n)
  }
  groups.expand.sort((a, b) => (b.score ?? 0) - (a.score ?? 0))
  groups.guard.sort((a, b) => Number(b.drawer === 'vault') - Number(a.drawer === 'vault'))
  groups.rounds.sort(
    (a, b) =>
      Number(a.attrs?.round ?? 1) - Number(b.attrs?.round ?? 1) ||
      Number(b.kind === 'round') - Number(a.kind === 'round') ||
      a.atMs - b.atMs,
  )
  const single = !groups.rounds.length
  const mobile = orientation === 'vertical'
  const width = mobile ? 384 : single ? 1040 : Math.max(1340, Math.min(1500, available))
  const zones = mobile
    ? []
    : [
        { x: 42, title: '记忆唤醒' },
        { x: 402, title: '隐私与筛选' },
        { x: 716, title: '提示词组装' },
        { x: 922, title: single ? '输出' : '多轮查证' },
      ]
  const layout: ReplayLayout = { width, height: 588, zones, orientation, clusters, overflow, nodes }
  const take = (k: Orbit, n: number) => {
    if (groups[k].length > n) overflow[k] = groups[k].slice(n)
    return groups[k].slice(0, n)
  }
  const last = bundle.rounds?.at(-1)
  const final = (n: ReplayNode) =>
    n.kind === 'round' &&
    n.attrs?.round === last?.round &&
    last?.toolCount === 0 &&
    (!bundle.summary.status || bundle.summary.status === 'returned') &&
    !bundle.coverage.missing.includes('incomplete_trace')
  if (mobile) {
    // Keep a readable type scale. A long trace scrolls inside the viewport.
    let cursor = 44
    const caps: Record<Orbit, number> = { origin: 1, expand: 6, guard: 3, sieve: 6, assemble: 5, rounds: 12, self: 3 }
    for (const k of ordered) {
      const shown = take(k, caps[k])
      if (!shown.length) continue
      const maxCols = k === 'origin' ? 1 : k === 'assemble' ? 2 : 3
      if (k === 'rounds') {
        for (const n of shown) {
          const hub = n.kind === 'round'
          const x = hub ? (Number(n.attrs?.round ?? 1) % 2 ? 102 : 269) : 190
          nodes[n.id] = { ...box(x, cursor, 144, 50, hub ? 11 : 7), isFinalOutput: final(n) }
          cursor += 57
        }
      } else {
        for (let i = 0; i < shown.length; i += maxCols) {
          const row = shown.slice(i, i + maxCols)
          row.forEach((n, j) => {
            const x = 192 + offset(j, row.length) * (k === 'assemble' ? 162 : 121)
            nodes[n.id] = {
              ...box(x, cursor + (j % 2 ? 8 : 0), k === 'assemble' ? 144 : 112, 52, k === 'origin' ? 14 : 7),
              plate: k === 'assemble',
            }
          })
          cursor += 70
        }
      }
      if (overflow[k]) {
        clusters[k] = box(192, cursor - 4, 105, 26, 0)
        cursor += 41
      }
      cursor += 10
    }
    layout.height = cursor + 8
    return layout
  }
  // Fan memories around the stimulus. Slot spacing is independent of graph edges.
  const anchors = take('origin', 1)
  if (anchors[0]) nodes[anchors[0].id] = box(67, 291, 106, 78, 17)
  const memories = take('expand', 10)
  const fan: Record<number, number[][]> = {
    1: [[236, 238]],
    2: [
      [219, 164],
      [262, 350],
    ],
    3: [
      [186, 160],
      [292, 254],
      [197, 384],
    ],
    4: [
      [174, 157],
      [295, 217],
      [294, 361],
      [175, 405],
    ],
    5: [
      [166, 141],
      [296, 196],
      [209, 285],
      [306, 376],
      [173, 421],
    ],
    6: [
      [165, 125],
      [293, 171],
      [175, 263],
      [282, 299],
      [168, 391],
      [291, 433],
    ],
  }
  memories.forEach((n, i) => {
    const angle = ((i % 5) - 2) * 0.66
    const [x, y] = fan[memories.length]?.[i] ?? [
      154 + 122 * Number(i > 4) + 33 * Math.cos(angle),
      240 + ((i % 5) - 2) * 79 + Number(i > 4) * 51,
    ]
    nodes[n.id] = box(x, y, 96, 55, n.kind === 'entity' ? 11 : 7)
  })
  const gates = take('guard', 3)
  const gatesY = [[], [275], [269, 404], [116, 278, 415]][gates.length]
  gates.forEach((n, i) => {
    // The terminal barriers always sit off the through path.
    const protectedY = n.drawer === 'vault' ? 104 : n.drawer === 'private' ? 411 : 275
    const y = gates.filter((o) => o.drawer === n.drawer).length > 1 ? gatesY[i] : protectedY
    nodes[n.id] = box(n.drawer === 'vault' ? 426 : 415, y, 105, 55, 9)
  })
  const judged = take('sieve', 6)
  judged.forEach((n, i) => {
    const j = offset(i, judged.length)
    nodes[n.id] = box(
      551 + Math.sin(j * 1.72) * 13,
      273 + j * Math.min(112, 351 / Math.max(1, judged.length - 1)),
      111,
      59,
      8,
    )
  })
  const layers = take('assemble', 5)
  layers.forEach((n, i) => {
    nodes[n.id] = { ...box(740, 275 + offset(i, layers.length) * 65, 160, 54, 9), plate: true }
  })
  const notes = take('self', 3)
  let noteIndex = 0
  notes.forEach((n) => {
    const fromRound = n.stage === 'rounds' && noteIndex++ === 0 && !single
    nodes[n.id] = box(fromRound ? 890 : 251 + notes.indexOf(n) * 166, fromRound ? 535 : 513, 142, 55, 10)
  })
  // All hubs stay available, even when one turn issued many parallel probes.
  const hubs = groups.rounds.filter((n) => n.kind === 'round')
  const probes = groups.rounds.filter((n) => n.kind !== 'round')
  const keepHubs = hubs.length <= 6 ? hubs : [...hubs.slice(0, 5), hubs[hubs.length - 1]]
  const notShown = groups.rounds.filter((n) => n.kind === 'round' && !keepHubs.includes(n))
  const right = width - 76,
    left = 915
  const rail = (right - left) / Math.max(1, Math.min(3, keepHubs.length) - 1)
  keepHubs.forEach((n, i) => {
    const x = keepHubs.length === 1 ? (right + left) / 2 : left + rail * (i >= 3 ? 5 - i : i)
    const y = keepHubs.length > 3 ? (i >= 3 ? 368 : 193) : [293, 234, 298][i]
    nodes[n.id] = { ...box(x, y, 114, 70, final(n) ? 18 : 12), isFinalOutput: final(n) }
  })
  const occupied: number[] = []
  const sites = Array.from({ length: 4 }, (_, i) => left - 8 + ((right - left + 16) * i) / 3)
  for (const n of probes) {
    const hub = keepHubs.findIndex((h) => h.attrs?.round === n.attrs?.round)
    if (hub < 0 && hubs.length) {
      notShown.push(n)
      continue
    }
    const row = keepHubs.length > 3 ? Number(hub >= 3) : Math.max(0, hub) % 2
    const target =
      hub >= 0 ? nodes[keepHubs[hub].id].x + (keepHubs.length === 3 ? rail * 0.42 : 52) : sites[occupied.length % 4]
    const free = sites.map((x, i) => ({ x, i: i + 4 * row })).filter((s) => !occupied.includes(s.i))
    const slot = free.sort((a, b) => Math.abs(a.x - target) - Math.abs(b.x - target))[0]
    if (!slot) {
      notShown.push(n)
      continue
    }
    occupied.push(slot.i)
    nodes[n.id] = box(slot.x, row ? 467 : 93, 108, 61, 8)
  }
  if (notShown.length) overflow.rounds = notShown
  const clusterX: Record<Orbit, number> = {
    origin: 70,
    expand: 168,
    guard: 398,
    sieve: 562,
    assemble: 740,
    rounds: width - 87,
    self: 750,
  }
  for (const k of ordered) {
    if (!overflow[k]?.length) continue
    clusters[k] = box(clusterX[k], k === 'assemble' ? 454 : 562, 92, 26, 0)
  }
  // No invented output node for incomplete or single-turn traces.
  return layout
}

export function edgeCurve(layout: ReplayLayout, edge: ReplayEdge) {
  const a = layout.nodes[edge.from],
    b = layout.nodes[edge.to]
  if (!a || !b) return null
  const vertical = layout.orientation === 'vertical'
  const terminal = edge.blocked?.reason === 'self_terminal',
    fuse = edge.blocked?.reason === 'vault'
  const side = b.x >= a.x ? 1 : -1
  const down = b.y >= a.y ? 1 : -1
  const x1 = a.x + (a.plate && !vertical ? side * a.w * 0.42 : 0),
    y1 = a.y
  const x2 = b.x - (b.plate && !vertical ? side * b.w * 0.42 : 0) - (fuse && !vertical ? b.w / 2 + 18 : 0)
  const y2 = b.y - (terminal || (vertical && edge.blocked) ? b.h / 2 + 13 : 0)
  const parallel = edge.via === 'tool' || edge.via === 'append'
  const u = Math.min(125, Math.max(38, Math.abs(x2 - x1) * 0.5))
  const v = Math.min(124, Math.abs(y2 - y1) * 0.54)
  const c1 = vertical
    ? [x1, y1 + down * v]
    : parallel
      ? [x1 + side * u * 0.25, y1 + down * v]
      : [x1 + side * u, y1 + (terminal ? 64 : 0)]
  const c2 = vertical || terminal ? [x2, y2 - down * v] : [x2 - side * u, y2 + (parallel ? -down * v * 0.12 : 0)]
  return {
    d: 'M' + x1 + ' ' + y1 + ' C' + c1.join(' ') + ',' + c2.join(' ') + ',' + x2 + ' ' + y2,
    p1: { x: x2, y: y2 },
    angle: vertical || terminal ? 90 : side === 1 ? 0 : 180,
  }
}
