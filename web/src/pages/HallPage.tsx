import { useEffect, useMemo, useState, type CSSProperties, type ReactNode } from 'react'
import { Link, useNavigate } from 'react-router'
import {
  AlertTriangle,
  ArrowUpRight,
  BellRing,
  CalendarClock,
  Check,
  ChevronRight,
  CircleAlert,
  CircleHelp,
  FolderKanban,
  Lightbulb,
  ListChecks,
  MapPin,
  Plus,
  Repeat,
  Sparkles,
  X,
} from 'lucide-react'
import { NowSheet } from '../components/NowPanel'
import { SideSheet } from '../components/Overlay'
import { RoleBadge } from '../components/RoleBadge'
import { Secretary } from '../components/Secretary'
import { TeamActivity } from '../components/TeamActivity'
import { TimezoneHint } from '../components/TimezoneHint'
import {
  dailyFocusItems,
  firstRows,
  groupProjectsByArea,
  ideaNote,
  ideaWall,
  isConflictRow,
  isDateRow,
  leadOf,
  projectCards,
  splitLate,
  todayColumn,
  todoOrder,
  withShopHealth,
  type ConflictRow,
  type DateRow,
  type NoticeRow as NoticeRowData,
  type ProjectViewCard,
  type TimeRow,
  type TodayColumn,
  type TodayRow,
} from '../domain/hall'
import { projectStatusLabel } from '../domain/labels'
import { entryKindLabel, type Schedule, type ScheduleEntry } from '../domain/schedule'
import type { RoleBadgeData, ShopsResponse } from '../domain/team'
import { isOpenTask } from '../domain/things'
import { clockTime, formatAgo, formatCivil, formatDateTime, formatWhen } from '../domain/time'
import type { State, Task } from '../domain/types'
import { api } from '../store/api'
import { useStore } from '../store/context'
import { useShell } from '../store/shell'
import type { Read } from '../store/now'
import { useInProgress, useSchedule } from '../store/schedule'
import { useToast } from '../store/toast'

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

/* ---------- Today ---------- */

function TaskRow({ row, withTime }: { row: TodayRow; withTime?: boolean }) {
  const { dispatchUndoable } = useStore()
  return (
    <div className={`hall-task${row.past ? ' past' : ''}`}>
      {withTime && <span className="hall-time">{row.time}</span>}
      <button
        type="button"
        className="hall-check"
        aria-label={`做完了：${row.task.title}`}
        title="做完了"
        onClick={() => dispatchUndoable({ type: 'setTaskStatus', id: row.task.id, status: 'done' }, '做完了')}
      >
        <span className="ring">
          <Check size={11} strokeWidth={2.5} aria-hidden="true" />
        </span>
      </button>
      <Link to={`/t/${row.task.id}`} className="hall-task-body">
        <span className="h-title">{row.task.title}</span>
        <span className="h-note">{row.note}</span>
      </Link>
    </div>
  )
}

const entryIcon = { deadline: CalendarClock, appointment: CalendarClock, recurring: Repeat, task: CalendarClock } as const

/** The circle on a deadline that went by: it was met. That is marked on the memory under it; no to-do is made. */
function FinishDate({ entry, children, onDone }: { entry: ScheduleEntry; children?: ReactNode; onDone?: () => void }) {
  const { dispatchUndoable } = useStore()
  return (
    <button
      type="button"
      className={children ? 'hall-finish' : 'hall-check'}
      aria-label={`做完了：${entry.title}`}
      title="做完了"
      onClick={async () => {
        if (await dispatchUndoable({ type: 'completeDeadline', id: entry.source.deadlineId ?? entry.id, memoryId: entry.source.memoryId }, '做完了')) onDone?.()
      }}
    >
      <span className="ring">
        <Check size={11} strokeWidth={2.5} aria-hidden="true" />
      </span>
      {children}
    </button>
  )
}

function DropDate({ entry, onDone }: { entry: ScheduleEntry; onDone?: () => void }) {
  const { dispatchUndoable } = useStore()
  if (entry.source.kind !== 'deadline' || !(entry.source.deadlineId ?? entry.id)) return null
  return (
    <button
      type="button"
      className="hall-drop"
      aria-label={`不要了：${entry.title}`}
      title="不要了，别再显示"
      onClick={async () => {
        if (await dispatchUndoable({ type: 'completeDeadline', id: entry.source.deadlineId ?? entry.id, memoryId: entry.source.memoryId, reason: 'dropped' }, '不再显示了')) onDone?.()
      }}
    >
      <span className="h-word">不要了</span>
      <X size={14} />
    </button>
  )
}

/** A date from the table of deadlines. It opens onto what was said; a to-do opens its own page. */
function DateRowView({ row, withTime, onOpen }: { row: DateRow; withTime?: boolean; onOpen: (row: DateRow) => void }) {
  const { entry } = row
  const Icon = entryIcon[entry.kind]
  const body = (
    <>
      <span className="h-title">{entry.title}</span>
      <span className="h-note">{row.note}</span>
    </>
  )
  return (
    <div className={`hall-task${row.past ? ' past' : ''}`}>
      {withTime && <span className="hall-time">{row.time}</span>}
      {row.canFinish ? (
        <FinishDate entry={entry} />
      ) : (
        <span className="hall-check hall-mark" aria-hidden="true">
          <Icon size={15} />
        </span>
      )}
      {entry.source.kind === 'task' && entry.source.itemId ? (
        <Link to={`/t/${entry.source.itemId}`} className="hall-task-body">
          {body}
        </Link>
      ) : (
        <button type="button" className="hall-task-body" onClick={() => onOpen(row)}>
          {body}
        </button>
      )}
      <DropDate entry={entry} />
    </div>
  )
}

/** A calendar conflict row placed honestly at overlapStart on the timeline. */
function ConflictRowView({ row, withTime }: { row: ConflictRow; withTime?: boolean }) {
  const { conflict } = row
  const title = `「${conflict.leftTitle}」和「${conflict.rightTitle}」时间重叠`
  return (
    <div className={`hall-task hall-conflict-row${row.past ? ' past' : ''}`} role="note" aria-label={`日程冲突：${title}`}>
      {withTime && <span className="hall-time">{row.time}</span>}
      <span className="hall-check hall-conflict-mark" aria-hidden="true">
        <AlertTriangle size={14} />
      </span>
      <div className="hall-task-body">
        <span className="h-title">{title}</span>
        <span className="h-note">{row.note}</span>
      </div>
    </div>
  )
}

/** What a date rests on: when it is, what was said, and the memory it was read from. */
function DateSheet({ row, onClose }: { row: DateRow; onClose: () => void }) {
  const timezone = useStore().state.settings.timezone ?? 'UTC'
  const { entry } = row
  const when = entry.at && !entry.dateOnly ? formatDateTime(entry.at, timezone) : entry.date ? formatCivil(entry.date, timezone) : '日期没说清'
  return (
    <SideSheet title={entry.title} onClose={onClose} top={<span className="tiny muted">{entryKindLabel[entry.kind]} · {when}</span>}>
      <div className="stack">
        {entry.timeNote && <p className="note">{entry.timeNote}</p>}
        {entry.originalText && (
          <div className="stack-sm">
            <span className="tiny muted">原话</span>
            <pre className="source-text">{entry.originalText}</pre>
          </div>
        )}
        {row.canFinish && (
          <FinishDate entry={entry} onDone={onClose}>
            <span>做完了</span>
          </FinishDate>
        )}
        {entry.source.memoryId && (
          <Link to={`/library?m=${encodeURIComponent(entry.source.memoryId)}`} onClick={onClose}>
            看这条记忆和它的来源
          </Link>
        )}
      </div>
    </SideSheet>
  )
}

/** Rows of one kind that can run long: the first few, and the rest one click away. */
function Capped<T>({ rows, children }: { rows: T[]; children: (row: T) => ReactNode }) {
  const [all, setAll] = useState(false)
  return (
    <>
      {(all ? rows : rows.slice(0, ROWS_SHOWN)).map(children)}
      {rows.length > ROWS_SHOWN && (
        <button type="button" className="link-btn hall-rest" aria-expanded={all} onClick={() => setAll((v) => !v)}>
          {all ? '收起' : `还有 ${rows.length - ROWS_SHOWN} 条`}
        </button>
      )}
    </>
  )
}

/** A reminder that went off: finish it with the circle, or close it with ×. */
function NoticeRow({ row }: { row: NoticeRowData }) {
  const { state, dispatchUndoable, applyState } = useStore()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  const { notice, task } = row
  const back = notice.reason.split('\n').slice(1).map((l) => l.replace(/^[#>*\s-]+/, '').replace(/\*+/g, '').trim()).find(Boolean)
  const note = notice.result
    ? `${back ? `副手交回：${back}` : '副手交回了结果'} · ${formatWhen(notice.dueAt, state.settings.timezone ?? 'UTC')}`
    : [notice.reason && notice.reason !== notice.title ? notice.reason : '', `${formatWhen(notice.dueAt, state.settings.timezone ?? 'UTC')} 到点`].filter(Boolean).join(' · ')
  return (
    <div className="hall-task hall-rang">
      {task ? (
        <button
          type="button"
          className="hall-check"
          aria-label={`做完了：${task.title}`}
          onClick={() => dispatchUndoable({ type: 'setTaskStatus', id: task.id, status: 'done' }, '做完了')}
        >
          <span className="ring">
            <Check size={11} strokeWidth={2.5} aria-hidden="true" />
          </span>
        </button>
      ) : (
        <span className="hall-check" aria-hidden="true">
          <BellRing size={15} />
        </span>
      )}
      <Link to={`/t/${notice.thingId}`} className="hall-task-body">
        <span className="h-title">{notice.title}</span>
        <span className="h-note">{note}</span>
      </Link>
      <button
        type="button"
        className="hall-dismiss"
        aria-label={`关掉提醒：${notice.title}`}
        title="关掉这条提醒"
        disabled={busy}
        onClick={async () => {
          setBusy(true)
          try {
            applyState(await api<State>(`/v1/notify/notices/${encodeURIComponent(notice.id)}/dismiss`, undefined, 'POST'))
          } catch (e) {
            toast.show(e instanceof Error ? e.message : '没关掉，请重试')
          } finally {
            setBusy(false)
          }
        }}
      >
        <X size={15} />
      </button>
    </div>
  )
}

function NowLine({ timezone }: { timezone: string }) {
  const [now, setNow] = useState(() => new Date().toISOString())
  useEffect(() => {
    const t = window.setInterval(() => setNow(new Date().toISOString()), 60_000)
    return () => window.clearInterval(t)
  }, [])
  return (
    <div className="hall-now" role="separator" aria-label={`现在 ${clockTime(now, timezone)}`}>
      <span className="hall-now-dot" aria-hidden="true" />
      <span>现在</span>
      <i />
      <span>{clockTime(now, timezone)}</span>
    </div>
  )
}

const COMPACT_ROWS = 5
const ROWS_SHOWN = 5

/**
 * 今天. On a phone it is the short version: what rang, who is waiting and
 * today's timeline, at most five rows; the rest is one tap away.
 */
function TodayWall({
  compact,
  schedule,
  full,
  onOpenNow,
}: {
  compact: boolean
  schedule: Read<Schedule>
  full: TodayColumn
  onOpenNow: () => void
}) {
  const { state } = useStore()
  const timezone = state.settings.timezone ?? 'UTC'
  const [all, setAll] = useState(false)
  const [old, setOld] = useState(false)
  const [open, setOpen] = useState<DateRow>()
  const short = compact && !all
  const date = new Date().toLocaleDateString('zh-CN', { timeZone: timezone, month: 'long', day: 'numeric', weekday: 'long' })

  const { rang, waiting, late, urgent, ahead, passed } = firstRows(full, short ? COMPACT_ROWS : Infinity)
  const { recent, older } = splitLate(late, timezone)
  const soon = short ? [] : full.soon
  const total = full.rang.length + full.waiting.length + full.late.length + full.urgent.length + full.timeline.length + full.soon.length
  const hidden = total - (rang.length + waiting.length + late.length + urgent.length + ahead.length + passed.length + soon.length)
  const todayConflictCount = full.timeline.filter(isConflictRow).length
  const unclearCount = schedule.value?.unclear?.length ?? 0

  const renderTimeRow = (r: TimeRow, withTime?: boolean) => {
    if (isConflictRow(r)) return <ConflictRowView key={`conflict-${r.conflict.id}`} row={r} withTime={withTime} />
    if (isDateRow(r)) return <DateRowView key={r.entry.id} row={r} withTime={withTime} onOpen={setOpen} />
    return <TaskRow key={r.task.id} row={r} withTime={withTime} />
  }

  return (
    <section className={`hall-panel hall-today${compact ? ' compact' : ''}`} aria-labelledby="hall-today-title">
      <header className="hall-head">
        <span className="hall-head-icon today" aria-hidden="true">
          <CalendarClock size={15} />
        </span>
        <h2 id="hall-today-title">今天</h2>
        <span className="hall-head-meta">{date}</span>
        {todayConflictCount > 0 && <span className="hall-conflict-tag">{todayConflictCount} 处时间重叠</span>}
      </header>
      <div className="hall-scroll">
        {rang.length > 0 && (
          <div className="hall-group hall-rang-group">
            <h3 className="hall-sub rang">{rang.every((r) => r.notice.result) ? '副手交回了，等你看' : '到点了'}</h3>
            {rang.map((r) => (
              <NoticeRow key={r.notice.id} row={r} />
            ))}
          </div>
        )}
        {waiting.length > 0 && (
          <div className="hall-group">
            <h3 className="hall-sub warn">在等你</h3>
            {waiting.map((r) => (
              <TaskRow key={r.task.id} row={r} />
            ))}
          </div>
        )}
        {(!short || urgent.length + ahead.length + passed.length > 0 || full.timeline.length + full.urgent.length === 0) && (
          <div className="hall-group">
            <h3 className="hall-sub">按时间</h3>
            {urgent.map((r) => (
              <TaskRow key={r.task.id} row={r} withTime />
            ))}
            {passed.map((r) => renderTimeRow(r, true))}
            <NowLine timezone={timezone} />
            {ahead.map((r) => renderTimeRow(r, true))}
            {full.timeline.length + full.urgent.length === 0 && <p className="hall-empty">今天没有定了时间的事。</p>}
          </div>
        )}
        {soon.length > 0 && (
          <div className="hall-group">
            <h3 className="hall-sub">这几天</h3>
            {soon.map((r) => renderTimeRow(r, false))}
          </div>
        )}
        {late.length > 0 && (
          <div className="hall-group hall-late">
            <h3 className="hall-sub">之前没了结的</h3>
            <Capped rows={recent}>{(r) => <DateRowView key={r.entry.id} row={r} onOpen={setOpen} />}</Capped>
            {older.length > 0 && (
              <button type="button" className="link-btn hall-rest" aria-expanded={old} onClick={() => setOld((v) => !v)}>
                {old ? '收起更早的' : `更早的 ${older.length} 条`}
              </button>
            )}
            {old && older.map((r) => <DateRowView key={r.entry.id} row={r} onOpen={setOpen} />)}
          </div>
        )}
        {schedule.phase === 'failed' && (
          <p className="hall-problem" role="alert">
            <CircleAlert size={14} />
            <span>期限和固定安排没读出来，上面只有待办：{schedule.problem}</span>
            <button type="button" className="link-btn" onClick={schedule.retry}>
              重试
            </button>
          </p>
        )}
        {hidden > 0 ? (
          <button type="button" className="hall-more" onClick={() => setAll(true)}>
            还有 {hidden} 件
          </button>
        ) : (
          !compact && <p className="hall-foot">{total === 0 ? '今天没有要你动手的事。' : '更远的事临近时会自己进来。'}</p>
        )}
        <div className="hall-today-now-row">
          {unclearCount > 0 && (
            <button
              type="button"
              className="hall-unclear-pill"
              onClick={onOpenNow}
              title="查看日期还没定下来的安排"
            >
              <CircleHelp size={13} aria-hidden="true" />
              <span>{unclearCount} 条日期未定</span>
            </button>
          )}
          <button type="button" className="link-btn hall-now-trigger" onClick={onOpenNow}>
            全部日程与交接 ›
          </button>
        </div>
      </div>
      {open && <DateSheet row={open} onClose={() => setOpen(undefined)} />}
    </section>
  )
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

  useEffect(() => registerSlash(() => prefill('desk', draft('desk'))), [draft, prefill, registerSlash])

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

/* ---------- Projects (unified with shop health & shopkeeper) and Ideas ---------- */

const PROJECTS_SHOWN = 6

function ProjectCardTile({ card }: { card: ProjectViewCard }) {
  const showHealth = card.health === 'critical' || card.health === 'busy'
  const metaParts = [
    card.project.status !== 'active' ? projectStatusLabel[card.project.status].text : '',
    card.open > 0 ? `${card.open} 件在做` : '',
    card.estimatedHours ? `${card.estimatedHours.toFixed(1)}h` : '',
  ].filter(Boolean)

  return (
    <div className={`hall-card${card.fresh ? ' fresh' : ''}`} role="listitem">
      <Link to={`/t/${card.project.id}`} className="hall-card-link">
        <span className="h-top-row">
          <span className="h-name">
            {card.project.name}
            {card.fresh && <span className="h-dot" aria-label="有新进展" />}
          </span>
          <ArrowUpRight size={14} className="h-arrow" aria-hidden="true" />
        </span>
        {(metaParts.length > 0 || showHealth) && (
          <span className="h-meta">
            {metaParts.join(' · ')}
            {showHealth && card.healthLabel && (
              <span className={`health-pill ${card.health}`}>{card.healthLabel}</span>
            )}
          </span>
        )}
        {card.next ? <span className="h-last">下一步：{card.next}</span> : card.goal && <span className="h-last">{card.goal}</span>}
      </Link>
      {card.shopkeeper && (
        <div className="hall-card-foot">
          <RoleBadge role={card.shopkeeper} compact />
        </div>
      )}
    </div>
  )
}

function ProjectWall() {
  const { state } = useStore()
  const { prefill } = useShell()
  const [shops, setShops] = useState<ShopsResponse | null>(null)
  const [all, setAll] = useState(false)

  useEffect(() => {
    let alive = true
    api<ShopsResponse>('/v1/workspace/shops')
      .then((res) => {
        if (alive && Array.isArray(res?.areas)) setShops(res)
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [state.projects.length, state.tasks.length])

  const baseCards = useMemo(() => projectCards(state), [state])
  const merged = useMemo(() => withShopHealth(baseCards, shops), [baseCards, shops])
  const shownCards = all ? merged : merged.slice(0, PROJECTS_SHOWN)
  const { grouped, sections } = useMemo(() => groupProjectsByArea(shownCards), [shownCards])

  return (
    <section className="hall-panel hall-projects" aria-labelledby="hall-projects-title">
      <header className="hall-head small">
        <span className="hall-head-icon projects" aria-hidden="true">
          <FolderKanban size={15} />
        </span>
        <h2 id="hall-projects-title">项目</h2>
        {merged.length > 0 && <span className="hall-count">{merged.length}</span>}
        <span className="hall-head-meta">{merged.length > 1 ? '紧急和有新进展的在前' : ''}</span>
        <button
          type="button"
          className="hall-head-act"
          onClick={() => prefill('desk', '建一个新项目：')}
        >
          <Plus size={13} />
          新建
        </button>
      </header>
      {merged.length === 0 ? (
        <p className="hall-empty">还没有项目。几件事聚在一起时，后台会提议合成一个。</p>
      ) : grouped ? (
        <div className="hall-project-areas">
          {sections.map((sec) => (
            <div key={sec.id} className="hall-area-group">
              <div className="hall-area-head">
                <span className="hall-area-name">{sec.name}</span>
                {sec.manager && <RoleBadge role={sec.manager} compact />}
                {sec.briefing && <span className="hall-area-brief">{sec.briefing}</span>}
              </div>
              <div className="hall-cards" role="list">
                {sec.cards.map((c) => (
                  <ProjectCardTile key={c.project.id} card={c} />
                ))}
              </div>
            </div>
          ))}
          {merged.length > PROJECTS_SHOWN && (
            <button type="button" className="link-btn hall-rest" aria-expanded={all} onClick={() => setAll((v) => !v)}>
              {all ? '收起' : `还有 ${merged.length - PROJECTS_SHOWN} 个`}
            </button>
          )}
        </div>
      ) : (
        <div className="hall-cards" role="list">
          {shownCards.map((c) => (
            <ProjectCardTile key={c.project.id} card={c} />
          ))}
          {merged.length > PROJECTS_SHOWN && (
            <button type="button" className="link-btn hall-rest" aria-expanded={all} onClick={() => setAll((v) => !v)}>
              {all ? '收起' : `还有 ${merged.length - PROJECTS_SHOWN} 个`}
            </button>
          )}
        </div>
      )}
    </section>
  )
}

/**
 * 待办: to-dos with no time; whatever has a time is under 今天.
 */
function ProgressWall({ read }: { read: ReturnType<typeof useInProgress> }) {
  const { state, dispatchUndoable } = useStore()
  const { prefill } = useShell()
  const timezone = state.settings.timezone ?? 'UTC'
  if (read.value === undefined) {
    if (read.phase !== 'failed') return null
    return (
      <section className="hall-panel hall-progress" aria-labelledby="hall-progress-title">
        <header className="hall-head small">
          <span className="hall-head-icon todos" aria-hidden="true">
            <ListChecks size={15} />
          </span>
          <h2 id="hall-progress-title">待办</h2>
        </header>
        <p className="hall-problem" role="alert">
          <CircleAlert size={14} />
          <span>没读出来：{read.problem}</span>
          <button type="button" className="link-btn" onClick={read.retry}>
            重试
          </button>
        </p>
      </section>
    )
  }
  const items = todoOrder(read.value.items.filter((t) => isOpenTask(state.tasks.find((s) => s.id === t.id) ?? t)))
  if (items.length === 0 && read.value.remaining === 0) return null
  return (
    <section className="hall-panel hall-progress" aria-labelledby="hall-progress-title">
      <header className="hall-head small">
        <span className="hall-head-icon todos" aria-hidden="true">
          <ListChecks size={15} />
        </span>
        <h2 id="hall-progress-title">待办</h2>
        <span className="hall-count">{items.length + read.value.remaining}</span>
        <span className="hall-head-meta">没定时间的</span>
        <button
          type="button"
          className="hall-head-act"
          onClick={() => prefill('desk', '记一条待办：')}
        >
          <Plus size={13} />
          记一件
        </button>
      </header>
      <div className="hall-scroll">
        {items.map((task) => {
          const project = state.projects.find((p) => p.id === task.projectId)?.name
          return (
            <div key={task.id} className={`hall-task${task.urgent ? ' urgent' : ''}`}>
              <button
                type="button"
                className="hall-check"
                aria-label={`做完了：${task.title}`}
                title="做完了"
                onClick={() => dispatchUndoable({ type: 'setTaskStatus', id: task.id, status: 'done' }, '做完了')}
              >
                <span className="ring">
                  <Check size={11} strokeWidth={2.5} aria-hidden="true" />
                </span>
              </button>
              <Link to={`/t/${task.id}`} className="hall-task-body">
                <span className="h-title">{task.title}</span>
                <span className="h-note">{[task.urgent ? '你说过要尽快' : '', project, task.creation && task.creation.by !== 'secretary' ? '后台建的' : '', formatAgo(task.updatedAt, timezone)].filter(Boolean).join(' · ')}</span>
              </Link>
            </div>
          )
        })}
        {read.value.remaining > 0 && <p className="hall-foot">还有 {read.value.remaining} 件没列出来，在各自的项目里，搜索也能找到。</p>}
      </div>
    </section>
  )
}

function IdeaWall() {
  const { state, dispatchUndoable } = useStore()
  const { prefill } = useShell()
  const { awake, drifting } = ideaWall(state)
  const flows = drifting.length >= 5
  const loop = flows ? [...drifting, ...drifting] : drifting
  const style = { '--flow-duration': `${Math.max(36, drifting.length * 7)}s` } as CSSProperties
  const totalIdeas = awake.length + drifting.length

  return (
    <section className="hall-panel hall-ideas" aria-labelledby="hall-ideas-title">
      <header className="hall-head small">
        <span className="hall-head-icon ideas" aria-hidden="true">
          <Lightbulb size={15} />
        </span>
        <h2 id="hall-ideas-title">想法</h2>
        {totalIdeas > 0 && <span className="hall-count">{totalIdeas}</span>}
        <span className="hall-head-meta">{flows ? '闲时慢慢流过，指着它就停' : ''}</span>
        <button
          type="button"
          className="hall-head-act"
          onClick={() => prefill('desk', '要不')}
        >
          <Plus size={13} />
          记想法
        </button>
      </header>
      {awake.slice(0, 2).map((idea) => (
        <div key={idea.id} className="hall-awake">
          <div className="h-top">
            <span className="h-flag">被唤醒</span>
            <Link to={`/t/${idea.id}`}>{idea.title}</Link>
          </div>
          <p>{idea.wake?.reason ?? '它等的条件满足了。'}</p>
          <div className="h-row">
            <button type="button" className="hall-btn solid" onClick={() => dispatchUndoable({ type: 'ideaPromote', id: idea.id }, '转成待办了')}>
              转成待办
            </button>
            <button type="button" className="hall-btn quiet" onClick={() => dispatchUndoable({ type: 'ideaSnooze', id: idea.id, days: 7 }, '好，再放一周')}>
              再放放
            </button>
          </div>
        </div>
      ))}
      {drifting.length === 0 && awake.length === 0 ? (
        <p className="hall-empty">还没有想法。随口说一句「要不……」就会记到这里。</p>
      ) : (
        <div className={`hall-flow${flows ? ' moving' : ' static'}`}>
          <ul className="h-track" style={style}>
            {loop.map((idea, i) => (
              <li key={`${idea.id}-${i}`} aria-hidden={i >= drifting.length || undefined}>
                <Link to={`/t/${idea.id}`} tabIndex={i >= drifting.length ? -1 : undefined}>
                  <span className="h-text">{idea.title}</span>
                  <span className="h-note">
                    {ideaNote(idea)} · {formatAgo(idea.updatedAt, state.settings.timezone ?? 'UTC')}
                  </span>
                </Link>
              </li>
            ))}
          </ul>
        </div>
      )}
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
    () => (inProgress.value?.items ?? []).filter((t) => isOpenTask(state.tasks.find((s) => s.id === t.id) ?? t)),
    [inProgress.value, state.tasks],
  )

  return (
    <div className="hall">
      <TimezoneHint />
      <HallGreeting onOpenNow={() => setNowOpen(true)} />
      <Desk compact={stacked} full={full} inProgressTasks={openInProgress} />
      <TeamActivity />
      <div className="hall-below">
        <div className="hall-left">
          <TodayWall compact={stacked} schedule={schedule} full={full} onOpenNow={() => setNowOpen(true)} />
          <ProgressWall read={inProgress} />
        </div>
        <div className="hall-right">
          <ProjectWall />
          <IdeaWall />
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
