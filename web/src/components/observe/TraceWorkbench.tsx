import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import {
  AlertTriangle,
  ArrowLeft,
  ArrowUpRight,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronsDownUp,
  ChevronsUpDown,
  Code2,
  Copy,
  Database,
  Download,
  FileText,
  GitBranch,
  Layers,
  RotateCcw,
  Search,
  Undo2,
  X,
} from 'lucide-react'
import { formatHitPct, formatUSD } from '../../domain/team'
import { findThing, thingTitle } from '../../domain/things'
import { formatTimestamp } from '../../domain/time'
import {
  accountingLabel,
  canOfferUndo,
  eventResolutionGuide,
  formatBytes,
  formatCost,
  formatDurationMs,
  formatProviderModel,
  formatTokens,
  formatToolErrorText,
  functionLabel,
  gapLabel,
  planGroupLabel,
  recallDepthLabel,
  refKindLabel,
  toolActionLabel,
  toolErrorLabel,
  toolKindInfo,
  traceRoleLabel,
  type ActivityEvent,
  type ToolTraceItem,
  type UsageCall,
  type UsageCallRef,
  type UsageTraceChainCall,
} from '../../domain/observe'
import {
  parsePromptSections,
  promptLayerColor,
  type ObserveStoryItem,
  type PromptSection,
} from '../../domain/observeStory'
import { useStore } from '../../store/context'
import { useModelCallPayload, useUsageCallTrace } from '../../store/observe'
import { useToast } from '../../store/toast'
import { Chip } from '../controls'
import { RoleBadge } from '../RoleBadge'
import { SourceSheet } from '../SourceSheet'
import { Button, Empty, Spinner, Tag } from '../ui'
import type { TraceSiblingRef } from './ObserveTodayView'

export type WorkbenchTab = 'prompt' | 'evidence' | 'raw' | 'json'
type MobilePane = 'tree' | 'prompt' | 'evidence' | 'raw'
type PromptSort = 'pos' | 'cost'
type RawPane = 'input' | 'system' | 'output' | 'schema'
type RefFilter = 'all' | 'direct' | 'claim' | 'source'

const LINE_WINDOW = 200

function tryPrettyJSON(raw: string): { isJSON: boolean; formatted: string } {
  const trimmed = raw.trim()
  if (!trimmed || (!trimmed.startsWith('{') && !trimmed.startsWith('['))) {
    return { isJSON: false, formatted: raw }
  }
  try {
    return { isJSON: true, formatted: JSON.stringify(JSON.parse(trimmed), null, 2) }
  } catch {
    return { isJSON: false, formatted: raw }
  }
}

function countHits(haystack: string, needle: string): number {
  if (!needle || !haystack) return 0
  const low = haystack.toLowerCase()
  const q = needle.toLowerCase()
  let count = 0
  let pos = 0
  while ((pos = low.indexOf(q, pos)) !== -1) {
    count++
    pos += q.length
    if (count >= 999) break
  }
  return count
}

function WindowedHighlightedPre({
  text,
  query,
  expanded,
  onExpand,
}: {
  text: string
  query: string
  expanded: boolean
  onExpand: () => void
}) {
  const lines = useMemo(() => text.split('\n'), [text])
  const truncatedByWindow = !expanded && lines.length > LINE_WINDOW
  const shownText = useMemo(
    () => (truncatedByWindow ? lines.slice(0, LINE_WINDOW).join('\n') : text),
    [lines, text, truncatedByWindow],
  )
  const q = query.trim()

  const content = useMemo<ReactNode>(() => {
    if (!q) return shownText
    const low = shownText.toLowerCase()
    const needle = q.toLowerCase()
    const parts: ReactNode[] = []
    let cursor = 0
    let idx: number
    let key = 0
    while ((idx = low.indexOf(needle, cursor)) !== -1 && key < 400) {
      if (idx > cursor) parts.push(shownText.slice(cursor, idx))
      parts.push(
        <mark key={key++} className="obs-code-mark">
          {shownText.slice(idx, idx + needle.length)}
        </mark>,
      )
      cursor = idx + needle.length
    }
    if (cursor < shownText.length) parts.push(shownText.slice(cursor))
    return parts
  }, [q, shownText])

  const hiddenHits = useMemo(() => {
    if (!truncatedByWindow || !q) return 0
    return countHits(lines.slice(LINE_WINDOW).join('\n'), q)
  }, [lines, q, truncatedByWindow])

  return (
    <div className="obs-code-wrap">
      <pre className="obs-code-pre">{content}</pre>
      {truncatedByWindow && (
        <div className="obs-code-window-bar">
          <span className="obs-meta-text">
            当前显示前 {LINE_WINDOW} 行（共 {lines.length.toLocaleString('zh-CN')} 行）
            {hiddenHits > 0 ? ` · 折叠区还有 ${hiddenHits} 处搜索命中` : ''}
          </span>
          <Button size="sm" variant="quiet" onClick={onExpand}>
            显示全部 {lines.length.toLocaleString('zh-CN')} 行
          </Button>
        </div>
      )}
    </div>
  )
}

function chainStepTitle(c: UsageTraceChainCall): string {
  if (c.function === 'query_embedding' || c.function === 'embedding') return '检索向量化'
  if (c.stage === 'select_groups') return '筛选记忆分组'
  if (c.stage.startsWith('read_group')) return '深读记忆分组'
  if (c.function === 'specialist' || c.stage.startsWith('specialist:')) {
    const role = c.stage.replace(/^specialist:/, '')
    const name = traceRoleLabel(role)
    return name ? `${name} · 专家研判` : '团队专家会诊'
  }
  if (c.stage === 'selfcheck' || c.function === 'selfcheck') return '明察 · 事实自查'
  if (c.stage === 'revise') return `${functionLabel(c.function)} · 修订草稿`
  if (c.stage === 'answer') return `${functionLabel(c.function)} · 主回答`
  return functionLabel(c.function)
}

function groupToolRounds(traces: ToolTraceItem[]) {
  const map = new Map<number, ToolTraceItem[]>()
  for (const tr of traces) {
    const r = tr.round && tr.round > 0 ? tr.round : 1
    const list = map.get(r)
    if (list) list.push(tr)
    else map.set(r, [tr])
  }
  return Array.from(map.entries())
    .sort((a, b) => a[0] - b[0])
    .map(([round, steps]) => ({
      round,
      steps,
      totalMs: steps.reduce((sum, s) => sum + (s.durationMs ?? 0), 0),
      hitCount: steps.reduce((sum, s) => sum + (s.count ?? 0), 0),
      errorCount: steps.filter((s) => Boolean(s.error)).length,
    }))
}

function refKey(r: UsageCallRef): string {
  return `${r.kind}:${r.id}:${r.version}`
}

interface TreeNode {
  id: string
  kind: 'phase' | 'call'
  title: string
  model?: string
  cost?: number | null
  durMs: number
  outcome?: string
  callId?: string | null
  usageId?: string | null
  isAnswerNode?: boolean
  color: string
}

export interface TraceWorkbenchProps {
  story?: ObserveStoryItem | null
  usageId?: string | null
  callId?: string | null
  standaloneCall?: UsageCall | null
  runCalls?: UsageCall[]
  runId?: string | null
  initialTab?: WorkbenchTab
  siblings?: TraceSiblingRef[]
  siblingIndex?: number
  onStepSibling?: (delta: -1 | 1) => void
  onBack: () => void
  onTraceExec?: (execId: string) => void
}

/** Full-Screen Observation Trace Workbench (P4):
 *  - Left 272px Unified Call Tree = Timing Waterfall (click any hop/specialist/selfcheck to swap Prompt)
 *  - Right wide pane: 组装 (Minimap + 48px Accordion + honest ≈ + Cache Boundary + truncated alert + 200-line windowing)
 *    | 依据 (plain-language memory lead + refs + writeback undo + error guide)
 *    | 输入输出 | 完整 JSON */
export function TraceWorkbench({
  story,
  usageId,
  callId,
  standaloneCall,
  runCalls = [],
  runId,
  initialTab,
  siblings = [],
  siblingIndex = -1,
  onStepSibling,
  onBack,
  onTraceExec,
}: TraceWorkbenchProps) {
  const { state, undo } = useStore()
  const toast = useToast()
  const tz = state.settings.timezone ?? 'UTC'

  const entityKey =
    story?.id ??
    (usageId ? `usage:${usageId}` : callId ? `call:${callId}` : standaloneCall ? `sc:${standaloneCall.id}` : runId ? `run:${runId}` : 'empty')

  const [ui, setUi] = useState<{
    key: string
    tab: WorkbenchTab | null
    mobilePane: MobilePane
    selectedCallId: string | null
    selectedUsageId: string | null
    promptSort: PromptSort
    query: string
    expandedLayers: Record<string, boolean> | null
    expandedFullCode: Record<string, boolean>
    rawPane: RawPane
    prettyJSON: boolean
    refFilter: RefFilter
    showAllActiveRefs: boolean
    showDeletedRefs: boolean
    showAllPlanGroups: boolean
  }>({
    key: entityKey,
    tab: initialTab ?? null,
    mobilePane: 'prompt',
    selectedCallId: null,
    selectedUsageId: null,
    promptSort: 'pos',
    query: '',
    expandedLayers: null,
    expandedFullCode: {},
    rawPane: 'input',
    prettyJSON: true,
    refFilter: 'all',
    showAllActiveRefs: false,
    showDeletedRefs: false,
    showAllPlanGroups: false,
  })

  const active =
    ui.key === entityKey
      ? ui
      : {
          key: entityKey,
          tab: initialTab ?? null,
          mobilePane: 'prompt' as MobilePane,
          selectedCallId: null,
          selectedUsageId: null,
          promptSort: 'pos' as PromptSort,
          query: '',
          expandedLayers: null,
          expandedFullCode: {},
          rawPane: 'input' as RawPane,
          prettyJSON: true,
          refFilter: 'all' as RefFilter,
          showAllActiveRefs: false,
          showDeletedRefs: false,
          showAllPlanGroups: false,
        }

  const patchUI = (patch: Partial<typeof ui>) => {
    setUi((prev) => {
      const base = prev.key === entityKey ? prev : active
      return { ...base, ...patch, key: entityKey }
    })
  }

  const [busyAction, setBusyAction] = useState(false)
  const [copiedKey, setCopiedKey] = useState('')
  const [sourceRef, setSourceRef] = useState<{ id: string; version: number } | null>(null)

  // Keyboard shortcuts: Esc back, J next sibling, K prev sibling.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || e.isComposing) return
      if (document.querySelector('[aria-modal="true"]')) return
      const el = e.target as HTMLElement | null
      const typing = !el || ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName) || el.isContentEditable
      if (e.key === 'Escape' && !typing) {
        e.preventDefault()
        onBack()
        return
      }
      if (typing || !onStepSibling || siblings.length <= 1) return
      if (e.key === 'j' || e.key === 'J') {
        if (siblingIndex >= 0 && siblingIndex < siblings.length - 1) {
          e.preventDefault()
          onStepSibling(1)
        }
      } else if (e.key === 'k' || e.key === 'K') {
        if (siblingIndex > 0) {
          e.preventDefault()
          onStepSibling(-1)
        }
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onBack, onStepSibling, siblingIndex, siblings.length])

  const defaultUsageId = story?.primaryUsageId ?? usageId ?? standaloneCall?.id ?? runCalls[0]?.id ?? null
  const defaultCallId = story?.primaryCallId ?? callId ?? standaloneCall?.callId ?? runCalls[0]?.callId ?? null
  const activeUsageId = active.selectedUsageId ?? defaultUsageId
  const trace = useUsageCallTrace(activeUsageId ?? '', Boolean(activeUsageId))

  const resolvedCallId =
    active.selectedCallId ??
    defaultCallId ??
    trace.data?.invocation?.id ??
    trace.data?.call?.callId ??
    null
  const payload = useModelCallPayload(resolvedCallId)

  const traceCall = trace.data?.call ?? standaloneCall ?? runCalls.find((c) => c.id === activeUsageId) ?? runCalls[0] ?? null
  const inv = trace.data?.invocation ?? null
  const chain = useMemo(() => (Array.isArray(trace.data?.chain) ? trace.data.chain : []), [trace.data])
  const timing = traceCall?.executionTiming

  const toolTraces = useMemo<ToolTraceItem[]>(() => {
    const metaTraces = Array.isArray(payload.data?.requestMeta?.toolTraces)
      ? (payload.data!.requestMeta!.toolTraces as ToolTraceItem[])
      : []
    if (metaTraces.length > 0) return metaTraces
    if (inv?.toolTraces && inv.toolTraces.length > 0) return inv.toolTraces
    const cur = chain.find((c) => c.id === resolvedCallId && c.toolTraces?.length)
    if (cur?.toolTraces) return cur.toolTraces
    const any = chain.find((c) => c.toolTraces && c.toolTraces.length > 0)
    return any?.toolTraces ?? []
  }, [chain, inv, payload.data, resolvedCallId])

  const toolRounds = useMemo(() => groupToolRounds(toolTraces), [toolTraces])

  const cachePrefixBytes =
    typeof payload.data?.requestMeta?.cachePrefixBytes === 'number'
      ? payload.data.requestMeta.cachePrefixBytes
      : 0
  const activeInputTokens =
    payload.data?.inputTokens ??
    traceCall?.inputTokens ??
    story?.order?.receipt.totalInputTokens ??
    null
  const activeCachedTokens =
    payload.data?.cachedInputTokens ??
    traceCall?.cachedInputTokens ??
    story?.order?.receipt.cachedInputTokens ??
    null
  const activeCacheSavings =
    payload.data?.cacheSavings ??
    traceCall?.cacheSavings ??
    story?.cacheSavings ??
    0
  const activeCacheHitPct = useMemo(() => {
    if (activeInputTokens && activeInputTokens > 0 && activeCachedTokens && activeCachedTokens > 0) {
      return Math.min(100, Math.round((activeCachedTokens * 100) / activeInputTokens))
    }
    return story?.cacheHitPct ?? 0
  }, [activeCachedTokens, activeInputTokens, story])

  const promptSections = useMemo<PromptSection[]>(() => {
    if (!payload.data?.hasPayload) return []
    return parsePromptSections({
      instructions: payload.data.instructions ?? '',
      modelInput: payload.data.modelInput ?? '',
      callFunction: payload.data.function,
      promptName: payload.data.promptName,
      cachePrefixBytes,
      inputTokens: activeInputTokens,
      cachedInputTokens: activeCachedTokens,
      toolTraces,
    })
  }, [activeCachedTokens, activeInputTokens, cachePrefixBytes, payload.data, toolTraces])

  const schemaJSONStr = useMemo(() => {
    if (!payload.data || payload.data.schemaJson === undefined || payload.data.schemaJson === null) return ''
    try {
      return JSON.stringify(payload.data.schemaJson, null, 2)
    } catch {
      return ''
    }
  }, [payload.data])

  const displayedSections = useMemo(() => {
    if (active.promptSort === 'cost') {
      return [...promptSections].sort((a, b) => b.estTokens - a.estTokens || b.bytes - a.bytes)
    }
    return promptSections
  }, [active.promptSort, promptSections])

  // Determine the single default auto-expanded layer (warning > search hit > L4c request > first).
  const q = active.query.trim()
  const defaultExpandedId = useMemo<string | null>(() => {
    if (displayedSections.length === 0) return null
    const warnHit = displayedSections.find((s) => Boolean(s.warning))
    if (warnHit) return warnHit.id
    if (q) {
      const searchHit = displayedSections.find((s) => countHits(s.text, q) > 0)
      if (searchHit) return searchHit.id
    }
    const req = displayedSections.find((s) => s.layer === 'request')
    if (req) return req.id
    return displayedSections[0].id
  }, [displayedSections, q])

  const isLayerExpanded = (id: string): boolean => {
    if (active.expandedLayers !== null) return Boolean(active.expandedLayers[id])
    return id === defaultExpandedId
  }

  const toggleLayer = (id: string) => {
    const base: Record<string, boolean> =
      active.expandedLayers !== null
        ? { ...active.expandedLayers }
        : defaultExpandedId
          ? { [defaultExpandedId]: true }
          : {}
    base[id] = !base[id]
    patchUI({ expandedLayers: base })
  }

  const allExpanded = useMemo(() => {
    if (displayedSections.length === 0) return false
    return displayedSections.every((s) =>
      active.expandedLayers !== null ? Boolean(active.expandedLayers[s.id]) : s.id === defaultExpandedId,
    )
  }, [active.expandedLayers, defaultExpandedId, displayedSections])

  const toggleExpandAll = () => {
    if (allExpanded) {
      patchUI({ expandedLayers: {} })
    } else {
      const next: Record<string, boolean> = {}
      for (const s of displayedSections) next[s.id] = true
      if (schemaJSONStr) next.__schema__ = true
      patchUI({ expandedLayers: next })
    }
  }

  const jumpToLayer = (id: string) => {
    const base: Record<string, boolean> =
      active.expandedLayers !== null
        ? { ...active.expandedLayers }
        : defaultExpandedId
          ? { [defaultExpandedId]: true }
          : {}
    base[id] = true
    patchUI({ expandedLayers: base })
    window.requestAnimationFrame(() => {
      document.getElementById(`obs-layer-${id}`)?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
    })
  }

  // Unified Call Tree = Timing Waterfall nodes!
  const treeModel = useMemo<{ nodes: TreeNode[]; maxDur: number; totalDur: number }>(() => {
    const nodes: TreeNode[] = []
    if (timing && timing.prepareMs > 0) {
      nodes.push({
        id: 'phase-prepare',
        kind: 'phase',
        title: '记忆检索与装入',
        durMs: timing.prepareMs,
        color: 'var(--chart-2)',
      })
    }

    if (chain.length > 0) {
      chain.forEach((step, idx) => {
        const isAnswer = step.stage === 'answer' || (idx === chain.length - 1 && step.function === 'secretary' && step.stage !== 'selfcheck')
        nodes.push({
          id: `call-${step.id}`,
          kind: 'call',
          title: `${idx + 1}. ${chainStepTitle(step)}`,
          model: formatProviderModel(step.provider, step.model),
          cost: step.cost,
          durMs: Math.max(step.durationMs ?? 0, 1),
          outcome: step.outcome,
          callId: step.id,
          usageId: step.usageId,
          isAnswerNode: isAnswer,
          color:
            step.outcome === 'failed'
              ? 'var(--red)'
              : step.stage === 'selfcheck'
                ? 'var(--green)'
                : step.function === 'specialist'
                  ? 'var(--chart-6)'
                  : 'var(--blue)',
        })
      })
    } else if (runCalls.length > 0) {
      runCalls.forEach((c, idx) => {
        nodes.push({
          id: `rc-${c.id}`,
          kind: 'call',
          title: `${idx + 1}. ${functionLabel(c.purpose)}`,
          model: c.model,
          cost: c.cost,
          durMs: Math.max(c.durationMs ?? 0, 1),
          outcome: 'returned',
          callId: c.callId ?? null,
          usageId: c.id,
          isAnswerNode: idx === 0,
          color: 'var(--blue)',
        })
      })
    } else if (story?.order && story.order.hops.length > 0) {
      story.order.hops.forEach((hop, idx) => {
        nodes.push({
          id: `hop-${idx}`,
          kind: 'call',
          title: `${idx + 1}. ${hop.label}`,
          model: formatProviderModel(hop.provider, hop.model),
          cost: hop.cost ?? null,
          durMs: Math.max(hop.durationMs ?? 0, 1),
          outcome: hop.outcome,
          callId: hop.callId ?? null,
          usageId: hop.usageId ?? null,
          isAnswerNode: hop.stage === 'answer' || idx === 0,
          color: hop.outcome === 'failed' ? 'var(--red)' : 'var(--blue)',
        })
      })
    } else if (payload.data || traceCall) {
      nodes.push({
        id: `single-${resolvedCallId || activeUsageId || '1'}`,
        kind: 'call',
        title: functionLabel(payload.data?.function || traceCall?.purpose || ''),
        model: formatProviderModel(payload.data?.provider ?? inv?.provider, payload.data?.model ?? traceCall?.model),
        cost: payload.data?.cost ?? traceCall?.cost ?? null,
        durMs: Math.max(payload.data?.durationMs ?? traceCall?.durationMs ?? 0, 1),
        outcome: payload.data?.outcome ?? 'returned',
        callId: resolvedCallId,
        usageId: activeUsageId,
        isAnswerNode: true,
        color: payload.data?.outcome === 'failed' ? 'var(--red)' : 'var(--blue)',
      })
    }

    if (timing && timing.writebackMs > 0) {
      nodes.push({
        id: 'phase-writeback',
        kind: 'phase',
        title: '写入工作区',
        durMs: timing.writebackMs,
        color: 'var(--chart-3)',
      })
    }

    const maxDur = Math.max(...nodes.map((n) => n.durMs), 1)
    const sumDur = nodes.reduce((s, n) => s + n.durMs, 0)
    const totalDur = timing?.totalMs || story?.durationMs || sumDur
    return { nodes, maxDur, totalDur }
  }, [activeUsageId, chain, inv, payload.data, resolvedCallId, runCalls, story, timing, traceCall])

  const selectTreeCall = (nextCallId: string | null, nextUsageId?: string | null) => {
    patchUI({
      selectedCallId: nextCallId,
      selectedUsageId:
        chain.length > 1
          ? active.selectedUsageId
          : nextUsageId !== undefined
            ? nextUsageId
            : active.selectedUsageId,
      expandedLayers: null,
    })
  }

  // Grounded evidence & dependencies.
  const refs = useMemo(() => (Array.isArray(traceCall?.refs) ? traceCall.refs : []), [traceCall])
  const depSet = useMemo(
    () => new Set(Array.isArray(trace.data?.turn?.dependencyKeys) ? trace.data.turn.dependencyKeys : []),
    [trace.data],
  )
  const directRefs = useMemo(() => refs.filter((r) => depSet.has(refKey(r))), [depSet, refs])
  const sourceRefsCount = useMemo(() => refs.filter((r) => r.kind === 'source' || r.kind === 'chunk').length, [refs])
  const filteredRefs = useMemo(() => {
    const base =
      active.refFilter === 'direct'
        ? directRefs
        : active.refFilter === 'claim'
          ? refs.filter((r) => r.kind !== 'source')
          : active.refFilter === 'source'
            ? refs.filter((r) => r.kind === 'source' || r.kind === 'chunk')
            : refs
    if (depSet.size === 0 || active.refFilter === 'direct') return base
    return [...base].sort((a, b) => Number(depSet.has(refKey(b))) - Number(depSet.has(refKey(a))))
  }, [active.refFilter, depSet, directRefs, refs])
  const activeRefs = useMemo(() => filteredRefs.filter((r) => !r.deleted), [filteredRefs])
  const deletedRefs = useMemo(() => filteredRefs.filter((r) => r.deleted), [filteredRefs])

  // Cache boundary index (between last cached prompt section and first non-cached section).
  const cacheBoundaryIndex = useMemo(() => {
    if (active.promptSort !== 'pos') return -1
    let lastCached = -1
    for (let i = 0; i < displayedSections.length; i++) {
      if (displayedSections[i].layer === 'tools') continue
      if (displayedSections[i].cached) lastCached = i
    }
    if (lastCached < 0 || lastCached >= displayedSections.length - 1) return -1
    return lastCached
  }, [active.promptSort, displayedSections])

  const cacheBoundaryEstimated = cachePrefixBytes <= 0

  // Raw fields & full JSON bundle.
  const parsedInput = useMemo(() => tryPrettyJSON(payload.data?.modelInput ?? ''), [payload.data])
  const parsedOutput = useMemo(() => tryPrettyJSON(payload.data?.rawOutput ?? ''), [payload.data])
  const shownInput = active.prettyJSON && parsedInput.isJSON ? parsedInput.formatted : (payload.data?.modelInput ?? '')
  const shownOutput = active.prettyJSON && parsedOutput.isJSON ? parsedOutput.formatted : (payload.data?.rawOutput ?? '')

  const fullDebugJSON = useMemo(() => {
    const bundle = {
      story: story
        ? {
            id: story.id,
            kind: story.kind,
            title: story.title,
            verdict: story.verdictLabel,
            at: story.at,
            cost: story.cost,
            cacheSavings: story.cacheSavings,
            cacheHitPct: story.cacheHitPct,
            durationMs: story.durationMs,
          }
        : undefined,
      call: payload.data
        ? {
            callId: payload.data.callId,
            executionId: payload.data.executionId,
            rootExecutionId: payload.data.rootExecutionId,
            function: payload.data.function,
            stage: payload.data.stage,
            provider: payload.data.provider,
            model: payload.data.model,
            promptName: payload.data.promptName || undefined,
            schemaName: payload.data.schemaName || undefined,
            outcome: payload.data.outcome,
            errorCode: payload.data.errorCode || undefined,
            truncated: payload.data.truncated || undefined,
            durationMs: payload.data.durationMs,
            inputTokens: payload.data.inputTokens,
            cachedInputTokens: payload.data.cachedInputTokens,
            outputTokens: payload.data.outputTokens,
            cost: payload.data.cost,
            cacheSavings: payload.data.cacheSavings,
            requestMeta: payload.data.requestMeta,
          }
        : traceCall ?? undefined,
      promptAssemblyLayers: promptSections.map((s) => ({
        tier: s.tierTag,
        layer: s.layer,
        label: s.label,
        cached: s.cached,
        cacheEstimated: s.cacheEstimated || undefined,
        warning: s.warning || undefined,
        bytes: s.bytes,
        estTokens: s.estTokens,
        pct: s.pct,
        summaryTags: s.summaryTags,
      })),
      toolTraces: toolTraces.length > 0 ? toolTraces : undefined,
      chain: chain.length > 0 ? chain : undefined,
      instructions: payload.data?.instructions || undefined,
      modelInput: payload.data
        ? parsedInput.isJSON
          ? JSON.parse(parsedInput.formatted)
          : payload.data.modelInput
        : undefined,
      schema: payload.data?.schemaJson ?? undefined,
      rawOutput: payload.data
        ? parsedOutput.isJSON
          ? JSON.parse(parsedOutput.formatted)
          : payload.data.rawOutput
        : undefined,
      errorDetail: payload.data?.errorDetail || undefined,
    }
    return JSON.stringify(bundle, null, 2)
  }, [chain, parsedInput, parsedOutput, payload.data, promptSections, story, toolTraces, traceCall])

  const copyText = async (label: string, text: string) => {
    try {
      await navigator.clipboard.writeText(text)
      setCopiedKey(label)
      toast.show(`已复制${label}`)
      window.setTimeout(() => setCopiedKey((cur) => (cur === label ? '' : cur)), 1800)
    } catch {
      toast.show('复制失败，请手动选中复制')
    }
  }

  const downloadJSON = () => {
    const blob = new Blob([fullDebugJSON], { type: 'application/json;charset=utf-8' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `pcas-trace-${(resolvedCallId || story?.id || 'export').slice(0, 12)}.json`
    a.click()
    URL.revokeObjectURL(url)
    toast.show('已导出完整调试 JSON')
  }

  const handleUndo = async (actionId: string) => {
    setBusyAction(true)
    const ok = await undo(actionId)
    setBusyAction(false)
    if (ok) {
      toast.show('已撤销这一步操作')
      trace.reload()
    }
  }

  const primaryEv =
    story?.events.find((e) => e.reason && (e.outcome === 'failed' || e.outcome === 'failure' || e.outcome === 'unknown')) ??
    story?.events.find((e) => Boolean(e.reason)) ??
    story?.events[0]
  const guidance = eventResolutionGuide(
    primaryEv?.reason || inv?.errorCode || payload.data?.errorCode || '',
    primaryEv?.outcome || inv?.outcome || payload.data?.outcome || '',
  )

  const warningSections = useMemo(() => promptSections.filter((s) => Boolean(s.warning)), [promptSections])
  const totalSearchHits = useMemo(() => {
    if (!q) return 0
    return promptSections.reduce((sum, s) => sum + countHits(s.text, q), 0) + (schemaJSONStr ? countHits(schemaJSONStr, q) : 0)
  }, [promptSections, q, schemaJSONStr])

  const totalTokens =
    (activeInputTokens ?? 0) +
    (payload.data?.outputTokens ?? traceCall?.outputTokens ?? story?.order?.receipt.outputTokens ?? 0)
  const totalCost =
    story?.cost ??
    (chain.length > 0
      ? chain.reduce((sum, c) => sum + (c.cost ?? 0), 0)
      : runCalls.length > 0
        ? runCalls.reduce((sum, c) => sum + c.cost, 0)
        : traceCall?.cost ?? payload.data?.cost ?? null)
  const totalDuration =
    timing?.totalMs ?? story?.durationMs ?? payload.data?.durationMs ?? traceCall?.durationMs ?? null

  const headline =
    story?.title ??
    trace.data?.turn?.question ??
    trace.data?.run?.prompt ??
    (payload.data?.function ? functionLabel(payload.data.function) : traceCall ? functionLabel(traceCall.purpose) : '执行解剖')

  const answerText = trace.data?.turn?.answer || trace.data?.run?.outputPreview || story?.order?.summary || ''
  const triggerText = trace.data?.turn?.question || trace.data?.run?.prompt || ''

  // Default to 'prompt' when payload is available; gracefully land on 'evidence' when a historical call has no saved payload.
  const noPromptAvailable =
    (!resolvedCallId && trace.phase !== 'loading') ||
    payload.phase === 'failed' ||
    (payload.phase === 'ready' && !payload.data?.hasPayload)
  const effectiveTab: WorkbenchTab = active.tab ?? (noPromptAvailable ? 'evidence' : 'prompt')
  const effectiveMobilePane: MobilePane =
    active.mobilePane === 'prompt' && noPromptAvailable && active.tab === null
      ? 'evidence'
      : active.mobilePane

  const minimapTotalTok = Math.max(
    displayedSections.reduce((sum, s) => sum + Math.max(s.estTokens, 1), 0),
    1,
  )

  const undoActionId =
    story?.undoActionId ??
    trace.data?.actions?.find((a) => !a.undoneAt && !a.expiredAt)?.id ??
    null

  const telemetryParts: string[] = []
  if (totalDuration && totalDuration > 0) telemetryParts.push(formatDurationMs(totalDuration))
  if (totalTokens > 0) telemetryParts.push(`${formatTokens(totalTokens)} tok`)
  if (totalCost !== null) telemetryParts.push(`实付 ${formatCost(totalCost, story ? story.costKnown : true)}`)
  if (activeCacheHitPct > 0) {
    telemetryParts.push(
      `缓存命中 ${activeCacheHitPct}%${activeCacheSavings > 0.0001 ? `（省 ${formatCost(activeCacheSavings)}）` : ''}`,
    )
  }

  const execIdToTrace =
    story?.executionId ?? inv?.rootExecutionId ?? inv?.executionId ?? payload.data?.rootExecutionId ?? payload.data?.executionId ?? null

  const renderCallTree = () => (
    <aside className="obs-trace-tree" aria-label="调用树与耗时瀑布">
      <div className="obs-trace-tree-head">
        <span>调用链与耗时</span>
        {treeModel.totalDur > 0 && (
          <span className="obs-mono obs-meta-text">{formatDurationMs(treeModel.totalDur)}</span>
        )}
      </div>

      {trace.phase === 'loading' && treeModel.nodes.length === 0 ? (
        <div className="row obs-meta-text" style={{ padding: '12px 4px' }}>
          <Spinner /> 加载调用树…
        </div>
      ) : treeModel.nodes.length === 0 ? (
        <p className="obs-meta-text" style={{ padding: '12px 4px' }}>
          暂无关联模型调用步骤。
        </p>
      ) : (
        <div className="obs-tree-list" role="list">
          {treeModel.nodes.map((node) => {
            const barPct = Math.max(5, Math.min(100, Math.round((node.durMs / treeModel.maxDur) * 100)))
            const isSelected =
              node.kind === 'call' &&
              ((node.callId && node.callId === resolvedCallId) ||
                (!node.callId && node.usageId && node.usageId === activeUsageId))
            const isFailed = node.outcome === 'failed' || node.outcome === 'failure'
            const showToolsUnder = node.isAnswerNode && toolTraces.length > 0

            return (
              <div key={node.id} className="obs-tree-group" role="listitem">
                {node.kind === 'phase' ? (
                  <div className="obs-tree-phase">
                    <div className="obs-tree-row-top">
                      <span className="obs-tree-phase-name">{node.title}</span>
                      <span className="obs-mono obs-tree-ms">{formatDurationMs(node.durMs)}</span>
                    </div>
                    <div className="obs-tree-bar-track" aria-hidden="true">
                      <span className="obs-tree-bar-fill" style={{ width: `${barPct}%`, background: node.color }} />
                    </div>
                  </div>
                ) : (
                  <button
                    type="button"
                    className={`obs-tree-node${isSelected ? ' active' : ''}${isFailed ? ' failed' : ''}`}
                    aria-current={isSelected ? 'step' : undefined}
                    onClick={() => {
                      selectTreeCall(node.callId ?? null, node.usageId ?? null)
                      if (window.matchMedia('(max-width: 900px)').matches) {
                        patchUI({ mobilePane: 'prompt', tab: 'prompt' })
                      }
                    }}
                  >
                    <div className="obs-tree-row-top">
                      <span className="obs-tree-title">
                        {isFailed && <span className="obs-dot danger" aria-hidden="true" />}
                        {node.title}
                      </span>
                      <span className="obs-mono obs-tree-ms">{formatDurationMs(node.durMs)}</span>
                    </div>
                    <div className="obs-tree-bar-track" aria-hidden="true">
                      <span className="obs-tree-bar-fill" style={{ width: `${barPct}%`, background: node.color }} />
                    </div>
                    <div className="obs-tree-sub obs-mono">
                      <span className="obs-tree-model">{node.model || '—'}</span>
                      {node.cost !== null && node.cost !== undefined && node.cost > 0 && (
                        <span>{formatCost(node.cost)}</span>
                      )}
                    </div>
                  </button>
                )}

                {showToolsUnder && (
                  <div className="obs-tree-tools" aria-label="多轮工具调用">
                    {toolTraces.map((tr, idx) => {
                      const kindMeta = toolKindInfo(tr.tool)
                      const reasonText = tr.reason?.trim() || ''
                      const tipParts = [kindMeta.badge]
                      if (reasonText) tipParts.push(`原因：${reasonText}`)
                      tipParts.push(tr.error ? formatToolErrorText(tr) : kindMeta.hint)
                      const tip = tipParts.join(' · ')
                      return (
                        <button
                          key={`${tr.round}-${idx}-${tr.tool}`}
                          type="button"
                          className={`obs-tree-tool${tr.error ? ' error' : ''}`}
                          title={tip}
                          onClick={() => {
                            const switchingCall = Boolean(node.callId && node.callId !== resolvedCallId)
                            patchUI({
                              ...(switchingCall
                                ? {
                                    selectedCallId: node.callId ?? null,
                                    selectedUsageId:
                                      chain.length > 1
                                        ? active.selectedUsageId
                                        : (node.usageId ?? active.selectedUsageId),
                                  }
                                : {}),
                              tab: 'prompt',
                              mobilePane: 'prompt',
                              expandedLayers: {
                                ...(switchingCall ? {} : (active.expandedLayers ?? {})),
                                'tools-runtime': true,
                              },
                            })
                            window.requestAnimationFrame(() => {
                              document
                                .getElementById('obs-layer-tools-runtime')
                                ?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
                            })
                          }}
                        >
                          <span className="obs-tree-tool-main">
                            <span className="obs-tree-tool-arrow" aria-hidden="true">↳</span>
                            <span className={`obs-tool-kind-tag ${kindMeta.kind}`}>{kindMeta.shortBadge}</span>
                            <span className="obs-tree-tool-text">
                              R{tr.round || 1} {traceRoleLabel(tr.role) || '团队'} · {toolActionLabel(tr.tool)}
                              {tr.query ? `「${tr.query}」` : ''}
                            </span>
                            {tr.durationMs ? (
                              <span className="obs-mono obs-tree-ms">{formatDurationMs(tr.durationMs)}</span>
                            ) : null}
                          </span>
                          {reasonText && (
                            <span className="obs-tree-tool-reason">原因：{reasonText}</span>
                          )}
                        </button>
                      )
                    })}
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}
    </aside>
  )

  const renderPromptTab = () => {
    const showMinimap = displayedSections.length > 1
    const multiSection = displayedSections.length + (schemaJSONStr ? 1 : 0) > 1
    return (
    <div className="obs-wb-pane stack">
      {payload.phase === 'loading' && !payload.data ? (
        <div className="row obs-meta-text" style={{ padding: '20px 0' }}>
          <Spinner /> 正在加载 Prompt 各层组装内容…
        </div>
      ) : !resolvedCallId || (payload.data && !payload.data.hasPayload) ? (
        <div className="obs-empty-callout">
          <p className="obs-empty-title">未保存此次调用的完整 Prompt 文本</p>
          <p className="obs-meta-text">
            {resolvedCallId
              ? '该调用可能早于请求体记录开启时间、已超过保留期，或属于无文本请求。'
              : '这条记录不含模型调用，可在「依据」页签查看关联上下文与执行改动。'}
          </p>
          <Button size="sm" variant="quiet" onClick={() => patchUI({ tab: 'evidence', mobilePane: 'evidence' })}>
            查看依据与结果 ›
          </Button>
        </div>
      ) : (
        <>
          {/* Slim Toolbar: Search + Sort (按位置 | 按花费) + Expand/Collapse All */}
          <div className="obs-prompt-toolbar">
            <label className="search grow">
              <Search size={15} />
              <input
                type="search"
                placeholder="在全部 Prompt 分层中搜索关键字（如记忆、项目、规则）…"
                aria-label="在 Prompt 组装层中搜索"
                value={active.query}
                onChange={(e) => patchUI({ query: e.target.value })}
              />
              {q && (
                <>
                  <span className="obs-search-hits obs-mono">
                    {totalSearchHits > 0 ? `${totalSearchHits} 处` : '无命中'}
                  </span>
                  <button
                    type="button"
                    className="obs-clear-btn"
                    aria-label="清空搜索"
                    onClick={() => patchUI({ query: '' })}
                  >
                    <X size={13} />
                  </button>
                </>
              )}
            </label>

            {showMinimap && (
              <div className="obs-sort-toggle" role="group" aria-label="Prompt 分层排序">
                <button
                  type="button"
                  className={`obs-sort-btn${active.promptSort === 'pos' ? ' active' : ''}`}
                  aria-pressed={active.promptSort === 'pos'}
                  onClick={() => patchUI({ promptSort: 'pos' })}
                >
                  按位置
                </button>
                <button
                  type="button"
                  className={`obs-sort-btn${active.promptSort === 'cost' ? ' active' : ''}`}
                  aria-pressed={active.promptSort === 'cost'}
                  onClick={() => patchUI({ promptSort: 'cost' })}
                >
                  按花费
                </button>
              </div>
            )}

            {multiSection && (
              <Button
                size="sm"
                variant="quiet"
                icon={allExpanded ? <ChevronsDownUp size={14} /> : <ChevronsUpDown size={14} />}
                onClick={toggleExpandAll}
              >
                {allExpanded ? '全部收起' : '全部展开'}
              </Button>
            )}
          </div>

          {/* Honest Truncation / Budget Warning Strip (ONLY when real issues exist!) */}
          {(payload.data?.truncated || warningSections.length > 0) && (
            <div className="obs-prompt-warnings" role="status" aria-label="Prompt 截断与裁剪提示">
              {payload.data?.truncated && (
                <div className="obs-warn-line">
                  <AlertTriangle size={15} />
                  <span>
                    原始请求体超出保存上限已被<strong>截断</strong>，以下分层基于已保存部分解析。
                  </span>
                </div>
              )}
              {warningSections.map((sec) => (
                <div key={sec.id} className="obs-warn-line">
                  <AlertTriangle size={15} />
                  <span>
                    <strong>{sec.tierTag} · {sec.shortLabel}</strong>：{sec.warning}
                  </span>
                  <button type="button" className="obs-text-link" onClick={() => jumpToLayer(sec.id)}>
                    定位到该层
                  </button>
                </div>
              ))}
            </div>
          )}

          {/* Mobile Sticky Horizontal Stacked Minimap (hidden when <= 1 layer) */}
          {showMinimap && (
            <div className="obs-minimap-mobile" role="navigation" aria-label="Prompt 分层比例条">
              {displayedSections.map((sec) => {
                const w = Math.max(3, (sec.estTokens / minimapTotalTok) * 100)
                const hasHit = q ? countHits(sec.text, q) > 0 : false
                return (
                  <button
                    key={sec.id}
                    type="button"
                    className={`obs-mm-hseg${sec.cached ? ' cached' : ' dynamic'}${isLayerExpanded(sec.id) ? ' active' : ''}`}
                    style={{ width: `${w}%`, '--layer-color': promptLayerColor(sec.layer) } as React.CSSProperties}
                    title={`${sec.tierTag} ${sec.shortLabel} · ≈${formatTokens(sec.estTokens)} (${sec.pct}%)`}
                    aria-label={`跳到 ${sec.shortLabel}（约 ${formatTokens(sec.estTokens)} tok）`}
                    onClick={() => jumpToLayer(sec.id)}
                  >
                    {hasHit && <span className="obs-mm-tick hit" />}
                    {sec.warning && <span className="obs-mm-tick warn" />}
                  </button>
                )
              })}
            </div>
          )}

          {/* Desktop Left Vertical Minimap (only when >= 2 layers; height bounded to accordion height) + Continuous 48px Accordion Stack */}
          <div className={`obs-prompt-workbench${showMinimap ? '' : ' no-minimap'}`}>
            {showMinimap && (
              <div className="obs-minimap-track">
                <nav className="obs-minimap-rail" aria-label="Prompt 分层比例图">
                  {displayedSections.map((sec) => {
                    const flexGrow = Math.max(sec.estTokens, Math.round(minimapTotalTok * 0.04))
                    const hasHit = q ? countHits(sec.text, q) > 0 : false
                    const open = isLayerExpanded(sec.id)
                    return (
                      <button
                        key={sec.id}
                        type="button"
                        className={`obs-mm-vseg${sec.cached ? ' cached' : ' dynamic'}${open ? ' active' : ''}`}
                        style={{ flexGrow, '--layer-color': promptLayerColor(sec.layer) } as React.CSSProperties}
                        title={`${sec.tierTag} ${sec.shortLabel} · ≈${formatTokens(sec.estTokens)} tok (${sec.pct}%)${sec.cached ? ' · 缓存' : ' · 实时'}`}
                        aria-label={`跳到 ${sec.shortLabel}（约 ${formatTokens(sec.estTokens)} tok）`}
                        onClick={() => jumpToLayer(sec.id)}
                      >
                        {hasHit && <span className="obs-mm-tick hit" />}
                        {sec.warning && <span className="obs-mm-tick warn" />}
                      </button>
                    )
                  })}
                </nav>
              </div>
            )}

            <div className="obs-acc-list" role="list" aria-label="Prompt 组装分层">
              {displayedSections.map((sec, idx) => {
                const open = isLayerExpanded(sec.id)
                const hits = q ? countHits(sec.text, q) : 0
                const lineCount = sec.text.split('\n').length
                const showBoundaryAfter = idx === cacheBoundaryIndex
                return (
                  <div key={sec.id} className="obs-acc-item-wrap" role="listitem">
                    <div
                      id={`obs-layer-${sec.id}`}
                      className={`obs-acc-card${open ? ' open' : ''}${sec.warning ? ' has-warn' : ''}`}
                    >
                      <button
                        type="button"
                        className="obs-acc-head"
                        aria-expanded={open}
                        onClick={() => toggleLayer(sec.id)}
                      >
                        <span className="obs-acc-left">
                          <span
                            className="obs-layer-dot"
                            style={{ background: promptLayerColor(sec.layer) }}
                            aria-hidden="true"
                          />
                          <span className="obs-acc-tier obs-mono">{sec.tierTag}</span>
                          <span className="obs-acc-name">{sec.shortLabel}</span>
                          {sec.summaryTags.length > 0 && (
                            <span className="obs-acc-summary">{sec.summaryTags.slice(0, 2).join(' · ')}</span>
                          )}
                          {sec.warning && <span className="obs-acc-warn-badge">⚠ {sec.warning}</span>}
                          {hits > 0 && <span className="obs-acc-hit-badge">命中 {hits}</span>}
                        </span>

                        <span className="obs-acc-right">
                          <span className="obs-mono obs-acc-tok">
                            ≈{formatTokens(sec.estTokens)} ({sec.pct}%)
                          </span>
                          <span className={`obs-acc-cache${sec.cached ? ' hit' : ''}`}>
                            {sec.cached ? (sec.cacheEstimated ? '缓存(估)' : '缓存') : '实时'}
                          </span>
                          <ChevronDown size={15} className={`obs-chevron${open ? ' open' : ''}`} aria-hidden="true" />
                        </span>
                      </button>

                      {open && (
                        <div className="obs-acc-body">
                          <div className="obs-acc-meta-bar">
                            <span className="obs-meta-text">
                              {sec.note} · {formatBytes(sec.bytes)} · {lineCount.toLocaleString('zh-CN')} 行
                            </span>
                            <Button
                              size="sm"
                              variant="quiet"
                              icon={copiedKey === sec.id ? <Check size={13} /> : <Copy size={13} />}
                              onClick={() => void copyText(sec.id, sec.text)}
                            >
                              复制本层
                            </Button>
                          </div>
                          <WindowedHighlightedPre
                            text={sec.text}
                            query={active.query}
                            expanded={Boolean(active.expandedFullCode[sec.id])}
                            onExpand={() =>
                              patchUI({
                                expandedFullCode: { ...active.expandedFullCode, [sec.id]: true },
                              })
                            }
                          />
                        </div>
                      )}
                    </div>

                    {showBoundaryAfter && (
                      <div
                        className={`obs-cache-boundary${cacheBoundaryEstimated ? ' estimated' : ' exact'}`}
                        role="separator"
                      >
                        <span>
                          {cacheBoundaryEstimated
                            ? `缓存前缀线（按总命中率估算 · 约 ${activeCacheHitPct}% 命中）`
                            : `缓存前缀线 · 之上 ${activeCachedTokens ? formatTokens(activeCachedTokens) : `${activeCacheHitPct}%`} 命中${activeCacheSavings > 0.0001 ? `，省 ${formatCost(activeCacheSavings)}` : ''}`}
                        </span>
                      </div>
                    )}
                  </div>
                )
              })}

              {/* Schema Row inside Accordion */}
              {schemaJSONStr && (
                <div className="obs-acc-item-wrap" role="listitem">
                  <div
                    id="obs-layer-__schema__"
                    className={`obs-acc-card${isLayerExpanded('__schema__') ? ' open' : ''}`}
                  >
                    <button
                      type="button"
                      className="obs-acc-head"
                      aria-expanded={isLayerExpanded('__schema__')}
                      onClick={() => toggleLayer('__schema__')}
                    >
                      <span className="obs-acc-left">
                        <span className="obs-layer-dot" style={{ background: '#64748b' }} aria-hidden="true" />
                        <span className="obs-acc-tier obs-mono">Schema</span>
                        <span className="obs-acc-name">输出格式约束</span>
                        <span className="obs-acc-summary">{payload.data?.schemaName || 'structured'}</span>
                        {q && countHits(schemaJSONStr, q) > 0 && (
                          <span className="obs-acc-hit-badge">命中 {countHits(schemaJSONStr, q)}</span>
                        )}
                      </span>
                      <span className="obs-acc-right">
                        <span className="obs-mono obs-acc-tok">{formatBytes(new Blob([schemaJSONStr]).size)}</span>
                        <ChevronDown
                          size={15}
                          className={`obs-chevron${isLayerExpanded('__schema__') ? ' open' : ''}`}
                          aria-hidden="true"
                        />
                      </span>
                    </button>
                    {isLayerExpanded('__schema__') && (
                      <div className="obs-acc-body">
                        <div className="obs-acc-meta-bar">
                          <span className="obs-meta-text">强制约束模型返回合法的结构化字段</span>
                          <Button
                            size="sm"
                            variant="quiet"
                            icon={copiedKey === 'Schema' ? <Check size={13} /> : <Copy size={13} />}
                            onClick={() => void copyText('Schema', schemaJSONStr)}
                          >
                            复制 Schema
                          </Button>
                        </div>
                        <WindowedHighlightedPre
                          text={schemaJSONStr}
                          query={active.query}
                          expanded={Boolean(active.expandedFullCode.__schema__)}
                          onExpand={() =>
                            patchUI({
                              expandedFullCode: { ...active.expandedFullCode, __schema__: true },
                            })
                          }
                        />
                      </div>
                    )}
                  </div>
                </div>
              )}
            </div>
          </div>
        </>
      )}
    </div>
    )
  }

  const renderEvidenceTab = () => (
    <div className="obs-wb-pane stack">
      {trace.phase === 'loading' && !trace.data && activeUsageId && (
        <div className="row obs-meta-text">
          <Spinner /> 正在加载调用依据与执行结果…
        </div>
      )}

      {/* Error Resolution Guide */}
      {guidance && (
        <div
          className={`obs-guidance-card ${guidance.severity}`}
          role={guidance.severity === 'action' ? 'alert' : 'status'}
          aria-label="原因说明与处理建议"
        >
          <div className="obs-guidance-head">
            {guidance.severity === 'action' ? <AlertTriangle size={16} /> : <CheckCircle2 size={16} />}
            <strong>{guidance.headline}</strong>
          </div>
          <p className="obs-guidance-body">{guidance.whatHappened}</p>
          <p className="obs-guidance-action">
            <strong>建议处理：</strong>
            {guidance.actionText}
          </p>
          {guidance.linkTo && guidance.linkLabel && (
            <div style={{ marginTop: 6 }}>
              <Link className="obs-action-link" to={guidance.linkTo}>
                <span>{guidance.linkLabel}</span>
                <ArrowUpRight size={13} />
              </Link>
            </div>
          )}
        </div>
      )}

      {/* Question & Final Answer */}
      {(triggerText || answerText) && (
        <div className="obs-qa-prose stack">
          {triggerText && (
            <div className="obs-prose-block">
              <div className="obs-prose-label">触发输入</div>
              <p className="obs-prose-text">「{triggerText}」</p>
              {(traceCall?.tier || (trace.data?.planGroups && trace.data.planGroups.length > 0)) && (() => {
                const groups = trace.data?.planGroups ?? []
                const shownGroups = active.showAllPlanGroups ? groups : groups.slice(0, 6)
                const hiddenGroups = groups.length - shownGroups.length
                return (
                  <div className="obs-row-meta" style={{ marginTop: 6 }}>
                    {[
                      traceCall?.tier ? `召回深度 ${recallDepthLabel(traceCall.tier) || traceCall.tier}` : '',
                      ...shownGroups.map((g) => planGroupLabel(g)),
                    ]
                      .filter(Boolean)
                      .join(' · ')}
                    {hiddenGroups > 0 && (
                      <>
                        {' · '}
                        <button
                          type="button"
                          className="obs-text-link"
                          onClick={() => patchUI({ showAllPlanGroups: true })}
                        >
                          另 {hiddenGroups} 个分组
                        </button>
                      </>
                    )}
                    {active.showAllPlanGroups && groups.length > 6 && (
                      <>
                        {' · '}
                        <button
                          type="button"
                          className="obs-text-link"
                          onClick={() => patchUI({ showAllPlanGroups: false })}
                        >
                          收起
                        </button>
                      </>
                    )}
                  </div>
                )
              })()}
            </div>
          )}
          {answerText && (
            <div className="obs-prose-block answer">
              <div className="obs-prose-label">输出答复</div>
              <p className="obs-prose-text">{answerText}</p>
            </div>
          )}
        </div>
      )}

      {/* Plain-language Memory Grounding Section */}
      <section className="obs-evidence-section stack-sm" aria-label="记忆与原文依据">
        {refs.length > 0 ? (
          <>
            <p className="obs-evidence-lead">
              <Database size={16} />
              <span>
                {directRefs.length > 0 ? (
                  <>
                    这次它翻了你 <strong>{refs.length}</strong> 条记忆和资料，真正用来回答的是这{' '}
                    <strong>{directRefs.length}</strong> 条：
                  </>
                ) : (
                  <>
                    这次它向模型带入了 <strong>{refs.length}</strong> 条记忆和资料作为参考：
                  </>
                )}
              </span>
            </p>
            {sourceRefsCount > 0 && (
              <p className="obs-meta-text" style={{ margin: 0 }}>
                其中包含 {sourceRefsCount} 段原始对话/来源切片，点击「看原文」可核对原始记录。
              </p>
            )}

            <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
              <Chip on={active.refFilter === 'all'} onToggle={() => patchUI({ refFilter: 'all' })}>
                全部（{refs.length}）
              </Chip>
              {directRefs.length > 0 && (
                <Chip on={active.refFilter === 'direct'} onToggle={() => patchUI({ refFilter: 'direct' })}>
                  真正用到（{directRefs.length}）
                </Chip>
              )}
              <Chip on={active.refFilter === 'claim'} onToggle={() => patchUI({ refFilter: 'claim' })}>
                记忆
              </Chip>
              <Chip on={active.refFilter === 'source'} onToggle={() => patchUI({ refFilter: 'source' })}>
                原文
              </Chip>
            </div>

            <div className="obs-refs-list">
              {(active.showAllActiveRefs ? activeRefs : activeRefs.slice(0, 10)).map((ref) => {
                const isDirect = depSet.has(refKey(ref))
                const isSource = ref.kind === 'source'
                const isChunk = ref.kind === 'chunk'
                return (
                  <div key={refKey(ref)} className={`obs-ref-row${isDirect ? ' direct' : ''}`}>
                    <div className="grow stack-sm" style={{ gap: 4 }}>
                      <div className="obs-row-meta">
                        {isDirect && <strong className="obs-direct-mark">直接用到 · </strong>}
                        <span>{refKindLabel(ref.kind)}</span>
                        <span>· v{ref.version}</span>
                      </div>
                      <div className="obs-ref-body">{ref.text || '（无预览文本）'}</div>
                    </div>
                    <div className="obs-ref-action">
                      {isSource ? (
                        <button
                          type="button"
                          className="obs-action-link"
                          onClick={() => setSourceRef({ id: ref.id, version: ref.version })}
                        >
                          <FileText size={13} /> <span>看原文</span>
                        </button>
                      ) : isChunk && ref.sourceId ? (
                        <button
                          type="button"
                          className="obs-action-link"
                          onClick={() => setSourceRef({ id: ref.sourceId!, version: ref.sourceVersion ?? 1 })}
                        >
                          <FileText size={13} /> <span>看原文</span>
                        </button>
                      ) : ref.kind === 'claim' ? (
                        <Link className="obs-action-link" to={`/library?m=${encodeURIComponent(ref.id)}`}>
                          <span>看记忆</span> <ArrowUpRight size={13} />
                        </Link>
                      ) : null}
                    </div>
                  </div>
                )
              })}

              {activeRefs.length > 10 && (
                <button
                  type="button"
                  className="obs-text-link"
                  onClick={() => patchUI({ showAllActiveRefs: !active.showAllActiveRefs })}
                >
                  {active.showAllActiveRefs ? '收起部分引用' : `展开其余 ${activeRefs.length - 10} 条引用`}
                </button>
              )}

              {deletedRefs.length > 0 && deletedRefs.length <= 3 &&
                deletedRefs.map((ref) => (
                  <div key={refKey(ref)} className="obs-ref-row deleted">
                    <div className="grow">
                      <span className="obs-meta-text">
                        {refKindLabel(ref.kind)} · v{ref.version} · 已删除（仅保留当时引用编号）
                      </span>
                    </div>
                  </div>
                ))}

              {deletedRefs.length > 3 && (
                <div className="stack-sm">
                  <button
                    type="button"
                    className="obs-text-link"
                    aria-expanded={active.showDeletedRefs}
                    onClick={() => patchUI({ showDeletedRefs: !active.showDeletedRefs })}
                  >
                    {active.showDeletedRefs
                      ? `收起 ${deletedRefs.length} 条已删除引用`
                      : `另有 ${deletedRefs.length} 条已归档/已删除引用，点开查看`}
                  </button>
                  {active.showDeletedRefs && (
                    <div className="obs-refs-list">
                      {deletedRefs.slice(0, 20).map((ref) => (
                        <div key={refKey(ref)} className="obs-ref-row deleted">
                          <span className="obs-meta-text obs-mono">
                            {refKindLabel(ref.kind)} · {ref.id.slice(0, 8)} · v{ref.version} · 已删除
                          </span>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )}
            </div>
          </>
        ) : (
          <p className="obs-meta-text" style={{ margin: 0 }}>
            本次调用未记录单独的记忆引用依据。
          </p>
        )}
      </section>

      {/* Workspace Writeback Actions + Inline Undo */}
      {((Array.isArray(trace.data?.actions) ? trace.data.actions.length : 0) > 0 ||
        (story?.events.some((e) => e.kind === 'action') ?? false)) && (
        <section className="obs-evidence-section stack-sm" aria-label="工作区落地改动">
          <h3 className="obs-sub-heading">工作区落地改动</h3>
          <div className="obs-refs-list">
            {(Array.isArray(trace.data?.actions) ? trace.data.actions : []).map((act) => (
              <div key={act.id} className="obs-ref-row">
                <div className="grow">
                  <div className="obs-ref-body">
                    <Tag tone={act.undoneAt ? 'warning' : 'success'}>{act.undoneAt ? '已撤销' : '已写入'}</Tag>{' '}
                    {act.summary || functionLabel(act.source)}
                  </div>
                  <div className="obs-row-meta">影响 {act.changes} 行</div>
                </div>
                <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                  {act.itemIds.map((id) => {
                    const found = findThing(state, id)
                    return found ? (
                      <Link key={id} className="obs-action-link" to={`/t/${id}`}>
                        <span>{thingTitle(found)}</span>
                        <ArrowUpRight size={13} />
                      </Link>
                    ) : (
                      <span key={id} className="obs-meta-text">
                        原事项已删除（{id.slice(0, 6)}）
                      </span>
                    )
                  })}
                  {!act.undoneAt && !act.expiredAt && (
                    <Button
                      size="sm"
                      variant="quiet"
                      disabled={busyAction}
                      icon={<Undo2 size={13} />}
                      onClick={() => void handleUndo(act.id)}
                    >
                      撤销
                    </Button>
                  )}
                </div>
              </div>
            ))}
            {(!trace.data || !Array.isArray(trace.data.actions) || trace.data.actions.length === 0) &&
              story?.events
                .filter((e): e is ActivityEvent => e.kind === 'action')
                .map((ev) => {
                  const itemIds = [...new Set([...(ev.evidence.items ?? []), ...(ev.evidence.thing ? [ev.evidence.thing] : [])])]
                  return (
                    <div key={ev.eventId} className="obs-ref-row">
                      <div className="grow obs-ref-body">
                        <Tag tone={ev.outcome === 'undone' ? 'warning' : 'success'}>
                          {ev.outcome === 'undone' ? '已撤销' : '已执行'}
                        </Tag>{' '}
                        {ev.summary || functionLabel(ev.function)}
                      </div>
                      <div className="row" style={{ gap: 8 }}>
                        {itemIds.map((id) => {
                          const found = findThing(state, id)
                          return found ? (
                            <Link key={id} className="obs-action-link" to={`/t/${id}`}>
                              <span>{thingTitle(found)}</span>
                              <ArrowUpRight size={13} />
                            </Link>
                          ) : (
                            <span key={id} className="obs-meta-text">
                              原事项已删除（{id.slice(0, 6)}）
                            </span>
                          )
                        })}
                        {canOfferUndo(ev) && (
                          <Button
                            size="sm"
                            variant="quiet"
                            disabled={busyAction}
                            icon={<Undo2 size={13} />}
                            onClick={() => void handleUndo(ev.eventId)}
                          >
                            撤销
                          </Button>
                        )}
                      </div>
                    </div>
                  )
                })}
          </div>
        </section>
      )}

      {/* Multi-turn Tool Investigation Rounds */}
      {toolRounds.length > 0 && (
        <section className="obs-evidence-section stack-sm" aria-label="多轮思考与工具查证">
          <h3 className="obs-sub-heading">
            多轮思考与团队查证（{toolRounds.length} 轮 · {toolTraces.length} 步）
          </h3>
          <div className="obs-refs-list">
            {toolRounds.map((grp) => (
              <div key={grp.round} className="obs-round-block">
                <div className="obs-row-meta" style={{ marginBottom: 6 }}>
                  <strong>第 {grp.round} 轮</strong> · {grp.steps.length} 步
                  {grp.totalMs > 0 ? ` · ${formatDurationMs(grp.totalMs)}` : ''}
                  {grp.errorCount > 0 ? ` · ${grp.errorCount} 步异常` : grp.hitCount > 0 ? ` · 命中 ${grp.hitCount} 条` : ''}
                </div>
                {grp.steps.map((st, idx) => {
                  const kindMeta = toolKindInfo(st.tool)
                  return (
                    <div key={`${grp.round}-${idx}-${st.tool}`} className={`obs-tool-step${st.error ? ' error' : ''}`}>
                      <div className={`obs-tool-line${st.error ? ' error' : ''}`}>
                        <span className={`obs-tool-kind-tag ${kindMeta.kind}`} title={kindMeta.hint}>
                          {kindMeta.badge}
                        </span>
                        <strong>{traceRoleLabel(st.role) || '团队'}</strong>
                        <span>{toolActionLabel(st.tool)}</span>
                        {st.query && <code className="obs-inline-code">{st.query}</code>}
                        <span className="grow obs-meta-text">
                          {st.error
                            ? `${toolErrorLabel(st.error)}（${st.error}）`
                            : st.summary || (st.count ? `返回 ${st.count} 条` : '已完成')}
                        </span>
                        {st.durationMs ? <span className="obs-mono obs-meta-text">{formatDurationMs(st.durationMs)}</span> : null}
                      </div>
                      {st.reason?.trim() ? (
                        <div className="obs-tool-reason">
                          <span className="obs-tool-reason-label">原因备注</span>
                          <span>{st.reason.trim()}</span>
                        </div>
                      ) : st.summary !== '跳过重复查询' ? (
                        <div className="obs-tool-reason missing">
                          <span className="obs-tool-reason-label">原因备注</span>
                          <span>模型未填写原因</span>
                        </div>
                      ) : null}
                      {st.error && st.errorDetail && (
                        <div className="obs-tool-error-detail obs-mono">
                          具体报错：{st.errorDetail}
                        </div>
                      )}
                    </div>
                  )
                })}
              </div>
            ))}
          </div>
        </section>
      )}

      {/* Order Routing & Itemized Cache Cost Receipt */}
      {story?.order && (
        <section className="obs-order-receipt-grid" aria-label="路由经过与费用明细">
          <div className="obs-prose-block">
            <div className="obs-prose-label">路由与团队经过</div>
            <div className="stack-sm" style={{ gap: 8 }}>
              {story.order.hops.map((hop, idx) => (
                <div key={idx} className="stack-sm" style={{ gap: 2 }}>
                  <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                    <RoleBadge role={hop.role} compact />
                    <strong>{hop.label}</strong>
                    {hop.routingTier && (
                      <span className="obs-meta-text">
                        {hop.routingTier}
                        {hop.routingSticky ? ' · 缓存粘性' : ''}
                      </span>
                    )}
                    {hop.toolCalls && hop.toolCalls > 0 ? (
                      <span className="obs-meta-text">
                        多轮 {hop.toolRounds || 1} 轮 · {hop.toolCalls} 步
                      </span>
                    ) : null}
                  </div>
                  {hop.routingReason && <div className="obs-meta-text">路由决策：{hop.routingReason}</div>}
                </div>
              ))}
            </div>
          </div>

          <div className="obs-prose-block" aria-label="费用与缓存明细">
            <div className="obs-prose-label">费用与缓存明细</div>
            <div className="obs-receipt-row">
              <span>调用 / 总输入</span>
              <span className="obs-mono">
                {story.order.receipt.calls} 次 · {formatTokens(story.order.receipt.totalInputTokens)}（缓存{' '}
                {formatHitPct(story.order.receipt.cacheHitRatePct)}）
              </span>
            </div>
            <div className="obs-receipt-row">
              <span>未缓存原价</span>
              <span className="obs-mono">{formatUSD(story.order.receipt.grossCost)}</span>
            </div>
            <div className="obs-receipt-row saved">
              <span>Prompt 缓存减免</span>
              <span className="obs-mono">-{formatUSD(story.order.receipt.cacheSavings)}</span>
            </div>
            <div className="obs-receipt-row total">
              <span>本次实付</span>
              <span className="obs-mono">{formatUSD(story.order.receipt.netCost)}</span>
            </div>
          </div>
        </section>
      )}

      {/* Technical Metadata Footer */}
      {(inv || payload.data || execIdToTrace) && (
        <div className="obs-meta-footer">
          {inv?.promptName || payload.data?.promptName ? (
            <span>模板 <code>{inv?.promptName || payload.data?.promptName}</code></span>
          ) : null}
          {inv?.schemaName || payload.data?.schemaName ? (
            <span>Schema <code>{inv?.schemaName || payload.data?.schemaName}</code></span>
          ) : null}
          {inv?.accountingState || payload.data?.accountingState ? (
            <span>记账 {accountingLabel(inv?.accountingState || payload.data?.accountingState || '')}</span>
          ) : null}
          {cachePrefixBytes > 0 && <span>缓存前缀 {formatBytes(cachePrefixBytes)}</span>}
          {story?.at && <span>{formatTimestamp(story.at, tz)}</span>}
          {inv && Array.isArray(inv.gaps) && inv.gaps.length > 0 && (
            <span className="obs-warn-text">缺口：{inv.gaps.map((g) => gapLabel(g)).join('；')}</span>
          )}
          {execIdToTrace && onTraceExec && (
            <button type="button" className="obs-action-link" onClick={() => onTraceExec(execIdToTrace)}>
              <GitBranch size={13} />
              <span>追踪同次执行</span>
            </button>
          )}
        </div>
      )}
    </div>
  )

  const renderRawTab = () => (
    <div className="obs-wb-pane stack-sm">
      {!payload.data?.hasPayload ? (
        <Empty>该调用未保存原始输入/输出文本。</Empty>
      ) : (
        <>
          <div className="obs-prompt-toolbar">
            <label className="search grow">
              <Search size={15} />
              <input
                type="search"
                placeholder="在原始输入、系统提示词或输出中搜索…"
                aria-label="搜索原始请求体"
                value={active.query}
                onChange={(e) => patchUI({ query: e.target.value })}
              />
            </label>
            <Button
              size="sm"
              variant="quiet"
              icon={<Code2 size={14} />}
              onClick={() => patchUI({ prettyJSON: !active.prettyJSON })}
            >
              {active.prettyJSON ? '原文' : '格式化 JSON'}
            </Button>
          </div>

          <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
            <Chip on={active.rawPane === 'input'} onToggle={() => patchUI({ rawPane: 'input' })}>
              完整输入 modelInput{q ? ` (${countHits(shownInput, q)})` : ''}
            </Chip>
            <Chip on={active.rawPane === 'system'} onToggle={() => patchUI({ rawPane: 'system' })}>
              System Prompt{q ? ` (${countHits(payload.data.instructions, q)})` : ''}
            </Chip>
            <Chip on={active.rawPane === 'output'} onToggle={() => patchUI({ rawPane: 'output' })}>
              模型原始输出{q ? ` (${countHits(shownOutput, q)})` : ''}
            </Chip>
            {schemaJSONStr && (
              <Chip on={active.rawPane === 'schema'} onToggle={() => patchUI({ rawPane: 'schema' })}>
                JSON Schema
              </Chip>
            )}
            <span className="obs-mobile-only">
              <Chip on={false} onToggle={() => patchUI({ tab: 'json' })}>
                完整 JSON
              </Chip>
            </span>
          </div>

          {active.rawPane === 'output' && payload.data.errorDetail && (
            <div className="obs-problem" role="alert">
              <span style={{ overflowWrap: 'anywhere' }}>报错详情：{payload.data.errorDetail}</span>
            </div>
          )}

          {active.rawPane === 'input' && (
            <>
              <div className="spread">
                <span className="obs-meta-text">
                  {formatBytes(new Blob([payload.data.modelInput]).size)} · {payload.data.modelInput.split('\n').length} 行
                </span>
                <Button
                  size="sm"
                  variant="quiet"
                  icon={copiedKey === '完整输入' ? <Check size={13} /> : <Copy size={13} />}
                  onClick={() => void copyText('完整输入', shownInput)}
                >
                  复制输入
                </Button>
              </div>
              <WindowedHighlightedPre
                text={shownInput || '（无文本输入）'}
                query={active.query}
                expanded={Boolean(active.expandedFullCode.rawInput)}
                onExpand={() => patchUI({ expandedFullCode: { ...active.expandedFullCode, rawInput: true } })}
              />
            </>
          )}
          {active.rawPane === 'system' && (
            <>
              <div className="spread">
                <span className="obs-meta-text">
                  模板：{payload.data.promptName || '无'} · {formatBytes(new Blob([payload.data.instructions]).size)}
                </span>
                <Button
                  size="sm"
                  variant="quiet"
                  icon={copiedKey === 'System Prompt' ? <Check size={13} /> : <Copy size={13} />}
                  onClick={() => void copyText('System Prompt', payload.data?.instructions ?? '')}
                >
                  复制 System Prompt
                </Button>
              </div>
              <WindowedHighlightedPre
                text={payload.data.instructions || '（本次调用无 System Prompt）'}
                query={active.query}
                expanded={Boolean(active.expandedFullCode.rawSystem)}
                onExpand={() => patchUI({ expandedFullCode: { ...active.expandedFullCode, rawSystem: true } })}
              />
            </>
          )}
          {active.rawPane === 'output' && (
            <>
              <div className="spread">
                <span className="obs-meta-text">
                  {formatBytes(new Blob([payload.data.rawOutput]).size)} ·{' '}
                  {payload.data.rawOutput ? payload.data.rawOutput.split('\n').length : 0} 行
                </span>
                <Button
                  size="sm"
                  variant="quiet"
                  icon={copiedKey === '模型输出' ? <Check size={13} /> : <Copy size={13} />}
                  onClick={() => void copyText('模型输出', shownOutput)}
                >
                  复制输出
                </Button>
              </div>
              <WindowedHighlightedPre
                text={shownOutput || '（本次调用无文本返回）'}
                query={active.query}
                expanded={Boolean(active.expandedFullCode.rawOutput)}
                onExpand={() => patchUI({ expandedFullCode: { ...active.expandedFullCode, rawOutput: true } })}
              />
            </>
          )}
          {active.rawPane === 'schema' && schemaJSONStr && (
            <WindowedHighlightedPre
              text={schemaJSONStr}
              query={active.query}
              expanded={Boolean(active.expandedFullCode.rawSchema)}
              onExpand={() => patchUI({ expandedFullCode: { ...active.expandedFullCode, rawSchema: true } })}
            />
          )}
        </>
      )}
    </div>
  )

  const renderJsonTab = () => (
    <div className="obs-wb-pane stack-sm">
      <div className="spread" style={{ flexWrap: 'wrap', gap: 8 }}>
        <span className="obs-meta-text">
          包含调用元信息、Prompt 分层摘要、多轮工具轨迹、原始输入、Schema 与输出
        </span>
        <div className="row" style={{ gap: 8 }}>
          <span className="obs-mobile-only">
            <Button size="sm" variant="quiet" onClick={() => patchUI({ tab: 'raw' })}>
              返回原文
            </Button>
          </span>
          <Button
            size="sm"
            variant="quiet"
            icon={copiedKey === '完整 JSON' ? <Check size={13} /> : <Copy size={13} />}
            onClick={() => void copyText('完整 JSON', fullDebugJSON)}
          >
            复制 JSON
          </Button>
          <Button size="sm" variant="primary" icon={<Download size={13} />} onClick={downloadJSON}>
            下载 .json
          </Button>
        </div>
      </div>
      <WindowedHighlightedPre
        text={fullDebugJSON}
        query={active.query}
        expanded={Boolean(active.expandedFullCode.fullJson)}
        onExpand={() => patchUI({ expandedFullCode: { ...active.expandedFullCode, fullJson: true } })}
      />
    </div>
  )

  return (
    <section className="obs-trace-wb" aria-label="全屏执行与 Prompt 组装解剖台">
      {/* Top Sticky Bar */}
      <header className="obs-trace-header">
        <div className="obs-trace-head-left">
          <button type="button" className="obs-back-link" onClick={onBack}>
            <ArrowLeft size={16} />
            <span>返回</span>
          </button>
          <div className="obs-trace-title-block">
            <div className="obs-trace-title-line">
              <h1 className="obs-trace-title">{headline}</h1>
              {story?.order?.orderCode && (
                <span className="obs-inline-code obs-mono">{story.order.orderCode}</span>
              )}
              {story?.hasIssue && <Tag tone="danger">{story.verdictLabel}</Tag>}
            </div>
            {telemetryParts.length > 0 && (
              <div className="obs-trace-telemetry obs-mono">{telemetryParts.join(' · ')}</div>
            )}
          </div>
        </div>

        <div className="obs-trace-head-actions">
          {(story?.order?.shopId || story?.order?.itemIds?.[0]) && (
            <Link className="obs-action-link" to={`/t/${story.order.shopId || story.order.itemIds[0]}`}>
              <span>打开事项</span>
              <ArrowUpRight size={13} />
            </Link>
          )}
          {undoActionId && (
            <Button
              size="sm"
              variant="quiet"
              disabled={busyAction}
              icon={<RotateCcw size={13} />}
              onClick={() => void handleUndo(undoActionId)}
            >
              撤销这一步
            </Button>
          )}
          <Button size="sm" variant="quiet" icon={<Download size={13} />} onClick={downloadJSON}>
            导出 JSON
          </Button>
          {siblings.length > 1 && onStepSibling && siblingIndex >= 0 && (
            <div className="obs-trace-stepper obs-desktop-only" aria-label="上下条切换">
              <span className="obs-mono obs-meta-text">
                {siblingIndex + 1} / {siblings.length}
              </span>
              <Button
                size="sm"
                variant="quiet"
                aria-label="上一条"
                disabled={siblingIndex <= 0}
                icon={<ChevronLeft size={15} />}
                onClick={() => onStepSibling(-1)}
              />
              <Button
                size="sm"
                variant="quiet"
                aria-label="下一条"
                disabled={siblingIndex >= siblings.length - 1}
                icon={<ChevronRight size={15} />}
                onClick={() => onStepSibling(1)}
              />
            </div>
          )}
        </div>
      </header>

      {/* Mobile 4-segment switcher: 经过 · 组装 · 依据 · 原文 */}
      <div className="obs-mobile-wb-tabs" role="tablist" aria-label="解剖视图切换">
        {(
          [
            { key: 'tree', label: '经过' },
            { key: 'prompt', label: `组装${promptSections.length > 0 ? ` (${promptSections.length})` : ''}` },
            { key: 'evidence', label: '依据' },
            { key: 'raw', label: '原文' },
          ] as Array<{ key: MobilePane; label: string }>
        ).map((item) => (
          <button
            key={item.key}
            type="button"
            role="tab"
            aria-selected={effectiveMobilePane === item.key}
            className={`obs-sub-tab${effectiveMobilePane === item.key ? ' active' : ''}`}
            onClick={() => {
              patchUI({
                mobilePane: item.key,
                tab: item.key === 'tree' ? active.tab : item.key,
              })
            }}
          >
            {item.label}
          </button>
        ))}
      </div>

      {/* Main 2-Column Workbench Body */}
      <div className={`obs-wb-grid mobile-pane-${effectiveMobilePane}`}>
        <div className="obs-wb-left">{renderCallTree()}</div>

        <div className="obs-wb-right">
          {/* Desktop 4-Tab Underline Bar */}
          <div className="obs-wb-tabs obs-desktop-only" role="tablist" aria-label="解剖详情页签">
            {(
              [
                { key: 'prompt', label: '组装', count: promptSections.length > 0 ? promptSections.length : undefined },
                { key: 'evidence', label: '依据', count: refs.length > 0 ? refs.length : undefined },
                { key: 'raw', label: '输入输出' },
                { key: 'json', label: '完整 JSON' },
              ] as Array<{ key: WorkbenchTab; label: string; count?: number }>
            ).map((t) => (
              <button
                key={t.key}
                type="button"
                role="tab"
                aria-selected={effectiveTab === t.key}
                className={`obs-sub-tab${effectiveTab === t.key ? ' active' : ''}`}
                onClick={() => patchUI({ tab: t.key, mobilePane: t.key === 'json' ? 'raw' : t.key })}
              >
                {t.key === 'prompt' && <Layers size={14} />}
                <span>{t.label}</span>
                {t.count !== undefined && <span className="obs-sub-count">{t.count}</span>}
              </button>
            ))}
          </div>

          <div className="obs-wb-content">
            {effectiveTab === 'prompt' && renderPromptTab()}
            {effectiveTab === 'evidence' && renderEvidenceTab()}
            {effectiveTab === 'raw' && renderRawTab()}
            {effectiveTab === 'json' && renderJsonTab()}
          </div>
        </div>
      </div>

      {/* Mobile Sticky Prev/Next Footer */}
      {siblings.length > 1 && onStepSibling && siblingIndex >= 0 && (
        <div className="obs-mobile-wb-footer">
          <Button
            size="sm"
            variant="quiet"
            disabled={siblingIndex <= 0}
            icon={<ChevronLeft size={15} />}
            onClick={() => onStepSibling(-1)}
          >
            上一条
          </Button>
          <span className="obs-mono obs-meta-text">
            {siblingIndex + 1} / {siblings.length}
          </span>
          <Button
            size="sm"
            variant="quiet"
            disabled={siblingIndex >= siblings.length - 1}
            onClick={() => onStepSibling(1)}
          >
            下一条 <ChevronRight size={15} />
          </Button>
        </div>
      )}

      {sourceRef && <SourceSheet id={sourceRef.id} version={sourceRef.version} onClose={() => setSourceRef(null)} />}
    </section>
  )
}
