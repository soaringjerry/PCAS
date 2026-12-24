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
  title: string
  tools: FlowToolChip[]
  usesInternalMemory: boolean
  cacheHitPct: number | null
  durationMs: number
  outputBytes: number
  state: FlowStepState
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
    kept: number
    opened: number
    dropped: number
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
    deliveredCount: number
    durationMs: number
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
  hops: FlowMemoryChip[],
  selectedId: string | null,
): NorthStarViewModel['graphCore'] {
  const hopEdges = bundle.edges.filter((e) => e.via === 'hop' && e.basis === 'recorded')
  const nodeById = new Map<string, ReplayNode>()
  for (const n of bundle.nodes) nodeById.set(n.id, n)

  const seedIds = new Set<string>()
  const hopIds = new Set<string>()
  const pairs: { id: string; from: string; to: string; visible: boolean; note?: string }[] = []

  const hopNoteByNode = new Map<string, string>()
  for (const ev of bundle.contextEvents ?? []) {
    if (ev.source === 'graph_hop' && ev.note && ev.memoryId) {
      hopNoteByNode.set(ev.memoryId, ev.note)
    }
  }

  for (const e of hopEdges) {
    if (!nodeById.has(e.from) || !nodeById.has(e.to)) continue
    seedIds.add(e.from)
    hopIds.add(e.to)
    const toNode = nodeById.get(e.to)
    pairs.push({
      id: e.id,
      from: e.from,
      to: e.to,
      visible: frame.visibleEdges.has(e.id),
      note: toNode?.memoryId ? hopNoteByNode.get(toNode.memoryId) : undefined,
    })
  }

  if (pairs.length === 0) {
    const byMemId = new Map<string, ReplayNode>()
    for (const n of bundle.nodes) {
      if (n.memoryId) byMemId.set(n.memoryId, n)
    }
    for (const ev of bundle.contextEvents ?? []) {
      if (ev.source !== 'graph_hop' || !ev.parentId || !ev.memoryId) continue
      const fromNode = byMemId.get(ev.parentId)
      const toNode = byMemId.get(ev.memoryId)
      if (!fromNode || !toNode || fromNode.id === toNode.id) continue
      const edgeId = `ctx-hop-${fromNode.id}-${toNode.id}`
      if (pairs.some((p) => p.id === edgeId)) continue
      seedIds.add(fromNode.id)
      hopIds.add(toNode.id)
      pairs.push({
        id: edgeId,
        from: fromNode.id,
        to: toNode.id,
        visible: frame.visibleNodes.has(toNode.id),
        note: ev.note,
      })
    }
  }

  const seedList = seedIds.size > 0 ? [...seedIds].slice(0, 5) : seeds.slice(0, 5).map((s) => s.id)
  const hopList = [...hopIds].filter((id) => !seedIds.has(id)).slice(0, 6)

  const coords = new Map<string, MiniGraphNode>()
  const W = 340
  const ordered = [
    ...seedList.map((id) => ({ id, role: 'seed' as const })),
    ...hopList.map((id) => ({ id, role: 'hop' as const })),
  ]
  const total = ordered.length
  const padX = 44
  const stepX = total <= 1 ? 0 : (W - padX * 2) / (total - 1)
  ordered.forEach((item, idx) => {
    const node = nodeById.get(item.id)
    if (!node) return
    const x = total <= 1 ? W / 2 : padX + idx * stepX
    const y = item.role === 'seed' ? (idx % 2 === 0 ? 30 : 42) : idx % 2 === 0 ? 64 : 52
    coords.set(item.id, {
      id: item.id,
      label: canvasLabel(node),
      x,
      y,
      role: item.role,
      visible: frame.visibleNodes.has(item.id),
      delivered: Boolean(delivered(bundle, frame, node)),
      selected: selectedId === item.id,
    })
  })

  const miniEdges: MiniGraphEdge[] = []
  for (const p of pairs) {
    const a = coords.get(p.from)
    const b = coords.get(p.to)
    if (!a || !b) continue
    miniEdges.push({ id: p.id, x1: a.x, y1: a.y, x2: b.x, y2: b.y, visible: p.visible, note: p.note })
  }

  return {
    nodes: [...coords.values()],
    edges: miniEdges,
    hopCount: Math.max(pairs.length, hops.length),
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
  const allMemories = bundle.nodes.filter(isMemory)
  const r1Memories = allMemories.filter((n) => n.memorySource !== 'tool' && n.lane !== 'self')

  const vectorIds = new Set<string>()
  const hopIds = new Set<string>()
  for (const e of bundle.edges) {
    if (e.via === 'vector') vectorIds.add(e.to)
    if (e.via === 'hop' && e.basis === 'recorded') hopIds.add(e.to)
  }
  for (const ev of bundle.contextEvents ?? []) {
    if (ev.source === 'vector_seed' && ev.memoryId) vectorIds.add(ev.memoryId)
    if (ev.source === 'graph_hop' && ev.memoryId) hopIds.add(ev.memoryId)
  }

  const directoryEntities = r1Memories.filter((n) => n.memorySource === 'plan' || n.kind === 'entity').length
  const retrievalPool = r1Memories.filter((n) => n.memorySource !== 'plan' && n.kind !== 'entity')
  const chips: FlowMemoryChip[] = retrievalPool.map((n, idx) => {
    const isVector = vectorIds.has(n.id) || (!!n.memoryId && vectorIds.has(n.memoryId))
    const isHop = hopIds.has(n.id) || (!!n.memoryId && hopIds.has(n.memoryId))
    return {
      id: n.id,
      index: idx + 1,
      label: canvasLabel(n),
      alias: n.alias,
      isVector,
      isHop,
      visible: frame.visibleNodes.has(n.id),
      delivered: Boolean(delivered(bundle, frame, n)),
      verdict: prepared.jev.get(n.id),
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
  const hopChips = orderedChips.filter((c) => c.isHop)
  const graphCore = buildMiniGraph(bundle, frame, seedChips, hopChips, selectedId)

  const jevChips = orderedChips.filter((c) => c.verdict !== undefined && c.drawer !== 'vault' && c.drawer !== 'private')
  const kept = jevChips.filter((c) => c.verdict === 'keep').length
  const opened = jevChips.filter((c) => c.verdict === 'open').length
  const dropped = jevChips.filter((c) => c.verdict === 'dropped').length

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

  // Build dynamic per-round cards
  const roundNodes = bundle.nodes.filter((n) => n.kind === 'round')
  const toolNodes = bundle.nodes.filter((n) => n.kind === 'tool' || n.attrs?.fromTool === 1)
  const selectedNode = selectedId ? (bundle.nodes.find((n) => n.id === selectedId) ?? null) : null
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
      const isFinalSynthesis = !hasTools && r.round > 1
      // Show every round that executed tools OR any round > 1 (multi-round synthesis)
      if (hasTools || isFinalSynthesis) {
        const rCache =
          r.inputTokens > 0 ? Math.round((r.cachedInputTokens / r.inputTokens) * 100) : null
        const matchedRoundNode = roundNodes.find((rn) => Number(rn.attrs?.round ?? 0) === r.round)
        dynamicRounds.push({
          round: r.round,
          nodeId: matchedRoundNode?.id,
          title: isFinalSynthesis ? `第 ${r.round} 轮 · 综合收束` : `第 ${r.round} 轮查证`,
          tools: chipsInRound,
          usesInternalMemory: chipsInRound.some(
            (c) => c.category === 'vector' || c.category === 'structured' || c.category === 'source',
          ),
          cacheHitPct: rCache,
          durationMs: r.durationMs,
          outputBytes: roundOutBytes,
          state: roundStateFor(r.round, chipsInRound.some((c) => c.visible)),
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
      dynamicRounds.push({
        round: rNum,
        title: `第 ${rNum} 轮查证`,
        tools: list,
        usesInternalMemory: list.some(
          (c) => c.category === 'vector' || c.category === 'structured' || c.category === 'source',
        ),
        cacheHitPct: null,
        durationMs: list.reduce((s, c) => s + c.durationMs, 0),
        outputBytes: list.reduce((s, c) => s + c.outputBytes, 0),
        state: roundStateFor(rNum, list.some((c) => c.visible)),
        isSynthesisOnly: false,
      })
    }
  }

  const roundCount = bundle.rounds?.length ? bundle.rounds.length : Math.max(dynamicRounds.length, 1)
  const hasRN = dynamicRounds.length > 0
  const activeRound = activeRoundRaw ?? (hasRN && stageState.rounds !== 'idle' ? roundCount : 1)
  const deliveredCount = allMemories.filter((n) => delivered(bundle, frame, n)).length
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

  const queryNode = bundle.nodes.find((n) => n.kind === 'query')
  const guardNode = bundle.nodes.find((n) => n.kind === 'guard')
  const promptNode = bundle.nodes.find((n) => n.kind === 'prompt')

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
      candidates: Math.max(jevChips.length, bundle.jevDecisions.length),
      kept,
      opened,
      dropped,
      items: jevChips,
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
      deliveredCount,
      durationMs: bundle.summary.durationMs,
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
      preview: cleanAnswer.length > 96 ? cleanAnswer.slice(0, 96) + '…' : cleanAnswer,
      status: statusLabel,
    },
  }
}
