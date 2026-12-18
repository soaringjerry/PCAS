import { useEffect, useMemo, useState } from 'react'
import {
  eventResolutionGuide,
  eventDiagnostic,
  failedCall,
  isEventProblem,
  formatCallDiagnostic,
  type CallDiagnostic,
  formatCost,
  formatDurationMs,
  formatTokens,
  functionLabel,
  type ToolTraceItem,
  type UsageCall,
} from '../../domain/observe'
import { parsePromptSections, type ObserveStoryItem, type PromptSection } from '../../domain/observeStory'
import { useStore } from '../../store/context'
import { useModelCallPayload, useUsageCallTrace } from '../../store/observe'
import { useToast } from '../../store/toast'
import type { TraceSiblingRef } from './ObserveTodayView'
import { tryPrettyJSON, groupToolRounds } from './traceWorkbenchHelpers'

export type WorkbenchTab = 'prompt' | 'evidence' | 'raw' | 'json' | 'replay' | 'cache'
export type MobilePane = 'tree' | 'prompt' | 'evidence' | 'raw' | 'replay' | 'cache'
type PromptSort = 'pos' | 'cost'
type RawPane = 'input' | 'system' | 'output' | 'schema'
type RefFilter = 'all' | 'direct' | 'claim' | 'source'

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

export function useTraceWorkbench({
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

  // Observe v4 tabs opened by link also light up their mobile segment.
  const initialMobilePane: MobilePane = initialTab === 'replay' || initialTab === 'cache' ? initialTab : 'prompt'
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
    mobilePane: initialMobilePane,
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
          mobilePane: initialMobilePane,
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

  const refs = useMemo(() => (Array.isArray(traceCall?.refs) ? traceCall.refs : []), [traceCall])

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

  // Bind details to the selected invocation. A sibling's payload can have
  // a different provider, recovery state, and failure.
  type DiagnosticStep = CallDiagnostic & { callId?: string | null; hasPayload?: boolean }
  const primaryEv = story?.events.find(isEventProblem) ?? story?.events.find((e) => e.reason) ?? story?.events[0]
  const steps: DiagnosticStep[] = [
    ...chain.map((step) => ({ ...step, callId: step.id })),
    ...(story?.order?.hops ?? []),
    ...(inv ? [{ ...inv, callId: inv.id }] : []),
    ...(story?.events ?? []).map((ev) => ({
      ...eventDiagnostic(ev), callId: ev.kind === 'call' ? ev.eventId : null, hasPayload: ev.evidence.hasPayload,
    })),
  ]
  const selected = steps.find((step) => step.callId && step.callId === resolvedCallId)
  const current: DiagnosticStep = {
    ...selected, ...payload.data,
    errorDetail: payload.data?.errorDetail || selected?.errorDetail,
  }
  const problem = failedCall(current) ? current :
    steps.find((step) => step.stage === 'answer' && failedCall(step)) ?? steps.find(failedCall)
  const activeDiagnostic = problem || story?.hasIssue ? {
    ...problem,
    message: problem ? formatCallDiagnostic(problem) : story?.diagnosticDetail,
  } : null
  const guideSource = problem ?? (current.errorCode || current.errorDetail ? current : primaryEv && eventDiagnostic(primaryEv))
  const guidance = eventResolutionGuide(
    guideSource?.errorCode || story?.order?.errorCode,
    guideSource?.outcome,
    guideSource?.errorDetail || (!guideSource ? story?.diagnosticDetail : undefined),
  )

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

  const navigation = { active, patchUI }
  const code = { ...navigation, copiedKey, copyText }

  return {
    ...navigation,
    story, siblings, siblingIndex, onStepSibling, onBack,
    busyAction, undoActionId, handleUndo, downloadJSON, sourceRef, setSourceRef,
    activeDiagnostic, headline, telemetryParts, effectiveTab, effectiveMobilePane, promptSections, refs,
    tree: {
      ...navigation, story, runCalls, activeUsageId, resolvedCallId, trace, traceCall,
      chain, timing, inv, payload, toolTraces,
    },
    prompt: {
      ...code, resolvedCallId, payload, promptSections, schemaJSONStr,
      cachePrefixBytes, activeCachedTokens, activeCacheSavings, activeCacheHitPct,
    },
    evidence: {
      ...navigation, story, onTraceExec, state, tz, busyAction, handleUndo, setSourceRef,
      activeUsageId, trace, traceCall, payload, inv, toolTraces, toolRounds, cachePrefixBytes,
      refs, guidance, answerText, triggerText, execIdToTrace,
    },
    raw: { ...code, payload, schemaJSONStr, shownInput, shownOutput },
    json: { ...code, fullDebugJSON, downloadJSON },
  }
}

export type TraceWorkbenchModel = ReturnType<typeof useTraceWorkbench>
