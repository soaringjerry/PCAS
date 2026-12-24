import type { ContextStep } from './contextTimeline'
import { parseContextEvents, masked, type ContextEvent } from './contextEvents'
import { parsePath, type ReviewPath } from './review'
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
export const DRAWER_LABEL: Record<ReplayDrawer, string> = {
  public: '公开',
  work: '工作',
  private: '私人',
  vault: '保险箱',
}
export type BlockReason = 'vault' | 'private' | 'self_terminal'
export type JevVerdict = 'keep' | 'open' | 'dropped'
export type AttrValue = string | number | boolean

export interface ReplayStage {
  key: ReplayStageKey
  label: string
  startMs: number
  endMs: number
  summary: string
  timing?: 'logical' | 'measured'
  status?: 'complete' | 'skipped' | 'partial'
}

export function isReplayDetailKey(value: unknown): value is string {
  return typeof value === 'string' && /^[0-9a-f]{32}$/.test(value)
}

/** Owner-only inventory. IDs are local to this call, never workspace keys. */
export interface ReplayMemoryDetail {
  id: string
  /** Opaque owner-only locator. Keep the fetched document out of this bundle. */
  detailKey?: string
  reviewPath?: ReviewPath
  inputSegmentId?: string
  inputForm?: 'summary' | 'source' | 'other'
  source: 'plan' | 'reference' | 'candidate' | 'tool'
  drawer?: ReplayDrawer | 'system_self'
  status: 'visible' | 'unavailable' | 'unlinked' | 'hidden'
  kind?: string
  label?: string
  preview?: string
  graphKey?: string
  nodeId?: string
  via?: 'vector' | 'hop'
  parentId?: string
  alias?: string
  decision?: JevVerdict
  segmentId?: string
  score?: number
}

export interface ReplayNode {
  id: string
  kind: 'round' | 'tool' | 'segment' | 'entity' | 'memory' | 'origin' | 'note' | (string & Record<never, never>)
  label: string
  stage: ReplayStageKey
  lane: ReplayLane
  atMs: number
  alias?: string
  /** Owner-only lookup. Never persisted in a redacted export. */
  graphKey?: string
  /** View-only fields. Never accepted from an imported node or exported. */
  preview?: string
  memoryId?: string
  ownerVisible?: boolean
  privatePlaceholder?: boolean
  context?: ContextStep[]
  reviewPath?: ReviewPath
  memorySource?: ReplayMemoryDetail['source']
  memoryStatus?: ReplayMemoryDetail['status']
  logicalOrder?: boolean
  drawer?: ReplayDrawer
  score?: number
  jev?: JevVerdict
  attrs?: Record<string, AttrValue>
}

export function canvasLabel(node: ReplayNode): string {
  return node.drawer === 'vault' ? '保险箱条目' : masked(node) ? '私人记忆已脱敏' : node.label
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
  logicalOrder?: boolean
  id: string
  from: string
  to: string
  stage: ReplayStageKey
  atMs: number
  kind: string
  via?: 'round' | 'tool' | 'append' | 'assemble' | 'hop' | 'vector'
  basis?: 'recorded' | 'logical' | 'related'
  blocked?: { reason: BlockReason; label: string }
}

export interface ReplayEvent {
  logicalOrder?: boolean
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
  source?: 'tool' | 'reference' | 'related'
  round?: number
  hitsKnown?: boolean
}

export interface ReplayJevDecision {
  nodeId: string
  refNodeId?: string
  segmentId?: string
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
  status?: string
  durationMs: number
  model: string
  costUsd?: number
}

export type ToolLink = { via: 'hop'; from: string; to: string } | { via: 'vector'; to: string }
export interface ReplayRoundToolInfo {
  memoryLinks?: ToolLink[]
  /** Owner view only. Missing = no per-call log. Empty = no displayable bindings. */
  memoryIds?: string[]
  tool: string
  role: string
  count: number
  outputBytes: number
  durationMs: number
  source?: 'trace' | 'transcript' | 'both'
  countKnown?: boolean
  outputKnown?: boolean
  startedOffsetMs?: number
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
  query: { text: string; redacted?: boolean }
  summary: ReplaySummary
  stages: ReplayStage[]
  rounds?: ReplayRoundInfo[]
  nodes: ReplayNode[]
  memoryDetails?: ReplayMemoryDetail[]
  contextEvents?: ContextEvent[]
  edges: ReplayEdge[]
  events: ReplayEvent[]
  assembly: ReplayAssembly | null
  privacyBlocks: ReplayPrivacyBlock[]
  selfNotes: ReplaySelfNote[]
  jevDecisions: ReplayJevDecision[]
  cacheXRay: CacheXRayReport | null
  coverage: ReplayCoverage
}

export type ParseResult = { ok: true; bundle: ObserveReplayBundle } | { ok: false; error: string }

type Raw = Record<string, unknown>

class ReplayShapeError extends Error {}

const fail = (msg: string): never => {
  throw new ReplayShapeError(msg)
}
const isObj = (v: unknown): v is Raw => Boolean(v) && typeof v === 'object' && !Array.isArray(v)
const reqObj = (v: unknown, where: string): Raw => (isObj(v) ? v : fail(`${where} 必须是对象`))
const reqArr = (v: unknown, where: string): unknown[] => (Array.isArray(v) ? v : fail(`${where} 必须是数组`))
const optArr = (v: unknown, where: string): unknown[] => (v === undefined || v === null ? [] : reqArr(v, where))
const reqStr = (v: unknown, where: string): string =>
  typeof v === 'string' && v.length > 0 ? v : fail(`${where} 缺少文字`)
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

const roundFields = [
  'round',
  'inputTokens',
  'cachedInputTokens',
  'cacheWriteTokens',
  'outputTokens',
  'appendedBytes',
  'movingBreakpoint',
  'durationMs',
  'toolCount',
  'count',
  'outputBytes',
  'error',
  'toolIndex',
  'countKnown',
  'outputKnown',
  'hits',
  'hitsKnown',
  'related',
  'fromTool',
  'bytes',
  'recordedCount',
  'currentCount',
]

export function roundAttrs(value: unknown) {
  if (!isObj(value)) return undefined
  return Object.fromEntries(roundFields.flatMap((key) => (typeof value[key] === 'number' ? [[key, value[key]]] : [])))
}

const toolNames = new Set([
  'archivist_read_persona',
  'archivist_read_evidence',
  'archivist_search_memories',
  'archivist_browse_group',
  'archivist_search_sources',
  'archivist_scan_sources',
  'archivist_investigate_graph',
  'archivist_deep_research',
  'scout_check_gmail',
  'scout_check_x',
  'scout_web_search',
  'web_search',
  'scout_fetch_webpage',
  'butler_check_schedule',
  'butler_check_context',
  'shopkeeper_inspect',
  'consult_specialist',
])
const roleNames = new Set([
  'secretary',
  'archivist',
  'scout',
  'butler',
  'deputy',
  'auditor',
  'shopkeeper',
  'specialist',
])

// A tool can only connect two of its own visible reads. Reject ambiguous
// parents and cycles instead of inventing an order from local row numbers.
function toolLinks(raw: unknown, ids: string[]): ToolLink[] {
  if (!Array.isArray(raw)) return []
  const allowed = new Set(ids)
  const byTarget = new Map<string, ToolLink>()
  for (const item of raw) {
    if (!isObj(item) || typeof item.to !== 'string' || !allowed.has(item.to)) continue
    if (byTarget.has(item.to)) return []
    if (item.via === 'vector' && !item.from) byTarget.set(item.to, { via: 'vector', to: item.to })
    if (item.via === 'hop' && typeof item.from === 'string' && allowed.has(item.from))
      byTarget.set(item.to, { via: 'hop', from: item.from, to: item.to })
  }
  const ordered = new Set<ToolLink>()
  for (const item of byTarget.values()) {
    const branch = new Set<ToolLink>()
    let cur: ToolLink | undefined = item
    while (cur && !ordered.has(cur)) {
      if (branch.has(cur)) return []
      branch.add(cur)
      cur = cur.via === 'hop' ? byTarget.get(cur.from) : undefined
    }
    for (const step of [...branch].reverse()) ordered.add(step)
  }
  return [...ordered]
}

export function replayRounds(value: unknown, visibleMemoryIds?: ReadonlySet<string>): ReplayRoundInfo[] {
  return optArr(value, 'rounds').map((item, i) => {
    const r = reqObj(item, `rounds[${i}]`)
    const tools = optArr(r.tools, 'tools').map((item): ReplayRoundToolInfo => {
      const t = reqObj(item, 'tool')
      const tool = optStr(t.tool)
      const role = optStr(t.role)
      const memoryIds =
        visibleMemoryIds && Array.isArray(t.memoryIds)
          ? [...new Set(t.memoryIds.filter((id): id is string => typeof id === 'string' && visibleMemoryIds.has(id)))]
          : undefined
      const memoryLinks =
        memoryIds && (tool === 'archivist_search_memories' || tool === 'archivist_deep_research')
          ? toolLinks(t.memoryLinks, memoryIds)
          : undefined
      return {
        ...(memoryIds ? { memoryIds } : {}),
        ...(memoryLinks?.length ? { memoryLinks } : {}),
        tool: toolNames.has(tool) ? tool : 'unknown',
        role: roleNames.has(role) ? role : '',
        source: t.source === 'trace' || t.source === 'transcript' || t.source === 'both' ? t.source : undefined,
        countKnown: typeof t.countKnown === 'boolean' ? t.countKnown : optNum(t.count) !== undefined,
        outputKnown: typeof t.outputKnown === 'boolean' ? t.outputKnown : optNum(t.outputBytes) !== undefined,
        startedOffsetMs: optNum(t.startedOffsetMs),
        count: optNum(t.count) ?? 0,
        outputBytes: optNum(t.outputBytes) ?? 0,
        durationMs: optNum(t.durationMs) ?? 0,
        error: t.error === true || t.error === 1,
      }
    })
    return {
      round: reqNum(r.round, 'round'),
      toolsOffered: r.toolsOffered === true,
      toolsDisabledWhy:
        r.toolsDisabledWhy === 'synthesis_retry' || r.toolsDisabledWhy === 'budget_or_limit' ? r.toolsDisabledWhy : '',
      movingBreakpoint: r.movingBreakpoint === true,
      appendedBytes: optNum(r.appendedBytes) ?? 0,
      inputTokens: optNum(r.inputTokens) ?? 0,
      cachedInputTokens: optNum(r.cachedInputTokens) ?? 0,
      cacheWriteTokens: optNum(r.cacheWriteTokens) ?? 0,
      outputTokens: optNum(r.outputTokens) ?? 0,
      costUsd: optNum(r.costUsd) ?? 0,
      durationMs: optNum(r.durationMs) ?? 0,
      toolCount: optNum(r.toolCount) ?? tools.length,
      tools,
    }
  })
}

// Optional owner data cannot upgrade a hidden, missing or unlinked reference
// to visible. Drop malformed entries without losing the underlying trace.
function ownerInventory(
  raw: unknown,
  nodes: Map<string, ReplayNode>,
  assembly: ReplayAssembly | null,
  protectedIds: Set<string>,
  owner: boolean,
) {
  if (!Array.isArray(raw)) return []
  const localId = /^memory-[1-9]\d*$/
  const seen = new Set<string>()
  const segments = new Set(assembly?.segments.filter((s) => s.bp === 'tail').map((s) => s.id))
  const out: ReplayMemoryDetail[] = []
  for (const value of raw) {
    if (!isObj(value)) continue
    const { id, source, status, nodeId, alias, kind, decision, segmentId } = value
    if (typeof id !== 'string' || !localId.test(id) || seen.has(id)) continue
    if (
      (value.drawer === 'vault' || value.drawer === 'system_self') &&
      (status === 'hidden' || status === 'unavailable')
    ) {
      seen.add(id)
      out.push({ id, source: 'reference', status: 'hidden', drawer: value.drawer })
      continue
    }
    if (value.drawer === 'private' && status === 'unavailable') {
      seen.add(id)
      out.push({ id, source: 'reference', status, drawer: 'private' })
      continue
    }
    if (protectedIds.has(id) || protectedIds.has(optStr(nodeId)) || protectedIds.has(optStr(alias))) continue
    seen.add(id)
    if (source !== 'plan' && source !== 'reference' && source !== 'candidate' && source !== 'tool') continue
    // Pure tool references are not initial recall, a JEV candidate, or an
    // upgrade to a pre-existing node. A reused memory keeps its original source.
    if (source === 'tool' && (status !== 'visible' || nodeId || alias || value.via)) continue
    if (status !== 'visible' && status !== 'unavailable' && status !== 'unlinked') continue
    const personal =
      value.drawer === 'private' && status === 'visible' && (!owner || isReplayDetailKey(value.detailKey))
    if (
      [kind, value.privacy, value.drawer, value.lane].some(
        (x) => ['vault', 'system_self', 'self'].includes(optStr(x)) || (!personal && x === 'private'),
      )
    )
      continue
    const row: ReplayMemoryDetail = { id, source, status }
    if (drawer(value.drawer)) row.drawer = drawer(value.drawer)
    if (nodeId) {
      const n = nodes.get(optStr(nodeId))
      if (
        !n ||
        n.stage !== 'expand' ||
        n.lane !== 'main' ||
        n.drawer === 'vault' ||
        (n.drawer === 'private' && !personal)
      )
        continue
      if (status !== 'unlinked') row.nodeId = n.id
    }
    if (status === 'visible') {
      if (typeof kind === 'string' && ['claim', 'source', 'entity', 'chunk', 'episode', 'summary'].includes(kind))
        row.kind = kind
      if (
        owner &&
        !personal &&
        !row.nodeId &&
        typeof value.graphKey === 'string' &&
        /^(entity|place|claim|source):[a-zA-Z0-9_-]+$/.test(value.graphKey)
      ) {
        const category = value.graphKey.split(':')[0]
        if (category === row.kind || (category === 'place' && row.kind === 'entity')) row.graphKey = value.graphKey
      }
      const path = parsePath(value.reviewPath)
      if (path && source !== 'tool' && !decision) row.reviewPath = path
      if (owner && isReplayDetailKey(value.detailKey)) row.detailKey = value.detailKey
      if (
        source !== 'tool' &&
        typeof value.inputSegmentId === 'string' &&
        value.inputSegmentId &&
        assembly?.segments.filter((s) => s.id === value.inputSegmentId).length === 1
      ) {
        row.inputSegmentId = value.inputSegmentId
        if (value.inputForm === 'summary' || value.inputForm === 'source' || value.inputForm === 'other')
          row.inputForm = value.inputForm
      }
      if (owner && typeof value.label === 'string') row.label = value.label
      if (owner && typeof value.preview === 'string') row.preview = Array.from(value.preview).slice(0, 120).join('')
      if (owner && optNum(value.score) !== undefined) row.score = optNum(value.score)
      if (value.via === 'vector' && !value.parentId) row.via = 'vector'
      if (value.via === 'hop' && typeof value.parentId === 'string' && localId.test(value.parentId)) {
        row.via = 'hop'
        row.parentId = value.parentId
      }
    }
    if (typeof alias === 'string' && /^[MS]\d+$/.test(alias)) {
      const n = nodes.get(alias)
      if (n && (n.lane !== 'main' || n.drawer === 'vault' || (n.drawer === 'private' && !personal))) continue
      row.alias = alias
      if (decision === 'open' || decision === 'keep' || decision === 'dropped') row.decision = decision
      if (decision !== 'dropped' && typeof segmentId === 'string' && segments.has(segmentId)) row.segmentId = segmentId
    }
    out.push(row)
  }
  return out
}

/** Strict runtime validator for `coyume.replay/v1`. Unknown fields are dropped, so the
 *  parsed bundle only ever carries whitelisted data into the UI and export path. */
export function parseReplayBundle(raw: unknown, owner = false): ParseResult {
  try {
    const r = reqObj(raw, '回放文件')
    if (r.schema !== REPLAY_SCHEMA) fail(`schema 必须是 ${REPLAY_SCHEMA}`)
    const summaryRaw = isObj(r.summary) ? r.summary : {}
    const stages = reqArr(r.stages, 'stages').map((s, i): ReplayStage => {
      const x = reqObj(s, `stages[${i}]`)
      const key = stageKey(x.key ?? x.id, `stages[${i}]`)
      const startMs = reqNum(x.startMs, `stages[${i}].startMs`)
      const endMs = reqNum(x.endMs, `stages[${i}].endMs`)
      if (endMs < startMs) fail(`stages[${i}] 结束早于开始`)
      return {
        key,
        timing: x.timing === 'measured' || x.timing === 'logical' ? x.timing : undefined,
        status: x.status === 'skipped' || x.status === 'partial' || x.status === 'complete' ? x.status : undefined,
        label: optStr(x.label) || STAGE_LABEL[key],
        startMs,
        endMs,
        summary: optStr(x.summary),
      }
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
      const flags = [x.drawer, x.privacy, x.kind]
      const d = flags.includes('vault')
        ? 'vault'
        : flags.includes('private')
          ? 'private'
          : drawer(x.drawer ?? x.privacy)
      if (d) node.drawer = d
      if (masked(node)) node.label = canvasLabel(node)
      if (
        stage === 'expand' &&
        node.lane === 'main' &&
        (d === 'work' || d === 'public') &&
        typeof x.graphKey === 'string' &&
        /^(entity|place|claim|source):[a-zA-Z0-9_-]+$/.test(x.graphKey)
      )
        node.graphKey = x.graphKey
      if (typeof x.alias === 'string' && /^[MS][0-9]+$/.test(x.alias) && d !== 'vault' && d !== 'private')
        node.alias = x.alias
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
      const stage =
        x.stage !== undefined
          ? stageKey(x.stage, `edges[${i}]`)
          : (nodeStage.get(to) ?? nodeStage.get(from) ?? 'expand')
      edgeStage.set(id, stage)
      const edge: ReplayEdge = {
        id,
        from,
        to,
        stage,
        atMs: reqNum(x.atMs ?? stageStart.get(stage) ?? 0, `edges[${i}].atMs`),
        kind: optStr(x.kind) || optStr(x.via) || 'link',
      }
      if (x.basis === 'recorded' || x.basis === 'logical' || x.basis === 'related') edge.basis = x.basis
      const via = x.via ?? x.kind
      if (
        via === 'round' ||
        via === 'tool' ||
        via === 'append' ||
        via === 'hop' ||
        via === 'vector' ||
        via === 'assemble'
      )
        edge.via = via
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
    const verdictLabel: Record<string, string> = { keep: '保留', open: '调原文', dropped: '筛除' }
    const events = optArr(r.events, 'events')
      .map((ev, i) => {
        const x = reqObj(ev, `events[${i}]`)
        const atMs = reqNum(x.atMs ?? x.t, `events[${i}].atMs`)
        const nodeId = typeof x.nodeId === 'string' && nodeIds.has(x.nodeId) ? x.nodeId : undefined
        const edgeId = typeof x.edgeId === 'string' && edgeIds.has(x.edgeId) ? x.edgeId : undefined
        const stage =
          x.stage !== undefined
            ? stageKey(x.stage, `events[${i}]`)
            : ((nodeId ? nodeStage.get(nodeId) : undefined) ??
              (edgeId ? edgeStage.get(edgeId) : undefined) ??
              stageForTime(atMs))
        const type = optStr(x.type) || optStr(x.kind) || 'note'
        const rawLabel = optStr(x.label)
        const rawVerdict = optStr(x.verdict)
        const node = nodeId ? nodeById.get(nodeId) : undefined
        const link = edgeId ? edges.find((e) => e.id === edgeId) : undefined
        const dst = node ?? (link && nodeById.get(link.to))
        const nodeText = dst ? canvasLabel(dst) : ''
        const fallback = [
          eventKindLabel[type] || type,
          rawVerdict ? verdictLabel[rawVerdict] || rawVerdict : '',
          nodeText,
        ]
          .filter(Boolean)
          .join(' · ')
        const out: ReplayEvent = {
          atMs,
          stage,
          type,
          label:
            dst?.drawer === 'vault' || dst?.drawer === 'private' || link?.blocked ? fallback : rawLabel || fallback,
        }
        if (nodeId) out.nodeId = nodeId
        if (edgeId) out.edgeId = edgeId
        return out
      })
      .sort((a, b) => a.atMs - b.atMs)
    // Production bundles place timing on node_on / edge_run events. Respect explicit
    // times on older and offline nodes, including a time of zero.
    const nodeOn = new Map(events.filter((e) => e.type === 'node_on').map((e) => [e.nodeId, e.atMs]))
    const edgeOn = new Map(
      events.filter((e) => e.type === 'edge_run' || e.type === 'edge_block').map((e) => [e.edgeId, e.atMs]),
    )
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
        const rawBytes =
          optNum(x.bytes) ??
          (optNum(x.endByte) !== undefined
            ? Math.max(0, (optNum(x.endByte) ?? 0) - (optNum(x.startByte) ?? 0))
            : undefined)
        return {
          id: optStr(x.id) || `seg-${i}`,
          label: optStr(x.label),
          bp: b,
          bytes: reqNum(rawBytes, `assembly.segments[${i}].bytes`),
        }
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
      const label =
        (reason === 'private' ? '私人已脱敏' : reason === 'vault' ? '保险箱隔离' : '一跳即止') +
        (count ? ' · ' + count + ' 条' : '')
      return { edgeId: optStr(x.edgeId), nodeId: optStr(x.nodeId) || optStr(x.id), reason, label }
    })
    const selfNotes = optArr(r.selfNotes, 'selfNotes').map((s, i): ReplaySelfNote => {
      const x = reqObj(s, `selfNotes[${i}]`)
      const kind = optStr(x.kind)
      const hits = optNum(x.hits)
      const text = optStr(x.text) || (kind ? (hits ? `${kind}（${hits} 条）` : kind) : '自我记忆')
      return {
        source: x.source === 'tool' || x.source === 'reference' || x.source === 'related' ? x.source : undefined,
        round: optNum(x.round),
        hitsKnown: typeof x.hitsKnown === 'boolean' ? x.hitsKnown : undefined,
        id: optStr(x.id) || `self-${i}`,
        atMs: reqNum(x.atMs ?? nodeOn.get(optStr(x.id)) ?? stageStart.get('guard') ?? 0, `selfNotes[${i}].atMs`),
        text,
        terminal: x.terminal !== false,
      }
    })
    const jevDecisions = optArr(r.jevDecisions, 'jevDecisions').map((j, i) => {
      const x = reqObj(j, `jevDecisions[${i}]`)
      const out: ReplayJevDecision = {
        nodeId: reqStr(x.nodeId ?? x.alias, `jevDecisions[${i}].nodeId`),
        verdict: jevVerdict(x.verdict ?? x.decision, `jevDecisions[${i}]`),
        reason: optStr(x.reason),
        refNodeId: typeof x.refNodeId === 'string' && nodeIds.has(x.refNodeId) ? x.refNodeId : undefined,
        segmentId:
          typeof x.segmentId === 'string' && assembly?.segments.some((s) => s.id === x.segmentId)
            ? x.segmentId
            : undefined,
      }
      const score = optNum(x.score)
      if (score !== undefined) out.score = score
      return out
    })
    const protectedIds = new Set([
      ...privacyBlocks.map((p) => p.nodeId).filter(Boolean),
      ...edges.filter((e) => e.blocked && e.blocked.reason !== 'self_terminal').map((e) => e.to),
      ...nodes
        .filter((n) => n.lane === 'self' || (n.drawer === 'private' && n.stage !== 'expand') || n.drawer === 'vault')
        .map((n) => n.id),
    ])
    // A legacy review may still carry an alias after the referenced node was
    // hidden. Never reattach an online preview through that alias.
    for (const d of jevDecisions) {
      if (d.refNodeId && protectedIds.has(d.refNodeId)) protectedIds.add(d.nodeId)
    }
    const inventory =
      (owner || Array.isArray(r.contextEvents)) && Array.isArray(r.memoryDetails)
        ? ownerInventory(r.memoryDetails, nodeById, assembly, protectedIds, owner)
        : undefined
    const timeline = parseContextEvents(r.contextEvents, inventory, owner)
    // Legacy owner responses never granted private tool references. Only a
    // matching journal entry can identify a private row in the new contract.
    const personalIds = new Set(timeline?.filter((e) => e.drawer === 'private').map((e) => e.memoryId))
    const details =
      owner || timeline ? inventory?.filter((d) => d.drawer !== 'private' || personalIds.has(d.id)) : undefined
    // A dropped candidate can still be included through a separate, recorded
    // placement. Keep it only for a confirmed surviving copy.
    const kept = new Set(
      timeline?.filter((e) => e.actor === 'jev_sieve' && e.action === 'evict' && e.retained).map((e) => e.memoryId),
    )
    for (const d of details ?? [])
      if (d.decision === 'dropped' && !kept.has(d.id)) {
        delete d.inputSegmentId
        delete d.inputForm
      }
    const visibleIds = details ? new Set(details.filter((d) => d.status === 'visible').map((d) => d.id)) : undefined
    const rounds = r.rounds ? replayRounds(r.rounds, visibleIds) : undefined
    const toolIds = new Set(rounds?.flatMap((r) => r.tools.flatMap((t) => t.memoryIds ?? [])))
    const memoryDetails = details?.filter((d) => d.source !== 'tool' || toolIds.has(d.id))
    const detailIds = new Set(memoryDetails?.map((d) => d.id))
    const contextEvents = timeline?.filter((e) => detailIds.has(e.memoryId))
    if (!owner && contextEvents?.length) for (const node of nodes) delete node.graphKey
    const coverageRaw = isObj(r.coverage) ? r.coverage : {}
    const lastStageEnd = Math.max(...stages.map((s) => s.endMs))
    return {
      ok: true,
      bundle: {
        schema: REPLAY_SCHEMA,
        id: reqStr(r.id, 'id'),
        createdAt: optStr(r.createdAt),
        query: { text: isObj(r.query) ? (r.query.redacted === true ? '' : optStr(r.query.text)) : optStr(r.query) },
        summary: {
          title: localizeReplayTitle(optStr(summaryRaw.title), optStr(summaryRaw.kind)),
          durationMs: optNum(summaryRaw.durationMs) ?? lastStageEnd,
          status: ['returned', 'failed', 'unknown'].includes(optStr(summaryRaw.status))
            ? optStr(summaryRaw.status)
            : undefined,
          model: optStr(summaryRaw.model),
          ...(optNum(summaryRaw.costUsd) !== undefined ? { costUsd: optNum(summaryRaw.costUsd) } : {}),
        },
        stages: [...stages].sort((a, b) => REPLAY_STAGES.indexOf(a.key) - REPLAY_STAGES.indexOf(b.key)),
        ...(rounds ? { rounds } : {}),
        ...(memoryDetails ? { memoryDetails } : {}),
        ...(contextEvents ? { contextEvents } : {}),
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
          missing: optArr(coverageRaw.missing ?? coverageRaw.gaps, 'coverage.missing').filter(
            (m): m is string => typeof m === 'string',
          ),
        },
      },
    }
  } catch (e) {
    if (e instanceof ReplayShapeError) return { ok: false, error: e.message }
    return { ok: false, error: '回放文件无法解析' }
  }
}
