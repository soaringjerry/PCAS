import { useEffect, useMemo, useState } from 'react'
import { Link, useNavigate } from 'react-router'
import {
  AlertTriangle,
  ArrowLeft,
  CheckCheck,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  RotateCw,
  Search,
  Undo2,
  X,
} from 'lucide-react'
import { civilDate, clockTime, formatCivil, formatShortWhen } from '../../domain/time'
import {
  formatCost,
  formatDurationMs,
  functionLabel,
  isEventDeferred,
  isEventOverflow,
  isEventProblem,
  shiftCivilDate,
  type ActivityEvent,
} from '../../domain/observe'
import {
  buildHourlyBackgroundBands,
  buildObserveStories,
  buildOrderStories,
  countBackgroundWork,
  periodOfTimestamp,
  type DayPeriod,
  type HourlyBackgroundBand,
  type ObserveStoryItem,
} from '../../domain/observeStory'
import { useStore } from '../../store/context'
import { useDayActivity, useRecentOrders, useTidyDecisions } from '../../store/observe'
import { useShell } from '../../store/shell'
import { useToast } from '../../store/toast'
import { Button, Empty, Sheet, Spinner } from '../ui'
import { ObserveActivityTab } from './ObserveActivityTab'
import { ObserveTidyTab } from './ObserveTidyTab'

export type TodaySubView = 'timeline' | 'orders' | 'tidy'

export interface TraceSiblingRef {
  id: string
  title: string
  usageId?: string | null
  callId?: string | null
  story?: ObserveStoryItem
}

export interface TraceNavState {
  story?: ObserveStoryItem
  siblings?: TraceSiblingRef[]
  backTo?: string
  initialTab?: 'prompt' | 'evidence' | 'raw' | 'json'
}

const ORDER_STATUS_OPTIONS = [
  { key: '', label: '全部状态' },
  { key: 'working', label: '进行中' },
  { key: 'delivered', label: '已完成' },
  { key: 'failed', label: '异常' },
  { key: 'undone', label: '已撤销' },
]

const PERIOD_ORDER: DayPeriod[] = ['晚上', '下午', '上午', '凌晨']

type TimelineEntry =
  | { kind: 'story'; id: string; sortAt: number; period: DayPeriod; story: ObserveStoryItem }
  | { kind: 'band'; id: string; sortAt: number; period: DayPeriod; band: HourlyBackgroundBand }

function traceUrlFor(usageId?: string | null, callId?: string | null, from?: string): string {
  const qs = new URLSearchParams()
  if (callId) qs.set('call', callId)
  if (from) qs.set('from', from)
  if (usageId) {
    const q = qs.toString()
    return `/observe/trace/${encodeURIComponent(usageId)}${q ? `?${q}` : ''}`
  }
  const q = qs.toString()
  return `/observe/trace${q ? `?${q}` : ''}`
}

function storySecondaryLine(item: ObserveStoryItem): string {
  const parts: string[] = []
  if (item.order) {
    const roles = [...new Set(item.order.hops.map((h) => h.role?.name).filter(Boolean))]
    if (roles.length > 0) parts.push(roles.join(' → '))
    const toolCalls = item.order.hops.reduce((sum, h) => sum + (h.toolCalls ?? 0), 0)
    const maxRounds = item.order.hops.reduce((m, h) => Math.max(m, h.toolRounds ?? 0), 0)
    if (toolCalls > 0) parts.push(`查证 ${maxRounds || 1} 轮·${toolCalls} 步`)
  } else if (item.subtitle && item.kind !== 'turn') {
    parts.push(item.subtitle)
  } else if (item.events[0]?.evidence.model) {
    parts.push(item.events[0].evidence.model)
  }
  if (item.durationMs) parts.push(formatDurationMs(item.durationMs))
  if (item.cacheHitPct > 0) parts.push(`缓存命中 ${Math.round(item.cacheHitPct)}%`)
  if (item.cacheSavings > 0.0001) parts.push(`省 ${formatCost(item.cacheSavings)}`)
  if (item.hasIssue && item.subtitle && !parts.includes(item.subtitle)) {
    parts.push(item.subtitle)
  }
  return parts.join(' · ')
}

export function ObserveTodayView({
  date,
  subView,
  rawMode,
  issuesOnly = false,
  hourFilter,
  tracedExecId,
  onDateChange,
  onSubViewChange,
  onRawModeChange,
  onOpenIssues,
  onHourFilterChange,
  onTraceExecChange,
  onOpenHealth,
}: {
  date: string
  subView: TodaySubView
  rawMode: boolean
  issuesOnly?: boolean
  hourFilter: number | null
  tracedExecId: string
  onDateChange: (nextDate: string) => void
  onSubViewChange: (next: TodaySubView) => void
  onRawModeChange: (raw: boolean) => void
  onOpenIssues: () => void
  onHourFilterChange: (hour: number | null) => void
  onTraceExecChange: (execId: string | null) => void
  onOpenHealth: () => void
}) {
  const { state, dispatch, undo } = useStore()
  const { roster, openPlaybook } = useShell()
  const toast = useToast()
  const navigate = useNavigate()
  const tz = state.settings.timezone ?? 'UTC'
  const today = civilDate(0, tz)
  const yesterday = civilDate(-1, tz)

  const day = useDayActivity(date, true)
  const orders = useRecentOrders(true, state.revision)
  const tidy = useTidyDecisions('all', true)

  const [expandedHours, setExpandedHours] = useState<Record<number, boolean>>({})
  const [orderSearch, setOrderSearch] = useState('')
  const [orderStatus, setOrderStatus] = useState('')
  const [orderRole, setOrderRole] = useState('')
  const [busyJobId, setBusyJobId] = useState<string | null>(null)
  const [batchBusy, setBatchBusy] = useState<'retry' | 'dismiss' | null>(null)
  const [undoingId, setUndoingId] = useState<string | null>(null)

  const showingRaw = rawMode || Boolean(tracedExecId) || hourFilter !== null
  const showDateBar = subView === 'timeline' || showingRaw
  const effectiveTz = day.data?.timezone || tz

  // Step between days with Left/Right arrow keys when viewing daily timeline.
  useEffect(() => {
    if (!showDateBar) return
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return
      const el = e.target as HTMLElement | null
      if (!el || ['INPUT', 'TEXTAREA', 'SELECT', 'BUTTON'].includes(el.tagName) || el.isContentEditable) return
      if (e.key === 'ArrowLeft') {
        e.preventDefault()
        onDateChange(shiftCivilDate(date, -1))
      } else if (e.key === 'ArrowRight' && date < today) {
        e.preventDefault()
        onDateChange(shiftCivilDate(date, 1))
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [date, onDateChange, showDateBar, today])

  const events = useMemo(() => (Array.isArray(day.data?.events) ? day.data.events : []), [day.data])
  const orderList = useMemo(() => (Array.isArray(orders.data) ? orders.data : []), [orders.data])
  const failedJobs = useMemo(
    () => (date === today ? state.jobs.filter((j) => j.status === 'failed') : []),
    [date, state.jobs, today],
  )

  const counts = useMemo(() => {
    if (day.data?.summary) {
      return {
        failures: day.data.summary.failures,
        deferrals: day.data.summary.deferrals,
        overflows: day.data.summary.overflows,
      }
    }
    let failures = 0
    let deferrals = 0
    let overflows = 0
    for (const e of events) {
      if (isEventProblem(e)) failures++
      if (isEventDeferred(e)) deferrals++
      if (isEventOverflow(e)) overflows++
    }
    return { failures, deferrals, overflows }
  }, [day.data, events])

  const dayStories = useMemo(
    () =>
      buildObserveStories({
        date,
        today,
        timezone: effectiveTz,
        events,
        orders: orderList,
        tidyItems: tidy.items ?? [],
        jobs: state.jobs,
      }),
    [date, effectiveTz, events, orderList, state.jobs, tidy.items, today],
  )

  const hourlyBands = useMemo(
    () => buildHourlyBackgroundBands({ day: day.data, events, timezone: effectiveTz }),
    [day.data, effectiveTz, events],
  )

  const bgWorkCount = useMemo(() => countBackgroundWork(day.data, events), [day.data, events])

  // User-facing turns/orders + tidy decisions + real failures (excluding background_batch & failed_job which have dedicated surfaces).
  const directTimelineStories = useMemo(
    () => dayStories.filter((s) => s.kind !== 'background_batch' && s.kind !== 'failed_job'),
    [dayStories],
  )

  const userWorkCount = useMemo(
    () => directTimelineStories.filter((s) => s.kind === 'turn' || s.kind === 'deputy').length,
    [directTimelineStories],
  )

  // Group timeline stories + hourly rhythm bands into chronological day periods.
  const periodGroups = useMemo(() => {
    const entries: TimelineEntry[] = []
    for (const s of directTimelineStories) {
      const ts = Date.parse(s.at)
      entries.push({
        kind: 'story',
        id: s.id,
        sortAt: Number.isFinite(ts) ? ts : 0,
        period: periodOfTimestamp(s.at, effectiveTz),
        story: s,
      })
    }
    for (const b of hourlyBands) {
      entries.push({
        kind: 'band',
        id: `hour:${b.hour}`,
        sortAt: b.sortAt,
        period: b.period,
        band: b,
      })
    }
    entries.sort((a, b) => b.sortAt - a.sortAt)
    const grouped = new Map<DayPeriod, TimelineEntry[]>()
    for (const entry of entries) {
      const list = grouped.get(entry.period)
      if (list) list.push(entry)
      else grouped.set(entry.period, [entry])
    }
    return PERIOD_ORDER.filter((p) => (grouped.get(p)?.length ?? 0) > 0).map((period) => ({
      period,
      entries: grouped.get(period)!,
    }))
  }, [directTimelineStories, effectiveTz, hourlyBands])

  // Cross-day delegations list.
  const allOrderStories = useMemo(() => {
    const fromOrders = buildOrderStories(orderList)
    const seenIds = new Set(fromOrders.map((s) => s.id))
    const extraDayTurns = dayStories.filter((s) => s.category === 'user' && !seenIds.has(s.id))
    return [...fromOrders, ...extraDayTurns].sort((a, b) => Date.parse(b.at) - Date.parse(a.at))
  }, [dayStories, orderList])

  const visibleOrders = useMemo(() => {
    const q = orderSearch.trim().toLowerCase()
    return allOrderStories.filter((s) => {
      if (orderStatus) {
        const st = s.order?.status ?? (s.hasIssue ? 'failed' : 'delivered')
        if (orderStatus === 'working') {
          if (!['working', 'queued', 'dispatching', 'reviewing'].includes(st)) return false
        } else if (st !== orderStatus) {
          return false
        }
      }
      if (orderRole && s.order) {
        const hasRole =
          s.order.roles.some((r) => r.key === orderRole) ||
          s.order.hops.some((h) => h.role?.key === orderRole)
        if (!hasRole) return false
      }
      if (q) {
        const hay = `${s.title} ${s.subtitle} ${s.order?.orderCode ?? ''} ${s.verdictLabel}`.toLowerCase()
        if (!hay.includes(q)) return false
      }
      return true
    })
  }, [allOrderStories, orderRole, orderSearch, orderStatus])

  const tidyBadgeCount = Math.max(0, (tidy.counts?.drop ?? 0) - (tidy.counts?.undone ?? 0))

  const currentBackUrl = useMemo(() => {
    const qs = new URLSearchParams()
    if (subView === 'orders') qs.set('view', 'orders')
    else if (subView === 'tidy') qs.set('view', 'tidy')
    else if (date !== today) qs.set('date', date)
    const s = qs.toString()
    return `/observe${s ? `?${s}` : ''}`
  }, [date, subView, today])

  const openStoryTrace = (story: ObserveStoryItem, list: ObserveStoryItem[]) => {
    const siblings: TraceSiblingRef[] = list
      .filter((s) => s.primaryUsageId || s.primaryCallId || s.kind === 'turn' || s.kind === 'deputy' || s.kind === 'event')
      .map((s) => ({
        id: s.id,
        title: s.title,
        usageId: s.primaryUsageId,
        callId: s.primaryCallId,
        story: s,
      }))
    const navState: TraceNavState = {
      story,
      siblings,
      backTo: currentBackUrl,
    }
    navigate(traceUrlFor(story.primaryUsageId, story.primaryCallId, currentBackUrl), { state: navState })
  }

  const openBandCallTrace = (ev: ActivityEvent, band: HourlyBackgroundBand) => {
    const usageId = ev.evidence.usageId ?? (ev.kind === 'usage' ? ev.eventId : null)
    const callId = ev.kind === 'call' ? ev.eventId : null
    const siblings: TraceSiblingRef[] = band.events
      .filter((e) => e.kind === 'call' || Boolean(e.evidence.usageId))
      .slice(0, 20)
      .map((e) => ({
        id: `${e.kind}:${e.eventId}`,
        title: `${functionLabel(e.function)}${e.summary && e.summary !== e.function ? ` · ${e.summary}` : ''}`,
        usageId: e.evidence.usageId ?? (e.kind === 'usage' ? e.eventId : null),
        callId: e.kind === 'call' ? e.eventId : null,
      }))
    const navState: TraceNavState = {
      siblings,
      backTo: currentBackUrl,
      initialTab: 'prompt',
    }
    navigate(traceUrlFor(usageId, callId, currentBackUrl), { state: navState })
  }

  const reloadAll = () => {
    day.reload()
    orders.reload()
    tidy.reload()
  }

  const handleRetryJob = async (jobId: string) => {
    setBusyJobId(jobId)
    const ok = await dispatch({ type: 'retryJob', id: jobId })
    setBusyJobId(null)
    if (ok) {
      toast.show('已重新排队执行该后台任务')
      reloadAll()
    }
  }

  const handleDismissJob = async (jobId: string) => {
    setBusyJobId(jobId)
    const ok = await dispatch({ type: 'dismissJob', id: jobId })
    setBusyJobId(null)
    if (ok) {
      toast.show('已忽略该条报错，原资料保持完好')
      reloadAll()
    }
  }

  const handleRetryAllFailed = async () => {
    setBatchBusy('retry')
    for (const j of failedJobs) {
      await dispatch({ type: 'retryJob', id: j.id })
    }
    setBatchBusy(null)
    toast.show(`已将 ${failedJobs.length} 项失败任务重新排队`)
    reloadAll()
  }

  const handleDismissAllFailed = async () => {
    setBatchBusy('dismiss')
    let cleared = 0
    for (const j of failedJobs) {
      if (await dispatch({ type: 'dismissJob', id: j.id })) cleared++
    }
    setBatchBusy(null)
    if (cleared > 0) toast.show(`已忽略 ${cleared} 项报错，所有原资料保持完好`)
    reloadAll()
  }

  const handleUndo = async (actionId: string, message: string) => {
    setUndoingId(actionId)
    const ok = await undo(actionId)
    setUndoingId(null)
    if (ok) {
      toast.show(message)
      reloadAll()
    }
  }

  const dailyCost = day.data?.cost
  const settledCost = dailyCost?.settled ?? 0
  const cacheSavings = dailyCost?.cacheSavings ?? 0
  const heldReservations = dailyCost?.heldReservations ?? 0
  const dayLabelPrefix = date === today ? '今天' : date === yesterday ? '昨天' : formatCivil(date, tz)

  return (
    <div className={showingRaw ? 'obs-raw-shell stack' : 'obs-today-col stack'}>
      {/* Date bar: visible ONLY on daily views (hidden on cross-day Orders / Tidy) */}
      {showDateBar && (
        <div className="obs-date-bar">
          <div className="obs-date-stepper">
            <Button
              size="sm"
              variant="quiet"
              aria-label="前一天"
              icon={<ChevronLeft size={16} />}
              onClick={() => onDateChange(shiftCivilDate(date, -1))}
            />
            <label className="obs-date-picker-label">
              <span className="obs-date-display">{formatCivil(date, tz)}</span>
              <input
                type="date"
                className="obs-date-native"
                aria-label="选择观察日期"
                value={date}
                max={today}
                onChange={(e) => {
                  if (e.target.value) onDateChange(e.target.value)
                }}
              />
            </label>
            <Button
              size="sm"
              variant="quiet"
              aria-label="后一天"
              disabled={date >= today}
              icon={<ChevronRight size={16} />}
              onClick={() => onDateChange(shiftCivilDate(date, 1))}
            />
          </div>

          <div className="obs-date-quick">
            <button
              type="button"
              className={`obs-text-btn${date === yesterday ? ' active' : ''}`}
              onClick={() => onDateChange(yesterday)}
            >
              昨天
            </button>
            <button
              type="button"
              className={`obs-text-btn${date === today ? ' active' : ''}`}
              onClick={() => onDateChange(today)}
            >
              今天
            </button>
            <Button
              size="sm"
              variant="quiet"
              aria-label={day.phase === 'loading' ? '刷新中' : '刷新'}
              disabled={day.phase === 'loading'}
              icon={<RotateCw size={14} className={day.phase === 'loading' ? 'obs-spin' : undefined} />}
              onClick={reloadAll}
            />
          </div>
        </div>
      )}

      {/* Raw Event Table Drill-Down Mode */}
      {showingRaw ? (
        <div className="stack">
          <div className="obs-raw-return-bar">
            <button
              type="button"
              className="obs-back-link"
              onClick={() => onRawModeChange(false)}
            >
              <ArrowLeft size={15} />
              <span>返回{dayLabelPrefix}时间轴</span>
            </button>
            <span className="obs-meta-text">
              {hourFilter !== null
                ? `已筛选 ${String(hourFilter).padStart(2, '0')}:00 时段`
                : issuesOnly
                  ? '已筛选当日异常与让行记录'
                  : '底层原始事件流水'}
            </span>
          </div>
          <ObserveActivityTab
            date={date}
            hour={hourFilter}
            initialOnlyIssues={issuesOnly}
            tracedExecId={tracedExecId}
            onDateChange={onDateChange}
            onClearHour={() => onHourFilterChange(null)}
            onTraceExecChange={(execId) => onTraceExecChange(execId)}
            hideDateToolbar
          />
        </div>
      ) : (
        <>
          {/* Hero One-Sentence Pulse (replaces redundant 4-tile KPI grid on Timeline) */}
          {subView === 'timeline' && (
            <section className="obs-hero-pulse" aria-label="当日概览">
              {day.phase === 'loading' && !day.data ? (
                <p className="row obs-meta-text">
                  <Spinner /> 正在读取 {date} 的系统动态…
                </p>
              ) : day.phase === 'failed' ? (
                <div className="obs-problem" role="alert">
                  <span>{day.problem}</span>
                  <Button size="sm" onClick={reloadAll}>
                    重试
                  </Button>
                </div>
              ) : (
                <>
                  <p className="obs-hero-sentence">
                    {dayLabelPrefix}帮你办了 <strong>{userWorkCount}</strong> 件事，后台自动整理了{' '}
                    <strong>{bgWorkCount.toLocaleString('zh-CN')}</strong> 次，花了{' '}
                    <strong className="obs-mono">{formatCost(settledCost)}</strong>
                    {cacheSavings > 0.0001 && (
                      <span className="obs-hero-saved">
                        （缓存省 <span className="obs-mono">{formatCost(cacheSavings)}</span>）
                      </span>
                    )}
                    。
                  </p>
                  <div className="obs-hero-status-row">
                    {failedJobs.length > 0 && (
                      <button type="button" className="obs-status-btn danger" onClick={onOpenHealth}>
                        <span className="obs-dot danger" aria-hidden="true" />
                        <span>{failedJobs.length} 项后台任务待处理</span>
                        <ChevronRight size={14} />
                      </button>
                    )}
                    {counts.failures > 0 && (
                      <button type="button" className="obs-status-btn warn" onClick={onOpenIssues}>
                        <span className="obs-dot warn" aria-hidden="true" />
                        <span>当日 {counts.failures} 次异常记录</span>
                        <ChevronRight size={14} />
                      </button>
                    )}
                    {failedJobs.length === 0 && counts.failures === 0 && (
                      <span className="obs-status-inline">
                        <span className="obs-dot ok" aria-hidden="true" />
                        <span>
                          {counts.deferrals > 0
                            ? `一切正常 · ${counts.deferrals} 次正常排队让行`
                            : '一切正常'}
                        </span>
                      </span>
                    )}
                    {heldReservations > 0 && (
                      <span className="obs-meta-text">· 预留未结算 {formatCost(heldReservations)}</span>
                    )}
                    {day.data?.cost?.unknownCostInvocations ? (
                      <span className="obs-meta-text">· {day.data.cost.unknownCostInvocations} 次花费未知</span>
                    ) : null}
                  </div>
                </>
              )}
            </section>
          )}

          {/* Actionable Failed Jobs Banner (never hidden, inline Retry + Dismiss) */}
          {subView === 'timeline' && failedJobs.length > 0 && (
            <section className="obs-alert-banner" role="alert" aria-label="后台失败任务提醒">
              <div className="obs-alert-banner-head">
                <div className="row" style={{ gap: 8 }}>
                  <AlertTriangle size={16} />
                  <strong>后台有 {failedJobs.length} 项任务卡住了</strong>
                </div>
                {failedJobs.length > 1 && (
                  <div className="row" style={{ gap: 8 }}>
                    <Button
                      size="sm"
                      disabled={batchBusy !== null || busyJobId !== null}
                      icon={<RotateCw size={13} className={batchBusy === 'retry' ? 'obs-spin' : undefined} />}
                      onClick={() => void handleRetryAllFailed()}
                    >
                      {batchBusy === 'retry' ? '重试中…' : '全部重试'}
                    </Button>
                    <Button
                      size="sm"
                      variant="quiet"
                      disabled={batchBusy !== null || busyJobId !== null}
                      icon={<CheckCheck size={13} />}
                      onClick={() => void handleDismissAllFailed()}
                    >
                      全部忽略
                    </Button>
                  </div>
                )}
              </div>
              <div className="obs-alert-list">
                {failedJobs.map((job) => (
                  <div key={job.id} className="obs-alert-row">
                    <div className="grow" style={{ minWidth: 0 }}>
                      <div className="obs-alert-title">{job.title}</div>
                      <div className="obs-alert-sub">
                        {job.detail}
                        {job.recovery ? ` · ${job.recovery}` : ''}
                      </div>
                    </div>
                    <div className="row" style={{ gap: 8, flexShrink: 0 }}>
                      <Button
                        size="sm"
                        variant="primary"
                        disabled={busyJobId === job.id || batchBusy !== null}
                        icon={<RotateCw size={13} />}
                        onClick={() => void handleRetryJob(job.id)}
                      >
                        {busyJobId === job.id ? '重试中…' : '重新运行'}
                      </Button>
                      <Button
                        size="sm"
                        variant="quiet"
                        disabled={busyJobId === job.id || batchBusy !== null}
                        icon={<X size={13} />}
                        onClick={() => void handleDismissJob(job.id)}
                      >
                        忽略报错
                      </Button>
                    </div>
                  </div>
                ))}
              </div>
            </section>
          )}

          {/* Single Clean 3-Choice Sub-Switcher */}
          <div className="obs-sub-tabs" role="tablist" aria-label="动态视角切换">
            <button
              type="button"
              role="tab"
              aria-selected={subView === 'timeline'}
              className={`obs-sub-tab${subView === 'timeline' ? ' active' : ''}`}
              onClick={() => onSubViewChange('timeline')}
            >
              {date === today ? '今天时间轴' : '当日时间轴'}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={subView === 'orders'}
              className={`obs-sub-tab${subView === 'orders' ? ' active' : ''}`}
              onClick={() => onSubViewChange('orders')}
            >
              全部交办
              {allOrderStories.length > 0 && <span className="obs-sub-count">{allOrderStories.length}</span>}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={subView === 'tidy'}
              className={`obs-sub-tab${subView === 'tidy' ? ' active' : ''}`}
              onClick={() => onSubViewChange('tidy')}
            >
              自动收拾
              {tidyBadgeCount > 0 && <span className="obs-sub-count">{tidyBadgeCount}</span>}
            </button>
          </div>

          {/* SUBVIEW 1: Single-Column Daily Timeline + Hourly Background Rhythm Bands */}
          {subView === 'timeline' && day.data && (
            <div className="obs-timeline-root" role="region" aria-label="当日动态时间轴">
              {periodGroups.length === 0 ? (
                <Sheet pad>
                  <Empty>{date} 这一天系统安安静静，没有产生对话交办或后台变动。</Empty>
                </Sheet>
              ) : (
                periodGroups.map(({ period, entries }) => (
                  <section key={period} className="obs-period-group" aria-label={`${period}动态`}>
                    <h2 className="obs-period-heading">{period}</h2>
                    <div className="obs-feed-list">
                      {entries.map((entry) => {
                        if (entry.kind === 'band') {
                          const b = entry.band
                          const expanded = Boolean(expandedHours[b.hour])
                          const topSummary = b.topFunctions
                            .slice(0, 3)
                            .map((f) => `${f.label} ${f.count}`)
                            .join(' · ')
                          const inspectableCalls = b.events
                            .filter((e) => e.kind === 'call' || Boolean(e.evidence.usageId))
                            .slice(0, 6)
                          return (
                            <div key={entry.id} className={`obs-rhythm-band${expanded ? ' expanded' : ''}`}>
                              <button
                                type="button"
                                className="obs-rhythm-row"
                                aria-expanded={expanded}
                                onClick={() =>
                                  setExpandedHours((cur) => ({ ...cur, [b.hour]: !cur[b.hour] }))
                                }
                              >
                                <span className="obs-row-time obs-mono">{b.clockLabel}</span>
                                <span className="obs-rhythm-bars" aria-hidden="true">
                                  <i style={{ height: `${Math.min(100, Math.max(25, b.workCount * 3))}%` }} />
                                  <i style={{ height: `${Math.min(100, Math.max(35, b.workCount * 5))}%` }} />
                                </span>
                                <span className="obs-rhythm-summary">
                                  <span className="obs-rhythm-tag">后台</span>
                                  <span>{topSummary || `自动整理 ${b.workCount} 次`}</span>
                                  {b.failures > 0 && (
                                    <span className="obs-inline-status danger">
                                      · <span className="obs-dot danger" /> {b.failures} 异常
                                    </span>
                                  )}
                                  {b.failures === 0 && b.deferrals > 0 && (
                                    <span className="obs-inline-status warn">
                                      · {b.deferrals} 让行
                                    </span>
                                  )}
                                </span>
                                <span className="obs-row-right">
                                  {b.cost > 0 && <span className="obs-row-cost obs-mono">{formatCost(b.cost)}</span>}
                                  <ChevronDown
                                    size={15}
                                    className={`obs-chevron${expanded ? ' open' : ''}`}
                                    aria-hidden="true"
                                  />
                                </span>
                              </button>

                              {expanded && (
                                <div className="obs-rhythm-detail">
                                  <div className="obs-rhythm-breakdown">
                                    {b.topFunctions.map((fn) => (
                                      <span key={fn.label} className="obs-rhythm-fn">
                                        {fn.label} <strong>{fn.count}</strong>
                                        {fn.cost > 0 ? ` (${formatCost(fn.cost)})` : ''}
                                      </span>
                                    ))}
                                    {b.cacheSavings > 0.0001 && (
                                      <span className="obs-rhythm-fn saved">
                                        缓存省 {formatCost(b.cacheSavings)}
                                      </span>
                                    )}
                                  </div>

                                  {inspectableCalls.length > 0 && (
                                    <div className="obs-rhythm-calls">
                                      {inspectableCalls.map((ev) => (
                                        <button
                                          key={`${ev.kind}:${ev.eventId}`}
                                          type="button"
                                          className="obs-rhythm-call-btn"
                                          onClick={() => openBandCallTrace(ev, b)}
                                        >
                                          <span className="obs-mono obs-meta-text">{clockTime(ev.at, effectiveTz)}</span>
                                          <span className="obs-rhythm-call-name">
                                            {functionLabel(ev.function)}
                                            {ev.evidence.model ? ` · ${ev.evidence.model}` : ''}
                                          </span>
                                          {isEventProblem(ev) && <span className="obs-dot danger" />}
                                          {ev.costKnown && ev.cost ? (
                                            <span className="obs-mono obs-meta-text">{formatCost(ev.cost)}</span>
                                          ) : null}
                                          <ChevronRight size={14} className="muted" />
                                        </button>
                                      ))}
                                    </div>
                                  )}

                                  <div className="obs-rhythm-foot">
                                    <button
                                      type="button"
                                      className="obs-text-link"
                                      onClick={() => onHourFilterChange(b.hour)}
                                    >
                                      查看 {b.clockLabel} 原始明细 ›
                                    </button>
                                  </div>
                                </div>
                              )}
                            </div>
                          )
                        }

                        const s = entry.story
                        if (s.kind === 'tidy_decision') {
                          return (
                            <div key={entry.id} className="obs-feed-row obs-tidy-inline-row">
                              <span className="obs-row-time obs-mono">{clockTime(s.at, effectiveTz)}</span>
                              <div className="obs-row-main">
                                <div className="obs-row-title">{s.title}</div>
                                <div className="obs-row-meta">
                                  <span>{s.verdictLabel}</span>
                                  <span>·</span>
                                  <span>{s.subtitle}</span>
                                </div>
                              </div>
                              <div className="obs-row-right">
                                {s.undoActionId && (
                                  <Button
                                    size="sm"
                                    variant="quiet"
                                    disabled={undoingId === s.undoActionId}
                                    icon={<Undo2 size={13} />}
                                    onClick={() => void handleUndo(s.undoActionId!, '已放回原状态')}
                                  >
                                    放回去
                                  </Button>
                                )}
                                <Link className="obs-text-link" to="/observe?view=tidy">
                                  查看
                                </Link>
                              </div>
                            </div>
                          )
                        }

                        const metaLine = storySecondaryLine(s)
                        const isWorking = s.verdictTone === 'accent'
                        return (
                          <button
                            key={entry.id}
                            type="button"
                            className={`obs-feed-row obs-feed-btn${s.hasIssue ? ' is-issue' : ''}`}
                            onClick={() => openStoryTrace(s, directTimelineStories)}
                          >
                            <span className="obs-row-time obs-mono">{clockTime(s.at, effectiveTz)}</span>
                            <div className="obs-row-main">
                              <div className="obs-row-title-line">
                                {s.hasIssue && <span className="obs-dot danger" aria-label="异常" />}
                                {!s.hasIssue && isWorking && <span className="obs-dot accent" aria-label="进行中" />}
                                <span className="obs-row-title">{s.title}</span>
                              </div>
                              {metaLine && <div className="obs-row-meta">{metaLine}</div>}
                            </div>
                            <span className="obs-row-right">
                              {s.costKnown && s.cost !== null && s.cost > 0 && (
                                <span className="obs-row-cost obs-mono">{formatCost(s.cost)}</span>
                              )}
                              {!s.costKnown && s.kind === 'turn' && (
                                <span className="obs-meta-text">花费未知</span>
                              )}
                              <ChevronRight size={16} className="obs-row-arrow" aria-hidden="true" />
                            </span>
                          </button>
                        )
                      })}
                    </div>
                  </section>
                ))
              )}

              {(day.data.omittedEvents ?? 0) > 0 && (
                <div className="obs-load-more-row">
                  <Button size="sm" variant="quiet" disabled={day.more === 'loading'} onClick={day.loadMore}>
                    {day.more === 'loading'
                      ? '正在加载…'
                      : `加载更多当日记录（还有 ${day.data.omittedEvents} 条）`}
                  </Button>
                </div>
              )}

              {/* Subtle Geek Footer Entry to Raw Event Table */}
              <div className="obs-timeline-footer">
                <span className="obs-meta-text">
                  当日底层共 {(day.data.eventCount ?? events.length).toLocaleString('zh-CN')} 条事件
                  {(day.data.gaps?.length ?? 0) > 0 ? ` · ${day.data.gaps.length} 条关联缺口说明` : ''}
                </span>
                <button
                  type="button"
                  className="obs-text-link"
                  onClick={() => onRawModeChange(true)}
                >
                  查看原始事件表 ›
                </button>
              </div>
            </div>
          )}

          {/* SUBVIEW 2: Cross-Day All Delegations */}
          {subView === 'orders' && (
            <div className="obs-orders-root stack" role="region" aria-label="全部交办记录">
              <div className="obs-orders-filterbar">
                <label className="search grow">
                  <Search size={15} />
                  <input
                    type="search"
                    placeholder="搜索交办标题、编号或回答摘要…"
                    aria-label="筛选交办记录"
                    value={orderSearch}
                    onChange={(e) => setOrderSearch(e.target.value)}
                  />
                  {orderSearch && (
                    <button
                      type="button"
                      className="obs-clear-btn"
                      aria-label="清空搜索"
                      onClick={() => setOrderSearch('')}
                    >
                      <X size={13} />
                    </button>
                  )}
                </label>
                <select
                  aria-label="按交办状态筛选"
                  className="input obs-compact-select"
                  value={orderStatus}
                  onChange={(e) => setOrderStatus(e.target.value)}
                >
                  {ORDER_STATUS_OPTIONS.map((opt) => (
                    <option key={opt.key || 'all'} value={opt.key}>
                      {opt.label}
                    </option>
                  ))}
                </select>
                {roster && (
                  <select
                    aria-label="按团队角色筛选"
                    className="input obs-compact-select"
                    value={orderRole}
                    onChange={(e) => setOrderRole(e.target.value)}
                  >
                    <option value="">全部团队成员</option>
                    {roster.core.map((r) => (
                      <option key={r.key} value={r.key}>
                        {r.name} · {r.title}
                      </option>
                    ))}
                    {roster.shopkeepers.map((r) => (
                      <option key={r.key} value={r.key}>
                        {r.name}
                      </option>
                    ))}
                  </select>
                )}
                <button
                  type="button"
                  className="obs-text-link"
                  onClick={() => openPlaybook('secretary')}
                >
                  团队说明书
                </button>
              </div>

              {orders.phase === 'loading' && visibleOrders.length === 0 ? (
                <Sheet pad>
                  <p className="row obs-meta-text">
                    <Spinner /> 正在加载近期交办记录…
                  </p>
                </Sheet>
              ) : visibleOrders.length === 0 ? (
                <Sheet pad>
                  <Empty>
                    {allOrderStories.length === 0
                      ? '暂无交办记录。在首页向阿序交代一句话，每笔交办与 Prompt 组装都会出现在这里。'
                      : '当前筛选条件下没有匹配的交办记录。'}
                  </Empty>
                </Sheet>
              ) : (
                <div className="obs-feed-list">
                  {visibleOrders.map((s) => {
                    const meta = storySecondaryLine(s)
                    return (
                      <button
                        key={s.id}
                        type="button"
                        className={`obs-feed-row obs-feed-btn${s.hasIssue ? ' is-issue' : ''}`}
                        onClick={() => openStoryTrace(s, visibleOrders)}
                      >
                        <span className="obs-row-time obs-row-when">{formatShortWhen(s.at, tz)}</span>
                        <div className="obs-row-main">
                          <div className="obs-row-title-line">
                            {s.hasIssue && <span className="obs-dot danger" aria-label="异常" />}
                            {!s.hasIssue && s.verdictTone === 'accent' && (
                              <span className="obs-dot accent" aria-label="进行中" />
                            )}
                            <span className="obs-row-title">{s.title}</span>
                            {s.order?.orderCode && (
                              <span className="obs-inline-code obs-mono">{s.order.orderCode}</span>
                            )}
                          </div>
                          {meta && <div className="obs-row-meta">{meta}</div>}
                        </div>
                        <span className="obs-row-right">
                          {s.costKnown && s.cost !== null && s.cost > 0 && (
                            <span className="obs-row-cost obs-mono">{formatCost(s.cost)}</span>
                          )}
                          <ChevronRight size={16} className="obs-row-arrow" aria-hidden="true" />
                        </span>
                      </button>
                    )
                  })}
                </div>
              )}
            </div>
          )}

          {/* SUBVIEW 3: Cross-Day Auto-Tidy Review */}
          {subView === 'tidy' && <ObserveTidyTab />}
        </>
      )}
    </div>
  )
}
