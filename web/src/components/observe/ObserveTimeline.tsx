import { useMemo } from 'react'
import { Link } from 'react-router'
import { ChevronDown, ChevronRight, Undo2 } from 'lucide-react'
import { clockTime } from '../../domain/time'
import { eventDiagnostic, formatCallDiagnostic, formatCost, functionLabel, isEventProblem, type ActivityEvent } from '../../domain/observe'
import {
  periodOfTimestamp,
  type DayPeriod,
  type HourlyBackgroundBand,
  type ObserveStoryItem,
} from '../../domain/observeStory'
import type { DayActivityState } from '../../store/observe'
import { Button, Empty, Sheet, Tag } from '../ui'
import { storySecondaryLine } from './storySecondaryLine'

const PERIOD_ORDER: DayPeriod[] = ['晚上', '下午', '上午', '凌晨']

type TimelineEntry =
  | { kind: 'story'; id: string; sortAt: number; period: DayPeriod; story: ObserveStoryItem }
  | { kind: 'band'; id: string; sortAt: number; period: DayPeriod; band: HourlyBackgroundBand }

export function ObserveTimeline({
  date, day, events, effectiveTz, directTimelineStories, hourlyBands, expandedHours, setExpandedHours,
  openStoryTrace, openBandCallTrace, onHourFilterChange, onRawModeChange, undoingId, handleUndo,
}: {
  date: string
  day: DayActivityState
  events: ActivityEvent[]
  effectiveTz: string
  directTimelineStories: ObserveStoryItem[]
  hourlyBands: HourlyBackgroundBand[]
  expandedHours: Record<number, boolean>
  setExpandedHours: React.Dispatch<React.SetStateAction<Record<number, boolean>>>
  openStoryTrace: (story: ObserveStoryItem, list: ObserveStoryItem[]) => void
  openBandCallTrace: (event: ActivityEvent, band: HourlyBackgroundBand) => void
  onHourFilterChange: (hour: number | null) => void
  onRawModeChange: (raw: boolean) => void
  undoingId: string | null
  handleUndo: (actionId: string, message: string) => Promise<void>
}) {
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

  if (!day.data) return null

  return (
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
                                    {ev.evidence.smoke && <Tag tone="info">测试</Tag>}{' '}
                                    {functionLabel(ev.function)}
                                    {ev.evidence.model ? ` · ${ev.evidence.model}` : ''}
                                    {isEventProblem(ev) && <span className="obs-row-diagnostic">{formatCallDiagnostic(eventDiagnostic(ev))}</span>}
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
                        {s.isSmoke && <Tag tone="info">测试</Tag>}
                        <span className="obs-row-title">{s.title}</span>
                      </div>
                      {metaLine && <div className="obs-row-meta">{metaLine}</div>}
                  {s.hasIssue && s.diagnosticDetail && <div className="obs-row-diagnostic">{s.diagnosticDetail}</div>}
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
  )
}
