import { normalizeCacheXRay, type CacheBreakpointKey, type CacheXRayReport } from '../cache/types'

/** Generic, storage-agnostic slow-motion replay bundle (`schema: "coyume.replay/v1"`).
 *  It names stages, nodes and edges only — never storage tables — so it can be
 *  exported, shared and loaded offline without exposing internals. */

export const REPLAY_SCHEMA = 'coyume.replay/v1'

export type ReplayStageKey = 'origin' | 'expand' | 'guard' | 'sieve' | 'assemble' | 'rounds'
export const REPLAY_STAGES: ReplayStageKey[] = ['origin', 'expand', 'guard', 'sieve', 'assemble', 'rounds']
export const STAGE_LABEL: Record<ReplayStageKey, string> = {
  origin: '问题来源',
  expand: '记忆展开',
  guard: '隐私检查',
  sieve: '证据筛选',
  assemble: '提示词组装',
  rounds: '多轮查证',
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
  kind: 'round' | 'tool' | 'segment' | 'entity' | 'memory' | 'origin' | 'note' | (string & Record<never, never>)
  label: string
  stage: ReplayStageKey
  lane: ReplayLane
  atMs: number
  drawer?: ReplayDrawer
  score?: number
  jev?: JevVerdict
  attrs?: Record<string, AttrValue>
}

export function canvasLabel(node: ReplayNode): string {
  return node.drawer === 'vault' ? '保险箱条目' : node.label
}

const KIND_TITLE_MAP: Record<string, string> = {
  secretary: '前台秘书 · 主回答',
  'secretary.answer': '前台秘书 · 主回答',
  deputy: '副手 · 深度执行',
  organize: '后台记忆归类',
  extract: '记忆抽取',
  extraction: '记忆抽取',
  compare: '记忆比对合并',
  handover: '交接单刷新',
  persona: '画像重算',
  dream_review: '夜间私房日记',
  curiosity: '好奇心夜读',
  graph_weave: '图谱关系编织',
  graph_detective: '图谱暗线巡检',
  butler: '管家巡检',
  selfcheck: '事实自检',
}

function localizeReplayTitle(rawTitle: string, rawKind: string): string {
  const candidate = (rawTitle || rawKind || '').trim()
  if (!candidate) return '执行因果慢镜头'
  return KIND_TITLE_MAP[candidate] ?? candidate
}

export interface ReplayEdge {
  id: string
  from: string
  to: string
  stage: ReplayStageKey
  atMs: number
  kind: string
  via?: 'round' | 'tool' | 'append' | 'assemble' | 'hop' | 'vector'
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

export interface ReplayRoundToolInfo {
  tool: string
  role: string
  count: number
  outputBytes: number
  durationMs: number
  error: boolean
}

export interface ReplayRoundInfo {
  round: number
  toolsOffered: boolean
  toolsDisabledWhy: string
  movingBreakpoint: boolean
  appendedBytes: number
  inputTokens: number
  cachedInputTokens: number
  cacheWriteTokens: number
  outputTokens: number
  costUsd: number
  durationMs: number
  toolCount: number
  tools: ReplayRoundToolInfo[]
}

export interface ObserveReplayBundle {
  schema: typeof REPLAY_SCHEMA
  id: string
  createdAt: string
  query: { text: string }
  summary: ReplaySummary
  stages: ReplayStage[]
  rounds?: ReplayRoundInfo[]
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

function blockReason(v: unknown, where: string, fallbackDrawer?: unknown): BlockReason {
  if (v === 'vault' || v === 'private' || v === 'self_terminal') return v
  const d = drawer(fallbackDrawer)
  if (d === 'vault' || d === 'private') return d
  const s = optStr(v).toLowerCase()
  if (s.includes('vault')) return 'vault'
  if (s.includes('private') || s.includes('policy')) return 'private'
  if (s.includes('self')) return 'self_terminal'
  return fail(`${where} 拦截原因未知：${String(v)}`)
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

const roundFields = ['round', 'inputTokens', 'cachedInputTokens', 'cacheWriteTokens', 'outputTokens',
  'appendedBytes', 'movingBreakpoint', 'durationMs', 'toolCount', 'count', 'outputBytes', 'error']

export function roundAttrs(value: unknown) {
  if (!isObj(value)) return undefined
  return Object.fromEntries(roundFields.flatMap((key) => typeof value[key] === 'number' ? [[key, value[key]]] : []))
}

const toolNames = new Set([
  'archivist_read_persona', 'archivist_read_evidence', 'archivist_search_memories', 'archivist_browse_group',
  'archivist_search_sources', 'archivist_scan_sources', 'archivist_investigate_graph', 'archivist_deep_research',
  'scout_check_gmail', 'scout_check_x', 'scout_web_search', 'web_search', 'scout_fetch_webpage',
  'butler_check_schedule', 'butler_check_context', 'shopkeeper_inspect', 'consult_specialist',
])
const roleNames = new Set(['secretary', 'archivist', 'scout', 'butler', 'deputy', 'auditor', 'shopkeeper', 'specialist'])

export function replayRounds(value: unknown): ReplayRoundInfo[] {
  return optArr(value, 'rounds').map((item, i) => {
    const r = reqObj(item, `rounds[${i}]`)
    const tools = optArr(r.tools, 'tools').map((item) => {
      const t = reqObj(item, 'tool')
      const tool = optStr(t.tool)
      const role = optStr(t.role)
      return {
        tool: toolNames.has(tool) ? tool : 'unknown', role: roleNames.has(role) ? role : '',
        count: optNum(t.count) ?? 0, outputBytes: optNum(t.outputBytes) ?? 0,
        durationMs: optNum(t.durationMs) ?? 0, error: t.error === true || t.error === 1,
      }
    })
    return {
      round: reqNum(r.round, 'round'), toolsOffered: r.toolsOffered === true,
      toolsDisabledWhy: r.toolsDisabledWhy === 'synthesis_retry' || r.toolsDisabledWhy === 'budget_or_limit' ? r.toolsDisabledWhy : '',
      movingBreakpoint: r.movingBreakpoint === true, appendedBytes: optNum(r.appendedBytes) ?? 0,
      inputTokens: optNum(r.inputTokens) ?? 0, cachedInputTokens: optNum(r.cachedInputTokens) ?? 0,
      cacheWriteTokens: optNum(r.cacheWriteTokens) ?? 0, outputTokens: optNum(r.outputTokens) ?? 0,
      costUsd: optNum(r.costUsd) ?? 0, durationMs: optNum(r.durationMs) ?? 0,
      toolCount: optNum(r.toolCount) ?? tools.length, tools,
    }
  })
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
      const key = stageKey(x.key ?? x.id, `stages[${i}]`)
      const startMs = reqNum(x.startMs, `stages[${i}].startMs`)
      const endMs = reqNum(x.endMs, `stages[${i}].endMs`)
      if (endMs < startMs) fail(`stages[${i}] 结束早于开始`)
      return { key, label: optStr(x.label) || STAGE_LABEL[key], startMs, endMs, summary: optStr(x.summary) }
    })
    if (stages.length === 0) fail('stages 不能为空')
    const stageStart = new Map<ReplayStageKey, number>(stages.map((s) => [s.key, s.startMs]))
    const stageForTime = (atMs: number): ReplayStageKey => {
      const hit = stages.find((s) => atMs >= s.startMs && atMs <= s.endMs)
      return hit ? hit.key : stages[0].key
    }
    const nodeIds = new Set<string>()
    const nodeStage = new Map<string, ReplayStageKey>()
    const nodes = reqArr(r.nodes, 'nodes').map((n, i) => {
      const x = reqObj(n, `nodes[${i}]`)
      const id = reqStr(x.id, `nodes[${i}].id`)
      if (nodeIds.has(id)) fail(`nodes[${i}].id 重复：${id}`)
      nodeIds.add(id)
      const stage = stageKey(x.stage, `nodes[${i}]`)
      nodeStage.set(id, stage)
      const node: ReplayNode = {
        id,
        kind: optStr(x.kind) || 'node',
        label: optStr(x.label) || id,
        stage,
        lane: x.lane === 'self' || x.lane === 'system_self' || x.kind === 'system_self' ? 'self' : 'main',
        atMs: reqNum(x.atMs ?? stageStart.get(stage) ?? 0, `nodes[${i}].atMs`),
      }
      const d = [x.drawer, x.privacy, x.kind].includes('vault') ? 'vault' : drawer(x.drawer ?? x.privacy)
      if (d) node.drawer = d
      const score = optNum(x.score)
      if (score !== undefined) node.score = Math.min(1, Math.max(0, score))
      const sieve = x.jev ?? x.sieve
      if (sieve !== undefined && sieve !== '') node.jev = jevVerdict(sieve, `nodes[${i}]`)
      const a = stage === 'rounds' ? roundAttrs(x.attrs) : attrs(x.attrs)
      if (a) node.attrs = a
      return node
    })
    const edgeIds = new Set<string>()
    const edgeStage = new Map<string, ReplayStageKey>()
    const edges = optArr(r.edges, 'edges').map((e, i) => {
      const x = reqObj(e, `edges[${i}]`)
      const id = optStr(x.id) || `e${i}`
      if (edgeIds.has(id)) fail(`edges[${i}].id 重复：${id}`)
      edgeIds.add(id)
      const from = reqStr(x.from, `edges[${i}].from`)
      const to = reqStr(x.to, `edges[${i}].to`)
      if (!nodeIds.has(from) || !nodeIds.has(to)) fail(`edges[${i}] 指向不存在的节点`)
      const stage = x.stage !== undefined ? stageKey(x.stage, `edges[${i}]`) : (nodeStage.get(to) ?? nodeStage.get(from) ?? 'expand')
      edgeStage.set(id, stage)
      const edge: ReplayEdge = {
        id, from, to,
        stage,
        atMs: reqNum(x.atMs ?? stageStart.get(stage) ?? 0, `edges[${i}].atMs`),
        kind: optStr(x.kind) || optStr(x.via) || 'link',
      }
      const via = x.via ?? x.kind
      if (via === 'round' || via === 'tool' || via === 'append' || via === 'hop' || via === 'vector' || via === 'assemble') edge.via = via
      if (isObj(x.blocked)) {
        const reason = blockReason(x.blocked.reason, `edges[${i}].blocked`)
        edge.blocked = { reason, label: optStr(x.blocked.label) || optStr(x.blocked.rule) || reason }
      }
      return edge
    })
    const nodeById = new Map(nodes.map((n) => [n.id, n]))
    const eventKindLabel: Record<string, string> = {
      node_on: '点亮节点',
      edge_run: '沿路径推进',
      edge_block: '规则拦截',
      sieve: '证据筛选',
      assemble: '提示词装配',
    }
    const verdictLabel: Record<string, string> = { keep: '保留', open: '翻原文', dropped: '筛掉' }
    const events = optArr(r.events, 'events').map((ev, i) => {
      const x = reqObj(ev, `events[${i}]`)
      const atMs = reqNum(x.atMs ?? x.t, `events[${i}].atMs`)
      const nodeId = typeof x.nodeId === 'string' && nodeIds.has(x.nodeId) ? x.nodeId : undefined
      const edgeId = typeof x.edgeId === 'string' && edgeIds.has(x.edgeId) ? x.edgeId : undefined
      const stage =
        x.stage !== undefined
          ? stageKey(x.stage, `events[${i}]`)
          : (nodeId ? nodeStage.get(nodeId) : undefined) ?? (edgeId ? edgeStage.get(edgeId) : undefined) ?? stageForTime(atMs)
      const type = optStr(x.type) || optStr(x.kind) || 'note'
      const rawLabel = optStr(x.label)
      const rawVerdict = optStr(x.verdict)
      const node = nodeId ? nodeById.get(nodeId) : undefined
      const nodeText = node ? canvasLabel(node) : ''
      const fallback = [
        eventKindLabel[type] || type,
        rawVerdict ? (verdictLabel[rawVerdict] || rawVerdict) : '',
        nodeText,
      ].filter(Boolean).join(' · ')
      const out: ReplayEvent = {
        atMs,
        stage,
        type,
        label: node?.drawer === 'vault' ? fallback : rawLabel || fallback,
      }
      if (nodeId) out.nodeId = nodeId
      if (edgeId) out.edgeId = edgeId
      return out
    }).sort((a, b) => a.atMs - b.atMs)
    // Production bundles place timing on node_on / edge_run events. Respect explicit
    // times on older and offline nodes, including a time of zero.
    const nodeOn = new Map(events.filter((e) => e.type === 'node_on').map((e) => [e.nodeId, e.atMs]))
    const edgeOn = new Map(events.filter((e) => e.type === 'edge_run' || e.type === 'edge_block').map((e) => [e.edgeId, e.atMs]))
    nodes.forEach((n, i) => {
      if ((r.nodes as Raw[])[i].atMs == null) n.atMs = nodeOn.get(n.id) ?? n.atMs
    })
    edges.forEach((e, i) => {
      if ((r.edges as Raw[])[i].atMs == null) e.atMs = edgeOn.get(e.id) ?? e.atMs
    })
    const cacheXRay = r.cacheXRay ? normalizeCacheXRay(r.cacheXRay) : null
    let assembly: ReplayAssembly | null = null
    if (isObj(r.assembly)) {
      const segs = optArr(r.assembly.segments, 'assembly.segments').map((s, i) => {
        const x = reqObj(s, `assembly.segments[${i}]`)
        const b = bp(x.bp ?? x.role)
        const rawBytes = optNum(x.bytes) ?? (optNum(x.endByte) !== undefined ? Math.max(0, (optNum(x.endByte) ?? 0) - (optNum(x.startByte) ?? 0)) : undefined)
        return { id: optStr(x.id) || `seg-${i}`, label: optStr(x.label), bp: b, bytes: reqNum(rawBytes, `assembly.segments[${i}].bytes`) }
      })
      const total = segs.reduce((sum, s) => sum + s.bytes, 0)
      assembly = {
        segments: segs,
        totalBytes: optNum(r.assembly.totalBytes) ?? total,
        commonPrefixBytes: Math.max(0, optNum(r.assembly.commonPrefixBytes) ?? cacheXRay?.commonPrefixBytes ?? 0),
      }
    }
    const privacyBlocks = optArr(r.privacyBlocks, 'privacyBlocks').map((p, i) => {
      const x = reqObj(p, `privacyBlocks[${i}]`)
      const reason = blockReason(x.reason, `privacyBlocks[${i}]`, x.drawer)
      const count = optNum(x.count)
      const label = optStr(x.label) || (count && count > 1 ? `${DRAWER_LABEL[reason === 'vault' ? 'vault' : 'private']}已拦截 ${count} 条` : optStr(x.reason) || reason)
      return { edgeId: optStr(x.edgeId), nodeId: optStr(x.nodeId) || optStr(x.id), reason, label }
    })
    const selfNotes = optArr(r.selfNotes, 'selfNotes').map((s, i) => {
      const x = reqObj(s, `selfNotes[${i}]`)
      const kind = optStr(x.kind)
      const hits = optNum(x.hits)
      const text = optStr(x.text) || (kind ? (hits ? `${kind}（${hits} 条）` : kind) : '自我记忆')
      return { id: optStr(x.id) || `self-${i}`, atMs: reqNum(x.atMs ?? stageStart.get('guard') ?? 0, `selfNotes[${i}].atMs`), text, terminal: x.terminal !== false }
    })
    const jevDecisions = optArr(r.jevDecisions, 'jevDecisions').map((j, i) => {
      const x = reqObj(j, `jevDecisions[${i}]`)
      const out: ReplayJevDecision = {
        nodeId: reqStr(x.nodeId ?? x.alias, `jevDecisions[${i}].nodeId`),
        verdict: jevVerdict(x.verdict ?? x.decision, `jevDecisions[${i}]`),
        reason: optStr(x.reason) || optStr(x.label),
      }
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
          title: localizeReplayTitle(optStr(summaryRaw.title), optStr(summaryRaw.kind)),
          durationMs: optNum(summaryRaw.durationMs) ?? lastStageEnd,
          model: optStr(summaryRaw.model),
          ...(optNum(summaryRaw.costUsd) !== undefined ? { costUsd: optNum(summaryRaw.costUsd) } : {}),
        },
        stages: [...stages].sort((a, b) => REPLAY_STAGES.indexOf(a.key) - REPLAY_STAGES.indexOf(b.key)),
        ...(r.rounds ? { rounds: replayRounds(r.rounds) } : {}),
        nodes,
        edges,
        events,
        assembly,
        privacyBlocks,
        selfNotes,
        jevDecisions,
        cacheXRay,
        coverage: {
          complete: coverageRaw.partial !== undefined ? coverageRaw.partial !== true : coverageRaw.complete !== false,
          nodes: optNum(coverageRaw.nodes) ?? nodes.length,
          edges: optNum(coverageRaw.edges) ?? edges.length,
          missing: optArr(coverageRaw.missing ?? coverageRaw.gaps, 'coverage.missing').filter((m): m is string => typeof m === 'string'),
        },
      },
    }
  } catch (e) {
    if (e instanceof ReplayShapeError) return { ok: false, error: e.message }
    return { ok: false, error: '回放文件无法解析' }
  }
}
