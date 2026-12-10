import { useMemo, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import {
  AlertTriangle,
  ArrowUpRight,
  Check,
  CheckCircle2,
  Clock,
  Code2,
  Copy,
  Cpu,
  Database,
  Download,
  FileText,
  Layers,
  Maximize2,
  Minimize2,
  RotateCcw,
  RotateCw,
  Search,
  ShieldCheck,
  Sparkles,
  Undo2,
  Users,
  X,
} from 'lucide-react'
import { formatHitPct, formatUSD } from '../../domain/team'
import { findThing, thingTitle } from '../../domain/things'
import { clockTime, formatTimestamp } from '../../domain/time'
import {
  accountingLabel,
  canOfferUndo,
  eventResolutionGuide,
  formatBytes,
  formatCost,
  formatDurationMs,
  formatProviderModel,
  formatTokens,
  functionLabel,
  gapLabel,
  outcomeBadge,
  planGroupLabel,
  reasonLabel,
  recallDepthLabel,
  refKindLabel,
  tidyClassLabel,
  toolActionLabel,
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
import { Button, Empty, Seg, Spinner, Tag } from '../ui'

type InspectorTab = 'overview' | 'prompt' | 'raw' | 'json'
type VisualStripMode = 'prompt' | 'waterfall'
type RawPane = 'input' | 'system' | 'output' | 'schema'
type CacheLayerFilter = 'all' | 'cached' | 'dynamic'
type RefFilter = 'all' | 'direct' | 'claim' | 'source'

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

function HighlightedPre({ text, query }: { text: string; query: string }) {
  const q = query.trim()
  if (!q) {
    return <pre className="obs-code-pre">{text}</pre>
  }
  const low = text.toLowerCase()
  const needle = q.toLowerCase()
  const parts: ReactNode[] = []
  let cursor = 0
  let idx: number
  let key = 0
  while ((idx = low.indexOf(needle, cursor)) !== -1 && key < 400) {
    if (idx > cursor) parts.push(text.slice(cursor, idx))
    parts.push(
      <mark key={key++} className="obs-code-mark">
        {text.slice(idx, idx + needle.length)}
      </mark>,
    )
    cursor = idx + needle.length
  }
  if (cursor < text.length) parts.push(text.slice(cursor))
  return <pre className="obs-code-pre">{parts}</pre>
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

export interface ExecutionXRayProps {
  story?: ObserveStoryItem | null
  standaloneCall?: UsageCall | null
  standaloneCallId?: string | null
  standaloneUsageId?: string | null
  initialTab?: InspectorTab
  onReload?: () => void
  onTraceExec?: (execId: string) => void
}

/** Unified Execution & Prompt Assembly X-Ray Inspector:
 *  - Plain-language verdict + multi-model & cache savings badges
 *  - Visual Prompt Assembly & Cache Ruler (System / L1 / L2a / L2b / L2c / L3 / L4a / L4b / L4c)
 *  - Execution Timing Waterfall with multi-turn tool offsets
 *  - Synchronized Left Step Rail + Right 4-tab Inspector (概览与依据 | Prompt 组装 | 原始输入/输出 | 完整 JSON) */
export function ExecutionXRay({
  story,
  standaloneCall,
  standaloneCallId,
  standaloneUsageId,
  initialTab = 'overview',
  onReload,
  onTraceExec,
}: ExecutionXRayProps) {
  const { state, dispatch, undo } = useStore()
  const toast = useToast()
  const tz = state.settings.timezone ?? 'UTC'

  const entityKey =
    story?.id ??
    (standaloneCall ? `call:${standaloneCall.id}` : standaloneCallId ? `rawcall:${standaloneCallId}` : standaloneUsageId ? `usage:${standaloneUsageId}` : 'empty')

  // Scoped interactive state keyed by entityKey so switching stories cleanly resets selections without effect churn.
  const [uiState, setUiState] = useState<{
    key: string
    tab: InspectorTab
    stripMode: VisualStripMode
    selectedCallId: string | null
    selectedUsageId: string | null
    selectedSectionId: string | null
    rawPane: RawPane
    cacheFilter: CacheLayerFilter
    refFilter: RefFilter
    query: string
    prettyJSON: boolean
    showAllActiveRefs: boolean
    showDeletedRefs: boolean
  }>({
    key: entityKey,
    tab: initialTab,
    stripMode: 'prompt',
    selectedCallId: null,
    selectedUsageId: null,
    selectedSectionId: null,
    rawPane: 'input',
    cacheFilter: 'all',
    refFilter: 'all',
    query: '',
    prettyJSON: true,
    showAllActiveRefs: false,
    showDeletedRefs: false,
  })

  const active = uiState.key === entityKey
    ? uiState
    : {
        key: entityKey,
        tab: initialTab,
        stripMode: 'prompt' as VisualStripMode,
        selectedCallId: null,
        selectedUsageId: null,
        selectedSectionId: null,
        rawPane: 'input' as RawPane,
        cacheFilter: 'all' as CacheLayerFilter,
        refFilter: 'all' as RefFilter,
        query: '',
        prettyJSON: true,
        showAllActiveRefs: false,
        showDeletedRefs: false,
      }

  const patchUI = (patch: Partial<typeof uiState>) => {
    setUiState((prev) => {
      const base = prev.key === entityKey ? prev : active
      return { ...base, ...patch, key: entityKey }
    })
  }

  const [fullscreen, setFullscreen] = useState(false)
  const [busyAction, setBusyAction] = useState(false)
  const [copiedKey, setCopiedKey] = useState('')
  const [sourceRef, setSourceRef] = useState<{ id: string; version: number } | null>(null)

  // Determine the active usageId and callId being inspected.
  const defaultUsageId = story?.primaryUsageId ?? standaloneCall?.id ?? standaloneUsageId ?? null
  const defaultCallId = story?.primaryCallId ?? standaloneCall?.callId ?? standaloneCallId ?? null
  const activeUsageId = active.selectedUsageId ?? defaultUsageId
  const trace = useUsageCallTrace(activeUsageId ?? '', Boolean(activeUsageId))

  const resolvedCallId =
    active.selectedCallId ??
    defaultCallId ??
    trace.data?.invocation?.id ??
    trace.data?.call?.callId ??
    null
  const payload = useModelCallPayload(resolvedCallId)

  const traceCall = trace.data?.call ?? standaloneCall ?? null
  const inv = trace.data?.invocation ?? null
  const chain = useMemo(() => (Array.isArray(trace.data?.chain) ? trace.data.chain : []), [trace.data])
  const timing = traceCall?.executionTiming

  // Merge tool traces from invocation, active chain item, or payload requestMeta.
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
  }, [chain, inv?.toolTraces, payload.data, resolvedCallId])

  const toolRounds = useMemo(() => groupToolRounds(toolTraces), [toolTraces])

  // Real prompt cache prefix bytes & cached input token stats.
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
  }, [activeCachedTokens, activeInputTokens, story?.cacheHitPct])

  // Parse real PCAS prompt assembly layers!
  const promptSections = useMemo<PromptSection[]>(() => {
    if (!payload.data?.hasPayload) return []
    return parsePromptSections({
      instructions: payload.data.instructions ?? '',
      modelInput: payload.data.modelInput ?? '',
      promptName: payload.data.promptName,
      cachePrefixBytes,
      inputTokens: activeInputTokens,
      cachedInputTokens: activeCachedTokens,
      toolTraces,
    })
  }, [
    activeCachedTokens,
    activeInputTokens,
    cachePrefixBytes,
    payload.data,
    toolTraces,
  ])

  const schemaJSONStr = useMemo(() => {
    if (!payload.data || payload.data.schemaJson === undefined || payload.data.schemaJson === null) return ''
    try {
      return JSON.stringify(payload.data.schemaJson, null, 2)
    } catch {
      return ''
    }
  }, [payload.data])

  const filteredSections = useMemo(() => {
    return promptSections.filter((s) => {
      if (active.cacheFilter === 'cached') return s.cached
      if (active.cacheFilter === 'dynamic') return !s.cached
      return true
    })
  }, [active.cacheFilter, promptSections])

  const selectedSection = useMemo<PromptSection | null>(() => {
    if (active.selectedSectionId === '__schema__') return null
    const found = filteredSections.find((s) => s.id === active.selectedSectionId)
    return found ?? filteredSections[0] ?? promptSections[0] ?? null
  }, [active.selectedSectionId, filteredSections, promptSections])

  const showingSchemaInPrompt = active.selectedSectionId === '__schema__' && Boolean(schemaJSONStr)

  // Compute cache split for visual ruler.
  const rulerStats = useMemo(() => {
    const promptOnly = promptSections.filter((s) => s.layer !== 'tools')
    const totalBytes = promptOnly.reduce((sum, s) => sum + s.bytes, 0)
    const cachedBytes = promptOnly.filter((s) => s.cached).reduce((sum, s) => sum + s.bytes, 0)
    const cachedBytePct = totalBytes > 0 ? Math.round((cachedBytes * 100) / totalBytes) : activeCacheHitPct
    return {
      sections: promptSections,
      totalBytes,
      cachedBytes,
      cachedPct: activeCacheHitPct > 0 ? activeCacheHitPct : cachedBytePct,
    }
  }, [activeCacheHitPct, promptSections])

  // Grounded evidence & dependencies.
  const refs = useMemo(() => (Array.isArray(traceCall?.refs) ? traceCall.refs : []), [traceCall])
  const depSet = useMemo(
    () => new Set(Array.isArray(trace.data?.turn?.dependencyKeys) ? trace.data.turn.dependencyKeys : []),
    [trace.data],
  )
  const directRefs = useMemo(() => refs.filter((r) => depSet.has(refKey(r))), [depSet, refs])
  const filteredRefs = useMemo(() => {
    const base =
      active.refFilter === 'direct'
        ? directRefs
        : active.refFilter === 'claim'
          ? refs.filter((r) => r.kind !== 'source')
          : active.refFilter === 'source'
            ? refs.filter((r) => r.kind === 'source')
            : refs
    if (depSet.size === 0 || active.refFilter === 'direct') return base
    return [...base].sort((a, b) => Number(depSet.has(refKey(b))) - Number(depSet.has(refKey(a))))
  }, [active.refFilter, depSet, directRefs, refs])
  const activeRefs = useMemo(() => filteredRefs.filter((r) => !r.deleted), [filteredRefs])
  const deletedRefs = useMemo(() => filteredRefs.filter((r) => r.deleted), [filteredRefs])

  // Distinct models across chain / order.
  const distinctModels = useMemo(() => {
    const out: string[] = []
    const seen = new Set<string>()
    for (const c of chain) {
      if (c.function === 'query_embedding' || c.function === 'embedding') continue
      const label = formatProviderModel(c.provider, c.model)
      if (label && !seen.has(label)) {
        seen.add(label)
        out.push(label)
      }
    }
    if (out.length === 0 && story?.order) {
      for (const h of story.order.hops) {
        if (h.stage === 'query_embedding') continue
        const label = formatProviderModel(h.provider, h.model)
        if (label && !seen.has(label)) {
          seen.add(label)
          out.push(label)
        }
      }
    }
    if (out.length === 0 && (payload.data?.model || traceCall?.model)) {
      const label = formatProviderModel(payload.data?.provider ?? inv?.provider, payload.data?.model ?? traceCall?.model)
      if (label) out.push(label)
    }
    return out
  }, [chain, inv?.provider, payload.data?.model, payload.data?.provider, story, traceCall?.model])

  const selfcheckCall = useMemo(
    () => chain.find((c) => c.stage === 'selfcheck' || c.function === 'selfcheck'),
    [chain],
  )
  const specialistCalls = useMemo(
    () => chain.filter((c) => c.function === 'specialist' || c.stage.startsWith('specialist:')),
    [chain],
  )

  // Build waterfall bars from real timing + chain + toolTraces (kept unconditional before early returns).
  const waterfallBars = useMemo(() => {
    const items: Array<{
      id: string
      label: string
      sub: string
      startMs: number
      durMs: number
      color: string
      callId?: string
      usageId?: string | null
    }> = []
    if (timing && timing.totalMs > 0) {
      let cursor = 0
      if (timing.prepareMs > 0) {
        items.push({ id: 'wf-prep', label: '① 记忆检索与装入', sub: '召回/目录准备', startMs: cursor, durMs: timing.prepareMs, color: '#0ea5e9' })
        cursor += timing.prepareMs
      }
      if (timing.answerMs > 0) {
        items.push({
          id: 'wf-ans',
          label: '② 模型主推理',
          sub: traceCall?.model || '',
          startMs: cursor,
          durMs: timing.answerMs,
          color: '#2563eb',
          callId: inv?.id ?? traceCall?.callId ?? undefined,
          usageId: traceCall?.id ?? null,
        })
        for (let i = 0; i < toolTraces.length; i++) {
          const tr = toolTraces[i]
          const offset = tr.startedOffsetMs ?? Math.round((timing.answerMs * i) / Math.max(toolTraces.length, 1))
          items.push({
            id: `wf-tool-${i}`,
            label: `   ↳ R${tr.round || 1} ${toolActionLabel(tr.tool)}`,
            sub: tr.query || tr.summary || '',
            startMs: cursor + Math.min(offset, Math.max(timing.answerMs - 50, 0)),
            durMs: Math.max(tr.durationMs ?? 80, 40),
            color: tr.error ? '#ef4444' : '#8b5cf6',
          })
        }
        cursor += timing.answerMs
      }
      if (timing.selfcheckMs > 0) {
        items.push({
          id: 'wf-check',
          label: '③ 明察 · 事实自查',
          sub: selfcheckCall ? formatProviderModel(selfcheckCall.provider, selfcheckCall.model) : '',
          startMs: cursor,
          durMs: timing.selfcheckMs,
          color: '#10b981',
          callId: selfcheckCall?.id,
          usageId: selfcheckCall?.usageId ?? null,
        })
        cursor += timing.selfcheckMs
      }
      if (timing.writebackMs > 0) {
        items.push({ id: 'wf-wb', label: '④ 写入工作区', sub: '保存事项与回执', startMs: cursor, durMs: timing.writebackMs, color: '#14b8a6' })
      }
      return { totalMs: Math.max(timing.totalMs, cursor, 1), items }
    }
    if (chain.length > 0) {
      const startEpoch = Math.min(...chain.map((c) => Date.parse(c.at) || 0))
      let fallbackCursor = 0
      let maxEnd = 1
      for (const c of chain) {
        const dur = Math.max(c.durationMs ?? 120, 40)
        const offset = startEpoch > 0 && Date.parse(c.at) >= startEpoch ? Date.parse(c.at) - startEpoch : fallbackCursor
        fallbackCursor = offset + dur
        maxEnd = Math.max(maxEnd, offset + dur)
        items.push({
          id: `wf-chain-${c.id}`,
          label: chainStepTitle(c),
          sub: formatProviderModel(c.provider, c.model),
          startMs: offset,
          durMs: dur,
          color: c.outcome === 'failed' ? '#ef4444' : c.stage === 'selfcheck' ? '#10b981' : c.function === 'specialist' ? '#8b5cf6' : '#2563eb',
          callId: c.id,
          usageId: c.usageId,
        })
      }
      return { totalMs: maxEnd, items }
    }
    if (story?.kind === 'background_batch' && story.events.length > 0) {
      const chronological = [...story.events].reverse()
      let cursor = 0
      for (const ev of chronological.slice(0, 14)) {
        const dur = Math.max(ev.evidence.durationMs ?? 150, 50)
        items.push({
          id: `wf-ev-${ev.eventId}`,
          label: functionLabel(ev.function),
          sub: ev.evidence.model || ev.summary || ev.outcome,
          startMs: cursor,
          durMs: dur,
          color: ev.outcome === 'deferred' ? '#f59e0b' : ev.outcome === 'failed' ? '#ef4444' : '#6366f1',
          callId: ev.kind === 'call' ? ev.eventId : undefined,
          usageId: ev.evidence.usageId ?? null,
        })
        cursor += dur
      }
      return { totalMs: Math.max(cursor, 1), items }
    }
    return { totalMs: 1, items: [] }
  }, [chain, inv?.id, selfcheckCall, story, timing, toolTraces, traceCall])

  // Formatted raw fields and full debug JSON bundle.
  const parsedInput = useMemo(() => tryPrettyJSON(payload.data?.modelInput ?? ''), [payload.data?.modelInput])
  const parsedOutput = useMemo(() => tryPrettyJSON(payload.data?.rawOutput ?? ''), [payload.data?.rawOutput])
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
      onReload?.()
      trace.reload()
    }
  }

  const handleRetryJob = async (jobId: string) => {
    setBusyAction(true)
    const ok = await dispatch({ type: 'retryJob', id: jobId })
    setBusyAction(false)
    if (ok) {
      toast.show('已重新排队执行该后台任务')
      onReload?.()
    }
  }

  const handleDismissJob = async (jobId: string) => {
    setBusyAction(true)
    const ok = await dispatch({ type: 'dismissJob', id: jobId })
    setBusyAction(false)
    if (ok) {
      toast.show('已忽略这条失败提示')
      onReload?.()
    }
  }

  // Empty selection placeholder.
  if (!story && !standaloneCall && !standaloneCallId && !standaloneUsageId) {
    return (
      <div className="obs-xray obs-xray-empty">
        <Empty>点击左侧任意一条动态，这里立即展开它的完整来龙去脉、Prompt 组装分层和缓存命中情况。</Empty>
      </div>
    )
  }

  // Dedicated clean view for a Failed Background Job card.
  if (story?.kind === 'failed_job' && story.job) {
    const job = story.job
    return (
      <section className="obs-xray" aria-label="后台失败任务详情">
        <div className="obs-xray-head">
          <div className="grow stack-sm" style={{ gap: 6 }}>
            <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
              <Tag tone="danger">后台任务卡住了</Tag>
              <Tag tone="neutral">{job.trigger === 'event' ? '事件触发' : '定时触发'}</Tag>
              <span className="tiny muted">{formatTimestamp(job.createdAt, tz)}</span>
            </div>
            <h2 className="obs-xray-title">{job.title}</h2>
            {job.detail && <p className="small muted" style={{ margin: 0 }}>{job.detail}</p>}
          </div>
          <div className="row" style={{ gap: 8 }}>
            <Button
              size="sm"
              variant="primary"
              disabled={busyAction}
              icon={<RotateCw size={13} />}
              onClick={() => void handleRetryJob(job.id)}
            >
              重新运行
            </Button>
            <Button
              size="sm"
              variant="quiet"
              disabled={busyAction}
              icon={<X size={13} />}
              onClick={() => void handleDismissJob(job.id)}
            >
              忽略报错
            </Button>
          </div>
        </div>
        <div className="obs-xray-pad stack">
          <div className="obs-flow-warn" role="alert">
            <AlertTriangle size={15} />
            <div>
              <strong>为什么停在这里？</strong>
              <p className="small" style={{ margin: '4px 0 0' }}>
                {job.recovery || '后台执行遇到错误并已停止重试。检查模型或网络配置后，点右上角「重新运行」即可继续。'}
              </p>
            </div>
          </div>
          <div className="row" style={{ gap: 8 }}>
            <Link className="obs-link-pill" to="/observe?tab=background">
              查看全部后台健康与输入覆盖度
              <ArrowUpRight size={12} />
            </Link>
          </div>
        </div>
      </section>
    )
  }

  // Dedicated clean view for a Date Tidy Decision card.
  if (story?.kind === 'tidy_decision') {
    const td = story.tidy
    const ev = story.events[0]
    const claimId = td?.claimId || ev?.evidence.claim
    const itemId = td?.itemId || ev?.evidence.item
    const itemFound = itemId ? findThing(state, itemId) : undefined
    return (
      <section className="obs-xray" aria-label="自动收拾日程详情">
        <div className="obs-xray-head">
          <div className="grow stack-sm" style={{ gap: 6 }}>
            <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
              <Tag tone={story.verdictTone}>{story.verdictLabel}</Tag>
              <Tag tone="info">系统自动收拾</Tag>
              {td?.class && <Tag>{tidyClassLabel[td.class] ?? td.class}</Tag>}
              <span className="tiny muted">{formatTimestamp(story.at, tz)}</span>
            </div>
            <h2 className="obs-xray-title">{td?.entryTitle || story.title}</h2>
          </div>
          {story.undoActionId && (
            <Button
              size="sm"
              variant="primary"
              disabled={busyAction}
              icon={<Undo2 size={13} />}
              onClick={() => void handleUndo(story.undoActionId!)}
            >
              放回去（撤销收拾）
            </Button>
          )}
        </div>
        <div className="obs-xray-pad stack">
          <div className="obs-plain-box">
            <div className="obs-plain-label">系统为什么动了这条日程？</div>
            <p className="obs-plain-text">{td?.reason || ev?.reason || '系统巡检历史日程时判断它已过时或不再需要占着日历。'}</p>
          </div>
          {td?.claimText && (
            <div className="obs-plain-box">
              <div className="obs-plain-label">对应的原始记忆</div>
              <p className="obs-plain-text">{td.claimText}</p>
            </div>
          )}
          <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
            {claimId && (
              <Link className="obs-link-pill" to={`/library?m=${encodeURIComponent(claimId)}`}>
                前往知识库看这条记忆
                <ArrowUpRight size={12} />
              </Link>
            )}
            {itemFound && (
              <Link className="obs-link-pill" to={`/t/${itemFound.id}`}>
                打开对应事项：{thingTitle(itemFound)}
                <ArrowUpRight size={12} />
              </Link>
            )}
            <Link className="obs-link-pill" to="/observe?view=tidy">
              查看跨天全部自动收拾记录
              <ArrowUpRight size={12} />
            </Link>
          </div>
        </div>
      </section>
    )
  }

  // Standard Execution / Background Batch X-Ray.
  const headline =
    story?.title ??
    trace.data?.turn?.question ??
    trace.data?.run?.prompt ??
    (standaloneCall ? functionLabel(standaloneCall.purpose) : '执行解剖')
  const totalCost =
    story?.cost ??
    (chain.length > 0 ? chain.reduce((sum, c) => sum + (c.cost ?? 0), 0) : traceCall?.cost ?? null)
  const totalDuration =
    timing?.totalMs ??
    story?.durationMs ??
    payload.data?.durationMs ??
    traceCall?.durationMs ??
    null
  const totalTokens =
    (activeInputTokens ?? 0) + (payload.data?.outputTokens ?? traceCall?.outputTokens ?? story?.order?.receipt.outputTokens ?? 0)

  const answerText = trace.data?.turn?.answer || trace.data?.run?.outputPreview || story?.order?.summary || ''
  const triggerText = trace.data?.turn?.question || trace.data?.run?.prompt || ''

  const hasLeftRail =
    chain.length > 1 ||
    (story?.kind === 'background_batch' && story.events.length > 0) ||
    (story?.order && story.order.hops.length > 1)

  const selectSubCall = (callId: string | null, usageId?: string | null) => {
    patchUI({
      selectedCallId: callId,
      // Only change the parent trace usageId when there is no existing chain (e.g. background batches).
      selectedUsageId: chain.length > 1 ? active.selectedUsageId : (usageId !== undefined ? usageId : active.selectedUsageId),
      selectedSectionId: null,
    })
  }

  const jumpToPromptLayer = (sectionId: string) => {
    patchUI({
      tab: 'prompt',
      cacheFilter: 'all',
      selectedSectionId: sectionId,
    })
  }

  const primaryEv =
    story?.events.find((e) => e.reason && (e.outcome === 'failed' || e.outcome === 'failure' || e.outcome === 'unknown')) ??
    story?.events.find((e) => Boolean(e.reason)) ??
    story?.events[0]
  const guidance = eventResolutionGuide(
    primaryEv?.reason || inv?.errorCode || payload.data?.errorCode || '',
    primaryEv?.outcome || inv?.outcome || payload.data?.outcome || '',
  )

  const q = active.query.trim()

  return (
    <section
      className={`obs-xray${fullscreen ? ' fullscreen' : ''}`}
      aria-label="执行过程与 Prompt 组装解剖面板"
    >
      {/* 1. Top Verdict & Action Bar */}
      <header className="obs-xray-head">
        <div className="grow stack-sm" style={{ gap: 6, minWidth: 0 }}>
          <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
            {story && <Tag tone={story.verdictTone}>{story.verdictLabel}</Tag>}
            {story?.order?.orderCode && <span className="order-code">{story.order.orderCode}</span>}
            {distinctModels.length > 1 ? (
              <Tag tone="accent">多模型协同：{distinctModels.join(' + ')}</Tag>
            ) : distinctModels.length === 1 ? (
              <Tag tone="info">{distinctModels[0]}</Tag>
            ) : null}
            {selfcheckCall && (
              <Tag tone={selfcheckCall.outcome === 'returned' ? 'success' : 'warning'}>
                明察自查 · {selfcheckCall.model}
              </Tag>
            )}
            {story?.at && <span className="tiny muted">{formatTimestamp(story.at, tz)}</span>}
          </div>

          <h2 className="obs-xray-title">{headline}</h2>

          {/* Instant Telemetry Pills */}
          <div className="obs-xray-kpis">
            {totalTokens > 0 && (
              <span className="obs-kpi-pill">
                <Cpu size={12} />
                {formatTokens(totalTokens)} tok
              </span>
            )}
            {activeCacheHitPct > 0 && (
              <span className="obs-kpi-pill cached">
                <Sparkles size={12} />
                缓存命中 {activeCacheHitPct}%
                {activeCacheSavings > 0.0001 ? ` · 省 ${formatCost(activeCacheSavings)}` : ''}
              </span>
            )}
            {totalCost !== null && (
              <span className="obs-kpi-pill strong">
                实付 {formatCost(totalCost, story ? story.costKnown : true)}
              </span>
            )}
            {totalDuration !== null && totalDuration > 0 && (
              <span className="obs-kpi-pill">
                <Clock size={12} />
                {formatDurationMs(totalDuration)}
              </span>
            )}
            {toolRounds.length > 0 && (
              <span className="obs-kpi-pill accent">
                <Layers size={12} />
                多轮查证 {toolRounds.length} 轮·{toolTraces.length} 步
              </span>
            )}
          </div>
        </div>

        <div className="obs-xray-actions">
          {(story?.order?.shopId || story?.order?.itemIds?.[0]) && (
            <Link
              className="obs-link-pill"
              to={`/t/${story.order.shopId || story.order.itemIds[0]}`}
            >
              打开事项详情
              <ArrowUpRight size={12} />
            </Link>
          )}
          {story?.undoActionId && (
            <Button
              size="sm"
              variant="quiet"
              disabled={busyAction}
              icon={<RotateCcw size={13} />}
              onClick={() => void handleUndo(story.undoActionId!)}
            >
              撤销这一步
            </Button>
          )}
          <Button
            size="sm"
            variant="quiet"
            icon={<Download size={13} />}
            onClick={downloadJSON}
          >
            导出 JSON
          </Button>
          <span className="obs-desktop-only">
            <Button
              size="sm"
              variant="quiet"
              aria-label={fullscreen ? '退出全屏解剖' : '全屏放大解剖'}
              icon={fullscreen ? <Minimize2 size={13} /> : <Maximize2 size={13} />}
              onClick={() => setFullscreen((v) => !v)}
            >
              {fullscreen ? '退出全屏' : '放大'}
            </Button>
          </span>
        </div>
      </header>

      {/* 2. Top Visual Strip: Prompt Assembly & Cache Ruler <-> Execution Timing Waterfall */}
      {(rulerStats.sections.length > 0 || waterfallBars.items.length > 0 || payload.phase === 'loading') && (
        <div className="obs-xray-strip">
          <div className="obs-xray-strip-head">
            <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
              <strong className="small">
                {active.stripMode === 'prompt' ? 'Prompt 组装与缓存标尺' : '执行耗时瀑布图'}
              </strong>
              {active.stripMode === 'prompt' && rulerStats.sections.length > 0 && (
                <span className="tiny muted">
                  共 {rulerStats.sections.length} 层 · {formatBytes(rulerStats.totalBytes)}
                  {rulerStats.cachedPct > 0 ? ` · 绿色缓存命中区 ${rulerStats.cachedPct}%` : ' · 点击任意分层直接查看原文'}
                </span>
              )}
              {active.stripMode === 'waterfall' && waterfallBars.items.length > 0 && (
                <span className="tiny muted">总耗时 {formatDurationMs(waterfallBars.totalMs)} · 点击子步骤可切换查看该步 Prompt</span>
              )}
            </div>
            <div className="obs-strip-toggle" role="group" aria-label="可视化标尺切换">
              <button
                type="button"
                className={`obs-mini-tab${active.stripMode === 'prompt' ? ' active' : ''}`}
                aria-pressed={active.stripMode === 'prompt'}
                onClick={() => patchUI({ stripMode: 'prompt' })}
              >
                Prompt 组装标尺
              </button>
              <button
                type="button"
                className={`obs-mini-tab${active.stripMode === 'waterfall' ? ' active' : ''}`}
                aria-pressed={active.stripMode === 'waterfall'}
                onClick={() => patchUI({ stripMode: 'waterfall' })}
              >
                耗时瀑布图
              </button>
            </div>
          </div>

          {active.stripMode === 'prompt' ? (
            payload.phase === 'loading' && rulerStats.sections.length === 0 ? (
              <div className="row small muted" style={{ padding: '6px 0' }}>
                <Spinner /> 正在拆解本次 Prompt 各层组装结构…
              </div>
            ) : rulerStats.sections.length > 0 ? (
              <div className="obs-ruler-wrap" role="group" aria-label="Prompt 组装分层标尺">
                {/* Cache zone caption bar */}
                {rulerStats.cachedPct > 0 && (
                  <div className="obs-ruler-zones">
                    <span className="obs-zone-cached">
                      缓存命中前缀区 · {rulerStats.cachedPct}% 已就绪
                      {activeCacheSavings > 0.0001 ? `（省 ${formatCost(activeCacheSavings)}）` : ''}
                    </span>
                    <span className="obs-zone-dynamic">
                      动态重算区 · {Math.max(0, 100 - rulerStats.cachedPct)}% 本轮实时装入
                    </span>
                  </div>
                )}

                {/* Proportional segmented ruler */}
                <div className="obs-ruler-bar">
                  {rulerStats.sections.map((sec) => {
                    const isSelected = active.tab === 'prompt' && selectedSection?.id === sec.id
                    return (
                      <button
                        key={sec.id}
                        type="button"
                        className={`obs-ruler-seg${sec.cached ? ' cached' : ' dynamic'}${isSelected ? ' active' : ''}`}
                        style={{
                          flexGrow: Math.max(sec.pct, 4),
                          '--seg-color': promptLayerColor(sec.layer),
                        } as React.CSSProperties}
                        title={`${sec.label} · ${formatBytes(sec.bytes)} (~${formatTokens(sec.estTokens)} tok) · ${sec.cached ? '命中缓存' : '动态装入'} — 点击查看此层内容`}
                        aria-label={`${sec.shortLabel}（约 ${formatTokens(sec.estTokens)} tok，${sec.cached ? '命中缓存' : '动态装入'}）`}
                        onClick={() => jumpToPromptLayer(sec.id)}
                      >
                        {sec.pct >= 10 && <span className="obs-ruler-seg-name">{sec.shortLabel}</span>}
                      </button>
                    )
                  })}
                </div>

                {/* Clickable layer legend chips beneath ruler (hidden inside Prompt tab where the full layer list is already open to avoid duplicate chip clutter) */}
                {active.tab !== 'prompt' && (
                  <div className="obs-ruler-legend">
                    {rulerStats.sections.map((sec) => {
                      const isSelected = selectedSection?.id === sec.id
                      return (
                        <button
                          key={sec.id}
                          type="button"
                          className={`obs-ruler-chip${isSelected ? ' active' : ''}`}
                          onClick={() => jumpToPromptLayer(sec.id)}
                        >
                          <span
                            className="obs-layer-dot"
                            style={{ background: promptLayerColor(sec.layer) }}
                            aria-hidden="true"
                          />
                          <span>{sec.shortLabel}</span>
                          <span className="obs-mono muted">{formatTokens(sec.estTokens)}</span>
                          <span className={`obs-cache-micro${sec.cached ? ' hit' : ''}`}>
                            {sec.cached ? '缓存' : '实时'}
                          </span>
                        </button>
                      )
                    })}
                  </div>
                )}
              </div>
            ) : (
              <div className="small muted" style={{ padding: '4px 0' }}>
                {resolvedCallId
                  ? '该调用未保存原始 Prompt 文本（早于记录上线或非文本调用），可切到「耗时瀑布图」查看各阶段耗时。'
                  : '点击左侧具体某次模型调用，可拆解它的 Prompt 组装分层。'}
              </div>
            )
          ) : waterfallBars.items.length > 0 ? (
            <div className="obs-wf-list" role="list" aria-label="执行阶段耗时瀑布">
              {waterfallBars.items.map((bar) => {
                const leftPct = Math.min(92, (bar.startMs / waterfallBars.totalMs) * 100)
                const widthPct = Math.max(3, Math.min(100 - leftPct, (bar.durMs / waterfallBars.totalMs) * 100))
                const clickable = Boolean(bar.callId)
                const isCurrent = Boolean(bar.callId && bar.callId === resolvedCallId)
                return (
                  <div
                    key={bar.id}
                    role="listitem"
                    className={`obs-wf-row${clickable ? ' clickable' : ''}${isCurrent ? ' active' : ''}`}
                    onClick={clickable ? () => selectSubCall(bar.callId!, bar.usageId) : undefined}
                  >
                    <div className="obs-wf-label" title={`${bar.label} ${bar.sub}`}>
                      <span className="obs-wf-name">{bar.label}</span>
                      {bar.sub && <span className="obs-wf-sub">{bar.sub}</span>}
                    </div>
                    <div className="obs-wf-track">
                      <div
                        className="obs-wf-bar"
                        style={{ left: `${leftPct}%`, width: `${widthPct}%`, background: bar.color }}
                      />
                    </div>
                    <span className="obs-wf-ms obs-mono">{formatDurationMs(bar.durMs)}</span>
                  </div>
                )
              })}
            </div>
          ) : (
            <div className="small muted">暂无分阶段耗时数据。</div>
          )}
        </div>
      )}

      {/* 3. Synchronized Two-Column X-Ray Body */}
      <div className={`obs-xray-body${hasLeftRail ? ' with-rail' : ''}`}>
        {hasLeftRail && (
          <aside className="obs-xray-rail" aria-label="本次执行的子步骤与调用链">
            <div className="obs-rail-head">
              {story?.kind === 'background_batch'
                ? `后台明细（${story.events.length} 步）`
                : `串联调用链（${chain.length || story?.order?.hops.length || 0} 步）`}
            </div>

            <div className="obs-rail-list">
              {story?.kind === 'background_batch'
                ? story.events.map((ev) => {
                    const isSelected = ev.kind === 'call' && ev.eventId === resolvedCallId
                    const b = outcomeBadge(ev.outcome)
                    return (
                      <button
                        key={`${ev.kind}:${ev.eventId}`}
                        type="button"
                        className={`obs-rail-item${isSelected ? ' active' : ''}`}
                        onClick={() => {
                          if (ev.kind === 'call') {
                            selectSubCall(ev.eventId, ev.evidence.usageId ?? null)
                          } else if (ev.evidence.usageId) {
                            selectSubCall(null, ev.evidence.usageId)
                          }
                        }}
                      >
                        <div className="spread" style={{ gap: 4 }}>
                          <span className="obs-rail-title">{functionLabel(ev.function)}</span>
                          <span className="obs-rail-time">{clockTime(ev.at, tz)}</span>
                        </div>
                        <div className="obs-rail-meta">
                          <Tag tone={b.tone}>{b.text}</Tag>
                          {ev.evidence.model && <span className="obs-rail-model">{ev.evidence.model}</span>}
                          {ev.costKnown && ev.cost ? <span className="obs-mono">{formatCost(ev.cost)}</span> : null}
                        </div>
                        {ev.reason && <div className="obs-rail-reason">{reasonLabel(ev.reason)}</div>}
                      </button>
                    )
                  })
                : chain.length > 0
                  ? chain.map((step, idx) => {
                      const isSelected = step.id === resolvedCallId
                      const b = outcomeBadge(step.outcome)
                      return (
                        <button
                          key={step.id}
                          type="button"
                          className={`obs-rail-item${isSelected ? ' active' : ''}`}
                          onClick={() => selectSubCall(step.id, step.usageId)}
                        >
                          <div className="spread" style={{ gap: 4 }}>
                            <span className="obs-rail-title">
                              {idx + 1}. {chainStepTitle(step)}
                            </span>
                            {step.durationMs !== null && (
                              <span className="obs-rail-time obs-mono">{formatDurationMs(step.durationMs)}</span>
                            )}
                          </div>
                          <div className="obs-rail-meta">
                            <Tag tone={b.tone}>{b.text}</Tag>
                            <span className="obs-rail-model">{formatProviderModel(step.provider, step.model)}</span>
                          </div>
                          {(step.inputTokens || step.cost) ? (
                            <div className="obs-rail-sub obs-mono">
                              {step.inputTokens ? `${formatTokens(step.inputTokens)} in` : ''}
                              {step.cachedInputTokens ? ` · 缓存 ${formatTokens(step.cachedInputTokens)}` : ''}
                              {step.cost ? ` · ${formatCost(step.cost)}` : ''}
                            </div>
                          ) : null}
                        </button>
                      )
                    })
                  : story?.order?.hops.map((hop, idx) => {
                      const isSelected = Boolean(hop.callId && hop.callId === resolvedCallId)
                      return (
                        <button
                          key={idx}
                          type="button"
                          className={`obs-rail-item${isSelected ? ' active' : ''}`}
                          onClick={() => selectSubCall(hop.callId ?? null, hop.usageId ?? null)}
                        >
                          <div className="row" style={{ gap: 4 }}>
                            <RoleBadge role={hop.role} compact />
                            <span className="obs-rail-title">{hop.label}</span>
                          </div>
                          <div className="obs-rail-meta">
                            {hop.model && <span className="obs-rail-model">{formatProviderModel(hop.provider, hop.model)}</span>}
                            {hop.durationMs != null && <span className="obs-mono">{formatDurationMs(hop.durationMs)}</span>}
                          </div>
                        </button>
                      )
                    })}
            </div>
          </aside>
        )}

        {/* Right Detail Pane */}
        <div className="obs-xray-detail">
          <div className="obs-xray-tabs-bar">
            <Seg<InspectorTab>
              label="执行详情视图"
              value={active.tab}
              onChange={(next) => patchUI({ tab: next })}
              items={[
                { value: 'overview', label: '概览与依据' },
                {
                  value: 'prompt',
                  label: 'Prompt 组装',
                  count: promptSections.length > 0 ? promptSections.length : undefined,
                },
                { value: 'raw', label: '原始输入/输出' },
                { value: 'json', label: '完整 JSON' },
              ]}
            />
            <div className="row" style={{ gap: 6 }}>
              {story?.executionId && onTraceExec && (
                <button
                  type="button"
                  className="obs-link-pill"
                  onClick={() => onTraceExec(story.executionId!)}
                >
                  追踪同次执行
                </button>
              )}
            </div>
          </div>

          {/* TAB 1: Overview & Grounded Evidence (Plain Language + Quick Tool/Specialist/Action Audit) */}
          {active.tab === 'overview' && (
            <div className="obs-xray-pane stack">
              {trace.phase === 'loading' && !trace.data && activeUsageId && (
                <div className="row small muted">
                  <Spinner /> 正在加载完整调用链路与引用依据…
                </div>
              )}

              {/* Grounding & Plain-language Verdict */}
              <div className={`obs-flow-verdict ${refs.length > 0 ? 'grounded' : story?.hasIssue ? 'ungrounded' : 'system'}`}>
                <div className="obs-flow-verdict-main">
                  {story?.hasIssue ? (
                    <AlertTriangle size={16} />
                  ) : refs.length > 0 ? (
                    <ShieldCheck size={16} />
                  ) : (
                    <Cpu size={16} />
                  )}
                  <span>
                    {story?.hasIssue ? (
                      <>
                        <strong>本次执行出现异常</strong> · {story.subtitle}
                      </>
                    ) : refs.length > 0 ? (
                      <>
                        <strong>有据可查</strong> · 向模型注入了 {refs.length} 条记忆/原文依据
                        {directRefs.length > 0 ? `，回答直接依赖 ${directRefs.length} 条` : ''}
                      </>
                    ) : story?.kind === 'background_batch' ? (
                      <>
                        <strong>后台静默任务批次</strong> · {story.subtitle}
                      </>
                    ) : (
                      <>
                        <strong>执行完成</strong> · {story?.subtitle || functionLabel(traceCall?.purpose || payload.data?.function || '')}
                      </>
                    )}
                  </span>
                </div>
                {promptSections.length > 0 && (
                  <button
                    type="button"
                    className="obs-link-pill obs-payload-pill"
                    onClick={() => patchUI({ tab: 'prompt' })}
                  >
                    <Layers size={12} />
                    拆解 {promptSections.length} 层 Prompt 组装
                  </button>
                )}
              </div>

              {/* Plain-language Diagnosis & Resolution Guide for failures / deferrals */}
              {guidance && (
                <div
                  className={`obs-guidance-card ${guidance.severity}`}
                  role={guidance.severity === 'action' ? 'alert' : 'status'}
                  aria-label="原因说明与处理建议"
                >
                  <div className="obs-guidance-head">
                    {guidance.severity === 'action' ? <AlertTriangle size={15} /> : <CheckCircle2 size={15} />}
                    <strong>{guidance.headline}</strong>
                  </div>
                  <p className="obs-guidance-body">{guidance.whatHappened}</p>
                  <p className="obs-guidance-action">
                    <strong>建议怎么处理：</strong>
                    {guidance.actionText}
                  </p>
                  {guidance.linkTo && guidance.linkLabel && (
                    <div className="row" style={{ gap: 8, marginTop: 4 }}>
                      <Link className="obs-link-pill" to={guidance.linkTo}>
                        {guidance.linkLabel}
                        <ArrowUpRight size={12} />
                      </Link>
                    </div>
                  )}
                </div>
              )}

              {/* Order Routing & Itemized Cache Cost Receipt (unified from legacy Orders view) */}
              {story?.order && (
                <div className="obs-order-summary-grid">
                  <div className="obs-plain-box">
                    <div className="obs-plain-label">路由与团队经过</div>
                    <div className="stack-sm" style={{ gap: 6 }}>
                      {story.order.hops.map((hop, idx) => (
                        <div key={idx} className="obs-hop-compact">
                          <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                            <RoleBadge role={hop.role} compact />
                            <strong className="small">{hop.label}</strong>
                            {hop.routingTier && (
                              <Tag tone={hop.routingSticky ? 'info' : 'neutral'}>
                                {hop.routingTier}
                                {hop.routingSticky ? ' · 缓存粘性' : ''}
                              </Tag>
                            )}
                            {hop.toolCalls && hop.toolCalls > 0 ? (
                              <Tag tone="accent">
                                多轮 {hop.toolRounds || 1} 轮 · {hop.toolCalls} 步
                              </Tag>
                            ) : null}
                          </div>
                          {hop.routingReason && (
                            <div className="tiny muted">路由决策：{hop.routingReason}</div>
                          )}
                        </div>
                      ))}
                    </div>
                  </div>
                  <div className="obs-plain-box obs-receipt-compact" aria-label="费用与缓存明细">
                    <div className="obs-plain-label">费用与缓存明细</div>
                    <div className="obs-receipt-row">
                      <span>调用 / 总输入</span>
                      <span className="obs-mono">
                        {story.order.receipt.calls} 次 · {formatTokens(story.order.receipt.totalInputTokens)}（缓存 {formatHitPct(story.order.receipt.cacheHitRatePct)}）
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
                </div>
              )}

              {/* Trigger Question + Final Answer */}
              {(triggerText || answerText) && (
                <div className="obs-qa-grid">
                  {triggerText && (
                    <div className="obs-plain-box">
                      <div className="obs-plain-label">触发输入</div>
                      <p className="obs-plain-text">「{triggerText}」</p>
                      <div className="row" style={{ gap: 5, marginTop: 6, flexWrap: 'wrap' }}>
                        {traceCall?.tier && <Tag>{recallDepthLabel(traceCall.tier) || traceCall.tier}</Tag>}
                        {trace.data?.planGroups?.map((g) => (
                          <Tag key={g.key} tone={g.kind === 'entity' ? 'info' : 'neutral'}>
                            {planGroupLabel(g)}
                          </Tag>
                        ))}
                      </div>
                    </div>
                  )}
                  {answerText && (
                    <div className="obs-plain-box answer">
                      <div className="obs-plain-label">输出答复</div>
                      <p className="obs-plain-text">{answerText}</p>
                    </div>
                  )}
                </div>
              )}

              {/* Multi-turn Tool Investigation Rounds */}
              {toolRounds.length > 0 && (
                <div className="obs-tool-timeline" aria-label="多轮思考与工具查证">
                  <div className="obs-tool-timeline-head">
                    <span className="row" style={{ gap: 5 }}>
                      <Layers size={13} />
                      <strong>多轮思考与团队查证</strong>
                      <span className="tiny muted">
                        {toolRounds.length} 轮 · {toolTraces.length} 步工具调用
                      </span>
                    </span>
                  </div>
                  <div className="obs-tool-rounds">
                    {toolRounds.map((grp) => (
                      <div key={grp.round} className="obs-tool-round">
                        <div className="obs-tool-round-head">
                          <span className="obs-round-pill">第 {grp.round} 轮</span>
                          <span className="tiny muted">{grp.steps.length} 步</span>
                          {grp.totalMs > 0 && <span className="tiny muted obs-mono">{formatDurationMs(grp.totalMs)}</span>}
                          {grp.errorCount > 0 ? (
                            <Tag tone="warning">{grp.errorCount} 步异常</Tag>
                          ) : grp.hitCount > 0 ? (
                            <Tag tone="success">命中 {grp.hitCount} 条</Tag>
                          ) : (
                            <Tag tone="neutral">未命中</Tag>
                          )}
                        </div>
                        <div className="obs-tool-steps">
                          {grp.steps.map((st, idx) => (
                            <div key={`${grp.round}-${idx}-${st.tool}`} className={`obs-tool-step${st.error ? ' has-error' : ''}`}>
                              <span className="obs-tool-role role-archivist">{traceRoleLabel(st.role) || '团队'}</span>
                              <span className="obs-tool-name">{toolActionLabel(st.tool)}</span>
                              {st.query && <code className="obs-tool-query">{st.query}</code>}
                              <span className="obs-tool-summary">
                                {st.error ? `失败：${st.error}` : st.summary || (st.count ? `返回 ${st.count} 条` : '已完成')}
                              </span>
                              {st.durationMs ? <span className="obs-tool-ms obs-mono">{formatDurationMs(st.durationMs)}</span> : null}
                            </div>
                          ))}
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              )}

              {/* Specialist Sub-models & Self-check clickable hops */}
              {(specialistCalls.length > 0 || selfcheckCall) && (
                <div className="obs-subchain" aria-label="团队专家与自查模型">
                  <span className="tiny muted row" style={{ gap: 4 }}>
                    <Users size={12} /> 协同子模型（点开看它的 Prompt 组装）：
                  </span>
                  {[...specialistCalls, ...(selfcheckCall ? [selfcheckCall] : [])].map((step) => {
                    const st = outcomeBadge(step.outcome)
                    return (
                      <button
                        key={step.id}
                        type="button"
                        className={`obs-subchain-pill obs-subchain-btn${step.id === resolvedCallId ? ' active' : ''}`}
                        onClick={() => {
                          selectSubCall(step.id, step.usageId)
                          patchUI({ tab: 'prompt' })
                        }}
                      >
                        <Code2 size={11} />
                        <strong>{chainStepTitle(step)}</strong>
                        <code className="obs-subchain-model">{formatProviderModel(step.provider, step.model)}</code>
                        <Tag tone={st.tone}>{st.text}</Tag>
                        {step.durationMs !== null && <span className="obs-mono">{formatDurationMs(step.durationMs)}</span>}
                      </button>
                    )
                  })}
                </div>
              )}

              {/* Grounded Memory & Source Refs */}
              {refs.length > 0 && (
                <div className="stack-sm">
                  <div className="spread" style={{ flexWrap: 'wrap', gap: 6 }}>
                    <span className="row small" style={{ gap: 5, fontWeight: 600 }}>
                      <Database size={14} /> 本次引用依据（{refs.length} 条）
                    </span>
                    <div className="row" style={{ gap: 4, flexWrap: 'wrap' }}>
                      <Chip on={active.refFilter === 'all'} onToggle={() => patchUI({ refFilter: 'all' })}>
                        全部（{refs.length}）
                      </Chip>
                      {directRefs.length > 0 && (
                        <Chip on={active.refFilter === 'direct'} onToggle={() => patchUI({ refFilter: 'direct' })}>
                          回答直接依赖（{directRefs.length}）
                        </Chip>
                      )}
                      <Chip on={active.refFilter === 'claim'} onToggle={() => patchUI({ refFilter: 'claim' })}>
                        记忆
                      </Chip>
                      <Chip on={active.refFilter === 'source'} onToggle={() => patchUI({ refFilter: 'source' })}>
                        原文
                      </Chip>
                    </div>
                  </div>
                  <div className="obs-refs">
                    {(active.showAllActiveRefs ? activeRefs : activeRefs.slice(0, 10)).map((ref) => {
                      const isDirect = depSet.has(refKey(ref))
                      const isSource = ref.kind === 'source'
                      const isChunk = ref.kind === 'chunk'
                      return (
                        <div key={refKey(ref)} className={`obs-ref-card${isDirect ? ' direct' : ''}`}>
                          <div className="grow stack-sm" style={{ gap: 2 }}>
                            <div className="row" style={{ gap: 6 }}>
                              {isDirect && <Tag tone="success">直接依赖</Tag>}
                              <Tag tone={isSource || isChunk ? 'info' : 'neutral'}>{refKindLabel(ref.kind)}</Tag>
                              <span className="tiny muted">v{ref.version}</span>
                            </div>
                            <div className="obs-ref-text">{ref.text || '（无预览文本）'}</div>
                          </div>
                          {isSource ? (
                            <button
                              type="button"
                              className="obs-link-pill"
                              onClick={() => setSourceRef({ id: ref.id, version: ref.version })}
                            >
                              <FileText size={12} /> 看原文
                            </button>
                          ) : isChunk && ref.sourceId ? (
                            <button
                              type="button"
                              className="obs-link-pill"
                              onClick={() => setSourceRef({ id: ref.sourceId!, version: ref.sourceVersion ?? 1 })}
                            >
                              <FileText size={12} /> 看所属原文
                            </button>
                          ) : ref.kind === 'claim' ? (
                            <Link className="obs-link-pill" to={`/library?m=${encodeURIComponent(ref.id)}`}>
                              看记忆 <ArrowUpRight size={12} />
                            </Link>
                          ) : null}
                        </div>
                      )
                    })}

                    {activeRefs.length > 10 && (
                      <div className="obs-refs-more">
                        <button
                          type="button"
                          className="obs-refs-toggle"
                          onClick={() => patchUI({ showAllActiveRefs: !active.showAllActiveRefs })}
                        >
                          {active.showAllActiveRefs
                            ? '收起部分引用'
                            : `展开其余 ${activeRefs.length - 10} 条引用`}
                        </button>
                      </div>
                    )}

                    {/* Inline when <= 3 deleted refs; collapsed calmly behind one summary button when > 3 */}
                    {deletedRefs.length > 0 && deletedRefs.length <= 3 &&
                      deletedRefs.map((ref) => (
                        <div key={refKey(ref)} className="obs-ref-card">
                          <div className="grow stack-sm" style={{ gap: 2 }}>
                            <div className="row" style={{ gap: 6 }}>
                              <Tag tone="neutral">{refKindLabel(ref.kind)}</Tag>
                              <span className="tiny muted">v{ref.version}</span>
                              <Tag tone="danger">已删除</Tag>
                            </div>
                            <div className="obs-ref-text">原记录已删除，仅保留当时引用编号。</div>
                          </div>
                        </div>
                      ))}

                    {deletedRefs.length > 3 && (
                      <div className="stack-sm">
                        <button
                          type="button"
                          className="obs-refs-toggle"
                          aria-expanded={active.showDeletedRefs}
                          onClick={() => patchUI({ showDeletedRefs: !active.showDeletedRefs })}
                        >
                          <span>
                            {active.showDeletedRefs
                              ? `收起 ${deletedRefs.length} 条已归档/已删除引用`
                              : `另有 ${deletedRefs.length} 条已归档/已删除引用`}
                          </span>
                          <span className="obs-refs-action">
                            {active.showDeletedRefs ? '收起' : '点开查看'}
                          </span>
                        </button>
                        {active.showDeletedRefs && (
                          <div className="obs-refs">
                            {deletedRefs.slice(0, 20).map((ref) => (
                              <div key={refKey(ref)} className="obs-ref-card">
                                <div className="grow stack-sm" style={{ gap: 2 }}>
                                  <div className="row" style={{ gap: 6 }}>
                                    <Tag tone="neutral">{refKindLabel(ref.kind)}</Tag>
                                    <span className="tiny muted obs-mono">
                                      {ref.id.slice(0, 8)} · v{ref.version}
                                    </span>
                                    <Tag tone="danger">已删除</Tag>
                                  </div>
                                  <div className="obs-ref-text">原记录已删除，仅保留当时引用编号。</div>
                                </div>
                              </div>
                            ))}
                            {deletedRefs.length > 20 && (
                              <span className="tiny muted">
                                仅展示前 20 条已删除引用（共 {deletedRefs.length} 条）。
                              </span>
                            )}
                          </div>
                        )}
                      </div>
                    )}
                  </div>
                </div>
              )}

              {/* Workspace Writeback Actions & Raw Events Summary */}
              {((Array.isArray(trace.data?.actions) ? trace.data.actions.length : 0) > 0 || (story?.events.some((e) => e.kind === 'action') ?? false)) && (
                <div className="stack-sm">
                  <span className="row small" style={{ gap: 5, fontWeight: 600 }}>
                    <CheckCircle2 size={14} /> 工作区落地改动
                  </span>
                  <div className="obs-refs">
                    {(Array.isArray(trace.data?.actions) ? trace.data.actions : []).map((act) => (
                      <div key={act.id} className="obs-ref-card">
                        <div className="grow row" style={{ gap: 6, flexWrap: 'wrap' }}>
                          <Tag tone={act.undoneAt ? 'warning' : 'success'}>
                            {act.undoneAt ? '已撤销' : '已写入'}
                          </Tag>
                          <span className="item-title">{act.summary || functionLabel(act.source)}</span>
                          <span className="tiny muted">影响 {act.changes} 行</span>
                        </div>
                        <div className="row" style={{ gap: 6 }}>
                          {act.itemIds.map((id) => {
                            const found = findThing(state, id)
                            return found ? (
                              <Link key={id} className="obs-link-pill" to={`/t/${id}`}>
                                {thingTitle(found)}
                                <ArrowUpRight size={12} />
                              </Link>
                            ) : (
                              <span key={id} className="obs-dead-ref">
                                原事项已删除（{id.slice(0, 6)}）
                              </span>
                            )
                          })}
                          {!act.undoneAt && !act.expiredAt && (
                            <Button
                              size="sm"
                              variant="quiet"
                              disabled={busyAction}
                              icon={<Undo2 size={12} />}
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
                            <div key={ev.eventId} className="obs-ref-card">
                              <div className="grow row" style={{ gap: 6, flexWrap: 'wrap' }}>
                                <Tag tone={ev.outcome === 'undone' ? 'warning' : 'success'}>
                                  {ev.outcome === 'undone' ? '已撤销' : '已执行'}
                                </Tag>
                                <span className="item-title">{ev.summary || functionLabel(ev.function)}</span>
                              </div>
                              <div className="row" style={{ gap: 6 }}>
                                {itemIds.map((id) => {
                                  const found = findThing(state, id)
                                  return found ? (
                                    <Link key={id} className="obs-link-pill" to={`/t/${id}`}>
                                      事项：{thingTitle(found)}
                                      <ArrowUpRight size={12} />
                                    </Link>
                                  ) : (
                                    <span key={id} className="obs-dead-ref">
                                      原事项已删除（{id.slice(0, 6)}）
                                    </span>
                                  )
                                })}
                                {canOfferUndo(ev) && (
                                  <Button
                                    size="sm"
                                    variant="quiet"
                                    disabled={busyAction}
                                    icon={<Undo2 size={12} />}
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
                </div>
              )}

              {/* Call Metadata & Known Gaps */}
              {(inv || payload.data) && (
                <div className="obs-meta-strip">
                  {inv?.promptName || payload.data?.promptName ? (
                    <span>提示词模板：<code>{inv?.promptName || payload.data?.promptName}</code></span>
                  ) : null}
                  {inv?.schemaName || payload.data?.schemaName ? (
                    <span>输出约束：<code>{inv?.schemaName || payload.data?.schemaName}</code></span>
                  ) : null}
                  {inv?.accountingState || payload.data?.accountingState ? (
                    <span>记账：{accountingLabel(inv?.accountingState || payload.data?.accountingState || '')}</span>
                  ) : null}
                  {cachePrefixBytes > 0 && <span>缓存前缀：{formatBytes(cachePrefixBytes)}</span>}
                  {inv && Array.isArray(inv.gaps) && inv.gaps.length > 0 && (
                    <span className="warn-text">缺口：{inv.gaps.map((g) => gapLabel(g)).join('；')}</span>
                  )}
                </div>
              )}
            </div>
          )}

          {/* TAB 2: Prompt Assembly Debugger (System / L1 / L2a / L2b / L3 / L4a / L4b / L4c / Tools / Schema) */}
          {active.tab === 'prompt' && (
            <div className="obs-xray-pane stack-sm">
              {payload.phase === 'loading' && !payload.data ? (
                <div className="row small muted" style={{ padding: 20 }}>
                  <Spinner /> 正在加载完整 Prompt 组装内容…
                </div>
              ) : !resolvedCallId || (payload.data && !payload.data.hasPayload) ? (
                <div className="callout">
                  <strong>未保存此调用的完整 Prompt 文本</strong>
                  <p className="small muted" style={{ margin: '4px 0 0' }}>
                    {resolvedCallId
                      ? '该调用发生于请求体记录开启前，或已超过保留期（默认 30 天）/ 属于无文本请求。新发起的前后台 AI 调用都会自动保存完整的各层组装 Prompt。'
                      : '此条记录不含模型调用（例如纯工作区动作或后台状态更新），请选择带模型调用的记录查看 Prompt 组装。'}
                  </p>
                </div>
              ) : (
                <>
                  {/* Prompt Assembly Search & Cache Filter Toolbar */}
                  <div className="obs-payload-bar">
                    <label className="search grow">
                      <Search size={14} />
                      <input
                        type="search"
                        placeholder="在所有 Prompt 组装层中搜索关键字（如 记忆、项目名、规则）…"
                        aria-label="在 Prompt 组装层中搜索"
                        value={active.query}
                        onChange={(e) => patchUI({ query: e.target.value })}
                      />
                    </label>
                    <div className="row" style={{ gap: 4 }}>
                      <Chip
                        on={active.cacheFilter === 'all'}
                        onToggle={() => patchUI({ cacheFilter: 'all' })}
                      >
                        全部 {promptSections.length} 层
                      </Chip>
                      <Chip
                        on={active.cacheFilter === 'cached'}
                        onToggle={() => patchUI({ cacheFilter: 'cached' })}
                      >
                        缓存区
                      </Chip>
                      <Chip
                        on={active.cacheFilter === 'dynamic'}
                        onToggle={() => patchUI({ cacheFilter: 'dynamic' })}
                      >
                        动态区
                      </Chip>
                    </div>
                  </div>

                  {/* Two-Column Prompt Assembly Split: Left Layer Stack + Right Exact Layer Content */}
                  <div className="obs-prompt-split">
                    <div className="obs-layer-stack" role="listbox" aria-label="Prompt 组装分层列表">
                      {filteredSections.map((sec) => {
                        const isSelected = !showingSchemaInPrompt && selectedSection?.id === sec.id
                        const hits = q ? countHits(sec.text, q) : 0
                        return (
                          <button
                            key={sec.id}
                            type="button"
                            role="option"
                            aria-selected={isSelected}
                            className={`obs-layer-card${isSelected ? ' active' : ''}`}
                            onClick={() => patchUI({ selectedSectionId: sec.id })}
                          >
                            <div className="obs-layer-card-top">
                              <span
                                className="obs-layer-dot"
                                style={{ background: promptLayerColor(sec.layer) }}
                                aria-hidden="true"
                              />
                              <span className="obs-layer-name">{sec.shortLabel}</span>
                              <span className={`obs-cache-micro${sec.cached ? ' hit' : ''}`}>
                                {sec.cached ? '缓存' : '实时'}
                              </span>
                            </div>
                            <div className="obs-layer-card-sub">
                              <span>
                                <strong className="obs-layer-tier-inline">{sec.tierTag}</strong> · {formatTokens(sec.estTokens)} tok · {sec.pct}%
                              </span>
                              {hits > 0 && <Tag tone="accent">命中 {hits}</Tag>}
                            </div>
                          </button>
                        )
                      })}

                      {schemaJSONStr && (
                        <button
                          type="button"
                          role="option"
                          aria-selected={showingSchemaInPrompt}
                          className={`obs-layer-card${showingSchemaInPrompt ? ' active' : ''}`}
                          onClick={() => patchUI({ selectedSectionId: '__schema__' })}
                        >
                          <div className="obs-layer-card-top">
                            <span className="obs-layer-dot" style={{ background: '#64748b' }} aria-hidden="true" />
                            <span className="obs-layer-tier">Schema</span>
                            <span className="obs-layer-name">输出格式约束</span>
                            <span className="obs-cache-micro">结构校验</span>
                          </div>
                          <div className="obs-layer-card-sub">
                            <span>
                              {payload.data?.schemaName || 'structured'} · {formatBytes(new Blob([schemaJSONStr]).size)}
                            </span>
                            {q && countHits(schemaJSONStr, q) > 0 && (
                              <Tag tone="accent">命中 {countHits(schemaJSONStr, q)}</Tag>
                            )}
                          </div>
                        </button>
                      )}
                    </div>

                    {/* Right: Exact Assembled Text of Selected Layer */}
                    <div className="obs-layer-preview">
                      {showingSchemaInPrompt ? (
                        <>
                          <div className="obs-layer-preview-head">
                            <div>
                              <strong>输出 JSON Schema（{payload.data?.schemaName || 'structured'}）</strong>
                              <p className="tiny muted" style={{ margin: '2px 0 0' }}>
                                强制约束模型返回合法的结构化字段，避免解析失败。
                              </p>
                            </div>
                            <Button
                              size="sm"
                              variant="quiet"
                              icon={copiedKey === 'Schema' ? <Check size={12} /> : <Copy size={12} />}
                              onClick={() => void copyText('Schema', schemaJSONStr)}
                            >
                              复制 Schema
                            </Button>
                          </div>
                          <HighlightedPre text={schemaJSONStr} query={active.query} />
                        </>
                      ) : selectedSection ? (
                        <>
                          <div className="obs-layer-preview-head">
                            <div style={{ minWidth: 0 }}>
                              <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                                <span
                                  className="obs-layer-dot"
                                  style={{ background: promptLayerColor(selectedSection.layer) }}
                                  aria-hidden="true"
                                />
                                <strong>{selectedSection.label}</strong>
                                <Tag tone={selectedSection.cached ? 'success' : 'warning'}>
                                  {selectedSection.cached ? '位于缓存前缀区' : '本轮动态装入'}
                                </Tag>
                              </div>
                              <p className="obs-layer-preview-note">
                                {selectedSection.note}
                              </p>
                              <div className="obs-layer-tags" style={{ marginTop: 6 }}>
                                <span className="obs-layer-tag">{formatBytes(selectedSection.bytes)}</span>
                                <span className="obs-layer-tag">{selectedSection.text.split('\n').length} 行</span>
                                <span className="obs-layer-tag">约 {formatTokens(selectedSection.estTokens)} tok（{selectedSection.pct}%）</span>
                                {selectedSection.summaryTags.map((t, i) => (
                                  <span key={i} className="obs-layer-tag">{t}</span>
                                ))}
                              </div>
                            </div>
                            <Button
                              size="sm"
                              variant="quiet"
                              icon={copiedKey === selectedSection.shortLabel ? <Check size={12} /> : <Copy size={12} />}
                              onClick={() => void copyText(selectedSection.shortLabel, selectedSection.text)}
                            >
                              复制本层
                            </Button>
                          </div>
                          <HighlightedPre text={selectedSection.text} query={active.query} />
                        </>
                      ) : (
                        <Empty>当前筛选条件下没有匹配的 Prompt 分层。</Empty>
                      )}
                    </div>
                  </div>
                </>
              )}
            </div>
          )}

          {/* TAB 3: Raw Input / System / Output */}
          {active.tab === 'raw' && (
            <div className="obs-xray-pane stack-sm">
              {!payload.data?.hasPayload ? (
                <Empty>该调用未保存原始输入/输出文本。</Empty>
              ) : (
                <>
                  <div className="obs-payload-bar">
                    <label className="search grow">
                      <Search size={14} />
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
                      icon={<Code2 size={13} />}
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
                  </div>

                  {active.rawPane === 'output' && payload.data.errorDetail && (
                    <div className="obs-flow-warn" role="alert">
                      <AlertTriangle size={14} />
                      <span style={{ overflowWrap: 'anywhere' }}>报错详情：{payload.data.errorDetail}</span>
                    </div>
                  )}

                  {active.rawPane === 'input' && (
                    <>
                      <div className="spread">
                        <span className="tiny muted">
                          {formatBytes(new Blob([payload.data.modelInput]).size)} · {payload.data.modelInput.split('\n').length} 行
                        </span>
                        <Button
                          size="sm"
                          variant="quiet"
                          icon={copiedKey === '完整输入' ? <Check size={12} /> : <Copy size={12} />}
                          onClick={() => void copyText('完整输入', shownInput)}
                        >
                          复制输入
                        </Button>
                      </div>
                      <HighlightedPre text={shownInput || '（无文本输入）'} query={active.query} />
                    </>
                  )}
                  {active.rawPane === 'system' && (
                    <>
                      <div className="spread">
                        <span className="tiny muted">
                          模板：{payload.data.promptName || '无'} · {formatBytes(new Blob([payload.data.instructions]).size)}
                        </span>
                        <Button
                          size="sm"
                          variant="quiet"
                          icon={copiedKey === 'System Prompt' ? <Check size={12} /> : <Copy size={12} />}
                          onClick={() => void copyText('System Prompt', payload.data?.instructions ?? '')}
                        >
                          复制 System Prompt
                        </Button>
                      </div>
                      <HighlightedPre text={payload.data.instructions || '（本次调用无 System Prompt）'} query={active.query} />
                    </>
                  )}
                  {active.rawPane === 'output' && (
                    <>
                      <div className="spread">
                        <span className="tiny muted">
                          {formatBytes(new Blob([payload.data.rawOutput]).size)} · {payload.data.rawOutput ? payload.data.rawOutput.split('\n').length : 0} 行
                        </span>
                        <Button
                          size="sm"
                          variant="quiet"
                          icon={copiedKey === '模型输出' ? <Check size={12} /> : <Copy size={12} />}
                          onClick={() => void copyText('模型输出', shownOutput)}
                        >
                          复制输出
                        </Button>
                      </div>
                      <HighlightedPre text={shownOutput || '（本次调用无文本返回）'} query={active.query} />
                    </>
                  )}
                  {active.rawPane === 'schema' && schemaJSONStr && (
                    <HighlightedPre text={schemaJSONStr} query={active.query} />
                  )}
                </>
              )}
            </div>
          )}

          {/* TAB 4: Complete Debug JSON */}
          {active.tab === 'json' && (
            <div className="obs-xray-pane stack-sm">
              <div className="spread" style={{ flexWrap: 'wrap', gap: 8 }}>
                <span className="tiny muted">
                  含调用元信息、Prompt 分层摘要、多轮工具轨迹、原始输入、Schema 与返回结果
                </span>
                <div className="row" style={{ gap: 6 }}>
                  <Button
                    size="sm"
                    variant="quiet"
                    icon={copiedKey === '完整 JSON' ? <Check size={12} /> : <Copy size={12} />}
                    onClick={() => void copyText('完整 JSON', fullDebugJSON)}
                  >
                    复制 JSON
                  </Button>
                  <Button size="sm" variant="primary" icon={<Download size={12} />} onClick={downloadJSON}>
                    下载 .json
                  </Button>
                </div>
              </div>
              <HighlightedPre text={fullDebugJSON} query={active.query} />
            </div>
          )}
        </div>
      </div>

      {sourceRef && <SourceSheet id={sourceRef.id} version={sourceRef.version} onClose={() => setSourceRef(null)} />}
    </section>
  )
}
