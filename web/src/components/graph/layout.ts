import type { KnowledgeGraphEdge, KnowledgeGraphNode, PositionedNode } from './types'

export const VB_W = 1440
export const VB_H = 720

export const KIND_META: Record<string, { label: string; color: string; sector: number }> = {
  area: { label: '领域', color: '#50a37d', sector: 0 },
  project: { label: '工作室', color: '#3c86de', sector: 1.05 },
  organization: { label: '机构', color: '#d09a46', sector: 2.1 },
  person: { label: '人物', color: '#8b79cb', sector: 3.15 },
  place: { label: '地点', color: '#de7e62', sector: 4.2 },
  topic: { label: '话题', color: '#56a2b5', sector: 5.25 },
}

export const LAYER_LABELS: Record<string, string> = {
  semantic: '语义状态',
  episodic: '情节经历',
  reference: '参考资料',
}

export const SELECTOR_LABELS: Record<string, string> = {
  email_address: '邮箱',
  email_domain: '域名',
  gmail_thread: '邮件线程',
  calendar_uid: '日程',
  course_code: '课程号',
  url_host: '站点',
  work_item_id: '事项',
  phone: '电话',
  handle: '账号',
  display_name: '署名',
}

export function hasCommunityId(id: number | undefined): id is number {
  return typeof id === 'number' && Number.isFinite(id) && id >= 0
}

export function communityColor(id: number): string {
  return COMMUNITY_PALETTE[Math.abs(id) % COMMUNITY_PALETTE.length]
}

export const COMMUNITY_PALETTE = ['#2563eb', '#7c3aed', '#0d9488', '#d97706', '#e11d48', '#0284c7', '#16a34a', '#9333ea']

export function hashSeed(str: string): number {
  let h = 2166136261
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i)
    h = Math.imul(h, 16777619)
  }
  return (h >>> 0) / 4294967295
}

export function edgePairKey(a: string, b: string): string {
  return a < b ? `${a}|${b}` : `${b}|${a}`
}

export function edgeUniqueKey(e: KnowledgeGraphEdge): string {
  return e.id || `${e.source}|${e.target}|${e.kind ?? ''}|${e.relationType ?? ''}`
}

export function isExplicitEdge(e: KnowledgeGraphEdge): boolean {
  return (
    e.kind === 'hierarchy' ||
    e.kind === 'relation' ||
    e.kind === 'selector' ||
    e.kind === 'hypothesis' ||
    e.epistemicTier === 'inferred'
  )
}

/** Preserve ALL explicit typed/selector/hierarchy/hypothesis edges + MSF + per-node connectivity floor. */
export function computeBackboneEdges(nodes: KnowledgeGraphNode[], edges: KnowledgeGraphEdge[]): KnowledgeGraphEdge[] {
  if (edges.length <= Math.max(32, nodes.length * 1.4)) return edges
  const rankScore = (e: KnowledgeGraphEdge) => (e.score && e.score > 0 ? e.score : e.weight)
  const sorted = [...edges].sort((a, b) => rankScore(b) - rankScore(a))
  const parent = new Map<string, string>()
  const find = (x: string): string => {
    let cur = x
    while (parent.get(cur) && parent.get(cur) !== cur) cur = parent.get(cur)!
    let p = x
    while (parent.get(p) && parent.get(p) !== cur) {
      const next = parent.get(p)!
      parent.set(p, cur)
      p = next
    }
    return cur
  }
  for (const n of nodes) parent.set(n.key, n.key)

  const picked = new Set<string>()
  const out: KnowledgeGraphEdge[] = []
  const deg = new Map<string, number>()

  const take = (e: KnowledgeGraphEdge) => {
    const k = edgeUniqueKey(e)
    if (picked.has(k)) return false
    picked.add(k)
    out.push(e)
    const ra = find(e.source)
    const rb = find(e.target)
    if (ra !== rb) parent.set(ra, rb)
    deg.set(e.source, (deg.get(e.source) ?? 0) + 1)
    deg.set(e.target, (deg.get(e.target) ?? 0) + 1)
    return true
  }

  // Pass 0: Always preserve explicit typed, hierarchy, selector, and detective hypothesis edges!
  for (const e of sorted) {
    if (isExplicitEdge(e)) take(e)
  }

  // Pass 1: Maximum Spanning Forest keeps every connected component intact.
  for (const e of sorted) {
    if (picked.has(edgeUniqueKey(e))) continue
    if (find(e.source) !== find(e.target)) take(e)
  }

  // Pass 2: Per-node connectivity floor (every node with edges keeps at least 2 strong links — zero false orphans!).
  for (const e of sorted) {
    if (picked.has(edgeUniqueKey(e))) continue
    const da = deg.get(e.source) ?? 0
    const db = deg.get(e.target) ?? 0
    if (da < 2 || db < 2) take(e)
  }

  // Pass 3: Strong secondary cross-cluster bridges.
  const maxEdges = Math.max(nodes.length * 1.9, 60)
  for (const e of sorted) {
    if (out.length >= maxEdges) break
    if (e.weight < 2 && (e.score ?? 0) < 1.5) break
    if (picked.has(edgeUniqueKey(e))) continue
    const da = deg.get(e.source) ?? 0
    const db = deg.get(e.target) ?? 0
    if (da < 3 || db < 3) take(e)
  }
  return out
}

/** Deterministic community-island + force-directed layout settled in ~14ms. */
export function computeLayout(
  nodes: KnowledgeGraphNode[],
  edges: KnowledgeGraphEdge[],
  centerKey?: string,
): PositionedNode[] {
  if (nodes.length === 0) return []
  const maxCount = Math.max(1, ...nodes.map((n) => n.count))
  const cx = VB_W / 2
  const cy = VB_H / 2

  const layoutEdges = computeBackboneEdges(nodes, edges)
  const maxWeight = Math.max(1, ...layoutEdges.map((e) => e.weight))

  // Build community island anchors when Louvain communities are available (including community 0!).
  const commCounts = new Map<number, number>()
  for (const n of nodes) {
    if (hasCommunityId(n.communityId)) {
      commCounts.set(n.communityId, (commCounts.get(n.communityId) ?? 0) + 1)
    }
  }
  const commIds = [...commCounts.entries()]
    .sort((a, b) => b[1] - a[1] || a[0] - b[0])
    .slice(0, 10)
    .map(([id]) => id)
  const commCenter = new Map<number, { x: number; y: number }>()
  commIds.forEach((cid, i) => {
    if (commIds.length === 1) {
      commCenter.set(cid, { x: cx, y: cy })
      return
    }
    const angle = (i / commIds.length) * Math.PI * 2 + 0.3
    const rx = commIds.length <= 3 ? 330 : 480
    const ry = commIds.length <= 3 ? 130 : 205
    commCenter.set(cid, {
      x: cx + Math.cos(angle) * rx,
      y: cy + Math.sin(angle) * ry,
    })
  })

  // Fallback hub anchors when communities aren't populated (e.g. legacy fixtures).
  const sortedByHub = [...nodes].sort((a, b) => {
    const sa = a.count * (a.kind === 'area' ? 1.6 : a.kind === 'project' || a.kind === 'organization' ? 1.25 : 1)
    const sb = b.count * (b.kind === 'area' ? 1.6 : b.kind === 'project' || b.kind === 'organization' ? 1.25 : 1)
    return sb - sa
  })
  const anchorCount = Math.min(8, Math.max(1, Math.ceil(nodes.length / 8)))
  const anchorPos = new Map<string, { x: number; y: number }>()
  sortedByHub.slice(0, anchorCount).forEach((a, i) => {
    if (anchorCount === 1) {
      anchorPos.set(a.key, { x: cx, y: cy })
      return
    }
    const angle = (i / anchorCount) * Math.PI * 2 + 0.35
    anchorPos.set(a.key, {
      x: cx + Math.cos(angle) * (anchorCount <= 3 ? 340 : 470),
      y: cy + Math.sin(angle) * (anchorCount <= 3 ? 130 : 195),
    })
  })

  const positioned: PositionedNode[] = nodes.map((n, idx) => {
    const meta = KIND_META[n.kind] ?? KIND_META.topic
    const norm = Math.log1p(n.count) / Math.log1p(maxCount)
    const bridgeBoost = n.betweenness && n.betweenness > 0.15 ? 1.4 : 0
    const r =
      5.2 +
      Math.pow(norm, 0.85) * 8.4 +
      (n.kind === 'area' ? 1.5 : n.kind === 'project' || n.kind === 'organization' ? 0.9 : 0) +
      bridgeBoost
    if (centerKey && n.key === centerKey) {
      return { ...n, x: cx, y: cy, r: Math.max(r, 11.5) }
    }
    const seedAngle = idx * 2.399963229728653 + hashSeed(n.key) * 0.55
    if (hasCommunityId(n.communityId) && commCenter.has(n.communityId)) {
      const base = commCenter.get(n.communityId)!
      const dist = 56 + hashSeed(n.key + ':cd') * 124
      return {
        ...n,
        x: base.x + Math.cos(seedAngle) * dist * 1.15,
        y: base.y + Math.sin(seedAngle) * dist * 0.85,
        r,
      }
    }
    const anchor = anchorPos.get(n.key)
    if (anchor) {
      return { ...n, x: anchor.x, y: anchor.y, r }
    }
    const sectorAngle = meta.sector + (hashSeed(n.key) - 0.5) * 1.1
    const spread = 0.72 + hashSeed(n.key + ':r') * 0.34
    return {
      ...n,
      x: cx + Math.cos(sectorAngle) * 530 * spread,
      y: cy + Math.sin(sectorAngle) * 240 * spread,
      r,
    }
  })

  const indexByKey = new Map<string, number>()
  positioned.forEach((n, i) => indexByKey.set(n.key, i))

  const vx = new Float64Array(positioned.length)
  const vy = new Float64Array(positioned.length)
  const iterations = positioned.length > 100 ? 145 : 185

  for (let step = 0; step < iterations; step++) {
    const cool = 1 - step / (iterations + 24)
    for (let i = 0; i < positioned.length; i++) {
      const a = positioned[i]
      for (let j = i + 1; j < positioned.length; j++) {
        const b = positioned[j]
        let dx = b.x - a.x
        let dy = b.y - a.y
        const distSq = dx * dx + dy * dy + 0.01
        const dist = Math.sqrt(distSq)
        const sameComm = hasCommunityId(a.communityId) && a.communityId === b.communityId
        const minGap = a.r + b.r + (sameComm ? 64 : 84)
        let repulse = (sameComm ? 11000 : 14200) / distSq
        if (dist < minGap) {
          repulse += (minGap - dist) * 0.56
        }
        dx /= dist
        dy /= dist
        vx[i] -= dx * repulse
        vy[i] -= dy * repulse
        vx[j] += dx * repulse
        vy[j] += dy * repulse
      }
    }

    for (const e of layoutEdges) {
      const si = indexByKey.get(e.source)
      const ti = indexByKey.get(e.target)
      if (si === undefined || ti === undefined) continue
      const a = positioned[si]
      const b = positioned[ti]
      const dx = b.x - a.x
      const dy = b.y - a.y
      const dist = Math.sqrt(dx * dx + dy * dy) + 0.01
      const wNorm = Math.log1p(e.weight) / Math.log1p(maxWeight)
      const isStrong = e.kind === 'hierarchy' || e.kind === 'relation' || e.kind === 'selector'
      const ideal = isStrong ? 108 : 162 - wNorm * 44
      const strength = isStrong ? 0.036 : 0.016 + wNorm * 0.02
      const force = (dist - ideal) * strength
      const fx = (dx / dist) * force
      const fy = (dy / dist) * force
      vx[si] += fx
      vy[si] += fy
      vx[ti] -= fx
      vy[ti] -= fy
    }

    for (let i = 0; i < positioned.length; i++) {
      const n = positioned[i]
      if (centerKey && n.key === centerKey) {
        n.x = cx
        n.y = cy
        vx[i] = 0
        vy[i] = 0
        continue
      }
      const hasCommAnchor = hasCommunityId(n.communityId) && commCenter.has(n.communityId)
      const target = hasCommAnchor ? commCenter.get(n.communityId!)! : { x: cx, y: cy }
      const pull = hasCommAnchor ? 0.011 : 0.006
      vx[i] += (target.x - n.x) * pull * 0.52 + (cx - n.x) * 0.002
      vy[i] += (target.y - n.y) * pull * 1.15 + (cy - n.y) * 0.003
      vx[i] *= 0.82
      vy[i] *= 0.82
      const maxStep = 28 * cool + 1.4
      const spd = Math.sqrt(vx[i] * vx[i] + vy[i] * vy[i])
      if (spd > maxStep) {
        vx[i] = (vx[i] / spd) * maxStep
        vy[i] = (vy[i] / spd) * maxStep
      }
      n.x += vx[i]
      n.y += vy[i]
    }
  }

  let minX = Infinity
  let maxX = -Infinity
  let minY = Infinity
  let maxY = -Infinity
  for (const n of positioned) {
    if (n.x - n.r < minX) minX = n.x - n.r
    if (n.x + n.r > maxX) maxX = n.x + n.r
    if (n.y - n.r < minY) minY = n.y - n.r
    if (n.y + n.r > maxY) maxY = n.y + n.r
  }
  const spanX = Math.max(1, maxX - minX)
  const spanY = Math.max(1, maxY - minY)
  const padX = 112
  const padTop = 84
  const padBottom = 80
  const availW = VB_W - padX * 2
  const availH = VB_H - padTop - padBottom
  const fitY = Math.min(1.16, availH / spanY)
  const fitX = Math.min(1.32, availW / spanX, fitY * 1.48)
  const midX = (minX + maxX) / 2
  const midY = (minY + maxY) / 2
  const targetMidY = padTop + availH / 2
  for (const n of positioned) {
    n.x = cx + (n.x - midX) * fitX
    n.y = targetMidY + (n.y - midY) * fitY
  }
  return positioned
}

export function estimateTextWidth(text: string, fontSize: number): number {
  let w = 0
  for (let i = 0; i < text.length; i++) {
    w += text.charCodeAt(i) > 255 ? fontSize * 1.04 : fontSize * 0.62
  }
  return w
}

export function curvedEdgeGeometry(
  ax: number,
  ay: number,
  bx: number,
  by: number,
  targetRadius: number,
  seed: number,
  shortenEnd: boolean,
): { d: string; lx: number; ly: number } {
  const dx = bx - ax
  const dy = by - ay
  const dist = Math.hypot(dx, dy) || 1
  const dir = seed > 0.5 ? 1 : -1
  const bend = Math.min(34, dist * 0.11) * dir
  const mx = (ax + bx) / 2 - (dy / dist) * bend
  const my = (ay + by) / 2 + (dx / dist) * bend

  let ex = bx
  let ey = by
  if (shortenEnd && dist > targetRadius + 10) {
    const tdx = bx - mx
    const tdy = by - my
    const td = Math.hypot(tdx, tdy) || 1
    const pull = targetRadius + 5
    ex = bx - (tdx / td) * pull
    ey = by - (tdy / td) * pull
  }
  // Point on quadratic Bezier at t=0.5: 0.25*A + 0.5*M + 0.25*E
  const lx = 0.25 * ax + 0.5 * mx + 0.25 * ex
  const ly = 0.25 * ay + 0.5 * my + 0.25 * ey
  return {
    d: `M ${ax.toFixed(1)} ${ay.toFixed(1)} Q ${mx.toFixed(1)} ${my.toFixed(1)} ${ex.toFixed(1)} ${ey.toFixed(1)}`,
    lx,
    ly,
  }
}
