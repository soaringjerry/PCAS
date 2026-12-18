import { entryKindLabel, type CalendarConflict, type Schedule, type ScheduleEntry } from './schedule'
import { workspaceLabel, type DeliveryOrder, type OrderAction, type RoleBadgeData, type ShopCardData, type ShopsResponse } from './team'
import { isLiveIdea, isOpenTask, type Thing } from './things'
import { civilOffset, clockTime, dayOffset, formatCivil, formatWhen } from './time'
import type { ActivityItem, Creation, Idea, Notice, Project, Run, State, Task } from './types'

// The home screen (docs/design/principles.md): the one thing that matters most
// and the desk on top, then what has a time, what has none, and projects and
// ideas. These selectors decide what each part shows; none of them spend money.

const HOUR = 60 * 60 * 1000
const DAY = 24 * HOUR

function daysSince(iso: string): number {
  return Math.max(1, Math.floor((Date.now() - new Date(iso).getTime()) / DAY))
}

export interface TodayRow {
  task: Task
  /** Why it is here, in the user's words. */
  note: string
  /** Clock time for the timeline, when it has one today. */
  time?: string
  at?: string
  past?: boolean
}

/** A row that comes from the table of deadlines rather than from a to-do. */
export interface DateRow {
  entry: ScheduleEntry
  note: string
  time?: string
  at?: string
  past?: boolean
  /** A deadline whose time has gone by with nobody saying it was met; the circle says so. */
  canFinish?: boolean
}

/** A calendar overlap row inserted honestly at overlapStart on the timeline. */
export interface ConflictRow {
  conflict: CalendarConflict
  note: string
  time?: string
  at?: string
  past?: boolean
}

export type TimeRow = TodayRow | DateRow | ConflictRow

export function isDateRow(row: TimeRow): row is DateRow {
  return 'entry' in row
}

export function isConflictRow(row: TimeRow): row is ConflictRow {
  return 'conflict' in row
}

export interface NoticeRow {
  notice: Notice
  /** The thing it is about, when that is a task the circle can finish. */
  task?: Task
}

export interface TodayColumn {
  /** Reminders that went off and have not been closed; pinned on top. */
  rang: NoticeRow[]
  /** Someone is waiting, a follow-up is due, or it went late on an earlier day. */
  waiting: TodayRow[]
  /** Deadlines from an earlier day that nobody has said were met, the latest first. */
  late: DateRow[]
  /** Said to be urgent and given no time yet; these lead the timeline, oldest first. */
  urgent: TodayRow[]
  /** Due or scheduled today, in clock order; the ones already past are marked. */
  timeline: TimeRow[]
  /** Due or booked within the next three days. Anything later stays out until it is close. */
  soon: TimeRow[]
}

function dated(entry: ScheduleEntry, timezone: string): string {
  const day = entry.date ? formatCivil(entry.date, timezone) : ''
  return entry.at && !entry.dateOnly ? formatWhen(entry.at, timezone) : day
}

/** What the table of deadlines adds to the column. To-dos already in the workspace are placed by the workspace's own rules. */
function scheduleRows(state: State, schedule: Schedule, timezone: string, now: number) {
  const known = new Set(state.tasks.map((t) => t.id))
  const mine = (e: ScheduleEntry) => !(e.source.kind === 'task' && e.source.itemId && known.has(e.source.itemId))
  // What the reader of the memory was unsure of (`timeNote`) is not the user's
  // to resolve from a row, so no row carries it; it is with what was said, one click in.
  const timeline: DateRow[] = []
  const soon: DateRow[] = []
  for (const day of schedule.days) {
    const offset = civilOffset(day.date, timezone)
    for (const entry of day.items.filter(mine)) {
      const timed = entry.at && !entry.dateOnly ? entry.at : undefined
      // A habit with no hour is not an event of the day. The line of time is for
      // what has a time; it stays in the library's 眼下.
      if (entry.kind === 'recurring' && !timed) continue
      if (offset === 0) {
        const past = !!timed && new Date(timed).getTime() < now
        const late = past && entry.kind === 'deadline'
        timeline.push({ entry, note: late ? '过了截止时间' : entryKindLabel[entry.kind], time: timed ? clockTime(timed, timezone) : '今天', at: timed, past, canFinish: late })
      } else if (offset > 0 && (entry.kind === 'deadline' || entry.kind === 'appointment')) {
        // A fixed arrangement shows on its own day; listing every one ahead would bury the dates that are news.
        const when = entry.kind === 'deadline' ? `${formatCivil(day.date, timezone)}截止` : `${dated(entry, timezone)} 预约`
        soon.push({ entry, note: when, at: timed })
      }
    }
  }
  const late: DateRow[] = schedule.overdue
    .filter(mine)
    .map((entry) => ({ entry, note: `已过截止 · ${dated(entry, timezone) || '日期没说清'}`, at: entry.at ?? undefined, canFinish: entry.source.kind === 'deadline' }))
    .sort((a, b) => (b.at ?? b.entry.date ?? '').localeCompare(a.at ?? a.entry.date ?? ''))
  return { timeline, soon, late }
}

function followUpAt(task: Task): string | undefined {
  return task.triggers.find((t) => t.active && t.nextAt)?.nextAt
}

/** Reminders still ringing: not closed, and about something not yet done or dropped. */
function ringing(state: State): NoticeRow[] {
  const rows: NoticeRow[] = []
  for (const notice of state.notices ?? []) {
    if (notice.dismissedAt) continue
    const task = state.tasks.find((t) => t.id === notice.thingId)
    if (task && !isOpenTask(task)) continue
    const idea = state.ideas.find((i) => i.id === notice.thingId)
    if (idea && !isLiveIdea(idea)) continue
    if (!task && !idea && !state.projects.some((p) => p.id === notice.thingId)) continue
    rows.push({ notice, task })
  }
  return rows.sort((a, b) => a.notice.dueAt.localeCompare(b.notice.dueAt))
}

export function todayColumn(state: State, schedule?: Schedule): TodayColumn {
  const rang = ringing(state)
  // A task whose reminder is pinned on top is not listed a second time below.
  const pinned = new Set(rang.map((r) => r.notice.thingId))
  const waiting: TodayRow[] = []
  const urgent: TodayRow[] = []
  const timeline: TimeRow[] = []
  const soon: TimeRow[] = []
  const now = Date.now()
  const timezone = state.settings.timezone ?? 'UTC'

  for (const task of state.tasks) {
    if (!isOpenTask(task) || pinned.has(task.id)) continue
    const due = task.due
    const follow = task.status === 'waiting' ? followUpAt(task) : undefined

    if (follow && dayOffset(follow, timezone) <= 0) {
      waiting.push({ task, note: `该跟进了：${task.waitingFor ?? '对方还没回'}` })
      continue
    }
    if (task.status === 'waiting') continue
    // Anything due or scheduled today belongs on today's timeline, even once its time has passed.
    const at = due && dayOffset(due, timezone) === 0 ? due : task.scheduled && dayOffset(task.scheduled, timezone) === 0 ? task.scheduled : undefined
    if (at) {
      const past = new Date(at).getTime() < now
      const note = task.owedTo ? `${task.owedTo.who}在等你` : at === due ? (past ? '过了截止时间' : '截止') : task.notes?.split('\n')[0] || '安排在今天'
      timeline.push({ task, note, time: clockTime(at, timezone), at, past })
      continue
    }
    if (due && new Date(due).getTime() < now) {
      waiting.push({ task, note: `已过截止 · ${formatWhen(due, timezone)}` })
      continue
    }
    if (task.owedTo) {
      waiting.push({ task, note: `${task.owedTo.who}在等你 · ${daysSince(task.owedTo.since)} 天` })
      continue
    }
    // No time at all, but the user said it cannot wait: it stays on the timeline until it is done or gets a time.
    if (task.urgent && !due && !task.scheduled) {
      urgent.push({ task, note: task.notes?.split('\n')[0] || '你说过要尽快', time: '尽快' })
      continue
    }
    if (due && dayOffset(due, timezone) <= 3) soon.push({ task, note: `${formatWhen(due, timezone).replace(/ \d\d:\d\d$/, '')}截止` })
  }

  const dates = schedule ? scheduleRows(state, schedule, timezone, now) : { timeline: [], soon: [], late: [] }
  timeline.push(...dates.timeline)
  soon.push(...dates.soon)

  // Place calendar conflicts honestly by their overlapStart (conflicts carry no item IDs).
  for (const conflict of schedule?.conflicts ?? []) {
    if (!conflict.overlapStart) continue
    const offset = dayOffset(conflict.overlapStart, timezone)
    const startClock = clockTime(conflict.overlapStart, timezone)
    const endClock = conflict.overlapEnd ? clockTime(conflict.overlapEnd, timezone) : ''
    const span = endClock && endClock !== startClock ? `${startClock}–${endClock}` : startClock
    const row: ConflictRow = {
      conflict,
      time: startClock,
      at: conflict.overlapStart,
      past: new Date(conflict.overlapEnd || conflict.overlapStart).getTime() < now,
      note: offset === 0 ? `${span} 时间重叠` : `${formatWhen(conflict.overlapStart, timezone)} 时间重叠`,
    }
    if (offset === 0) timeline.push(row)
    else if (offset > 0 && offset <= 3) soon.push(row)
  }

  urgent.sort((a, b) => a.task.createdAt.localeCompare(b.task.createdAt))
  // Something said for the day with no hour comes before the hours.
  timeline.sort((a, b) => (a.at ?? '').localeCompare(b.at ?? ''))
  const day = (row: TimeRow) =>
    isConflictRow(row)
      ? dayOffset(row.conflict.overlapStart, timezone)
      : isDateRow(row)
        ? civilOffset(row.entry.date ?? '', timezone)
        : dayOffset(row.task.due!, timezone)
  const hour = (row: TimeRow) => (isConflictRow(row) ? row.conflict.overlapStart : isDateRow(row) ? row.at : row.task.due) ?? ''
  soon.sort((a, b) => day(a) - day(b) || hour(a).localeCompare(hour(b)))
  return { rang, waiting, late: dates.late, urgent, timeline, soon }
}

/**
 * The first `cap` rows of the column above 「这几天」. Kept in this order: what
 * rang, who waits, what cannot wait, what is still ahead today, what already
 * passed today, then deadlines of earlier days nobody said were met. Old
 * deadlines pile up over the years, so they do not get to crowd today out.
 */
export function firstRows(full: TodayColumn, cap: number) {
  let left = cap
  const take = <T,>(rows: T[]): T[] => {
    const taken = rows.slice(0, left)
    left -= taken.length
    return taken
  }
  const rang = take(full.rang)
  const waiting = take(full.waiting)
  const urgent = take(full.urgent)
  const ahead = take(full.timeline.filter((r) => !r.past))
  const passed = take(full.timeline.filter((r) => r.past))
  const late = take(full.late)
  return { rang, waiting, late, urgent, ahead, passed }
}

/** Days a deadline of an earlier day stays listed by name; older ones fold into one line. */
export const LATE_DAYS = 7

/** Deadlines of earlier days: the last week's by name, the older ones behind one line. */
export function splitLate(late: DateRow[], timezone: string): { recent: DateRow[]; older: DateRow[] } {
  const age = (r: DateRow) => (r.entry.date ? -civilOffset(r.entry.date, timezone) : r.at ? -dayOffset(r.at, timezone) : Infinity)
  return { recent: late.filter((r) => age(r) <= LATE_DAYS), older: late.filter((r) => age(r) > LATE_DAYS) }
}

export interface Lead {
  /** Why this one leads: a reminder went off, someone waits, it cannot wait, or it is the next time today. */
  kind: 'rang' | 'waiting' | 'urgent' | 'next'
  title: string
  note: string
  /** The instant it is due, when it has one. */
  at?: string
  to?: string
  row?: DateRow
}

/**
 * The one thing to look at first. A reminder that went off, then the next
 * time still ahead today, then who is waiting, then what was said to be urgent.
 * A result waiting to be read and deadlines of earlier days never lead.
 */
export function leadOf(full: TodayColumn): Lead | undefined {
  const rang = full.rang.find((r) => !r.notice.result)
  if (rang) return { kind: 'rang', title: rang.notice.title, note: '到点了', at: rang.notice.dueAt, to: `/t/${rang.notice.thingId}` }
  const next = full.timeline.find((r): r is TodayRow | DateRow => !isConflictRow(r) && !r.past && Boolean(r.at))
  if (next) return isDateRow(next) ? { kind: 'next', title: next.entry.title, note: next.note, at: next.at, to: next.entry.source.kind === 'task' && next.entry.source.itemId ? `/t/${next.entry.source.itemId}` : undefined, row: next } : { kind: 'next', title: next.task.title, note: next.note, at: next.at, to: `/t/${next.task.id}` }
  const waiting = full.waiting[0]
  if (waiting) return { kind: 'waiting', title: waiting.task.title, note: waiting.note, to: `/t/${waiting.task.id}` }
  const urgent = full.urgent[0]
  if (urgent) return { kind: 'urgent', title: urgent.task.title, note: urgent.note, to: `/t/${urgent.task.id}` }
  return undefined
}

/**
 * To-dos with no time, in the order they matter: what the user said cannot
 * wait, then what the user or the secretary put down, then what the background
 * made on its own; inside each, the one that moved most recently first.
 */
export function todoOrder(items: Task[]): Task[] {
  const rank = (t: Task) => (t.urgent ? 0 : t.creation && t.creation.by !== 'secretary' ? 2 : 1)
  return [...items].sort((a, b) => rank(a) - rank(b) || b.updatedAt.localeCompare(a.updatedAt))
}

export interface QueueItem {
  key: string
  kind: 'redo' | 'handoff'
  title: string
  detail: string
  /** Where to act on it. */
  to?: string
}

function thingName(state: State, id: string): string {
  return (
    state.tasks.find((t) => t.id === id)?.title ??
    state.ideas.find((i) => i.id === id)?.title ??
    state.projects.find((p) => p.id === id)?.name ??
    '一件事'
  )
}

/**
 * What only the user can move forward: results whose basis changed and need
 * redoing, and manual handoffs. Finished results put themselves in place, and
 * captures the background could not sort go to the observatory, not here.
 */
export function decisionQueue(state: State): { items: QueueItem[]; working: number } {
  const items: QueueItem[] = []
  /** A thing that is finished, dropped or gone asks nothing more of the user. */
  const open = (id: string) => {
    const task = state.tasks.find((t) => t.id === id)
    if (task) return isOpenTask(task)
    const idea = state.ideas.find((i) => i.id === id)
    if (idea) return isLiveIdea(idea)
    const project = state.projects.find((p) => p.id === id)
    return !!project && project.status !== 'done'
  }
  /** Only the newest result for a thing can need redoing; an older one was already superseded. */
  const newest = new Map<string, string>()
  for (const run of state.runs) {
    const seen = newest.get(run.thingId)
    if (!seen || run.createdAt > seen) newest.set(run.thingId, run.createdAt)
  }
  for (const run of state.runs) {
    if (!open(run.thingId)) continue
    if (run.status === 'done' && run.output && !run.adopted && run.staleContext) {
      if (newest.get(run.thingId) !== run.createdAt) continue
      items.push({ key: run.id, kind: 'redo', title: thingName(state, run.thingId), detail: `「${run.prompt}」用到的记忆后来改过，要重做`, to: `/t/${run.thingId}` })
    } else if (run.status === 'waiting') {
      items.push({ key: run.id, kind: 'handoff', title: thingName(state, run.thingId), detail: '要你手动转交给外部 AI，再把回答贴回来', to: `/t/${run.thingId}` })
    }
  }
  const working = state.runs.filter((r) => r.status === 'running').length
  return { items, working }
}

export interface FeedItem {
  key: string
  at: string
  text: string
  to?: string
  failed?: boolean
  /** The recorded action behind the line, when it can be taken back. */
  actionId?: string
  /** Several things done at once under one line; it opens onto them, each with its own undo. */
  items?: ActivityItem[]
}

const madeWhat = { task: '待办', idea: '想法', project: '项目' } as const

/** One line for a thing the background made on its own: who made it, and on what. */
function madeLine(kind: keyof typeof madeWhat, title: string, creation: Creation): string {
  if (creation.by === 'background_tidy') return `收拾日程时，把没定时间的一件事建成了${madeWhat[kind]}「${title}」`
  if (creation.by === 'background_topic') {
    const n = creation.memoryIds?.length ?? 0
    return `后台看这个主题${n > 0 ? `攒了 ${n} 条记忆` : '聊得多了'}，建了${madeWhat[kind]}「${title}」`
  }
  const said = creation.source?.excerpt?.trim()
  const from = said ? `依据原话「${said}」` : creation.source?.label ? `依据「${creation.source.label}」` : creation.memoryIds?.length ? `依据 ${creation.memoryIds.length} 条记忆` : ''
  return [`后台整理时建了${madeWhat[kind]}「${title}」`, from].filter(Boolean).join(' · ')
}

/** What the background did recently, newest first. */
export function backgroundFeed(state: State, since = Date.now() - 2 * DAY): FeedItem[] {
  const items: FeedItem[] = []
  const recent = (iso?: string) => Boolean(iso) && new Date(iso!).getTime() >= since
  // Processing, reminders and daily reviews arrive already folded and worded by the server.
  for (const a of state.activity ?? []) {
    if (recent(a.at)) items.push({ key: `a-${a.id}`, at: a.at, text: a.text, to: a.to, failed: a.failed, items: a.items })
  }
  // What the background made outright: one line each, which can be taken back. What the secretary made has its receipt in the conversation.
  const made = (kind: keyof typeof madeWhat, id: string, title: string, at: string, creation?: Creation) => {
    if (!creation || creation.by === 'secretary' || !recent(at)) return
    items.push({ key: `c-${id}`, at, text: madeLine(kind, title, creation), to: `/t/${id}`, actionId: creation.actionId })
  }
  for (const task of state.tasks) made('task', task.id, task.title, task.createdAt, task.creation)
  for (const idea of state.ideas) made('idea', idea.id, idea.title, idea.createdAt, idea.creation)
  for (const project of state.projects) made('project', project.id, project.name, project.createdAt ?? project.updatedAt, project.creation)
  for (const idea of state.ideas) {
    if (idea.wake && recent(idea.wake.at)) items.push({ key: `w-${idea.id}`, at: idea.wake.at, text: `把「${idea.title}」带回来了：${idea.wake.reason}`, to: `/t/${idea.id}` })
  }
  for (const run of state.runs) {
    if (run.status === 'done' && recent(run.finishedAt)) items.push({ key: `r-${run.id}`, at: run.finishedAt!, text: `做好了「${run.prompt}」· ${thingName(state, run.thingId)}`, to: `/t/${run.thingId}` })
  }
  return items.sort((a, b) => b.at.localeCompare(a.at)).slice(0, 20)
}

export interface ProjectCard {
  project: Project
  /** The first sentence of the handover's 下一步. */
  next?: string
  /** Shown when there is no handover yet. */
  goal: string
  open: number
  fresh: boolean
}

function hasFreshResult(runs: Run[], ids: Set<string>): boolean {
  return runs.some((r) => ids.has(r.thingId) && r.status === 'done' && !r.adopted)
}

/** Projects that are still alive; ones with something new come first. */
export function projectCards(state: State): ProjectCard[] {
  return state.projects
    .filter((p) => p.status !== 'done')
    .map((project) => {
      const tasks = state.tasks.filter((t) => t.projectId === project.id && isOpenTask(t))
      const ids = new Set([project.id, ...tasks.map((t) => t.id)])
      const fresh = hasFreshResult(state.runs, ids) || Date.now() - new Date(project.updatedAt).getTime() < DAY
      return {
        project,
        next: project.projectHandover?.nextSteps[0]?.text || undefined,
        goal: project.goal ?? '',
        open: tasks.length,
        fresh,
      }
    })
    .sort((a, b) => Number(b.fresh) - Number(a.fresh) || Number(a.project.status === 'paused') - Number(b.project.status === 'paused') || b.project.updatedAt.localeCompare(a.project.updatedAt))
}

export const STALE_DAYS = 14

export function staleDays(item: Task | Idea, now = Date.now()): number {
  const age = Math.floor((now - Date.parse(item.updatedAt)) / DAY)
  if (!Number.isFinite(age) || age < STALE_DAYS) return 0
  switch (item.status) {
    case 'todo':
    case 'doing':
    case 'waiting':
      if (item.due || item.scheduled || item.urgent) return 0
      break
    case 'active':
    case 'shelved':
      if (Date.parse(item.due ?? '') > now || Date.parse(item.scheduled ?? '') > now) return 0
      break
    default:
      return 0
  }
  if (Date.parse(item.wake?.snoozedUntil ?? '') > now) return 0
  if (item.conditions?.some((c) => !c.met && c.kind === 'time' && Date.parse(c.dueAt ?? '') > now)) return 0
  if (item.triggers?.some((t) => t.active && Date.parse(t.nextAt ?? '') > now)) return 0
  return age
}

export function isAwake(idea: Idea, now = Date.now()): boolean {
  return idea.status === 'awakened' && (!idea.wake?.snoozedUntil || Date.parse(idea.wake.snoozedUntil) <= now)
}

export type PoolRow = Exclude<Thing, { kind: 'project' }> & { stale: number; awake: boolean }

/** Use the complete snapshot so older items beyond the in-progress limit stay reachable. */
export function workPool(state: State, now = Date.now()): PoolRow[] {
  const rows: PoolRow[] = []
  for (const item of state.tasks) {
    if (!isOpenTask(item) || item.due || item.scheduled || item.urgent || (item.status === 'waiting' && followUpAt(item))) continue
    rows.push({ kind: 'task', item, id: item.id, stale: staleDays(item, now), awake: false })
  }
  for (const item of state.ideas) {
    if (!isLiveIdea(item)) continue
    const awake = isAwake(item, now)
    rows.push({ kind: 'idea', item, id: item.id, stale: staleDays(item, now), awake })
  }
  const rank = ({ awake, item }: PoolRow) => awake ? 0 : item.creation && item.creation.by !== 'secretary' ? 2 : 1
  return rows.sort((a, b) => rank(a) - rank(b) || b.item.updatedAt.localeCompare(a.item.updatedAt))
}

export function ideaNote(idea: Idea): string {
  if (idea.status === 'awakened') return isAwake(idea) ? (idea.wake?.reason ?? '唤醒条件已满足') : '已暂缓提醒'
  if (idea.status === 'shelved') {
    const waiting = idea.conditions.find((c) => !c.met)
    return waiting ? `等：${waiting.description}` : '放着'
  }
  return idea.body.split('\n')[0] || '还没展开'
}

/** Returns the latest undoable action of an order, matching reverse-order undo semantics. */
export function latestUndoable(order: Pick<DeliveryOrder, 'actions'>): OrderAction | undefined {
  return [...order.actions].reverse().find((a) => a.undoable)
}

export interface DailyFocusItem {
  key: string
  title: string
  meta: string
  to?: string
  taskId?: string
  projectName?: string
  tone: 'rang' | 'time' | 'urgent' | 'todo'
}

/**
 * Picks up to `limit` top actionable items for the Home Daily Launchpad
 * ("今天先推进") so opening PCAS immediately answers "what to do & how to start".
 */
export function dailyFocusItems(full: TodayColumn, state: State, inProgressTasks: Task[], leadTitle?: string, limit = 3): DailyFocusItem[] {
  const out: DailyFocusItem[] = []
  const seen = new Set<string>()
  const projectName = (projectId?: string) => (projectId ? state.projects.find((p) => p.id === projectId)?.name : undefined)
  const add = (item: DailyFocusItem) => {
    if (out.length >= limit) return
    if (leadTitle && item.title === leadTitle && out.length === 0) return
    if (seen.has(item.key)) return
    seen.add(item.key)
    out.push(item)
  }

  for (const r of full.rang) {
    add({
      key: `task:${r.task?.id ?? r.notice.thingId}`,
      title: r.notice.title,
      meta: r.notice.result ? '副手交回了' : '到点了',
      to: `/t/${r.notice.thingId}`,
      taskId: r.task?.id,
      projectName: projectName(r.task?.projectId),
      tone: 'rang',
    })
  }
  for (const r of full.timeline) {
    if (isConflictRow(r) || r.past) continue
    if (isDateRow(r)) {
      const itemId = r.entry.source.kind === 'task' ? r.entry.source.itemId : undefined
      add({
        key: itemId ? `task:${itemId}` : `date:${r.entry.id}`,
        title: r.entry.title,
        meta: [r.time, r.note].filter(Boolean).join(' · '),
        to: itemId ? `/t/${itemId}` : undefined,
        taskId: itemId,
        tone: 'time',
      })
    } else {
      add({
        key: `task:${r.task.id}`,
        title: r.task.title,
        meta: [r.time, r.note].filter(Boolean).join(' · '),
        to: `/t/${r.task.id}`,
        taskId: r.task.id,
        projectName: projectName(r.task.projectId),
        tone: 'time',
      })
    }
  }
  for (const r of full.waiting) {
    add({
      key: `task:${r.task.id}`,
      title: r.task.title,
      meta: r.note,
      to: `/t/${r.task.id}`,
      taskId: r.task.id,
      projectName: projectName(r.task.projectId),
      tone: 'urgent',
    })
  }
  for (const r of full.urgent) {
    add({
      key: `task:${r.task.id}`,
      title: r.task.title,
      meta: r.note,
      to: `/t/${r.task.id}`,
      taskId: r.task.id,
      projectName: projectName(r.task.projectId),
      tone: 'urgent',
    })
  }
  for (const t of todoOrder(inProgressTasks)) {
    add({
      key: `task:${t.id}`,
      title: t.title,
      meta: t.urgent ? '尽快处理' : '待推进',
      to: `/t/${t.id}`,
      taskId: t.id,
      projectName: projectName(t.projectId),
      tone: t.urgent ? 'urgent' : 'todo',
    })
  }
  return out
}

export interface ProjectViewCard extends ProjectCard {
  health?: 'calm' | 'busy' | 'critical'
  healthLabel?: string
  estimatedHours?: number
  shopkeeper?: RoleBadgeData
  areaId?: string
  areaName?: string
  areaManager?: RoleBadgeData
  areaBriefing?: string
}

/** Merges immediate `projectCards(state)` with asynchronous `/v1/workspace/shops` enrichment. */
export function withShopHealth(cards: ProjectCard[], shops: ShopsResponse | null): ProjectViewCard[] {
  const byId = new Map<string, { shop: ShopCardData; areaId: string; areaName: string; manager: RoleBadgeData; briefing: string }>()
  for (const area of shops?.areas ?? []) {
    for (const shop of area.shops) {
      byId.set(shop.id, { shop, areaId: area.id, areaName: area.name, manager: area.manager, briefing: area.briefing })
    }
  }
  const healthRank: Record<string, number> = { critical: 0, busy: 1, calm: 2 }
  return cards
    .map((card): ProjectViewCard => {
      const hit = byId.get(card.project.id)
      if (!hit) return card
      return {
        ...card,
        next: card.next || hit.shop.nextAction || undefined,
        goal: card.goal || workspaceLabel(hit.shop.headline || ''),
        open: Math.max(card.open, hit.shop.openTasks),
        health: hit.shop.health,
        healthLabel: hit.shop.healthLabel,
        estimatedHours: hit.shop.estimatedHours > 0 ? hit.shop.estimatedHours : undefined,
        shopkeeper: hit.shop.shopkeeper,
        areaId: hit.areaId,
        areaName: hit.areaName,
        areaManager: hit.manager,
        areaBriefing: hit.briefing,
      }
    })
    .sort((a, b) => {
      const ra = a.health ? (healthRank[a.health] ?? 2) : 2
      const rb = b.health ? (healthRank[b.health] ?? 2) : 2
      if (ra !== rb) return ra - rb
      if (Number(b.fresh) !== Number(a.fresh)) return Number(b.fresh) - Number(a.fresh)
      if (Number(a.project.status === 'paused') !== Number(b.project.status === 'paused')) {
        return Number(a.project.status === 'paused') - Number(b.project.status === 'paused')
      }
      return b.project.updatedAt.localeCompare(a.project.updatedAt)
    })
}

export interface ProjectAreaSection {
  id: string
  name: string
  manager?: RoleBadgeData
  briefing?: string
  cards: ProjectViewCard[]
}

/** Groups projects by area only when at least 2 real named areas exist; otherwise returns a single flat section. */
export function groupProjectsByArea(cards: ProjectViewCard[]): { grouped: boolean; sections: ProjectAreaSection[] } {
  const realAreas = new Set(cards.map((c) => c.areaId).filter((id): id is string => Boolean(id && id !== 'unassigned')))
  if (realAreas.size < 2) {
    return { grouped: false, sections: [{ id: 'all', name: '', cards }] }
  }
  const map = new Map<string, ProjectAreaSection>()
  for (const card of cards) {
    const id = card.areaId && card.areaId !== 'unassigned' ? card.areaId : 'unassigned'
    const name = id === 'unassigned' ? '其他项目' : (card.areaName || '未分类')
    let section = map.get(id)
    if (!section) {
      section = {
        id,
        name,
        manager: id === 'unassigned' ? undefined : card.areaManager,
        briefing: id === 'unassigned' ? undefined : card.areaBriefing,
        cards: [],
      }
      map.set(id, section)
    }
    section.cards.push(card)
  }
  const sections = Array.from(map.values()).sort((a, b) => {
    if (a.id === 'unassigned') return 1
    if (b.id === 'unassigned') return -1
    return b.cards.length - a.cards.length
  })
  return { grouped: true, sections }
}
