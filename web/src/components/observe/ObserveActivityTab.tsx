import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { ArrowUpRight, ChevronLeft, ChevronRight, GitBranch, Layers, RotateCw, Undo2, X } from 'lucide-react'
import { findThing, thingTitle } from '../../domain/things'
import { civilDate, clockTime, formatCivil } from '../../domain/time'
import {
  accountingLabel,
  activityKindLabel,
  activityKindOrder,
  canOfferUndo,
  eventResolutionGuide,
  formatCost,
  formatDurationMs,
  formatTokens,
  functionLabel,
  gapLabel,
  isEmbeddingFunction,
  isEventDeferred,
  isEventProblem,
  isTerminalRecovery,
  isTransientScheduleYield,
  outcomeBadge,
  reasonLabel,
  replacementLabel,
  recoveryStateLabel,
  shiftCivilDate,
  type ActivityEvent,
  type ActivityEventKind,
} from '../../domain/observe'
import { useStore } from '../../store/context'
import { useDayActivity } from '../../store/observe'
import { useToast } from '../../store/toast'
import { Chip } from '../controls'
import { Button, Empty, Fold, Sheet, Spinner, Tag } from '../ui'
import { ActivityMixBar } from './ObserveCharts'

export function ObserveActivityTab({
  date,
  hour = null,
  initialOnlyIssues = false,
  tracedExecId,
  onDateChange,
  onClearHour,
  onTraceExecChange,
  hideDateToolbar = false,
}: {
  date: string
  hour?: number | null
  initialOnlyIssues?: boolean
  tracedExecId: string
  onDateChange: (nextDate: string) => void
  onClearHour?: () => void
  onTraceExecChange: (execId: string | null) => void
  hideDateToolbar?: boolean
}) {
  const { state, undo } = useStore()
  const toast = useToast()
  const navigate = useNavigate()
  const tz = state.settings.timezone ?? 'UTC'
  const today = civilDate(0, tz)
  const yesterday = civilDate(-1, tz)
  const { phase, data, problem, more, moreProblem, loadMore, reload } = useDayActivity(date, true, hour)

  const [kindFilter, setKindFilter] = useState<ActivityEventKind | 'all'>('all')
  const [functionFilter, setFunctionFilter] = useState<string | null>(null)
  const [issueModeState, setIssueModeState] = useState<{ base: boolean; value: 'all' | 'failures' | 'issues' }>({
    base: initialOnlyIssues,
    value: initialOnlyIssues ? 'failures' : 'all',
  })
  const issueMode = issueModeState.base === initialOnlyIssues ? issueModeState.value : (initialOnlyIssues ? 'failures' : 'all')
  const setIssueMode = (next: 'all' | 'failures' | 'issues') => {
    setIssueModeState({ base: initialOnlyIssues, value: next })
  }
  const [includeEmbeddings, setIncludeEmbeddings] = useState(false)
  const [undoingId, setUndoingId] = useState<string | null>(null)
  const eventsSheetRef = useRef<HTMLDivElement | null>(null)
  const traceExecution = tracedExecId || null

  const changeDate = (next: string) => {
    setFunctionFilter(null)
    onDateChange(next)
  }

  useEffect(() => {
    if (hideDateToolbar) return
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return
      const el = e.target as HTMLElement | null
      if (!el || ['INPUT', 'TEXTAREA', 'SELECT', 'BUTTON'].includes(el.tagName) || el.isContentEditable) return
      if (e.key === 'ArrowLeft') {
        e.preventDefault()
        setFunctionFilter(null)
        onDateChange(shiftCivilDate(date, -1))
      } else if (e.key === 'ArrowRight' && date < today) {
        e.preventDefault()
        setFunctionFilter(null)
        onDateChange(shiftCivilDate(date, 1))
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [date, hideDateToolbar, onDateChange, today])

  const jumpToEvents = () => {
    eventsSheetRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  }

  const events = useMemo(() => (Array.isArray(data?.events) ? data.events : []), [data])

  const counts = useMemo(() => {
    if (data?.summary) {
      return {
        failures: data.summary.failures,
        deferrals: data.summary.deferrals,
        overflows: data.summary.overflows,
      }
    }
    let failures = 0
    let deferrals = 0
    for (const e of events) {
      if (isEventProblem(e)) failures++
      if (isEventDeferred(e)) deferrals++
    }
    return { failures, deferrals, overflows: 0 }
  }, [data, events])

  const embeddingCount = useMemo(
    () => events.filter((e) => (e.kind === 'call' || e.kind === 'usage') && isEmbeddingFunction(e.function)).length,
    [events],
  )
  const hasNonEmbedding = events.length > embeddingCount

  const visibleEvents = useMemo(() => {
    const filterEmbedding =
      !includeEmbeddings &&
      hasNonEmbedding &&
      !traceExecution &&
      issueMode === 'all' &&
      (!functionFilter || !isEmbeddingFunction(functionFilter))
    return events.filter((e) => {
      if (traceExecution && e.executionId !== traceExecution && e.rootExecutionId !== traceExecution) return false
      if (functionFilter && e.function !== functionFilter) return false
      if (kindFilter !== 'all' && e.kind !== kindFilter) return false
      if (issueMode === 'failures' && !isEventProblem(e)) return false
      if (issueMode === 'issues' && !isEventProblem(e) && !isEventDeferred(e)) return false
      if (filterEmbedding && (e.kind === 'call' || e.kind === 'usage') && isEmbeddingFunction(e.function) && !isEventProblem(e)) {
        return false
      }
      return true
    })
  }, [events, functionFilter, hasNonEmbedding, includeEmbeddings, issueMode, kindFilter, traceExecution])

  const openCallTrace = (ev: ActivityEvent) => {
    const usageId = ev.evidence.usageId ?? (ev.kind === 'usage' ? ev.eventId : null)
    const callId = ev.kind === 'call' ? ev.eventId : null
    const backQs = new URLSearchParams()
    backQs.set('raw', '1')
    backQs.set('date', date)
    if (hour !== null && hour !== undefined) backQs.set('hour', String(hour))
    if (traceExecution) backQs.set('exec', traceExecution)
    const backTo = `/observe?${backQs.toString()}`
    const qs = new URLSearchParams()
    if (callId) qs.set('call', callId)
    qs.set('from', backTo)
    const url = usageId
      ? `/observe/trace/${encodeURIComponent(usageId)}?${qs.toString()}`
      : `/observe/trace?${qs.toString()}`
    navigate(url, {
      state: {
        backTo,
        initialTab: isEventProblem(ev) || isEventDeferred(ev) ? 'evidence' : ev.kind === 'call' && !ev.evidence.usageId ? 'prompt' : 'evidence',
      },
    })
  }

  const handleUndo = async (actionId: string) => {
    setUndoingId(actionId)
    const ok = await undo(actionId)
    setUndoingId(null)
    if (ok) {
      toast.show('已撤销这项操作')
      reload()
    }
  }

  return (
    <div className="stack">
      {!hideDateToolbar && (
        <div className="obs-date-bar">
          <div className="obs-date-stepper">
            <Button
              size="sm"
              variant="quiet"
              aria-label="前一天"
              icon={<ChevronLeft size={16} />}
              onClick={() => changeDate(shiftCivilDate(date, -1))}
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
                  if (e.target.value) changeDate(e.target.value)
                }}
              />
            </label>
            <Button
              size="sm"
              variant="quiet"
              aria-label="后一天"
              disabled={date >= today}
              icon={<ChevronRight size={16} />}
              onClick={() => changeDate(shiftCivilDate(date, 1))}
            />
          </div>
          <div className="obs-date-quick">
            <button
              type="button"
              className={`obs-text-btn${date === yesterday ? ' active' : ''}`}
              onClick={() => changeDate(yesterday)}
            >
              昨天
            </button>
            <button
              type="button"
              className={`obs-text-btn${date === today ? ' active' : ''}`}
              onClick={() => changeDate(today)}
            >
              今天
            </button>
            <Button
              size="sm"
              variant="quiet"
              aria-label={phase === 'loading' ? '刷新中' : '刷新'}
              disabled={phase === 'loading'}
              icon={<RotateCw size={14} className={phase === 'loading' ? 'obs-spin' : undefined} />}
              onClick={reload}
            />
          </div>
        </div>
      )}

      {phase === 'failed' && (
        <div className="obs-problem" role="alert">
          <span>{problem}</span>
          <Button size="sm" onClick={reload}>
            重试
          </Button>
        </div>
      )}

      {phase === 'loading' && !data && (
        <Sheet pad>
          <p className="row obs-meta-text">
            <Spinner /> 正在读取 {date} 的原始事件表…
          </p>
        </Sheet>
      )}

      {data && (
        <>
          <div className="obs-raw-summary-line">
            <span>
              共 <strong>{(data.eventCount ?? events.length).toLocaleString('zh-CN')}</strong> 条记录 · 调用{' '}
              <strong>{data.cost?.invocations ?? 0}</strong> 次 · 实付{' '}
              <strong className="obs-mono">{formatCost(data.cost?.settled ?? 0)}</strong>
              {(data.cost?.heldReservations ?? 0) > 0 ? ` · 预留 ${formatCost(data.cost.heldReservations)}` : ''}
            </span>
            <span className="obs-meta-text">
              {counts.failures > 0
                ? `异常 ${counts.failures} · 让行 ${counts.deferrals}`
                : counts.deferrals > 0
                  ? `全部正常 · 让行 ${counts.deferrals}`
                  : '无异常'}
            </span>
          </div>

          {hour !== null && hour !== undefined && (
            <div className="obs-trace-banner" role="status">
              <span>
                已按小时筛选：第 <strong className="obs-mono">{String(hour).padStart(2, '0')}:00</strong> 小时段（共{' '}
                {data.eventCount} 条记录）
              </span>
              {onClearHour && (
                <Button size="sm" variant="quiet" icon={<X size={13} />} onClick={onClearHour}>
                  查看全天
                </Button>
              )}
            </div>
          )}

          {(data.cost?.byFunction?.length ?? 0) > 0 && issueMode !== 'failures' && !traceExecution && hour === null && (
            <Sheet title={<h3>按功能筛选</h3>} aside={<span className="obs-meta-text">点击任一行过滤下方明细</span>}>
              <div className="list">
                {data.cost.byFunction.map((fn) => {
                  const active = functionFilter === fn.function
                  return (
                    <button
                      key={fn.function}
                      type="button"
                      className={`item obs-fn-row${active ? ' active' : ''}`}
                      aria-pressed={active}
                      onClick={() => {
                        setFunctionFilter(active ? null : fn.function)
                        if (!active) jumpToEvents()
                      }}
                    >
                      <div className="grow">
                        <div className="item-title">{functionLabel(fn.function)}</div>
                        <div className="obs-row-meta">
                          {fn.invocations} 次调用（返回 {fn.returned}） · 输入 {formatTokens(fn.inputTokens)} / 输出{' '}
                          {formatTokens(fn.outputTokens)}
                          {fn.unknownCost > 0 ? ` · ${fn.unknownCost} 次花费未知` : ''}
                        </div>
                      </div>
                      <span className="obs-row-cost obs-mono">{formatCost(fn.settled)}</span>
                    </button>
                  )
                })}
              </div>
            </Sheet>
          )}

          <ActivityMixBar kinds={data.kinds} total={data.eventCount} />

          <div ref={eventsSheetRef} className="obs-filters" role="group" aria-label="按类型筛选活动">
            <Chip on={kindFilter === 'all'} onToggle={() => setKindFilter('all')}>
              全部（{data.eventCount}）
            </Chip>
            {activityKindOrder.map((kind) => {
              const n = data.kinds[kind] ?? 0
              if (n === 0 && kindFilter !== kind) return null
              return (
                <Chip key={kind} on={kindFilter === kind} onToggle={() => setKindFilter(kindFilter === kind ? 'all' : kind)}>
                  {activityKindLabel[kind]}（{n}）
                </Chip>
              )
            })}
            <Chip
              on={issueMode === 'failures'}
              onToggle={() => setIssueMode(issueMode === 'failures' ? 'all' : 'failures')}
            >
              只看异常（{counts.failures}）
            </Chip>
            <Chip
              on={issueMode === 'issues'}
              onToggle={() => setIssueMode(issueMode === 'issues' ? 'all' : 'issues')}
            >
              含让行等待
            </Chip>
            {embeddingCount > 0 && hasNonEmbedding && (
              <Chip on={includeEmbeddings} onToggle={() => setIncludeEmbeddings((v) => !v)}>
                含向量索引（{embeddingCount}）
              </Chip>
            )}
            {functionFilter && (
              <Chip on onToggle={() => setFunctionFilter(null)}>
                功能：{functionLabel(functionFilter)} ×
              </Chip>
            )}
          </div>

          {issueMode === 'failures' && (
            <div className="obs-trace-banner" role="status">
              <span>
                已筛选当日异常记录：显示 <strong>{visibleEvents.length}</strong> 条（均为当日已记录的失败/未知调用，点开可看报错详情与建议；需要手动重试的卡住任务会直接显示在顶部红色横幅）
                {data.omittedEvents > 0 ? ` · 还有 ${data.omittedEvents} 条更早记录可点下方加载` : ''}
              </span>
              <Button size="sm" variant="quiet" icon={<X size={13} />} onClick={() => setIssueMode('all')}>
                显示全部
              </Button>
            </div>
          )}

          {traceExecution && (
            <div className="obs-trace-banner" role="status">
              <span>
                <GitBranch size={14} style={{ verticalAlign: '-2px', marginRight: 6 }} />
                正在按执行 ID 关联查看：<span className="obs-mono">{traceExecution.slice(0, 8)}</span>（共{' '}
                {visibleEvents.length} 条记录）
              </span>
              <Button size="sm" variant="quiet" icon={<X size={13} />} onClick={() => onTraceExecChange(null)}>
                清除关联筛选
              </Button>
            </div>
          )}

          <Sheet
            title={<h3>底层原始事件明细</h3>}
            aside={<span className="obs-meta-text">倒序 · 显示 {visibleEvents.length} 条</span>}
          >
            {visibleEvents.length === 0 ? (
              <Empty>
                {data.eventCount === 0 ? `${date} 这一天没有记录到系统活动。` : '当前筛选条件下没有匹配的记录。'}
              </Empty>
            ) : (
              <div className="list">
                {visibleEvents.map((ev) => (
                  <ActivityRow
                    key={`${ev.kind}:${ev.eventId}`}
                    event={ev}
                    timezone={data.timezone || tz}
                    undoing={undoingId === ev.eventId}
                    resolveThingTitle={(id) => {
                      const found = findThing(state, id)
                      return found ? thingTitle(found) : undefined
                    }}
                    onTrace={(execId) => onTraceExecChange(execId)}
                    onInspect={() => openCallTrace(ev)}
                    onUndo={(id) => void handleUndo(id)}
                  />
                ))}
              </div>
            )}
            {data.omittedEvents > 0 && (
              <div className="obs-page-footer row">
                <Button size="sm" disabled={more === 'loading'} onClick={loadMore}>
                  {more === 'loading' ? '正在加载…' : `再加载更多（还有 ${data.omittedEvents} 条）`}
                </Button>
                {more === 'failed' && (
                  <span className="obs-warn-text" role="alert">
                    {moreProblem}
                  </span>
                )}
              </div>
            )}
          </Sheet>

          {(data.gaps?.length ?? 0) > 0 && (
            <Sheet>
              <Fold title="已知记录缺口说明" summary={`${data.gaps.length} 条`}>
                <ul className="obs-gaps">
                  {data.gaps.map((g, i) => (
                    <li key={i}>{gapLabel(g)}</li>
                  ))}
                </ul>
              </Fold>
            </Sheet>
          )}
        </>
      )}
    </div>
  )
}

function ActivityRow({
  event,
  timezone,
  undoing,
  resolveThingTitle,
  onTrace,
  onInspect,
  onUndo,
}: {
  event: ActivityEvent
  timezone: string
  undoing: boolean
  resolveThingTitle: (id: string) => string | undefined
  onTrace: (execId: string) => void
  onInspect: () => void
  onUndo: (actionId: string) => void
}) {
  const ev = event.evidence
  const replacement = event.kind === 'call' && replacementLabel({ ...ev, errorCode: event.reason })
  const badge = replacement
    ? { text: replacement, tone: 'neutral' as const }
    : isTransientScheduleYield(event)
      ? { text: '让行', tone: 'neutral' as const }
      : outcomeBadge(event.outcome)
  const reason = reasonLabel(event.reason)
  const items = Array.isArray(ev.items) ? ev.items : []
  const thingIds = [...new Set([...items, ...(ev.thing ? [ev.thing] : []), ...(ev.item ? [ev.item] : [])])]
  const showUndo = canOfferUndo(event)
  const canInspect = event.kind === 'call' || Boolean(ev.usageId)

  const baseHeadline =
    event.kind === 'action' || event.kind === 'undo' || event.kind === 'decision'
      ? event.summary || functionLabel(event.function)
      : `${functionLabel(event.function)}${event.summary && event.summary !== event.function ? ` · ${event.summary}` : ''}`
  const headline = ev.smoke && !baseHeadline.startsWith('测试') ? `测试 · ${baseHeadline}` : baseHeadline

  const metaParts: string[] = []
  if (event.kind === 'action') metaParts.push(`来源 ${functionLabel(event.function)}`)
  if (ev.provider || ev.model) metaParts.push([ev.provider, ev.model].filter(Boolean).join(' / '))
  if (ev.prompt) metaParts.push(`模板 ${ev.prompt}`)
  if (ev.accounting) metaParts.push(accountingLabel(ev.accounting))
  if (ev.inputTokens !== undefined || ev.outputTokens !== undefined) {
    metaParts.push(`${formatTokens(ev.inputTokens)} / ${formatTokens(ev.outputTokens)} tok`)
  }
  if (ev.durationMs !== undefined) metaParts.push(formatDurationMs(ev.durationMs))
  if (ev.heldReservation !== undefined && ev.heldReservation > 0) metaParts.push(`预留 ${formatCost(ev.heldReservation)}`)
  if (ev.attempt !== undefined && ev.attemptLimit !== undefined) metaParts.push(`第 ${ev.attempt}/${ev.attemptLimit} 次`)
  if (ev.count !== undefined) metaParts.push(`× ${ev.count}`)
  if (ev.changes !== undefined) metaParts.push(`变更 ${ev.changes} 行`)
  if (ev.class) metaParts.push(ev.class)

  const reasonParts = [
    reason,
    ev.recoveryReason ? reasonLabel(ev.recoveryReason) : '',
    ev.applicationReason ? reasonLabel(ev.applicationReason) : '',
  ].filter(Boolean)
  const guide =
    isEventProblem(event) || isEventDeferred(event)
      ? eventResolutionGuide(event.reason || ev.recoveryReason || '', event.outcome, ev.errorDetail)
      : null

  return (
    <div className="item">
      <div className="grow stack-sm" style={{ gap: 6 }}>
        <div className="obs-event-head">
          <div className="obs-event-title">
            <span className="obs-meta-text">{activityKindLabel[event.kind]}</span>
            <Tag tone={badge.tone}>{badge.text}</Tag>
            {ev.smoke && <Tag tone="info">测试</Tag>}
            <span className="item-title">{headline}</span>
            {ev.unsupportedFallback !== undefined && <Tag tone="info">兼容模式</Tag>}
            {ev.recoveryState && (
              <Tag tone={isTerminalRecovery(ev.recoveryState) ? 'danger' : 'neutral'}>
                {recoveryStateLabel(ev.recoveryState)}
              </Tag>
            )}
          </div>
          <div className="row" style={{ gap: 10 }}>
            {(event.kind === 'call' || event.kind === 'usage') && (
              <span className="obs-row-cost obs-mono">
                {formatCost(event.cost, event.costKnown)}
                {ev.costEstimated ? '（估）' : ''}
              </span>
            )}
            <span className="obs-row-time obs-mono">{clockTime(event.at, timezone)}</span>
          </div>
        </div>

        {metaParts.length > 0 && <div className="obs-row-meta">{metaParts.join(' · ')}</div>}
        {reasonParts.length > 0 && <div className="obs-row-meta">原因：{reasonParts.join('；')}</div>}
        {guide && (
          <div className="obs-row-meta">
            <strong>{guide.headline}</strong> · {guide.actionText}
          </div>
        )}

        <div className="obs-event-actions">
          {canInspect && (
            <button type="button" className="obs-action-link" onClick={onInspect}>
              <Layers size={13} />
              <span>打开解剖台</span>
            </button>
          )}
          {event.executionId && (
            <button type="button" className="obs-action-link" onClick={() => onTrace(event.executionId!)}>
              <GitBranch size={13} />
              <span>追踪同次执行</span>
            </button>
          )}
          {thingIds.map((id) => {
            const label = resolveThingTitle(id)
            if (!label) {
              return (
                <span key={id} className="obs-meta-text">
                  原事项已删除（{id.slice(0, 6)}）
                </span>
              )
            }
            return (
              <Link key={id} className="obs-action-link" to={`/t/${id}`}>
                <span>事项：{label}</span>
                <ArrowUpRight size={13} />
              </Link>
            )
          })}
          {ev.claim && (
            <Link className="obs-action-link" to={`/library?m=${encodeURIComponent(ev.claim)}`}>
              <span>查看记忆{ev.claimVersion ? `（v${ev.claimVersion}）` : ''}</span>
              <ArrowUpRight size={13} />
            </Link>
          )}
          {showUndo && (
            <Button size="sm" variant="quiet" disabled={undoing} icon={<Undo2 size={13} />} onClick={() => onUndo(event.eventId)}>
              {undoing ? '正在撤销…' : '撤销'}
            </Button>
          )}
        </div>
      </div>
    </div>
  )
}
