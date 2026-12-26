import { useEffect, useMemo, useState } from 'react'
import { useNavigate } from 'react-router'
import { ArrowLeft, ChevronLeft, ChevronRight, RotateCw } from 'lucide-react'
import { civilDate, formatCivil } from '../../domain/time'
import {
  failedCallReasonKeys,
  functionLabel,
  isEventDeferred,
  isEventOverflow,
  isEventProblem,
  isRedundantStageFailure,
  shiftCivilDate,
  type ActivityEvent,
} from '../../domain/observe'
import {
  buildHourlyBackgroundBands,
  buildObserveStories,
  buildOrderStories,
  countBackgroundWork,
  type HourlyBackgroundBand,
  type ObserveStoryItem,
} from '../../domain/observeStory'
import { useStore } from '../../store/context'
import { useDayActivity, useRecentOrders, useTidyDecisions } from '../../store/observe'
import { useToast } from '../../store/toast'
import type { Job } from '../../domain/types'
import { SourceSheet } from '../SourceSheet'
import { Button } from '../ui'
import { ObserveActivityTab } from './ObserveActivityTab'
import { ObserveTidyTab } from './ObserveTidyTab'
import { ObserveDaySummary } from './ObserveDaySummary'
import { FailedJobsBanner } from './FailedJobsBanner'
import { ObserveTimeline } from './ObserveTimeline'
import { ObserveDelegations } from './ObserveDelegations'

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
  initialTab?: 'prompt' | 'evidence' | 'raw' | 'json' | 'replay' | 'cache'
}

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
  const [inspectSourceId, setInspectSourceId] = useState<string | null>(null)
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
    const failedCallKeys = failedCallReasonKeys(events)
    for (const e of events) {
      if (isEventProblem(e) && !isRedundantStageFailure(e, failedCallKeys)) failures++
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

  // Cross-day delegations list.
  const allOrderStories = useMemo(() => {
    const fromOrders = buildOrderStories(orderList)
    const seenIds = new Set(fromOrders.map((s) => s.id))
    const extraDayTurns = dayStories.filter((s) => s.category === 'user' && !seenIds.has(s.id))
    return [...fromOrders, ...extraDayTurns].sort((a, b) => Date.parse(b.at) - Date.parse(a.at))
  }, [dayStories, orderList])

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

  const handleReleaseVaultJob = async (job: Job) => {
    if (!job.recordId) return
    setBusyJobId(job.id)
    const ok = await dispatch({ type: 'setMemoryPrivacyDrawer', id: job.recordId, drawer: 'private' })
    setBusyJobId(null)
    if (ok) {
      toast.show('已移出保险箱至「私人」抽屉并重新排队处理')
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
    const retryable = failedJobs.filter((j) => j.errorCode !== 'vault_cloud_blocked')
    if (retryable.length === 0) return
    setBatchBusy('retry')
    for (const j of retryable) {
      await dispatch({ type: 'retryJob', id: j.id })
    }
    setBatchBusy(null)
    toast.show(`已将 ${retryable.length} 项失败任务重新排队`)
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
            <ObserveDaySummary
              date={date}
              day={day}
              dayLabelPrefix={dayLabelPrefix}
              userWorkCount={userWorkCount}
              bgWorkCount={bgWorkCount}
              failedJobCount={failedJobs.length}
              counts={counts}
              reloadAll={reloadAll}
              onOpenHealth={onOpenHealth}
              onOpenIssues={onOpenIssues}
            />
          )}

          {/* Actionable Failed Jobs Banner (never hidden, inline Retry + Dismiss) */}
          {subView === 'timeline' && failedJobs.length > 0 && (
            <FailedJobsBanner
              failedJobs={failedJobs}
              busyJobId={busyJobId}
              batchBusy={batchBusy}
              handleRetryJob={handleRetryJob}
              handleReleaseVaultJob={handleReleaseVaultJob}
              onInspectSource={setInspectSourceId}
              handleDismissJob={handleDismissJob}
              handleRetryAllFailed={handleRetryAllFailed}
              handleDismissAllFailed={handleDismissAllFailed}
            />
          )}
          {inspectSourceId && (
            <SourceSheet
              id={inspectSourceId}
              onClose={() => {
                setInspectSourceId(null)
                reloadAll()
              }}
            />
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
          {subView === 'timeline' && (
            <ObserveTimeline
              date={date}
              day={day}
              events={events}
              effectiveTz={effectiveTz}
              directTimelineStories={directTimelineStories}
              hourlyBands={hourlyBands}
              expandedHours={expandedHours}
              setExpandedHours={setExpandedHours}
              openStoryTrace={openStoryTrace}
              openBandCallTrace={openBandCallTrace}
              onHourFilterChange={onHourFilterChange}
              onRawModeChange={onRawModeChange}
              undoingId={undoingId}
              handleUndo={handleUndo}
            />
          )}

          {/* SUBVIEW 2: Cross-Day All Delegations */}
          {subView === 'orders' && (
            <ObserveDelegations
              tz={tz}
              loading={orders.phase === 'loading'}
              allOrderStories={allOrderStories}
              openStoryTrace={openStoryTrace}
              orderSearch={orderSearch}
              setOrderSearch={setOrderSearch}
              orderStatus={orderStatus}
              setOrderStatus={setOrderStatus}
              orderRole={orderRole}
              setOrderRole={setOrderRole}
            />
          )}

          {/* SUBVIEW 3: Cross-Day Auto-Tidy Review */}
          {subView === 'tidy' && <ObserveTidyTab />}
        </>
      )}
    </div>
  )
}
