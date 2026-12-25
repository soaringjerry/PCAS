import type { ObserveReplayBundle as Bundle, ReplayNode } from './types'
import type { ReplayFrame } from './replayFrame'

// Only keyed, owner-visible records can explain why a reference appears.
// These roles describe membership, not model delivery or causation.
export const paths = {
  plan: ['定位实体', '召回计划用这个实体定位相关内容。JEV 只审动态记忆和原文片段。'],
  stable: ['常驻上下文', '常驻规则和固定日期在动态候选之外单独组织。'],
  direct: ['直接引用', '动态内容走直接引用路径，实际送入情况需核对首轮提示词。'],
  handover: ['项目交接', '项目交接单独引用这条材料。'],
  history: ['会话历史', '这条引用来自会话历史。'],
  workspace: ['工作区上下文', '事项或文档在准备上下文时引用了这条记录。'],
  anchor: ['现场上下文', '角色或现场信息引用了这条记录。'],
  evidence: ['原文上下文', '展开原文时关联到这条记录。'],
  proof: ['权限凭据', '读取来源时用它核对权限，凭据本身不能证明正文已送入。'],
  heavy: ['补充读取', '本次调用在补充查证时读取了这条记录。'],
  budget: ['超出候选上限', '动态记忆与原文片段交替入选，排到这条时 32 个候选名额已满。'],
  fallback: ['筛选回退', '筛选没有返回可用的逐条结论，本次使用回退路径。'],
  skipped: ['跳过筛选', '这次调用跳过了 JEV 审阅。'],
  tool: ['工具引用', '工具在后续轮次引用了这条记录。'],
  candidate: ['JEV 候选', '已进入动态记忆与原文片段组成的候选集。'],
} as const
export type ReviewPath = keyof typeof paths
export function parsePath(value: unknown): ReviewPath | undefined {
  return typeof value === 'string' && value !== 'candidate' && Object.hasOwn(paths, value)
    ? (value as ReviewPath)
    : undefined
}

export function reviewPath(n: ReplayNode, f: ReplayFrame): ReviewPath | undefined {
  if (!f.visibleNodes.has(n.id) || n.memorySource === 'tool' || !['sieve', 'assemble', 'rounds'].includes(f.stage)) return
  if (n.reviewPath && ['fallback', 'skipped', 'evidence', 'proof', 'heavy'].includes(n.reviewPath) && f.stage === 'sieve')
    return
  return n.reviewPath
}

export function reviewStart(b: Bundle) {
  if (
    !b.nodes.some(
      (n) =>
        n.reviewPath && !['candidate', 'fallback', 'skipped', 'evidence', 'proof', 'heavy', 'tool'].includes(n.reviewPath),
    )
  )
    return
  const stage = b.stages.find((s) => s.key === 'sieve' && s.status !== 'skipped')
  if (!stage || !b.jevDecisions.length) return
  const timed = new Map(b.events.filter((e) => e.type === 'sieve' && e.nodeId).map((e) => [e.nodeId, e.atMs]))
  const first = Math.min(
    ...b.jevDecisions.map((d) => timed.get(d.nodeId) ?? b.nodes.find((n) => n.id === d.nodeId)?.atMs ?? stage.startMs),
  )
  if (first > stage.startMs + 1 && first < stage.endMs) return first
}

export function pathSummary(nodes: ReplayNode[], f: ReplayFrame) {
  const counts = new Map<ReviewPath, number>()
  for (const n of nodes) {
    const path = reviewPath(n, f)
    if (path) counts.set(path, (counts.get(path) ?? 0) + 1)
  }
  const candidates = counts.get('candidate') ?? 0
  counts.delete('candidate')
  const other = [...counts].map(([key, count]) => paths[key][0] + ' ' + count)
  return { candidates, other, text: [...other, ...(candidates ? ['JEV 候选 ' + candidates] : [])].join(' · ') }
}
