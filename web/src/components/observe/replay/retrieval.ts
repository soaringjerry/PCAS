import type { RecordedRelation } from './recordedRelations'
import { masked } from './contextEvents'
import { delivered, inputComplete } from './delivery'
import { reviewPath } from './review'
import type { ReplayFrame } from './replayFrame'
import type { ObserveReplayBundle, ReplayEdge } from './types'
import { isMemory } from './memoryMap'

export type RetrievalRoute = 'vector' | 'hop' | 'reference'
type Retrieval = { edge: ReplayEdge; route: RetrievalRoute }
const cache = new WeakMap<ObserveReplayBundle, Map<string, Retrieval>>()

// A historical reference linked directly to the request has also been called
// a "hop". Only a recorded discovery between two memory nodes is a graph hop.
export function retrievals(b: ObserveReplayBundle) {
  const hit = cache.get(b)
  if (hit) return hit
  const nodes = new Map(b.nodes.map((n) => [n.id, n]))
  const links = new Map<string, Retrieval>()
  const ambiguous = new Set<string>()
  for (const edge of b.edges) {
    if (edge.basis !== 'recorded' || edge.blocked || edge.from === edge.to) continue
    const parent = nodes.get(edge.from),
      child = nodes.get(edge.to)
    if (!parent || !child || !isMemory(child) || parent.lane === 'self' || masked(parent)) continue
    const route =
      parent.stage === 'origin'
        ? edge.via === 'vector'
          ? 'vector'
          : 'reference'
        : isMemory(parent) && edge.via === 'hop'
          ? 'hop'
          : null
    if (!route) continue
    if (links.has(child.id)) ambiguous.add(child.id)
    links.set(child.id, { edge, route })
  }
  for (const id of ambiguous) links.delete(id)
  cache.set(b, links)
  return links
}
export const routeLabel = { vector: '向量唤醒', hop: '结构联想', reference: '调用引用' }
export const lensInfo = {
  vector: { name: routeLabel.vector, description: '蓝线从问题出发，找到语义相近的记录。' },
  hop: { name: routeLabel.hop, description: '绿线从已找到的记录出发，沿关系继续查找。' },
  jev: {
    name: 'JEV 筛选',
    description: '对勾表示保留，书本表示请求原文，短横表示筛除。实际送入以指向主脑的箭头为准。',
  },
  input: {
    name: '送入主脑',
    description:
      '外圈和实心箭头确认首轮送入。实心蓝圆为向量唤醒，空心圆为普通检索，青色方块为静态摘要，空心方块为检索目录。紫色线表示经 JEV 保留。',
  },
  agent: { name: 'Agent 查证', description: '橙圈标记来源，虚线标记联想。指向主脑的橙色箭头表示工具结果已回流。' },
}

// A discovery path identifies how a point was found. Count only the actual
// destinations of its visible edges, never their descendants.
export function routeStory(
  b: ObserveReplayBundle,
  f: ReplayFrame,
  route: 'vector' | 'hop',
  relations: readonly RecordedRelation[] = [],
) {
  const paths = retrievals(b)
  const additional = new Set(route === 'hop' ? relations.filter((e) => e.source === 'graph_hop').map((e) => e.to) : [])
  const directory = route === 'hop' ? relations.filter((e) => e.source === 'plan_entity').length : 0
  const hits = b.nodes.filter((n) => {
    if (additional.has(n.id)) return true
    const path = paths.get(n.id)
    return (
      path?.route === route &&
      f.visibleEdges.has(path.edge.id) &&
      f.visibleNodes.has(n.id) &&
      f.visibleNodes.has(path.edge.from)
    )
  })
  if (directory && !hits.length)
    return {
      heading: '目录依据 · ' + directory + ' 条',
      text: '虚线连接记忆和它支持的目录实体。当前没有沿关系继续检索的记录。',
    }
  const heading = (route === 'vector' ? '向量唤醒 · 语义匹配' : '结构联想 · 沿关系找到') + ' ' + hits.length + ' 条'
  if (!inputComplete(b, f)) return { heading, text: lensInfo[route].description + '送入情况在首轮组装后确认。' }
  const judged = new Map(b.jevDecisions.map((d) => [d.refNodeId ?? d.nodeId, d.nodeId]))
  let planned = 0,
    dropped = 0,
    sent = 0
  for (const n of hits) {
    if (delivered(b, f, n)) sent++
    else if (f.jev.get(judged.get(n.id) ?? n.id) === 'dropped') dropped++
    else if (reviewPath(n, f) === 'plan') planned++
  }
  const unknown = hits.length - planned - dropped - sent
  const text = [
    directory && '另有 ' + directory + ' 条目录依据（虚线）',
    planned && planned + ' 个定位实体',
    dropped && dropped + ' 条被筛除',
    unknown && unknown + ' 条送入未确认',
    '确认送入主脑 ' + sent + ' 条',
  ]
    .filter(Boolean)
    .join(' · ')
  return { heading, text }
}

// Count visible judgments independently of input receipts. A rejected copy
// can still share a memory ID with a separately delivered copy.
export function reviewStory(b: ObserveReplayBundle, f: ReplayFrame) {
  const visible = b.nodes.filter((n) => f.jev.has(n.id) && n.drawer !== 'vault' && n.drawer !== 'private')
  if (!visible.length) return { heading: lensInfo.jev.name, text: '当前还没有可核实的 JEV 筛选结论' }
  const outcomes = new Map(visible.map((n) => [n.id, f.jev.get(n.id)]))
  const count = (value: string) => visible.filter((n) => outcomes.get(n.id) === value).length
  const heading =
    'JEV ' +
    visible.length +
    ' 条 · 保留 ' +
    count('keep') +
    ' · 请求原文 ' +
    count('open') +
    ' · 筛除 ' +
    count('dropped')
  if (!inputComplete(b, f)) return { heading, text: '首轮组装后才能确认实际送入的记忆。' }
  const aliases = new Map(b.jevDecisions.map((d) => [d.refNodeId ?? d.nodeId, d.nodeId]))
  const inputs = b.nodes.filter((n) => isMemory(n) && delivered(b, f, n))
  const reviewed = inputs.filter((n) => {
    const outcome = outcomes.get(aliases.get(n.id) ?? n.id)
    return outcome === 'keep' || outcome === 'open'
  }).length
  return {
    heading,
    text:
      '首轮确认送入 ' +
      inputs.length +
      ' 条 · JEV 保留或请求原文 ' +
      reviewed +
      ' 条 · 其他路径 ' +
      (inputs.length - reviewed) +
      ' 条',
  }
}
