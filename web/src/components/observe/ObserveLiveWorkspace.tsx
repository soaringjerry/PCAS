import { useEffect, useMemo, useState } from 'react'
import {
  Activity,
  AlertTriangle,
  BarChart3,
  Bot,
  ChevronLeft,
  ChevronRight,
  Clock,
  GitBranch,
  RotateCw,
  Search,
  Sparkles,
  User,
  Wrench,
  X,
} from 'lucide-react'
import { civilDate, clockTime, formatCivil } from '../../domain/time'
import {
  formatCost,
  isEventDeferred,
  isEventOverflow,
  isEventProblem,
  shiftCivilDate,
} from '../../domain/observe'
import {
  buildObserveStories,
  storyMetaLine,
  type ObserveStoryItem,
  type StoryCategory,
} from '../../domain/observeStory'
import { useStore } from '../../store/context'
import { useDayActivity, useRecentOrders, useTidyDecisions } from '../../store/observe'
import { Button, Empty, Sheet, Spinner, Tag } from '../ui'
import { ExecutionXRay } from './ExecutionXRay'
import { ObserveActivityTab } from './ObserveActivityTab'

type AudienceFilter = 'all' | 'user' | 'system' | 'tidy' | 'issue'
type WorkspaceMode = 'story' | 'raw'

function categoryIcon(cat: StoryCategory, kind: ObserveStoryItem['kind']) {
  if (cat === 'issue') return <AlertTriangle size={14} />
  if (cat === 'tidy') return <Sparkles size={14} />
  if (cat === 'system') return <Wrench size={14} />
  if (kind === 'deputy') return <Bot size={14} />
  return <User size={14} />
}

/** Master-detail Observation Workspace ("今天干了啥"):
 *  - Top compact Date Nav + Day Pulse KPIs (with cache savings & issue drill-down)
 *  - Plain-language Story Feed (left) + live Execution & Prompt Assembly X-Ray (right)
 *  - 1-click switch to Geek Raw Telemetry & 24h Rhythm view (zero data lost) */
export function ObserveLiveWorkspace({
  date,
  tracedExecId,
  onDateChange,
  onTraceExecChange,
  onInspectCall,
}: {
  date: string
  tracedExecId: string
  onDateChange: (nextDate: string) => void
  onTraceExecChange: (execId: string | null) => void
  onInspectCall: (usageId: string) => void
}) {
  const { state } = useStore()
  const tz = state.settings.timezone ?? 'UTC'
  const today = civilDate(0, tz)
  const yesterday = civilDate(-1, tz)

  const day = useDayActivity(date, true)
  const orders = useRecentOrders(true, state.revision)
  const tidy = useTidyDecisions('all', true)

  const [manualMode, setManualMode] = useState<WorkspaceMode>('story')
  const [audience, setAudience] = useState<AudienceFilter>('all')
  const [search, setSearch] = useState('')
  const [selectedId, setSelectedId] = useState<string | null>(null)

  const mode: WorkspaceMode = tracedExecId ? 'raw' : manualMode

  // Left/right arrow keys step between days when focus is outside form controls.
  useEffect(() => {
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
  }, [date, onDateChange, today])

  const events = useMemo(() => (Array.isArray(day.data?.events) ? day.data.events : []), [day.data])

  const counts = useMemo(() => {
    if (day.data?.summary) {
      return {
        failures: day.data.summary.failures,
        deferrals: day.data.summary.deferrals,
        overflows: day.data.summary.overflows,
        partial: false,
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
    return { failures, deferrals, overflows, partial: (day.data?.omittedEvents ?? 0) > 0 }
  }, [day.data, events])

  const stories = useMemo(
    () =>
      buildObserveStories({
        date,
        today,
        timezone: day.data?.timezone || tz,
        events,
        orders: orders.data ?? [],
        tidyItems: tidy.items ?? [],
        jobs: state.jobs,
      }),
    [date, day.data?.timezone, events, orders.data, state.jobs, tidy.items, today, tz],
  )

  const audienceCounts = useMemo(() => {
    let user = 0
    let system = 0
    let tidyCount = 0
    let issue = 0
    for (const s of stories) {
      if (s.category === 'user') user++
      if (s.category === 'system' || s.category === 'tidy') system++
      if (s.category === 'tidy') tidyCount++
      if (s.category === 'issue' || s.hasIssue || s.hasDeferral) issue++
    }
    return { all: stories.length, user, system, tidy: tidyCount, issue }
  }, [stories])

  const visibleStories = useMemo(() => {
    const q = search.trim().toLowerCase()
    return stories.filter((s) => {
      if (audience === 'user' && s.category !== 'user') return false
      if (audience === 'system' && s.category !== 'system' && s.category !== 'tidy') return false
      if (audience === 'tidy' && s.category !== 'tidy') return false
      if (audience === 'issue' && s.category !== 'issue' && !s.hasIssue && !s.hasDeferral) return false
      if (q) {
        const hay = `${s.title} ${s.subtitle} ${s.badges.join(' ')} ${s.verdictLabel} ${s.order?.orderCode ?? ''}`.toLowerCase()
        if (!hay.includes(q)) return false
      }
      return true
    })
  }, [audience, search, stories])

  const selectedStory = useMemo<ObserveStoryItem | null>(() => {
    if (visibleStories.length === 0) return null
    if (selectedId) {
      const hit = visibleStories.find((s) => s.id === selectedId)
      if (hit) return hit
    }
    return visibleStories[0]
  }, [selectedId, visibleStories])

  const reloadAll = () => {
    day.reload()
    orders.reload()
    tidy.reload()
  }

  const dailyCost = day.data?.cost
  const dailyCacheSavings = dailyCost?.cacheSavings ?? 0
  const dailyCacheHitPct =
    dailyCost?.totalInputTokens && dailyCost.totalInputTokens > 0 && dailyCost.cachedInputTokens
      ? Math.round((dailyCost.cachedInputTokens * 100) / dailyCost.totalInputTokens)
      : 0

  return (
    <div className="stack">
      {/* 1. Compact Date Nav & Mode Switch Toolbar */}
      <div className="obs-toolbar">
        <div className="obs-date-nav">
          <Button
            size="sm"
            aria-label="前一天"
            icon={<ChevronLeft size={14} />}
            onClick={() => onDateChange(shiftCivilDate(date, -1))}
          />
          <input
            type="date"
            className="input obs-date-input"
            aria-label="选择观察日期"
            value={date}
            max={today}
            onChange={(e) => {
              if (e.target.value) onDateChange(e.target.value)
            }}
          />
          <Button
            size="sm"
            aria-label="后一天"
            disabled={date >= today}
            icon={<ChevronRight size={14} />}
            onClick={() => onDateChange(shiftCivilDate(date, 1))}
          />
          <Button
            size="sm"
            variant={date === yesterday ? 'primary' : 'default'}
            onClick={() => onDateChange(yesterday)}
          >
            昨天
          </Button>
          <Button
            size="sm"
            variant={date === today ? 'primary' : 'default'}
            onClick={() => onDateChange(today)}
          >
            今天
          </Button>
        </div>

        <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
          <span className="tiny muted">
            {formatCivil(date, tz)} · 时区 {day.data?.timezone ?? tz}
          </span>
          <div className="obs-strip-toggle" role="group" aria-label="观察视角切换">
            <button
              type="button"
              className={`obs-mini-tab${mode === 'story' ? ' active' : ''}`}
              aria-pressed={mode === 'story'}
              onClick={() => {
                if (tracedExecId) onTraceExecChange(null)
                setManualMode('story')
              }}
            >
              <Activity size={12} /> 故事与 Prompt 解剖
            </button>
            <button
              type="button"
              className={`obs-mini-tab${mode === 'raw' ? ' active' : ''}`}
              aria-pressed={mode === 'raw'}
              onClick={() => setManualMode('raw')}
            >
              <BarChart3 size={12} /> 原始流水与 24h 节律
            </button>
          </div>
          <Button
            size="sm"
            variant="quiet"
            disabled={day.phase === 'loading'}
            icon={<RotateCw size={13} className={day.phase === 'loading' ? 'obs-spin' : undefined} />}
            onClick={reloadAll}
          >
            {day.phase === 'loading' ? '刷新中…' : '刷新'}
          </Button>
        </div>
      </div>

      {/* Mode B: Full Raw Geek Telemetry & 24h Rhythm View */}
      {mode === 'raw' ? (
        <ObserveActivityTab
          date={date}
          tracedExecId={tracedExecId}
          onDateChange={onDateChange}
          onTraceExecChange={(execId) => {
            onTraceExecChange(execId)
            if (!execId) setManualMode('raw')
          }}
          onInspectCall={onInspectCall}
          hideDateToolbar
        />
      ) : (
        <>
          {day.phase === 'failed' && (
            <div className="obs-problem" role="alert">
              <span>{day.problem}</span>
              <Button size="sm" onClick={reloadAll}>
                重试
              </Button>
            </div>
          )}

          {day.phase === 'loading' && !day.data && (
            <Sheet pad>
              <p className="row muted">
                <Spinner /> 正在读取 {date} 的系统活动与执行记录…
              </p>
            </Sheet>
          )}

          {day.data && (
            <>
              {/* 2. Day Pulse Overview Tiles */}
              <div className="obs-overview" role="group" aria-label="当日概览">
                <div className="obs-tile">
                  <span className="k">当日动态</span>
                  <span className="v">{stories.length} 件事</span>
                  <span className="d">
                    共 {day.data.eventCount ?? events.length} 条底层记录 · 调用 {dailyCost?.invocations ?? 0} 次
                  </span>
                </div>
                <div className={`obs-tile${(dailyCost?.unknownCostInvocations ?? 0) > 0 ? ' warn' : ''}`}>
                  <span className="k">已结算花费</span>
                  <span className="v">{formatCost(dailyCost?.settled ?? 0)}</span>
                  <span className="d">
                    {dailyCacheSavings > 0.0001
                      ? `缓存命中 ${dailyCacheHitPct}% · 省 ${formatCost(dailyCacheSavings)}`
                      : (dailyCost?.unknownCostInvocations ?? 0) > 0
                        ? `${dailyCost?.unknownCostInvocations ?? 0} 次花费未知`
                        : (dailyCost?.estimatedCostInvocations ?? 0) > 0
                          ? `含 ${dailyCost?.estimatedCostInvocations ?? 0} 次估算`
                          : '按每次调用去重计费'}
                  </span>
                </div>
                <div className={`obs-tile${(dailyCost?.heldReservations ?? 0) > 0 ? ' warn' : ''}`}>
                  <span className="k">预留未结算</span>
                  <span className="v">{formatCost(dailyCost?.heldReservations ?? 0)}</span>
                  <span className="d">
                    {(dailyCost?.heldReservations ?? 0) > 0 ? '额度保护，非实际账单' : '当前无未结算预占'}
                  </span>
                </div>
                <button
                  type="button"
                  className={`obs-tile obs-tile-btn${counts.failures > 0 ? ' danger' : counts.deferrals > 0 ? ' warn' : ''}${audience === 'issue' ? ' active' : ''}`}
                  aria-pressed={audience === 'issue'}
                  onClick={() => setAudience((cur) => (cur === 'issue' ? 'all' : 'issue'))}
                >
                  <span className="k">异常与延后{counts.partial ? '（已加载页）' : ''}</span>
                  <span className="v">
                    {counts.failures > 0
                      ? `${counts.failures} 项异常`
                      : counts.deferrals > 0
                        ? `${counts.deferrals} 项延后`
                        : '全部正常'}
                  </span>
                  <span className="d">
                    失败/未知 {counts.failures} · 延后等待 {counts.deferrals}
                    {counts.overflows > 0 ? ` · 预算裁剪 ${counts.overflows}` : ''}
                  </span>
                </button>
              </div>

              {/* 3. Plain-Language Audience Filter Pills + Quick Search */}
              <div className="obs-story-toolbar">
                <div className="obs-audience-pills" role="group" aria-label="按来源筛选当天动态">
                  {(
                    [
                      { key: 'all', label: '全部动态', count: audienceCounts.all },
                      { key: 'user', label: '你交代的', count: audienceCounts.user },
                      { key: 'system', label: '系统自动干的', count: audienceCounts.system },
                      { key: 'tidy', label: '自动收拾', count: audienceCounts.tidy },
                      { key: 'issue', label: '异常与延后', count: audienceCounts.issue },
                    ] as const
                  ).map((item) => (
                    <button
                      key={item.key}
                      type="button"
                      aria-pressed={audience === item.key}
                      className={`obs-aud-pill${audience === item.key ? ' active' : ''}${item.key === 'issue' && item.count > 0 ? ' warn' : ''}`}
                      onClick={() => setAudience(item.key)}
                    >
                      <span>{item.label}</span>
                      <span className="obs-aud-count">{item.count}</span>
                    </button>
                  ))}
                </div>

                <label className="search obs-story-search">
                  <Search size={14} />
                  <input
                    type="search"
                    placeholder="搜问答、后台任务、模型或报错…"
                    aria-label="筛选当天动态"
                    value={search}
                    onChange={(e) => setSearch(e.target.value)}
                  />
                  {search && (
                    <button
                      type="button"
                      className="obs-clear-btn"
                      aria-label="清空搜索"
                      onClick={() => setSearch('')}
                    >
                      <X size={12} />
                    </button>
                  )}
                </label>
              </div>

              {/* 4. Wide Master-Detail Split Workspace */}
              <div className="obs-split">
                {/* Left Column: Chronological Plain-Language Story Feed */}
                <div className="obs-story-col" role="region" aria-label="当天动态故事列表">
                  {visibleStories.length === 0 ? (
                    <div className="obs-story-empty">
                      <Empty>
                        {stories.length === 0
                          ? `${date} 这一天系统安安静静，没有产生模型调用或后台变动。`
                          : '当前筛选条件下没有匹配的动态。'}
                      </Empty>
                    </div>
                  ) : (
                    <div className="obs-story-list" role="listbox" aria-label="选择一条动态查看详情">
                      {visibleStories.map((item) => {
                        const isSelected = selectedStory?.id === item.id
                        const metaLine = storyMetaLine(item)
                        return (
                          <button
                            key={item.id}
                            type="button"
                            role="option"
                            aria-selected={isSelected}
                            className={`obs-story-card cat-${item.category}${isSelected ? ' active' : ''}`}
                            onClick={() => setSelectedId(item.id)}
                          >
                            <div className="obs-story-card-top">
                              <span className={`obs-story-cat-icon cat-${item.category}`} aria-hidden="true">
                                {categoryIcon(item.category, item.kind)}
                              </span>
                              <div className="obs-story-badges">
                                {item.badges.slice(0, 2).map((b, i) => (
                                  <span key={i} className="obs-story-badge">
                                    {b}
                                  </span>
                                ))}
                              </div>
                              <span className="obs-story-time">
                                <Clock size={11} />
                                {clockTime(item.at, day.data?.timezone || tz)}
                              </span>
                            </div>

                            <div className="obs-story-title">{item.title}</div>
                            <div className="obs-story-sub">{item.subtitle}</div>

                            <div className="obs-story-foot">
                              <Tag tone={item.verdictTone}>{item.verdictLabel}</Tag>
                              {metaLine && <span className="obs-story-meta obs-mono">{metaLine}</span>}
                            </div>
                          </button>
                        )
                      })}
                    </div>
                  )}

                  {(day.data.omittedEvents ?? 0) > 0 && (
                    <div className="obs-story-more">
                      <Button size="sm" disabled={day.more === 'loading'} onClick={day.loadMore}>
                        {day.more === 'loading'
                          ? '正在加载…'
                          : `再加载更多（还有 ${day.data.omittedEvents} 条底层记录）`}
                      </Button>
                    </div>
                  )}
                </div>

                {/* Right Column: Live Execution & Prompt Assembly X-Ray */}
                <div className="obs-xray-col">
                  <ExecutionXRay
                    story={selectedStory}
                    onReload={reloadAll}
                    onInspectUsageLink={onInspectCall}
                    onTraceExec={(execId) => {
                      onTraceExecChange(execId)
                    }}
                  />
                </div>
              </div>

              {/* Subtle footer bar pointing geeks to raw telemetry / gaps */}
              {Array.isArray(day.data.gaps) && day.data.gaps.length > 0 && (
                <div className="obs-story-footer-note">
                  <GitBranch size={13} />
                  <span>
                    本页已将零散调用与动作合并为易读故事，后台同步与自动收拾均完整保留。需要查底层逐行流水或 {day.data.gaps.length} 条记录关联说明？
                  </span>
                  <button
                    type="button"
                    className="link-btn"
                    onClick={() => setManualMode('raw')}
                  >
                    切到原始流水与 24h 节律 ›
                  </button>
                </div>
              )}
            </>
          )}
        </>
      )}
    </div>
  )
}
