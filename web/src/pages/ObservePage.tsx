import { useCallback } from 'react'
import { useSearchParams } from 'react-router'
import { ObserveActivityTab } from '../components/observe/ObserveActivityTab'
import { ObserveBackgroundTab } from '../components/observe/ObserveBackgroundTab'
import { ObserveMemoryTab } from '../components/observe/ObserveMemoryTab'
import { ObserveOrdersTab } from '../components/observe/ObserveOrdersTab'
import { ObserveTidyTab } from '../components/observe/ObserveTidyTab'
import { ObserveUsageTab } from '../components/observe/ObserveUsageTab'
import { Seg } from '../components/ui'
import { civilDate } from '../domain/time'
import { useStore } from '../store/context'
import '../styles/observe.css'

type ObserveTab = 'activity' | 'usage' | 'background' | 'memory'
type ActivityView = 'all' | 'orders' | 'tidy'

const validTabs: Record<string, ObserveTab> = {
  activity: 'activity',
  usage: 'usage',
  background: 'background',
  memory: 'memory',
}

const validViews: Record<string, ActivityView> = {
  all: 'all',
  orders: 'orders',
  tidy: 'tidy',
}

const ACTIVITY_VIEWS: Array<{ key: ActivityView; label: string }> = [
  { key: 'all', label: '按时间流水' },
  { key: 'orders', label: '按交办聚合' },
  { key: 'tidy', label: '自动收拾' },
]

export function ObservePage() {
  const { state } = useStore()
  const tz = state.settings.timezone ?? 'UTC'
  const [params, setParams] = useSearchParams()

  const rawTab = params.get('tab') ?? 'activity'
  const tab: ObserveTab = validTabs[rawTab] ?? 'activity'
  const rawView = params.get('view') ?? 'all'
  const view: ActivityView = validViews[rawView] ?? 'all'
  const dateParam = params.get('date')
  const date = dateParam && /^\d{4}-\d{2}-\d{2}$/.test(dateParam) ? dateParam : civilDate(0, tz)
  const highlightedCallId = params.get('call') ?? ''
  const highlightedRunId = params.get('run') ?? ''
  const tracedExecId = params.get('exec') ?? ''

  const failedJobs = state.jobs.filter((j) => j.status === 'failed').length

  const setTab = (next: ObserveTab) => {
    setParams(
      (current) => {
        const updated = new URLSearchParams(current)
        if (next === 'activity') updated.delete('tab')
        else updated.set('tab', next)
        if (next !== 'usage') {
          updated.delete('call')
          updated.delete('run')
        }
        if (next !== 'activity') {
          updated.delete('exec')
          updated.delete('view')
        }
        return updated
      },
      { replace: true },
    )
  }

  const setView = (next: ActivityView) => {
    setParams(
      (current) => {
        const updated = new URLSearchParams(current)
        updated.delete('tab')
        if (next === 'all') updated.delete('view')
        else updated.set('view', next)
        if (next !== 'all') updated.delete('exec')
        return updated
      },
      { replace: true },
    )
  }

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
          updated.set('date', nextDate)
          return updated
        },
        { replace: true },
      )
    },
    [setParams],
  )

  const setTraceExec = (execId: string | null) => {
    setParams(
      (current) => {
        const updated = new URLSearchParams(current)
        if (execId) updated.set('exec', execId)
        else updated.delete('exec')
        return updated
      },
      { replace: true },
    )
  }

  const inspectCall = (usageId: string) => {
    setParams(
      { tab: 'usage', call: usageId },
      { replace: false },
    )
  }

  const clearHighlight = () => {
    setParams(
      (current) => {
        const updated = new URLSearchParams(current)
        updated.delete('call')
        updated.delete('run')
        return updated
      },
      { replace: true },
    )
  }

  return (
    <div className="page page-narrow observe">
      <div className="page-head">
        <div>
          <h1>观察面板</h1>
          <p>看清团队做了什么、为什么这么做、花了多少，以及哪里延后或失败需要恢复。</p>
        </div>
      </div>

      <div className="obs-tabs">
        <Seg<ObserveTab>
          label="观察面板分区"
          value={tab}
          onChange={setTab}
          items={[
            { value: 'activity', label: '动态' },
            { value: 'usage', label: '花费' },
            { value: 'background', label: failedJobs > 0 ? `后台 · ${failedJobs} 项失败` : '后台' },
            { value: 'memory', label: '访问' },
          ]}
        />
      </div>

      {tab === 'activity' && (
        <>
          <div className="obs-subview" role="group" aria-label="动态筛选">
            {ACTIVITY_VIEWS.map((item) => (
              <button
                key={item.key}
                type="button"
                aria-pressed={view === item.key}
                className={`obs-subview-pill${view === item.key ? ' active' : ''}`}
                onClick={() => setView(item.key)}
              >
                {item.label}
              </button>
            ))}
          </div>
          {view === 'all' && (
            <ObserveActivityTab
              date={date}
              tracedExecId={tracedExecId}
              onDateChange={setDate}
              onTraceExecChange={setTraceExec}
              onInspectCall={inspectCall}
            />
          )}
          {view === 'orders' && <ObserveOrdersTab />}
          {view === 'tidy' && <ObserveTidyTab />}
        </>
      )}
      {tab === 'usage' && (
        <ObserveUsageTab
          highlightedCallId={highlightedCallId}
          highlightedRunId={highlightedRunId}
          onSelectDate={setDate}
          onGoActivity={() => setTab('activity')}
          onClearHighlight={clearHighlight}
        />
      )}
      {tab === 'background' && <ObserveBackgroundTab />}
      {tab === 'memory' && <ObserveMemoryTab />}
    </div>
  )
}
