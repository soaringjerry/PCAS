import { useCallback } from 'react'
import { Navigate, useSearchParams } from 'react-router'
import { ObserveHealthUsageTab } from '../components/observe/ObserveHealthUsageTab'
import { ObserveMemoryTab } from '../components/observe/ObserveMemoryTab'
import { ObserveTodayView, type TodaySubView } from '../components/observe/ObserveTodayView'
import { Seg } from '../components/ui'
import { civilDate } from '../domain/time'
import { useStore } from '../store/context'
import '../styles/observe.css'

type ObserveTab = 'today' | 'health' | 'memory'

const tabAlias: Record<string, ObserveTab> = {
  today: 'today',
  activity: 'today',
  health: 'health',
  usage: 'health',
  background: 'health',
  memory: 'memory',
}

const subViewAlias: Record<string, TodaySubView> = {
  all: 'timeline',
  timeline: 'timeline',
  orders: 'orders',
  tidy: 'tidy',
}

export function ObservePage() {
  const { state } = useStore()
  const tz = state.settings.timezone ?? 'UTC'
  const [params, setParams] = useSearchParams()

  const highlightedCallId = params.get('call') ?? ''
  const highlightedRunId = params.get('run') ?? ''

  const rawTab = params.get('tab') ?? 'today'
  const tab: ObserveTab = tabAlias[rawTab] ?? 'today'
  const focusHealth = rawTab === 'background'

  const rawView = params.get('view') ?? 'timeline'
  const subView: TodaySubView = subViewAlias[rawView] ?? 'timeline'

  const dateParam = params.get('date')
  const date = dateParam && /^\d{4}-\d{2}-\d{2}$/.test(dateParam) ? dateParam : civilDate(0, tz)
  const rawMode = params.get('raw') === '1'
  const issuesOnly = params.get('issues') === '1'
  const hourParam = params.get('hour')
  const parsedHour = hourParam !== null && /^\d{1,2}$/.test(hourParam) ? Number(hourParam) : null
  const hourFilter = parsedHour !== null && parsedHour >= 0 && parsedHour <= 24 ? parsedHour : null
  const tracedExecId = params.get('exec') ?? ''

  const failedJobs = state.jobs.filter((j) => j.status === 'failed').length

  const setTab = useCallback(
    (next: ObserveTab) => {
      setParams(
        (current) => {
          const updated = new URLSearchParams(current)
          if (next === 'today') updated.delete('tab')
          else updated.set('tab', next)
          if (next !== 'today') {
            updated.delete('view')
            updated.delete('raw')
            updated.delete('issues')
            updated.delete('hour')
            updated.delete('exec')
          }
          updated.delete('call')
          updated.delete('run')
          return updated
        },
        { replace: true },
      )
    },
    [setParams],
  )

  const setSubView = useCallback(
    (next: TodaySubView) => {
      setParams(
        (current) => {
          const updated = new URLSearchParams(current)
          updated.delete('tab')
          updated.delete('raw')
          updated.delete('issues')
          updated.delete('hour')
          updated.delete('exec')
          if (next === 'timeline') updated.delete('view')
          else updated.set('view', next)
          return updated
        },
        { replace: true },
      )
    },
    [setParams],
  )

  const setDate = useCallback(
    (nextDate: string) => {
      setParams(
        (current) => {
          const updated = new URLSearchParams(current)
          updated.delete('tab')
          updated.delete('view')
          updated.delete('call')
          updated.delete('run')
          updated.delete('exec')
          updated.delete('hour')
          updated.delete('issues')
          updated.set('date', nextDate)
          return updated
        },
        { replace: true },
      )
    },
    [setParams],
  )

  const setRawMode = useCallback(
    (raw: boolean) => {
      setParams(
        (current) => {
          const updated = new URLSearchParams(current)
          updated.delete('tab')
          updated.delete('view')
          if (raw) updated.set('raw', '1')
          else {
            updated.delete('raw')
            updated.delete('issues')
            updated.delete('hour')
            updated.delete('exec')
          }
          return updated
        },
        { replace: true },
      )
    },
    [setParams],
  )

  const setHourFilter = useCallback(
    (hour: number | null) => {
      setParams(
        (current) => {
          const updated = new URLSearchParams(current)
          if (hour === null) updated.delete('hour')
          else {
            updated.set('raw', '1')
            updated.set('hour', String(hour))
          }
          return updated
        },
        { replace: true },
      )
    },
    [setParams],
  )

  const setTraceExec = useCallback(
    (execId: string | null) => {
      setParams(
        (current) => {
          const updated = new URLSearchParams(current)
          if (execId) {
            updated.set('raw', '1')
            updated.set('exec', execId)
          } else {
            updated.delete('exec')
          }
          return updated
        },
        { replace: true },
      )
    },
    [setParams],
  )

  const openIssuesRaw = useCallback(() => {
    setParams(
      (current) => {
        const updated = new URLSearchParams(current)
        updated.delete('tab')
        updated.delete('view')
        updated.delete('hour')
        updated.delete('exec')
        updated.set('raw', '1')
        updated.set('issues', '1')
        return updated
      },
      { replace: true },
    )
  }, [setParams])

  // Legacy deep links from DossierSheet (?tab=usage&call=...) and ThingPage (?tab=usage&run=...)
  // redirect seamlessly into the dedicated full-screen Trace Workbench!
  if (highlightedCallId) {
    return (
      <Navigate
        to={`/observe/trace/${encodeURIComponent(highlightedCallId)}?from=${encodeURIComponent('/observe')}`}
        replace
      />
    )
  }
  if (highlightedRunId) {
    return (
      <Navigate
        to={`/observe/trace?run=${encodeURIComponent(highlightedRunId)}&from=${encodeURIComponent('/observe')}`}
        replace
      />
    )
  }

  return (
    <div className="page observe">
      <div className={`obs-page-head${tab === 'today' && !rawMode && !tracedExecId && hourFilter === null ? ' narrow' : ''}`}>
        <h1>观察面板</h1>
        <div className="obs-tabs">
          <Seg<ObserveTab>
            label="观察面板分区"
            value={tab}
            onChange={setTab}
            items={[
              { value: 'today', label: '今天动态' },
              {
                value: 'health',
                label: failedJobs > 0 ? `花费与健康 (${failedJobs})` : '花费与健康',
              },
              { value: 'memory', label: '记忆规则' },
            ]}
          />
        </div>
      </div>

      {tab === 'today' && (
        <ObserveTodayView
          date={date}
          subView={subView}
          rawMode={rawMode}
          issuesOnly={issuesOnly}
          hourFilter={hourFilter}
          tracedExecId={tracedExecId}
          onDateChange={setDate}
          onSubViewChange={setSubView}
          onRawModeChange={setRawMode}
          onOpenIssues={openIssuesRaw}
          onHourFilterChange={setHourFilter}
          onTraceExecChange={setTraceExec}
          onOpenHealth={() => setTab('health')}
        />
      )}
      {tab === 'health' && (
        <ObserveHealthUsageTab focusHealth={focusHealth} onSelectDate={setDate} />
      )}
      {tab === 'memory' && <ObserveMemoryTab />}
    </div>
  )
}
