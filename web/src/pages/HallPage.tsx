import { useEffect, useLayoutEffect, useMemo, useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { Check, ChevronRight, MapPin, Sparkles } from 'lucide-react'
import { NowSheet } from '../components/NowPanel'
import { Secretary } from '../components/Secretary'
import { TeamActivity } from '../components/TeamActivity'
import { TimezoneHint } from '../components/TimezoneHint'
import { dailyFocusItems, leadOf, todayColumn, type DateRow, type TodayColumn } from '../domain/hall'
import type { RoleBadgeData } from '../domain/team'
import { isOpenTask } from '../domain/things'
import { clockTime } from '../domain/time'
import type { Task } from '../domain/types'
import { api } from '../store/api'
import { useStore } from '../store/context'
import { useShell } from '../store/shell'
import { useInProgress, useSchedule } from '../store/schedule'
import { DateSheet, TodayWall } from './HallToday'
import { ProjectWall, WorkPoolWall } from './HallWork'

function greetingOf(now: number, timezone: string): string {
  let hour: number
  try {
    hour = Number(new Intl.DateTimeFormat('en-US', { hour: '2-digit', hourCycle: 'h23', timeZone: timezone }).format(new Date(now))) % 24
  } catch {
    hour = new Date(now).getUTCHours()
  }
  if (hour < 6) return '夜深了'
  if (hour < 11) return '早上好'
  if (hour < 14) return '中午好'
  if (hour < 18) return '下午好'
  return '晚上好'
}

/* ---------- Top Greeting + Daily Launchpad Hero ---------- */

function untilText(at: string, now: number): string {
  const minutes = Math.round((new Date(at).getTime() - now) / 60_000)
  if (minutes <= 0) return '到点了'
  if (minutes < 60) return `还有 ${minutes} 分钟`
  const hours = Math.floor(minutes / 60)
  return hours < 24 ? `还有 ${hours} 小时` : ''
}

interface HallSuggestion {
  id: string
  kind: string
  title: string
  reason: string
  projectId?: string
  taskId?: string
}

function ProactiveLine() {
  const [items, setItems] = useState<HallSuggestion[]>([])
  useEffect(() => {
    let alive = true
    api<{ items?: HallSuggestion[] }>('/v1/workspace/suggestions?status=active')
      .then((res) => {
        if (alive && Array.isArray(res?.items)) setItems(res.items.slice(0, 3))
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [])
  if (items.length === 0) return null
  return (
    <div className="hall-proactive-stack" role="region" aria-label="主动场景建议">
      {items.map((item) => {
        const target = item.projectId ? `/t/${item.projectId}` : item.taskId ? `/t/${item.taskId}` : ''
        return (
          <div key={item.id} className="hall-proactive-line">
            <span className="hall-proactive-icon" aria-hidden="true">
              {item.kind === 'arrival' ? <MapPin size={14} /> : <Sparkles size={14} />}
            </span>
            <span className="hall-proactive-copy">
              <strong>{item.title}</strong>
              {item.reason && <span className="muted"> · {item.reason}</span>}
            </span>
            <span className="hall-proactive-line-acts">
              {target && (
                <Link className="hall-btn solid" to={target}>
                  打开
                </Link>
              )}
              <button
                type="button"
                className="hall-btn quiet"
                onClick={() => {
                  const id = item.id
                  setItems((prev) => prev.filter((x) => x.id !== id))
                  void api(`/v1/workspace/suggestions/${encodeURIComponent(id)}/dismiss`, {}).catch(() => {})
                }}
              >
                知道了
              </button>
            </span>
          </div>
        )
      })}
    </div>
  )
}

function HallGreeting({ onOpenNow }: { onOpenNow: () => void }) {
  const timezone = useStore().state.settings.timezone ?? 'UTC'
  const { situation, openSituation, refreshSituation } = useShell()
  const [now, setNow] = useState(() => Date.now())

  useEffect(() => {
    void refreshSituation()
  }, [refreshSituation])

  useEffect(() => {
    const t = window.setInterval(() => setNow(Date.now()), 60_000)
    return () => window.clearInterval(t)
  }, [])

  const greeting = greetingOf(now, timezone)
  const date = new Date(now).toLocaleDateString('zh-CN', { timeZone: timezone, month: 'long', day: 'numeric', weekday: 'long' })
  const whereText = situation?.where.summary?.trim()
  const whatText = situation?.what.summary?.trim()
  const pillParts = [whereText, whatText].filter(Boolean)

  return (
    <header className="hall-greeting">
      <h1 className="hall-greeting-title">
        {greeting}
        <span className="hall-greeting-date"> · {date}</span>
      </h1>
      <div className="hall-greeting-pills">
        {situation && (
          <button
            type="button"
            className={`hall-sit-pill${situation.where.pinned || situation.what.pinned ? ' pinned' : ''}`}
            onClick={openSituation}
            title="查看或固定此刻地点与专注事项"
          >
            <MapPin size={13} aria-hidden="true" />
            <span className="hall-sit-pill-text">{pillParts.length > 0 ? pillParts.join(' · ') : '此刻现场'}</span>
            <ChevronRight size={13} aria-hidden="true" />
          </button>
        )}
        <button type="button" className="hall-sit-pill" onClick={onOpenNow} title="查看全局交接说明与全部期限">
          <span>交接与日程</span>
          <ChevronRight size={13} aria-hidden="true" />
        </button>
      </div>
    </header>
  )
}

const LAUNCH_PROMPTS = [
  { label: '排今天的时间表', fill: '结合我今天的日程和项目进展，帮我排一下今天先做什么、准备怎么干？' },
  { label: '把最要紧的事拆成步骤', fill: '帮我把今天最要紧的事拆成能立刻动手的 3 个具体步骤' },
] as const

/**
 * Daily Launchpad Hero ("今天要干啥 + 准备怎么干"):
 * 1) Most important lead + top actionable daily focus strip with 1-click done & "拆步骤"
 * 2) Single-line proactive suggestion (max 1)
 * 3) Front-door Secretary composer with speaker identity
 */
function Desk({
  compact,
  full,
  inProgressTasks,
}: {
  compact: boolean
  full: TodayColumn
  inProgressTasks: Task[]
}) {
  const { state, dispatchUndoable } = useStore()
  const timezone = state.settings.timezone ?? 'UTC'
  const { draft, prefill, registerSlash, roster } = useShell()
  const [now, setNow] = useState(() => Date.now())
  const [open, setOpen] = useState<DateRow>()

  useEffect(() => {
    const t = window.setInterval(() => setNow(Date.now()), 60_000)
    return () => window.clearInterval(t)
  }, [])

  useLayoutEffect(() => registerSlash(() => prefill('desk', draft('desk'))), [draft, prefill, registerSlash])

  const lead = leadOf(full)
  const focus = useMemo(() => dailyFocusItems(full, state, inProgressTasks, lead?.title, 3), [full, inProgressTasks, lead?.title, state])
  const frontDoorSpeaker: RoleBadgeData | undefined = roster?.frontDoor
    ? {
        key: roster.frontDoor.key,
        name: roster.frontDoor.name,
        title: roster.frontDoor.title,
        color: roster.frontDoor.badgeColor,
      }
    : undefined

  return (
    <section className="hall-hero" aria-label="今日开工台">
      <div className="hall-desk">
        <div className="hall-launchpad-top">
          {lead ? (
            <section className={`hall-lead ${lead.kind}`} aria-label="最要紧">
              <div className="hall-lead-head">
                <span className="h-day">
                  <span className="hall-lead-pill">最要紧</span>
                  <span>先搞定这件</span>
                </span>
                <button
                  type="button"
                  className="hall-focus-plan"
                  onClick={() => prefill('desk', `帮我拆一下「${lead.title}」今天准备怎么一步步推进：`)}
                >
                  拆步骤
                </button>
              </div>
              {lead.to ? (
                <Link to={lead.to} className="h-body">
                  <span className="h-title">{lead.title}</span>
                  <span className="h-note">
                    {[lead.at && lead.kind === 'next' ? `今天 ${clockTime(lead.at, timezone)}` : '', lead.note, lead.at && lead.kind === 'next' ? untilText(lead.at, now) : ''].filter(Boolean).join(' · ')}
                  </span>
                </Link>
              ) : (
                <button type="button" className="h-body" onClick={() => lead.row && setOpen(lead.row)}>
                  <span className="h-title">{lead.title}</span>
                  <span className="h-note">
                    {[lead.at && lead.kind === 'next' ? `今天 ${clockTime(lead.at, timezone)}` : '', lead.note, lead.at && lead.kind === 'next' ? untilText(lead.at, now) : ''].filter(Boolean).join(' · ')}
                  </span>
                </button>
              )}
              {open && <DateSheet row={open} onClose={() => setOpen(undefined)} />}
            </section>
          ) : (
            <section className="hall-lead quiet" aria-label="最要紧">
              <span className="h-day">今天节奏很从容</span>
              <p className="h-title">没有赶时间的事，可以专心推进手头项目。</p>
            </section>
          )}

          {focus.length > 0 && (
            <div className="hall-focus-list" role="region" aria-label="接下来准备做">
              <span className="hall-focus-label">接下来准备做</span>
              <ul>
                {focus.map((item) => (
                  <li key={item.key} className="hall-focus-item">
                    {item.taskId ? (
                      <button
                        type="button"
                        className="hall-check small"
                        aria-label={`做完了：${item.title}`}
                        title="做完了"
                        onClick={() => dispatchUndoable({ type: 'setTaskStatus', id: item.taskId!, status: 'done' }, '做完了')}
                      >
                        <span className="ring">
                          <Check size={10} strokeWidth={2.5} aria-hidden="true" />
                        </span>
                      </button>
                    ) : (
                      <span className="hall-focus-dot" aria-hidden="true" />
                    )}
                    {item.to ? (
                      <Link to={item.to} className="hall-focus-title">
                        <span>{item.title}</span>
                        <span className="hall-focus-meta">
                          {[item.meta, item.projectName].filter(Boolean).join(' · ')}
                        </span>
                      </Link>
                    ) : (
                      <span className="hall-focus-title">
                        <span>{item.title}</span>
                        <span className="hall-focus-meta">{item.meta}</span>
                      </span>
                    )}
                    <button
                      type="button"
                      className="hall-focus-plan"
                      onClick={() => prefill('desk', `帮我拆一下「${item.title}」今天准备怎么一步步推进：`)}
                    >
                      拆步骤
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>

        <ProactiveLine />

        <Secretary variant={compact ? 'latest' : undefined} speaker={frontDoorSpeaker} />

        <div className="hall-starters" role="group" aria-label="快捷开场">
          <span className="hall-starters-hint">
            <Sparkles size={12} aria-hidden="true" />
            快捷开工
          </span>
          {LAUNCH_PROMPTS.map((q) => (
            <button
              key={q.label}
              type="button"
              className="hall-starter"
              onClick={() => prefill('desk', q.fill)}
            >
              {q.label}
            </button>
          ))}
          {!compact && (
            <span className="hall-kbd-tip">
              按 <kbd>/</kbd> 聚焦
            </span>
          )}
        </div>
      </div>
    </section>
  )
}

const STACKED = '(max-width: 1040px)'

function useStacked(): boolean {
  const [stacked, setStacked] = useState(() => window.matchMedia(STACKED).matches)
  useEffect(() => {
    const query = window.matchMedia(STACKED)
    const onChange = () => setStacked(query.matches)
    query.addEventListener('change', onChange)
    return () => query.removeEventListener('change', onChange)
  }, [])
  return stacked
}

export function HallPage() {
  const stacked = useStacked()
  const navigate = useNavigate()
  const { state } = useStore()
  const schedule = useSchedule()
  const inProgress = useInProgress()
  const [nowOpen, setNowOpen] = useState(false)
  const full = todayColumn(state, schedule.value)
  const openInProgress = useMemo(
    () => (inProgress.value?.items ?? []).filter((t) => state.tasks.some((s) => s.id === t.id && isOpenTask(s) && !s.due && !s.scheduled && !s.urgent)),
    [inProgress.value, state.tasks],
  )

  return (
    <div className="hall">
      <TimezoneHint />
      <HallGreeting onOpenNow={() => setNowOpen(true)} />
      <Desk compact={stacked} full={full} inProgressTasks={openInProgress} />
      {inProgress.phase === 'failed' && (
        <p className="hall-problem" role="alert">
          待办推荐没读出来：{inProgress.problem}
          <button type="button" className="link-btn" onClick={inProgress.retry}>重试</button>
        </p>
      )}
      <TeamActivity />
      <div className="hall-below">
        <div className="hall-left">
          <TodayWall compact={stacked} schedule={schedule} full={full} onOpenNow={() => setNowOpen(true)} />
        </div>
        <div className="hall-right">
          <WorkPoolWall />
          <ProjectWall />
        </div>
      </div>
      {nowOpen && (
        <NowSheet
          onClose={() => setNowOpen(false)}
          onOpen={(memoryId) => {
            setNowOpen(false)
            navigate(`/library?m=${encodeURIComponent(memoryId)}`)
          }}
        />
      )}
    </div>
  )
}
