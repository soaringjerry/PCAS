import type { Job } from './types'
import type { DeliveryOrder } from './team'
import {
  canOfferUndo,
  formatCost,
  formatDurationMs,
  formatToolErrorText,
  functionLabel,
  isEmbeddingFunction,
  isEventDeferred,
  isEventProblem,
  reasonLabel,
  tidyDecisionLabel,
  toolActionLabel,
  toolKindInfo,
  traceRoleLabel,
  type ActivityEvent,
  type DayActivity,
  type TidyDecisionItem,
  type ToolTraceItem,
} from './observe'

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
  hasDeferral: boolean
  executionId: string | null
  primaryUsageId: string | null
  primaryCallId: string | null
  hasPayload: boolean
  undoActionId: string | null
  jobId: string | null
  order?: DeliveryOrder
  tidy?: TidyDecisionItem
  job?: Job
  events: ActivityEvent[]
}

export type PromptLayerKey =
  | 'system'
  | 'rules'
  | 'handover'
  | 'structured'
  | 'workspace'
  | 'history'
  | 'vector'
  | 'sources'
  | 'request'
  | 'json'
  | 'embed'
  | 'tools'

export interface PromptSection {
  id: string
  layer: PromptLayerKey
  tierTag: string
  label: string
  shortLabel: string
  note: string
  cached: boolean
  cacheEstimated: boolean
  bytes: number
  chars: number
  estTokens: number
  pct: number
  summaryTags: string[]
  warning?: string
  text: string
}

export type DayPeriod = '晚上' | '下午' | '上午' | '凌晨'

export interface HourlyBackgroundBand {
  hour: number
  clockLabel: string
  period: DayPeriod
  sortAt: number
  workCount: number
  cost: number
  cacheSavings: number
  failures: number
  deferrals: number
  topFunctions: Array<{ label: string; count: number; cost: number }>
  events: ActivityEvent[]
  primaryCallId: string | null
  primaryUsageId: string | null
}

const INTERACTIVE_FUNCTIONS = new Set([
  'secretary',
  'desk',
  'deputy',
  'selfcheck',
  'specialist',
  'reader',
  'revise',
])

export function isInteractiveFunction(fn: string): boolean {
  const base = (fn || '').split(':')[0]
  return INTERACTIVE_FUNCTIONS.has(base)
}

function isInteractiveEvent(ev: ActivityEvent): boolean {
  return isInteractiveFunction(ev.function) || ev.kind === 'run'
}

export function dayPeriodOfHour(clockHour: number): DayPeriod {
  if (clockHour >= 18) return '晚上'
  if (clockHour >= 12) return '下午'
  if (clockHour >= 6) return '上午'
  return '凌晨'
}

export function clockHourInTz(iso: string, tz: string): number {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return 0
  try {
    const h = Number(
      new Intl.DateTimeFormat('en-GB', {
        timeZone: tz || 'UTC',
        hour: '2-digit',
        hourCycle: 'h23',
      }).format(d),
    )
    return Number.isFinite(h) ? h : 0
  } catch {
    return d.getUTCHours()
  }
}

export function periodOfTimestamp(iso: string, tz: string): DayPeriod {
  return dayPeriodOfHour(clockHourInTz(iso, tz))
}

/** Counts background work items (calls + unlinked usage + actions) without double-counting stage receipts. */
export function countBackgroundWork(day: DayActivity | null | undefined, events: ActivityEvent[]): number {
  if (Array.isArray(day?.hourly) && day.hourly.length > 0) {
    let total = 0
    for (const row of day.hourly) {
      if (isInteractiveFunction(row.function) || row.kind === 'run' || row.kind === 'decision') continue
      if (row.kind === 'call' || row.kind === 'usage' || row.kind === 'action') {
        total += row.count
      }
    }
    return total
  }
  let total = 0
  for (const ev of events) {
    if (isInteractiveEvent(ev) || ev.kind === 'decision' || ev.kind === 'stage' || ev.kind === 'undo') continue
    total++
  }
  return total
}

/** Builds clean one-line-per-hour background rhythm bands so a 4,600-event day stays ~15 calm rows.
 *  Uses authoritative server-side `day.hourly` when available and falls back to client-side bucketing. */
export function buildHourlyBackgroundBands({
  day,
  events,
  timezone,
}: {
  day: DayActivity | null | undefined
  events: ActivityEvent[]
  timezone: string
}): HourlyBackgroundBand[] {
  const tz = day?.timezone || timezone || 'UTC'
  const dayStartMs = day?.dayStart ? Date.parse(day.dayStart) : Number.NaN

  const hourIndexOf = (iso: string): number => {
    if (Number.isFinite(dayStartMs)) {
      const ts = Date.parse(iso)
      if (Number.isFinite(ts) && ts >= dayStartMs) {
        return Math.floor((ts - dayStartMs) / 3_600_000)
      }
    }
    return clockHourInTz(iso, tz)
  }

  const labelOfHour = (h: number): { clockLabel: string; period: DayPeriod; sortAt: number } => {
    if (Number.isFinite(dayStartMs)) {
      const ms = dayStartMs + h * 3_600_000
      const ch = clockHourInTz(new Date(ms).toISOString(), tz)
      return {
        clockLabel: `${String(ch).padStart(2, '0')}:00`,
        period: dayPeriodOfHour(ch),
        sortAt: ms + 3_599_000,
      }
    }
    const ch = Math.max(0, Math.min(23, h))
    const baseDay = day?.date ? Date.parse(`${day.date}T00:00:00Z`) : Date.now()
    return {
      clockLabel: `${String(ch).padStart(2, '0')}:00`,
      period: dayPeriodOfHour(ch),
      sortAt: (Number.isFinite(baseDay) ? baseDay : 0) + ch * 3_600_000 + 3_599_000,
    }
  }

  const eventsByHour = new Map<number, ActivityEvent[]>()
  for (const ev of events) {
    if (isInteractiveEvent(ev) || ev.kind === 'decision') continue
    if (ev.kind === 'stage' && ev.outcome === 'overflow') continue
    const h = hourIndexOf(ev.at)
    const arr = eventsByHour.get(h)
    if (arr) arr.push(ev)
    else eventsByHour.set(h, [ev])
  }

  const map = new Map<
    number,
    {
      workCount: number
      stageCount: number
      cost: number
      cacheSavings: number
      failures: number
      deferrals: number
      fnMap: Map<string, { count: number; cost: number }>
    }
  >()

  const getBucket = (h: number) => {
    let b = map.get(h)
    if (!b) {
      b = { workCount: 0, stageCount: 0, cost: 0, cacheSavings: 0, failures: 0, deferrals: 0, fnMap: new Map() }
      map.set(h, b)
    }
    return b
  }

  if (Array.isArray(day?.hourly) && day.hourly.length > 0) {
    for (const row of day.hourly) {
      if (isInteractiveFunction(row.function) || row.kind === 'run' || row.kind === 'decision') continue
      const b = getBucket(row.hour)
      b.cost += row.cost || 0
      b.cacheSavings += row.cacheSavings || 0
      b.failures += row.failures || 0
      b.deferrals += row.deferrals || 0
      if (row.kind === 'call' || row.kind === 'usage' || row.kind === 'action') {
        b.workCount += row.count
        const lbl = isEmbeddingFunction(row.function) ? '向量索引' : functionLabel(row.function)
        const prev = b.fnMap.get(lbl) ?? { count: 0, cost: 0 }
        prev.count += row.count
        prev.cost += row.cost || 0
        b.fnMap.set(lbl, prev)
      } else if (row.kind === 'stage') {
        b.stageCount += row.count
      }
    }
  } else {
    for (const [h, evs] of eventsByHour.entries()) {
      const b = getBucket(h)
      for (const ev of evs) {
        if (ev.costKnown && ev.cost !== null) b.cost += ev.cost
        b.cacheSavings += ev.evidence.cacheSavings ?? 0
        if (isEventProblem(ev)) b.failures++
        if (isEventDeferred(ev)) b.deferrals++
        if (ev.kind === 'call' || ev.kind === 'usage' || ev.kind === 'action') {
          b.workCount++
          const lbl = isEmbeddingFunction(ev.function) ? '向量索引' : functionLabel(ev.function)
          const prev = b.fnMap.get(lbl) ?? { count: 0, cost: 0 }
          prev.count++
          prev.cost += ev.costKnown && ev.cost !== null ? ev.cost : 0
          b.fnMap.set(lbl, prev)
        } else if (ev.kind === 'stage') {
          b.stageCount += ev.evidence.count ?? 1
        }
      }
    }
  }

  const bands: HourlyBackgroundBand[] = []
  for (const [h, b] of map.entries()) {
    const evs = (eventsByHour.get(h) ?? []).sort((a, b2) => Date.parse(b2.at) - Date.parse(a.at))
    const workCount = b.workCount > 0 ? b.workCount : b.stageCount
    if (workCount === 0 && b.failures === 0 && b.deferrals === 0 && evs.length === 0) continue

    if (b.fnMap.size === 0 && evs.length > 0) {
      for (const ev of evs) {
        const lbl = functionLabel(ev.function)
        const prev = b.fnMap.get(lbl) ?? { count: 0, cost: 0 }
        prev.count += ev.evidence.count ?? 1
        b.fnMap.set(lbl, prev)
      }
    }

    const topFunctions = [...b.fnMap.entries()]
      .map(([label, v]) => ({ label, count: v.count, cost: v.cost }))
      .sort((x, y) => y.cost - x.cost || y.count - x.count)
    const primaryCall =
      evs.find((e) => e.kind === 'call' && !isEmbeddingFunction(e.function) && e.evidence.hasPayload) ??
      evs.find((e) => e.kind === 'call' && !isEmbeddingFunction(e.function)) ??
      evs.find((e) => e.kind === 'call' || e.kind === 'usage') ??
      null
    const meta = labelOfHour(h)
    const latestEvTs = evs[0] ? Date.parse(evs[0].at) : Number.NaN
    bands.push({
      hour: h,
      clockLabel: meta.clockLabel,
      period: meta.period,
      sortAt: Number.isFinite(latestEvTs) ? latestEvTs : meta.sortAt,
      workCount,
      cost: b.cost,
      cacheSavings: b.cacheSavings,
      failures: b.failures,
      deferrals: b.deferrals,
      topFunctions,
      events: evs,
      primaryCallId: primaryCall?.kind === 'call' ? primaryCall.eventId : null,
      primaryUsageId: primaryCall?.evidence.usageId ?? (primaryCall?.kind === 'usage' ? primaryCall.eventId : null),
    })
  }
  return bands.sort((a, b) => b.hour - a.hour)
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
  const answerHop =
    ord.hops.find((h) => h.stage === 'answer' && h.usageId) ??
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
  const badges: string[] = []
  if (ord.kind === 'deputy_run') badges.push('副手交付')
  else badges.push('你问的')
  if (distinctModels.length > 1) badges.push(`多模型 ${distinctModels.length}`)
  if (totalToolCalls > 0) badges.push(`查证 ${maxRounds || 1} 轮·${totalToolCalls} 步`)
  if (ord.actions.length > 0) badges.push(`改动 ${ord.actions.length} 项`)

  const undoableAction = [...ord.actions]
    .reverse()
    .find((a) => a.undoable && !a.undone)
  const isFailed = ord.status === 'failed'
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
    title: ord.title || ord.orderCode,
    subtitle: subtitleParts.join(' · ') || '点击查看完整思考过程与依据',
    verdictLabel: ord.statusLabel || (isFailed ? '失败' : isWorking ? '进行中' : '已完成'),
    verdictTone: isFailed ? 'danger' : isWorking ? 'accent' : ord.status === 'undone' ? 'neutral' : 'success',
    badges,
    cost: ord.receipt.netCost,
    costKnown: true,
    cacheSavings: ord.receipt.cacheSavings,
    cacheHitPct: Math.round(ord.receipt.cacheHitRatePct || 0),
    durationMs: totalDuration > 0 ? totalDuration : null,
    hasIssue: isFailed,
    hasDeferral: false,
    executionId: linked[0]?.rootExecutionId ?? linked[0]?.executionId ?? null,
    primaryUsageId: answerHop?.usageId ?? null,
    primaryCallId: answerHop?.callId ?? null,
    hasPayload: Boolean(answerHop?.hasPayload),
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
    const primaryCall =
      group.find((e) => e.kind === 'call' && (e.summary === 'answer' || e.function === 'secretary' || e.function === 'deputy')) ??
      group.find((e) => e.kind === 'call' || e.kind === 'usage') ??
      group[0]
    const actions = group.filter((e) => e.kind === 'action')
    const undoable = actions.find((a) => canOfferUndo(a))
    const hasIssue = group.some((e) => isEventProblem(e))
    const hasDeferral = group.some((e) => isEventDeferred(e))
    const totalCost = group.reduce((sum, e) => (e.costKnown && e.cost !== null ? sum + e.cost : sum), 0)
    const anyUnknownCost = group.some((e) => (e.kind === 'call' || e.kind === 'usage') && !e.costKnown)
    const totalSaved = group.reduce((sum, e) => sum + (e.evidence.cacheSavings ?? 0), 0)
    const totalIn = group.reduce((sum, e) => sum + (e.evidence.inputTokens ?? 0), 0)
    const totalCached = group.reduce((sum, e) => sum + (e.evidence.cachedInputTokens ?? 0), 0)
    const totalMs = group.reduce((sum, e) => sum + (e.evidence.durationMs ?? 0), 0)

    const title =
      actions[0]?.summary ||
      `${functionLabel(primaryCall.function)}${primaryCall.summary && primaryCall.summary !== primaryCall.function ? ` · ${primaryCall.summary}` : ''}`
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
      verdictLabel: hasIssue ? '异常' : hasDeferral ? '延后等待' : '已完成',
      verdictTone: hasIssue ? 'danger' : hasDeferral ? 'warning' : 'success',
      badges: [
        primaryCall.function === 'deputy' ? '副手' : '对话执行',
        ...(group.length > 1 ? [`${group.length} 条记录`] : []),
      ],
      cost: anyUnknownCost && totalCost === 0 ? null : totalCost,
      costKnown: !anyUnknownCost,
      cacheSavings: totalSaved,
      cacheHitPct: totalIn > 0 ? Math.round((totalCached * 100) / totalIn) : 0,
      durationMs: totalMs > 0 ? totalMs : null,
      hasIssue,
      hasDeferral,
      executionId: primaryCall.rootExecutionId || primaryCall.executionId,
      primaryUsageId: primaryCall.evidence.usageId ?? (primaryCall.kind === 'usage' ? primaryCall.eventId : null),
      primaryCallId: primaryCall.kind === 'call' ? primaryCall.eventId : null,
      hasPayload: Boolean(primaryCall.evidence.hasPayload),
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
  for (const ev of remainingBackground) {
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

interface LayerMeta {
  layer: PromptLayerKey
  tierTag: string
  label: string
  shortLabel: string
  note: string
}

const LAYER_META: Record<PromptLayerKey, LayerMeta> = {
  system: {
    layer: 'system',
    tierTag: 'System',
    label: '系统提示词层 (System Prompt)',
    shortLabel: '系统提示词',
    note: '岗位说明书、角色规则与输出格式约束，固定前置几乎 100% 命中缓存',
  },
  rules: {
    layer: 'rules',
    tierTag: 'L1',
    label: 'L1 · 助手长期规则层',
    shortLabel: '助手规则',
    note: '对助手的长期硬性要求，每轮固定置顶以最大化 Prompt 缓存复用',
  },
  handover: {
    layer: 'handover',
    tierTag: 'L2a',
    label: 'L2a · 交接摘要与期限层',
    shortLabel: '交接与期限',
    note: '全局/项目交接说明与合并后的期限安排（稳定前缀，命中缓存）',
  },
  structured: {
    layer: 'structured',
    tierTag: 'L2b',
    label: 'L2b · 结构化记忆目录层 (图谱分组)',
    shortLabel: '结构化目录',
    note: '常驻结构化知识图谱分组目录（G1..Gn），供模型定位实体与专题',
  },
  workspace: {
    layer: 'workspace',
    tierTag: 'L2c',
    label: 'L2c · 工作区事项与文档层',
    shortLabel: '工作区事项',
    note: '所在城市、活跃项目（P*）、未完成待办（T*）、想法（I*）与文档目录（稳定前缀）',
  },
  history: {
    layer: 'history',
    tierTag: 'L3',
    label: 'L3 · 对话历史上下文层',
    shortLabel: '对话历史',
    note: '本会话按时间追加的历史问答与刚改动的事项（R*）',
  },
  vector: {
    layer: 'vector',
    tierTag: 'L4a',
    label: 'L4a · 向量记忆召回层 (pgvector)',
    shortLabel: '向量记忆',
    note: '结合语义相似度与记忆衰减曲线，本轮实时召回的候选分组与记忆条目（M*）',
  },
  sources: {
    layer: 'sources',
    tierTag: 'L4b',
    label: 'L4b · 原文参考与来源上下文层',
    shortLabel: '原文参考',
    note: '命中记忆对应的原始对话切片、邮件或导入原话（S*）与交接依据',
  },
  request: {
    layer: 'request',
    tierTag: 'L4c',
    label: 'L4c · 现场锚点与本轮问题层',
    shortLabel: '本轮问题',
    note: '实时地点/专注锚点、当前打开事项（THIS）、时间与用户这一句原话',
  },
  json: {
    layer: 'json',
    tierTag: 'Input',
    label: '结构化任务输入层',
    shortLabel: '任务输入',
    note: '本次调用组装的任务输入内容',
  },
  embed: {
    layer: 'embed',
    tierTag: 'Embed',
    label: '向量化输入文本',
    shortLabel: '向量化文本',
    note: '送去生成语义向量的查询文本，用于在知识库中按相似度召回记忆',
  },
  tools: {
    layer: 'tools',
    tierTag: 'Tools',
    label: '多轮工具动态追补层',
    shortLabel: '多轮工具',
    note: '主模型在推理中途主动调用的工具返回；普通查库/外联工具为纯程序执行（无独立模型与子 Prompt），若触发 AI 子助手会诊，左侧调用链会出现独立可点击节点',
  },
}

export function promptLayerColor(layer: PromptLayerKey): string {
  switch (layer) {
    case 'system':
      return '#0ea5e9'
    case 'rules':
      return '#10b981'
    case 'handover':
      return '#06b6d4'
    case 'structured':
      return '#22c55e'
    case 'workspace':
      return '#14b8a6'
    case 'history':
      return '#6366f1'
    case 'vector':
      return '#f59e0b'
    case 'sources':
      return '#f97316'
    case 'request':
      return '#ec4899'
    case 'tools':
      return '#8b5cf6'
    case 'embed':
      return '#0ea5e9'
    case 'json':
    default:
      return '#3b82f6'
  }
}

// Exact heading patterns matching internal/contextbuilder/render.go,
// internal/workspace/secretary/{compose,input,memory_input}.go,
// internal/workspace/deputy/brief.go, and internal/workspace/roles/situation.go.
const SECTION_MATCHERS: Array<{ pattern: RegExp; layer: PromptLayerKey }> = [
  { pattern: /^对助手的要求/, layer: 'rules' },
  { pattern: /^(项目交接说明|交接说明（|期限和固定安排)/, layer: 'handover' },
  { pattern: /^分组目录/, layer: 'structured' },
  { pattern: /^(用户所在城市：|项目列表：|未完成任务：|想法：|当前范围里的文档|事项：|改写基准文档|当前文档：)/, layer: 'workspace' },
  { pattern: /^(本对话历史：|本对话的事项：|最近对话)/, layer: 'history' },
  { pattern: /^(本轮候选细粒度分组|这几组没来得及看：|补充记忆：|召回的记忆|相关记忆（|已召回记忆)/, layer: 'vector' },
  { pattern: /^(相关原话|记忆的来源上下文：|交接说明依据|本轮工具查证到的补充资料)/, layer: 'sources' },
  { pattern: /^(此刻现场锚点|THIS：|现在：|上轮话题承接：|这句话：|本次请求：|本轮附件|用户请求：|用户说：)/, layer: 'request' },
]

function byteLen(s: string): number {
  return new TextEncoder().encode(s).length
}

function summarizeLayerContents(layer: PromptLayerKey, text: string, promptName?: string): string[] {
  const tags: string[] = []
  if (layer === 'system') {
    if (promptName) tags.push(`模板 ${promptName}`)
    const lines = text.split('\n').filter((l) => l.trim()).length
    if (lines > 0) tags.push(`${lines} 行规则`)
    return tags
  }
  const mHits = new Set(text.match(/\[M\d+\b/g) ?? []).size
  const sHits = new Set(text.match(/\[S\d+\b|\[source:/g) ?? []).size
  const gHits = (text.match(/^G\d+：/gm) ?? []).length
  const pHits = (text.match(/^P\d+：/gm) ?? []).length
  const tHits = (text.match(/^T\d+：/gm) ?? []).length
  const iHits = (text.match(/^I\d+：/gm) ?? []).length
  const dHits = (text.match(/^D\d+：/gm) ?? []).length
  const rHits = (text.match(/^R\d+：/gm) ?? []).length
  const turnHits = (text.match(/^问：/gm) ?? []).length

  if (gHits > 0) tags.push(`${gHits} 个记忆分组`)
  if (mHits > 0) tags.push(`${mHits} 条记忆 M*`)
  if (sHits > 0) tags.push(`${sHits} 段原文 S*`)
  if (pHits > 0) tags.push(`${pHits} 个项目`)
  if (tHits > 0) tags.push(`${tHits} 条待办`)
  if (iHits > 0) tags.push(`${iHits} 条想法`)
  if (dHits > 0) tags.push(`${dHits} 份文档`)
  if (turnHits > 0) tags.push(`${turnHits} 轮历史问答`)
  if (rHits > 0) tags.push(`${rHits} 项近期改动`)
  if (layer === 'request') {
    if (text.includes('此刻现场锚点')) tags.push('含现场锚点')
    if (text.includes('本轮附件')) tags.push('含附件内容')
    if (/^THIS：\n\S/m.test(text)) tags.push('含当前事项 THIS')
  }
  if (layer === 'vector' && text.includes('这几组没来得及看')) {
    tags.push('含预算裁剪提示')
  }
  return tags.slice(0, 4)
}

export interface ParsePromptOptions {
  instructions: string
  modelInput: string
  callFunction?: string
  promptName?: string
  cachePrefixBytes?: number
  inputTokens?: number | null
  cachedInputTokens?: number | null
  toolTraces?: ToolTraceItem[]
}

/** Parses real PCAS instructions + modelInput (+ optional multi-turn toolTraces)
 *  into exact Prompt Assembly layers with real byte sizes, pro-rated token shares,
 *  item counts (M*, S*, G*, P*, T*), and exact cache-boundary attribution. */
export function parsePromptSections(opts: ParsePromptOptions): PromptSection[] {
  const {
    instructions,
    modelInput,
    callFunction = '',
    promptName,
    cachePrefixBytes = 0,
    inputTokens = null,
    cachedInputTokens = null,
    toolTraces = [],
  } = opts
  const rawSections: Array<{
    id: string
    layer: PromptLayerKey
    cached: boolean
    cacheEstimated: boolean
    bytes: number
    chars: number
    text: string
    summaryTags: string[]
    warning?: string
  }> = []

  const totalInputTok = inputTokens && inputTokens > 0 ? inputTokens : 0
  const cachedRatio = totalInputTok > 0 && cachedInputTokens && cachedInputTokens > 0
    ? Math.min(1, cachedInputTokens / totalInputTok)
    : 0
  const hasExactCacheCutoff = cachePrefixBytes > 0

  const instTrim = (instructions ?? '').trim()
  const instBytes = instTrim ? byteLen(instTrim) : 0
  if (instTrim) {
    rawSections.push({
      id: 'system',
      layer: 'system',
      cached: cachedRatio > 0 || hasExactCacheCutoff,
      cacheEstimated: !hasExactCacheCutoff && cachedRatio > 0,
      bytes: instBytes,
      chars: instTrim.length,
      text: instTrim,
      summaryTags: summarizeLayerContents('system', instTrim, promptName),
    })
  }

  const inputTrim = (modelInput ?? '').trim()
  if (inputTrim) {
    // Embedding calls carry raw vectorization texts (e.g. "[0] ..."), not workspace prompt layers.
    const isEmbed = isEmbeddingFunction(callFunction) || (!instTrim && /^\[0\]\s/.test(inputTrim))
    if (isEmbed) {
      const nonEmptyLines = inputTrim.split('\n').filter((l) => l.trim()).length
      rawSections.push({
        id: 'embed-0',
        layer: 'embed',
        cached: false,
        cacheEstimated: false,
        bytes: byteLen(inputTrim),
        chars: inputTrim.length,
        text: inputTrim,
        summaryTags: [`${nonEmptyLines} 条检索文本`],
      })
    } else {
      // Check if the entire modelInput is pure JSON (common for background tasks like compare/extract/organize).
      const looksJSON = (inputTrim.startsWith('{') && inputTrim.endsWith('}')) || (inputTrim.startsWith('[') && inputTrim.endsWith(']'))
      let parsedJSON = false
      if (looksJSON) {
        try {
          const pretty = JSON.stringify(JSON.parse(inputTrim), null, 2)
          parsedJSON = true
          const b = byteLen(inputTrim)
          rawSections.push({
            id: 'json-0',
            layer: 'json',
            cached: cachedRatio >= 0.5,
            cacheEstimated: !hasExactCacheCutoff && cachedRatio >= 0.5,
            bytes: b,
            chars: inputTrim.length,
            text: pretty,
            summaryTags: [`JSON · ${pretty.split('\n').length} 行`],
          })
        } catch {
          parsedJSON = false
        }
      }

      if (!parsedJSON) {
        const lines = modelInput.split('\n')
        const buckets: Array<{ layer: PromptLayerKey; lines: string[]; startByte: number }> = []
        let runningBytes = 0
        let current: { layer: PromptLayerKey; lines: string[]; startByte: number } | null = null
        let anyMatchedHeading = false

        for (const line of lines) {
          const trimmed = line.replace(/^[#【[\s]+/, '').trim()
          let matchedLayer: PromptLayerKey | null = null
          if (trimmed.length > 0 && trimmed.length <= 120) {
            for (const m of SECTION_MATCHERS) {
              if (m.pattern.test(trimmed)) {
                matchedLayer = m.layer
                anyMatchedHeading = true
                break
              }
            }
          }
          if (matchedLayer) {
            if (!current || current.layer !== matchedLayer) {
              current = { layer: matchedLayer, lines: [line], startByte: runningBytes }
              buckets.push(current)
            } else {
              current.lines.push(line)
            }
          } else if (current) {
            current.lines.push(line)
          } else {
            current = { layer: 'workspace', lines: [line], startByte: runningBytes }
            buckets.push(current)
          }
          runningBytes += byteLen(line) + 1
        }

        // If zero Secretary section headings matched, label as generic Input instead of mislabeling as L2c Workspace.
        if (!anyMatchedHeading && buckets.length === 1) {
          buckets[0].layer = 'json'
        }

        const totalModelInputBytes = Math.max(byteLen(modelInput), 1)
        const effectiveCacheCutoff =
          hasExactCacheCutoff
            ? cachePrefixBytes
            : cachedRatio > 0
              ? Math.max(0, Math.round((instBytes + totalModelInputBytes) * cachedRatio) - instBytes)
              : 0

        buckets.forEach((b, idx) => {
          const text = b.lines.join('\n').trim()
          if (!text) return
          const bytes = byteLen(text)
          const isCached = effectiveCacheCutoff > 0 && b.startByte < effectiveCacheCutoff
          const warning =
            b.layer === 'vector' && text.includes('这几组没来得及看')
              ? '部分候选分组因预算上限未装入'
              : undefined
          rawSections.push({
            id: `${b.layer}-${idx}`,
            layer: b.layer,
            cached: isCached,
            cacheEstimated: !hasExactCacheCutoff && isCached,
            bytes,
            chars: text.length,
            text,
            summaryTags: summarizeLayerContents(b.layer, text),
            warning,
          })
        })
      }
    }
  }

  // Optional runtime layer showing multi-turn tool findings injected during the reasoning loop.
  if (toolTraces.length > 0) {
    let localCount = 0
    let externalCount = 0
    let subagentCount = 0
    const lines = toolTraces.map((tr) => {
      const round = Math.max(tr.round || 1, 1)
      const kindMeta = toolKindInfo(tr.tool)
      if (kindMeta.kind === 'subagent') subagentCount++
      else if (kindMeta.kind === 'external') externalCount++
      else localCount++
      const role = traceRoleLabel(tr.role) || '团队'
      const action = toolActionLabel(tr.tool)
      const q = tr.query ? ` 「${tr.query}」` : ''
      const res = tr.error ? formatToolErrorText(tr) : tr.summary || (tr.count ? `命中 ${tr.count} 条` : '已完成')
      const ms = tr.durationMs ? ` (${formatDurationMs(tr.durationMs)})` : ''
      const head = `第 ${round} 轮 · [${kindMeta.shortBadge} · ${role}] ${action}${q} → ${res}${ms}`
      const reason = tr.reason?.trim()
      if (reason) return `${head}\n   原因备注：${reason}`
      if (tr.summary === '跳过重复查询') return head
      return `${head}\n   原因备注：（未填写）`
    })
    const toolText = lines.join('\n')
    const maxRound = toolTraces.reduce((m, t) => Math.max(m, t.round || 1), 1)
    const errCount = toolTraces.filter((t) => Boolean(t.error)).length
    const summaryTags: string[] = [`${maxRound} 轮查证`]
    const kindParts: string[] = []
    if (localCount > 0) kindParts.push(externalCount === 0 && subagentCount === 0 ? `${localCount} 次本地查库（无独立模型）` : `${localCount} 次本地查库`)
    if (externalCount > 0) kindParts.push(localCount === 0 && subagentCount === 0 ? `${externalCount} 次外部工具（无独立模型）` : `${externalCount} 次外部工具`)
    if (subagentCount > 0) kindParts.push(localCount === 0 && externalCount === 0 ? `${subagentCount} 次 AI 子助手（独立模型）` : `${subagentCount} 次 AI 子助手`)
    if (kindParts.length > 0) summaryTags.push(kindParts.join(' + '))
    rawSections.push({
      id: 'tools-runtime',
      layer: 'tools',
      cached: false,
      cacheEstimated: false,
      bytes: byteLen(toolText),
      chars: toolText.length,
      text: toolText,
      summaryTags,
      warning: errCount > 0 ? `${errCount} 步工具调用报错` : undefined,
    })
  }

  const totalBytes = rawSections.reduce((sum, s) => sum + s.bytes, 0)
  const promptBytes = rawSections
    .filter((s) => s.layer !== 'tools')
    .reduce((sum, s) => sum + s.bytes, 0)

  return rawSections.map((s) => {
    const meta = LAYER_META[s.layer]
    const pct = totalBytes > 0 ? Math.max(1, Math.round((s.bytes * 100) / totalBytes)) : 0
    const estTokens =
      s.layer === 'tools'
        ? Math.max(1, Math.round(s.bytes / 3.2))
        : totalInputTok > 0 && promptBytes > 0
          ? Math.max(1, Math.round((s.bytes / promptBytes) * totalInputTok))
          : Math.max(1, Math.round(s.bytes / 3.2))
    return {
      id: s.id,
      layer: s.layer,
      tierTag: meta.tierTag,
      label: meta.label,
      shortLabel: meta.shortLabel,
      note: meta.note,
      cached: s.cached,
      cacheEstimated: s.cacheEstimated,
      bytes: s.bytes,
      chars: s.chars,
      estTokens,
      pct,
      summaryTags: s.summaryTags,
      warning: s.warning,
      text: s.text,
    }
  })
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
