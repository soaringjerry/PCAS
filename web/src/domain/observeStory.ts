import type { Job } from './types'
import type { DeliveryOrder } from './team'
import {
  canOfferUndo,
  failedCall,
  failedCallReasonKeys,
  replacementLabel,
  formatCallDiagnostic,
  eventDiagnostic,
  formatCost,
  formatDurationMs,
  functionLabel,
  isEmbeddingFunction,
  isEventDeferred,
  isEventProblem,
  isRedundantStageFailure,
  reasonLabel,
  tidyDecisionLabel,
  type ActivityEvent,
  type TidyDecisionItem,
} from './observe'
import { isInteractiveEvent } from './observeHourly'

export * from './observePrompt'
export {
  buildHourlyBackgroundBands,
  clockHourInTz,
  countBackgroundWork,
  dayPeriodOfHour,
  isInteractiveFunction,
  periodOfTimestamp,
  type DayPeriod,
  type HourlyBackgroundBand,
} from './observeHourly'

export type StoryCategory = 'user' | 'system' | 'tidy' | 'issue'

export interface ObserveStoryItem {
  id: string
  at: string
  category: StoryCategory
  kind: 'turn' | 'deputy' | 'background_batch' | 'tidy_decision' | 'failed_job' | 'event'
  title: string
  subtitle: string
  verdictLabel: string
  verdictTone: 'success' | 'info' | 'accent' | 'warning' | 'danger' | 'neutral'
  badges: string[]
  cost: number | null
  costKnown: boolean
  cacheSavings: number
  cacheHitPct: number
  durationMs: number | null
  hasIssue: boolean
  diagnosticDetail?: string
  hasDeferral: boolean
  executionId: string | null
  primaryUsageId: string | null
  primaryCallId: string | null
  hasPayload: boolean
  isSmoke?: boolean
  undoActionId: string | null
  jobId: string | null
  order?: DeliveryOrder
  tidy?: TidyDecisionItem
  job?: Job
  events: ActivityEvent[]
}

function eventDateKey(iso: string, tz: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  try {
    return new Intl.DateTimeFormat('en-CA', {
      timeZone: tz || 'UTC',
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
    }).format(d)
  } catch {
    return iso.slice(0, 10)
  }
}

export function orderToStory(ord: DeliveryOrder, linked: ActivityEvent[] = []): ObserveStoryItem {
  const failedHop = ord.hops.find((h) => h.stage === 'answer' && failedCall(h)) ?? ord.hops.find(failedCall)
  const failedEvent = linked.find(isEventProblem)
  const superseded = !failedHop && ord.hops.some((h) => replacementLabel(h) === '已让行')
  const answerHop =
    (ord.status === 'failed' ? failedHop : undefined) ??
    ord.hops.find((h) => h.stage === 'answer' && h.usageId && !replacementLabel(h)) ??
    ord.hops.find((h) => h.usageId) ??
    ord.hops[0]
  const totalToolCalls = ord.hops.reduce((sum, h) => sum + (h.toolCalls ?? 0), 0)
  const maxRounds = ord.hops.reduce((maxR, h) => Math.max(maxR, h.toolRounds ?? 0), 0)
  const totalDuration = ord.hops.reduce((sum, h) => sum + (h.durationMs ?? 0), 0)
  const distinctModels = [
    ...new Set(
      ord.hops
        .filter((h) => h.model && h.stage !== 'query_embedding')
        .map((h) => h.model!),
    ),
  ]
  const isSmoke = linked.some((e) => Boolean(e.evidence.smoke))
  const badges: string[] = []
  if (isSmoke) badges.push('测试')
  if (ord.kind === 'deputy_run') badges.push('副手交付')
  else badges.push('你问的')
  if (distinctModels.length > 1) badges.push(`多模型 ${distinctModels.length}`)
  if (totalToolCalls > 0) badges.push(`查证 ${maxRounds || 1} 轮·${totalToolCalls} 步`)
  if (ord.actions.length > 0) badges.push(`改动 ${ord.actions.length} 项`)

  const undoableAction = [...ord.actions]
    .reverse()
    .find((a) => a.undoable && !a.undone)
  const isFailed = ord.status === 'failed' && !superseded
  const diagnosticDetail = isFailed
    ? ord.errorDetail || (failedHop && formatCallDiagnostic(failedHop)) ||
      (failedEvent && formatCallDiagnostic(eventDiagnostic(failedEvent))) || ord.summary || reasonLabel(ord.errorCode || 'model_call_failed')
    : undefined
  const isWorking =
    ord.status === 'working' ||
    ord.status === 'queued' ||
    ord.status === 'dispatching' ||
    ord.status === 'reviewing'

  const roleNames = [...new Set(ord.hops.map((h) => h.role?.name).filter(Boolean))]
  const subtitleParts: string[] = []
  if (roleNames.length > 0) subtitleParts.push(roleNames.join(' → '))
  if (ord.summary) subtitleParts.push(ord.summary)

  return {
    id: `order:${ord.id}`,
    at: ord.createdAt,
    category: isFailed ? 'issue' : 'user',
    kind: ord.kind === 'deputy_run' ? 'deputy' : 'turn',
    title: isSmoke && !((ord.title || ord.orderCode).startsWith('测试')) ? `测试 · ${ord.title || ord.orderCode}` : (ord.title || ord.orderCode),
    subtitle: subtitleParts.join(' · ') || '点击查看完整思考过程与依据',
    verdictLabel: superseded ? '已让行合并' : ord.statusLabel || (isFailed ? '失败' : isWorking ? '进行中' : '已完成'),
    verdictTone: superseded ? 'info' : isFailed ? 'danger' : isWorking ? 'accent' : ord.status === 'undone' ? 'neutral' : 'success',
    badges,
    cost: ord.receipt.netCost,
    costKnown: true,
    cacheSavings: ord.receipt.cacheSavings,
    cacheHitPct: Math.round(ord.receipt.cacheHitRatePct || 0),
    durationMs: totalDuration > 0 ? totalDuration : null,
    hasIssue: isFailed,
    diagnosticDetail,
    hasDeferral: false,
    executionId: linked[0]?.rootExecutionId ?? linked[0]?.executionId ?? null,
    primaryUsageId: answerHop?.usageId ?? null,
    primaryCallId: answerHop?.callId ?? null,
    hasPayload: Boolean(answerHop?.hasPayload),
    isSmoke: isSmoke || undefined,
    undoActionId: undoableAction?.id ?? null,
    jobId: null,
    order: ord,
    events: linked,
  }
}

export function buildOrderStories(orders: DeliveryOrder[]): ObserveStoryItem[] {
  return [...orders]
    .sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt))
    .map((ord) => orderToStory(ord))
}

/** Synthesizes raw day events, orders, tidy decisions, and failed jobs into
 *  a clean, human-readable chronological story feed without hiding any background work. */
export function buildObserveStories({
  date,
  today,
  timezone,
  events,
  orders,
  tidyItems,
  jobs,
}: {
  date: string
  today: string
  timezone: string
  events: ActivityEvent[]
  orders: DeliveryOrder[]
  tidyItems: TidyDecisionItem[]
  jobs: Job[]
}): ObserveStoryItem[] {
  const stories: ObserveStoryItem[] = []
  const consumedEventKeys = new Set<string>()
  const evKey = (e: ActivityEvent) => `${e.kind}:${e.eventId}`

  // Index events by executionId / rootExecutionId / usageId / callId for linking with Orders.
  const eventsByExec = new Map<string, ActivityEvent[]>()
  const eventsByUsage = new Map<string, ActivityEvent>()
  const eventsByCall = new Map<string, ActivityEvent>()
  for (const ev of events) {
    const exec = ev.rootExecutionId || ev.executionId
    if (exec) {
      const list = eventsByExec.get(exec)
      if (list) list.push(ev)
      else eventsByExec.set(exec, [ev])
    }
    if (ev.evidence.usageId) eventsByUsage.set(ev.evidence.usageId, ev)
    if (ev.kind === 'call') eventsByCall.set(ev.eventId, ev)
  }

  // 1. Failed / blocked jobs on today's view surface prominently so nothing silently stalls.
  if (date === today) {
    for (const job of jobs) {
      if (job.status !== 'failed') continue
      stories.push({
        id: `job:${job.id}`,
        at: job.createdAt,
        category: 'issue',
        kind: 'failed_job',
        title: `后台任务卡住了：${job.title}`,
        subtitle: job.detail || job.recovery || '点击查看详情并重试或忽略',
        verdictLabel: '失败待处理',
        verdictTone: 'danger',
        badges: ['后台队列'],
        cost: null,
        costKnown: false,
        cacheSavings: 0,
        cacheHitPct: 0,
        durationMs: null,
        hasIssue: true,
        diagnosticDetail: job.detail || job.title,
        hasDeferral: false,
        executionId: job.id,
        primaryUsageId: null,
        primaryCallId: null,
        hasPayload: false,
        undoActionId: null,
        jobId: job.id,
        job,
        events: [],
      })
    }
  }

  // 2. Match DeliveryOrders belonging to this civil date (Secretary turns & Deputy runs).
  const dayOrders = orders.filter((o) => eventDateKey(o.createdAt, timezone) === date)
  for (const ord of dayOrders) {
    const linked: ActivityEvent[] = []
    const linkedSeen = new Set<string>()
    const addLinked = (ev: ActivityEvent | undefined) => {
      if (!ev) return
      const k = evKey(ev)
      if (linkedSeen.has(k)) return
      linkedSeen.add(k)
      consumedEventKeys.add(k)
      linked.push(ev)
      const exec = ev.rootExecutionId || ev.executionId
      if (exec) {
        for (const sib of eventsByExec.get(exec) ?? []) {
          const sk = evKey(sib)
          if (!linkedSeen.has(sk)) {
            linkedSeen.add(sk)
            consumedEventKeys.add(sk)
            linked.push(sib)
          }
        }
      }
    }
    for (const hop of ord.hops) {
      if (hop.callId) addLinked(eventsByCall.get(hop.callId))
      if (hop.usageId) addLinked(eventsByUsage.get(hop.usageId))
    }
    stories.push(orderToStory(ord, linked))
  }

  // 3. Remaining unconsumed events from DayActivity:
  //    - Group interactive executions by rootExecutionId/executionId
  //    - Group date_tidy decisions individually (linked with tidyItems if available for undo)
  //    - Group background system events into readable pipeline clusters
  const tidyById = new Map<string, TidyDecisionItem>()
  for (const td of tidyItems) tidyById.set(td.id, td)

  const remainingInteractiveByExec = new Map<string, ActivityEvent[]>()
  const remainingBackground: ActivityEvent[] = []
  const remainingDecisions: ActivityEvent[] = []

  for (const ev of events) {
    if (consumedEventKeys.has(evKey(ev))) continue
    // Budget/context overflow stage notices (e.g. recall_budget, history_context_limit)
    // are telemetry annotations rather than standalone conversations; they stay fully
    // inspectable in 原始流水 & 后台健康 without spawning noisy pseudo-chat cards.
    if (ev.kind === 'stage' && ev.outcome === 'overflow') continue
    if (ev.kind === 'decision' || ev.function === 'date_tidy') {
      remainingDecisions.push(ev)
      continue
    }
    if (isInteractiveEvent(ev)) {
      const groupId = ev.rootExecutionId || ev.executionId || evKey(ev)
      const arr = remainingInteractiveByExec.get(groupId)
      if (arr) arr.push(ev)
      else remainingInteractiveByExec.set(groupId, [ev])
      continue
    }
    remainingBackground.push(ev)
  }

  // 3a. Remaining interactive executions (not matched to Orders — e.g. historical days or mock fixtures).
  for (const [execId, group] of remainingInteractiveByExec.entries()) {
    group.sort((a, b) => Date.parse(b.at) - Date.parse(a.at))
    const failedEvent = group.find((e) => e.kind === 'call' && isEventProblem(e)) ?? group.find(isEventProblem)
    const superseded = !failedEvent && group.some((e) => replacementLabel(eventDiagnostic(e)) === '已让行')
    const primaryCall =
      failedEvent ??
      group.find((e) => e.kind === 'call' && (e.summary === 'answer' || e.function === 'secretary' || e.function === 'deputy')) ??
      group.find((e) => e.kind === 'call' || e.kind === 'usage') ??
      group[0]
    const actions = group.filter((e) => e.kind === 'action')
    const undoable = actions.find((a) => canOfferUndo(a))
    const hasIssue = Boolean(failedEvent)
    const hasDeferral = group.some((e) => isEventDeferred(e))
    const totalCost = group.reduce((sum, e) => (e.costKnown && e.cost !== null ? sum + e.cost : sum), 0)
    const anyUnknownCost = group.some((e) => (e.kind === 'call' || e.kind === 'usage') && !e.costKnown)
    const totalSaved = group.reduce((sum, e) => sum + (e.evidence.cacheSavings ?? 0), 0)
    const totalIn = group.reduce((sum, e) => sum + (e.evidence.inputTokens ?? 0), 0)
    const totalCached = group.reduce((sum, e) => sum + (e.evidence.cachedInputTokens ?? 0), 0)
    const totalMs = group.reduce((sum, e) => sum + (e.evidence.durationMs ?? 0), 0)

    const isSmoke = group.some((e) => Boolean(e.evidence.smoke))
    const baseTitle =
      actions[0]?.summary ||
      `${functionLabel(primaryCall.function)}${primaryCall.summary && primaryCall.summary !== primaryCall.function ? ` · ${primaryCall.summary}` : ''}`
    const title = isSmoke && !baseTitle.startsWith('测试') ? `测试 · ${baseTitle}` : baseTitle
    const subtitleParts: string[] = []
    if (primaryCall.evidence.model) subtitleParts.push(primaryCall.evidence.model)
    if (actions.length > 0) subtitleParts.push(`执行了 ${actions.length} 项改动`)
    if (primaryCall.reason) subtitleParts.push(reasonLabel(primaryCall.reason))

    stories.push({
      id: `exec:${execId}`,
      at: group[0].at,
      category: hasIssue ? 'issue' : 'user',
      kind: primaryCall.function === 'deputy' ? 'deputy' : 'turn',
      title,
      subtitle: subtitleParts.join(' · ') || '点击查看调用过程与依据',
      verdictLabel: superseded ? '已让行合并' : hasIssue ? '异常' : hasDeferral ? '延后等待' : '已完成',
      verdictTone: superseded ? 'info' : hasIssue ? 'danger' : hasDeferral ? 'warning' : 'success',
      badges: [
        ...(isSmoke ? ['测试'] : []),
        primaryCall.function === 'deputy' ? '副手' : '对话执行',
        ...(group.length > 1 ? [`${group.length} 条记录`] : []),
      ],
      cost: anyUnknownCost && totalCost === 0 ? null : totalCost,
      costKnown: !anyUnknownCost,
      cacheSavings: totalSaved,
      cacheHitPct: totalIn > 0 ? Math.round((totalCached * 100) / totalIn) : 0,
      durationMs: totalMs > 0 ? totalMs : null,
      hasIssue,
      diagnosticDetail: failedEvent && formatCallDiagnostic(eventDiagnostic(failedEvent)),
      hasDeferral,
      executionId: primaryCall.rootExecutionId || primaryCall.executionId,
      primaryUsageId: primaryCall.evidence.usageId ?? (primaryCall.kind === 'usage' ? primaryCall.eventId : null),
      primaryCallId: primaryCall.kind === 'call' ? primaryCall.eventId : null,
      hasPayload: Boolean(primaryCall.evidence.hasPayload),
      isSmoke: isSmoke || undefined,
      undoActionId: undoable ? undoable.eventId : null,
      jobId: null,
      events: group,
    })
  }

  // 3b. Automatic Date Tidy decisions on this day.
  for (const ev of remainingDecisions) {
    const td = tidyById.get(ev.eventId)
    const decKey = (td?.decision ?? (ev.outcome === 'kept' ? 'keep' : ev.outcome)) as 'drop' | 'keep' | 'task' | 'idea'
    const badge = tidyDecisionLabel[decKey] ?? { text: ev.outcome || '已复核', tone: 'info' as const }
    stories.push({
      id: `tidy:${ev.eventId}`,
      at: ev.at,
      category: 'tidy',
      kind: 'tidy_decision',
      title: `自动收拾日程：${td?.entryTitle || ev.summary || '未命名日程'}`,
      subtitle: td?.reason || ev.reason || '后台自动复核了这条日程是否仍需显示',
      verdictLabel: td?.undone ? '已放回' : badge.text,
      verdictTone: td?.undone ? 'warning' : badge.tone,
      badges: ['系统自动收拾'],
      cost: null,
      costKnown: false,
      cacheSavings: 0,
      cacheHitPct: 0,
      durationMs: null,
      hasIssue: false,
      hasDeferral: false,
      executionId: null,
      primaryUsageId: null,
      primaryCallId: null,
      hasPayload: false,
      undoActionId: td?.undoable && td.actionId ? td.actionId : null,
      jobId: null,
      tidy: td,
      events: [ev],
    })
  }

  // 3c. Background system work: cluster adjacent events (within 15m windows) into readable pipeline batches
  //     so Gmail sync + extraction + organize + compare reads as ONE calm story card while keeping every row inspectable.
  //     Problems/unknown calls stand out as their own issue cards so nothing important is buried!
  const bgNormal: ActivityEvent[] = []
  const failedCallKeys = failedCallReasonKeys(events)
  for (const ev of remainingBackground) {
    if (isRedundantStageFailure(ev, failedCallKeys)) continue
    if (isEventProblem(ev)) {
      stories.push({
        id: `issue:${evKey(ev)}`,
        at: ev.at,
        category: 'issue',
        kind: 'event',
        title: `${functionLabel(ev.function)}出现异常`,
        subtitle: reasonLabel(ev.reason) || ev.summary || '点击查看报错详情与恢复状态',
        verdictLabel: ev.outcome === 'unknown' ? '结果未知' : '失败',
        verdictTone: ev.outcome === 'unknown' ? 'warning' : 'danger',
        badges: ['系统后台异常'],
        cost: ev.cost,
        costKnown: ev.costKnown,
        cacheSavings: ev.evidence.cacheSavings ?? 0,
        cacheHitPct: 0,
        durationMs: ev.evidence.durationMs ?? null,
        hasIssue: true,
        diagnosticDetail: formatCallDiagnostic(eventDiagnostic(ev)),
        hasDeferral: false,
        executionId: ev.rootExecutionId || ev.executionId,
        primaryUsageId: ev.evidence.usageId ?? null,
        primaryCallId: ev.kind === 'call' ? ev.eventId : null,
        hasPayload: Boolean(ev.evidence.hasPayload),
        undoActionId: canOfferUndo(ev) ? ev.eventId : null,
        jobId: null,
        events: [ev],
      })
    } else {
      bgNormal.push(ev)
    }
  }

  // Group non-problem background events into 15-minute pipeline batches.
  bgNormal.sort((a, b) => Date.parse(b.at) - Date.parse(a.at))
  const bgBatches: ActivityEvent[][] = []
  const WINDOW_MS = 15 * 60 * 1000
  for (const ev of bgNormal) {
    const ts = Date.parse(ev.at)
    const last = bgBatches[bgBatches.length - 1]
    if (last && Math.abs(Date.parse(last[last.length - 1].at) - ts) <= WINDOW_MS && last.length < 40) {
      last.push(ev)
    } else {
      bgBatches.push([ev])
    }
  }

  for (let i = 0; i < bgBatches.length; i++) {
    const batch = bgBatches[i]
    const fnCounts = new Map<string, number>()
    let embedCount = 0
    let deferredCount = 0
    let totalCost = 0
    let totalSaved = 0
    let totalIn = 0
    let totalCached = 0
    let totalMs = 0
    for (const ev of batch) {
      if (isEmbeddingFunction(ev.function)) {
        embedCount++
      } else {
        const lbl = functionLabel(ev.function)
        fnCounts.set(lbl, (fnCounts.get(lbl) ?? 0) + 1)
      }
      if (isEventDeferred(ev)) deferredCount++
      if (ev.costKnown && ev.cost !== null) totalCost += ev.cost
      totalSaved += ev.evidence.cacheSavings ?? 0
      totalIn += ev.evidence.inputTokens ?? 0
      totalCached += ev.evidence.cachedInputTokens ?? 0
      totalMs += ev.evidence.durationMs ?? 0
    }
    const topParts = [...fnCounts.entries()]
      .sort((a, b) => b[1] - a[1])
      .slice(0, 3)
      .map(([name, n]) => `${name} ${n} 次`)
    if (embedCount > 0 && topParts.length < 3) {
      topParts.push(`向量索引 ${embedCount} 次`)
    }
    const title =
      topParts.length > 0
        ? `后台自动处理：${topParts.join(' · ')}`
        : `后台静默建索引（${batch.length} 次）`

    const primaryCall =
      batch.find((e) => e.kind === 'call' && !isEmbeddingFunction(e.function) && e.evidence.hasPayload) ??
      batch.find((e) => e.kind === 'call' && !isEmbeddingFunction(e.function)) ??
      batch.find((e) => e.kind === 'call')
    const undoable = batch.find((e) => canOfferUndo(e))
    const subtitle =
      deferredCount > 0
        ? `含 ${deferredCount} 次因限额/预算延后等待 · 点开看每一步详情`
        : `系统自动完成 ${batch.length} 条后台消化与整理 · 点开可逐条检查输入输出`

    stories.push({
      id: `bg:${batch[0].eventId}:${i}`,
      at: batch[0].at,
      category: 'system',
      kind: 'background_batch',
      title,
      subtitle,
      verdictLabel: deferredCount > 0 ? `延后 ${deferredCount}` : '自动完成',
      verdictTone: deferredCount > 0 ? 'warning' : 'info',
      badges: ['系统后台自动', `${batch.length} 步`],
      cost: totalCost,
      costKnown: true,
      cacheSavings: totalSaved,
      cacheHitPct: totalIn > 0 ? Math.round((totalCached * 100) / totalIn) : 0,
      durationMs: totalMs > 0 ? totalMs : null,
      hasIssue: false,
      hasDeferral: deferredCount > 0,
      executionId: primaryCall?.rootExecutionId ?? primaryCall?.executionId ?? null,
      primaryUsageId: primaryCall?.evidence.usageId ?? null,
      primaryCallId: primaryCall?.eventId ?? null,
      hasPayload: Boolean(primaryCall?.evidence.hasPayload),
      undoActionId: undoable ? undoable.eventId : null,
      jobId: null,
      events: batch,
    })
  }

  stories.sort((a, b) => {
    // Failed jobs always float to the very top of today's feed so nothing silently stalls.
    if (a.kind === 'failed_job' && b.kind !== 'failed_job') return -1
    if (b.kind === 'failed_job' && a.kind !== 'failed_job') return 1
    return Date.parse(b.at) - Date.parse(a.at)
  })
  return stories
}

export function storyMetaLine(item: ObserveStoryItem): string {
  const parts: string[] = []
  if (item.durationMs) parts.push(formatDurationMs(item.durationMs))
  if (item.cacheHitPct > 0) parts.push(`缓存 ${Math.round(item.cacheHitPct)}%`)
  if (item.costKnown && item.cost !== null && item.cost > 0) parts.push(formatCost(item.cost))
  else if (!item.costKnown && item.kind === 'turn') parts.push('花费未知')
  if (item.cacheSavings > 0.0001) parts.push(`省 ${formatCost(item.cacheSavings)}`)
  return parts.join(' · ')
}
