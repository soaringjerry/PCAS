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
import { civilDate, clockTime, formatCivil, formatShortWhen } from '../../domain/time'
import {
  formatCost,
  isEventDeferred,
  isEventOverflow,
  isEventProblem,
  shiftCivilDate,
} from '../../domain/observe'
import {
  buildObserveStories,
  buildOrderStories,
  storyMetaLine,
  type ObserveStoryItem,
  type StoryCategory,
} from '../../domain/observeStory'
import { useStore } from '../../store/context'
import { useDayActivity, useRecentOrders, useTidyDecisions } from '../../store/observe'
import { useShell } from '../../store/shell'
import { Button, Empty, Sheet, Spinner, Tag } from '../ui'
import { ExecutionXRay } from './ExecutionXRay'
import { ObserveActivityTab } from './ObserveActivityTab'
import { ObserveTidyTab } from './ObserveTidyTab'

export type ActivityView = 'all' | 'orders' | 'tidy'
type AudienceFilter = 'all' | 'orders' | 'system' | 'tidy' | 'issue'
type WorkspaceMode = 'story' | 'raw'

const ORDER_STATUS_FILTERS = [
  { key: '', label: '全部状态' },
  { key: 'working', label: '进行中' },
  { key: 'delivered', label: '已完成' },
  { key: 'failed', label: '异常' },
  { key: 'undone', label: '已撤销' },
]

function categoryIcon(cat: StoryCategory, kind: ObserveStoryItem['kind']) {
  if (cat === 'issue') return <AlertTriangle size={14} />
  if (cat === 'tidy') return <Sparkles size={14} />
  if (cat === 'system') return <Wrench size={14} />
  if (kind === 'deputy') return <Bot size={14} />
  return <User size={14} />
}

/** Single Unified Observation Workspace ("今天干了啥"):
 *  - Zero duplicate sub-tabs: one audience filter strip seamlessly covers
 *    全部动态 | 你交代的 (merged Orders) | 系统自动干的 | 自动收拾 (cross-day Tidy) | 异常与延后
 *  - Wide Master-Detail Story Feed + single Execution & Prompt Assembly X-Ray
 *  - 1-click switch to Raw Telemetry & 24h Rhythm without repeating KPI cards */
export function ObserveLiveWorkspace({
  date,
  view,
  tracedExecId,
  onDateChange,
  onViewChange,
  onTraceExecChange,
}: {
  date: string
  view: ActivityView
  tracedExecId: string
  onDateChange: (nextDate: string) => void
  onViewChange: (next: ActivityView) => void
  onTraceExecChange: (execId: string | null) => void
}) {
  const { state } = useStore()
  const { roster, openPlaybook } = useShell()
  const tz = state.settings.timezone ?? 'UTC'
  const today = civilDate(0, tz)
  const yesterday = civilDate(-1, tz)

  const day = useDayActivity(date, true)
  const orders = useRecentOrders(true, state.revision)
  const tidy = useTidyDecisions('all', true)

  const [manualMode, setManualMode] = useState<WorkspaceMode>('story')
  const [subFilter, setSubFilter] = useState<'all' | 'system' | 'issue'>('all')
  const [orderStatus, setOrderStatus] = useState('')
  const [orderRole, setOrderRole] = useState('')
  const [search, setSearch] = useState('')
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [detailScope, setDetailScope] = useState<string | null>(null)

  const mode: WorkspaceMode = tracedExecId ? 'raw' : manualMode

  // Effective audience filter synced cleanly with URL ?view=orders / ?view=tidy.
  const audience: AudienceFilter =
    view === 'orders' ? 'orders' : view === 'tidy' ? 'tidy' : subFilter

  const scopeKey = `${date}:${audience}:${mode}`
  const mobileDetailOpen = detailScope === scopeKey

  const scrollMainToTop = () => {
    const main = document.querySelector<HTMLElement>('.main')
    if (main) main.scrollTo({ top: 0, behavior: 'auto' })
    else window.scrollTo({ top: 0, behavior: 'auto' })
  }

  const openStoryItem = (id: string, isMobileTap = true) => {
    setSelectedId(id)
    if (isMobileTap) {
      setDetailScope(scopeKey)
      if (window.matchMedia('(max-width: 900px)').matches) {
        scrollMainToTop()
      }
    }
  }

  const closeMobileDetail = () => {
    setDetailScope(null)
    if (window.matchMedia('(max-width: 900px)').matches) {
      scrollMainToTop()
    }
  }

  const selectAudience = (next: AudienceFilter) => {
    if (next === 'orders') {
      setManualMode('story')
      onViewChange('orders')
      return
    }
    if (next === 'tidy') {
      setManualMode('story')
      onViewChange('tidy')
      return
    }
    setSubFilter(next)
    if (view !== 'all') onViewChange('all')
  }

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
  const orderList = useMemo(() => (Array.isArray(orders.data) ? orders.data : []), [orders.data])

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

  const dayStories = useMemo(
    () =>
      buildObserveStories({
        date,
        today,
        timezone: day.data?.timezone || tz,
        events,
        orders: orderList,
        tidyItems: tidy.items ?? [],
        jobs: state.jobs,
      }),
    [date, day.data?.timezone, events, orderList, state.jobs, tidy.items, today, tz],
  )

  // Cross-day delegations list (merges recent Orders + selected day's non-order user turns).
  const allOrderStories = useMemo(() => {
    const fromOrders = buildOrderStories(orderList)
    const seenIds = new Set(fromOrders.map((s) => s.id))
    const extraDayTurns = dayStories.filter((s) => s.category === 'user' && !seenIds.has(s.id))
    return [...fromOrders, ...extraDayTurns].sort((a, b) => Date.parse(b.at) - Date.parse(a.at))
  }, [dayStories, orderList])

  const audienceCounts = useMemo(() => {
    let system = 0
    let issue = 0
    for (const s of dayStories) {
      if (s.category === 'system' || s.category === 'tidy') system++
      if (s.category === 'issue' || s.hasIssue || s.hasDeferral) issue++
    }
    return {
      all: dayStories.length,
      orders: allOrderStories.length,
      system,
      tidy: tidy.counts?.total ?? 0,
      issue,
    }
  }, [allOrderStories.length, dayStories, tidy.counts?.total])

  const visibleStories = useMemo(() => {
    const q = search.trim().toLowerCase()
    const base = audience === 'orders' ? allOrderStories : dayStories
    return base.filter((s) => {
      if (audience === 'system' && s.category !== 'system' && s.category !== 'tidy') return false
      if (audience === 'issue' && s.category !== 'issue' && !s.hasIssue && !s.hasDeferral) return false
      if (audience === 'orders') {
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
      }
      if (q) {
        const hay = `${s.title} ${s.subtitle} ${s.badges.join(' ')} ${s.verdictLabel} ${s.order?.orderCode ?? ''}`.toLowerCase()
        if (!hay.includes(q)) return false
      }
      return true
    })
  }, [allOrderStories, audience, dayStories, orderRole, orderStatus, search])

  const selectedStory = useMemo<ObserveStoryItem | null>(() => {
    if (visibleStories.length === 0) return null
    if (selectedId) {
      const hit = visibleStories.find((s) => s.id === selectedId)
      if (hit) return hit
    }
    return visibleStories[0]
  }, [selectedId, visibleStories])

  const selectedIndex = selectedStory ? visibleStories.findIndex((s) => s.id === selectedStory.id) : -1

  const stepSelectedStory = (delta: -1 | 1) => {
    if (selectedIndex < 0) return
    const next = visibleStories[selectedIndex + delta]
    if (!next) return
    setSelectedId(next.id)
    scrollMainToTop()
  }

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
    <div className={`stack obs-live-root${mobileDetailOpen ? ' mobile-detail-open' : ''}`}>
      {/* 1. Single Unified Toolbar: Date Nav + Story/Raw Switch + Refresh */}
      <div className="obs-toolbar obs-mobile-hide-in-detail">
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

        <div className="obs-toolbar-controls">
          <span className="tiny muted obs-desktop-only">
            {formatCivil(date, tz)} · 时区 {day.data?.timezone ?? tz}
          </span>
          {audience !== 'tidy' && (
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
                onClick={() => {
                  if (view !== 'all') onViewChange('all')
                  setManualMode('raw')
                }}
              >
                <BarChart3 size={12} /> 原始流水与 24h 节律
              </button>
            </div>
          )}
          <Button
            size="sm"
            variant="quiet"
            aria-label={day.phase === 'loading' ? '刷新中' : '刷新'}
            disabled={day.phase === 'loading'}
            icon={<RotateCw size={13} className={day.phase === 'loading' ? 'obs-spin' : undefined} />}
            onClick={reloadAll}
          >
            <span className="obs-desktop-only">{day.phase === 'loading' ? '刷新中…' : '刷新'}</span>
          </Button>
        </div>
      </div>

      {/* 2. Single Unified Filter Strip (No Duplicate Sub-Tabs!) */}
      {mode === 'story' && (
        <div className="obs-story-toolbar obs-mobile-hide-in-detail">
          <div className="obs-audience-pills" role="group" aria-label="按来源筛选动态">
            {(
              [
                { key: 'all', label: '全部动态', count: audienceCounts.all },
                { key: 'orders', label: '你交代的', count: audienceCounts.orders },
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
                onClick={() => selectAudience(item.key)}
              >
                <span>{item.label}</span>
                <span className="obs-aud-count">{item.count}</span>
              </button>
            ))}
          </div>

          {audience !== 'tidy' && (
            <label className="search obs-story-search">
              <Search size={14} />
              <input
                type="search"
                placeholder="搜问答、交办、后台任务、模型或报错…"
                aria-label="筛选动态"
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
          )}
        </div>
      )}

      {/* Extra lightweight filter bar ONLY when viewing cross-day "你交代的" delegations */}
      {mode === 'story' && audience === 'orders' && (
        <div className="obs-orders-subbar obs-mobile-hide-in-detail">
          <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
            {ORDER_STATUS_FILTERS.map((f) => (
              <button
                key={f.key || 'all'}
                type="button"
                aria-pressed={orderStatus === f.key}
                className={`obs-subview-pill${orderStatus === f.key ? ' active' : ''}`}
                onClick={() => setOrderStatus(f.key)}
              >
                {f.label}
              </button>
            ))}
            {roster && (
              <select
                aria-label="按团队角色筛选"
                className="input obs-role-select"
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
          </div>
          <Button size="sm" variant="quiet" onClick={() => openPlaybook('secretary')}>
            查看团队说明书
          </Button>
        </div>
      )}

      {/* Branch A: Cross-day Auto-Tidy & Auto-Created Things Review (inside the single 自动收拾 pill) */}
      {mode === 'story' && audience === 'tidy' ? (
        <ObserveTidyTab />
      ) : mode === 'raw' ? (
        /* Branch B: Geek Raw Telemetry & 24h Rhythm View */
        <ObserveActivityTab
          date={date}
          tracedExecId={tracedExecId}
          onDateChange={onDateChange}
          onTraceExecChange={(execId) => {
            onTraceExecChange(execId)
            if (!execId) setManualMode('raw')
          }}
          hideDateToolbar
        />
      ) : (
        /* Branch C: Unified Master-Detail Story + Execution & Prompt Assembly X-Ray */
        <>
          {day.phase === 'failed' && audience !== 'orders' && (
            <div className="obs-problem" role="alert">
              <span>{day.problem}</span>
              <Button size="sm" onClick={reloadAll}>
                重试
              </Button>
            </div>
          )}

          {day.phase === 'loading' && !day.data && audience !== 'orders' && (
            <Sheet pad>
              <p className="row muted">
                <Spinner /> 正在读取 {date} 的系统活动与执行记录…
              </p>
            </Sheet>
          )}

          {/* Compact 4-tile Day Pulse (shown on daily views; omitted on cross-day Orders to avoid conflicting totals) */}
          {day.data && audience !== 'orders' && (
            <div className="obs-overview obs-mobile-hide-in-detail" role="group" aria-label="当日概览">
              <div className="obs-tile">
                <span className="k">当日动态</span>
                <span className="v">{dayStories.length} 件事</span>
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
                onClick={() => selectAudience(audience === 'issue' ? 'all' : 'issue')}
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
          )}

          {/* Master-Detail Split Workspace */}
          {(day.data || audience === 'orders') && (
            <div className={`obs-split${mobileDetailOpen ? ' mobile-detail-open' : ''}`}>
              <div className="obs-story-col" role="region" aria-label="动态故事列表">
                {audience === 'orders' && orders.phase === 'loading' && visibleStories.length === 0 ? (
                  <div className="obs-story-empty">
                    <p className="row muted">
                      <Spinner /> 正在加载近期交办记录…
                    </p>
                  </div>
                ) : visibleStories.length === 0 ? (
                  <div className="obs-story-empty">
                    <Empty>
                      {audience === 'orders'
                        ? '暂无匹配的交办记录。在首页向阿序交代一句话，每笔交办与 Prompt 组装都会出现在这里。'
                        : dayStories.length === 0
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
                          onClick={() => openStoryItem(item.id, true)}
                        >
                          <div className="obs-story-card-top">
                            <span className={`obs-story-cat-icon cat-${item.category}`} aria-hidden="true">
                              {categoryIcon(item.category, item.kind)}
                            </span>
                            <div className="obs-story-badges">
                              {item.order?.orderCode && (
                                <span className="obs-story-badge obs-mono">{item.order.orderCode}</span>
                              )}
                              {item.badges.slice(0, 2).map((b, i) => (
                                <span key={i} className="obs-story-badge">
                                  {b}
                                </span>
                              ))}
                            </div>
                            <span className="obs-story-time">
                              <Clock size={11} />
                              {audience === 'orders'
                                ? formatShortWhen(item.at, tz)
                                : clockTime(item.at, day.data?.timezone || tz)}
                            </span>
                          </div>

                          <div className="obs-story-title">{item.title}</div>
                          <div className="obs-story-sub">{item.subtitle}</div>

                          <div className="obs-story-foot">
                            <Tag tone={item.verdictTone}>{item.verdictLabel}</Tag>
                            <span className="obs-story-foot-right">
                              {metaLine && <span className="obs-story-meta obs-mono">{metaLine}</span>}
                              <ChevronRight size={14} className="obs-story-chevron obs-mobile-only" aria-hidden="true" />
                            </span>
                          </div>
                        </button>
                      )
                    })}
                  </div>
                )}

                {audience !== 'orders' && (day.data?.omittedEvents ?? 0) > 0 && (
                  <div className="obs-story-more">
                    <Button size="sm" disabled={day.more === 'loading'} onClick={day.loadMore}>
                      {day.more === 'loading'
                        ? '正在加载…'
                        : `再加载更多（还有 ${day.data?.omittedEvents} 条底层记录）`}
                    </Button>
                  </div>
                )}
              </div>

              <div className="obs-xray-col">
                <div className="obs-mobile-back-bar" role="navigation" aria-label="移动端详情返回栏">
                  <button
                    type="button"
                    className="obs-mobile-back-btn"
                    onClick={closeMobileDetail}
                  >
                    <ChevronLeft size={16} />
                    <span>返回动态列表</span>
                  </button>
                  {visibleStories.length > 1 && selectedIndex >= 0 && (
                    <div className="obs-mobile-stepper">
                      <span className="tiny muted obs-mono">
                        {selectedIndex + 1} / {visibleStories.length}
                      </span>
                      <Button
                        size="sm"
                        variant="quiet"
                        aria-label="上一条动态"
                        disabled={selectedIndex <= 0}
                        icon={<ChevronLeft size={14} />}
                        onClick={() => stepSelectedStory(-1)}
                      />
                      <Button
                        size="sm"
                        variant="quiet"
                        aria-label="下一条动态"
                        disabled={selectedIndex >= visibleStories.length - 1}
                        icon={<ChevronRight size={14} />}
                        onClick={() => stepSelectedStory(1)}
                      />
                    </div>
                  )}
                </div>
                <ExecutionXRay
                  story={selectedStory}
                  onReload={reloadAll}
                  onTraceExec={(execId) => {
                    onTraceExecChange(execId)
                  }}
                />
              </div>
            </div>
          )}

          {audience !== 'orders' && Array.isArray(day.data?.gaps) && day.data.gaps.length > 0 && (
            <div className="obs-story-footer-note obs-mobile-hide-in-detail">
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
    </div>
  )
}
