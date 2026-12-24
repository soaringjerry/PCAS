import { edgeUniqueKey, estimateTextWidth, VB_H, VB_W } from './layout'
import type { KnowledgeGraphEdge, LabelSpec, PositionedNode } from './types'

export interface MapSize { width: number; height: number }

/** Distances in the displayed network, independent of screen position or ranking.
 * A shared neighbour does not imply an edge between the endpoints. */
export function graphNeighborhood(center: string, edges: KnowledgeGraphEdge[]) {
  const near = new Set<string>()
  const outer = new Set<string>()
  const secondEdges = new Set<string>()
  if (center) {
    near.add(center)
    for (const e of edges) {
      if (e.source === center) near.add(e.target)
      if (e.target === center) near.add(e.source)
    }
    for (const e of edges) {
      if (near.has(e.source) === near.has(e.target)) continue
      secondEdges.add(edgeUniqueKey(e))
      outer.add(near.has(e.source) ? e.target : e.source)
    }
  }
  return { near, outer, secondEdges }
}

/** Refit the settled force diagram in CSS pixels. In portrait the long dimension
 * runs vertically. A short collision pass preserves usable touch targets. */
export function fitMap(nodes: PositionedNode[], { width, height }: MapSize) {
  const portrait = width < height * 1.05
  const area = width * height / Math.max(1, nodes.length)
  const size = Math.min(1, Math.max(.52, Math.sqrt(area / 13000)))
  const pad = Math.min(65, width * .12)
  const list = nodes.map((n) => {
    const u = (n.x - VB_W / 2) / (VB_W - 204)
    const v = (n.y - VB_H / 2) / (VB_H - 146)
    return {
      ...n,
      x: width / 2 + (portrait ? v : u) * (width - 2 * pad),
      y: height / 2 + (portrait ? u : v) * (height - 78),
      r: Math.max(3, n.r * size * .73),
    }
  })
  // Relax only crowded areas, without creating any new relationships.
  for (let step = 0; step < 12; step++) {
    let settled = true
    for (let i = 0; i < list.length; i++) {
      const a = list[i]
      for (let j = i + 1; j < list.length; j++) {
        const b = list[j]
        const dx = b.x - a.x || .01
        const dy = b.y - a.y || .01
        const gap = a.r + b.r + 24 * size
        if (Math.abs(dx) > gap || Math.abs(dy) > gap) continue
        const dist = Math.hypot(dx, dy)
        if (dist >= gap) continue
        const f = (gap - dist) / (2 * dist)
        a.x -= dx * f
        a.y -= dy * f
        b.x += dx * f
        b.y += dy * f
        settled = false
      }
      a.x = Math.max(16, Math.min(width - 16, a.x))
      a.y = Math.max(22, Math.min(height - 26, a.y))
    }
    if (settled) break
  }
  return list
}

type Rect = { x: number; y: number; w: number; h: number }
export const overlaps = (a: Rect, b: Rect) => Math.abs(a.x - b.x) * 2 < a.w + b.w && Math.abs(a.y - b.y) * 2 < a.h + b.h

export function placeLabels(nodes: PositionedNode[], focus: string, preview: string, path: Set<string>,
  near: Set<string>, outer: Set<string>, zoom: number, size: MapSize) {
  const shown = new Map<string, LabelSpec>()
  const used: Rect[] = nodes.map(n => ({ x: n.x, y: n.y, w: n.r * 2 + 4, h: n.r * 2 + 4 }))
  const priority = (n: PositionedNode) =>
    (n.key === focus ? 1e9 : n.key === preview ? 5e8 : path.has(n.key) ? 1e8 : near.has(n.key) ? 1e7 : outer.has(n.key) ? 1e6 : 0)
    + n.r * 10 + Math.min(n.degree, 50)
  const ranked = nodes.slice().sort((a, b) => priority(b) - priority(a))
  const maxIdle = Math.max(7, Math.round(size.width * size.height / 30000 * zoom ** 1.45))
  for (const n of ranked) {
    const pinned = n.key === focus || n.key === preview || path.has(n.key)
    if (!pinned && shown.size >= maxIdle) continue
    if (path.size && !pinned) continue
    if (focus && !pinned && !near.has(n.key) && !outer.has(n.key)) continue
    const fontSize = (pinned ? 13.5 : n.r > 7 ? 12.5 : 11.5) / zoom ** .84
    const chars = Array.from(n.name)
    const cap = pinned ? 23 : zoom > 1.45 || near.has(n.key) || outer.has(n.key) ? 15 : 12
    const text = chars.length > cap ? chars.slice(0, cap - 1).join('') + '…' : n.name
    const w = estimateTextWidth(text, fontSize) + 10 / zoom
    const h = fontSize * 1.45
    const dy = n.r + h / 2 + 4 / zoom
    const dx = n.r + w / 2 + 4 / zoom
    const candidates = [[0, dy], [0, -dy], [dx, 0], [-dx, 0]].map(([x, y]) => ({ x: n.x + x, y: n.y + y, w, h }))
    const available = candidates.find(box =>
      (zoom > 1 || (box.x > box.w / 2 && box.x + box.w / 2 < size.width && box.y > box.h / 2 && box.y + box.h / 2 < size.height))
      && !used.some(other => overlaps(box, other)))
    if (!available && !pinned) continue
    const box = available ?? candidates[0]
    used.push(box)
    shown.set(n.key, { text, fontSize, x: box.x - n.x, y: box.y - n.y })
  }
  return shown
}

/** Fit an actual connected neighbourhood or returned path. Keep relative bearings
 * on either side of the centre, with stable node sizes. Suppressed nodes remain available by panning. */
export function frameNetwork(nodes: PositionedNode[], keys: Set<string>, {width, height}: MapSize) {
  const focused = nodes.filter(n => keys.has(n.key))
  if (!focused.length) return nodes
  const xs = focused.map(n => n.x)
  const ys = focused.map(n => n.y)
  const x0 = Math.min(...xs)
  const x1 = Math.max(...xs)
  const y0 = Math.min(...ys)
  const y1 = Math.max(...ys)
  // A shallow branch should still make use of a portrait viewport.
  const sx = Math.min(3.25, Math.max(.4, (width - 100) / Math.max(1, x1 - x0)))
  const sy = Math.min(3.25, Math.max(.4, (height - 68) / Math.max(1, y1 - y0)))
  const scaleX = Math.min(sx, sy * 2)
  const scaleY = Math.min(sy, sx * 2.5)
  return nodes.map(n => ({
    ...n,
    x: width / 2 + (n.x - (x0 + x1) / 2) * scaleX,
    y: height / 2 + (n.y - (y0 + y1) / 2) * scaleY,
  }))
}
