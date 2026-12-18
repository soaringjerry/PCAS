import { normalizeCacheXRay, type CacheBreakpointKey, type CacheXRayReport } from '../cache/types'

/** Generic, storage-agnostic slow-motion replay bundle (`schema: "coyume.replay/v1"`).
 *  It names stages, nodes and edges only — never storage tables — so it can be
 *  exported, shared and loaded offline without exposing internals. */

export const REPLAY_SCHEMA = 'coyume.replay/v1'

export type ReplayStageKey = 'origin' | 'expand' | 'guard' | 'sieve' | 'assemble'
export const REPLAY_STAGES: ReplayStageKey[] = ['origin', 'expand', 'guard', 'sieve', 'assemble']
export const STAGE_LABEL: Record<ReplayStageKey, string> = {
  origin: '起点',
  expand: '扩散',
  guard: '守门',
  sieve: '筛选',
  assemble: '装配',
}

export type ReplayLane = 'main' | 'self'
export type ReplayDrawer = 'public' | 'work' | 'private' | 'vault'
export const DRAWER_LABEL: Record<ReplayDrawer, string> = { public: '公开', work: '工作', private: '私人', vault: '保险箱' }
export type BlockReason = 'vault' | 'private' | 'self_terminal'
export type JevVerdict = 'keep' | 'open' | 'dropped'
export type AttrValue = string | number | boolean

export interface ReplayStage {
  key: ReplayStageKey
  label: string
  startMs: number
  endMs: number
  summary: string
}

export interface ReplayNode {
  id: string
  kind: string
  label: string
  stage: ReplayStageKey
  lane: ReplayLane
  atMs: number
  drawer?: ReplayDrawer
  score?: number
  jev?: JevVerdict
  attrs?: Record<string, AttrValue>
}

export interface ReplayEdge {
  id: string
  from: string
  to: string
  stage: ReplayStageKey
  atMs: number
  kind: string
  blocked?: { reason: BlockReason; label: string }
}

export interface ReplayEvent {
  atMs: number
  stage: ReplayStageKey
  type: string
  label: string
  nodeId?: string
  edgeId?: string
}

export interface ReplaySegment {
  id: string
  label: string
  bp: CacheBreakpointKey
  bytes: number
}

export interface ReplayAssembly {
  segments: ReplaySegment[]
  totalBytes: number
  commonPrefixBytes: number
}

export interface ReplayPrivacyBlock {
  edgeId: string
  nodeId: string
  reason: BlockReason
  label: string
}

export interface ReplaySelfNote {
  id: string
  atMs: number
  text: string
  terminal: boolean
}

export interface ReplayJevDecision {
  nodeId: string
  verdict: JevVerdict
  reason: string
  score?: number
}

export interface ReplayCoverage {
  complete: boolean
  nodes: number
  edges: number
  missing: string[]
}

export interface ReplaySummary {
  title: string
  durationMs: number
  model: string
  costUsd?: number
}

export interface ObserveReplayBundle {
  schema: typeof REPLAY_SCHEMA
  id: string
  createdAt: string
  query: { text: string }
  summary: ReplaySummary
  stages: ReplayStage[]
  nodes: ReplayNode[]
  edges: ReplayEdge[]
  events: ReplayEvent[]
  assembly: ReplayAssembly | null
  privacyBlocks: ReplayPrivacyBlock[]
  selfNotes: ReplaySelfNote[]
  jevDecisions: ReplayJevDecision[]
  cacheXRay: CacheXRayReport | null
  coverage: ReplayCoverage
}

export type ParseResult = { ok: true; bundle: ObserveReplayBundle } | { ok: false, error: string }

type Raw = Record<string, unknown>

class ReplayShapeError extends Error {}

const fail = (msg: string): never => {
  throw new ReplayShapeError(msg)
}
const isObj = (v: unknown): v is Raw => Boolean(v) && typeof v === 'object' && !Array.isArray(v)
const reqObj = (v: unknown, where: string): Raw => (isObj(v) ? v : fail(`${where} 必须是对象`))
const reqArr = (v: unknown, where: string): unknown[] => (Array.isArray(v) ? v : fail(`${where} 必须是数组`))
const optArr = (v: unknown, where: string): unknown[] => (v === undefined || v === null ? [] : reqArr(v, where))
const reqStr = (v: unknown, where: string): string => (typeof v === 'string' && v.length > 0 ? v : fail(`${where} 缺少文字`))
const optStr = (v: unknown): string => (typeof v === 'string' ? v : '')
const reqNum = (v: unknown, where: string): number =>
  typeof v === 'number' && Number.isFinite(v) && v >= 0 ? v : fail(`${where} 必须是非负数字`)
const optNum = (v: unknown): number | undefined => (typeof v === 'number' && Number.isFinite(v) ? v : undefined)

function stageKey(v: unknown, where: string): ReplayStageKey {
  return REPLAY_STAGES.includes(v as ReplayStageKey) ? (v as ReplayStageKey) : fail(`${where} 阶段未知：${String(v)}`)
}

function blockReason(v: unknown, where: string): BlockReason {
  return v === 'vault' || v === 'private' || v === 'self_terminal' ? v : fail(`${where} 拦截原因未知：${String(v)}`)
}

function jevVerdict(v: unknown, where: string): JevVerdict {
  return v === 'keep' || v === 'open' || v === 'dropped' ? v : fail(`${where} 筛选结论未知：${String(v)}`)
}

function drawer(v: unknown): ReplayDrawer | undefined {
  return v === 'public' || v === 'work' || v === 'private' || v === 'vault' ? v : undefined
}

function attrs(v: unknown): Record<string, AttrValue> | undefined {
  if (!isObj(v)) return undefined
  const out: Record<string, AttrValue> = {}
  for (const [k, val] of Object.entries(v)) {
    if (typeof val === 'string' || typeof val === 'number' || typeof val === 'boolean') out[k] = val
  }
  return Object.keys(out).length ? out : undefined
}

function bp(v: unknown): CacheBreakpointKey {
  return v === 'bp1' || v === 'bp2' || v === 'bp3' ? v : 'tail'
}

/** Strict runtime validator for `coyume.replay/v1`. Unknown fields are dropped, so the
 *  parsed bundle only ever carries whitelisted data into the UI and export path. */
export function parseReplayBundle(raw: unknown): ParseResult {
  try {
    const r = reqObj(raw, '回放文件')
    if (r.schema !== REPLAY_SCHEMA) fail(`schema 必须是 ${REPLAY_SCHEMA}`)
    const summaryRaw = isObj(r.summary) ? r.summary : {}
    const stages = reqArr(r.stages, 'stages').map((s, i) => {
      const x = reqObj(s, `stages[${i}]`)
      const key = stageKey(x.key, `stages[${i}]`)
      const startMs = reqNum(x.startMs, `stages[${i}].startMs`)
      const endMs = reqNum(x.endMs, `stages[${i}].endMs`)
      if (endMs < startMs) fail(`stages[${i}] 结束早于开始`)
      return { key, label: optStr(x.label) || STAGE_LABEL[key], startMs, endMs, summary: optStr(x.summary) }
    })
    if (stages.length === 0) fail('stages 不能为空')
    const nodeIds = new Set<string>()
    const nodes = reqArr(r.nodes, 'nodes').map((n, i) => {
      const x = reqObj(n, `nodes[${i}]`)
      const id = reqStr(x.id, `nodes[${i}].id`)
      if (nodeIds.has(id)) fail(`nodes[${i}].id 重复：${id}`)
      nodeIds.add(id)
      const node: ReplayNode = {
        id,
        kind: optStr(x.kind) || 'node',
        label: optStr(x.label) || id,
        stage: stageKey(x.stage, `nodes[${i}]`),
        lane: x.lane === 'self' ? 'self' : 'main',
        atMs: reqNum(x.atMs ?? 0, `nodes[${i}].atMs`),
      }
      const d = drawer(x.drawer)
      if (d) node.drawer = d
      const score = optNum(x.score)
      if (score !== undefined) node.score = Math.min(1, Math.max(0, score))
      if (x.jev !== undefined) node.jev = jevVerdict(x.jev, `nodes[${i}]`)
      const a = attrs(x.attrs)
      if (a) node.attrs = a
      return node
    })
    const edgeIds = new Set<string>()
    const edges = optArr(r.edges, 'edges').map((e, i) => {
      const x = reqObj(e, `edges[${i}]`)
      const id = optStr(x.id) || `e${i}`
      if (edgeIds.has(id)) fail(`edges[${i}].id 重复：${id}`)
      edgeIds.add(id)
      const from = reqStr(x.from, `edges[${i}].from`)
      const to = reqStr(x.to, `edges[${i}].to`)
      if (!nodeIds.has(from) || !nodeIds.has(to)) fail(`edges[${i}] 指向不存在的节点`)
      const edge: ReplayEdge = {
        id, from, to,
        stage: stageKey(x.stage, `edges[${i}]`),
        atMs: reqNum(x.atMs ?? 0, `edges[${i}].atMs`),
        kind: optStr(x.kind) || 'link',
      }
      if (isObj(x.blocked)) edge.blocked = { reason: blockReason(x.blocked.reason, `edges[${i}].blocked`), label: optStr(x.blocked.label) }
      return edge
    })
    const events = optArr(r.events, 'events').map((ev, i) => {
      const x = reqObj(ev, `events[${i}]`)
      const out: ReplayEvent = {
        atMs: reqNum(x.atMs, `events[${i}].atMs`),
        stage: stageKey(x.stage, `events[${i}]`),
        type: optStr(x.type) || 'note',
        label: optStr(x.label),
      }
      if (typeof x.nodeId === 'string' && nodeIds.has(x.nodeId)) out.nodeId = x.nodeId
      if (typeof x.edgeId === 'string' && edgeIds.has(x.edgeId)) out.edgeId = x.edgeId
      return out
    }).sort((a, b) => a.atMs - b.atMs)
    let assembly: ReplayAssembly | null = null
    if (isObj(r.assembly)) {
      const segs = optArr(r.assembly.segments, 'assembly.segments').map((s, i) => {
        const x = reqObj(s, `assembly.segments[${i}]`)
        const b = bp(x.bp)
        return { id: optStr(x.id) || `seg-${i}`, label: optStr(x.label), bp: b, bytes: reqNum(x.bytes, `assembly.segments[${i}].bytes`) }
      })
      const total = segs.reduce((sum, s) => sum + s.bytes, 0)
      assembly = {
        segments: segs,
        totalBytes: optNum(r.assembly.totalBytes) ?? total,
        commonPrefixBytes: Math.max(0, optNum(r.assembly.commonPrefixBytes) ?? 0),
      }
    }
    const privacyBlocks = optArr(r.privacyBlocks, 'privacyBlocks').map((p, i) => {
      const x = reqObj(p, `privacyBlocks[${i}]`)
      return { edgeId: optStr(x.edgeId), nodeId: optStr(x.nodeId), reason: blockReason(x.reason, `privacyBlocks[${i}]`), label: optStr(x.label) }
    })
    const selfNotes = optArr(r.selfNotes, 'selfNotes').map((s, i) => {
      const x = reqObj(s, `selfNotes[${i}]`)
      return { id: optStr(x.id) || `self-${i}`, atMs: reqNum(x.atMs ?? 0, `selfNotes[${i}].atMs`), text: optStr(x.text), terminal: x.terminal === true }
    })
    const jevDecisions = optArr(r.jevDecisions, 'jevDecisions').map((j, i) => {
      const x = reqObj(j, `jevDecisions[${i}]`)
      const out: ReplayJevDecision = { nodeId: reqStr(x.nodeId, `jevDecisions[${i}].nodeId`), verdict: jevVerdict(x.verdict, `jevDecisions[${i}]`), reason: optStr(x.reason) }
      const score = optNum(x.score)
      if (score !== undefined) out.score = score
      return out
    })
    const coverageRaw = isObj(r.coverage) ? r.coverage : {}
    const lastStageEnd = Math.max(...stages.map((s) => s.endMs))
    return {
      ok: true,
      bundle: {
        schema: REPLAY_SCHEMA,
        id: reqStr(r.id, 'id'),
        createdAt: optStr(r.createdAt),
        query: { text: isObj(r.query) ? optStr(r.query.text) : optStr(r.query) },
        summary: {
          title: optStr(summaryRaw.title),
          durationMs: optNum(summaryRaw.durationMs) ?? lastStageEnd,
          model: optStr(summaryRaw.model),
          ...(optNum(summaryRaw.costUsd) !== undefined ? { costUsd: optNum(summaryRaw.costUsd) } : {}),
        },
        stages: [...stages].sort((a, b) => REPLAY_STAGES.indexOf(a.key) - REPLAY_STAGES.indexOf(b.key)),
        nodes,
        edges,
        events,
        assembly,
        privacyBlocks,
        selfNotes,
        jevDecisions,
        cacheXRay: r.cacheXRay ? normalizeCacheXRay(r.cacheXRay) : null,
        coverage: {
          complete: coverageRaw.complete !== false,
          nodes: optNum(coverageRaw.nodes) ?? nodes.length,
          edges: optNum(coverageRaw.edges) ?? edges.length,
          missing: optArr(coverageRaw.missing, 'coverage.missing').filter((m): m is string => typeof m === 'string'),
        },
      },
    }
  } catch (e) {
    if (e instanceof ReplayShapeError) return { ok: false, error: e.message }
    return { ok: false, error: '回放文件无法解析' }
  }
}
