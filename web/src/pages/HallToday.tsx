import { useEffect, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { AlertTriangle, BellRing, CalendarClock, Check, CircleAlert, CircleHelp, Repeat, X } from 'lucide-react'
import { SideSheet } from '../components/Overlay'
import {
  firstRows,
  isConflictRow,
  isDateRow,
  splitLate,
  type ConflictRow,
  type DateRow,
  type NoticeRow as NoticeRowData,
  type TimeRow,
  type TodayColumn,
  type TodayRow,
} from '../domain/hall'
import { entryKindLabel, type Schedule, type ScheduleEntry } from '../domain/schedule'
import { clockTime, formatCivil, formatDateTime, formatWhen } from '../domain/time'
import type { State } from '../domain/types'
import { api } from '../store/api'
import { useStore } from '../store/context'
import type { Read } from '../store/now'
import { useToast } from '../store/toast'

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
export function DateSheet({ row, onClose }: { row: DateRow; onClose: () => void }) {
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
export function TodayWall({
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
