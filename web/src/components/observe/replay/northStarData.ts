import { summarizePreJevExclusions } from './contextTimeline'
import { delivered } from './delivery'
import { isMemory } from './memoryMap'
import type { PreparedReplay, ReplayFrame } from './replayFrame'
import { activeRoundAt } from './signal'
import {
  canvasLabel,
  REPLAY_STAGES,
  type JevVerdict,
  type ObserveReplayBundle,
  type ReplayNode,
  type ReplayPrivacyBlock,
  type ReplayRoundToolInfo,
  type ReplayStageKey,
} from './types'

export type FlowStepState = 'idle' | 'active' | 'done'

export interface FlowMemoryChip {
  id: string
  index: number
  label: string
  alias?: string
  isVector: boolean
  isHop: boolean
  visible: boolean
  delivered: boolean
  verdict?: JevVerdict
  drawer?: string
  selected: boolean
}

export interface MiniGraphNode {
  id: string
  label: string
  x: number
  y: number
  role: 'seed' | 'hop'
  visible: boolean
  delivered: boolean
  selected: boolean
}

export interface MiniGraphEdge {
  id: string
  x1: number
  y1: number
  x2: number
  y2: number
  visible: boolean
  note?: string
}

export type SecondaryToolCategory = 'vector' | 'structured' | 'source' | 'web' | 'other'

export interface FlowToolChip {
  id: string
  nodeId?: string
  round: number
  tool: string
  label: string
  category: SecondaryToolCategory
  categoryLabel: string
  count: number
  countKnown: boolean
  durationMs: number
  outputBytes: number
  error: boolean
  visible: boolean
  selected: boolean
}

export interface FlowRoundCard {
  round: number
  nodeId?: string
  badge: string
  title: string
  tools: FlowToolChip[]
  usesInternalMemory: boolean
  cacheHitPct: number | null
  durationMs: number
  outputBytes: number
  state: FlowStepState
  isR1Tools: boolean
  isSynthesisOnly: boolean
}

export interface NorthStarViewModel {
  question: string
  questionNodeId?: string
  guardNodeId?: string
  promptNodeId?: string
  redacted: boolean
  stageState: Record<ReplayStageKey, FlowStepState>
  retrieval: {
    chips: FlowMemoryChip[]
    visibleCount: number
    totalCount: number
    vectorCount: number
  }
  graphCore: {
    nodes: MiniGraphNode[]
    edges: MiniGraphEdge[]
    hopCount: number
    visibleHopCount: number
  }
  privacy: {
    blocks: ReplayPrivacyBlock[]
    totalBlocked: number
  }
  jev: {
    candidates: number
    reviewed: number
    kept: number
    opened: number
    dropped: number
    trimmedBeforeJev: number
    trimmedSummary: string
    items: FlowMemoryChip[]
  }
  prefix: {
    directoryBytes: number
    directoryEntities: number
    contextBytes: number
    promptBytes: number
    totalBytes: number
    cacheHitPct: number | null
    selfMode: 'tail' | 'tool' | 'none'
    selfCount: number
    selfNodeId?: string
  }
  r1: {
    model: string
    dynamicDeliveredCount: number
    durationMs: number
    cacheHitPct: number | null
    continuesToRN: boolean
    roundNodeId?: string
  }
  rn: {
    hasRN: boolean
    roundCount: number
    activeRound: number
    totalCalls: number
    totalOutputBytes: number
    rounds: FlowRoundCard[]
  }
  finalAnswer: {
    ready: boolean
    totalDurationMs: number
    preview: string
    status: string
  }
}

const TOOL_LABELS: Record<string, string> = {
  archivist_search_memories: '记忆检索',
  archivist_search_sources: '来源检索',
  archivist_scan_sources: '来源扫描',
  archivist_deep_research: '深度调研',
  archivist_investigate_graph: '图谱侦查',
  archivist_browse_group: '目录浏览',
  archivist_read_evidence: '查阅原文',
  archivist_read_self_diary: '翻阅自我日记',
  archivist_read_persona: '读取画像',
  shopkeeper_inspect: '项目详情',
  scout_web_search: '网络检索',
  scout_fetch_webpage: '读取网页',
  scout_check_x: '查 X 动态',
  scout_check_gmail: '查 Gmail',
  butler_check_schedule: '查日程',
  butler_check_context: '查上下文',
  consult_specialist: '专家会诊',
  web_search: '网络检索',
}

const CATEGORY_LABELS: Record<SecondaryToolCategory, string> = {
  vector: '档案检索',
  structured: '图谱 / 结构',
  source: '原文 / 日记',
  web: '网络 / 外部',
  other: '专项工具',
}

const STATIC_REVIEW_PATHS = new Set([
  'stable',
  'handover',
  'history',
  'workspace',
  'anchor',
  'plan',
  'proof',
  'heavy',
  'tool',
])

function classifyTool(tool: string): SecondaryToolCategory {
  const name = tool.toLowerCase()
  if (name.includes('read_evidence') || name.includes('read_source') || name.includes('self_diary')) return 'source'
  if (name.includes('web_search') || name.includes('webpage') || name.includes('check_x') || name.includes('check_gmail')) {
    return 'web'
  }
  if (
    name.includes('graph') ||
    name.includes('persona') ||
    name.includes('browse_group') ||
    name.includes('schedule') ||
    name.includes('shopkeeper')
  ) {
    return 'structured'
  }
  if (name.includes('search') || name.includes('scan') || name.includes('deep_research')) return 'vector'
  return 'other'
}

export function formatBytesCompact(bytes: number): string {
  if (bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  return `${(bytes / 1024).toFixed(bytes >= 10240 ? 0 : 1)} KB`
}

function deriveStageStates(frame: ReplayFrame): Record<ReplayStageKey, FlowStepState> {
  const activeIdx = REPLAY_STAGES.indexOf(frame.stage)
  const out = {} as Record<ReplayStageKey, FlowStepState>
  for (let i = 0; i < REPLAY_STAGES.length; i++) {
    const key = REPLAY_STAGES[i]
    if (activeIdx < 0) out[key] = 'idle'
    else if (i < activeIdx) out[key] = 'done'
    else if (i === activeIdx) out[key] = 'active'
    else out[key] = 'idle'
  }
  return out
}

function buildMiniGraph(
  bundle: ObserveReplayBundle,
  frame: ReplayFrame,
  seeds: FlowMemoryChip[],
  realHopIds: Set<string>,
  selectedId: string | null,
): NorthStarViewModel['graphCore'] {
  const nodeById = new Map<string, ReplayNode>()
  const nodeByMemId = new Map<string, ReplayNode>()
  for (const n of bundle.nodes) {
    nodeById.set(n.id, n)
    if (n.memoryId) nodeByMemId.set(n.memoryId, n)
  }

  const hasContextEvents = (bundle.contextEvents?.length ?? 0) > 0
  const seedIds = new Set<string>()
  const hopIds = new Set<string>()
  const pairs: { id: string; from: string; to: string; visible: boolean; note?: string }[] = []

  // Prefer recorded contextEvents graph_hop discoveries so plan_entity directory edges are never miscounted as graph hops.
  if (hasContextEvents) {
    for (const ev of bundle.contextEvents ?? []) {
      if (ev.source !== 'graph_hop' || !ev.memoryId) continue
      const toNode = nodeByMemId.get(ev.memoryId) ?? nodeById.get(ev.memoryId)
      if (!toNode || toNode.drawer === 'vault' || toNode.drawer === 'private') continue
      const fromNode = ev.parentId ? (nodeByMemId.get(ev.parentId) ?? nodeById.get(ev.parentId)) : undefined
      hopIds.add(toNode.id)
      if (fromNode && fromNode.id !== toNode.id) {
        seedIds.add(fromNode.id)
        const edgeId = `ctx-hop-${fromNode.id}-${toNode.id}`
        if (!pairs.some((p) => p.id === edgeId)) {
          pairs.push({
            id: edgeId,
            from: fromNode.id,
            to: toNode.id,
            visible: frame.visibleNodes.has(toNode.id),
            note: ev.note,
          })
        }
      }
    }
  } else {
    // Legacy/synthetic bundles without contextEvents: use recorded non-plan hop edges.
    for (const e of bundle.edges) {
      if (e.via !== 'hop' || e.basis !== 'recorded') continue
      const fromNode = nodeById.get(e.from)
      const toNode = nodeById.get(e.to)
      if (!fromNode || !toNode || toNode.memorySource === 'plan' || toNode.kind === 'entity') continue
      seedIds.add(e.from)
      hopIds.add(e.to)
      pairs.push({
        id: e.id,
        from: e.from,
        to: e.to,
        visible: frame.visibleEdges.has(e.id),
      })
    }
  }

  // Keep mini-graph crisp and legible: up to 3 seeds on upper row, up to 3 hops on lower row (zero text overlap).
  const seedList = (seedIds.size > 0 ? [...seedIds] : seeds.map((s) => s.id)).slice(0, 3)
  const hopList = [...hopIds].filter((id) => !seedList.includes(id)).slice(0, 3)

  const coords = new Map<string, MiniGraphNode>()
  const placeRow = (ids: string[], y: number, role: 'seed' | 'hop') => {
    const n = ids.length
    if (n === 0) return
    const padX = n === 1 ? 170 : n === 2 ? 104 : 62
    const stepX = n <= 1 ? 0 : (340 - padX * 2) / (n - 1)
    ids.forEach((id, idx) => {
      const node = nodeById.get(id)
      if (!node) return
      coords.set(id, {
        id,
        label: canvasLabel(node),
        x: padX + idx * stepX,
        y,
        role,
        visible: frame.visibleNodes.has(id),
        delivered: Boolean(delivered(bundle, frame, node)),
        selected: selectedId === id,
      })
    })
  }
  placeRow(seedList, hopList.length > 0 ? 28 : 48, 'seed')
  placeRow(hopList, 68, 'hop')

  const miniEdges: MiniGraphEdge[] = []
  for (const p of pairs) {
    const a = coords.get(p.from)
    const b = coords.get(p.to)
    if (!a || !b) continue
    miniEdges.push({ id: p.id, x1: a.x, y1: a.y, x2: b.x, y2: b.y, visible: p.visible, note: p.note })
  }

  const hopCount = hasContextEvents ? realHopIds.size : Math.max(pairs.length, realHopIds.size)
  return {
    nodes: [...coords.values()],
    edges: miniEdges,
    hopCount,
    visibleHopCount: pairs.filter((p) => p.visible).length,
  }
}

export function deriveNorthStarView(
  bundle: ObserveReplayBundle,
  frame: ReplayFrame,
  prepared: PreparedReplay,
  selectedId: string | null,
  answer?: string,
  playing = false,
): NorthStarViewModel {
  const stageState = deriveStageStates(frame)
  const nodeById = new Map<string, ReplayNode>()
  const nodeByMemId = new Map<string, ReplayNode>()
  for (const n of bundle.nodes) {
    nodeById.set(n.id, n)
    if (n.memoryId) nodeByMemId.set(n.memoryId, n)
  }

  const allMemories = bundle.nodes.filter(isMemory)
  const r1Memories = allMemories.filter((n) => n.memorySource !== 'tool' && n.lane !== 'self')
  const hasContextEvents = (bundle.contextEvents?.length ?? 0) > 0
  const hasReviewPaths = r1Memories.some((n) => Boolean(n.reviewPath))

  const vectorIds = new Set<string>()
  const realHopIds = new Set<string>()
  const dynamicContextIds = new Set<string>()

  for (const e of bundle.edges) {
    if (e.via === 'vector') vectorIds.add(e.to)
    if (!hasContextEvents && e.via === 'hop' && e.basis === 'recorded') {
      const target = nodeById.get(e.to)
      if (target && target.memorySource !== 'plan' && target.kind !== 'entity') {
        realHopIds.add(e.to)
      }
    }
  }
  for (const ev of bundle.contextEvents ?? []) {
    if (!ev.memoryId) continue
    const matched = nodeByMemId.get(ev.memoryId) ?? nodeById.get(ev.memoryId)
    const id = matched?.id ?? ev.memoryId
    if (ev.source === 'vector_seed') {
      vectorIds.add(id)
      dynamicContextIds.add(id)
    } else if (ev.source === 'graph_hop') {
      realHopIds.add(id)
      dynamicContextIds.add(id)
    } else if (ev.source === 'retrieval' || ev.source === 'jev_open') {
      dynamicContextIds.add(id)
    }
  }

  // Map JEV decisions cleanly across both nodeId and refNodeId (live bundles use alias nodeIds like S6/M1).
  const jevByRefId = new Map<string, { decisionNodeId: string; verdict: JevVerdict }>()
  for (const d of bundle.jevDecisions) {
    const verdict = frame.jev.get(d.nodeId) ?? prepared.jev.get(d.nodeId) ?? d.verdict
    jevByRefId.set(d.nodeId, { decisionNodeId: d.nodeId, verdict })
    if (d.refNodeId) {
      jevByRefId.set(d.refNodeId, { decisionNodeId: d.nodeId, verdict })
    }
  }

  const directoryEntities = r1Memories.filter((n) => n.memorySource === 'plan' || n.kind === 'entity').length

  // Left-side Hybrid Retrieval pool: strictly dynamic recall hits, NEVER static BP2/L1/L2a/L3 context references!
  const retrievalPool = r1Memories.filter((n) => {
    if (n.memorySource === 'plan' || n.kind === 'entity') return false
    if (n.drawer === 'vault' || n.drawer === 'private') return false
    if (hasContextEvents || hasReviewPaths) {
      if (vectorIds.has(n.id) || realHopIds.has(n.id) || jevByRefId.has(n.id)) return true
      if (n.reviewPath && STATIC_REVIEW_PATHS.has(n.reviewPath)) return false
      if (n.memorySource === 'candidate') return true
      if (n.reviewPath && ['candidate', 'budget', 'direct', 'fallback', 'skipped'].includes(n.reviewPath)) return true
      if (dynamicContextIds.has(n.id)) return true
      return false
    }
    return true
  })

  const chips: FlowMemoryChip[] = retrievalPool.map((n, idx) => {
    const isVector = vectorIds.has(n.id) || (!!n.memoryId && vectorIds.has(n.memoryId))
    const isHop = realHopIds.has(n.id) || (!!n.memoryId && realHopIds.has(n.memoryId))
    const jInfo = jevByRefId.get(n.id)
    return {
      id: n.id,
      index: idx + 1,
      label: canvasLabel(n),
      alias: n.alias,
      isVector,
      isHop,
      visible: frame.visibleNodes.has(n.id),
      delivered: Boolean(delivered(bundle, frame, n)),
      verdict: jInfo?.verdict,
      drawer: n.drawer,
      selected: selectedId === n.id,
    }
  })

  const orderedChips = [...chips].sort((a, b) => {
    const pa = a.isVector ? 0 : a.isHop ? 1 : 2
    const pb = b.isVector ? 0 : b.isHop ? 1 : 2
    return pa - pb || a.index - b.index
  })
  orderedChips.forEach((c, i) => {
    c.index = i + 1
  })

  const seedChips = orderedChips.filter((c) => !c.isHop)
  const graphCore = buildMiniGraph(bundle, frame, seedChips, realHopIds, selectedId)

  // JEV decisions directly from bundle.jevDecisions so counts ALWAYS match real reviewed candidates!
  const visibleJevItems: FlowMemoryChip[] = []
  let kept = 0
  let opened = 0
  let dropped = 0
  let jevIdx = 0
  for (const d of bundle.jevDecisions) {
    const target = nodeById.get(d.refNodeId ?? d.nodeId) ?? nodeById.get(d.nodeId)
    if (target && (target.drawer === 'vault' || target.drawer === 'private')) continue
    const revealed = stageState.sieve === 'done' || frame.jev.has(d.nodeId)
    const verdict = frame.jev.get(d.nodeId) ?? d.verdict
    if (revealed) {
      if (verdict === 'keep') kept++
      else if (verdict === 'open') opened++
      else if (verdict === 'dropped') dropped++
    }
    jevIdx++
    const clickId = target?.id ?? d.nodeId
    visibleJevItems.push({
      id: clickId,
      index: jevIdx,
      label: target ? canvasLabel(target) : d.nodeId,
      alias: target?.alias ?? (/^(?:AR|PJ|TP|PE|OR|PL|[MSEG])\d+$/i.test(d.nodeId) ? d.nodeId : undefined),
      isVector: target ? vectorIds.has(target.id) : false,
      isHop: target ? realHopIds.has(target.id) : false,
      visible: revealed,
      delivered: target ? Boolean(delivered(bundle, frame, target)) : verdict === 'keep' || verdict === 'open',
      verdict: revealed ? verdict : undefined,
      drawer: target?.drawer,
      selected: selectedId === clickId,
    })
  }

  // Count recalled items explicitly trimmed or blocked before reaching JEV so
  // the funnel explains the exact delta between total recall and JEV review.
  const jevRefIds = new Set<string>()
  for (const d of bundle.jevDecisions) {
    jevRefIds.add(d.nodeId)
    if (d.refNodeId) jevRefIds.add(d.refNodeId)
  }
  const preJev =
    stageState.sieve !== 'idle'
      ? summarizePreJevExclusions(
          retrievalPool,
          frame,
          jevRefIds,
          (n) => Boolean(delivered(bundle, frame, n)),
          { includeBudgetPath: true, ignoreCursor: true },
        )
      : null
  const trimmedBeforeJev = preJev ? preJev.trimmed + preJev.blocked : 0

  let promptBytes = 0
  let directoryBytes = 0
  let contextBytes = 0
  for (const seg of bundle.assembly?.segments ?? []) {
    if (seg.bp === 'bp1') promptBytes += seg.bytes
    else if (seg.bp === 'bp2') directoryBytes += seg.bytes
    else if (seg.bp === 'bp3') contextBytes += seg.bytes
  }
  const r1Round = bundle.rounds?.[0]
  const cacheHitPct =
    r1Round && r1Round.inputTokens > 0
      ? Math.round((r1Round.cachedInputTokens / r1Round.inputTokens) * 100)
      : null

  const selfNotes = bundle.selfNotes ?? []
  const selfNode = bundle.nodes.find((n) => n.lane === 'self')
  const selfMode: 'tail' | 'tool' | 'none' =
    selfNotes.some((n) => n.source === 'reference' || n.source === 'related')
      ? 'tail'
      : selfNotes.some((n) => n.source === 'tool')
        ? 'tool'
        : selfNode
          ? 'tail'
          : 'none'

  // Dynamic per-round cards: R1's own tools are clearly labeled as R1's dispatched tools (no duplicate "第 1 轮" inference!),
  // and R2..RN clearly show per-round model inference + tools dispatched in that round.
  const roundNodes = bundle.nodes.filter((n) => n.kind === 'round')
  const toolNodes = bundle.nodes.filter((n) => n.kind === 'tool' || n.attrs?.fromTool === 1)
  const selectedNode = selectedId ? (nodeById.get(selectedId) ?? null) : null
  const activeRoundRaw = activeRoundAt(bundle, frame.cursorMs, selectedNode)

  const dynamicRounds: FlowRoundCard[] = []
  let totalCalls = 0
  let totalOutputBytes = 0

  const atEnd = !playing && frame.durationMs > 0 && frame.cursorMs >= frame.durationMs
  const roundStateFor = (roundNum: number, hasVisibleTool: boolean): FlowStepState => {
    if (stageState.rounds === 'idle') return 'idle'
    if (atEnd) return 'done'
    if (activeRoundRaw != null) {
      if (roundNum < activeRoundRaw) return 'done'
      if (roundNum === activeRoundRaw) return 'active'
      return 'idle'
    }
    return hasVisibleTool ? 'active' : 'done'
  }

  if (bundle.rounds?.length) {
    let toolCursor = 0
    for (const r of bundle.rounds) {
      const chipsInRound: FlowToolChip[] = r.tools.map((t: ReplayRoundToolInfo, ti: number) => {
        const matchedNode = toolNodes[toolCursor]
        toolCursor++
        const cat = classifyTool(t.tool)
        const visible = matchedNode ? frame.visibleNodes.has(matchedNode.id) : stageState.rounds !== 'idle'
        return {
          id: matchedNode?.id ?? `r${r.round}-t${ti}-${t.tool}`,
          nodeId: matchedNode?.id,
          round: r.round,
          tool: t.tool,
          label: TOOL_LABELS[t.tool] ?? t.tool,
          category: cat,
          categoryLabel: CATEGORY_LABELS[cat],
          count: t.count,
          countKnown: t.countKnown ?? true,
          durationMs: t.durationMs,
          outputBytes: t.outputBytes,
          error: t.error,
          visible,
          selected: matchedNode ? selectedId === matchedNode.id : false,
        }
      })
      totalCalls += chipsInRound.length
      const roundOutBytes = chipsInRound.reduce((s, c) => s + c.outputBytes, 0)
      totalOutputBytes += roundOutBytes
      const hasTools = chipsInRound.length > 0
      const isR1Tools = r.round === 1 && hasTools
      const isFinalSynthesis = !hasTools && r.round > 1
      if (hasTools || isFinalSynthesis) {
        const rCache =
          r.inputTokens > 0 ? Math.round((r.cachedInputTokens / r.inputTokens) * 100) : null
        const matchedRoundNode = roundNodes.find((rn) => Number(rn.attrs?.round ?? 0) === r.round)
        dynamicRounds.push({
          round: r.round,
          nodeId: matchedRoundNode?.id,
          badge: isR1Tools ? 'R1 工具' : `R${r.round}`,
          title: isR1Tools
            ? '首轮派出的查证工具'
            : isFinalSynthesis
              ? `第 ${r.round} 轮推理 · 最终收束`
              : `第 ${r.round} 轮推理`,
          tools: chipsInRound,
          usesInternalMemory: chipsInRound.some(
            (c) => c.category === 'vector' || c.category === 'structured' || c.category === 'source',
          ),
          cacheHitPct: isR1Tools ? null : rCache,
          durationMs: isR1Tools ? 0 : r.durationMs,
          outputBytes: roundOutBytes,
          state: roundStateFor(r.round, chipsInRound.some((c) => c.visible)),
          isR1Tools,
          isSynthesisOnly: isFinalSynthesis,
        })
      }
    }
  } else if (toolNodes.length > 0) {
    const grouped = new Map<number, FlowToolChip[]>()
    for (const n of toolNodes) {
      const rNum = Number(n.attrs?.round ?? 1) || 1
      const rawTool = String(n.attrs?.tool ?? n.label)
      const cat = classifyTool(rawTool)
      const chip: FlowToolChip = {
        id: n.id,
        nodeId: n.id,
        round: rNum,
        tool: rawTool,
        label: TOOL_LABELS[rawTool] ?? canvasLabel(n),
        category: cat,
        categoryLabel: CATEGORY_LABELS[cat],
        count: Number(n.attrs?.hits ?? 0) || 0,
        countKnown: n.attrs?.hits !== undefined,
        durationMs: Number(n.attrs?.durationMs ?? 0) || 0,
        outputBytes: Number(n.attrs?.outputBytes ?? 0) || 0,
        error: Boolean(n.attrs?.error),
        visible: frame.visibleNodes.has(n.id),
        selected: selectedId === n.id,
      }
      totalCalls++
      totalOutputBytes += chip.outputBytes
      const list = grouped.get(rNum) ?? []
      list.push(chip)
      grouped.set(rNum, list)
    }
    for (const rNum of [...grouped.keys()].sort((a, b) => a - b)) {
      const list = grouped.get(rNum) ?? []
      const isR1Tools = rNum === 1
      dynamicRounds.push({
        round: rNum,
        badge: isR1Tools ? 'R1 工具' : `R${rNum}`,
        title: isR1Tools ? '首轮派出的查证工具' : `第 ${rNum} 轮推理`,
        tools: list,
        usesInternalMemory: list.some(
          (c) => c.category === 'vector' || c.category === 'structured' || c.category === 'source',
        ),
        cacheHitPct: null,
        durationMs: 0,
        outputBytes: list.reduce((s, c) => s + c.outputBytes, 0),
        state: roundStateFor(rNum, list.some((c) => c.visible)),
        isR1Tools,
        isSynthesisOnly: false,
      })
    }
  }

  const roundCount = bundle.rounds?.length ? bundle.rounds.length : Math.max(dynamicRounds.length, 1)
  const hasRN = dynamicRounds.length > 0
  const activeRound = activeRoundRaw ?? (hasRN && stageState.rounds !== 'idle' ? roundCount : 1)

  // Dynamic memories delivered from the left retrieval/JEV funnel ONLY (never counting static BP2 L1/L2a rules!).
  const dynamicDeliveredCount =
    bundle.jevDecisions.length > 0
      ? kept + opened
      : orderedChips.filter((c) => c.delivered).length

  const totalBlocked = bundle.privacyBlocks.reduce(
    (sum, b) => sum + Math.max(1, Number(b.label.match(/\d+/)?.[0] ?? 1)),
    0,
  )

  const lastRound = dynamicRounds.at(-1)
  const finalReady = hasRN
    ? stageState.rounds !== 'idle' && (lastRound ? lastRound.state !== 'idle' : true)
    : stageState.assemble !== 'idle' || stageState.rounds !== 'idle'
  const cleanAnswer = (answer ?? '').replace(/\s+/g, ' ').trim()
  const rawStatus = bundle.summary.status || 'returned'
  const statusLabel =
    rawStatus === 'returned'
      ? '已完成回答'
      : rawStatus === 'failed'
        ? '调用失败'
        : rawStatus === 'unknown'
          ? '状态未知'
          : rawStatus

  const queryNode = bundle.nodes.find((n) => n.kind === 'query' || n.kind === 'origin')
  const guardNode = bundle.nodes.find((n) => n.kind === 'guard')
  const promptNode = bundle.nodes.find((n) => n.kind === 'prompt')

  // R1's own duration (from rounds[0] when multi-round, falling back to summary.durationMs for single-round calls).
  const r1OwnDurationMs = r1Round && r1Round.durationMs > 0 ? r1Round.durationMs : bundle.summary.durationMs

  return {
    question: bundle.query.text || bundle.summary.title,
    questionNodeId: queryNode?.id,
    guardNodeId: guardNode?.id,
    promptNodeId: promptNode?.id,
    redacted: Boolean(bundle.query.redacted),
    stageState,
    retrieval: {
      chips: orderedChips,
      visibleCount: orderedChips.filter((c) => c.visible).length,
      totalCount: orderedChips.length,
      vectorCount: orderedChips.filter((c) => c.isVector).length,
    },
    graphCore,
    privacy: {
      blocks: bundle.privacyBlocks,
      totalBlocked,
    },
    jev: {
      candidates: visibleJevItems.length,
      reviewed: kept + opened + dropped,
      kept,
      opened,
      dropped,
      trimmedBeforeJev,
      trimmedSummary: preJev?.summaryText ?? '',
      items: visibleJevItems,
    },
    prefix: {
      directoryBytes,
      directoryEntities,
      contextBytes,
      promptBytes,
      totalBytes: bundle.assembly?.totalBytes ?? promptBytes + directoryBytes + contextBytes,
      cacheHitPct,
      selfMode,
      selfCount: selfNotes.length,
      selfNodeId: selfNode?.id,
    },
    r1: {
      model: bundle.summary.model || '主脑',
      dynamicDeliveredCount,
      durationMs: r1OwnDurationMs,
      cacheHitPct,
      continuesToRN: hasRN,
      roundNodeId: roundNodes[0]?.id,
    },
    rn: {
      hasRN,
      roundCount,
      activeRound,
      totalCalls,
      totalOutputBytes,
      rounds: dynamicRounds,
    },
    finalAnswer: {
      ready: finalReady,
      totalDurationMs: bundle.summary.durationMs,
      preview: cleanAnswer.length > 110 ? cleanAnswer.slice(0, 110) + '…' : cleanAnswer,
      status: statusLabel,
    },
  }
}
